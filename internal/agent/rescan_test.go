package agent

import (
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

	"github.com/past5/communitytokens.org/internal/proto"
)

// listEngine is an OpenAI-compatible engine whose model list a test changes, as a model manager
// that loads and unloads models does. A chat whose message is "hold" waits for release. While
// gone, it closes every connection unanswered, as a stopped engine's port does.
type listEngine struct {
	srv     *httptest.Server
	mu      sync.Mutex
	models  []string
	held    chan struct{} // a "hold" chat has started
	release chan struct{}
	lists   atomic.Int32 // model list reads so far
	down    atomic.Bool  // the model list answers 503
	gone    atomic.Bool  // every request finds the connection closed
	auths   []string     // every request's Authorization header, under mu
}

func newListEngine(t *testing.T, models ...string) *listEngine {
	e := &listEngine{models: models, held: make(chan struct{}, 4), release: make(chan struct{})}
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		e.auths = append(e.auths, r.Method+" "+r.URL.Path+": "+r.Header.Get("Authorization"))
		e.mu.Unlock()
		if e.gone.Load() {
			if r.URL.Path == "/v1/models" {
				defer e.lists.Add(1)
			}
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
				}
			}
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			defer e.lists.Add(1)
			if e.down.Load() {
				http.Error(w, "loading", http.StatusServiceUnavailable)
				return
			}
			e.mu.Lock()
			data := []map[string]string{} // an engine with none loaded lists [], not null
			for _, m := range e.models {
				data = append(data, map[string]string{"id": m, "object": "model"})
			}
			e.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), `"hold"`) {
				e.held <- struct{}{}
				<-e.release
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(e.srv.Close)
	return e
}

func (e *listEngine) set(models ...string) {
	e.mu.Lock()
	e.models = models
	e.mu.Unlock()
}

// rescanEnv is a test environment that polls on a ticker the test drives: each send on the
// returned channel is one --rescan-every tick. Its wait before a later hello passes at once and is
// recorded.
func rescanEnv(t *testing.T, gw *fakeGateway, eng *listEngine, models ...string) (Env, *syncBuf, chan time.Time, func() []time.Duration) {
	env, out := newTestEnv(t, "")
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, models...)
	tick := make(chan time.Time, 1)
	env.RescanEvery = 30 * time.Second
	env.Ticker = func(time.Duration) (<-chan time.Time, func()) { return tick, func() {} }
	env.PingEvery = time.Hour
	var mu sync.Mutex
	var waits []time.Duration
	env.After = func(d time.Duration) <-chan time.Time {
		if d == time.Hour {
			return time.After(d)
		}
		mu.Lock()
		waits = append(waits, d)
		mu.Unlock()
		c := make(chan time.Time, 1)
		c <- time.Now()
		return c
	}
	return env, out, tick, func() []time.Duration { mu.Lock(); defer mu.Unlock(); return slices.Clone(waits) }
}

// ticks sends n ticks and waits until the engine has had n more model list reads than it had, so
// every rescan before the last one has finished.
func ticks(t *testing.T, eng *listEngine, tick chan time.Time, n int32) {
	t.Helper()
	want := eng.lists.Load() + n
	for range n {
		tick <- time.Now()
	}
	waitFor(t, "model list reads", func() bool { return eng.lists.Load() >= want })
}

// noHello fails if c gets a later hello soon.
func noHello(t *testing.T, c *gwConn) {
	t.Helper()
	select {
	case f := <-c.frames:
		if f.T == "hello" {
			t.Fatalf("unexpected hello %+v", f.Card.Models)
		}
	case <-time.After(100 * time.Millisecond):
	}
}

// nextHello waits for a later hello on c and returns its models' names.
func nextHello(t *testing.T, c *gwConn) []string {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case f := <-c.frames:
			if f.T == "hello" {
				return modelNames(f.Card.Models)
			}
		case <-timeout:
			t.Fatal("no later hello")
		}
	}
}

func chatStatus(t *testing.T, c *gwConn, id uint64, model string) (int, string) {
	t.Helper()
	a := c.do(id, "POST", "/v1/chat/completions", chatJSON(model, "hi", false))
	return a.head.Status, a.body()
}

