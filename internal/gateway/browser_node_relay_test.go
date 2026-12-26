package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/past5/communitytokens.org/internal/store"
)

const relayTabModel = "stories15M-wasm"

// tabFrame is a frame the gateway sent to a relayTab.
type tabFrame struct {
	Type      string `json:"type"`
	ReqID     string `json:"req_id"`
	MaxTokens int    `json:"max_tokens"`
}

// relayTab is a shared browser tab whose frames the test reads and writes itself.
type relayTab struct {
	t      *testing.T
	id     string
	ws     *websocket.Conn
	frames chan tabFrame // every frame after welcome but the pings
	gone   chan struct{} // closed when the socket has ended
}

// shareTab shares a tab on ownerKey. pongs says that it answers the gateway's pings.
func shareTab(t *testing.T, e *gwEnv, ownerKey string, pongs bool) *relayTab {
	t.Helper()
	var sess struct {
		ID           string `json:"id"`
		SessionToken string `json:"session_token"`
	}
	e.do(http.MethodPost, "/api/browser-nodes/session", map[string]string{"model": relayTabModel}, "Authorization", "Bearer "+ownerKey).
		want(t, http.StatusCreated).decode(t, &sess)
	ws, resp, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(e.srv.URL, "http")+"/agent/browser", nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("dial /agent/browser: %v", err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	tab := &relayTab{t: t, id: sess.ID, ws: ws, frames: make(chan tabFrame, 16), gone: make(chan struct{})}
	tab.send(map[string]any{"type": "auth", "token": sess.SessionToken})
	var welcome tabFrame
	if err := wsjson.Read(t.Context(), ws, &welcome); err != nil || welcome.Type != "welcome" {
		t.Fatalf("welcome = %+v, err = %v", welcome, err)
	}
	go func() {
		defer close(tab.gone)
		for {
			var f tabFrame
			if err := wsjson.Read(t.Context(), ws, &f); err != nil {
				return
			}
			if f.Type != "ping" {
				tab.frames <- f
			} else if pongs {
				_ = wsjson.Write(t.Context(), ws, map[string]any{"type": "pong"})
			}
		}
	}()
	return tab
}

func (tab *relayTab) send(frames ...map[string]any) {
	tab.t.Helper()
	for _, f := range frames {
		if err := wsjson.Write(tab.t.Context(), tab.ws, f); err != nil {
			tab.t.Fatalf("tab frame: %v", err)
		}
	}
}

// next is the gateway's next frame, which must be of type typ.
func (tab *relayTab) next(typ string) tabFrame {
	tab.t.Helper()
	select {
	case f := <-tab.frames:
		if f.Type != typ {
			tab.t.Fatalf("the tab got %+v, want a %s frame", f, typ)
		}
		return f
	case <-time.After(3 * time.Second):
		tab.t.Fatalf("the tab got no %s frame", typ)
	}
	return tabFrame{}
}

// taken returns once the gateway has taken every frame sent so far: it reads them in order, and a
// websocket ping after them.
func (tab *relayTab) taken() {
	tab.t.Helper()
	if err := tab.ws.Ping(tab.t.Context()); err != nil {
		tab.t.Fatalf("websocket ping: %v", err)
	}
}

func chunkFrame(id, delta string) map[string]any {
	return map[string]any{"type": "chunk", "req_id": id, "delta": delta}
}

func doneFrame(id string) map[string]any {
	return map[string]any{"type": "done", "req_id": id, "finish_reason": "stop"}
}

// pausedWriter is a caller whose first read of the answer waits for resume.
type pausedWriter struct {
	*httptest.ResponseRecorder
	once            sync.Once
	started, resume chan struct{}
}

func newPausedWriter() *pausedWriter {
	return &pausedWriter{ResponseRecorder: httptest.NewRecorder(), started: make(chan struct{}), resume: make(chan struct{})}
}

func (p *pausedWriter) Write(b []byte) (int, error) {
	p.once.Do(func() { close(p.started); <-p.resume })
	return p.ResponseRecorder.Write(b)
}

// tabCall is a chat call to a tab under way.
type tabCall struct {
	t     *testing.T
	leave context.CancelFunc
	ended chan struct{}
}

func callTab(e *gwEnv, tab *relayTab, key string, w http.ResponseWriter, body string) *tabCall {
	ctx, cancel := context.WithCancel(e.t.Context())
	e.t.Cleanup(cancel)
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/browser-nodes/"+tab.id+"/v1/chat/completions", strings.NewReader(body))
	r.Host = "communitytokens.org"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+key)
	c := &tabCall{t: e.t, leave: cancel, ended: make(chan struct{})}
	go func() {
		defer close(c.ended)
		e.gw.ServeHTTP(w, r)
	}()
	return c
}

