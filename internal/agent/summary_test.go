package agent

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/privfile"
	"github.com/past5/communitytokens.org/internal/proto"
)

// TestStatusSaysWhatTheBoxShares verifies ct-agent status reports agent version and the full
// sharing summary for both default settings and restricted (--allow-endpoints chat --vouched-only)
// settings.
func TestStatusSaysWhatTheBoxShares(t *testing.T) {
	eng := newStubEngine(t)
	gwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "offline"})
	}))
	t.Cleanup(gwSrv.Close)

	for _, tc := range []struct {
		name string
		cfg  Config
		want []string
	}{
		{
			name: "default",
			cfg: Config{
				Server:        gwSrv.URL,
				Box:           "sevslaptop",
				Token:         "ctt_test",
				Models:        []string{"qwen4:35b-a3b"},
				EngineBaseURL: eng.srv.URL,
			},
			want: []string{
				"Agent version: " + Version,
				"Shared models: qwen4:35b-a3b\n",
				"Allowed endpoints: all (chat, images, speech, transcriptions, videos, embeddings)\n",
				"Tool calls: disabled (pass --allow-tools to enable)\n",
				"Access: any valid key\n",
				"Prompt privacy: the local engine reads every prompt\n",
				"Network: outbound connection only; zero listening ports\n",
				"Stop: press Ctrl-C or run ct-agent stop\n",
			},
		},
		{
			name: "restricted",
			cfg: Config{
				Server:         gwSrv.URL,
				Box:            "sevslaptop",
				Token:          "ctt_test",
				Models:         []string{"qwen4:35b-a3b"},
				EngineBaseURL:  eng.srv.URL,
				AllowEndpoints: []string{proto.CapChat},
				VouchedOnly:    true,
			},
			want: []string{
				"Agent version: " + Version,
				"Shared models: qwen4:35b-a3b\n",
				"Allowed endpoints: chat\n",
				"Tool calls: disabled (pass --allow-tools to enable)\n",
				"Access: vouched keys and box owners only\n",
				"Prompt privacy: the local engine reads every prompt\n",
				"Network: outbound connection only; zero listening ports\n",
				"Stop: press Ctrl-C or run ct-agent stop\n",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, out := newTestEnv(t, "")
			if err := SaveConfig(env.ConfigPath, tc.cfg); err != nil {
				t.Fatal(err)
			}
			if err := Status(t.Context(), env); err != nil {
				t.Fatalf("Status: %v", err)
			}
			got := out.String()
			for _, line := range tc.want {
				if !strings.Contains(got, line) {
					t.Errorf("status output lacks %q:\n%s", line, got)
				}
			}
		})
	}
}

// TestEnrollRunStatusPrintSharedSummary verifies enroll, run, and status all print the shared
// summary block describing what this box shares and how to stop it.
func TestEnrollRunStatusPrintSharedSummary(t *testing.T) {
	eng, gw := newStubEngine(t), newTestGateway(t)
	env, enrollOut := newTestEnv(t, eng.srv.URL)
	s := gw.start(t, "sevslaptop")
	errc := enrollAsync(env, s.Code, gw.srv.URL, "qwen4:35b-a3b")
	gw.confirmFromOutput(t, enrollOut, s)
	if err := wait(t, errc); err != nil {
		t.Fatalf("enroll: %v\n%s", err, enrollOut)
	}

	wantText := []string{
		"Shared models: qwen4:35b-a3b",
		"Allowed endpoints: all (chat, images, speech, transcriptions, videos, embeddings)",
		"Tool calls: disabled (pass --allow-tools to enable)",
		"Access: any valid key",
		"Prompt privacy: the local engine reads every prompt",
		"Network: outbound connection only; zero listening ports",
		"Stop: press Ctrl-C or run ct-agent stop",
	}
	for _, w := range wantText {
		if !strings.Contains(enrollOut.String(), w) {
			t.Errorf("enroll output lacks %q:\n%s", w, enrollOut)
		}
	}

	runOut := &syncBuf{}
	renv := env
	renv.Out = runOut
	stop := startRun(t, renv)
	waitOut(t, runOut, "connected: sevslaptop is online")
	for _, w := range wantText {
		if !strings.Contains(strings.ToLower(runOut.String()), strings.ToLower(w)) {
			t.Errorf("run output lacks %q:\n%s", w, runOut)
		}
	}
	if err := stop(); err != nil {
		t.Fatalf("run: %v", err)
	}

	statusOut := &syncBuf{}
	senv := env
	senv.Out = statusOut
	if err := Status(t.Context(), senv); err != nil {
		t.Fatalf("status: %v", err)
	}
	for _, w := range wantText {
		if !strings.Contains(statusOut.String(), w) {
			t.Errorf("status output lacks %q:\n%s", w, statusOut)
		}
	}
}

// TestLoadConfigRefusesLooseMode verifies LoadConfig refuses a loose 0644 config.json with an
// actionable chmod 600 error, Status warns on a 0644 file and on a 0755 parent directory, and
// SaveConfig tightens an existing 0755 directory to 0700.
func TestLoadConfigRefusesLooseMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits are not enforced on Windows")
	}
	eng := newStubEngine(t)
	gwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "offline"})
	}))
	t.Cleanup(gwSrv.Close)

	env, out := newTestEnv(t, "")
	cfg := Config{
		Server:        gwSrv.URL,
		Box:           "sevslaptop",
		Token:         "ctt_test",
		Models:        []string{"qwen4:35b-a3b"},
		EngineBaseURL: eng.srv.URL,
	}
	if err := SaveConfig(env.ConfigPath, cfg); err != nil {
		t.Fatal(err)
	}

	// Loose file mode 0644: LoadConfig refuses with ModeError and chmod 600 hint; Status warns.
	if err := os.Chmod(env.ConfigPath, 0o644); err != nil { //nolint:gosec // G302: test intentionally loosens permissions
		t.Fatal(err)
	}
	_, err := LoadConfig(env.ConfigPath)
	var me *privfile.ModeError
	if err == nil || !errors.As(err, &me) || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("LoadConfig(0644) = %v, want ModeError mentioning chmod 600", err)
	}
	if err := Status(t.Context(), env); err == nil {
		t.Fatal("Status(0644) succeeded, want error")
	}
	if got := out.String(); !strings.Contains(got, "0644") || !strings.Contains(got, "chmod 600") {
		t.Errorf("Status(0644) output lacks warning and chmod 600:\n%s", got)
	}

	// Tight file mode 0600 with loose parent directory 0755: LoadConfig succeeds, Status warns.
	if err := os.Chmod(env.ConfigPath, 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(env.ConfigPath)
	if err := os.Chmod(dir, 0o755); err != nil { //nolint:gosec // G302: test intentionally loosens directory permissions
		t.Fatal(err)
	}
	if _, err := LoadConfig(env.ConfigPath); err != nil {
		t.Fatalf("LoadConfig(0600) failed: %v", err)
	}
	out2 := &syncBuf{}
	env.Out = out2
	if err := Status(t.Context(), env); err != nil {
		t.Fatalf("Status(0755 dir) failed: %v", err)
	}
	if got := out2.String(); !strings.Contains(got, "0755") || !strings.Contains(got, "chmod 700") {
		t.Errorf("Status(0755 dir) output lacks warning and chmod 700:\n%s", got)
	}

	// SaveConfig tightens an existing 0755 directory to 0700.
	if err := SaveConfig(env.ConfigPath, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	di, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Fatalf("directory mode after SaveConfig = %04o, want 0700", di.Mode().Perm())
	}
}
