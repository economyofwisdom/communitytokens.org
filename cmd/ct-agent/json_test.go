package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/agent"
	"github.com/past5/communitytokens.org/internal/agent/event"
)

// jsonLines decodes standard output, which holds JSON lines alone under --json and --events json.
func jsonLines(t *testing.T, out string) []map[string]any {
	t.Helper()
	var ls []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("standard output holds a line that is no JSON: %q", l)
		}
		ls = append(ls, m)
	}
	return ls
}

// TestJSONFlags: enroll --json and run --events json hand the agent a writer of JSON lines on
// standard output and move the human lines to standard error. enroll asks nothing then. A
// failure is the last line, an error with the code, and the exit codes stay 1 and 2.
func TestJSONFlags(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.json")
	for _, tc := range []struct {
		name string
		args []string
		fail error
		code int
	}{
		{"enroll", []string{"enroll", "CODE", "--json", "--model", "all", "--config", config}, nil, 0},
		{"enroll fails", []string{"enroll", "CODE", "--json", "--config", config},
			event.WithCode(event.CodeGatewayRefused, errors.New("the gateway answered 404: unknown code")), 1},
		{"run", []string{"run", "--events", "json", "--config", config}, nil, 0},
		{"run --events=json fails", []string{"run", "--events=json", "--config", config}, errors.New("disk on fire"), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen []agent.Env
			stand := func(env agent.Env) error {
				seen = append(seen, env)
				_, _ = env.Out.Write([]byte("a human line\n"))
				return tc.fail
			}
			runAgent = func(_ context.Context, env agent.Env) error { return stand(env) }
			enrollAgent = func(_ context.Context, env agent.Env, _, _, _ string) error { return stand(env) }
			t.Cleanup(func() { runAgent, enrollAgent = agent.Run, agent.Enroll })

			var out, errOut bytes.Buffer
			code := run(context.Background(), tc.args, &out, &errOut)
			if code != tc.code || len(seen) != 1 {
				t.Fatalf("exit %d, %d agent calls\nstdout %q\nstderr %q", code, len(seen), out.String(), errOut.String())
			}
			env := seen[0]
			if env.Events == nil || env.Out != &errOut || env.In != nil {
				t.Errorf("env: Events %v, Out is stderr %v, In %v", env.Events, env.Out == &errOut, env.In)
			}
			if errOut.String() != "a human line\n" {
				t.Errorf("stderr %q", errOut.String())
			}
			lines := jsonLines(t, out.String())
			if tc.fail == nil {
				if len(lines) != 0 {
					t.Errorf("stdout %q", out.String())
				}
				return
			}
			if len(lines) != 1 || lines[0]["type"] != "error" || lines[0]["error"] != event.Code(tc.fail) ||
				lines[0]["message"] != tc.fail.Error() {
				t.Errorf("stdout %q", out.String())
			}
		})
	}
}

// TestJSONUsageErrors: under --json and --events json a usage error is an error line with the
// code usage, exit 2; without them it reads as before.
func TestJSONUsageErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "config.json")
	for _, tc := range []struct {
		args   []string
		code   int
		errOut string // without JSON
		msg    string // in the error line
	}{
		{[]string{"run", "--events", "json", "--slots", "3"}, 2, "", "--slots must be between 0 and 2"},
		{[]string{"run", "--events", "json", "extra"}, 2, "", "Usage: " + synopsis["run"]},
		{[]string{"enroll", "--json"}, 2, "", "Usage: " + synopsis["enroll"]},
		{[]string{"run", "--events", "xml"}, 2, "ct-agent: --events takes json\n", ""},
		{[]string{"configure", "--json", "--config", missing}, 1, "", "not enrolled: no configuration at " + missing},
	} {
		var out, errOut bytes.Buffer
		code := run(context.Background(), tc.args, &out, &errOut)
		if code != tc.code {
			t.Errorf("%q: exit %d\nstdout %q\nstderr %q", tc.args, code, out.String(), errOut.String())
			continue
		}
		if tc.msg == "" {
			if out.Len() != 0 || !strings.HasPrefix(errOut.String(), tc.errOut) {
				t.Errorf("%q: stdout %q stderr %q", tc.args, out.String(), errOut.String())
			}
			continue
		}
		lines := jsonLines(t, out.String())
		want := event.CodeUsage
		if code == 1 {
			want = event.CodeNotEnrolled
		}
		if len(lines) != 1 || lines[0]["error"] != want || !strings.HasPrefix(str(lines[0]["message"]), tc.msg) {
			t.Errorf("%q: stdout %q", tc.args, out.String())
		}
		if strings.Contains(errOut.String(), "Usage:") {
			t.Errorf("%q: the usage text went to stderr as well: %q", tc.args, errOut.String())
		}
	}
}

// TestJSONOnlyWhereNeeded: status and version take no --json, so their output stays as it is.
func TestJSONOnlyWhereNeeded(t *testing.T) {
	for _, args := range [][]string{{"status", "--json"}, {"enroll", "CODE", "--events", "json"}, {"run", "--json"}} {
		var out, errOut bytes.Buffer
		if code := run(context.Background(), args, &out, &errOut); code != 2 ||
			!strings.Contains(errOut.String(), "flag provided but not defined") {
			t.Errorf("%q: exit %d stderr %q", args, code, errOut.String())
		}
	}
}

// TestRunTakesTheDrain: run hands the agent the drain request main makes for SIGTERM.
func TestRunTakesTheDrain(t *testing.T) {
	d := make(chan struct{})
	drainRequest = d
	var got <-chan struct{}
	runAgent = func(_ context.Context, env agent.Env) error {
		got = env.Drain
		return nil
	}
	t.Cleanup(func() { runAgent, drainRequest = agent.Run, nil })
	if code := run(context.Background(), []string{"run", "--config", filepath.Join(t.TempDir(), "c.json")}, os.Stdout, os.Stderr); code != 0 ||
		got != (<-chan struct{})(d) {
		t.Fatalf("exit %d, drain %v", code, got)
	}
}

func str(v any) string {
	s, _ := v.(string)
	return s
}
