package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
)

// nextLoaded waits for the agent's next "loaded" frame and returns the models it names.
func (c *gwConn) nextLoaded(t *testing.T) []string {
	t.Helper()
	select {
	case l := <-c.loaded:
		return l
	case <-time.After(5 * time.Second):
		t.Fatal("no loaded frame from the agent")
	}
	return nil
}

// noLoaded fails when a "loaded" frame comes within quiet.
func (c *gwConn) noLoaded(t *testing.T, quiet time.Duration) {
	t.Helper()
	select {
	case l := <-c.loaded:
		t.Fatalf("a loaded frame with nothing changed: %v", l)
	case <-time.After(quiet):
	}
}

// TestPreloadsFirstSharedModelAtStart: with preload on, once the gateway has welcomed the agent,
// the agent sends Ollama one POST /api/generate for the box's first shared model, carrying the
// keep-alive and no prompt, and prints one line. The other shared model is left to load when a call
// needs it.
func TestPreloadsFirstSharedModelAtStart(t *testing.T) {
	eng, gw := newStubEngine(t), newFakeGateway(t)
	env, out := newTestEnv(t, "")
	env.KeepAlive, env.Preload = DefaultKeepAlive, true
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b", "qwen2.5:0.5b")
	stop := startRun(t, env)
	gw.next(t)
	gens := eng.waitGens(t, 1)
	if want := map[string]any{"model": "qwen4:35b-a3b", "keep_alive": "30m0s"}; !reflect.DeepEqual(gens[0], want) {
		t.Fatalf("POST /api/generate %v, want %v", gens[0], want)
	}
	const line = "qwen4:35b-a3b: asked Ollama to load it ahead of calls and keep it loaded for 30 minutes\n"
	waitOut(t, out, line)
	waitOut(t, out, "qwen4:35b-a3b: loads once connected and stays loaded while idle (--no-preload turns this off)\n")
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if gens := eng.genList(t); len(gens) != 1 {
		t.Fatalf("POST /api/generate %v, want one, for qwen4:35b-a3b", gens)
	}
	o := out.String()
	if c, p := strings.Index(o, "connected: sevslaptop is online"), strings.Index(o, line); c < 0 || p < c {
		t.Fatalf("the preload came before the gateway welcomed the agent:\n%s", o)
	}
}

// TestPreloadWithNoSharedModel: with preload on, run on Ollama with none of the configured models
// served, or with none configured, goes online with no models and sends no preload.
func TestPreloadWithNoSharedModel(t *testing.T) {
	for name, models := range map[string][]string{"model not served": {"gone:1b"}, "none configured": nil} {
		t.Run(name, func(t *testing.T) {
			eng, gw := newStubEngine(t), newFakeGateway(t)
			env, out := newTestEnv(t, "")
			env.KeepAlive, env.Preload = DefaultKeepAlive, true
			saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, models...)
			stop := startRun(t, env)
			if c := gw.next(t); len(c.hello.Card.Models) != 0 {
				t.Fatalf("opening card %+v", c.hello.Card.Models)
			}
			waitOut(t, out, "connected: ")
			if err := stop(); err != nil {
				t.Fatal(err)
			}
			if gens := eng.genList(t); len(gens) != 0 {
				t.Fatalf("POST /api/generate %v with no shared model", gens)
			}
		})
	}
}

