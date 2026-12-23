// Package integration runs the gateway, the agent and an engine together in one process: the
// stub engine below, always, and the laptop's Ollama when CT_REAL_ENGINE=1.
package integration

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"time"
)

// StubEngine is an Ollama for tests only: it answers Ollama's detection calls with replies
// captured from Ollama 0.40.21, and streams a fixed answer on /v1/chat/completions in Ollama's
// OpenAI chunk shape and on /api/chat in its native NDJSON shape, and answers /v1/embeddings for a
// model whose /api/show lists the embedding capability. It answers the agent's keep-alive
// refresh, POST /api/generate with no prompt, as Ollama does. The product never uses it.
type StubEngine struct {
	URL string

	// Reasoning is streamed before the answer: always on /v1, as Qwen4 on Ollama 0.40.21 does
	// whatever the request asks, and on /api/chat unless the request says "think": false.
	Reasoning []string

	// NoCounts leaves the token counts out of /api/chat's done line, so the answer has no usage
	// report. Set it between calls.
	NoCounts bool

	// Hold, when set, holds every chat back before the engine sends anything, headers included,
	// until the test sends on it, one send per chat, as a large model on a laptop takes minutes over
	// a batch answer. A caller that goes away first gets nothing. Set it before the calls.
	Hold chan struct{}

	// Pad adds this many bytes of text to a batch answer's content, as a long answer has. Set it
	// before the calls.
	Pad int

	// Answer, when set, gives each chat's answer from the request body the engine received, in
	// place of StubAnswer, sent as one chunk when the chat streams. Set it before the calls.
	Answer func(body []byte) string

	// Fail, when set, answers a chat with 500 and an error body when it reports true for the
	// request body, as an engine that runs out of memory does. Set it before the calls.
	Fail func(body []byte) bool

	// CallTool, when set, answers a chat on /api/chat that carries tools and ends with a user's
	// message with one call to this function, arguments {"city":"Vancouver"}, in the native shape
	// Ollama's API documentation shows (docs/api.md, "Chat request (Streaming with tools)"): no id,
	// the arguments as an object, empty content, then a done line with done_reason "stop". A chat
	// that ends with a tool's result gets StubAnswer. Set it before the calls.
	CallTool string

	srv       *httptest.Server
	tags      []byte
	show      map[string][]byte
	mu        sync.Mutex
	requests  []StubRequest
	embeds    []StubRequest
	refreshes []map[string]any
}

// StubRequest is one chat request as the engine received it.
type StubRequest struct {
	Path   string
	Header http.Header
	Body   []byte
}

// StubAnswer is what the stub says, one word per chunk.
var StubAnswer = []string{"Two ", "screens ", "glow ", "on ", "one ", "street, ", "a ", "neighbour's ", "laptop ", "answers ", "mine."}

// StubPromptTokens is the prompt size the stub reports for every request.
const StubPromptTokens = 21

