package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/past5/communitytokens.org/internal/proto"
)

// TestOllamaDeclaresEmbeddingModels: a model whose /api/show capabilities hold "embedding", as
// Ollama lists them for nomic-embed-text and EmbeddingGemma, carries the embeddings capability on
// the card, and one that holds "completion" carries chat; a model whose /api/show fails carries
// none.
func TestOllamaDeclaresEmbeddingModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_, _ = w.Write([]byte(`{"version":"0.40.21"}`))
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"embeddinggemma:300m","details":{}},{"name":"qwen3:8b","details":{}},{"name":"gone","details":{}}]}`))
		case "/api/show":
			var req struct{ Model string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch req.Model {
			case "embeddinggemma:300m":
				_, _ = w.Write([]byte(`{"details":{},"model_info":{},"capabilities":["embedding"]}`))
			case "qwen3:8b":
				_, _ = w.Write([]byte(`{"details":{},"model_info":{},"capabilities":["completion","tools","thinking"]}`))
			default:
				http.Error(w, `{"error":"model not found"}`, http.StatusNotFound)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	_, models, err := DetectAt(context.Background(), srv.URL)
	if err != nil || len(models) != 3 {
		t.Fatalf("%+v %v", models, err)
	}
	if !slices.Equal(models[0].Capabilities, []string{proto.CapEmbeddings}) || !slices.Equal(models[1].Capabilities, []string{proto.CapChat}) ||
		models[2].Capabilities != nil {
		t.Fatalf("models %+v: one embeds, one chats, one declares nothing", models)
	}
}

// TestOpenAIModelsDeclareEmbeddings: an entry of an OpenAI-compatible /v1/models declares
// embeddings with an embedding label in "capabilities" or "operations": Pumas Library's
// text_embedding, or the capability's own name; "chat" declares chat. Other labels, fields of
// another shape, and entries with neither field declare nothing, and detection reads the rest of
// the list as before.
func TestOpenAIModelsDeclareEmbeddings(t *testing.T) {
	srv := openAIStub(map[string]string{"/v1/models": `{"object":"list","data":[
{"id":"pumas-embed","object":"model","owned_by":"pumas","capabilities":["text_embedding"],"operations":["text_embedding"]},
{"id":"op-only","object":"model","operations":["text_embedding","rerank"]},
{"id":"named","object":"model","capabilities":["embeddings"]},
{"id":"chat","object":"model","capabilities":["chat"],"operations":["text_generation"]},
{"id":"reranker","object":"model","operations":["rerank"]},
{"id":"odd","object":"model","capabilities":"text_embedding","operations":{"text_embedding":true}},
{"id":"plain","object":"model","context_length":8192}]}`})
	defer srv.Close()
	_, models, err := DetectAt(context.Background(), srv.URL)
	if err != nil || len(models) != 7 {
		t.Fatalf("%+v %v", models, err)
	}
	emb, chat := []string{proto.CapEmbeddings}, []string{proto.CapChat}
	want := map[string][]string{"pumas-embed": emb, "op-only": emb, "named": emb, "chat": chat}
	for _, m := range models {
		if !slices.Equal(m.Capabilities, want[m.Name]) || (want[m.Name] == nil && m.Capabilities != nil) {
			t.Errorf("%s: capabilities %v, want %v", m.Name, m.Capabilities, want[m.Name])
		}
	}
	if m := models[6]; m.Name != "plain" || m.ContextLength != 8192 {
		t.Errorf("plain: %+v", m)
	}
}

// TestProbeFindsEmbeddings: the endpoint probes find /v1/embeddings in an OpenAPI document and on
// a server whose routes answer OPTIONS with 405, as Go's ServeMux and Pumas Library's router do.
func TestProbeFindsEmbeddings(t *testing.T) {
	spec := openAIStub(map[string]string{"/openapi.json": `{"paths":{"/v1/chat/completions":{},"/v1/embeddings":{}}}`})
	defer spec.Close()
	if got := ProbeCapabilities(t.Context(), spec.Client(), proto.EngineInfo{Name: NameVLLM, BaseURL: spec.URL}); !slices.Equal(got, []string{proto.CapChat, proto.CapEmbeddings}) {
		t.Errorf("openapi: %v", got)
	}
	posts := 0
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/embeddings", func(http.ResponseWriter, *http.Request) { posts++ })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	if got := ProbeCapabilities(t.Context(), srv.Client(), proto.EngineInfo{Name: NameGeneric, BaseURL: srv.URL}); !slices.Equal(got, []string{proto.CapEmbeddings}) || posts != 0 {
		t.Errorf("options: %v, %d POST calls", got, posts)
	}
}
