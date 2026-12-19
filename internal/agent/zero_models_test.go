package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// enrollGateway answers redeem and token as the gateway does and records the card's models.
func enrollGateway(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	got := new([]string)
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/enroll/redeem":
			var req struct {
				Card struct{ Models []struct{ Name string } }
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			for _, m := range req.Card.Models {
				*got = append(*got, m.Name)
			}
			_, _ = io.WriteString(w, `{"redeem_secret":"sec","confirm_code":"123456"}`)
		case "/api/enroll/token":
			_, _ = io.WriteString(w, `{"box":"kk-m2","token":"ctb_tok"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gw.Close)
	return gw, got
}

// TestEnrollZeroModels: enroll saves a box whose engine answers but serves no model yet. The card
// lists none, the configured models stay empty or as --model names them, and a line says why.
func TestEnrollZeroModels(t *testing.T) {
	for _, tc := range []struct {
		name, flag string
		want       []string
	}{
		{"no model named", "", nil},
		{"models named", "alpha, beta", []string{"alpha", "beta"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newListEngine(t)
			gw, card := enrollGateway(t)
			env, out := newTestEnv(t, eng.srv.URL)
			if err := Enroll(context.Background(), env, "CODE123", gw.URL, tc.flag); err != nil {
				t.Fatalf("Enroll: %v\n%s", err, out)
			}
			if len(*card) != 0 {
				t.Errorf("card models %q, want none", *card)
			}
			cfg, err := LoadConfig(env.ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(cfg.Models, tc.want) {
				t.Errorf("saved models %q, want %q", cfg.Models, tc.want)
			}
			if !strings.Contains(out.String(), "serves no model yet") {
				t.Errorf("no reason line in:\n%s", out)
			}
		})
	}
}

// TestConfigureZeroModels: configure saves the engine address when the engine serves no model
// yet. Without --model the configured models stay as they were; with it they are saved as given.
func TestConfigureZeroModels(t *testing.T) {
	for _, tc := range []struct {
		name, flag string
		want       []string
	}{
		{"no model named", "", []string{"qwen4:35b-a3b"}},
		{"models named", "alpha", []string{"alpha"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newListEngine(t)
			env, out := newTestEnv(t, eng.srv.URL)
			saveTestConfig(t, env, "https://communitytokens.org", "http://127.0.0.1:11434", "qwen4:35b-a3b")
			if err := Configure(context.Background(), env, tc.flag); err != nil {
				t.Fatalf("Configure: %v\n%s", err, out)
			}
			cfg, err := LoadConfig(env.ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(cfg.Models, tc.want) || cfg.EngineBaseURL != eng.srv.URL {
				t.Errorf("saved %q at %q, want %q at %q", cfg.Models, cfg.EngineBaseURL, tc.want, eng.srv.URL)
			}
			if !strings.Contains(out.String(), "serves no model yet") {
				t.Errorf("no reason line in:\n%s", out)
			}
		})
	}
}

// TestRunStartsWithNoConfiguredModels: a box enrolled with no models goes online with none and
// says how to name them.
func TestRunStartsWithNoConfiguredModels(t *testing.T) {
	eng, gw := newListEngine(t), newFakeGateway(t)
	env, out, _, _ := rescanEnv(t, gw, eng)
	startRun(t, env)
	c := gw.next(t)
	if got := modelNames(c.hello.Card.Models); len(got) != 0 {
		t.Fatalf("opening card %v", got)
	}
	waitOut(t, out, "names no model to share; the box goes online with no models")
}
