package gateway

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// TestBrowserNodeUsageHoldsReportedCountsOnly: a tab's done event may carry both token counts, one
// or none. The ledger row, the tab's total and the reply's usage hold the counts it reported, a
// reported 0 included, and leave a missing or implausible one out.
func TestBrowserNodeUsageHoldsReportedCountsOnly(t *testing.T) {
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	sev := e.enroll("sev", testCard("sev-mac"), "Sev MacBook")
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
	req(http.MethodPost, "/api/browser-nodes/session", `{"model":"stories15M-wasm"}`, sev.ownerKey).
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
	if err := wsjson.Write(t.Context(), ws, map[string]any{"type": "auth", "token": sess.SessionToken}); err != nil {
		t.Fatal(err)
	}
	var welcome map[string]any
	if err := wsjson.Read(t.Context(), ws, &welcome); err != nil || welcome["type"] != "welcome" {
		t.Fatalf("welcome = %v, err = %v", welcome, err)
	}

	// The tab answers each call with the counts the test hands it.
	counts := make(chan map[string]any, 1)
	go func() {
		for {
			var msg struct {
				Type  string `json:"type"`
				ReqID string `json:"req_id"`
			}
			if err := wsjson.Read(t.Context(), ws, &msg); err != nil {
				return
			}
			if msg.Type != "req" {
				continue
			}
			done := map[string]any{"type": "done", "req_id": msg.ReqID, "content": "Hello.", "finish_reason": "stop"}
			maps.Copy(done, <-counts)
			_ = wsjson.Write(t.Context(), ws, done)
		}
	}()

	show := func(n *int) string {
		if n == nil {
			return "none"
		}
		return strconv.Itoa(*n)
	}
	calls, total := 0, int64(0)
	for _, tc := range []struct {
		name               string
		sent               map[string]any
		prompt, completion string // the ledger row's counts
		usage              string // the reply's usage, "" when the reply has none
	}{
		{"both", map[string]any{"prompt_tokens": 6, "completion_tokens": 4}, "6", "4", `{"completion_tokens":4,"prompt_tokens":6,"total_tokens":10}`},
		{"neither", nil, "none", "none", ""},
		{"null", map[string]any{"prompt_tokens": nil, "completion_tokens": nil}, "none", "none", ""},
		{"completion alone", map[string]any{"completion_tokens": 4}, "none", "4", `{"completion_tokens":4}`},
		{"prompt alone", map[string]any{"prompt_tokens": 6}, "6", "none", `{"prompt_tokens":6}`},
		{"a reported 0", map[string]any{"prompt_tokens": 6, "completion_tokens": 0}, "6", "0", `{"completion_tokens":0,"prompt_tokens":6,"total_tokens":6}`},
		{"implausible", map[string]any{"prompt_tokens": -1, "completion_tokens": browserMaxReportedTokens + 1}, "none", "none", ""},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(tc.name+"/stream="+strconv.FormatBool(stream), func(t *testing.T) {
				counts <- tc.sent
				res := req(http.MethodPost, "/api/browser-nodes/"+sess.ID+"/v1/chat/completions",
					`{"stream":`+strconv.FormatBool(stream)+`,"messages":[{"role":"user","content":"hi"}]}`, sev.ownerKey).
					want(t, http.StatusOK)
				calls++

				body := string(res.body)
				if stream { // the usage comes in the last chunk before [DONE]
					events := strings.Split(strings.TrimSuffix(body, "\n\ndata: [DONE]\n\n"), "\n\n")
					body = strings.TrimPrefix(events[len(events)-1], "data: ")
				}
				var reply map[string]json.RawMessage
				if err := json.Unmarshal([]byte(body), &reply); err != nil {
					t.Fatalf("reply %q: %v", body, err)
				}
				if got := string(reply["usage"]); got != tc.usage {
					t.Errorf("reply usage = %q, want %q", got, tc.usage)
				}

				rows, err := e.st.ListUsage(t.Context(), sess.ID)
				if err != nil || len(rows) != calls {
					t.Fatalf("ledger holds %d rows, err %v, want %d", len(rows), err, calls)
				}
				row := rows[len(rows)-1]
				if got := show(row.PromptTokens) + " and " + show(row.CompletionTokens); got != tc.prompt+" and "+tc.completion {
					t.Errorf("ledger counts = %s, want %s and %s", got, tc.prompt, tc.completion)
				}
				for _, n := range []string{tc.prompt, tc.completion} {
					v, _ := strconv.Atoi(n) // "none" adds 0
					total += int64(v)
				}
				var nodes []browserNodeView
				req(http.MethodGet, "/api/browser-nodes", "", "").want(t, http.StatusOK).decode(t, &nodes)
				if len(nodes) != 1 || nodes[0].TokensServed != total {
					t.Errorf("tab views = %+v, want one with tokens_served %d", nodes, total)
				}
			})
			fc.Advance(time.Second) // each row has its own time, so the last listed is this call's
		}
	}
}
