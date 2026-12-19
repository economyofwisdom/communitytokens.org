package agent

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestPollEvery: run starts its ticker at RescanEvery, and with RescanEvery 0 starts none.
func TestPollEvery(t *testing.T) {
	for _, every := range []time.Duration{30 * time.Second, 5 * time.Minute, 0} {
		eng, gw := newListEngine(t, "alpha"), newFakeGateway(t)
		env, out, _, _ := rescanEnv(t, gw, eng, "alpha")
		env.RescanEvery = every
		asked := make(chan time.Duration, 1)
		env.Ticker = func(d time.Duration) (<-chan time.Time, func()) {
			asked <- d
			return nil, func() {}
		}
		startRun(t, env)
		gw.next(t)
		waitOut(t, out, "connected: ")
		select {
		case d := <-asked:
			if every == 0 || d != every {
				t.Errorf("RescanEvery %v: ticker every %v", every, d)
			}
		case <-time.After(100 * time.Millisecond):
			if every != 0 {
				t.Errorf("RescanEvery %v: no ticker", every)
			}
		}
	}
}

// TestPollEngineDownSaysOnce: while the engine's model list does not answer, the shared models stay
// and run says so once, not on every tick; when it answers again it says that once and rescans.
func TestPollEngineDownSaysOnce(t *testing.T) {
	eng, gw := newListEngine(t, "alpha", "beta"), newFakeGateway(t)
	env, out, tick, _ := rescanEnv(t, gw, eng, "alpha", "beta")
	startRun(t, env)
	c := gw.next(t)
	eng.down.Store(true)
	ticks(t, eng, tick, 3)
	const down = "rescan: could not read the engine's models, so the shared models stay as they were"
	waitOut(t, out, down)
	if n := strings.Count(out.String(), down); n != 1 {
		t.Fatalf("said the engine was down %d times over 3 ticks, want 1", n)
	}
	noHello(t, c)
	eng.down.Store(false)
	eng.set("alpha")
	tick <- time.Now()
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha"}) {
		t.Fatalf("after the engine answers again: card %v", got)
	}
	waitOut(t, out, "rescan: the engine's models can be read again")
}