// TestRescanWithdrawsAndReturns: after a tick, a shared model the engine no longer lists leaves
// the card and its calls get the agent's 400 with the reason; when the engine lists it again, it
// returns. The agent refuses withdrawn models itself, so a gateway that ignores a later hello
// (one older than hello replacing the card) still relays no call for them to the engine.
func TestRescanWithdrawsAndReturns(t *testing.T) {
	eng, gw := newListEngine(t, "alpha", "beta"), newFakeGateway(t)
	env, out, rescan, waits := rescanEnv(t, gw, eng, "alpha", "beta")
	startRun(t, env)
	c := gw.next(t)
	if got := modelNames(c.hello.Card.Models); !slices.Equal(got, []string{"alpha", "beta"}) {
		t.Fatalf("opening card %v", got)
	}

	eng.set("alpha")
	rescan <- time.Now()
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha"}) {
		t.Fatalf("after withdraw: card %v", got)
	}
	waitOut(t, out, "beta is no longer served; withdrawn")
	if s, b := chatStatus(t, c, 1, "beta"); s != 400 || !strings.Contains(b, "model not shared: beta") {
		t.Fatalf("withdrawn model: %d %q", s, b)
	}
	if s, _ := chatStatus(t, c, 2, "alpha"); s != 200 {
		t.Fatalf("kept model: %d", s)
	}

	eng.set("alpha", "beta")
	rescan <- time.Now()
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha", "beta"}) {
		t.Fatalf("after return: card %v", got)
	}
	if s, _ := chatStatus(t, c, 3, "beta"); s != 200 {
		t.Fatalf("returned model: %d", s)
	}
	for _, w := range waits() { // each later hello waits out the gateway's spacing, no longer
		if w <= 0 || w > cardEvery {
			t.Fatalf("waited %v before a later hello", w)
		}
	}
}

// TestRescanKeepsUnpicked: a model the engine starts serving that the configuration does not name
// stays unshared, and an unchanged set sends no hello and logs nothing, so polling stays quiet.
func TestRescanKeepsUnpicked(t *testing.T) {
	eng, gw := newListEngine(t, "alpha"), newFakeGateway(t)
	env, out, rescan, _ := rescanEnv(t, gw, eng, "alpha")
	startRun(t, env)
	c := gw.next(t)
	waitOut(t, out, "connected: ")
	before := out.String()
	eng.set("alpha", "gamma")
	ticks(t, eng, rescan, 2)
	if s, _ := chatStatus(t, c, 1, "gamma"); s != 400 {
		t.Fatalf("unpicked model: %d", s)
	}
	noHello(t, c)
	if after := strings.TrimPrefix(out.String(), before); strings.Contains(after, "rescan") {
		t.Fatalf("an unchanged rescan logged %q", after)
	}
}

// TestRescanInFlightFinishes: a call already relayed for a model that is then withdrawn finishes.
func TestRescanInFlightFinishes(t *testing.T) {
	eng, gw := newListEngine(t, "alpha", "beta"), newFakeGateway(t)
	env, _, rescan, _ := rescanEnv(t, gw, eng, "alpha", "beta")
	startRun(t, env)
	c := gw.next(t)
	c.send(proto.Frame{T: "req", ID: 7, Method: "POST", Path: "/v1/chat/completions",
		Body: []byte(chatJSON("beta", "hold", false)), Header: map[string]string{"Content-Type": "application/json"}})
	<-eng.held
	eng.set("alpha")
	rescan <- time.Now()
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha"}) {
		t.Fatalf("card %v", got)
	}
	close(eng.release)
	if a := c.collect(7); a.head.Status != 200 || a.last.T != "end" {
		t.Fatalf("in-flight call: %+v %q %+v", a.head, a.body(), a.last)
	}
}

// TestRescanNoneLeft: with every shared model withdrawn the box stays connected with no models,
// says so, and takes them back when they return.
func TestRescanNoneLeft(t *testing.T) {
	eng, gw := newListEngine(t, "alpha"), newFakeGateway(t)
	env, out, rescan, _ := rescanEnv(t, gw, eng, "alpha")
	startRun(t, env)
	c := gw.next(t)
	eng.set()
	rescan <- time.Now()
	if got := nextHello(t, c); len(got) != 0 {
		t.Fatalf("card %v", got)
	}
	waitOut(t, out, "none until a shared model is served again")
	eng.set("alpha")
	rescan <- time.Now()
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha"}) {
		t.Fatalf("card %v", got)
	}
	if n := gw.dials.Load(); n != 1 {
		t.Fatalf("%d dials, want 1", n)
	}
}

// TestRunStartsWithNoModels: run starts and goes online when the engine has none of the
// configured models loaded, says why, and shares a model that loads later on the next rescan.
func TestRunStartsWithNoModels(t *testing.T) {
	eng, gw := newListEngine(t), newFakeGateway(t)
	env, out, rescan, _ := rescanEnv(t, gw, eng, "alpha")
	startRun(t, env)
	c := gw.next(t)
	waitOut(t, out, "has none of the shared models (alpha); the box goes online with no models")
	if s, b := chatStatus(t, c, 1, "alpha"); s != 400 || !strings.Contains(b, "model not shared: alpha") {
		t.Fatalf("before it loads: %d %q", s, b)
	}
	eng.set("alpha")
	rescan <- time.Now()
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha"}) {
		t.Fatalf("card %v", got)
	}
	if s, b := chatStatus(t, c, 2, "alpha"); s != 200 {
		t.Fatalf("after it loads: %d %q", s, b)
	}
}