func waitClosed(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func tabBody(stream bool) string {
	return `{"stream":` + strconv.FormatBool(stream) + `,"messages":[{"role":"user","content":"hi"}]}`
}

func tabRows(t *testing.T, e *gwEnv, tab *relayTab, want int) []store.Usage {
	t.Helper()
	rows, err := e.st.ListUsage(t.Context(), tab.id)
	if err != nil || len(rows) != want {
		t.Fatalf("the ledger holds %d rows for the tab, err %v, want %d", len(rows), err, want)
	}
	return rows
}

// relayEnv is a gateway with a box owner's shared tab, its heartbeat off and its call limits on
// the fake clock.
func relayEnv(t *testing.T) (*gwEnv, *relayTab, string) {
	t.Helper()
	fc := newFakeClock()
	e := newGatewayEnv(t, fc, quietHub, func(g *Gateway) { g.hub.AfterFunc = fc.AfterFunc })
	key := e.enroll("sev", testCard("sev-mac"), "").ownerKey
	return e, shareTab(t, e, key, true), key
}

// TestBrowserNodeSlowCallerGetsWholeAnswer: a caller who reads slower than the tab writes gets
// every word of the answer and its end.
func TestBrowserNodeSlowCallerGetsWholeAnswer(t *testing.T) {
	e, tab, key := relayEnv(t)
	w := newPausedWriter()
	call := callTab(e, tab, key, w, tabBody(true))
	id := tab.next("req").ReqID
	tab.send(chunkFrame(id, "word-0 "))
	waitClosed(t, "the first write", w.started)
	const words = 300
	for i := 1; i < words; i++ {
		tab.send(chunkFrame(id, "word-"+strconv.Itoa(i)+" "))
	}
	tab.send(doneFrame(id))
	tab.taken()
	close(w.resume)
	waitClosed(t, "the end of the call", call.ended)
	got := 0
	for i := range words {
		if strings.Contains(w.Body.String(), `"word-`+strconv.Itoa(i)+` "`) {
			got++
		}
	}
	if got != words || !strings.HasSuffix(w.Body.String(), "data: [DONE]\n\n") {
		t.Errorf("the caller got %d of %d words, ended %v", got, words, strings.HasSuffix(w.Body.String(), "data: [DONE]\n\n"))
	}
	if row := tabRows(t, e, tab, 1)[0]; row.Status != http.StatusOK {
		t.Errorf("ledger status %d, want 200", row.Status)
	}
}

// TestBrowserNodeAnswerPastTheBufferFails: an answer that outgrows what the gateway holds for a
// slow caller ends the call with an error, and the ledger says so.
func TestBrowserNodeAnswerPastTheBufferFails(t *testing.T) {
	e, tab, key := relayEnv(t)
	w := newPausedWriter()
	call := callTab(e, tab, key, w, tabBody(true))
	id := tab.next("req").ReqID
	tab.send(chunkFrame(id, "first"))
	waitClosed(t, "the first write", w.started)
	piece := strings.Repeat("x", 1_000_000)
	for range maxBuffered/len(piece) + 1 {
		tab.send(chunkFrame(id, piece))
	}
	tab.taken()
	close(w.resume)
	waitClosed(t, "the end of the call", call.ended)
	if want := `data: {"error":{"message":"consumer too slow"}}` + "\n\n"; !strings.HasSuffix(w.Body.String(), want) || strings.Contains(w.Body.String(), "[DONE]") {
		t.Errorf("a stream of %d bytes ended %q, want %q", w.Body.Len(), w.Body.String()[max(0, w.Body.Len()-80):], want)
	}
	if row := tabRows(t, e, tab, 1)[0]; row.Status != http.StatusBadGateway {
		t.Errorf("ledger status %d, want 502", row.Status)
	}
}

// slowWriter is a caller who takes delay of the fake clock to read each write.
type slowWriter struct {
	*pausedWriter
	clock *fakeClock
	delay time.Duration
}

func (s *slowWriter) Write(b []byte) (int, error) {
	n, err := s.pausedWriter.Write(b)
	s.clock.Advance(s.delay)
	return n, err
}

// TestBrowserNodeTimeLimitHoldsForASlowCaller: a call ends at browserCallTimeout with part of the
// answer still waiting for its caller, so a slow caller keeps the tab's slot no longer than that and
// one write, whether or not the tab has finished.
func TestBrowserNodeTimeLimitHoldsForASlowCaller(t *testing.T) {
	for _, finished := range []bool{true, false} {
		t.Run("finished="+strconv.FormatBool(finished), func(t *testing.T) {
			e, tab, key := relayEnv(t)
			w := &slowWriter{newPausedWriter(), e.clock, 20 * time.Second}
			call := callTab(e, tab, key, w, tabBody(true))
			id := tab.next("req").ReqID
			for range 20 {
				tab.send(chunkFrame(id, "word "))
			}
			if finished {
				tab.send(doneFrame(id))
			}
			tab.taken()
			close(w.resume)
			waitClosed(t, "the end of the call", call.ended)
			if want := `data: {"error":{"message":"browser node timed out"}}` + "\n\n"; !strings.HasSuffix(w.Body.String(), want) {
				t.Errorf("the stream ended %q, want %q", w.Body.String()[max(0, w.Body.Len()-80):], want)
			}
			if row := tabRows(t, e, tab, 1)[0]; row.Status != http.StatusGatewayTimeout || row.DurationMS > 120_000 {
				t.Errorf("ledger status %d after %d ms, want 504 within 120000", row.Status, row.DurationMS)
			}
			if !finished {
				tab.next("cancel")
			}
		})
	}
}

// TestBrowserNodeFailedCallsSayWhy: a tab's call that fails ends as a box's does. Before the
// answer begins the caller gets the error's status; after, the stream's last event is the error.
// The ledger has one row with the status, and no count.
func TestBrowserNodeFailedCallsSayWhy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		end    func(e *gwEnv, tab *relayTab, call *tabCall, id string)
		status int
		msg    string // "" when the caller has left
	}{
		{"the tab reports an error", func(_ *gwEnv, tab *relayTab, _ *tabCall, id string) {
			tab.send(map[string]any{"type": "error", "req_id": id, "message": "out of memory"})
		}, http.StatusBadGateway, "out of memory"},
		{"the tab closes", func(_ *gwEnv, tab *relayTab, _ *tabCall, _ string) { _ = tab.ws.CloseNow() },
			http.StatusServiceUnavailable, "browser tab disconnected"},
		{"the time runs out", func(e *gwEnv, _ *relayTab, _ *tabCall, _ string) { e.clock.Advance(browserCallTimeout) },
			http.StatusGatewayTimeout, "browser node timed out"},
		{"the caller leaves", func(_ *gwEnv, _ *relayTab, call *tabCall, _ string) { call.leave() }, 499, ""},
	} {
		for _, stream := range []bool{false, true} {
			for _, begun := range []bool{false, true} {
				t.Run(tc.name+"/stream="+strconv.FormatBool(stream)+"/begun="+strconv.FormatBool(begun), func(t *testing.T) {
					e, tab, key := relayEnv(t)
					w := newPausedWriter()
					close(w.resume)
					call := callTab(e, tab, key, w, tabBody(stream))
					id := tab.next("req").ReqID
					if begun {
						tab.send(chunkFrame(id, "Hello"))
						tab.taken()
						if stream {
							waitClosed(t, "the first write", w.started)
						}
					}
					tc.end(e, tab, call, id)
					waitClosed(t, "the end of the call", call.ended)

					body := w.Body.String()
					switch {
					case tc.msg == "":
						if strings.Contains(body, `"error"`) {
							t.Errorf("wrote %q for a caller who left", body)
						}
					case stream && begun:
						if want := `data: {"error":{"message":"` + tc.msg + `"}}` + "\n\n"; w.Code != http.StatusOK || !strings.HasSuffix(body, want) {
							t.Errorf("got %d %q, want a 200 that ends %q", w.Code, body, want)
						}
					default:
						if w.Code != tc.status || errMessage(t, body) != tc.msg {
							t.Errorf("got %d %q, want %d %q", w.Code, body, tc.status, tc.msg)
						}
					}
					row := tabRows(t, e, tab, 1)[0]
					if row.Status != tc.status || row.PromptTokens != nil || row.CompletionTokens != nil {
						t.Errorf("ledger row %+v, want status %d and no counts", row, tc.status)
					}
					if stream && (row.TTFTMS != nil) != begun {
						t.Errorf("ledger ttft_ms %v, want one only when the answer had begun", row.TTFTMS)
					}
				})
			}
		}
	}
}

