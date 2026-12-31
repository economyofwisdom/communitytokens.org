package agent

import (
	"bytes"
	"context"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
)

const pausedLine = "paused by ct-agent pause; resume with: ct-agent resume"

// command runs Pause or Resume beside the agent, and returns what it printed.
func (h *hoursRun) command(do func(context.Context, Env) error) string {
	h.t.Helper()
	return runCommand(h.t, h.env, do)
}

func runCommand(t *testing.T, env Env, do func(context.Context, Env) error) string {
	t.Helper()
	out := &syncBuf{}
	env.Out = out
	if err := do(t.Context(), env); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// wantManual checks the avail of ct-agent pause, which knows no time it ends.
func (h *hoursRun) wantManual(what string, a *proto.Avail, spec string) {
	h.t.Helper()
	if a == nil || a.State != proto.StatePaused || a.Reason != proto.ReasonManual || a.Until != nil ||
		(spec == "") != (a.Schedule == nil) || a.Schedule != nil && a.Schedule.Spec != spec {
		h.t.Errorf("%s: avail %+v, want paused by hand with no time and the hours %q", what, a, spec)
	}
}

func (h *hoursRun) wantPaused(what string) {
	h.t.Helper()
	a := h.chat()
	if a.head.Status != 503 || !strings.Contains(a.body(), "box is paused by its owner") || a.head.Header["Retry-After"] != "30" || a.last.T != "end" {
		h.t.Errorf("%s: %+v %s, want 503 with Retry-After 30", what, a.head, a.body())
	}
}

// TestPauseFollowed (#260): a running agent takes up pause and resume within seconds, on one connection.
func TestPauseFollowed(t *testing.T) {
	h := startHours(t, "", noon)
	h.wantServed("a call before", h.chat())
	h.command(Pause)
	h.pass(time.Second)
	h.noAvail("a second later")
	h.pass(time.Second)
	h.wantManual("paused", h.nextAvail(), "")
	h.wantPaused("a call while paused")
	waitOut(t, h.out, pausedLine)
	h.pass(48 * time.Hour)
	h.noAvail("two days on")
	h.wantPaused("a call two days on")
	h.command(Resume)
	h.pass(2 * time.Second)
	h.wantAvail("resumed", h.nextAvail(), proto.StateServing, time.Time{}, "", "")
	h.wantServed("a call after resume", h.chat())
	waitOut(t, h.out, "serving again\n")
	if n := h.gw.dials.Load(); n != 1 {
		t.Errorf("%d connections, want the one", n)
	}
}

// TestPauseInClosedHours: the pause and the hours hold the box each on its own. Resume in closed hours
// leaves it paused by them, and hours that begin leave a box paused by hand as it is.
func TestPauseInClosedHours(t *testing.T) {
	const zone = "America/Denver"
	h := startHours(t, nights, noon)
	h.command(Pause)
	h.pass(2 * time.Second)
	h.wantManual("paused at noon", h.nextAvail(), nights)
	h.wantPaused("a call at noon")
	if said := h.command(Resume); !strings.Contains(said, "outside its sharing hours, so it stays paused until they begin again: Tue 18:00.") {
		t.Errorf("resume in closed hours said %q", said)
	}
	h.pass(2 * time.Second)
	h.wantAvail("resumed at noon", h.nextAvail(), proto.StatePaused, h.at(5, 18), nights, zone)
	h.wantRefused("a call after resume", h.chat(), "21596")

	h.command(Pause)
	h.pass(2 * time.Second)
	h.wantManual("paused again", h.nextAvail(), nights)
	h.pass(7 * time.Hour) // the hours began at 18:00
	h.noAvail("in the hours")
	h.wantPaused("a call in the hours")
	h.command(Resume)
	h.pass(2 * time.Second)
	h.wantAvail("resumed in the hours", h.nextAvail(), proto.StateServing, h.at(6, 8), nights, zone)
	h.wantServed("a call then", h.chat())
}

// TestPauseLetsCallsFinish: a pause cuts no call in flight, however long it runs. Sharing hours that end
// meanwhile give it their two minutes.
func TestPauseLetsCallsFinish(t *testing.T) {
	t.Run("no cut", func(t *testing.T) {
		h := startHours(t, "", noon)
		id := h.holdChat()
		h.command(Pause)
		h.pass(2 * time.Second)
		h.wantManual("paused", h.nextAvail(), "")
		h.pass(2 * time.Hour)
		h.pass(2 * time.Hour)
		h.front.unhold()
		h.wantServed("the call", h.c.collect(id))
	})
	t.Run("the hours end", func(t *testing.T) {
		h := startHours(t, nights, morning)
		id := h.holdChat()
		h.command(Pause)
		h.pass(2 * time.Second)
		h.wantManual("paused", h.nextAvail(), nights)
		h.pass(58 * time.Second) // 08:00
		h.pass(2 * time.Minute)
		if a := h.c.collect(id); a.last.T != "error" || a.last.Reason != proto.ReasonSchedule {
			t.Errorf("the call: %+v, want it ended for the schedule", a.last)
		}
		h.noAvail("the hours of a box paused by hand")
	})
}

// TestPauseSurvivesRestart: a run on a paused box starts paused, says so in its hello and says how to
// resume. The pause holds over a new connection.
func TestPauseSurvivesRestart(t *testing.T) {
	h := startHours(t, "", noon)
	h.command(Pause)
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	from := len(h.out.String())
	startRun(t, h.env)
	h.c = h.gw.next(t)
	h.wantManual("the hello of the next run", h.c.hello.Avail, "")
	h.wantPaused("a call to it")
	waitFor(t, "the line on how to resume", func() bool { return strings.Contains(h.out.String()[from:], pausedLine) })
	_ = h.c.ws.CloseNow()
	h.c = h.gw.next(t)
	h.wantManual("connected again", h.c.hello.Avail, "")
	h.command(Resume)
	h.pass(2 * time.Second)
	h.wantAvail("resumed", h.nextAvail(), proto.StateServing, time.Time{}, "", "")
	h.wantServed("a call after resume", h.chat())
}

// TestPauseUnloadsAndResumePreloads: a pause gives the memory back as the end of the hours does, and
// resume preloads again.
func TestPauseUnloadsAndResumePreloads(t *testing.T) {
	h := startHours(t, "", noon, func(e *Env) {
		e.KeepAlive, e.Preload = DefaultKeepAlive, true
		e.WarmAfter = func(time.Duration) <-chan time.Time { return nil }
	})
	waitOut(t, h.out, big+": asked Ollama to load it ahead of calls")
	h.command(Pause)
	h.pass(2 * time.Second)
	h.nextAvail()
	waitOut(t, h.out, big+": asked Ollama to unload it while the box is paused\n")
	h.eng.psCtx.Store(0)
	h.eng.psSmall.Store(true)
	h.command(Resume)
	h.pass(2 * time.Second)
	var keeps []any
	for _, g := range h.eng.waitGens(t, 3) {
		keeps = append(keeps, g["model"], g["keep_alive"])
	}
	if want := []any{big, "30m0s", big, "0s", big, "30m0s"}; !slices.Equal(keeps, want) {
		t.Errorf("asked Ollama %v, want %v", keeps, want)
	}
}

// TestPauseSeenAtTheFullRead: an edit that leaves the file's time and size alone still counts at the read
// every 30 seconds.
func TestPauseSeenAtTheFullRead(t *testing.T) {
	h := startHours(t, "Mo-Fr 18:00-08:00", noon)
	before, err := os.Stat(h.env.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	h.setHours("Mo-Fr 19:00-08:00")
	if err := os.Chtimes(h.env.ConfigPath, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	h.pass(28 * time.Second)
	h.noAvail("before the full read")
	h.pass(2 * time.Second)
	h.wantAvail("at it", h.nextAvail(), proto.StatePaused, h.at(5, 19), "Mo-Fr 19:00-08:00", "America/Denver")
	h.clock.tmu.Lock()
	defer h.clock.tmu.Unlock()
	if n := len(h.clock.timers); n != 1 || h.clock.timers[0].at.Sub(h.clock.Now()) != editedEvery {
		t.Errorf("%d waits, the first until %v at %v, want one of %s: the agent must not spin", n, h.clock.timers[0].at, h.clock.Now(), editedEvery)
	}
}

// TestPauseKeepsSettings: pause sets one field and resume clears it. Every other setting stays, with no
// engine and no gateway to reach. A second pause or resume writes nothing.
func TestPauseKeepsSettings(t *testing.T) {
	env, _ := newTestEnv(t, "")
	want := Config{Server: deadEngine, Box: "sevslaptop", Token: "ctt_test", TokenFromSupervisor: true,
		Models: []string{"qwen4:35b-a3b"}, ShareAll: true, EngineBaseURL: deadEngine, AllowTools: true,
		AllowEndpoints: []string{"chat"}, VouchedOnly: true, Online: nights, Paused: true}
	v := reflect.ValueOf(want)
	for i := range v.NumField() {
		if v.Field(i).IsZero() {
			t.Errorf("Config.%s is empty here, so the test cannot see it change", v.Type().Field(i).Name)
		}
	}
	want.Paused = false
	if err := SaveConfig(env.ConfigPath, want); err != nil {
		t.Fatal(err)
	}
	before := readRaw(t, env.ConfigPath)
	runCommand(t, env, Pause)
	paused := readRaw(t, env.ConfigPath)
	want.Paused = true
	if got := loadTestConfig(t, env); !reflect.DeepEqual(got, want) {
		t.Errorf("after pause: %+v\nwant %+v", got, want)
	}
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	unwritten := func(what string, do func(context.Context, Env) error, says string) {
		t.Helper()
		if err := os.Chtimes(env.ConfigPath, old, old); err != nil {
			t.Fatal(err)
		}
		if said := runCommand(t, env, do); !strings.Contains(said, says) {
			t.Errorf("%s said %q, want %q", what, said, says)
		}
		if fi, err := os.Stat(env.ConfigPath); err != nil || !fi.ModTime().Equal(old) {
			t.Errorf("%s wrote the file", what)
		}
	}
	unwritten("a second pause", Pause, "sevslaptop is paused already.")
	if !bytes.Equal(readRaw(t, env.ConfigPath), paused) {
		t.Error("a second pause changed the file")
	}
	runCommand(t, env, Resume)
	if after := readRaw(t, env.ConfigPath); !bytes.Equal(after, before) {
		t.Errorf("pause and resume left\n%s\nwant\n%s", after, before)
	}
	unwritten("a second resume", Resume, "sevslaptop is not paused by ct-agent pause.")
}

// TestPauseSaysWhatHappens: the commands say whether an agent runs that takes the change up.
func TestPauseSaysWhatHappens(t *testing.T) {
	env, _ := newTestEnv(t, "")
	atDenver(t, &env, "2027-01-04 20:00")
	saveTestConfig(t, env, deadEngine, deadEngine, big)
	resume := "Resume with: " + agentCommand(runtime.GOOS, "ct-agent", "resume", env.ConfigPath) + "\n"
	none := "ct-agent is not running for " + env.ConfigPath
	say := func(what string, do func(context.Context, Env) error, want string) {
		t.Helper()
		if got := runCommand(t, env, do); got != want {
			t.Errorf("%s printed\n%s\nwant\n%s", what, got, want)
		}
	}
	say("pause with no agent", Pause, "Paused sevslaptop.\n"+none+": the next ct-agent run starts paused.\n"+resume)
	say("resume with no agent", Resume, "Resumed sevslaptop.\n"+none+": start it with ct-agent run.\n")
	holdLock(t, env.ConfigPath+".lock", "41 sevslaptop "+deadEngine+"\n")
	say("pause", Pause, "Paused sevslaptop.\nThe running ct-agent (process 41) takes this up within 5 seconds: it stays connected, "+
		"finishes the calls in flight and takes no new one. Restart one that started before version 0.1.40.\n"+resume)
	say("resume", Resume, "Resumed sevslaptop.\nThe running ct-agent (process 41) takes this up within 5 seconds.\n")
}

// TestPauseNeedsAnEnrollment: with no configuration the commands fail and write none.
func TestPauseNeedsAnEnrollment(t *testing.T) {
	env, _ := newTestEnv(t, "")
	for _, do := range []func(context.Context, Env) error{Pause, Resume} {
		if err := do(t.Context(), env); err == nil || !strings.Contains(err.Error(), "not enrolled") {
			t.Errorf("got %v, want not enrolled", err)
		}
	}
	if _, err := os.Stat(env.ConfigPath); !os.IsNotExist(err) {
		t.Errorf("a configuration is there: %v", err)
	}
}

// TestStatusShowsPause: status says that ct-agent pause holds the box and how to resume, and leaves out
// the line on what the hours do.
func TestStatusShowsPause(t *testing.T) {
	for _, online := range []string{"", nights} {
		env, out := newTestEnv(t, "")
		atDenver(t, &env, "2027-01-04 20:00")
		if err := SaveConfig(env.ConfigPath, Config{Server: deadEngine, Box: "sevslaptop", Token: "ctt_test",
			EngineBaseURL: deadEngine, Online: online, Paused: true}); err != nil {
			t.Fatal(err)
		}
		if err := Status(t.Context(), env); err != nil {
			t.Fatal(err)
		}
		said := out.String()
		if !strings.Contains(said, "Pause: "+pausedLine+" --config ") || strings.Contains(said, "Hours:") ||
			strings.Contains(said, "Schedule: "+nights) != (online != "") {
			t.Errorf("hours %q: status printed\n%s", online, said)
		}
	}
}

// TestEnrollKeepsPause: enrolling again keeps the pause, as it keeps the hours.
func TestEnrollKeepsPause(t *testing.T) {
	eng, gw := newStubEngine(t), newTestGateway(t)
	env, out := newTestEnv(t, eng.srv.URL)
	if err := SaveConfig(env.ConfigPath, Config{Server: gw.srv.URL, Box: "sevslaptop", Token: "ctt_old", Paused: true}); err != nil {
		t.Fatal(err)
	}
	s := gw.start(t, "sevslaptop")
	errc := enrollAsync(env, s.Code, gw.srv.URL, big)
	gw.confirmFromOutput(t, out, s)
	if err := wait(t, errc); err != nil {
		t.Fatalf("enroll: %v\n%s", err, out)
	}
	if !loadTestConfig(t, env).Paused {
		t.Error("enrolling again ended the pause")
	}
	if !strings.Contains(out.String(), pausedLine) {
		t.Errorf("enroll says nothing of the pause:\n%s", out)
	}
}
