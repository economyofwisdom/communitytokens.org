package gateway

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/past5/communitytokens.org/internal/proto"
)

// dialRefused dials /agent/connect with token, expects the gateway to refuse the websocket, and
// returns the refusal's status and its text.
func (e *env) dialRefused(token string) (int, string) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	//nolint:bodyclose // coder/websocket: "You never need to close resp.Body yourself."
	ws, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(e.srv.URL, "http")+"/agent/connect",
		&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
	if err == nil {
		_ = ws.CloseNow()
		e.t.Fatal("the gateway welcomed the agent")
	}
	if resp == nil {
		e.t.Fatalf("no answer to the dial: %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(b))
}

// TestBoxSwitchUsage: the admin usage lists box-off and box-on.
func TestBoxSwitchUsage(t *testing.T) {
	for _, line := range []string{"\n  box-off NAME ", "\n  box-on NAME "} {
		if !strings.Contains(AdminUsage, line) {
			t.Errorf("the usage lacks %q:\n%s", line, AdminUsage)
		}
	}
}

// TestBoxSwitchRefusals: box-off and box-on name the box they cannot find, and leave a disabled
// box to disable-box.
func TestBoxSwitchRefusals(t *testing.T) {
	e := newGatewayEnv(t, nil)
	for _, cmd := range []string{"box-off", "box-on"} {
		e.wantAdminError("no box nobody", cmd, "nobody")
		e.wantAdminError("needs one argument", cmd)
	}
	e.enroll("bad-box", testCard("bad-host"), "")
	e.mustAdmin("disable-box", "bad-box")
	for _, cmd := range []string{"box-off", "box-on"} {
		e.wantAdminError("box bad-box is disabled", cmd, "bad-box")
	}
	if b, err := e.st.GetBox(t.Context(), "bad-box"); err != nil || b.SwitchedOff {
		t.Fatalf("a refused box-off changed the row: %+v %v", b, err)
	}
}

// TestBoxOffAndOn: the steward switches a connected box off. The hub drops its agent at the next
// heartbeat and answers the agent's reconnect with 503 and a plain message, which ct-agent retries.
// The card stays listed, offline, and the ledger keeps the box's rows. box-on lets the same token
// in again.
func TestBoxOffAndOn(t *testing.T) {
	fc := newFakeClock()
	logs := &logLines{}
	e := newGatewayEnv(t, fc, func(g *Gateway) { g.hub.logf = logs.logf })
	card := testCard("studio-host")
	en := e.enroll("studio", card, "Studio")
	a := e.connectCard("studio", en.token, true, &card)
	e.insertUsage("studio", "k-consumer", 200, intp(10), intp(20))

	if out := e.mustAdmin("box-off", "studio"); !strings.HasPrefix(out, "box studio switched off") {
		t.Fatalf("box-off printed %q", out)
	}
	if out := e.mustAdmin("box-off", "studio"); out != "box studio is already switched off\n" {
		t.Fatalf("box-off again printed %q", out)
	}
	if !e.hub.Online("studio") {
		t.Fatal("the agent was dropped before the heartbeat")
	}
	waitFor(t, "the heartbeat's timer", func() bool { return fc.dueIn(15 * time.Second) })
	fc.Advance(15 * time.Second)
	waitFor(t, "the agent dropped", func() bool { return !e.hub.Online("studio") })
	select {
	case <-a.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the agent's connection is still open")
	}
	if line := logs.closed(t, "studio"); !strings.HasSuffix(line, ": the gateway steward switched the box off") {
		t.Errorf("close line %q", line)
	}

	status, msg := e.dialRefused(en.token)
	if status != http.StatusServiceUnavailable || msg != "box switched off by the gateway steward" {
		t.Fatalf("reconnect while off: %d %q, want 503 %q", status, msg, "box switched off by the gateway steward")
	}

	var cards []cardJSON
	e.do("GET", "/api/boxes", nil).want(t, 200).decode(t, &cards)
	if len(cards) != 1 || cards[0].Name != "studio" || cards[0].Status != "offline" {
		t.Fatalf("/api/boxes while off: %+v", cards)
	}
	var one cardJSON
	e.do("GET", "/api/boxes/studio", nil).want(t, 200).decode(t, &one)
	if one.Status != "offline" || one.DisplayName != "Studio" {
		t.Fatalf("/api/boxes/studio while off: %+v", one)
	}
	if l := e.do("GET", "/api/ledger", nil).want(t, 200); !strings.Contains(string(l.body), `"box":"studio"`) {
		t.Fatalf("the ledger while off lacks studio's row: %s", l.body)
	}

	if out := e.mustAdmin("box-on", "studio"); !strings.HasPrefix(out, "box studio switched on") {
		t.Fatalf("box-on printed %q", out)
	}
	if out := e.mustAdmin("box-on", "studio"); out != "box studio is already switched on\n" {
		t.Fatalf("box-on again printed %q", out)
	}
	e.connectCard("studio", en.token, true, &card)
	e.do("GET", "/api/boxes/studio", nil).want(t, 200).decode(t, &one)
	if one.Status != "online" {
		t.Fatalf("after box-on the card is %q", one.Status)
	}
}

// TestBoxOffRoutesNoCalls: from box-off on, before the heartbeat drops the agent, the box host
// answers 503 "box offline" with a 503 ledger row, as for any offline box, and the pool sends the
// box no call. box-on routes calls to it again.
func TestBoxOffRoutesNoCalls(t *testing.T) {
	e := newGatewayEnv(t, nil)
	key := issueConsumerKey(t, e)
	chat := string(unifiedChatBody("qwen3:8b"))
	got := make(chan string, 16)
	for _, box := range []string{"box-a", "box-b"} {
		c := unifiedCard(box+"-host", []string{"qwen3:8b"}, []string{"chat"})
		en := e.enroll(box, c, "")
		serveFakeAgent(t, e.connectCard(box, en.token, true, &c), func(proto.Frame) (int, map[string]string, [][]byte) {
			got <- box
			return 200, map[string]string{"Content-Type": "application/json"},
				[][]byte{[]byte(`{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":4,"completion_tokens":2}}`)}
		})
	}
	pool := func() (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), "POST", e.srv.URL+"/v1/chat/completions", strings.NewReader(chat))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "gateway.communitytokens.org"
		req.Header.Set("Authorization", "Bearer "+key)
		r := doReq(t, req)
		return r.status, r.hdr.Get("X-CT-Box")
	}
	next := func() string {
		t.Helper()
		select {
		case b := <-got:
			return b
		case <-time.After(5 * time.Second):
			t.Fatal("no box got the call")
		}
		return ""
	}

	e.mustAdmin("box-off", "box-a")
	if !e.hub.Online("box-a") {
		t.Fatal("box-a dropped before a heartbeat")
	}
	expectError(t, e.post("box-a", key, chat), 503, "box offline")
	var models struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	}
	mr := httptest.NewRequestWithContext(t.Context(), "GET", "/v1/models", nil)
	mr.Host = "gateway.communitytokens.org"
	mr.Header.Set("Authorization", "Bearer "+key)
	e.serve(mr).want(t, 200).decode(t, &models)
	if len(models.Nodes) != 1 || models.Nodes[0].Name != "box-b" {
		t.Fatalf("the pool's model list while box-a is off names %+v, want box-b alone", models.Nodes)
	}
	for i := 0; i < 4; i++ {
		if status, box := pool(); status != 200 || box != "box-b" {
			t.Fatalf("pool call %d while box-a is off: %d from %q, want 200 from box-b", i, status, box)
		}
		if b := next(); b != "box-b" {
			t.Fatalf("a call reached %s while it was off", b)
		}
	}
	rows, err := e.st.ListUsage(t.Context(), "box-a")
	if err != nil || len(rows) != 1 || rows[0].Status != 503 {
		t.Fatalf("box-a's ledger rows while off: %+v %v, want one 503", rows, err)
	}

	e.mustAdmin("box-on", "box-a")
	res := e.post("box-a", key, chat)
	if res.status != 200 || next() != "box-a" {
		t.Fatalf("box-a after box-on: %d %s", res.status, res.body)
	}
}

