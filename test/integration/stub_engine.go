// Package integration runs the gateway, the agent and an engine together in one process: the
// stub engine below, always, and the laptop's Ollama when CT_REAL_ENGINE=1.
package integration

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

// StubEngine is an Ollama for tests only: it answers Ollama's detection calls with replies
// captured from Ollama 0.40.21, and streams a fixed answer on /v1/chat/completions in Ollama's
// OpenAI chunk shape and on /api/chat in its native NDJSON shape. The product never uses it.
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

	srv      *httptest.Server
	tags     []byte
	show     map[string][]byte
	mu       sync.Mutex
	requests []StubRequest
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
	reasoning, noCounts, hold, pad, answerFn, failFn := e.Reasoning, e.NoCounts, e.Hold, e.Pad, e.Answer, e.Fail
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
		Model  string `json:"model"`
		Stream *bool  `json:"stream"`
		Think  *bool  `json:"think"`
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
