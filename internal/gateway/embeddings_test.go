package gateway

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/badges"
	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// embeddingsReply is an OpenAI embeddings answer with the usage report Ollama, vLLM and
// llama-server send: prompt_tokens and total_tokens, and no completion count.
const embeddingsReply = `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.0123,-0.0456,0.0789]}],` +
	`"model":"embeddinggemma-300m","usage":{"prompt_tokens":7,"total_tokens":7}}`

// TestEmbeddingsRelayAndLedger: a box host relays POST /v1/embeddings to the agent with the body
// unchanged, serves the answer as JSON whatever type the agent names, and writes one ledger row per
// call with the engine's prompt_tokens, no completion count and no media kind. The input text and
// the vectors stay out of the log.
func TestEmbeddingsRelayAndLedger(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	e := newEnv(t, nil)
	const box = "test-embed"
	e.addBox(box, "tok")
	e.addKey("k1", "ctk_one", "", false)
	a := e.connectCard(box, "tok", true, &proto.Card{Hostname: box + "-host",
		Models:       []proto.Model{{Name: "embeddinggemma-300m", Capabilities: []string{proto.CapEmbeddings}}, {Name: "qwen3:8b"}},
		Capabilities: []string{proto.CapChat, proto.CapEmbeddings}})

	call := func(body, replyType string, status int, reply string) (result, http.Header, proto.Frame) {
		t.Helper()
		type out struct {
			r result
			h http.Header
		}
		ch := make(chan out, 1)
		go func() {
			r, h := e.postPath(box, "/v1/embeddings", "ctk_one", "application/json", []byte(body))
			ch <- out{r, h}
		}()
		f := a.nextReq()
		a.send(proto.Frame{T: "head", ID: f.ID, Status: status, Header: map[string]string{"Content-Type": replyType}},
			proto.Frame{T: "body", ID: f.ID, Body: []byte(reply)}, proto.Frame{T: "end", ID: f.ID})
		select {
		case o := <-ch:
			return o.r, o.h, f
		case <-time.After(5 * time.Second):
			t.Fatal("no answer")
			return result{}, nil, proto.Frame{}
		}
	}

	// 1. One string input: relayed unchanged, answered as the engine sent it.
	const secret = "SECRET_EMBEDDING_INPUT"
	body := `{"model":"embeddinggemma-300m","input":"` + secret + `","encoding_format":"float","dimensions":256}`
	r, h, f := call(body, "application/json", 200, embeddingsReply)
	if f.Method != http.MethodPost || f.Path != "/v1/embeddings" || string(f.Body) != body ||
		f.Header["Content-Type"] != "application/json" {
		t.Fatalf("agent got %s %s %q %v, want the body unchanged", f.Method, f.Path, f.Body, f.Header)
	}
	if r.status != 200 || r.body != embeddingsReply || h.Get("Content-Type") != "application/json" ||
		h.Get("X-CT-Model") != "embeddinggemma-300m" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("relay: %d %q %v", r.status, r.body, h)
	}

	// 2. A batch of strings, answered with an executable type: served as JSON.
	r, h, _ = call(`{"model":"embeddinggemma-300m","input":["one","two"]}`, "text/html", 200, embeddingsReply)
	if r.status != 200 || h.Get("Content-Type") != "application/json" {
		t.Fatalf("text/html answer served as %q (%d)", h.Get("Content-Type"), r.status)
	}

	// 3. A model the engine cannot embed with: the engine's own refusal goes back as it came.
	const refusal = `{"error":{"message":"this model does not support embeddings"}}`
	r, _, _ = call(`{"model":"qwen3:8b","input":"hi"}`, "application/json", 400, refusal)
	if r.status != 400 || r.body != refusal {
		t.Fatalf("engine refusal: %d %q", r.status, r.body)
	}

	var rows []store.Usage
	waitFor(t, "three ledger rows", func() bool {
		rows, _ = e.st.ListUsage(t.Context(), box)
		return len(rows) == 3
	})
	served, refused := 0, 0 // the store keeps whole seconds, so the rows' order says nothing
	for _, u := range rows {
		noMedia := u.CompletionTokens == nil && u.MediaKind == "" && u.MediaQty == nil && u.EquivalentTokens == nil
		switch {
		case u.Model == "embeddinggemma-300m" && u.Status == 200 && sameInt(u.PromptTokens, intOf(7)) && noMedia:
			served++
		case u.Model == "qwen3:8b" && u.Status == 400 && u.PromptTokens == nil && noMedia:
			refused++
		default:
			t.Errorf("row %+v", u)
		}
	}
	if served != 2 || refused != 1 {
		t.Errorf("%d served rows with prompt_tokens 7 and %d refused, want 2 and 1", served, refused)
	}
	for _, leak := range []string{secret, "0.0123"} {
		if strings.Contains(logged.String(), leak) {
			t.Errorf("the log holds %q: %s", leak, logged.String())
		}
	}
}