// NewStubEngine serves tags at /api/tags and show[model] at /api/show; a model without a show
// reply gets 404 there, as a model Ollama cannot read would.
func NewStubEngine(tags []byte, show map[string][]byte) *StubEngine {
	e := &StubEngine{tags: tags, show: show}
	m := http.NewServeMux()
	m.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"version":"0.40.21"}`)
	})
	m.HandleFunc("GET /api/tags", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(e.tags) })
	m.HandleFunc("POST /api/show", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Model string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		b, ok := e.show[req.Model]
		if !ok {
			http.Error(w, `{"error":"model not found"}`, http.StatusNotFound)
			return
		}
		_, _ = w.Write(b)
	})
	m.HandleFunc("POST /v1/chat/completions", e.chat)
	m.HandleFunc("POST /api/chat", e.nativeChat)
	m.HandleFunc("POST /api/generate", e.generate)
	m.HandleFunc("POST /v1/embeddings", e.embeddings)
	e.srv = httptest.NewServer(m)
	e.URL = e.srv.URL
	return e
}

// Close stops the engine.
func (e *StubEngine) Close() {
	e.srv.CloseClientConnections()
	e.srv.Close()
}

// Requests returns the chat completions received so far.
func (e *StubEngine) Requests() []StubRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]StubRequest(nil), e.requests...)
}

// Embeddings returns the POST /v1/embeddings requests received so far.
func (e *StubEngine) Embeddings() []StubRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]StubRequest(nil), e.embeds...)
}

// embeddings is Ollama's OpenAI-compatible POST /v1/embeddings: one vector per input, in the
// order given, and a usage report with prompt_tokens and total_tokens, StubPromptTokens for the
// whole call. A model whose /api/show capabilities lack "embedding" gets the 400 Ollama gives a
// model that cannot embed.
func (e *StubEngine) embeddings(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	e.mu.Lock()
	e.embeds = append(e.embeds, StubRequest{Path: r.URL.Path, Header: r.Header.Clone(), Body: body})
	e.mu.Unlock()
	var req struct {
		Model string          `json:"model"`
		Input json.RawMessage `json:"input"`
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.Unmarshal(body, &req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"invalid body","type":"invalid_request_error"}}`)
		return
	}
	var show struct {
		Capabilities []string `json:"capabilities"`
	}
	if b, ok := e.show[req.Model]; !ok || json.Unmarshal(b, &show) != nil || !slices.Contains(show.Capabilities, "embedding") {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"this model does not support embeddings","type":"api_error"}}`)
		return
	}
	n := 1
	var batch []json.RawMessage
	if json.Unmarshal(req.Input, &batch) == nil {
		n = len(batch)
	}
	data := make([]any, 0, n)
	for i := range n {
		data = append(data, map[string]any{"object": "embedding", "index": i, "embedding": []float64{0.125, -0.25, 0.5}})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data, "model": req.Model,
		"usage": map[string]int{"prompt_tokens": StubPromptTokens, "total_tokens": StubPromptTokens}})
}

// Refreshes returns the bodies of the POST /api/generate calls received so far, decoded: the
// agent's keep-alive refreshes.
func (e *StubEngine) Refreshes() []map[string]any {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]map[string]any(nil), e.refreshes...)
}

func (e *StubEngine) chat(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	e.mu.Lock()
	e.requests = append(e.requests, StubRequest{Path: r.URL.Path, Header: r.Header.Clone(), Body: body})
	reasoning, hold, pad, answerFn, failFn := e.Reasoning, e.Hold, e.Pad, e.Answer, e.Fail
	e.mu.Unlock()
	if failFn != nil && failFn(body) {
		http.Error(w, `{"error":{"message":"the stub engine failed"}}`, http.StatusInternalServerError)
		return
	}
	answer := answerFor(answerFn, body)
	if !holdFor(r, hold) {
		return
	}
	var req struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, `{"error":{"message":"invalid body"}}`, http.StatusBadRequest)
		return
	}
	completion := len(reasoning) + len(answer)
	usage := map[string]int{"prompt_tokens": StubPromptTokens, "completion_tokens": completion, "total_tokens": StubPromptTokens + completion}
	if !req.Stream {
		w.Header().Set("Content-Type", "application/json")
		msg := map[string]string{"role": "assistant", "content": strings.Join(answer, "") + padding(pad)}
		if len(reasoning) > 0 {
			msg["reasoning"] = strings.Join(reasoning, "")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "chatcmpl-stub", "object": "chat.completion", "model": req.Model,
			"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": "stop"}}, "usage": usage})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	f, _ := w.(http.Flusher)
	chunk := func(choices []any, extra map[string]any) bool {
		c := map[string]any{"id": "chatcmpl-stub", "object": "chat.completion.chunk", "created": time.Now().Unix(),
			"model": req.Model, "system_fingerprint": "fp_ollama", "choices": choices}
		for k, v := range extra {
			c[k] = v
		}
		b, _ := json.Marshal(c)
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return false
		}
		if f != nil {
			f.Flush()
		}
		select {
		case <-r.Context().Done():
			return false
		case <-time.After(5 * time.Millisecond):
			return true
		}
	}
	delta := func(d map[string]string) []any {
		return []any{map[string]any{"index": 0, "delta": d, "finish_reason": nil}}
	}
	if !chunk(delta(map[string]string{"role": "assistant", "content": ""}), nil) {
		return
	}
	for _, s := range reasoning {
		if !chunk(delta(map[string]string{"content": "", "reasoning": s}), nil) {
			return
		}
	}
	for _, s := range answer {
		if !chunk(delta(map[string]string{"content": s}), nil) {
			return
		}
	}
	if !chunk([]any{map[string]any{"index": 0, "delta": map[string]string{}, "finish_reason": "stop"}}, nil) {
		return
	}
	if !chunk([]any{}, map[string]any{"usage": usage}) {
		return
	}
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
}

// nativeChat is Ollama's /api/chat: one JSON object, or NDJSON lines with message.content (and
// message.thinking unless "think" is false) and a last line with done, done_reason and the counts.
func (e *StubEngine) nativeChat(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var named struct{ Model string }
	if err := json.Unmarshal(body, &named); err != nil || named.Model == "" { // the agent's check at start: Ollama loads nothing
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"model is required"}`)
		return
	}
	e.mu.Lock()
	e.requests = append(e.requests, StubRequest{Path: r.URL.Path, Header: r.Header.Clone(), Body: body})
	reasoning, noCounts, hold, pad, answerFn, failFn, callTool := e.Reasoning, e.NoCounts, e.Hold, e.Pad, e.Answer, e.Fail, e.CallTool
	e.mu.Unlock()
	if failFn != nil && failFn(body) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"the stub engine failed"}`)
		return
	}
	answer := answerFor(answerFn, body)
	if !holdFor(r, hold) {
		return
	}
	req := struct {
		Model    string            `json:"model"`
		Stream   *bool             `json:"stream"`
		Think    *bool             `json:"think"`
		Tools    []json.RawMessage `json:"tools"`
		Messages []struct {
			Role string `json:"role"`
		} `json:"messages"`
	}{}
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	if req.Think != nil && !*req.Think {
		reasoning = nil
	}
	completion := len(reasoning) + len(answer)
	line := func(v map[string]any) []byte {
		v["model"], v["created_at"] = req.Model, time.Now().UTC().Format(time.RFC3339Nano)
		b, _ := json.Marshal(v)
		return append(b, '\n')
	}
	final := map[string]any{"done": true, "done_reason": "stop", "total_duration": 1000, "prompt_eval_count": StubPromptTokens,
		"eval_count": completion}
	if noCounts {
		delete(final, "prompt_eval_count")
		delete(final, "eval_count")
	}
	if n := len(req.Messages); callTool != "" && len(req.Tools) > 0 && n > 0 && req.Messages[n-1].Role == "user" {
		msg := map[string]any{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{"function": map[string]any{
			"name": callTool, "arguments": map[string]any{"city": "Vancouver"}}}}}
		if !noCounts {
			final["eval_count"] = 9
		}
		if req.Stream != nil && !*req.Stream {
			final["message"] = msg
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = w.Write(line(final))
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write(line(map[string]any{"message": msg, "done": false}))
		final["message"] = map[string]string{"role": "assistant", "content": ""}
		_, _ = w.Write(line(final))
		return
	}
	if req.Stream != nil && !*req.Stream {
		msg := map[string]string{"role": "assistant", "content": strings.Join(answer, "") + padding(pad)}
		if len(reasoning) > 0 {
			msg["thinking"] = strings.Join(reasoning, "")
		}
		final["message"] = msg
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(line(final))
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	f, _ := w.(http.Flusher)
	send := func(content, thinking string) bool {
		msg := map[string]string{"role": "assistant", "content": content}
		if thinking != "" {
			msg["thinking"] = thinking
		}
		if _, err := w.Write(line(map[string]any{"message": msg, "done": false})); err != nil {
			return false
		}
		if f != nil {
			f.Flush()
		}
		select {
		case <-r.Context().Done():
			return false
		case <-time.After(5 * time.Millisecond):
			return true
		}
	}
	for _, s := range reasoning {
		if !send("", s) {
			return
		}
	}
	for _, s := range answer {
		if !send(s, "") {
			return
		}
	}
	final["message"] = map[string]string{"role": "assistant", "content": ""}
	_, _ = w.Write(line(final))
}

// answerFor is the answer to a chat with this body, in chunks: fn's text as one chunk when fn is
// set, StubAnswer otherwise.
func answerFor(fn func([]byte) string, body []byte) []string {
	if fn == nil {
		return StubAnswer
	}
	return []string{fn(body)}
}

// generate is Ollama's POST /api/generate as Ollama answers a call with no prompt, the agent's
// keep-alive refresh: it keeps the model loaded for the call's keep_alive and answers one JSON
// object with done_reason "load". It records the body.
func (e *StubEngine) generate(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	e.mu.Lock()
	e.refreshes = append(e.refreshes, body)
	e.mu.Unlock()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"model": body["model"], "created_at": time.Now().UTC().Format(time.RFC3339Nano),
		"response": "", "done": true, "done_reason": "load"})
}

// holdFor waits for a send on hold, when set, before the engine answers r, and reports false when
// r's caller went away first.
func holdFor(r *http.Request, hold chan struct{}) bool {
	if hold == nil {
		return true
	}
	select {
	case <-hold:
		return true
	case <-r.Context().Done():
		return false
	}
}

// padding is n bytes of words.
func padding(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat(" more", n/5+1)[:n]
}
