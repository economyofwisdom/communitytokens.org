package integration

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/store"
)

// arenaCLI loads examples/quorum-council.py and runs main() with the command line a consumer types.
// discover_nodes is swapped for one loopback chat node, because the real one returns
// <box>.communitytokens.org addresses, which are off this machine.
const arenaCLI = `
import importlib.util, sys
spec = importlib.util.spec_from_file_location("qc", sys.argv[1])
qc = importlib.util.module_from_spec(spec)
spec.loader.exec_module(qc)
chat_url = sys.argv[2]
qc.discover_nodes = lambda gw, tabs: ([{"name": "sev", "display_name": "sev", "node_kind": "dedicated",
    "chat_url": chat_url, "image_url": "", "model": "m1", "context_length": 0, "memory_gb": 0, "score": 0}], [])
sys.argv = ["quorum-council.py"] + sys.argv[3:]
sys.exit(qc.main())
`

var arenaLive = regexp.MustCompile(`Co-Create Room (\S+) is LIVE`)

type arenaRoom struct {
	Messages []struct {
		Kind string `json:"kind"`
		Box  string `json:"box"`
	} `json:"messages"`
}

// TestQuorumArenaPostsWithItsKey runs examples/quorum-council.py --mode arena against a gateway on
// loopback. Rooms take a key to open and post (ADR 0032), so the script sends CT_API_KEY on each
// room POST: opening a room, the Orchestrator's prompt and each AI turn. The room then holds the
// prompt and one turn, for a room the script opens and for one it joins with --room-code.
func TestQuorumArenaPostsWithItsKey(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	s := startSite(t, time.Now, time.After)
	key := s.issueKey(t)
	// An AI turn names its box, and the gateway takes only an enrolled one.
	if err := s.st.InsertBox(t.Context(), store.Box{Name: "sev", DisplayName: "sev", TokenHash: "arena-test-token-hash",
		CardJSON: "{}", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	chat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			http.Error(w, `{"error":{"message":"invalid key"}}`, http.StatusUnauthorized)
			return
		}
		pause(r.Context(), 600*time.Millisecond) // past the gap between one poster's room posts
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hi from sev"}}]}`))
	}))
	t.Cleanup(chat.Close)

	run := func(t *testing.T, extra ...string) string {
		t.Helper()
		args := append([]string{"-I", "-c", arenaCLI, "../../examples/quorum-council.py", chat.URL + "/v1/chat/completions",
			"--gateway", s.url, "--mode", "arena", "--prompt", "hello room", "--max-turns", "1", "--delay", "0"}, extra...)
		cmd := exec.CommandContext(t.Context(), py, args...) //nolint:gosec // G204: test runs local repo example script
		cmd.Env = append(os.Environ(), "CT_API_KEY="+key)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("arena mode failed: %v\n%s", err, out)
		}
		return string(out)
	}
	wantRoom := func(t *testing.T, code, out string) {
		t.Helper()
		var rm arenaRoom
		s.api(t, http.MethodGet, "/api/rooms/"+code, nil, nil, &rm)
		if len(rm.Messages) != 2 || rm.Messages[0].Kind != "human" || rm.Messages[1].Kind != "ai" || rm.Messages[1].Box != "sev" {
			t.Fatalf("room %s holds %+v, want the Orchestrator's prompt and sev's turn; the script said:\n%s", code, rm.Messages, out)
		}
	}

	t.Run("new room", func(t *testing.T) {
		out := run(t)
		m := arenaLive.FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("no room code in the output:\n%s", out)
		}
		wantRoom(t, m[1], out)
	})
	t.Run("joined room", func(t *testing.T) {
		var created struct {
			Code string `json:"code"`
		}
		s.api(t, http.MethodPost, "/api/rooms", map[string]string{"title": "Watch party", "handle": "Sev"},
			map[string]string{"Authorization": "Bearer " + key}, &created)
		pause(t.Context(), 600*time.Millisecond) // the script posts with the same key, past the gap after the open
		out := run(t, "--room-code", created.Code)
		wantRoom(t, created.Code, out)
	})
}