// TestEmbeddingsRefusedBeforeTheAgent: the gateway refuses an embeddings call that names no
// shared model, names it twice, spells "input" another way, sends no input or an empty batch, or
// sends a batch past MaxEmbeddingInputs, and one over MaxBody; none reaches the agent. GET is no
// embeddings route.
func TestEmbeddingsRefusedBeforeTheAgent(t *testing.T) {
	e := newEnv(t, nil)
	const box = "test-embed-refused"
	e.addBox(box, "tok")
	e.addKey("k1", "ctk_one", "", false)
	a := e.connect(box, "tok", true, proto.Model{Name: "nomic-embed-text"})

	many := `"x"` + strings.Repeat(`,"x"`, MaxEmbeddingInputs)
	atCap := `"x"` + strings.Repeat(`,"x"`, MaxEmbeddingInputs-1)
	for body, want := range map[string]string{
		`{"model":"unshared","input":"hi"}`:                     "model not shared: unshared",
		`{"model":"nomic-embed-text","Model":"x","input":"hi"}`: `request must name the model once, as "model"`,
		`{"model":"nomic-embed-text","Input":"hi"}`:             `key "Input" must be spelled "input"`,
		`{"model":"nomic-embed-text"}`:                          "input is required",
		`{"model":"nomic-embed-text","input":null}`:             "input is required",
		`{"model":"nomic-embed-text","input":[]}`:               "input must hold at least one item",
		`{"model":"nomic-embed-text","input":7}`:                "input must be a string or an array",
		`{"model":"nomic-embed-text","input":[` + many + `]}`:   "input must hold at most " + strconv.Itoa(MaxEmbeddingInputs) + " items",
		`[]`:             "request body must be a JSON object",
		`{"input":"hi"}`: "model is required",
		`{"model":"nomic-embed-text","input":[` + atCap + `],"Input":1}`: `key "Input" must be spelled "input"`,
	} {
		r, _ := e.postPath(box, "/v1/embeddings", "ctk_one", "application/json", []byte(body))
		expectError(t, r, 400, want)
	}
	r, _ := e.postPath(box, "/v1/embeddings", "ctk_one", "application/json", bytes.Repeat([]byte(" "), MaxBody+1))
	expectError(t, r, 413, "request too large")
	expectError(t, e.get(box, "/v1/embeddings", "ctk_one"), 404, "not found")

	select {
	case f := <-a.reqs:
		t.Fatalf("a refused call reached the agent: %+v", f)
	case <-time.After(100 * time.Millisecond):
	}
	if rows, _ := e.st.ListUsage(t.Context(), box); len(rows) != 0 {
		t.Fatalf("refused calls wrote ledger rows: %+v", rows)
	}
}

// TestShapeEmbeddingsRequest: the batch cap counts the items of an array; a token array is one
// input, and a batch of token arrays counts each array.
func TestShapeEmbeddingsRequest(t *testing.T) {
	shared := []proto.Model{{Name: "bge-m3"}}
	tokens := "1" + strings.Repeat(",1", MaxEmbeddingInputs+5)
	arrays := "[1]" + strings.Repeat(",[1]", MaxEmbeddingInputs)
	for _, tc := range []struct {
		body, err string
	}{
		{`{"model":"bge-m3","input":"one"}`, ""},
		{`{"model":"bge-m3","input":["one","two"]}`, ""},
		{`{"model":"bge-m3","input":[` + tokens + `]}`, ""},
		{`{"model":"bge-m3","input":[[1,2],[3]]}`, ""},
		{`{"model":"bge-m3","input":[` + arrays + `]}`, "input must hold at most " + strconv.Itoa(MaxEmbeddingInputs) + " items"},
	} {
		out, model, err := ShapeEmbeddingsRequest([]byte(tc.body), shared)
		switch {
		case tc.err == "" && (err != nil || model != "bge-m3" || string(out) != tc.body):
			t.Errorf("%.60s: %q %v, want the body back", tc.body, model, err)
		case tc.err != "" && (err == nil || err.Error() != tc.err):
			t.Errorf("%.60s: %v, want %q", tc.body, err, tc.err)
		}
	}
}

