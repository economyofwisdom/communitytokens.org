package integration

import (
	"bytes"
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/gateway"
	"github.com/past5/communitytokens.org/internal/proto"
)

// TestBoxOffAndOnWithTheAgent: the gateway steward switches a box off while ct-agent run serves
// it, as it ships. The hub drops the agent at its next heartbeat, on the hub's clock, and answers
// each reconnect with 503, which the agent retries with its usual delays. The card stays, offline,
// and the ledger keeps the box's row. After box-on the agent's next try connects, with no change on
// the producer's side, and the run never ends.
func TestBoxOffAndOnWithTheAgent(t *testing.T) {
	const box, model = "studio", "qwen4:35b-a3b"
	clock := newFakeClock()
	s := startSite(t, clock.Now, clock.After)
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
		Hostname:  func() string { return "studio-mbp" },
		PollEvery: 100 * time.Millisecond,
		PingEvery: time.Hour, // the agent stays quiet, so only the hub's clock decides when it drops the agent
		Silence:   time.Hour,
		KeepAlive: agent.DefaultKeepAlive,
		// Each wait passes in a fiftieth of its length: the reconnect delays of 1, 2, 4 ... 30 s keep
		// their shape in a short test.
		Sleep: func(ctx context.Context, d time.Duration) error {
			pause(ctx, d/50)
			return ctx.Err()
		},
	}
	enroll(t, s, s.url, box, model, env, out)
	stopAgent := runAgent(t, env)
	waitFor(t, "the box online", 10*time.Second, func() bool { return s.hub.Online(box) })
	key := s.issueKey(t)
	streamChat(t, s, box, key, map[string]any{"model": model, "stream": true,
		"messages": []map[string]string{{"role": "user", "content": "Say hello."}}})
	s.ledgerRow(t, box)

	admin := func(args ...string) string {
		t.Helper()
		var b bytes.Buffer
		if err := gateway.Admin(t.Context(), s.st, args, &b); err != nil {
			t.Fatalf("admin %v: %v", args, err)
		}
		return b.String()
	}
	if got := admin("box-off", box); !strings.HasPrefix(got, "box studio switched off") {
		t.Fatalf("box-off printed %q", got)
	}
	clock.advanceWhenWaiting(t, 15*time.Second)
	waitFor(t, "the agent dropped", 5*time.Second, func() bool { return !s.hub.Online(box) })
	const refused = "could not connect (the gateway answered 503); reconnecting in "
	waitFor(t, "three refused reconnects", 10*time.Second, func() bool { return strings.Count(out.String(), refused) >= 3 })
	for _, line := range []string{"disconnected (connection closed); reconnecting in 1s\n", refused + "2s\n", refused + "4s\n", refused + "8s\n"} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("agent output lacks %q:\n%s", line, out)
		}
	}

	if c := s.card(t, box); c.Status != "offline" || c.DisplayName != "Integration "+box {
		t.Errorf("card while off: %+v", c)
	}
	var cards []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	s.api(t, http.MethodGet, "/api/boxes", nil, nil, &cards)
	if len(cards) != 1 || cards[0].Name != box || cards[0].Status != "offline" {
		t.Errorf("/api/boxes while off: %+v", cards)
	}
	if row := s.ledgerRow(t, box); row.Status != 200 || row.Model != model {
		t.Errorf("ledger row while off: %+v", row)
	}
	if st, b := s.boxCall(t, box, http.MethodPost, "/v1/chat/completions", key, []byte(`{"model":"`+model+`"}`)); st != 503 ||
		!strings.Contains(string(b), "box offline") {
		t.Errorf("a call to the box while off: %d %s, want 503 box offline", st, b)
	}

	if got := admin("box-on", box); !strings.HasPrefix(got, "box studio switched on") {
		t.Fatalf("box-on printed %q", got)
	}
	waitFor(t, "the agent back after box-on", 10*time.Second, func() bool { return s.hub.Online(box) })
	if c := s.card(t, box); c.Status != "online" {
		t.Errorf("card after box-on: %q", c.Status)
	}
	if n := strings.Count(out.String(), "connected: "+box+" is online"); n != 2 {
		t.Errorf("the agent connected %d times, want 2:\n%s", n, out)
	}
	if err := stopAgent(); err != nil {
		t.Errorf("run ended with %v, want a clean stop:\n%s", err, out)
	}
}