// TestNoPreload: the agent sends no preload with --keep-alive 0, with --no-preload (Preload off),
// or to an engine other than Ollama, whose OpenAI-compatible API takes no keep-alive. The engine
// other than Ollama also gets no read of Ollama's loaded models.
func TestNoPreload(t *testing.T) {
	for _, tc := range []struct {
		name      string
		keepAlive time.Duration
		preload   bool
	}{
		{"keep-alive 0", 0, true},
		{"no-preload", DefaultKeepAlive, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng, gw := newStubEngine(t), newFakeGateway(t)
			env, out := newTestEnv(t, "")
			env.KeepAlive, env.Preload = tc.keepAlive, tc.preload
			saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b", "qwen2.5:0.5b")
			stop := startRun(t, env)
			c := gw.next(t)
			if a := c.do(1, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "hi", false)); a.head.Status != 200 {
				t.Fatalf("chat: %+v %q", a.head, a.body())
			}
			c.nextLoaded(t) // the agent is past its start
			pause(t.Context(), 100*time.Millisecond)
			if err := stop(); err != nil {
				t.Fatal(err)
			}
			if gens := eng.genList(t); len(gens) != 0 || strings.Contains(out.String(), "ahead of calls") ||
				strings.Contains(out.String(), "loads once connected") {
				t.Fatalf("POST /api/generate %v\n%s", gens, out)
			}
		})
	}
	for _, tc := range []struct{ kind, model string }{{"vllm", "qwen2.5-7b"}, {"llama", "llama-3.1-8b"}} {
		t.Run(tc.kind, func(t *testing.T) {
			eng, gw := newOpenAIEngine(t, tc.kind), newFakeGateway(t)
			env, out := newTestEnv(t, "")
			env.KeepAlive, env.Preload = DefaultKeepAlive, true
			saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, tc.model)
			stop := startRun(t, env)
			c := gw.next(t)
			if a := c.do(1, "POST", "/v1/chat/completions", chatJSON(tc.model, "hi", false)); a.head.Status != 200 {
				t.Fatalf("chat: %+v %q", a.head, a.body())
			}
			waitOut(t, out, "request 1 done: 200")
			pause(t.Context(), 100*time.Millisecond)
			if err := stop(); err != nil {
				t.Fatal(err)
			}
			if eng.seen("POST /api/generate") || eng.seen("GET /api/ps") || strings.Contains(out.String(), "ahead of calls") ||
				strings.Contains(out.String(), "loads once connected") {
				eng.mu.Lock()
				defer eng.mu.Unlock()
				t.Fatalf("hits %q\n%s", eng.hits, out)
			}
		})
	}
}

// TestRefreshesLoadedModelsWhileIdle: over 31 idle minutes on the agent's clock, with no call, the
// agent asks Ollama to keep the preloaded model loaded before each keep-alive ends: at the preload,
// then every half keep-alive. qwen2.5, loaded too but not preloaded, gets none. Once Ollama's
// /api/ps no longer lists the preloaded model, the agent sends nothing more, so it never loads a
// model Ollama unloaded.
func TestRefreshesLoadedModelsWhileIdle(t *testing.T) {
	start := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	clock := &afterClock{testClock: testClock{t: start}}
	eng, gw := newStubEngine(t), newFakeGateway(t)
	eng.psCtx.Store(32768) // Ollama lists Qwen4 as loaded, beside qwen2.5
	eng.genClock = clock.Now
	env, out := newTestEnv(t, "")
	env.KeepAlive, env.Preload = DefaultKeepAlive, true
	env.Now, env.WarmAfter = clock.Now, clock.After
	env.Silence = 24 * time.Hour // the clock jumps; the heartbeat must not take that for a silent gateway
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b", "qwen2.5:0.5b")
	stop := startRun(t, env)
	c := gw.next(t)
	eng.waitGens(t, 1)
	for elapsed := time.Duration(0); elapsed < 31*time.Minute; elapsed += 10 * time.Second {
		clock.step(t, 10*time.Second, c.done)
	}
	clock.step(t, 0, c.done) // the last tick's work is done once the agent waits again
	eng.mu.Lock()
	at := slices.Clone(eng.genAt)
	eng.mu.Unlock()
	if models, want := refreshModels(t, eng), []any{"qwen4:35b-a3b", "qwen4:35b-a3b", "qwen4:35b-a3b"}; !reflect.DeepEqual(models, want) {
		t.Fatalf("POST /api/generate for %v at %v, want %v", models, at, want)
	}
	for i, g := range eng.genList(t) {
		if g["keep_alive"] != "30m0s" {
			t.Errorf("POST /api/generate %d: %v", i, g)
		}
	}
	end := clock.Now()
	for i, a := range at {
		until := end
		if i+1 < len(at) {
			until = at[i+1]
		}
		if until.Sub(a) >= DefaultKeepAlive {
			t.Fatalf("POST /api/generate at %v: Ollama's keep-alive ended before the next one (%v, end %v)", at, until, end)
		}
	}
	waitOut(t, out, "qwen4:35b-a3b: asked Ollama to keep it loaded for 30 minutes\n")

	eng.psCtx.Store(0) // Ollama unloaded Qwen4, for another model's call, say
	for elapsed := time.Duration(0); elapsed < 16*time.Minute; elapsed += 10 * time.Second {
		clock.step(t, 10*time.Second, c.done)
	}
	clock.step(t, 0, c.done)
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if gens := eng.genList(t); len(gens) != 3 {
		t.Fatalf("POST /api/generate %v after Ollama unloaded the model, want none after the 3rd", gens)
	}
}

