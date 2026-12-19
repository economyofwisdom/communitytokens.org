//go:build darwin || linux || windows

package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
)

// TestWatchStops: the drain signal asks run to drain, and any signal after it stops at once; a stop
// signal first stops at once; a command other than run stops at once on either. Each stop at once
// gives the signals back to the system, so one more ends the program.
func TestWatchStops(t *testing.T) {
	for _, tc := range []struct {
		name    string
		drains  bool
		signals []os.Signal
		drained bool
	}{
		{"drain, then stop", true, []os.Signal{drainSignal, os.Interrupt}, true},
		{"drain, then drain again", true, []os.Signal{drainSignal, drainSignal}, true},
		{"stop at once", true, []os.Signal{os.Interrupt}, false},
		{"not run", false, []os.Signal{drainSignal}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sigs := make(chan os.Signal, 2)
			drain := make(chan struct{})
			aborted, reset := make(chan struct{}), make(chan struct{})
			go watchStops(sigs, tc.drains, drain, func() { close(aborted) }, func() { close(reset) })
			sigs <- tc.signals[0]
			if tc.drained {
				<-drain
				select {
				case <-aborted:
					t.Fatal("a drain stopped at once")
				case <-time.After(20 * time.Millisecond):
				}
				sigs <- tc.signals[1]
			}
			<-aborted
			<-reset
			select {
			case <-drain:
				if !tc.drained {
					t.Fatal("a stop at once asked for a drain")
				}
			default:
				if tc.drained {
					t.Fatal("no drain")
				}
			}
		})
	}
}

// stopHelperEnv makes this test binary run main as ct-agent run, for TestStopDrains.
const stopHelperEnv = "CT_AGENT_STOP_HELPER"

// TestStopDrains: a supervisor asks ct-agent run to drain, then to stop at once, and the process
// exits 0. It sends SIGTERM on macOS and Linux and Ctrl-Break on Windows, to a ct-agent it started
// in a process group of its own, for each. The first closes run's drain request and leaves its
// context; the second ends the context. On macOS and Linux, SIGINT ends the context at once. The
// test runs main in a child process and stands in for the agent with one that says what it saw.
func TestStopDrains(t *testing.T) {
	if os.Getenv(stopHelperEnv) == "1" {
		runAgent = func(ctx context.Context, env agent.Env) error {
			fmt.Println("ready")
			select {
			case <-env.Drain:
				fmt.Println("draining")
			case <-ctx.Done():
				fmt.Println("stopped at once")
				return nil
			case <-time.After(20 * time.Second):
				fmt.Println("no drain came")
				return nil
			}
			select {
			case <-ctx.Done():
				fmt.Println("stopped")
			case <-time.After(20 * time.Second):
				fmt.Println("no stop came")
			}
			return nil
		}
		os.Args = []string{"ct-agent", "run", "--config", os.Getenv(stopHelperEnv + "_CONFIG")}
		main()
		return
	}
	cases := []struct {
		name  string
		sends []func(*os.Process) error
		want  []string
	}{{"drain, then stop", []func(*os.Process) error{stop, stop}, []string{"draining", "stopped"}}}
	if runtime.GOOS != "windows" {
		cases = append(cases, struct {
			name  string
			sends []func(*os.Process) error
			want  []string
		}{"Ctrl-C", []func(*os.Process) error{func(p *os.Process) error { return p.Signal(os.Interrupt) }}, []string{"stopped at once"}})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestStopDrains$") //nolint:gosec // G204: the test binary runs itself
			cmd.Env = append(os.Environ(), stopHelperEnv+"=1", stopHelperEnv+"_CONFIG="+t.TempDir()+"/config.json")
			inOwnGroup(cmd)
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			lines := bufio.NewScanner(out)
			if !lines.Scan() || lines.Text() != "ready" {
				_ = cmd.Process.Kill()
				t.Fatalf("the child did not start: %q", lines.Text())
			}
			var got []string
			for i, send := range tc.sends {
				if err := send(cmd.Process); err != nil {
					_ = cmd.Process.Kill()
					t.Skipf("this system cannot send the stop request: %v", err)
				}
				if i < len(tc.sends)-1 && lines.Scan() { // the next signal goes once the first is seen
					got = append(got, lines.Text())
				}
			}
			for lines.Scan() {
				got = append(got, lines.Text())
			}
			if err := cmd.Wait(); err != nil || len(got) < len(tc.want) || strings.Join(got[:len(tc.want)], "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("exit %v, output %q; want exit 0 and %q", err, got, tc.want)
			}
		})
	}
}