// TestBrowserNodeSlotWaitsForTheTab: a call that ends before the tab has finished it sends the tab
// a cancel and holds the tab's slot until the tab's done or error, which a page that knows no
// cancel sends when its answer ends. A tab that says nothing gets its slot back after
// browserCancelWait.
func TestBrowserNodeSlotWaitsForTheTab(t *testing.T) {
	for _, tc := range []struct {
		name string
		free func(e *gwEnv, tab *relayTab, id string)
	}{
		{"done", func(_ *gwEnv, tab *relayTab, id string) { tab.send(chunkFrame(id, "late"), doneFrame(id)) }},
		{"error", func(_ *gwEnv, tab *relayTab, id string) {
			tab.send(map[string]any{"type": "error", "req_id": id, "message": "aborted"})
		}},
		{"no word", func(e *gwEnv, _ *relayTab, _ string) { e.clock.Advance(browserCancelWait) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, tab, key := relayEnv(t)
			busy := func() bool { return e.gw.listBrowserNodeViews()[0].Busy }
			first := callTab(e, tab, key, httptest.NewRecorder(), tabBody(true))
			id := tab.next("req").ReqID
			first.leave()
			waitClosed(t, "the first call's end", first.ended)
			if f := tab.next("cancel"); f.ReqID != id {
				t.Fatalf("cancel for %q, want %q", f.ReqID, id)
			}
			w := httptest.NewRecorder()
			waitClosed(t, "the refusal", callTab(e, tab, key, w, tabBody(false)).ended)
			if w.Code != http.StatusTooManyRequests || !busy() {
				t.Fatalf("a call before the tab confirmed: status %d, busy %v, want 429 and true", w.Code, busy())
			}

			tc.free(e, tab, id)
			waitFor(t, "the slot", func() bool { return !busy() })
			w = httptest.NewRecorder()
			next := callTab(e, tab, key, w, tabBody(false))
			nextID := tab.next("req").ReqID
			tab.send(doneFrame(id), chunkFrame(id, "stale"), chunkFrame(nextID, "fresh"), doneFrame(nextID))
			waitClosed(t, "the next call's end", next.ended)
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"content":"fresh"`) {
				t.Errorf("the next call got %d %s", w.Code, w.Body)
			}
			tab.taken()
			select {
			case f := <-tab.frames:
				t.Errorf("a finished call sent the tab %+v", f)
			default:
			}
		})
	}
}

// TestBrowserNodeSilentTabIsDropped: a tab with nothing heard from it for the hub's OfflineAfter is
// disconnected, as a box is, and one that answers the pings stays.
func TestBrowserNodeSilentTabIsDropped(t *testing.T) {
	for _, pongs := range []bool{false, true} {
		t.Run("pongs="+strconv.FormatBool(pongs), func(t *testing.T) {
			fc := newFakeClock()
			e := newGatewayEnv(t, fc)
			tab := shareTab(t, e, e.enroll("sev", testCard("sev-mac"), "").ownerKey, pongs)
			for range e.hub.OfflineAfter / e.hub.PingEvery {
				waitFor(t, "the pong and the next timer", func() bool {
					e.gw.browserNodes.mu.Lock()
					defer e.gw.browserNodes.mu.Unlock()
					heard := e.gw.browserNodes.nodes[tab.id].conn.lastSeen().Equal(fc.Now())
					return fc.dueIn(e.hub.PingEvery) && (heard || !pongs)
				})
				fc.Advance(e.hub.PingEvery)
			}
			if pongs {
				tab.taken()
				if n := len(e.gw.listBrowserNodeViews()); n != 1 {
					t.Errorf("%d tabs online, want the one that answers pings", n)
				}
				return
			}
			waitClosed(t, "the silent tab's socket to close", tab.gone)
			waitFor(t, "the silent tab to go offline", func() bool { return len(e.gw.listBrowserNodeViews()) == 0 })
		})
	}
}

// TestBrowserNodeStaysThroughAFailedVouchRead: a database error while a call checks the tab's vouch
// is the gateway's 500. The tab stays and serves the next call.
func TestBrowserNodeStaysThroughAFailedVouchRead(t *testing.T) {
	for _, route := range []string{"direct", "pool"} {
		t.Run(route, func(t *testing.T) {
			e := newGatewayEnv(t, nil, quietHub)
			e.enroll("sev", testCard("sev-mac"), "")
			const tabKey = "ctk_tab_sharer"
			if err := e.st.InsertKey(t.Context(), store.Key{ID: "key_tab_sharer", Hash: hashSecret(tabKey), Label: "tabsh1", CreatedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			if err := e.st.AddVouch(t.Context(), store.VouchSubjectKey, "key_tab_sharer", "sev", time.Now()); err != nil {
				t.Fatal(err)
			}
			tab := shareTab(t, e, tabKey, true)
			caller := issueConsumerKey(t, e)
			call := func() apiResp {
				path, body := "/api/browser-nodes/"+tab.id+"/v1/chat/completions", map[string]any{"messages": []any{map[string]string{"role": "user", "content": "hi"}}}
				if route == "pool" {
					path, body["model"] = "/v1/chat/completions", "browser:auto"
				}
				return e.do(http.MethodPost, path, body, "Authorization", "Bearer "+caller)
			}
			e.exec(`ALTER TABLE vouches RENAME TO gone`)
			call().wantError(t, http.StatusInternalServerError, "internal error")
			e.exec(`ALTER TABLE gone RENAME TO vouches`)

			go func() {
				f := <-tab.frames
				_ = wsjson.Write(t.Context(), tab.ws, chunkFrame(f.ReqID, "still here"))
				_ = wsjson.Write(t.Context(), tab.ws, doneFrame(f.ReqID))
			}()
			if got := call().want(t, http.StatusOK); !strings.Contains(string(got.body), "still here") {
				t.Errorf("the call after the error got %s", got.body)
			}

			if err := e.st.RevokeVouch(t.Context(), store.VouchSubjectKey, "key_tab_sharer", "sev", time.Now()); err != nil {
				t.Fatal(err)
			}
			call().want(t, http.StatusServiceUnavailable)
			waitClosed(t, "the tab with no vouch to be disconnected", tab.gone)
		})
	}
}

// TestBrowserNodeMaxTokens: a call's max_tokens reaches the tab, no higher than
// browserMaxTokensCap, and a call that names none gets 256.
func TestBrowserNodeMaxTokens(t *testing.T) {
	e, tab, key := relayEnv(t)
	var got []int
	for _, field := range []string{``, `"max_tokens":0,`, `"max_tokens":10,`, `"max_tokens":1024,`, `"max_tokens":1025,`, `"max_tokens":4096,`} {
		call := callTab(e, tab, key, httptest.NewRecorder(), `{`+field+`"messages":[{"role":"user","content":"hi"}]}`)
		f := tab.next("req")
		got = append(got, f.MaxTokens)
		tab.send(doneFrame(f.ReqID))
		waitClosed(t, "the call's end", call.ended)
	}
	if want := []int{256, 256, 10, 1024, 1024, 1024}; !slices.Equal(got, want) {
		t.Errorf("the tab got max_tokens %v, want %v", got, want)
	}
}

// TestBrowserNodeBatchFirstToken: the ledger's first-token time for an answer in one body is when
// the tab's first words came, and stays empty when they all came at the end.
func TestBrowserNodeBatchFirstToken(t *testing.T) {
	e, tab, key := relayEnv(t)
	for _, chunked := range []bool{true, false} {
		w := httptest.NewRecorder()
		call := callTab(e, tab, key, w, tabBody(false))
		id := tab.next("req").ReqID
		if chunked {
			e.clock.Advance(2 * time.Second)
			tab.send(chunkFrame(id, "Hello."))
			tab.taken()
		}
		e.clock.Advance(3 * time.Second)
		done := doneFrame(id)
		done["content"] = "Hello."
		tab.send(done)
		waitClosed(t, "the call's end", call.ended)
		if !strings.Contains(w.Body.String(), `"content":"Hello."`) {
			t.Errorf("chunked %v: reply %s", chunked, w.Body)
		}
	}
	rows := tabRows(t, e, tab, 2)
	if a := rows[0]; a.TTFTMS == nil || *a.TTFTMS != 2000 || a.DurationMS != 5000 {
		t.Errorf("words at 2 s: ledger row %+v, want ttft_ms 2000 and duration_ms 5000", a)
	}
	if b := rows[1]; b.TTFTMS != nil || b.DurationMS != 3000 {
		t.Errorf("words at the end alone: ledger row %+v, want no ttft_ms and duration_ms 3000", b)
	}
}

// TestBrowserNodeGoneTabTakesNoCall: a call that picked a tab before it went away, and reaches it
// after, gets its 503 at once.
func TestBrowserNodeGoneTabTakesNoCall(t *testing.T) {
	e, tab, key := relayEnv(t)
	e.gw.browserNodes.mu.Lock()
	node := e.gw.browserNodes.nodes[tab.id]
	e.gw.browserNodes.mu.Unlock()
	callerKey, err := e.st.KeyByHash(t.Context(), hashSecret(key))
	if err != nil {
		t.Fatal(err)
	}

	first := callTab(e, tab, key, httptest.NewRecorder(), tabBody(true))
	tab.next("req")
	e.gw.browserNodes.mu.Lock() // the tab's handler stops here, past the end of its call
	unlock := sync.OnceFunc(e.gw.browserNodes.mu.Unlock)
	defer unlock()
	_ = tab.ws.CloseNow()
	waitClosed(t, "the first call's end", first.ended)

	w, ended := httptest.NewRecorder(), make(chan struct{})
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	go func() {
		defer close(ended)
		e.gw.serveBrowserNodeChat(w, r, node, callerKey, nil, []byte(tabBody(true)))
	}()
	waitClosed(t, "the late call's end", ended)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("the late call got %d %s, want 503", w.Code, w.Body)
	}
}
