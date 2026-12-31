package agent

import (
	"context"
	"fmt"
	"os"
	"runtime"

	"github.com/past5/communitytokens.org/internal/agent/event"
)

// A pause by hand (#260, ADR 0107): ct-agent pause saves it in config.json and ct-agent resume clears it.
// A running agent finds the change there, as it finds other sharing hours (readHours), so the commands
// signal no process and need no engine or network. The pause and the hours each hold the box on their
// own: it serves when neither pauses it.

// pauseSeenIn is what the commands promise of a running agent, which looks at the file every editedEvery.
const pauseSeenIn = "5 seconds"

// Pause saves the pause, and says whether an agent runs that takes it up.
func Pause(_ context.Context, env Env) error {
	env, cfg, err := env.pauseConfig()
	if err != nil {
		return err
	}
	if cfg.Paused {
		env.printf("%s is paused already.\n", cfg.Box)
	} else {
		cfg.Paused = true
		if err := env.savePause(cfg); err != nil {
			return err
		}
		env.printf("Paused %s.\n", cfg.Box)
	}
	err = env.printTaker(": it stays connected, finishes the calls in flight and takes no new one. "+
		"Restart one that started before version 0.1.40.", "the next ct-agent run starts paused.")
	env.printf("Resume with: %s\n", env.command("resume"))
	return err
}

// Resume clears the pause. Outside its sharing hours the box stays paused by them, and Resume says so.
func Resume(_ context.Context, env Env) error {
	env, cfg, err := env.pauseConfig()
	if err != nil {
		return err
	}
	wasPaused := cfg.Paused
	cfg.Paused = false
	if wasPaused {
		if err := env.savePause(cfg); err != nil {
			return err
		}
		env.printf("Resumed %s.\n", cfg.Box)
	} else {
		env.printf("%s is not paused by ct-agent pause.\n", cfg.Box)
	}
	s, err := savedHours(cfg)
	if err != nil {
		env.printHours(cfg) // it names the fault
	} else {
		now, _ := env.localNow()
		if open, next := s.At(now); !open {
			until := ""
			if !next.IsZero() {
				until = ": " + changeTime(now, next)
			}
			env.printf("It is outside its sharing hours, so it stays paused until they begin again%s.\n", until)
		}
	}
	if !wasPaused {
		return nil
	}
	return env.printTaker(".", "start it with: "+env.command("run"))
}

// pauseConfig reads the configuration that Pause and Resume change.
func (e Env) pauseConfig() (Env, Config, error) {
	e, err := e.withDefaults()
	if err != nil {
		return e, Config{}, err
	}
	cfg, err := LoadConfig(e.ConfigPath)
	if err != nil {
		return e, cfg, err
	}
	if cfg.Box == "" {
		return e, cfg, event.WithCode(event.CodeConfigInvalid,
			fmt.Errorf("%s lacks a box: enroll again from %s", e.ConfigPath, enrollPage(cfg.Server)))
	}
	return e, cfg, nil
}

// keepPause gives c, which is about to be saved, the pause that the file holds now. Enroll waits minutes
// for Confirm and configure waits for the engine and the producer's choice, and ct-agent pause or resume
// may have written it since they read the file. When the file does not read, c keeps what it holds.
func (e Env) keepPause(c *Config) {
	if now, err := LoadConfig(e.ConfigPath); err == nil {
		c.Paused = now.Paused
	}
}

func (e Env) savePause(c Config) error {
	if err := SaveConfig(e.ConfigPath, c); err != nil {
		return fmt.Errorf("saving %s: %w", e.ConfigPath, err)
	}
	return nil
}

// printTaker says who takes the change up: the agent that runs for this configuration, followed by what
// it does, or none, and what to expect then.
func (e Env) printTaker(does, none string) error {
	held, running, err := lockHolder(e.ConfigPath + ".lock")
	switch {
	case err != nil:
		return fmt.Errorf("could not read from %s.lock whether ct-agent runs: %w", e.ConfigPath, err)
	case !running:
		e.printf("ct-agent is not running for %s: %s\n", e.ConfigPath, none)
	case held.pid > 0:
		e.printf("The running ct-agent (process %d) takes this up within %s%s\n", held.pid, pauseSeenIn, does)
	default:
		e.printf("The running ct-agent takes this up within %s%s\n", pauseSeenIn, does)
	}
	return nil
}

// command is one ct-agent command for this configuration, as a producer can paste it: it names this
// program by its own path, since the installer puts no ct-agent on PATH.
func (e Env) command(verb string) string {
	return agentCommand(runtime.GOOS, agentPath(), verb, configArg(e))
}

// pausedLine says that ct-agent pause holds the box, and how to end that.
func (e Env) pausedLine() string {
	return "paused by ct-agent pause; resume with: " + e.command("resume")
}

// statConfig is the configuration's file as it is now, nil when it cannot be read.
func (e Env) statConfig() os.FileInfo {
	fi, err := os.Stat(e.ConfigPath)
	if err != nil {
		return nil
	}
	return fi
}

// sameFile reports whether a file looks unwritten between two calls of statConfig.
func sameFile(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
