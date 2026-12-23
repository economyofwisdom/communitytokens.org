package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/engine"
	"github.com/past5/communitytokens.org/internal/proto"
)

// embedEngine is an OpenAI-compatible engine in the shape Pumas Library serves: /v1/models entries
// with capabilities and operations, and POST /v1/embeddings answered for its embedding model only.
// It serves chat completions when chat is true. It keeps the embeddings bodies it receives.
type embedEngine struct {
	srv      *httptest.Server
	mu       sync.Mutex
	bodies   []string
	hideChat atomic.Bool // the model list leaves qwen3-chat out, as after it is unloaded
	lists    atomic.Int32
}

const embedEngineReply = `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.25,-0.5]}],` +
	`"model":"embeddinggemma-300m","usage":{"prompt_tokens":4,"total_tokens":4}}`

func newEmbedEngine(t *testing.T, chat bool) *embedEngine {
	e := &embedEngine{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		defer e.lists.Add(1)
		chatEntry := `{"id":"qwen3-chat","object":"model","owned_by":"pumas","capabilities":["chat"],"operations":["text_generation"]},`
		if e.hideChat.Load() {
			chatEntry = ""
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[
{"id":"embeddinggemma-300m","object":"model","owned_by":"pumas","capabilities":["text_embedding"],"operations":["text_embedding"]},
`+chatEntry+`
{"id":"private-embed","object":"model","owned_by":"pumas","capabilities":["text_embedding"]}]}`)
	})
	mux.HandleFunc("POST /v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		e.mu.Lock()
		e.bodies = append(e.bodies, string(b))
		e.mu.Unlock()
		var req struct {
			Model string `json:"model"`
		}
		w.Header().Set("Content-Type", "application/json")
		if json.Unmarshal(b, &req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"invalid body"}}`)
			return
		}
		if req.Model != "embeddinggemma-300m" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"this model does not support embeddings"}}`)
			return
		}
		_, _ = io.WriteString(w, embedEngineReply)
	})
	if chat {
		mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"c1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
		})
	}
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	return e
}

func (e *embedEngine) got() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.bodies)
}

// TestEmbeddingsRelay: ct-agent advertises embeddings for an engine that serves the route, and chat
// for the shared model the engine says chats; it marks what each shared model declares, and relays POST /v1/embeddings for a shared model with
// the body unchanged. A model the producer did not share is refused before the engine, an engine
// refusal for a model that cannot embed goes back as it came, and the log holds no input text or
// vectors.
func TestEmbeddingsRelay(t *testing.T) {
	eng, gw := newEmbedEngine(t, false), newFakeGateway(t)
	env, out := newTestEnv(t, "")
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "embeddinggemma-300m", "qwen3-chat")
	startRun(t, env)
	c := gw.next(t)

	card := c.hello.Card
	if !slices.Equal(card.Capabilities, []string{proto.CapChat, proto.CapEmbeddings}) {
		t.Fatalf("card capabilities %v, want [chat embeddings]", card.Capabilities)
	}
	if len(card.Models) != 2 || !slices.Equal(card.Models[0].Capabilities, []string{proto.CapEmbeddings}) ||
		!slices.Equal(card.Models[1].Capabilities, []string{proto.CapChat}) {
		t.Fatalf("card models %+v: one embeds and one chats", card.Models)
	}

	const secret = "SECRET_EMBEDDING_INPUT"
	body := `{"model":"embeddinggemma-300m","input":["` + secret + `","two"],"encoding_format":"float"}`
	a := c.do(1, http.MethodPost, "/v1/embeddings", body)
	if a.head.Status != http.StatusOK || a.head.Header["Content-Type"] != "application/json" ||
		a.body() != embedEngineReply || a.last.T != "end" {
		t.Fatalf("relay: %+v %q %+v", a.head, a.body(), a.last)
	}
	if got := eng.got(); len(got) != 1 || got[0] != body {
		t.Fatalf("the engine got %q, want the body unchanged", got)
	}

	a = c.do(2, http.MethodPost, "/v1/embeddings", `{"model":"private-embed","input":"hi"}`)
	if a.head.Status != http.StatusBadRequest || !strings.Contains(a.body(), "model not shared: private-embed") {
		t.Fatalf("unshared model: %+v %q", a.head, a.body())
	}
	a = c.do(3, http.MethodPost, "/v1/embeddings", `{"model":"qwen3-chat","input":"hi"}`)
	if a.head.Status != http.StatusBadRequest || !strings.Contains(a.body(), "this model does not support embeddings") {
		t.Fatalf("a model the engine cannot embed with: %+v %q", a.head, a.body())
	}
	if got := eng.got(); len(got) != 2 {
		t.Fatalf("the engine got %d calls, want 2 (the unshared model stops at the agent)", len(got))
	}
	waitOut(t, out, "embeddinggemma-300m (/v1/embeddings)")
	for _, leak := range []string{secret, "0.25"} {
		if strings.Contains(out.String(), leak) {
			t.Errorf("the agent log holds %q:\n%s", leak, out.String())
		}
	}
}

// TestEmbeddingsEndpointAllowlist: with --allow-endpoints chat the card leaves embeddings out and
// the agent refuses an embeddings call with 404 without calling the engine.
func TestEmbeddingsEndpointAllowlist(t *testing.T) {
	eng, gw := newEmbedEngine(t, true), newFakeGateway(t)
	env, out := newTestEnv(t, "")
	env.AllowEndpoints, env.AllowEndpointsSet = []string{proto.CapChat}, true
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "embeddinggemma-300m", "qwen3-chat")
	startRun(t, env)
	c := gw.next(t)
	if !slices.Equal(c.hello.Card.Capabilities, []string{proto.CapChat}) {
		t.Fatalf("card capabilities %v, want [chat]", c.hello.Card.Capabilities)
	}
	waitOut(t, out, "allowed endpoints: chat")
	a := c.do(1, http.MethodPost, "/v1/embeddings", `{"model":"embeddinggemma-300m","input":"hi"}`)
	if a.head.Status != http.StatusNotFound || !strings.Contains(a.body(), "endpoint not shared on this box") {
		t.Fatalf("embeddings left out: %+v %q", a.head, a.body())
	}
	if got := eng.got(); len(got) != 0 {
		t.Fatalf("the engine got %q", got)
	}
}

// TestBoxCapabilitiesDeclaredEmbeddings: a box advertises embeddings when a shared model declares
// it, also where the endpoint probe does not find the route, as on Ollama. A box whose shared
// models all declare what they do, and none chats, leaves chat out; a model that declares nothing
// keeps it. --allow-endpoints still applies.
func TestBoxCapabilitiesDeclaredEmbeddings(t *testing.T) {
	ollama := proto.EngineInfo{Name: "Ollama", BaseURL: "http://127.0.0.1:1"}
	embed := proto.Model{Name: "embeddinggemma:300m", Capabilities: []string{proto.CapEmbeddings}}
	chat := proto.Model{Name: "qwen3:8b"}
	declaredChat := proto.Model{Name: "qwen3:4b", Capabilities: []string{proto.CapChat}}
	for _, tc := range []struct {
		name   string
		shared []proto.Model
		allow  []string
		want   []string
	}{
		{"chat only", []proto.Model{chat}, nil, []string{proto.CapChat}},
		{"an embedding model", []proto.Model{chat, embed}, nil, []string{proto.CapChat, proto.CapEmbeddings}},
		{"with a declared chat model", []proto.Model{embed, declaredChat}, nil, []string{proto.CapChat, proto.CapEmbeddings}},
		{"embedding models alone", []proto.Model{embed}, nil, []string{proto.CapEmbeddings}},
		{"embedding models alone, chat allowed", []proto.Model{embed}, []string{proto.CapChat}, nil},
		{"left out by the producer", []proto.Model{chat, embed}, []string{proto.CapChat}, []string{proto.CapChat}},
	} {
		got := boxCapabilities(engine.ProbeCapabilities(context.Background(), http.DefaultClient, ollama), tc.shared, tc.allow)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	// An engine whose probes find chat alone, with an embedding model on its list.
	mux := http.NewServeMux()
	mux.HandleFunc("GET /openapi.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"paths":{"/v1/chat/completions":{}}}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	info := proto.EngineInfo{Name: engine.NameGeneric, BaseURL: srv.URL}
	if got := boxCapabilities(engine.ProbeCapabilities(t.Context(), srv.Client(), info), []proto.Model{embed, chat}, nil); !slices.Equal(got, []string{proto.CapChat, proto.CapEmbeddings}) {
		t.Errorf("declared on an OpenAI-compatible engine: %v", got)
	}
}

// TestRescanWorksOutCapabilities: when a rescan withdraws the one shared chat model, the later
// hello leaves chat out, since the embedding model left does not chat; when it returns, chat does.
func TestRescanWorksOutCapabilities(t *testing.T) {
	eng, gw := newEmbedEngine(t, true), newFakeGateway(t)
	env, _ := newTestEnv(t, "")
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "embeddinggemma-300m", "qwen3-chat")
	tick := make(chan time.Time, 1)
	env.RescanEvery = 30 * time.Second
	env.Ticker = func(time.Duration) (<-chan time.Time, func()) { return tick, func() {} }
	env.PingEvery = time.Hour
	env.After = func(d time.Duration) <-chan time.Time {
		if d == time.Hour {
			return time.After(d)
		}
		c := make(chan time.Time, 1)
		c <- time.Now()
		return c
	}
	startRun(t, env)
	c := gw.next(t)
	if got := c.hello.Card.Capabilities; !slices.Equal(got, []string{proto.CapChat, proto.CapEmbeddings}) {
		t.Fatalf("opening card capabilities %v", got)
	}
	next := func() proto.Card {
		t.Helper()
		timeout := time.After(5 * time.Second)
		for {
			select {
			case f := <-c.frames:
				if f.T == "hello" && f.Card != nil {
					return *f.Card
				}
			case <-timeout:
				t.Fatal("no later hello")
			}
		}
	}
	eng.hideChat.Store(true)
	tick <- time.Now()
	if card := next(); !slices.Equal(modelNames(card.Models), []string{"embeddinggemma-300m"}) ||
		!slices.Equal(card.Capabilities, []string{proto.CapEmbeddings}) {
		t.Fatalf("after the chat model left: models %v, capabilities %v", modelNames(card.Models), card.Capabilities)
	}
	eng.hideChat.Store(false)
	tick <- time.Now()
	if card := next(); !slices.Equal(card.Capabilities, []string{proto.CapChat, proto.CapEmbeddings}) {
		t.Fatalf("after it returned: capabilities %v", card.Capabilities)
	}
}