// TestRescanSendsEngineKey: every request a rescan makes, the list read and the detection of a
// model that returns, carries the engine key (ADR 0022).
func TestRescanSendsEngineKey(t *testing.T) {
	eng, gw := newListEngine(t, "alpha"), newFakeGateway(t)
	env, _, rescan, _ := rescanEnv(t, gw, eng, "alpha", "beta")
	env.EngineKey = testEngineKey
	startRun(t, env)
	c := gw.next(t)
	eng.set("alpha", "beta")
	rescan <- time.Now()
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha", "beta"}) {
		t.Fatalf("card %v", got)
	}
	eng.mu.Lock()
	defer eng.mu.Unlock()
	for _, a := range eng.auths {
		if !strings.HasSuffix(a, ": Bearer "+testEngineKey) {
			t.Errorf("engine request without the key: %s", a)
		}
	}
}

// TestRescanReportsModelsChanged: with --events json, each rescan that changes the shared models
// writes models_changed with the models shared now, [] for none, in place of its human lines. A
// rescan that changes nothing writes none.
func TestRescanReportsModelsChanged(t *testing.T) {
	eng, gw := newListEngine(t, "alpha", "beta"), newFakeGateway(t)
	env, out, rescan, _ := rescanEnv(t, gw, eng, "alpha", "beta")
	evs := withEvents(&env)
	startRun(t, env)
	c := gw.next(t)
	waitType(t, evs, "connected", 1)
	ticks(t, eng, rescan, 1)

	for i, want := range [][]string{{"alpha"}, {}, {"alpha", "beta"}} {
		eng.set(want...)
		rescan <- time.Now()
		if got := nextHello(t, c); !slices.Equal(got, want) {
			t.Fatalf("change %d: card %v, want %v", i+1, got, want)
		}
		if mc := waitType(t, evs, "models_changed", i+1); !sameList(mc["models"], want...) {
			t.Fatalf("change %d: models_changed %v, want models %v", i+1, mc, want)
		}
	}
	ticks(t, eng, rescan, 2)
	if got := ofType(t, evs, "models_changed"); len(got) != 3 {
		t.Errorf("%d models_changed lines for 3 changes and 3 quiet ticks: %v", len(got), got)
	}
	for _, line := range []string{"is no longer served; withdrawn", "is served again; shared"} {
		if strings.Contains(out.String(), line) {
			t.Errorf("Out holds the human line %q as well as the JSON line:\n%s", line, out)
		}
	}
}

// TestRescanReportsEngineLost: a rescan that cannot reach the engine writes engine_lost once, over
// several ticks and a call that finds it gone too, and the next rescan that reaches it writes
// engine_detected with the models shared then. A model list the engine answers with an error, as
// one that is loading does, comes from an engine that is up, so it writes neither.
func TestRescanReportsEngineLost(t *testing.T) {
	eng, gw := newListEngine(t, "alpha"), newFakeGateway(t)
	env, _, rescan, _ := rescanEnv(t, gw, eng, "alpha", "beta")
	evs := withEvents(&env)
	startRun(t, env)
	c := gw.next(t)
	waitType(t, evs, "connected", 1)

	eng.down.Store(true)
	ticks(t, eng, rescan, 1)
	if got := ofType(t, evs, "engine_lost"); len(got) != 0 {
		t.Errorf("a model list answered 503 wrote engine_lost: %v", got)
	}
	eng.down.Store(false)
	eng.gone.Store(true)
	ticks(t, eng, rescan, 1)
	lost := waitType(t, evs, "engine_lost", 1)
	if lost["engine_url"] != eng.srv.URL || lost["reason"] != "a rescan could not reach the engine" {
		t.Errorf("engine_lost %v", lost)
	}
	ticks(t, eng, rescan, 2)
	if a := c.do(1, "POST", "/v1/chat/completions", chatJSON("alpha", "hi", false)); a.last.T != "error" {
		t.Fatalf("chat with the engine gone: %+v", a)
	}
	waitType(t, evs, "call", 1)
	if got := ofType(t, evs, "engine_lost"); len(got) != 1 {
		t.Errorf("%d engine_lost lines for one outage: %v", len(got), got)
	}

	eng.gone.Store(false)
	eng.set("alpha", "beta")
	rescan <- time.Now()
	back := waitType(t, evs, "engine_detected", 2)
	if e, _ := back["engine"].(map[string]any); e["url"] != eng.srv.URL || !sameList(back["models"], "alpha", "beta") {
		t.Errorf("engine_detected after engine_lost %v", back)
	}
	if got := ofType(t, evs, "engine_detected"); len(got) != 2 {
		t.Errorf("%d engine_detected lines, want 2: %v", len(got), got)
	}
}
