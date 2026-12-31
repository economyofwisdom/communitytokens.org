package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/past5/communitytokens.org/internal/agent/event"
	"github.com/past5/communitytokens.org/internal/privfile"
)

// askOperator is the way out for a producer without the owner key.
const askOperator = "If you have lost the owner key, ask the gateway's operator to release the name"

// ownerKeyRE is an owner key's shape: ctk_ and then letters and digits (ADR 0005).
var ownerKeyRE = regexp.MustCompile(`^ctk_[0-9A-Za-z]{1,128}$`)

// leaveText is what leave says before it asks for anything. Its arguments are the box, the gateway,
// and the box again.
const leaveText = `Taking %s off %s

What goes:
  The box's card, address, badges, vouches and connection history, and its box token.
  Its name becomes free: anyone with an invite can enroll it. Coming back takes a new invite.
What stays public:
  Ledger rows stay public under the name %s.
  Showcase pages stay published, and belong to your owner key: from then on that key needs a vouch to
  change them.
Your owner key keeps working as an ordinary key. Boxes on other gateways stay as they are.
This cannot be undone.

`

// Leave takes this configuration's box off its gateway (ADR 0069) and then offers to delete the
// local files. It says what stays public, asks for the owner key through env.ReadSecret and for the
// box's name on env.In, and stops a running agent before the gateway removes the box, so its calls
// drain and it ends cleanly, which keeps launchd and systemd from starting it again. Until the
// gateway says the box has left, the local files and the service stay as they are. Running it again
// is safe: the gateway answers a repeated leave as it did the first.
func Leave(ctx context.Context, env Env) error {
	env, err := env.withDefaults()
	if err != nil {
		return err
	}
	cfg, err := LoadConfig(env.ConfigPath)
	if err != nil {
		return err
	}
	server, err := checkServer(cfg.Server)
	if err != nil {
		return event.WithCode(event.CodeConfigInvalid, fmt.Errorf("%s: %w", env.ConfigPath, err))
	}
	if !validBox(cfg.Box) {
		return event.WithCode(event.CodeConfigInvalid, fmt.Errorf("%s names no box", env.ConfigPath))
	}
	supervised := cfg.TokenFromSupervisor || env.Token != ""
	token := cfg.Token
	if env.Token != "" {
		token = env.Token
	}
	if token == "" {
		return event.WithCode(event.CodeConfigInvalid, fmt.Errorf("%s holds no box token, and leaving needs it: pass it with %s, "+
			"or ask the gateway's operator to release %s", env.ConfigPath, supervisorFlags, cfg.Box))
	}
	if env.In == nil || env.ReadSecret == nil {
		return event.WithCode(event.CodeUsage,
			errors.New("ct-agent leave asks for the owner key and a confirmation on a terminal, and there is none here"))
	}

	env.printf(leaveText, cfg.Box, server, cfg.Box)
	env.printf("Owner key of %s (hidden while you type or paste it): ", cfg.Box)
	key, err := env.ReadSecret(ctx)
	env.printf("\n")
	if err != nil {
		return fmt.Errorf("reading the owner key: %w", err)
	}
	if key = strings.TrimSpace(key); !ownerKeyRE.MatchString(key) {
		return event.WithCode(event.CodeUsage, fmt.Errorf("that is no owner key: one starts with ctk_, and your gateway's page showed it "+
			"once when you shared this computer. Leave ended before it asked %s for anything. %s", server, askOperator))
	}
	in := bufio.NewReader(env.In)
	env.printf("Type the box's name, %s, to take it off the network: ", cfg.Box)
	typed, err := readAnswer(ctx, in)
	if err != nil {
		return err
	}
	if typed != cfg.Box {
		env.printf("\nLeave cancelled before it asked %s for anything.\n", server)
		return nil
	}

	stopped, err := stopRunning(ctx, env)
	if err != nil {
		return fmt.Errorf("%w, so leave ended before it asked %s for anything. Run ct-agent leave again once that agent has ended", err, server)
	}
	already, err := env.leaveGateway(ctx, server, cfg.Box, key, token)
	if err != nil {
		if stopped {
			err = fmt.Errorf("%w\nct-agent run was stopped. To share this computer again:\n  %s", err, startStep(env, supervised))
		}
		return err
	}
	if already {
		env.printf("%s had already left %s.\n", cfg.Box, server)
	} else {
		env.printf("%s has left %s.\n", cfg.Box, server)
	}

	if now, err := LoadConfig(env.ConfigPath); err == nil && (now.Box != cfg.Box || now.Server != cfg.Server || now.Token != cfg.Token) {
		env.printf("%s holds another enrollment by now, %s on %s, so it stays.\n", env.ConfigPath, now.Box, now.Server)
		return nil
	}
	if unitServesConfig(env, installedUnit()) {
		if _, _, err := removeServiceUnit(env); err != nil {
			return err
		}
	}
	if supervised {
		env.printf("Stop the program that runs ct-agent as well: the box token it holds no longer works.\n")
	}
	target, _ := localFiles(env)
	env.printf("Delete the local files as well, %s? [y/N] ", target)
	yes, err := readYes(ctx, in)
	if err != nil {
		return err
	}
	if !yes {
		env.printf("\nKept %s, whose box token no longer works. ct-agent uninstall deletes it.\n", target)
		return nil
	}
	return removeLocal(ctx, env)
}

