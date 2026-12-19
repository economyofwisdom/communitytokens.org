package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// TestBrowserNodeDirectRouteSpendsLimiter: a call to a shared browser tab on its own route,
// POST /api/browser-nodes/{id}/v1/chat/completions, spends the caller's per-key rate limit, the
// same count a box call spends. Another key keeps its own count.
func TestBrowserNodeDirectRouteSpendsLimiter(t *testing.T) {
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	e.mustAdmin("rate-limit", "2", "10")
	e.enroll("sev", testCard("sev-mac"), "Sev MacBook")
	const tabKey, callerKey, otherKey = "ctk_tab_sharer", "ctk_tab_caller", "ctk_tab_other"
	for _, k := range []store.Key{
		{ID: "key_tab_sharer", Hash: hashSecret(tabKey), Label: "tabsh1", CreatedAt: fc.Now()},
		{ID: "key_tab_caller", Hash: hashSecret(callerKey), Label: "tabca1", CreatedAt: fc.Now()},
		{ID: "key_tab_other", Hash: hashSecret(otherKey), Label: "tabot1", CreatedAt: fc.Now()},
	} {
		if err := e.st.InsertKey(t.Context(), k); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.st.AddVouch(t.Context(), store.VouchSubjectKey, "key_tab_sharer", "sev", fc.Now()); err != nil {
		t.Fatal(err)
	}

	req := func(method, path, body, bearer string) apiResp {
		r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		r.Host = "communitytokens.org"
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		return e.serve(r)
	}

	var sess struct {
		ID           string `json:"id"`
		SessionToken string `json:"session_token"`
	}
	req(http.MethodPost, "/api/browser-nodes/session", `{"display_name":"Tab","model":"stories15M-wasm"}`, tabKey).
		want(t, http.StatusCreated).decode(t, &sess)

	srv := httptest.NewServer(e.gw)
	defer srv.Close()
	ws, dialResp, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http")+"/agent/browser",
		&websocket.DialOptions{Host: "communitytokens.org"})
	if dialResp != nil && dialResp.Body != nil {
		_ = dialResp.Body.Close()
	}
	if err != nil {
		t.Fatalf("dial /agent/browser: %v", err)
	}
	defer func() { _ = ws.CloseNow() }()
	if err := wsjson.Write(t.Context(), ws, map[string]any{"type": "auth", "token": sess.SessionToken, "model": "stories15M-wasm"}); err != nil {
		t.Fatal(err)
	}
	var welcome map[string]any
	if err := wsjson.Read(t.Context(), ws, &welcome); err != nil || welcome["type"] != "welcome" {
		t.Fatalf("welcome = %v, err = %v", welcome, err)
	}
	workerCtx, stopWorker := context.WithCancel(t.Context())
	defer stopWorker()
	go func() {
		for {
			var msg struct {
				Type  string `json:"type"`
				ReqID string `json:"req_id"`
			}
			if err := wsjson.Read(workerCtx, ws, &msg); err != nil {
				return
			}
			if msg.Type == "ping" {
				_ = wsjson.Write(workerCtx, ws, map[string]any{"type": "pong"})
				continue
			}
			if msg.Type != "req" {
				continue
			}
			_ = wsjson.Write(workerCtx, ws, map[string]any{"type": "done", "req_id": msg.ReqID, "content": "ok",
				"finish_reason": "stop", "prompt_tokens": 3, "completion_tokens": 1})
		}
	}()

	tabPath := "/api/browser-nodes/" + sess.ID + "/v1/chat/completions"
	body := `{"model":"stories15M-wasm","messages":[{"role":"user","content":"hi"}]}`
	var got []int
	for range 3 {
		got = append(got, req(http.MethodPost, tabPath, body, callerKey).status)
	}
	if want := []int{http.StatusOK, http.StatusOK, http.StatusTooManyRequests}; !slices.Equal(got, want) {
		t.Fatalf("three tab calls at 2 a minute: statuses %v, want %v", got, want)
	}

	// Another key keeps its own count on the same tab.
	if s := req(http.MethodPost, tabPath, body, otherKey).status; s != http.StatusOK {
		t.Fatalf("another key's tab call: status %d, want 200", s)
	}

	// The tab calls spent the same count a box call spends: the caller is refused on a box too.
	const box = "tab-limit-box"
	e.addBox(box, "tok-tab-limit")
	a := e.connect(box, "tok-tab-limit", true, proto.Model{Name: "m1"})
	serveFakeAgent(t, a, func(proto.Frame) (int, map[string]string, [][]byte) {
		return http.StatusOK, map[string]string{"Content-Type": "application/json"},
			[][]byte{[]byte(`{"choices":[{"message":{"content":"ok"}}]}`)}
	})
	if r, _ := e.postPath(box, "/v1/chat/completions", callerKey, "application/json", []byte(chatBody("m1", "q", false))); r.status != http.StatusTooManyRequests {
		t.Fatalf("box call after two tab calls: status %d, want 429", r.status)
	}
	if r, _ := e.postPath(box, "/v1/chat/completions", otherKey, "application/json", []byte(chatBody("m1", "q", false))); r.status != http.StatusOK {
		t.Fatalf("control, another key's box call: status %d, want 200", r.status)
	}
}