// clockRun starts run on the stub Ollama with the keep-alive and preload as given, the agent's clock
// and its reads of the loaded models on a clock the test moves, and Ollama listing Qwen4 as loaded
// beside qwen2.5.
func clockRun(t *testing.T, preload bool) (*stubEngine, *gwConn, *afterClock, func() error) {
	t.Helper()
	clock := &afterClock{testClock: testClock{t: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}}
	eng, gw := newStubEngine(t), newFakeGateway(t)
	eng.psCtx.Store(32768)
	eng.genClock = clock.Now
	env, _ := newTestEnv(t, "")
	env.KeepAlive, env.Preload = DefaultKeepAlive, preload
	env.Now, env.WarmAfter = clock.Now, clock.After
	env.Silence = 24 * time.Hour // the clock jumps; the heartbeat must not take that for a silent gateway
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b", "qwen2.5:0.5b")
	stop := startRun(t, env)
	return eng, gw.next(t), clock, stop
}

// idleFor moves the agent's clock on by d in steps of 10 s, each once the agent waits for its next
// read of the loaded models, and returns once the last step's work is done.
func idleFor(t *testing.T, clock *afterClock, c *gwConn, d time.Duration) {
	t.Helper()
	for elapsed := time.Duration(0); elapsed < d; elapsed += 10 * time.Second {
		clock.step(t, 10*time.Second, c.done)
	}
	clock.step(t, 0, c.done)
}

// TestRefreshAfterReloadFollowingUnload: once Ollama has unloaded the preloaded model, a call
// through /v1 that loads it again gets one refresh at once. Ollama then keeps the model for the
// keep-alive, where a call through /v1 alone keeps it for Ollama's own 5 minutes. This holds whether
// the model's last keep-alive came from the preload or from an idle refresh.
func TestRefreshAfterReloadFollowingUnload(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before time.Duration // idle time before Ollama unloads the model
		sent   int           // POST /api/generate by then: the preload and the idle refreshes
	}{
		{"after the preload", time.Minute, 1},
		{"after an idle refresh", 16 * time.Minute, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng, c, clock, stop := clockRun(t, true)
			eng.waitGens(t, 1)
			c.nextLoaded(t) // both models
			idleFor(t, clock, c, tc.before)
			if gens := eng.genList(t); len(gens) != tc.sent {
				t.Fatalf("POST /api/generate %v before the unload, want %d", gens, tc.sent)
			}
			eng.psCtx.Store(0) // Ollama unloads Qwen4, for another model's call, say
			clock.step(t, 10*time.Second, c.done)
			if got := c.nextLoaded(t); !reflect.DeepEqual(got, []string{"qwen2.5:0.5b"}) {
				t.Fatalf("loaded after the unload %v, want [qwen2.5:0.5b]", got)
			}
			idleFor(t, clock, c, 2*time.Minute)

			eng.psCtx.Store(32768) // the call through /v1 loads it again
			reload := clock.Now()
			if a := c.do(1, "POST", "/v1/chat/completions", qwen4ViaV1); a.head.Status != 200 || a.last.T != "end" {
				t.Fatalf("through /v1: head %+v last %+v body %q", a.head, a.last, a.body())
			}
			idleFor(t, clock, c, 5*time.Minute-10*time.Second) // within Ollama's own 5 minutes
			if err := stop(); err != nil {
				t.Fatal(err)
			}
			eng.mu.Lock()
			at := slices.Clone(eng.genAt)
			eng.mu.Unlock()
			gens := eng.genList(t)
			var after []map[string]any
			for i, a := range at {
				if !a.Before(reload) {
					after = append(after, gens[i])
				}
			}
			if want := []map[string]any{{"model": "qwen4:35b-a3b", "keep_alive": "30m0s"}}; !reflect.DeepEqual(after, want) {
				t.Fatalf("POST /api/generate at %v, %v after the reload at %v; want %v", at, after, reload, want)
			}
		})
	}
}

