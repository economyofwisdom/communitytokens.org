package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/agent"
)

// TestPauseCommands (#260): pause and resume change the pause in the configuration they are given, are in
// the help, and take no argument and no other command's flag.
func TestPauseCommands(t *testing.T) {
	config := filepath.Join(t.TempDir(), "ct", "config.json")
	if err := agent.SaveConfig(config, agent.Config{Server: "http://127.0.0.1:9", Box: "sevslaptop", Token: "ctt_test",
		Models: []string{"m"}, EngineBaseURL: "http://127.0.0.1:9"}); err != nil {
		t.Fatal(err)
	}
	ct := func(code int, args ...string) (out, errOut string) {
		t.Helper()
		var o, e bytes.Buffer
		if got := run(t.Context(), args, &o, &e); got != code {
			t.Fatalf("%q: exit %d, want %d: %s", args, got, code, e.String())
		}
		return o.String(), e.String()
	}
	for _, tc := range []struct {
		cmd, says string
		paused    bool
	}{{"pause", "Paused sevslaptop.", true}, {"resume", "Resumed sevslaptop.", false}} {
		if out, _ := ct(0, tc.cmd, "--config", config); !strings.HasPrefix(out, tc.says+"\n") {
			t.Errorf("%s printed %q", tc.cmd, out)
		}
		if cfg, err := agent.LoadConfig(config); err != nil || cfg.Paused != tc.paused {
			t.Errorf("after %s: paused %v, %v", tc.cmd, cfg.Paused, err)
		}
		if _, errOut := ct(1, tc.cmd, "--config", config+".none"); !strings.Contains(errOut, "not enrolled") {
			t.Errorf("%s with no configuration: %q", tc.cmd, errOut)
		}
		usage := "Usage: ct-agent " + tc.cmd + " [--config PATH]"
		if _, errOut := ct(2, tc.cmd, "extra", "--config", config); !strings.Contains(errOut, usage) {
			t.Errorf("%s extra: %q", tc.cmd, errOut)
		}
		ct(2, tc.cmd, "--online", "24/7", "--config", config)
		if out, _ := ct(0, tc.cmd, "--help"); !strings.Contains(out, usage) {
			t.Errorf("%s --help: %q", tc.cmd, out)
		}
		if out, _ := ct(0, "help"); !strings.Contains(out, "\n  ct-agent "+tc.cmd+" ") {
			t.Errorf("help leaves out %s", tc.cmd)
		}
	}
}