// TestUnifiedEmbeddings: the unified /v1 router sends an embeddings call only to a box whose card
// advertises embeddings. "auto" takes the model the card says embeds, then one whose name says so.
// A model no box serves gets 503, and a pool with no embeddings box answers "auto" with 503.
func TestUnifiedEmbeddings(t *testing.T) {
	e := newGatewayEnv(t, nil)
	// The chat box serves an embedding model too, but its card does not advertise embeddings.
	cChat := unifiedCard("chat-h", []string{"qwen3:8b", "nomic-embed-text"}, []string{"chat"})
	cEmb := unifiedCard("emb-h", []string{"qwen3:8b", "gemma-300m"}, []string{"chat", "embeddings"}, func(c *proto.Card) {
		c.Models[1].Capabilities = []string{proto.CapEmbeddings}
	})
	enChat := e.enroll("chatbox", cChat, "")
	enEmb := e.enroll("embbox", cEmb, "")
	key := issueConsumerKey(t, e)

	call := func(body string) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/embeddings", strings.NewReader(body))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", "application/json")
		return e.serve(r)
	}
	got := call(`{"model":"auto","input":"hi"}`)
	if got.status != 503 || errMessage(t, string(got.body)) != "no online box available for embeddings" {
		t.Fatalf("no box online: %d %s", got.status, got.body)
	}

	chatHits := 0
	serveFakeAgent(t, e.connectCard("chatbox", enChat.token, true, &cChat), func(req proto.Frame) (int, map[string]string, [][]byte) {
		chatHits++
		return 500, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"error":{"message":"wrong box"}}`)}
	})
	serveFakeAgent(t, e.connectCard("embbox", enEmb.token, true, &cEmb), func(req proto.Frame) (int, map[string]string, [][]byte) {
		if req.Path != "/v1/embeddings" || !strings.Contains(string(req.Body), `"model":"gemma-300m"`) {
			return 400, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"error":{"message":"wrong model"}}`)}
		}
		return 200, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(embeddingsReply)}
	})

	for _, model := range []string{"auto", "gemma-300m"} {
		got = call(`{"model":"` + model + `","input":["a","b"]}`)
		if got.status != 200 || got.hdr.Get("X-CT-Box") != "embbox" || got.hdr.Get("X-CT-Model") != "gemma-300m" {
			t.Fatalf("%s: %d box=%q model=%q body=%s", model, got.status, got.hdr.Get("X-CT-Box"), got.hdr.Get("X-CT-Model"), got.body)
		}
	}
	got = call(`{"model":"nomic-embed-text","input":"hi"}`)
	if got.status != 503 || errMessage(t, string(got.body)) != "no online box serving model: nomic-embed-text" {
		t.Fatalf("model on a box without embeddings: %d %s", got.status, got.body)
	}
	if chatHits != 0 {
		t.Fatalf("the box without embeddings got %d calls", chatHits)
	}
}