// leaveGateway asks the gateway at server to remove box, and reports whether the box had left before.
// Only an answer that says this box left is success, so a sign-in page's 200 deletes nothing. Its
// errors say what this request did and what to do next. They leave open whether the box is still
// there, since an earlier leave whose answer was lost may have taken it off.
func (e Env) leaveGateway(ctx context.Context, server, box, ownerKey, token string) (already bool, err error) {
	status, body, err := e.call(ctx, http.MethodPost, server+"/api/boxes/"+url.PathEscape(box)+"/leave",
		map[string]string{"box_token": token}, map[string]string{"Authorization": "Bearer " + ownerKey})
	var dial *net.OpError
	if errors.As(err, &dial) && dial.Op == "dial" {
		return false, event.WithCode(event.CodeGatewayUnreachable,
			fmt.Errorf("could not reach %s (%w), so this request changed nothing there. Run ct-agent leave again later", server, err))
	}
	refused := func(format string, args ...any) error {
		return event.WithCode(event.CodeGatewayRefused, fmt.Errorf(format, args...))
	}
	if err == nil {
		switch status {
		case http.StatusOK:
			var got struct {
				Box         string `json:"box"`
				Left        bool   `json:"left"`
				AlreadyLeft bool   `json:"already_left"`
			}
			if json.Unmarshal(body, &got) == nil && got.Left && got.Box == box {
				return got.AlreadyLeft, nil
			}
		case http.StatusForbidden:
			return false, refused("%s refused: %w. This computer's files are as they were. If %s left some time ago, ct-agent uninstall "+
				"deletes them. %s", server, apiError(status, body), box, askOperator)
		case http.StatusTooManyRequests:
			return false, refused("%s refused: %w. This request changed nothing there. Run ct-agent leave again in a minute", server, apiError(status, body))
		case http.StatusNotFound:
			return false, refused("%s does not take ct-agent leave yet, so this request changed nothing there. Ask its operator to release the name", server)
		}
		err = apiError(status, body)
	}
	return false, event.WithCode(event.CodeGatewayUnreachable, fmt.Errorf("%s gave no clear answer (%w), so %s may have left. This computer's "+
		"files are as they were. Run ct-agent leave again: it finishes the work whether or not the box has left", server, err, box))
}

// startStep says how to start the agent for this configuration again.
func startStep(env Env, supervised bool) string {
	if supervised {
		return "start ct-agent run again from the program that supervises it"
	}
	if service := serviceRestart(env); service != "" {
		return service
	}
	return env.command("run")
}

// readAnswer reads one line of the terminal, trimmed. It returns when ctx ends, as Ctrl-C ends it.
func readAnswer(ctx context.Context, in *bufio.Reader) (string, error) {
	type answer struct {
		line string
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		line, err := in.ReadString('\n')
		got <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		return "", event.WithCode(event.CodeStopped, errors.New("stopped"))
	case a := <-got:
		if a.err != nil && !errors.Is(a.err, io.EOF) {
			return "", a.err
		}
		return strings.TrimSpace(a.line), nil
	}
}

// readYes reads the answer to a [y/N] question.
func readYes(ctx context.Context, in *bufio.Reader) (bool, error) {
	ans, err := readAnswer(ctx, in)
	ans = strings.ToLower(ans)
	return ans == "y" || ans == "yes", err
}

// otherEnrollments lists the files in this configuration's folder, at any depth, that hold another
// enrollment: another box's configuration, as a computer with a box on each of several gateways has,
// or a ct-exec node's token or secrets, which it keeps in exec by default (internal/execnode). A copy
// of this box's own configuration is none of them. A folder that cannot be read may hold one, and so
// may a .json file that others can read, so both count.
func otherEnrollments(env Env) []string {
	dir := filepath.Dir(env.ConfigPath)
	own, ownErr := LoadConfig(env.ConfigPath)
	var others []string
	// os.DirFS follows a link at the folder itself, where filepath.WalkDir stops.
	_ = fs.WalkDir(os.DirFS(dir), ".", func(name string, e fs.DirEntry, err error) error {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				others = append(others, path)
			}
			return nil
		}
		if !e.Type().IsRegular() || path == env.ConfigPath {
			return nil
		}
		cfg, err := LoadConfig(path)
		if err == nil && ownErr == nil && cfg.Box == own.Box && cfg.Server == own.Server {
			return nil
		}
		var mode *privfile.ModeError
		if err == nil && (cfg.Box != "" || cfg.Token != "") || errors.As(err, &mode) && strings.HasSuffix(path, ".json") ||
			e.Name() == "secrets.json" {
			others = append(others, path)
		}
		return nil
	})
	return others
}

// localFiles names what uninstall deletes: the whole ~/.communitytokens folder, or the configuration
// file alone when it is elsewhere, when the folder holds another enrollment, or when another box's
// service runs from there.
func localFiles(env Env) (target string, wholeFolder bool) {
	dir := filepath.Dir(env.ConfigPath)
	unit := installedUnit()
	otherService := !unitServesConfig(env, unit) && (strings.Contains(unit, dir) || strings.Contains(unit, xmlEscape(dir)))
	if filepath.Base(dir) == ".communitytokens" && !otherService && len(otherEnrollments(env)) == 0 {
		return dir, true
	}
	return env.ConfigPath, false
}