// TestPreloadAfterReconnect: a later connection preloads the first shared model again when Ollama
// lists no model at all, as after a sleep that outlasted the keep-alive. When Ollama lists another
// model, the agent leaves the first one unloaded: loading it could push that one out.
func TestPreloadAfterReconnect(t *testing.T) {
	for _, tc := range []struct {
		name    string
		nothing bool // Ollama lists no model; otherwise it lists qwen2.5
		want    int  // POST /api/generate in all
	}{
		{"nothing loaded", true, 2},
		{"another model loaded", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng, gw := newStubEngine(t), newFakeGateway(t)
			env, out := newTestEnv(t, "")
			env.KeepAlive, env.Preload = DefaultKeepAlive, true
			env.Sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
			saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b", "qwen2.5:0.5b")
			stop := startRun(t, env)
			c1 := gw.next(t)
			eng.waitGens(t, 1)
			waitOut(t, out, "qwen4:35b-a3b: asked Ollama to load it ahead of calls and keep it loaded for 30 minutes\n")
			c1.nextLoaded(t)

			eng.psSmall.Store(tc.nothing) // Qwen4 is not listed either: psCtx is 0
			_ = c1.ws.CloseNow()
			c2 := gw.next(t)
			c2.nextLoaded(t) // the new connection's first read is done
			if tc.nothing {
				gens := eng.waitGens(t, 2)
				if want := map[string]any{"model": "qwen4:35b-a3b", "keep_alive": "30m0s"}; !reflect.DeepEqual(gens[1], want) {
					t.Fatalf("POST /api/generate %v, want %v", gens[1], want)
				}
			}
			pause(t.Context(), 100*time.Millisecond)
			if err := stop(); err != nil {
				t.Fatal(err)
			}
			if gens := eng.genList(t); len(gens) != tc.want {
				t.Fatalf("POST /api/generate %v, want %d\n%s", gens, tc.want, out)
			}
		})
	}
}

// TestNoPreloadNoIdleRefresh: with --no-preload the agent sends no idle refresh either. Over 31 idle
// minutes, with Ollama listing the first shared model as loaded, no POST /api/generate goes out.
func TestNoPreloadNoIdleRefresh(t *testing.T) {
	eng, c, clock, stop := clockRun(t, false)
	c.nextLoaded(t)
	idleFor(t, clock, c, 31*time.Minute)
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if gens := eng.genList(t); len(gens) != 0 {
		t.Fatalf("POST /api/generate %v with --no-preload, want none", gens)
	}
}

// TestReportsLoadedModels: the agent tells the gateway which shared models Ollama has loaded, in a
// "loaded" frame: once connected, after a call, and on its interval, each time the set changes,
// and never a model it does not share. With nothing changed it sends none.
func TestReportsLoadedModels(t *testing.T) {
	clock := &afterClock{testClock: testClock{t: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}}
	eng, gw := newStubEngine(t), newFakeGateway(t)
	env, _ := newTestEnv(t, "")
	env.KeepAlive = DefaultKeepAlive
	env.Now, env.WarmAfter = clock.Now, clock.After
	env.Silence = 24 * time.Hour
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b", "qwen2.5:0.5b")
	stop := startRun(t, env)
	c := gw.next(t)
	if got := c.nextLoaded(t); !reflect.DeepEqual(got, []string{"qwen2.5:0.5b"}) {
		t.Fatalf("loaded at start %v, want [qwen2.5:0.5b]", got)
	}

	eng.psCtx.Store(32768) // the call loads Qwen4
	if a := c.do(1, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "hi", false)); a.head.Status != 200 {
		t.Fatalf("chat: %+v %q", a.head, a.body())
	}
	if got := c.nextLoaded(t); !reflect.DeepEqual(got, []string{"qwen4:35b-a3b", "qwen2.5:0.5b"}) {
		t.Fatalf("loaded after the call %v, want both, in card order", got)
	}

	reads := eng.count("GET /api/ps")
	if a := c.do(2, "POST", "/v1/chat/completions", chatJSON("qwen4:35b-a3b", "hi", false)); a.head.Status != 200 {
		t.Fatalf("chat: %+v %q", a.head, a.body())
	}
	waitFor(t, "a read of the loaded models after the call", func() bool { return eng.count("GET /api/ps") > reads })
	c.noLoaded(t, 100*time.Millisecond)

	eng.psCtx.Store(0) // Ollama unloads Qwen4 while the box is idle
	clock.step(t, 10*time.Second, c.done)
	if got := c.nextLoaded(t); !reflect.DeepEqual(got, []string{"qwen2.5:0.5b"}) {
		t.Fatalf("loaded after 10 idle seconds %v, want [qwen2.5:0.5b]", got)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}

	// A box that shares Qwen4 alone reports nothing loaded while Ollama has only qwen2.5 loaded.
	eng2, gw2 := newStubEngine(t), newFakeGateway(t)
	env2, _ := newTestEnv(t, "")
	saveTestConfig(t, env2, gw2.srv.URL, eng2.srv.URL, "qwen4:35b-a3b")
	startRun(t, env2)
	if got := gw2.next(t).nextLoaded(t); len(got) != 0 {
		t.Fatalf("loaded %v from a box that does not share it", got)
	}
}

