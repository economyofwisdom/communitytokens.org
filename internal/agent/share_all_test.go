package agent

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

// shareAllEnv is rescanEnv with the configuration set to share every model the engine serves.
func shareAllEnv(t *testing.T, gw *fakeGateway, eng *listEngine) (Env, *syncBuf, chan time.Time) {
	t.Helper()
	env, out, rescan, _ := rescanEnv(t, gw, eng)
	cfg, err := LoadConfig(env.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ShareAll = true
	if err := SaveConfig(env.ConfigPath, cfg); err != nil {
		t.Fatal(err)
	}
	return env, out, rescan
}

// TestShareAllSaved: --model all saves a lasting share-all choice, with the engine serving no
// model or some; explicit names save no such choice and clear one saved before.
func TestShareAllSaved(t *testing.T) {
	for _, tc := range []struct {
		name, flag string
		served     []string
		wantAll    bool
		wantModels []string
	}{
		{"all with zero models", "all", nil, true, nil},
		{"all with models", "ALL", []string{"alpha", "beta"}, true, []string{"alpha", "beta"}},
		{"explicit name", "alpha", []string{"alpha", "beta"}, false, []string{"alpha"}},
		{"explicit name, zero models", "alpha", nil, false, []string{"alpha"}},
	} {
		t.Run("enroll "+tc.name, func(t *testing.T) {
			eng := newListEngine(t, tc.served...)
			gw, _ := enrollGateway(t)
			env, out := newTestEnv(t, eng.srv.URL)
			if err := Enroll(context.Background(), env, "CODE123", gw.URL, tc.flag); err != nil {
				t.Fatalf("Enroll: %v\n%s", err, out)
			}
			cfg, err := LoadConfig(env.ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ShareAll != tc.wantAll || !slices.Equal(cfg.Models, tc.wantModels) {
				t.Errorf("saved share_all=%v models %q, want %v %q", cfg.ShareAll, cfg.Models, tc.wantAll, tc.wantModels)
			}
		})
		t.Run("configure "+tc.name, func(t *testing.T) {
			eng := newListEngine(t, tc.served...)
			env, out := newTestEnv(t, eng.srv.URL)
			if err := SaveConfig(env.ConfigPath, Config{Server: "https://communitytokens.org", Box: "sevslaptop",
				Token: "ctt_test", Models: []string{"old"}, ShareAll: !tc.wantAll, EngineBaseURL: eng.srv.URL}); err != nil {
				t.Fatal(err)
			}
			if err := Configure(context.Background(), env, tc.flag); err != nil {
				t.Fatalf("Configure: %v\n%s", err, out)
			}
			cfg, err := LoadConfig(env.ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ShareAll != tc.wantAll || !slices.Equal(cfg.Models, tc.wantModels) {
				t.Errorf("saved share_all=%v models %q, want %v %q", cfg.ShareAll, cfg.Models, tc.wantAll, tc.wantModels)
			}
		})
	}
}

// TestConfigureKeepsShareAll: configure without --model keeps a saved share-all choice.
func TestConfigureKeepsShareAll(t *testing.T) {
	eng := newListEngine(t)
	env, out := newTestEnv(t, eng.srv.URL)
	if err := SaveConfig(env.ConfigPath, Config{Server: "https://communitytokens.org", Box: "sevslaptop",
		Token: "ctt_test", ShareAll: true, EngineBaseURL: eng.srv.URL}); err != nil {
		t.Fatal(err)
	}
	if err := Configure(context.Background(), env, ""); err != nil {
		t.Fatalf("Configure: %v\n%s", err, out)
	}
	if cfg, _ := LoadConfig(env.ConfigPath); !cfg.ShareAll {
		t.Fatal("configure without --model dropped share_all")
	}
}

// TestConfigurePickClearsShareAll: after configure --model all, a configure that picks one model
// at the prompt, or takes model 1 with no terminal to ask, saves that model alone and clears
// share_all, so run shares that model and refuses the others.
func TestConfigurePickClearsShareAll(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   io.Reader
	}{
		{"prompt", strings.NewReader("1\n")},
		{"no terminal", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng, gw := newListEngine(t, "alpha", "beta"), newFakeGateway(t)
			env, out, _, _ := rescanEnv(t, gw, eng)
			env.EngineURL = eng.srv.URL
			if err := Configure(context.Background(), env, "all"); err != nil {
				t.Fatalf("configure --model all: %v\n%s", err, out)
			}
			env.In = tc.in
			if err := Configure(context.Background(), env, ""); err != nil {
				t.Fatalf("configure: %v\n%s", err, out)
			}
			cfg, err := LoadConfig(env.ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ShareAll || !slices.Equal(cfg.Models, []string{"alpha"}) {
				t.Errorf("saved share_all=%v models %q, want false [alpha]", cfg.ShareAll, cfg.Models)
			}
			startRun(t, env)
			c := gw.next(t)
			if got := modelNames(c.hello.Card.Models); !slices.Equal(got, []string{"alpha"}) {
				t.Fatalf("opening card %v, want [alpha]", got)
			}
			if s, b := chatStatus(t, c, 1, "beta"); s != 400 || !strings.Contains(b, "model not shared: beta") {
				t.Fatalf("call for beta: %d %q, want 400", s, b)
			}
		})
	}
}

// TestEnrollPickClearsShareAll: enrolling again over a share-all configuration, with a pick at the
// prompt or model 1 with no terminal to ask, saves that model alone with no share-all choice.
func TestEnrollPickClearsShareAll(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   io.Reader
	}{
		{"prompt", strings.NewReader("1\n")},
		{"no terminal", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := newListEngine(t, "alpha", "beta")
			gw, _ := enrollGateway(t)
			env, out := newTestEnv(t, eng.srv.URL)
			if err := SaveConfig(env.ConfigPath, Config{Server: gw.URL, Box: "kk-m2", Token: "ctb_tok",
				Models: []string{"alpha", "beta"}, ShareAll: true, EngineBaseURL: eng.srv.URL}); err != nil {
				t.Fatal(err)
			}
			env.In = tc.in
			if err := Enroll(context.Background(), env, "CODE123", gw.URL, ""); err != nil {
				t.Fatalf("Enroll: %v\n%s", err, out)
			}
			cfg, err := LoadConfig(env.ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ShareAll || !slices.Equal(cfg.Models, []string{"alpha"}) {
				t.Fatalf("saved share_all=%v models %q, want false [alpha]", cfg.ShareAll, cfg.Models)
			}
		})
	}
}

// TestShareAllZeroThenLoads: a box saved to share all, whose engine serves nothing, goes online
// with no models and shares a model on the rescan after it loads.
func TestShareAllZeroThenLoads(t *testing.T) {
	eng, gw := newListEngine(t), newFakeGateway(t)
	env, out, rescan := shareAllEnv(t, gw, eng)
	startRun(t, env)
	c := gw.next(t)
	if got := modelNames(c.hello.Card.Models); len(got) != 0 {
		t.Fatalf("opening card %v", got)
	}
	waitOut(t, out, "shares every model it serves once one loads")
	eng.set("alpha")
	rescan <- time.Now()
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha"}) {
		t.Fatalf("card %v", got)
	}
	if s, b := chatStatus(t, c, 1, "alpha"); s != 200 {
		t.Fatalf("after it loads: %d %q", s, b)
	}
}

// TestShareAllUnloadWithdraws: with share-all, a model the engine stops serving is withdrawn and
// a new one it starts serving is shared.
func TestShareAllUnloadWithdraws(t *testing.T) {
	eng, gw := newListEngine(t, "alpha", "beta"), newFakeGateway(t)
	env, out, rescan := shareAllEnv(t, gw, eng)
	startRun(t, env)
	c := gw.next(t)
	if got := modelNames(c.hello.Card.Models); !slices.Equal(got, []string{"alpha", "beta"}) {
		t.Fatalf("opening card %v", got)
	}
	eng.set("alpha", "gamma")
	rescan <- time.Now()
	if got := nextHello(t, c); !slices.Equal(got, []string{"alpha", "gamma"}) {
		t.Fatalf("card %v", got)
	}
	waitOut(t, out, "beta is no longer served; withdrawn")
	if s, b := chatStatus(t, c, 1, "beta"); s != 400 || !strings.Contains(b, "model not shared: beta") {
		t.Fatalf("withdrawn model: %d %q", s, b)
	}
	if s, _ := chatStatus(t, c, 2, "gamma"); s != 200 {
		t.Fatalf("new model: %d", s)
	}
}
