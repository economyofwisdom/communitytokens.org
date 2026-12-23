package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/proto"
)

// TestEmbeddingsEndToEnd: a producer shares an Ollama embedding model; its card advertises
// embeddings alone, and a consumer gets vectors through the box host and through the unified /v1 with
// "auto". The engine gets each body as the consumer sent it, the ledger rows hold the engine's
// prompt_tokens and no completion count, and neither the ledger nor the agent's log holds the
// input text. The agent sends Ollama no keep-alive refresh for an embedding model, which
// /api/generate refuses.
func TestEmbeddingsEndToEnd(t *testing.T) {
	const box, model = "embedder", "embeddinggemma:300m"
	clock := newFakeClock()
	s := startSite(t, clock.Now, clock.After)
	eng := NewStubEngine([]byte(`{"models":[{"name":"embeddinggemma:300m","model":"embeddinggemma:300m",
"details":{"family":"gemma3","parameter_size":"307.58M","quantization_level":"BF16"}}]}`), map[string][]byte{
		model: []byte(`{"details":{"family":"gemma3","parameter_size":"307.58M","quantization_level":"BF16"},` +
			`"model_info":{"general.architecture":"gemma3","gemma3.context_length":2048},"capabilities":["embedding"]}`),
	})
	t.Cleanup(eng.Close)

	out := &lockedBuffer{}
	env := agent.Env{
		ConfigPath: filepath.Join(t.TempDir(), "config.json"),
		Out:        out,
		EngineURL:  eng.URL,
		Hardware: func(context.Context) (proto.Hardware, error) {
			return proto.Hardware{Chip: "AMD Ryzen 7", MemoryGB: 32, OS: "Linux", Arch: "amd64"}, nil
		},
		Hostname:  func() string { return "embedder-pc" },
		PollEvery: 100 * time.Millisecond,
		PingEvery: time.Hour,
		Silence:   time.Hour,
		KeepAlive: agent.DefaultKeepAlive,
	}
	enroll(t, s, s.url, box, model, env, out)
	runAgent(t, env)
	waitFor(t, "the box online", 10*time.Second, func() bool { return s.hub.Online(box) })

	var card struct {
		Capabilities []string `json:"capabilities"`
		Models       []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	s.api(t, http.MethodGet, "/api/boxes/"+box, nil, nil, &card)
	// Ollama serves chat, but the one shared model only embeds, so the card leaves chat out.
	if !slices.Equal(card.Capabilities, []string{"embeddings"}) || len(card.Models) != 1 || card.Models[0].Name != model {
		t.Fatalf("card %+v, want embeddings alone", card)
	}

	key := s.issueKey(t)
	const secret = "SECRET_EMBEDDING_INPUT"
	body := []byte(`{"model":"` + model + `","input":["` + secret + `","a second line"]}`)
	st, b := s.boxCall(t, box, http.MethodPost, "/v1/embeddings", key, body)
	var res struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
		Usage struct {
			PromptTokens int `json:"prompt_tokens"`
		} `json:"usage"`
	}
	if st != 200 || json.Unmarshal(b, &res) != nil || len(res.Data) != 2 || len(res.Data[0].Embedding) != 3 ||
		res.Usage.PromptTokens != StubPromptTokens {
		t.Fatalf("box host: %d %s", st, b)
	}
	if got := eng.Embeddings(); len(got) != 1 || string(got[0].Body) != string(body) || got[0].Header.Get("Authorization") != "" {
		t.Fatalf("the engine got %+v, want the body as sent and no key", got)
	}

	// The unified /v1 picks the box and its embedding model for "auto".
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, s.url+"/v1/embeddings",
		strings.NewReader(`{"model":"auto","input":"one more"}`))
	req.Host = "gateway." + domain + ":" + s.port
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("X-CT-Box") != box || resp.Header.Get("X-CT-Model") != model {
		t.Fatalf("unified auto: %d box %q model %q", resp.StatusCode, resp.Header.Get("X-CT-Box"), resp.Header.Get("X-CT-Model"))
	}

	// A model the box does not share stops at the gateway.
	if st, b := s.boxCall(t, box, http.MethodPost, "/v1/embeddings", key, []byte(`{"model":"nomic-embed-text","input":"x"}`)); st != 400 ||
		!strings.Contains(string(b), "model not shared: nomic-embed-text") {
		t.Fatalf("unshared model: %d %s", st, b)
	}

	waitFor(t, "two ledger rows", 5*time.Second, func() bool {
		rows, _ := s.st.ListUsage(t.Context(), box)
		return len(rows) == 2
	})
	rows, _ := s.st.ListUsage(t.Context(), box)
	for _, r := range rows {
		if r.Model != model || r.Status != 200 || deref(r.PromptTokens) != StubPromptTokens || r.CompletionTokens != nil || r.MediaKind != "" {
			t.Errorf("ledger row %+v", r)
		}
	}
	for _, leak := range []string{secret, "0.125"} {
		if strings.Contains(s.ledgerJSON(t), leak) || strings.Contains(out.String(), leak) {
			t.Errorf("the ledger or the agent log holds %q", leak)
		}
	}
	if got := eng.Refreshes(); len(got) != 0 {
		t.Errorf("the agent sent keep-alive refreshes for an embedding model: %v", got)
	}
}