// TestAutoRunsLoadedModel: through the gateway's own handlers, a pool chat for "auto" runs the
// shared model the agent reports Ollama has loaded, Qwen4, though it is the larger: the loaded
// report reaches the gateway and the router reads it. When Ollama has the other model loaded
// instead, "auto" follows; with nothing loaded it takes the smaller model, qwen2.5, though the
// card lists Qwen4 first.
func TestAutoRunsLoadedModel(t *testing.T) {
	eng, gw := newStubEngine(t), newTestGateway(t)
	eng.psCtx.Store(32768)
	eng.psSmall.Store(true) // Ollama has Qwen4 loaded and not qwen2.5
	env, _ := newTestEnv(t, "")
	env.KeepAlive = DefaultKeepAlive
	saveTestConfig(t, env, gw.srv.URL, eng.srv.URL, "qwen4:35b-a3b", "qwen2.5:0.5b")
	sum := sha256.Sum256([]byte("ctt_test"))
	if err := gw.st.InsertBox(t.Context(), store.Box{Name: "sevslaptop", TokenHash: hex.EncodeToString(sum[:]), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	go func() { // the stub notes each chat it starts; nothing here waits for one
		for {
			select {
			case <-eng.started:
			case <-t.Context().Done():
				return
			}
		}
	}()
	startRun(t, env)
	_, kb := gw.call(t, "POST", "/api/keys", map[string]any{"accept": true})
	var key struct{ Key string }
	if err := json.Unmarshal(kb, &key); err != nil || key.Key == "" {
		t.Fatalf("key: %s", kb)
	}
	auto := func() string {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, gw.srv.URL+"/v1/chat/completions",
			strings.NewReader(`{"model":"auto","stream":false,"messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Authorization", "Bearer "+key.Key)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			return fmt.Sprintf("%d %s", resp.StatusCode, b)
		}
		return resp.Header.Get("X-CT-Model")
	}
	follows := func(want string) { // a call every 50 ms keeps within the key's 120 calls a minute
		t.Helper()
		var got string
		for deadline := time.Now().Add(5 * time.Second); ; pause(t.Context(), 50*time.Millisecond) {
			if got = auto(); got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("auto ran %q, want %s", got, want)
			}
		}
	}
	follows("qwen4:35b-a3b")
	eng.mu.Lock()
	last := eng.bodies[len(eng.bodies)-1]
	eng.mu.Unlock()
	if !bytes.Contains(last, []byte(`"model":"qwen4:35b-a3b"`)) {
		t.Fatalf("the engine ran %s", last)
	}

	eng.psCtx.Store(0)
	eng.psSmall.Store(false) // Ollama now has qwen2.5 loaded and not Qwen4
	follows("qwen2.5:0.5b")
	eng.psSmall.Store(true) // and then nothing: the smaller model
	follows("qwen2.5:0.5b")
	for range 3 {
		if got := auto(); got != "qwen2.5:0.5b" {
			t.Fatalf("auto ran %q with nothing loaded, want the smaller qwen2.5:0.5b", got)
		}
	}
}
