package integration

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/proto"
)

// TestPauseKeepsConnectionTakesNoWork (#260): ct-agent pause beside a running agent has the box's card say
// paused. A chat gets 503, one with the owner's key too, and the engine sees none. The connection stays
// open, ct-agent resume has the card say online on that same connection, and a chat is answered. A run that
// starts on a paused box is paused from its first moment.
func TestPauseKeepsConnectionTakesNoWork(t *testing.T) {
	const model, box = "qwen4:35b-a3b", "alpha"
	s := startSite(t, time.Now, time.After)
	key := s.issueKey(t)
	eng := NewStubEngine(engineFixture(t, "ollama-tags.json"), map[string][]byte{
		"qwen4:35b-a3b": engineFixture(t, "ollama-show-qwen4-35b-a3b.json"),
		"qwen2.5:0.5b":  engineFixture(t, "ollama-show-qwen2.5-0.5b.json"),
	})
	t.Cleanup(eng.Close)
	out := &lockedBuffer{}
	env := agent.Env{
		ConfigPath: filepath.Join(t.TempDir(), "config.json"),
		Out:        out,
		EngineURL:  eng.URL,
		Hardware: func(context.Context) (proto.Hardware, error) {
			return proto.Hardware{Chip: "Apple M4 Pro", MemoryGB: 48, GPU: "Apple M4 Pro", GPUCores: 20, OS: "macOS 15.7.4", Arch: "arm64"}, nil
		},
		Hostname:  func() string { return box + "-mbp" },
		PollEvery: 50 * time.Millisecond,
		PingEvery: time.Hour,
		Silence:   time.Hour,
	}
	owner := enroll(t, s, s.url, box, model, env, out)
	env.EngineURL = "" // the flag; run reads the saved engine
	stop := runAgent(t, env)
	status := func(want string) {
		t.Helper()
		waitFor(t, "the card saying "+want, 10*time.Second, func() bool { return s.hoursCard(t, box).Status == want })
	}
	command := func(do func(context.Context, agent.Env) error) {
		t.Helper()
		if err := do(t.Context(), env); err != nil {
			t.Fatal(err)
		}
	}
	body := []byte(`{"model":"` + model + `","messages":[{"role":"user","content":"Say hello."}]}`)
	refused := func(what string) {
		t.Helper()
		for who, k := range map[string]string{"a caller": key, "the owner": owner} {
			if st, b := s.boxCall(t, box, http.MethodPost, "/v1/chat/completions", k, body); st != http.StatusServiceUnavailable || !strings.Contains(string(b), "box paused") {
				t.Errorf("%s, a chat from %s: %d %s, want 503 box paused", what, who, st, b)
			}
		}
		if c := s.hoursCard(t, box); c.NextChange != nil || c.Schedule != nil {
			t.Errorf("%s: card %+v, want no time and no hours", what, c)
		}
	}

	status("online")
	command(agent.Pause)
	status("paused")
	refused("paused")
	if n := len(eng.Requests()); n != 0 {
		t.Errorf("the engine had %d calls from a paused box", n)
	}
	if !s.hub.Online(box) {
		t.Error("the paused box is not connected")
	}

	command(agent.Resume)
	status("online")
	if st, b := s.boxCall(t, box, http.MethodPost, "/v1/chat/completions", key, body); st != http.StatusOK || !strings.Contains(string(b), strings.TrimSpace(StubAnswer[0])) {
		t.Errorf("a chat after resume: %d %s", st, b)
	}
	if n := strings.Count(out.String(), "connected: "); n != 1 {
		t.Errorf("%d connections, want the one:\n%s", n, out)
	}

	if err := stop(); err != nil {
		t.Fatal(err)
	}
	status("offline")
	command(agent.Pause)
	runAgent(t, env)
	status("paused")
	refused("a start on a paused box")
}