// TestBoxOffQueuedCalls: a call that waits for a slot when the steward switches the box off gets
// 503 "box offline" with a 503 ledger row once the slot frees, and the box's agent never sees it.
// This holds for the box host and for the pool's queue.
func TestBoxOffQueuedCalls(t *testing.T) {
	for _, route := range []string{"box host", "pool"} {
		t.Run(route, func(t *testing.T) {
			e := newGatewayEnv(t, nil)
			key := issueConsumerKey(t, e)
			c := unifiedCard("q-host", []string{"qwen3:8b"}, []string{"chat"}, func(c *proto.Card) { c.Slots = 1 })
			en := e.enroll("qbox", c, "")
			a := e.connectCard("qbox", en.token, true, &c)
			call := func() <-chan result {
				req := e.newRequest(context.Background(), "qbox", key, string(unifiedChatBody("qwen3:8b")))
				if route == "pool" {
					req.Header.Del("X-CT-Box")
					req.Host = "gateway.communitytokens.org"
				}
				ch := make(chan result, 1)
				go func() {
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						ch <- result{err: err}
						return
					}
					defer func() { _ = resp.Body.Close() }()
					b, err := io.ReadAll(resp.Body)
					ch <- result{status: resp.StatusCode, body: string(b), err: err}
				}()
				return ch
			}

			first := call()
			f := a.nextReq()
			queued := call()
			waitFor(t, "the second call queued", func() bool { return e.hub.Queue("qbox") == 1 })
			e.mustAdmin("box-off", "qbox")
			a.send(proto.Frame{T: "head", ID: f.ID, Status: 200, Header: map[string]string{"Content-Type": "application/json"}},
				proto.Frame{T: "body", ID: f.ID, Body: []byte(`{"choices":[{"message":{"content":"ok"}}]}`)},
				proto.Frame{T: "end", ID: f.ID})
			if r := recv(t, first); r.status != 200 {
				t.Fatalf("the running call: %d %s", r.status, r.body)
			}
			select {
			case g := <-a.reqs:
				t.Fatalf("the queued call reached the box's agent after box-off: req id %d path %s", g.ID, g.Path)
			case r := <-queued:
				expectError(t, r, 503, "box offline")
			case <-time.After(5 * time.Second):
				t.Fatal("the queued call got no answer")
			}
			rows, err := e.st.ListUsage(t.Context(), "qbox")
			if err != nil {
				t.Fatal(err)
			}
			var statuses []int
			for _, u := range rows {
				statuses = append(statuses, u.Status)
			}
			slices.Sort(statuses)
			if !slices.Equal(statuses, []int{200, 503}) {
				t.Fatalf("qbox's ledger statuses %v, want [200 503]", statuses)
			}
		})
	}
}