// TestPickAutoEmbeddingsModel: "auto" for embeddings takes a model the card says embeds, then one
// whose name looks like an embedding model, then the first; chat passes over a model the card says
// embeds.
func TestPickAutoEmbeddingsModel(t *testing.T) {
	declared := proto.Model{Name: "gemma-300m", Capabilities: []string{proto.CapEmbeddings}}
	for _, tc := range []struct {
		name   string
		models []proto.Model
		cap    string
		want   string
	}{
		{"declared first", []proto.Model{{Name: "nomic-embed-text"}, declared}, "embeddings", "gemma-300m"},
		{"by name", []proto.Model{{Name: "qwen3:8b"}, {Name: "nomic-embed-text"}}, "embeddings", "nomic-embed-text"},
		{"first otherwise", []proto.Model{{Name: "qwen3:8b"}, {Name: "llama3"}}, "embeddings", "qwen3:8b"},
		{"chat skips a declared embedder", []proto.Model{declared, {Name: "qwen3:8b", Parameters: "8.2B"}}, "chat", "qwen3:8b"},
	} {
		if got := pickAutoModel(tc.models, tc.cap, []string{"chat", "embeddings"}, nil); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestEmbeddingsOnCards: an LM Studio card keeps embeddings, which only agents that probe
// correctly report; a box that shares embeddings alone shows no text-chat sticker.
func TestEmbeddingsOnCards(t *testing.T) {
	lm := proto.Card{Engine: proto.EngineInfo{Name: "LM Studio"}, Capabilities: []string{"chat", "images", "embeddings"}}
	if got := capabilitiesForCard(lm); !slices.Equal(got, []string{"chat", "embeddings"}) {
		t.Errorf("LM Studio card capabilities %v, want [chat embeddings]", got)
	}
	if got := badges.StickersForCapabilities([]string{"embeddings"}); len(got) != 0 {
		t.Errorf("an embeddings-only box shows stickers %+v, want none", got)
	}
	if got := badges.StickersForCapabilities(nil); len(got) != 1 || got[0].ID != "modality-text" {
		t.Errorf("an older agent's box shows %+v, want the text sticker", got)
	}
}

func intOf(n int) *int { return &n }

func sameInt(a, b *int) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// TestEmbeddingsUsagePastTheBuffer: a batch answer longer than the meter's buffer still gives the
// ledger the engine's prompt_tokens, read from the usage report after the vectors.
func TestEmbeddingsUsagePastTheBuffer(t *testing.T) {
	e := newEnv(t, nil)
	const box = "test-embed-big"
	e.addBox(box, "tok")
	e.addKey("k1", "ctk_one", "", false)
	a := e.connect(box, "tok", true, proto.Model{Name: "bge-m3"})

	vector := "[" + strings.TrimSuffix(strings.Repeat("0.0123456789,", 1024), ",") + "]"
	var reply bytes.Buffer
	reply.WriteString(`{"object":"list","data":[`)
	for i := range 200 {
		if i > 0 {
			reply.WriteString(",")
		}
		reply.WriteString(`{"object":"embedding","index":` + strconv.Itoa(i) + `,"embedding":` + vector + `}`)
	}
	reply.WriteString(`],"model":"bge-m3","usage":{"prompt_tokens":1234,"total_tokens":1234}}`)
	if reply.Len() <= maxLine {
		t.Fatalf("the answer is %d bytes, within the buffer", reply.Len())
	}

	done := make(chan result, 1)
	go func() {
		r, _ := e.postPath(box, "/v1/embeddings", "ctk_one", "application/json", []byte(`{"model":"bge-m3","input":["a","b"]}`))
		done <- r
	}()
	f := a.nextReq()
	a.send(proto.Frame{T: "head", ID: f.ID, Status: 200, Header: map[string]string{"Content-Type": "application/json"}})
	for b := reply.Bytes(); len(b) > 0; {
		n := min(len(b), 32<<10) // the agent's chunk size
		a.send(proto.Frame{T: "body", ID: f.ID, Body: b[:n]})
		b = b[n:]
	}
	a.send(proto.Frame{T: "end", ID: f.ID})
	if r := <-done; r.status != 200 || len(r.body) != reply.Len() {
		t.Fatalf("answer: %d, %d bytes of %d", r.status, len(r.body), reply.Len())
	}
	var rows []store.Usage
	waitFor(t, "the ledger row", func() bool {
		rows, _ = e.st.ListUsage(t.Context(), box)
		return len(rows) == 1
	})
	if u := rows[0]; !sameInt(u.PromptTokens, intOf(1234)) || u.CompletionTokens != nil {
		t.Fatalf("row %+v, want prompt_tokens 1234 and no completion count", u)
	}
}

// TestTailUsage: the usage report is the object after the last "usage" key; a value spelled
// "usage", a cut object and a tail without one give none.
func TestTailUsage(t *testing.T) {
	for tail, want := range map[string]*int{
		`0.5,0.25]}],"model":"m","usage":{"prompt_tokens":9,"total_tokens":9}}`: intOf(9),
		`"usage" : {"prompt_tokens" : 3}}`:                                      intOf(3),
		`],"object":"usage"}`:                                                   nil,
		`],"usage":{"prompt_tok`:                                                nil,
		`0.5,0.25]}]}`:                                                          nil,
	} {
		var got *int
		if u := tailUsage([]byte(tail)); u != nil {
			got = u.PromptTokens
		}
		if !sameInt(got, want) {
			t.Errorf("%s: %v, want %v", tail, got, want)
		}
	}
	long := bytes.Repeat([]byte("x"), 3*usageTailLimit)
	if got := keepTail(keepTail(nil, long[:10]), long); len(got) != usageTailLimit {
		t.Errorf("keepTail kept %d bytes, want %d", len(got), usageTailLimit)
	}
}