// TestBoxOffVideoFollowUp: a video job's status and download go to the box that made it. Once that
// box is switched off, the pool answers them 503 "box offline" and sends the box nothing; box-on
// lets them through again.
func TestBoxOffVideoFollowUp(t *testing.T) {
	e := newGatewayEnv(t, nil)
	key := issueConsumerKey(t, e)
	c := unifiedCard("vid-h", []string{"ltx-video"}, []string{"videos"})
	en := e.enroll("vidbox", c, "")
	paths := make(chan string, 8)
	serveFakeAgent(t, e.connectCard("vidbox", en.token, true, &c), func(req proto.Frame) (int, map[string]string, [][]byte) {
		paths <- req.Method + " " + req.Path
		if req.Method == http.MethodPost {
			return 200, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"id":"vid_1","status":"queued"}`)}
		}
		return 200, map[string]string{"Content-Type": "application/json"}, [][]byte{[]byte(`{"id":"vid_1","status":"completed"}`)}
	})
	call := func(method, path string, body []byte) apiResp {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), method, path, bytes.NewReader(body))
		r.Host = "gateway.communitytokens.org"
		r.Header.Set("Authorization", "Bearer "+key)
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		return e.serve(r)
	}
	call("POST", "/v1/videos", []byte(`{"model":"ltx-video","prompt":"waves"}`)).want(t, 200)
	if p := <-paths; p != "POST /v1/videos" {
		t.Fatalf("the box got %q", p)
	}

	e.mustAdmin("box-off", "vidbox")
	call("GET", "/v1/videos/vid_1", nil).wantError(t, 503, "box offline")
	select {
	case p := <-paths:
		t.Fatalf("the box got %q while it was off", p)
	case <-time.After(50 * time.Millisecond):
	}

	e.mustAdmin("box-on", "vidbox")
	call("GET", "/v1/videos/vid_1", nil).want(t, 200)
	if p := <-paths; p != "GET /v1/videos/vid_1" {
		t.Fatalf("the box got %q", p)
	}
}

// TestBoxOffSurvivesReenrollment: enrolling the box again keeps it switched off, so the agent's
// new token is refused too until box-on.
func TestBoxOffSurvivesReenrollment(t *testing.T) {
	e := newGatewayEnv(t, nil)
	card := testCard("studio-host")
	first := e.enroll("studio", card, "")
	e.mustAdmin("box-off", "studio")
	second := e.enrollWith("studio", card, "", proof{boxToken: first.token})
	if status, msg := e.dialRefused(second.token); status != http.StatusServiceUnavailable || msg != "box switched off by the gateway steward" {
		t.Fatalf("the new token while off: %d %q", status, msg)
	}
	e.mustAdmin("box-on", "studio")
	e.connectCard("studio", second.token, true, &card)
}
