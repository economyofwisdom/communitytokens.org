// Package agent is ct-agent, the program a producer runs on their own computer.
//
// Enroll trades the enrollment code from communitytokens.org for the box's token once the producer
// confirms in the browser. Run keeps one outbound websocket to the gateway and relays only
// GET /v1/models and POST /v1/chat/completions, /v1/images/generations, /v1/audio/speech, and
// /v1/audio/transcriptions, for the shared models only, to the engine on 127.0.0.1. Nothing else
// on the computer is reachable through it.
package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/past5/communitytokens.org/internal/engine"
	"github.com/past5/communitytokens.org/internal/hw"
	"github.com/past5/communitytokens.org/internal/privfile"
	"github.com/past5/communitytokens.org/internal/proto"
)

// Version is the agent version on the card, and Revision the commit it was built from.
// scripts/build.sh stamps both with
// -ldflags "-X github.com/past5/communitytokens.org/internal/agent.Version=... -X ...agent.Revision=...".
var (
	Version  = "0.1.12"
	Revision = "dev"
)

// serverSideToolWarning reminds producers to share only a plain model server without server-side
// MCP or tool execution enabled on the shared loopback port.
const serverSideToolWarning = "Note: point ct-agent at a plain model server with server-side MCP and tool execution disabled."

// DefaultServer is the gateway an agent enrolls with unless told otherwise.
const DefaultServer = "https://communitytokens.org"

// DefaultKeepAlive is how long run asks Ollama to keep a shared model loaded after each call, so
// a box that sits idle between calls answers without loading the model again (about 11 s for
// Qwen4). Ollama's own default is 5 minutes. A native chat carries the keep-alive; a call through
// Ollama's /v1 passthrough carries none, so a refresh sends it after the answer (keepalive.go).
// Other engines keep their own setting.
const DefaultKeepAlive = 30 * time.Minute

const (
	enrollWait     = 10 * time.Minute // an enrollment's life: Confirm comes within it
	maxBackoff     = 30 * time.Second
	readLimit      = 16 << 20 // a req frame carries up to 10 MiB of multipart audio in base64
	dialTimeout    = 15 * time.Second
	welcomeTimeout = 10 * time.Second
	sendTimeout    = 10 * time.Second
	apiTimeout     = 30 * time.Second
	maxAPIBody     = 1 << 20
	maxEngineJSON  = 4 << 20 // a model list, or a non-streamed answer read for its token counts
	maxSSELine     = 1 << 20
	chunkSize      = 32 << 10
	stableAfter    = 15 * time.Second // a connection this old starts the reconnect delays again at 1 s
	// cardEvery is how often the gateway takes a hello after a connection's first (Hub.CardEvery):
	// it drops one sooner, so run waits this long after the last card before sending the next.
	cardEvery = 10 * time.Second
)

// ErrNotEnrolled means there is no configuration: this computer has not been enrolled.
var ErrNotEnrolled = errors.New("not enrolled")

// Config is what enroll saves and run reads, at ~/.communitytokens/config.json with mode 0600.
// Token is the box token: it lets this computer serve the box, and it is never printed. It is
// empty when the producer enrolled with --no-save-token; TokenFromSupervisor then records that the
// program supervising ct-agent run holds the token and supplies it at each start (ADR 0021).
type Config struct {
	Server              string   `json:"server"`
	Box                 string   `json:"box"`
	Token               string   `json:"token,omitempty"`
	TokenFromSupervisor bool     `json:"token_from_supervisor,omitempty"`
	Models              []string `json:"models"`
	// ShareAll is --model all saved as a lasting choice: run shares every model the engine serves,
	// on each rescan too, and withdraws those it stops serving. Models then holds what the engine
	// served when it was saved, which an agent that predates the field shares instead.
	ShareAll       bool     `json:"share_all,omitempty"`
	EngineBaseURL  string   `json:"engine_base_url"`
	AllowTools     bool     `json:"allow_tools,omitempty"`
	AllowEndpoints []string `json:"allow_endpoints,omitempty"`
	VouchedOnly    bool     `json:"vouched_only,omitempty"`
}

// TokenLinePrefix starts the one line enroll --no-save-token prints with the new box token, so the
// supervisor that ran enroll can read the token from standard output and keep it (ADR 0021). The
// token follows the prefix to the end of the line.
const TokenLinePrefix = "ct-box-token: " //nolint:gosec // G101: the label of an output line, which holds no credential

// supervisorFlags is how a supervisor hands run its box token.
const supervisorFlags = "--token-stdin or --token-fd N"

// DefaultConfigPath is ~/.communitytokens/config.json.
func DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".communitytokens", "config.json"), nil
}

// LoadConfig reads the configuration at path. ErrNotEnrolled (wrapped) when there is none.
func LoadConfig(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path) //nolint:gosec // G304: path is the producer's own configuration file, from --config or the default
	if errors.Is(err, fs.ErrNotExist) {
		return c, fmt.Errorf("%w: no configuration at %s; run the command from communitytokens.org to enroll this computer",
			ErrNotEnrolled, path)
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("reading %s: %w", path, err)
	}
	return c, nil
}

// SaveConfig writes c to path with mode 0600 through a temporary file renamed into place, so a
// crash never leaves half a configuration. A missing folder is made with mode 0700.
func SaveConfig(path string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return privfile.Write(path, append(b, '\n'))
}

// Env is what the agent uses of the computer it runs on. A zero field means the real thing; tests
// stand in for each.
type Env struct {
	ConfigPath string                                        // "" is ~/.communitytokens/config.json
	Out        io.Writer                                     // status lines; nil is standard output
	In         io.Reader                                     // the answer to "Share which model?"; nil takes model 1
	HTTP       *http.Client                                  // calls to the gateway's API
	EngineURL  string                                        // the engine enroll uses; "" finds Ollama, LM Studio, vLLM or llama-server, in that order, on their usual ports
	Hardware   func(context.Context) (proto.Hardware, error) // nil is hw.Detect
	Hostname   func() string                                 // nil is LocalHostName on macOS, os.Hostname elsewhere
	Sleep      func(context.Context, time.Duration) error    // the waits between reconnects and token polls
	PollEvery  time.Duration                                 // token polls during enroll; 0 is 2 s
	PingEvery  time.Duration                                 // heartbeat; 0 is 15 s
	Silence    time.Duration                                 // a gateway silent this long is gone; 0 is 45 s
	ShowWait   time.Duration                                 // how long to wait for a model's details from the engine; 0 is 5 s
	Now        func() time.Time
	After      func(time.Duration) <-chan time.Time // the heartbeat's waits, on Now's clock; nil is time.After
	// KeepAlive is how long Ollama keeps a shared model loaded after each call: each native chat
	// carries it, and a refresh sends it after a call through /v1. 0 sends none, which leaves
	// Ollama's own setting; ct-agent run passes DefaultKeepAlive unless --keep-alive says otherwise.
	KeepAlive time.Duration
	// Slots caps concurrent calls the gateway relays to this box (1..2); 0 uses the gateway default.
	Slots int
	// AllowTools opts into forwarding client-side OpenAI tool-calling fields (tools, tool_choice,
	// functions, function_call). Default false: ct-agent refuses tool fields locally.
	AllowTools bool
	// AllowToolsSet records that AllowTools was explicitly passed (e.g. --allow-tools=false on
	// configure or run), overriding a saved Config.AllowTools value.
	AllowToolsSet bool
	// AllowEndpoints restricts which endpoints ct-agent relays (subset of chat, images, speech,
	// transcriptions). Empty means allow every endpoint detected on the engine.
	AllowEndpoints []string
	// AllowEndpointsSet records that AllowEndpoints was explicitly passed, overriding Config.AllowEndpoints.
	AllowEndpointsSet bool
	// VouchedOnly restricts relayed calls on this box to peer-vouched consumer keys or enrolled
	// box owners. Default false (open to all keys).
	VouchedOnly bool
	// VouchedOnlySet records that VouchedOnly was explicitly passed on the command line, overriding
	// Config.VouchedOnly.
	VouchedOnlySet bool
	// RescanEvery is how often run reads the engine's model list again and sends the gateway the
	// models it shares now, since most engines tell no one their models changed. 0 polls nothing;
	// ct-agent run passes 30 s unless --rescan-every says otherwise.
	RescanEvery time.Duration
	// Ticker starts RescanEvery's ticks and returns a function that stops them; nil is time.NewTicker.
	Ticker func(time.Duration) (<-chan time.Time, func())
	// Token is the box token a supervisor supplied through --token-stdin or --token-fd. It takes
	// the place of the token in the configuration, for enroll's proof of possession and for run,
	// and is never written to disk or printed.
	Token string
	// NoSaveToken makes enroll save the configuration without the box token and print the token
	// once, on a line that starts with TokenLinePrefix, for the supervisor to keep.
	NoSaveToken bool
	// EngineKey is the key a supervisor gave this one process through --engine-key-fd (ADR 0022).
	// Every request to the engine carries it as "Authorization: Bearer EngineKey": detection's,
	// the model reads and every relayed call. It goes on no other request, and the agent neither
	// prints nor saves it. Enroll and configure take it only with EngineURL. Status sends none.
	EngineKey string
}

func (e Env) withDefaults() (Env, error) {
	if e.ConfigPath == "" {
		p, err := DefaultConfigPath()
		if err != nil {
			return e, err
		}
		e.ConfigPath = p
	}
	if e.Out == nil {
		e.Out = os.Stdout
	}
	e.Out = &lockedWriter{w: e.Out}
	if e.HTTP == nil {
		e.HTTP = &http.Client{Timeout: apiTimeout, CheckRedirect: noRedirect}
	}
	if e.Hardware == nil {
		e.Hardware = hw.Detect
	}
	if e.Hostname == nil {
		e.Hostname = hw.Hostname
	}
	if e.Sleep == nil {
		e.Sleep = sleep
	}
	if e.PollEvery <= 0 {
		e.PollEvery = 2 * time.Second
	}
	if e.PingEvery <= 0 {
		e.PingEvery = 15 * time.Second
	}
	if e.Silence <= 0 {
		e.Silence = 45 * time.Second
	}
	if e.ShowWait <= 0 {
		e.ShowWait = 5 * time.Second
	}
	if e.Now == nil {
		e.Now = time.Now
	}
	if e.After == nil {
		e.After = time.After
	}
	if e.Ticker == nil {
		e.Ticker = func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTicker(d)
			return t.C, t.Stop
		}
	}
	return e, nil
}

func (e Env) printf(format string, args ...any) { _, _ = fmt.Fprintf(e.Out, format, args...) }

// lockedWriter keeps lines from goroutines whole: fmt.Fprintf makes one Write per call.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func loopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// checkServer accepts the gateway's address: https, or http to this computer for local runs. It
// returns the address as scheme://host[:port].
func checkServer(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("server %q must be an address such as %s", raw, DefaultServer)
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && loopbackHost(u.Hostname()):
	default:
		return "", fmt.Errorf("server %q must use https", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

// checkEngineURL accepts only http://<loopback address>[:port]: an engine on this computer.
// Host names are refused, localhost included, since a name can resolve anywhere.
func checkEngineURL(raw string) error {
	u, err := url.Parse(raw)
	if err == nil && u.Scheme == "http" && u.User == nil && u.Opaque == "" && u.RawQuery == "" && !u.ForceQuery &&
		u.Fragment == "" && (u.Path == "" || u.Path == "/") {
		if ip := net.ParseIP(u.Hostname()); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return fmt.Errorf("engine address %q is not on 127.0.0.1: ct-agent forwards only to an engine on this computer, such as %s",
		raw, engine.OllamaURL)
}

// keyTransport sends the engine key on every request through rt.
type keyTransport struct {
	rt  http.RoundTripper
	key string
}

func (k keyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context()) // a RoundTripper must not change the caller's request
	req.Header.Set("Authorization", "Bearer "+k.key)
	return k.rt.RoundTrip(req)
}

// engineClient calls the engine, sending key, when there is one, as a bearer token on every
// request. Its dialer connects only to loopback addresses, and it follows no redirect and uses no
// proxy, so a relayed call, and the key, reach nothing but the engine on this computer.
func engineClient(key string) *http.Client {
	d := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
			return fmt.Errorf("refusing to connect to %s: the engine must be on 127.0.0.1", address)
		}
		return nil
	}}
	var rt http.RoundTripper = &http.Transport{Proxy: nil, DialContext: d.DialContext, MaxIdleConnsPerHost: 4, IdleConnTimeout: 90 * time.Second}
	if key != "" {
		rt = keyTransport{rt: rt, key: key}
	}
	return &http.Client{Transport: rt, CheckRedirect: noRedirect}
}

// call sends one request to the gateway's API and returns its status and body.
func (e Env) call(ctx context.Context, method, u string, body any, hdr map[string]string) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", "ct-agent/"+Version)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIBody))
	return resp.StatusCode, b, err
}

// apiError is the gateway's error message as the gateway wrote it.
func apiError(status int, body []byte) error {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
		return errors.New(e.Error.Message)
	}
	return fmt.Errorf("the gateway answered %d", status)
}

// thinkOff is {"think":false} for an Ollama model whose capabilities include thinking, which the
// gateway merges into calls that set neither think nor reasoning_effort. Otherwise nil. Ollama
// 0.40.21's /v1/chat/completions ignores think (probed 2026-12-11: Qwen4 still reasons), so the
// relay serves a model with ThinkOff through Ollama's native /api/chat with "think": false
// (ollama_native.go). numCtx is the model's own num_ctx parameter from the same reply, 0 when it
// sets none. read is false when Ollama's /api/show failed or took longer than wait: then nobody
// knows whether the model thinks, its calls keep the /v1 passthrough, and the caller says so.
func thinkOff(ctx context.Context, client *http.Client, info proto.EngineInfo, model string,
	wait time.Duration) (off json.RawMessage, numCtx int, read bool) {
	if info.Name != "Ollama" {
		return nil, 0, true
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"model": model})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, info.BaseURL+"/api/show", bytes.NewReader(body))
	if err != nil {
		return nil, 0, false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, false
	}
	defer func() { _ = resp.Body.Close() }()
	var show struct {
		Capabilities []string `json:"capabilities"`
		Parameters   string   `json:"parameters"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, maxEngineJSON)).Decode(&show) != nil {
		return nil, 0, false
	}
	if slices.Contains(show.Capabilities, "thinking") {
		off = json.RawMessage(`{"think":false}`)
	}
	return off, engine.NumCtx(show.Parameters), true
}

func modelNames(ms []proto.Model) []string {
	names := make([]string, len(ms))
	for i, m := range ms {
		names[i] = m.Name
	}
	return names
}

func hardwareLine(h proto.Hardware) string {
	var parts []string
	if h.Chip != "" {
		parts = append(parts, h.Chip)
	}
	if h.MemoryGB > 0 {
		parts = append(parts, fmt.Sprintf("%d GB memory", h.MemoryGB))
	}
	if h.GPU != "" && h.GPU != h.Chip {
		parts = append(parts, h.GPU)
	}
	if h.GPUCores > 0 {
		parts = append(parts, fmt.Sprintf("%d GPU cores", h.GPUCores))
	}
	for _, s := range []string{h.OS, h.Arch} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ", ")
}

func engineLine(info proto.EngineInfo) string {
	s := info.Name
	if info.Version != "" {
		s += " " + info.Version
	}
	return s + " at " + info.BaseURL
}

// contextText is "context N (label)", "context N" without a label, or "" without a context.
func contextText(m proto.Model) string {
	if m.ContextLength <= 0 {
		return ""
	}
	c := fmt.Sprintf("context %d", m.ContextLength)
	if m.ContextLabel != "" {
		c += " (" + m.ContextLabel + ")"
	}
	return c
}

func modelLine(m proto.Model) string {
	var parts []string
	for _, s := range []string{m.Parameters, m.Quantization, contextText(m)} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return m.Name
	}
	return m.Name + ": " + strings.Join(parts, ", ")
}

// apiAddress is the box's OpenAI-compatible base URL: https://<box>.<domain>/v1. A gateway on
// this computer has no box names, so there the box is named in a header.
func apiAddress(server, box string) string {
	u, err := url.Parse(server)
	if err != nil {
		return server
	}
	host := u.Hostname()
	if loopbackHost(host) || net.ParseIP(host) != nil {
		return server + "/v1 (with the header X-CT-Box: " + box + ")"
	}
	h := box + "." + host
	if p := u.Port(); p != "" {
		h = net.JoinHostPort(h, p)
	}
	return u.Scheme + "://" + h + "/v1"
}

// formatConfirm shows a six-character confirmation code as XXX-XXX.
func formatConfirm(c string) string {
	if len(c) == 6 {
		return c[:3] + "-" + c[3:]
	}
	return c
}

// matchModelIndex finds want in models by exact name, or by want+":latest" when want carries no tag.
func matchModelIndex(models []proto.Model, want string) int {
	if i := slices.IndexFunc(models, func(m proto.Model) bool { return m.Name == want }); i >= 0 {
		return i
	}
	if !strings.Contains(want, ":") {
		if i := slices.IndexFunc(models, func(m proto.Model) bool { return m.Name == want+":latest" }); i >= 0 {
			return i
		}
	}
	return -1
}

// chooseEngine picks one engine when discovery finds more than one. When wantModel is set and
// matches a model on one engine, that engine wins; with no terminal, an engine that currently has
// a model loaded or serving wins; with a terminal, the producer chooses from the list.
func chooseEngine(env Env, found []engine.Detected, wantModel string) (engine.Detected, error) {
	if len(found) == 0 {
		return engine.Detected{}, errors.New("no engine found")
	}
	if len(found) == 1 {
		return found[0], nil
	}
	if wantModel != "" && !strings.EqualFold(strings.TrimSpace(wantModel), "all") {
		for _, d := range found {
			if _, err := resolveModelList(d.Info, d.Models, wantModel, false); err == nil {
				return d, nil
			}
		}
	}
	defIdx := 0
	defEngine := found[0]
	for i, d := range found {
		if d.HasLoaded {
			defIdx = i
			defEngine = d
			break
		}
	}
	env.printf("Engines found on this computer:\n")
	for i, d := range found {
		env.printf("  %d. %s\n", i+1, engineLine(d.Info))
	}
	if env.In == nil {
		env.printf("Use which engine? [%d] %d (no terminal to ask; pass --engine URL to pick another)\n", defIdx+1, defIdx+1)
		return defEngine, nil
	}
	r := bufio.NewReader(env.In)
	for {
		env.printf("Use which engine? [%d] ", defIdx+1)
		line, err := r.ReadString('\n')
		ans := strings.TrimSpace(line)
		if err != nil && !errors.Is(err, io.EOF) {
			return engine.Detected{}, err
		}
		if ans == "" {
			return defEngine, nil
		}
		if n, e := strconv.Atoi(ans); e == nil && n >= 1 && n <= len(found) {
			return found[n-1], nil
		}
		env.printf("Type a number from 1 to %d, or press Enter for %d.\n", len(found), defIdx+1)
		if err != nil {
			return engine.Detected{}, errors.New("no engine chosen")
		}
	}
}

// normalizeEngineURL accepts either a bare loopback port ("8080" or ":8080") or an explicit
// loopback URL ("http://127.0.0.1:8080"), returning the normalized loopback URL without a trailing
// slash. Host names and non-loopback addresses are refused by checkEngineURL.
func normalizeEngineURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	portStr := strings.TrimPrefix(s, ":")
	if portStr != "" && allDigits(portStr) {
		p, err := strconv.Atoi(portStr)
		if err != nil || p < 1 || p > 65535 {
			return "", fmt.Errorf("engine port %q must be between 1 and 65535", raw)
		}
		return fmt.Sprintf("http://127.0.0.1:%d", p), nil
	}
	if err := checkEngineURL(s); err != nil {
		return "", err
	}
	return strings.TrimSuffix(s, "/"), nil
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// detectEngine resolves the engine and model list for enroll and configure: env.EngineURL when
// given (loopback port or IP only), otherwise every engine answering on the default loopback ports.
func detectEngine(ctx context.Context, env Env, wantModel string) (proto.EngineInfo, []proto.Model, error) {
	if env.EngineURL != "" {
		base, err := normalizeEngineURL(env.EngineURL)
		if err != nil {
			return proto.EngineInfo{}, nil, err
		}
		info, models, err := engine.DetectAt(engine.WithKey(ctx, env.EngineKey), base)
		if err != nil {
			return proto.EngineInfo{}, nil, fmt.Errorf("%w: start Ollama, LM Studio, vLLM, llama.cpp's llama-server or another OpenAI-compatible server on this computer and run the command again", err)
		}
		return info, models, nil
	}
	if env.EngineKey != "" {
		return proto.EngineInfo{}, nil, errors.New("an engine key goes only to the engine it is for: name that engine with --engine")
	}
	found, err := engine.DetectAll(ctx)
	if err != nil {
		var none *engine.NoEngineError
		if errors.As(err, &none) {
			return proto.EngineInfo{}, nil, err
		}
		return proto.EngineInfo{}, nil, fmt.Errorf("%w: start Ollama, LM Studio, vLLM or llama.cpp's llama-server on this computer and run the command again", err)
	}
	picked, err := chooseEngine(env, found, wantModel)
	if err != nil {
		return proto.EngineInfo{}, nil, err
	}
	return picked.Info, picked.Models, nil
}

// resolveModelList resolves a model specification ("name", "a,b", "all", or when allowNumbers is
// set, 1-based indices such as "1" or "1,2") against models, deduplicating in selection order.
func resolveModelList(info proto.EngineInfo, models []proto.Model, raw string, allowNumbers bool) ([]proto.Model, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("no model chosen")
	}
	if i := matchModelIndex(models, trimmed); i >= 0 {
		return []proto.Model{models[i]}, nil
	}
	if strings.EqualFold(trimmed, "all") {
		return slices.Clone(models), nil
	}
	parts := strings.Split(trimmed, ",")
	seen := map[int]bool{}
	var picked []proto.Model
	for _, p := range parts {
		tok := strings.TrimSpace(p)
		if tok == "" {
			return nil, fmt.Errorf("empty model name in %q", raw)
		}
		idx := -1
		if allowNumbers {
			if n, err := strconv.Atoi(tok); err == nil && n >= 1 && n <= len(models) {
				idx = n - 1
			}
		}
		if idx < 0 {
			idx = matchModelIndex(models, tok)
		}
		if idx < 0 {
			return nil, fmt.Errorf("model %s is not in %s, which has: %s", tok, info.Name, strings.Join(modelNames(models), ", "))
		}
		if !seen[idx] {
			seen[idx] = true
			picked = append(picked, models[idx])
		}
	}
	return picked, nil
}

// chooseModels returns the models to share: want when it is given (a single name, comma-separated
// names, or "all"), otherwise the producer's answer to "Share which model? [1]" (Enter takes 1;
// comma-separated numbers like "1,2" or "all" share multiple models).
func chooseModels(env Env, info proto.EngineInfo, models []proto.Model, want string) ([]proto.Model, error) {
	if want != "" {
		return resolveModelList(info, models, want, false)
	}
	if env.In == nil {
		env.printf("Share which model? [1] 1 (no terminal to ask)\n")
		return []proto.Model{models[0]}, nil
	}
	r := bufio.NewReader(env.In)
	for {
		env.printf("Share which model? [1] ")
		line, err := r.ReadString('\n')
		ans := strings.TrimSpace(line)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		if ans == "" {
			return []proto.Model{models[0]}, nil
		}
		if picked, rerr := resolveModelList(info, models, ans, true); rerr == nil {
			return picked, nil
		}
		env.printf("Type a number from 1 to %d, or press Enter for 1.\n", len(models))
		if err != nil {
			return nil, errors.New("no model chosen")
		}
	}
}

// Enroll enrolls this computer with the gateway at server ("" is communitytokens.org) using code,
// the enrollment code the page showed. It prints the machine and its models, shares model (or
// asks which), redeems the code, prints the confirmation code for the producer to type on the
// page, waits for Confirm, and saves the box token with mode 0600.
//
// When the saved configuration holds a box token for this same server, it goes along at redeem as
// box_token: that proves possession when the code re-enrolls the box this computer serves. The
// gateway compares it with the enrollment's own box only.
func Enroll(ctx context.Context, env Env, code, server, model string) error {
	env, err := env.withDefaults()
	if err != nil {
		return err
	}
	if server == "" {
		server = DefaultServer
	}
	if server, err = checkServer(server); err != nil {
		return err
	}
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 128 || strings.ContainsAny(code, " \t\r\n/?#&%") {
		return errors.New("the enrollment code is missing or malformed: copy the whole command from communitytokens.org")
	}
	// A config.json that exists but cannot be read stops enroll before the code is redeemed: taking
	// the flags' defaults in its place would turn off the producer controls it holds.
	old, oldErr := LoadConfig(env.ConfigPath)
	if oldErr != nil && !errors.Is(oldErr, ErrNotEnrolled) {
		return fmt.Errorf("%w: fix the file and enroll again; it holds this computer's box token and producer controls", oldErr)
	}

	info, models, err := detectEngine(ctx, env, model)
	if err != nil {
		return err
	}
	if err := checkEngineURL(info.BaseURL); err != nil {
		return err
	}
	hwInfo, err := env.Hardware(ctx)
	if err != nil {
		return fmt.Errorf("reading this computer's hardware: %w", err)
	}
	host := env.Hostname()
	if host == "" {
		return errors.New("could not read this computer's name")
	}

	env.printf("This computer: %s\n", host)
	env.printf("  %s\n", hardwareLine(hwInfo))
	env.printf("Engine: %s\n", engineLine(info))
	env.printf("%s\n", serverSideToolWarning)
	var chosen []proto.Model
	picks, shareAll := unservedPicks(model), isAll(model)
	switch {
	case len(models) == 0 && shareAll:
		env.printf("%s\n", noModelServedAll(info))
	case len(models) == 0:
		env.printf("%s\n", noModelServed(info, picks))
	default:
		env.printf("Models:\n")
		for i, m := range models {
			env.printf("  %d. %s\n", i+1, modelLine(m))
		}
		if chosen, err = chooseModels(env, info, models, model); err != nil {
			return err
		}
		picks = modelNames(chosen)
	}
	client := engineClient(env.EngineKey)
	for i := range chosen {
		var read bool
		if chosen[i].ThinkOff, _, read = thinkOff(ctx, client, info, chosen[i].Name, env.ShowWait); !read {
			env.printf("Could not read %s's details; thinking stays on.\n", chosen[i].Name)
		}
		// The card keeps the context detection read, as run's first hello does: what the engine serves
		// (the Modelfile's num_ctx, or /api/ps for a loaded model), else the model's maximum. The native
		// chat asks for no other context, so the two agree whenever the model's load state is the same.
		if c := contextText(chosen[i]); c != "" {
			env.printf("Sharing %s: %s.\n", chosen[i].Name, c)
		} else {
			env.printf("Sharing %s.\n", chosen[i].Name)
		}
	}

	// A re-enrollment keeps each producer control saved in config.json unless this command passed
	// its flag, as configure and run do, so enrolling again without --vouched-only leaves a
	// vouched-only box vouched-only. A computer with no configuration takes the flags as given.
	allowTools, allowEndpoints, vouchedOnly := env.AllowTools, proto.NormalizeCapabilities(env.AllowEndpoints), env.VouchedOnly
	if oldErr == nil {
		allowTools = old.AllowTools || env.AllowTools
		if env.AllowToolsSet {
			allowTools = env.AllowTools
		}
		if !env.AllowEndpointsSet {
			allowEndpoints = proto.NormalizeCapabilities(old.AllowEndpoints)
		}
		vouchedOnly = old.VouchedOnly || env.VouchedOnly
		if env.VouchedOnlySet {
			vouchedOnly = env.VouchedOnly
		}
	}
	caps := filterCapabilities(engine.ProbeCapabilities(ctx, client, info), allowEndpoints)
	card := proto.Card{Hostname: host, Hardware: hwInfo, Engine: info, Models: chosen, AgentVersion: Version, Capabilities: caps, AllowTools: allowTools, VouchedOnly: vouchedOnly}
	body := map[string]any{"code": code, "card": card}
	switch {
	case env.Token != "":
		body["box_token"] = env.Token
	case oldErr == nil && old.Server == server && old.Token != "":
		body["box_token"] = old.Token
	}
	status, resp, err := env.call(ctx, http.MethodPost, server+"/api/enroll/redeem", body, nil)
	if err != nil {
		return fmt.Errorf("reaching %s: %w", server, err)
	}
	if status != http.StatusOK {
		return apiError(status, resp)
	}
	var rd struct {
		RedeemSecret string `json:"redeem_secret"`
		ConfirmCode  string `json:"confirm_code"`
	}
	if json.Unmarshal(resp, &rd) != nil || rd.RedeemSecret == "" || rd.ConfirmCode == "" {
		return errors.New("the gateway's answer to the code lacks a secret or a confirmation code")
	}
	env.printf("\nConfirmation code: %s\n", formatConfirm(rd.ConfirmCode))
	env.printf("Type it on the page and press Confirm.\n")
	env.printf("Waiting for Confirm on the page (up to 10 minutes).\n")

	box, token, err := pollToken(ctx, env, server, code, rd.RedeemSecret)
	if err != nil {
		return err
	}
	cfg := Config{Server: server, Box: box, Token: token, Models: picks, ShareAll: shareAll, EngineBaseURL: info.BaseURL,
		AllowTools: allowTools, AllowEndpoints: allowEndpoints, VouchedOnly: vouchedOnly}
	if env.NoSaveToken {
		cfg.Token, cfg.TokenFromSupervisor = "", true
	}
	if err := SaveConfig(env.ConfigPath, cfg); err != nil {
		return fmt.Errorf("saving %s: %w", env.ConfigPath, err)
	}
	env.printf("\nEnrolled %s.\n", box)
	env.printf("API: %s\n", apiAddress(server, box))
	env.printf("Card: %s/#%s\n", server, box)
	if env.NoSaveToken {
		env.printf("Saved the configuration in %s without the box token\n", env.ConfigPath)
		env.printf("%s%s\n", TokenLinePrefix, token)
		env.printf("Serve it with: ct-agent run --token-stdin, with the box token on standard input\n")
		return nil
	}
	env.printf("Saved the box token in %s\n", env.ConfigPath)
	env.printf("Serve it with: ct-agent run\n")
	return nil
}

// Configure updates the saved engine address and shared model for an already-enrolled box without
// burning a new enrollment code. Server, box name and box token stay unchanged; the next ct-agent
// run sends the refreshed hardware, engine and model card to the gateway in its opening hello.
func Configure(ctx context.Context, env Env, model string) error {
	env, err := env.withDefaults()
	if err != nil {
		return err
	}
	cfg, err := LoadConfig(env.ConfigPath)
	if err != nil {
		return err
	}
	if cfg.Box == "" || (cfg.Token == "" && !cfg.TokenFromSupervisor) || cfg.Server == "" {
		return fmt.Errorf("%s lacks a box, token or server: enroll again from communitytokens.org", env.ConfigPath)
	}
	info, models, err := detectEngine(ctx, env, model)
	if err != nil {
		return err
	}
	if err := checkEngineURL(info.BaseURL); err != nil {
		return err
	}
	hwInfo, err := env.Hardware(ctx)
	if err != nil {
		return fmt.Errorf("reading this computer's hardware: %w", err)
	}
	host := env.Hostname()
	if host == "" {
		return errors.New("could not read this computer's name")
	}

	env.printf("Box: %s\n", cfg.Box)
	env.printf("This computer: %s\n", host)
	env.printf("  %s\n", hardwareLine(hwInfo))
	env.printf("Engine: %s\n", engineLine(info))
	env.printf("%s\n", serverSideToolWarning)
	if len(models) == 0 {
		// Without --model the configured models stay; they are shared once the engine loads them.
		if model != "" {
			cfg.Models, cfg.ShareAll = unservedPicks(model), isAll(model)
		}
		if cfg.ShareAll {
			env.printf("%s\n", noModelServedAll(info))
		} else {
			env.printf("%s\n", noModelServed(info, cfg.Models))
		}
	} else {
		env.printf("Models:\n")
		for i, m := range models {
			env.printf("  %d. %s\n", i+1, modelLine(m))
		}
		chosen, err := chooseModels(env, info, models, model)
		if err != nil {
			return err
		}
		for _, shared := range chosen {
			if c := contextText(shared); c != "" {
				env.printf("Sharing %s: %s.\n", shared.Name, c)
			} else {
				env.printf("Sharing %s.\n", shared.Name)
			}
		}
		// Every pick here is explicit, at the prompt, by --model, or model 1 with no terminal to
		// ask, so it replaces a saved share-all choice; --model all alone saves one.
		cfg.Models, cfg.ShareAll = modelNames(chosen), isAll(model)
	}

	cfg.EngineBaseURL = info.BaseURL
	if env.AllowToolsSet || env.AllowTools {
		cfg.AllowTools = env.AllowTools
	}
	if env.AllowEndpointsSet {
		cfg.AllowEndpoints = proto.NormalizeCapabilities(env.AllowEndpoints)
	}
	if env.VouchedOnlySet || env.VouchedOnly {
		cfg.VouchedOnly = env.VouchedOnly
	}
	if err := SaveConfig(env.ConfigPath, cfg); err != nil {
		return fmt.Errorf("saving %s: %w", env.ConfigPath, err)
	}
	env.printf("Updated %s.\n", env.ConfigPath)
	env.printf("Start or restart ct-agent run to publish the updated card.\n")
	return nil
}

// unservedPicks returns the models --model names (comma-separated, deduplicated) for an engine
// that serves none yet, so nothing can check them. "all" names none: it means what the engine
// serves, and that is nothing.
func unservedPicks(want string) []string {
	var picks []string
	for _, p := range strings.Split(want, ",") {
		p = strings.TrimSpace(p)
		if p != "" && !strings.EqualFold(p, "all") && !slices.Contains(picks, p) {
			picks = append(picks, p)
		}
	}
	return picks
}

// isAll reports whether --model is "all": share every model the engine serves, now and later.
func isAll(want string) bool { return strings.EqualFold(strings.TrimSpace(want), "all") }

// noModelServedAll is noModelServed for a box saved to share every model the engine serves.
func noModelServedAll(info proto.EngineInfo) string {
	return info.Name + " serves no model yet, so the box is saved with no models served; ct-agent run shares every model it serves once one loads, on its next rescan."
}

// noModelServed is the line enroll and configure print when the engine answers but serves no
// model yet: the box is saved anyway, and ct-agent run shares the configured models once they load.
func noModelServed(info proto.EngineInfo, picks []string) string {
	line := info.Name + " serves no model yet, so the box is saved with no models served"
	if len(picks) == 0 {
		return line + "; name the models to share with ct-agent configure --model NAME once the engine loads them."
	}
	return line + "; ct-agent run shares " + strings.Join(picks, ", ") + " once the engine loads them, on its next rescan."
}

// pollToken asks for the box token every PollEvery until Confirm (202 until then), for up to the
// enrollment's 10 minutes. The code goes in the X-Enroll-Code header, which Caddy keeps out of its
// logs, never in the URL.
func pollToken(ctx context.Context, env Env, server, code, redeem string) (box, token string, err error) {
	deadline := env.Now().Add(enrollWait)
	u := server + "/api/enroll/token"
	hdr := map[string]string{"X-Enroll-Code": code, "X-Redeem-Secret": redeem}
	warned := false
	for {
		status, body, err := env.call(ctx, http.MethodGet, u, nil, hdr)
		switch {
		case ctx.Err() != nil:
			return "", "", errors.New("enrollment stopped before Confirm")
		case err != nil:
			if !warned {
				env.printf("Cannot reach %s (%v); trying again.\n", server, err)
				warned = true
			}
		case status == http.StatusOK:
			var tk struct {
				Box   string `json:"box"`
				Token string `json:"token"`
			}
			if json.Unmarshal(body, &tk) != nil || tk.Box == "" || tk.Token == "" {
				return "", "", errors.New("the gateway's answer lacks the box token")
			}
			return tk.Box, tk.Token, nil
		case status == http.StatusAccepted:
		default:
			return "", "", apiError(status, body)
		}
		if !env.Now().Before(deadline) {
			return "", "", errors.New("no Confirm within 10 minutes: start again on communitytokens.org")
		}
		if err := env.Sleep(ctx, env.PollEvery); err != nil {
			return "", "", errors.New("enrollment stopped before Confirm")
		}
	}
}

// Status prints the saved configuration (never the token), whether the engine answers with the
// shared models, and the box's status on the gateway.
func Status(ctx context.Context, env Env) error {
	env, err := env.withDefaults()
	if err != nil {
		return err
	}
	cfg, err := LoadConfig(env.ConfigPath)
	if errors.Is(err, ErrNotEnrolled) {
		env.printf("Not enrolled: no configuration at %s.\n", env.ConfigPath)
		env.printf("Run the command from communitytokens.org to enroll this computer.\n")
		return ErrNotEnrolled
	}
	if err != nil {
		return err
	}
	env.printf("Box: %s\n", cfg.Box)
	env.printf("Server: %s\n", cfg.Server)
	switch {
	case cfg.Token != "":
		env.printf("Box token: saved in the configuration\n")
	case cfg.TokenFromSupervisor:
		env.printf("Box token: supplied by the supervisor to ct-agent run (--token-stdin or --token-fd); not saved\n")
	default:
		env.printf("Box token: missing; enroll again or supply it with --token-stdin or --token-fd\n")
	}
	env.printf("API: %s\n", apiAddress(cfg.Server, cfg.Box))
	env.printf("Shared models: %s\n", strings.Join(cfg.Models, ", "))
	if cfg.AllowTools {
		env.printf("Tool calls: enabled\n")
	} else {
		env.printf("Tool calls: disabled\n")
	}
	if eps := proto.NormalizeCapabilities(cfg.AllowEndpoints); len(eps) > 0 {
		env.printf("Allowed endpoints: %s\n", strings.Join(eps, ", "))
	}
	if cfg.VouchedOnly {
		env.printf("Access: vouched keys and box owners only\n")
	}
	if err := checkEngineURL(cfg.EngineBaseURL); err != nil {
		env.printf("Engine: %v\n", err)
	} else if info, models, err := engine.DetectAt(ctx, strings.TrimSuffix(cfg.EngineBaseURL, "/")); err != nil {
		env.printf("Engine: not answering at %s\n", cfg.EngineBaseURL)
	} else {
		var missing []string
		for _, n := range cfg.Models {
			if !slices.Contains(modelNames(models), n) {
				missing = append(missing, n)
			}
		}
		line := engineLine(info)
		if len(missing) > 0 {
			line += "; missing " + strings.Join(missing, ", ")
		}
		env.printf("Engine: %s\n", line)
	}
	status, body, err := env.call(ctx, http.MethodGet, cfg.Server+"/api/boxes/"+url.PathEscape(cfg.Box), nil, nil)
	switch {
	case err != nil:
		env.printf("Box status: cannot reach %s (%v)\n", cfg.Server, err)
	case status == http.StatusOK:
		var card struct {
			Status string `json:"status"`
		}
		_ = json.Unmarshal(body, &card)
		env.printf("Box status: %s\n", card.Status)
	default:
		env.printf("Box status: %v\n", apiError(status, body))
	}
	env.printf("Configuration: %s\n", env.ConfigPath)
	return nil
}

// errLocked: another process holds the run lock of this configuration.
var errLocked = errors.New("configuration in use by another run")

// fatalError ends Run: trying again cannot help.
type fatalError struct{ msg string }

func (e *fatalError) Error() string { return e.msg }

// errTokenRefused: the gateway answered 401 to the box token.
var errTokenRefused = errors.New("box token refused")

// errStopped: run was stopped while it waited to read the configuration again.
var errStopped = errors.New("stopped")

// Run serves the box until ctx ends. It takes the configuration's run lock, checks the engine,
// connects to the gateway, says hello with the card, and relays requests. When the connection
// drops it reconnects after 1, 2, 4 ... up to 30 s; a connection that lived 15 s starts the delays
// again at 1 s. When the gateway refuses the box token, run reads the configuration after the
// reconnect delay and, while it still holds the refused token, twice more, each after the
// enrollment poll interval plus 1 s; it carries on with a new token found there. It returns nil
// when ctx ends, and an error when another run holds the configuration, the configuration or
// engine is unusable, or the gateway refuses the box token and the configuration holds no new one.
// A box token in env.Token, from the supervisor, takes the place of the saved one; a refusal of it
// ends run at once, since the file holds no token the supervisor chose (ADR 0021).
func Run(ctx context.Context, env Env) error {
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
		return fmt.Errorf("%s: %w", env.ConfigPath, err)
	}
	if err := checkEngineURL(cfg.EngineBaseURL); err != nil {
		return err
	}
	if cfg.Box == "" {
		return fmt.Errorf("%s lacks a box: enroll again from communitytokens.org", env.ConfigPath)
	}
	supervised := env.Token != ""
	switch {
	case supervised:
		cfg.Token = env.Token
	case cfg.Token != "":
	case cfg.TokenFromSupervisor:
		return fmt.Errorf("%s holds no box token: this computer was enrolled with --no-save-token, so pass the token "+
			"to ct-agent run with %s", env.ConfigPath, supervisorFlags)
	default:
		return fmt.Errorf("%s holds no box token: pass it to ct-agent run with %s, or enroll again from communitytokens.org",
			env.ConfigPath, supervisorFlags)
	}
	// One run per configuration: two on one box token take turns replacing each other's
	// connection, and every call in flight fails with "box went offline". The lock file names the
	// holder's process and box.
	release, holder, err := lockRun(env.ConfigPath+".lock", cfg.Box)
	if errors.Is(err, errLocked) {
		return lockedOut(env, cfg, holder)
	}
	if err != nil {
		return fmt.Errorf("locking %s.lock: %w", env.ConfigPath, err)
	}
	defer release()
	r := &runner{env: env, cfg: cfg, server: server, supervised: supervised}
	if err := r.prepare(ctx); err != nil {
		return err
	}
	if supervised {
		r.say("box token: supplied by the supervisor, not saved")
	}
	r.say("%s: connecting to %s", cfg.Box, server)
	return r.loop(ctx)
}

// lockedOut is what Run does when another run holds the configuration's lock: holder is the lock
// file's "PID BOX". Running the install command again while run is open enrolls the box again
// and then starts a second run. When the open run serves the box the configuration names, it
// reads the new enrollment from the configuration itself (runner.reload), so the second run says
// so and returns nil, and install.sh exits 0. When the configuration now names another box, the
// second run fails and names the box being served. A lock from an agent older than the box in
// the lock file names no box, and the second run fails as before.
func lockedOut(env Env, cfg Config, holder string) error {
	f := strings.Fields(holder)
	who := "another ct-agent run"
	if len(f) > 0 {
		if _, e := strconv.Atoi(f[0]); e == nil {
			who += " (process " + f[0] + ")"
		}
	}
	switch {
	case len(f) == 2 && f[1] == cfg.Box:
		env.printf("%s is already serving %s from %s and takes any new enrollment saved there, so this run ends here\n",
			who, cfg.Box, env.ConfigPath)
		return nil
	case len(f) == 2 && validBox(f[1]):
		return fmt.Errorf("%s is serving %s from %s, which now names %s: stop it, then run ct-agent run again",
			who, f[1], env.ConfigPath, cfg.Box)
	}
	return fmt.Errorf("%s is already serving %s from %s: stop it first, since two runs on one box token knock each other offline",
		who, cfg.Box, env.ConfigPath)
}

// validBox reports whether s has a box name's characters, as the gateway names boxes: lowercase
// letters, digits and hyphens. The lock file is the agent's own, and the check keeps anything
// else written there out of the message.
func validBox(s string) bool {
	return s != "" && len(s) <= 63 && strings.Trim(s, "abcdefghijklmnopqrstuvwxyz0123456789-") == ""
}

// prepare reads the engine at the configuration's address for the shared models and builds the
// relay and the card the hello carries. Run calls it at start, and reload again when a new
// enrollment shares other models or another engine address; no session is open then, so nothing
// reads the relay or the card while prepare replaces them. Request numbers carry on.
func (r *runner) prepare(ctx context.Context) error {
	env, cfg := r.env, r.cfg
	base := strings.TrimSuffix(cfg.EngineBaseURL, "/")
	info, models, err := engine.DetectAt(engine.WithKey(ctx, env.EngineKey), base)
	if err != nil {
		return fmt.Errorf("%w: start the engine and run ct-agent run again", err)
	}
	info.BaseURL = base
	client := engineClient(env.EngineKey)
	var shared []proto.Model
	numCtx := map[string]int{} // each model's own num_ctx parameter
	for _, name := range sharedNames(cfg, modelNames(models)) {
		i := slices.IndexFunc(models, func(m proto.Model) bool { return m.Name == name })
		if i < 0 {
			env.printf("%s is not in %s at %s; it is not shared until it is back.\n", name, info.Name, base)
			continue
		}
		m := models[i]
		var read bool
		if m.ThinkOff, numCtx[m.Name], read = thinkOff(ctx, client, info, m.Name, env.ShowWait); !read {
			r.say("could not read %s's details; thinking stays on", m.Name) // so a slow or failing engine shows
		}
		shared = append(shared, m)
	}
	if cfg.ShareAll && len(shared) == 0 {
		r.say("%s at %s serves no model yet; the box goes online with no models, and a rescan shares every model it serves once one loads",
			info.Name, base)
	} else if len(cfg.Models) == 0 && !cfg.ShareAll {
		r.say("%s names no model to share; the box goes online with no models: name them with ct-agent configure --model NAME",
			env.ConfigPath)
	} else if len(shared) == 0 { // run still serves, with no models, until a rescan finds one loaded
		r.say("%s at %s has none of the shared models (%s); the box goes online with no models, and a rescan shares them once they load",
			info.Name, base, strings.Join(cfg.Models, ", "))
	}
	hwInfo, err := env.Hardware(ctx)
	if err != nil {
		return fmt.Errorf("reading this computer's hardware: %w", err)
	}
	allowTools := cfg.AllowTools || env.AllowTools
	if env.AllowToolsSet {
		allowTools = env.AllowTools
	}
	allowEndpoints := proto.NormalizeCapabilities(cfg.AllowEndpoints)
	if env.AllowEndpointsSet {
		allowEndpoints = proto.NormalizeCapabilities(env.AllowEndpoints)
	}
	epSet := map[string]bool{}
	for _, ep := range allowEndpoints {
		epSet[ep] = true
	}
	old := r.relay
	r.relay = &relay{base: base, client: client, shared: map[string]bool{}, native: nativeModels(info, shared, numCtx),
		keepAlive: env.KeepAlive, ollama: info.Name == "Ollama", now: env.Now, allowTools: allowTools, endpoints: epSet,
		say: r.say, keptAt: map[string]time.Time{}}
	if old != nil {
		r.relay.seq.Store(old.seq.Load())
	}
	for _, m := range shared {
		r.relay.shared[m.Name] = true
	}
	vouchedOnly := cfg.VouchedOnly || env.VouchedOnly
	if env.VouchedOnlySet {
		vouchedOnly = env.VouchedOnly
	}
	r.say("engine: %s", engineLine(info))
	r.say("%s", serverSideToolWarning)
	if allowTools {
		r.say("tool calls: enabled (--allow-tools)")
	} else {
		r.say("tool calls: disabled (pass --allow-tools to enable)")
	}
	if len(allowEndpoints) > 0 {
		r.say("allowed endpoints: %s", strings.Join(allowEndpoints, ", "))
	}
	if vouchedOnly {
		r.say("access: vouched keys and box owners only (--vouched-only)")
	}
	served, why := true, ""
	if len(r.relay.native) > 0 {
		served, why = nativeChat(ctx, env, r.say, client, info, base)
	}
	for _, m := range shared { // every model keeps the context detection read: what the engine serves
		_, native := r.relay.native[m.Name]
		switch {
		case !native:
		case served:
			line := m.Name + ": thinking off, through " + info.Name + "'s native chat"
			if c := contextText(m); c != "" {
				line += ", " + c
			}
			r.say("%s", line)
		default:
			r.say("%s: %s at %s %s, so thinking stays on", m.Name, info.Name, base, why)
			delete(r.relay.native, m.Name)
		}
		r.say("%s: %s", m.Name, loadedFor(info.Name, env.KeepAlive))
	}
	caps := filterCapabilities(engine.ProbeCapabilities(ctx, client, info), allowEndpoints)
	r.card = proto.Card{Hostname: env.Hostname(), Hardware: hwInfo, Engine: info, Models: shared, AgentVersion: Version,
		Slots: env.Slots, Capabilities: caps, AllowTools: allowTools, VouchedOnly: vouchedOnly}
	return nil
}

// nativeChat asks the engine whether it serves Ollama's native chat, once more after a second when
// the first check gets no answer, which say reports. why says what stopped it otherwise.
func nativeChat(ctx context.Context, env Env, say func(format string, args ...any), client *http.Client,
	info proto.EngineInfo, base string) (served bool, why string) {
	wait := env.ShowWait
	served, err := servesNativeChat(ctx, client, base, wait)
	if err != nil && ctx.Err() == nil {
		say("the native chat check got no answer from %s at %s %s; asking again in 1s", info.Name, base, noAnswer(err, wait))
		if env.Sleep(ctx, time.Second) == nil {
			served, err = servesNativeChat(ctx, client, base, wait)
		}
	}
	switch {
	case err != nil:
		return false, "did not answer the native chat check " + noAnswer(err, wait)
	case !served:
		return false, "does not serve its native chat"
	}
	return true, ""
}

type runner struct {
	env    Env
	cfg    Config
	server string
	card   proto.Card
	relay  *relay
	mu     sync.Mutex // card's models, while a session reads the card and rescan replaces them
	// listDown records that the last rescan could not read the engine's models; only the rescan
	// loop of the one session at a time touches it.
	listDown bool
	// supervised: the box token came from the supervisor (Env.Token). A refusal of it ends run,
	// since the configuration holds no token to take in its place.
	supervised bool
}

// say prints one timestamped status line.
func (r *runner) say(format string, args ...any) {
	r.env.printf("%s %s\n", r.env.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
}

func (r *runner) loop(ctx context.Context) error {
	var delay time.Duration
	for {
		welcomedAt, err := r.session(ctx)
		if ctx.Err() != nil {
			r.say("stopped: %s is offline", r.cfg.Box)
			return nil //nolint:nilerr // a stop (ctx ended) is a clean exit
		}
		var fatal *fatalError
		if errors.As(err, &fatal) {
			return err
		}
		refused := errors.Is(err, errTokenRefused)
		if refused && r.supervised { // the configuration holds no token to read in its place
			return &fatalError{"the gateway refused the box token from the supervisor for " + r.cfg.Box +
				": enroll again, then restart ct-agent run with the new token"}
		}
		what := "could not connect"
		if !welcomedAt.IsZero() {
			what = "disconnected"
			// Only a connection that lasted resets the delays: one replaced right after welcome,
			// by another agent on the same token, say, keeps them growing.
			if r.env.Now().Sub(welcomedAt) >= stableAfter {
				delay = 0
			}
		}
		if delay == 0 {
			delay = time.Second
		} else {
			delay = min(2*delay, maxBackoff)
		}
		if refused {
			r.say("the gateway refused the box token for %s; reading %s again in %s", r.cfg.Box, r.env.ConfigPath, delay)
		} else {
			r.say("%s (%s); reconnecting in %s", what, reason(err), delay)
		}
		if err := r.env.Sleep(ctx, delay); err != nil || ctx.Err() != nil {
			r.say("stopped: %s is offline", r.cfg.Box)
			return nil //nolint:nilerr // a stop during the wait is a clean exit
		}
		if refused {
			if err := r.reload(ctx); errors.Is(err, errStopped) {
				r.say("stopped: %s is offline", r.cfg.Box)
				return nil
			} else if err != nil {
				return err
			}
			r.say("%s has a new box token; connecting with it", r.env.ConfigPath)
		}
	}
}

// rereads is how many more times reload reads a configuration that still holds the refused token.
const rereads = 2

// reload reads the configuration after the gateway refused the box token. Enrolling the box again
// while run is open saves a new token there at enroll's next poll after Confirm, and Confirm drops
// this connection; the wait before reload covers that poll. When the file still holds the refused
// token, the poll may be late, so reload reads it again after the poll interval plus 1 s, at most
// rereads times. Run takes the new enrollment for the same box on the same server: the new token,
// and when the shared models or the engine address changed, those too, reading the engine again
// (prepare). It ends when the file names another box or server. It returns errStopped when ctx
// ends, or the wait fails, while it waits.
func (r *runner) reload(ctx context.Context) error {
	gone := "the gateway no longer accepts this computer's box token for " + r.cfg.Box
	cfg, err := LoadConfig(r.env.ConfigPath)
	for n := 0; err == nil && cfg.Token == r.cfg.Token && n < rereads; n++ {
		wait := r.env.PollEvery + time.Second
		r.say("%s still holds the refused box token; reading it again in %s", r.env.ConfigPath, wait)
		if err := r.env.Sleep(ctx, wait); err != nil || ctx.Err() != nil {
			return errStopped
		}
		cfg, err = LoadConfig(r.env.ConfigPath)
	}
	switch {
	case err != nil:
		return &fatalError{gone + ": " + err.Error()}
	case cfg.Token == "" || cfg.Token == r.cfg.Token:
		return &fatalError{gone + ": the box was enrolled again or its name released; enroll again from communitytokens.org"}
	case cfg.Server != r.cfg.Server || cfg.Box != r.cfg.Box:
		return &fatalError{gone + ": " + r.env.ConfigPath + " now names another box or server; start ct-agent run again"}
	}
	if cfg.EngineBaseURL == r.cfg.EngineBaseURL && slices.Equal(cfg.Models, r.cfg.Models) && cfg.ShareAll == r.cfg.ShareAll {
		r.cfg.Token = cfg.Token
		return nil
	}
	if err := checkEngineURL(cfg.EngineBaseURL); err != nil {
		return &fatalError{r.env.ConfigPath + ": " + err.Error()}
	}
	r.say("%s holds a new enrollment for %s, sharing %s; reading the engine again", r.env.ConfigPath, cfg.Box,
		strings.Join(cfg.Models, ", "))
	r.cfg = cfg
	if err := r.prepare(ctx); err != nil {
		return &fatalError{"the new enrollment in " + r.env.ConfigPath + ": " + err.Error()}
	}
	return nil
}

// currentCard returns a copy of the card the next hello carries.
func (r *runner) currentCard() proto.Card {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.card
	c.Models = slices.Clone(c.Models)
	return c
}

// sharedText names the shared models, or says there are none.
func sharedText(ms []proto.Model) string {
	if len(ms) == 0 {
		return "none until a shared model is served again"
	}
	return strings.Join(modelNames(ms), ", ")
}

// rescan reads the engine's model list once and shares the configured models it lists now. A
// model the engine stopped serving is withdrawn, and one it serves again returns, with the card
// details detection reads. Models the configuration does not name stay unshared. With none left
// the box stays online with no models, so the gateway refuses their calls with its reason and the
// next rescan can bring them back. It reports whether the shared set changed; when the engine
// does not answer, it keeps the set and says why, once until it answers again.
func (r *runner) rescan(ctx context.Context) bool {
	base := strings.TrimSuffix(r.cfg.EngineBaseURL, "/")
	listed, err := r.listed(ctx, base)
	if err != nil {
		if !r.listDown { // once per outage, not on every tick
			r.say("rescan: could not read the engine's models, so the shared models stay as they were: %v", err)
		}
		r.listDown = true
		return false
	}
	if r.listDown {
		r.say("rescan: the engine's models can be read again")
		r.listDown = false
	}
	old := r.currentCard().Models
	var shared []proto.Model
	var detected []proto.Model // read once, for a model that returns
	for _, name := range sharedNames(r.cfg, listed) {
		if !slices.Contains(listed, name) {
			continue
		}
		m := proto.Model{Name: name}
		if j := slices.IndexFunc(old, func(o proto.Model) bool { return o.Name == name }); j >= 0 {
			m = old[j] // keep what was read before, thinking setting included
		} else {
			if detected == nil {
				_, detected, _ = engine.DetectAt(engine.WithKey(ctx, r.env.EngineKey), base) // without it the card names the model only
			}
			if i := slices.IndexFunc(detected, func(d proto.Model) bool { return d.Name == name }); i >= 0 {
				m = detected[i]
			}
		}
		shared = append(shared, m)
	}
	if slices.Equal(modelNames(shared), modelNames(old)) { // quiet: run polls every 30 s by default
		return false
	}
	r.relay.setShared(shared)
	r.mu.Lock()
	r.card.Models = shared
	r.mu.Unlock()
	for _, m := range old {
		if !slices.Contains(modelNames(shared), m.Name) {
			r.say("rescan: %s is no longer served; withdrawn", m.Name)
		}
	}
	for _, m := range shared {
		if !slices.Contains(modelNames(old), m.Name) {
			r.say("rescan: %s is served again; shared", m.Name)
		}
	}
	return true
}

// sharedNames is the models cfg shares out of those the engine serves: every one with ShareAll,
// otherwise the configured names (prepare and rescan skip those the engine does not serve).
func sharedNames(cfg Config, served []string) []string {
	if cfg.ShareAll {
		return served
	}
	return cfg.Models
}

// listed reads the model names the engine's /v1/models lists now, in its order.
func (r *runner) listed(ctx context.Context, base string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/models", nil)
	if err != nil {
		return nil, err
	}
	resp, err := r.relay.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the engine answered %d", resp.StatusCode)
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxEngineJSON)).Decode(&list); err != nil {
		return nil, errors.New("the engine sent a model list ct-agent cannot read")
	}
	var names []string
	for _, d := range list.Data {
		if !slices.Contains(names, d.ID) {
			names = append(names, d.ID)
		}
	}
	return names, nil
}

// reason says in a few words why a connection ended.
func reason(err error) string {
	var ce websocket.CloseError
	switch {
	case err == nil, errors.Is(err, io.EOF), errors.Is(err, net.ErrClosed):
		return "connection closed"
	case errors.As(err, &ce) && ce.Reason != "":
		return "the gateway closed the connection: " + ce.Reason
	case errors.As(err, &ce):
		return "the gateway closed the connection"
	}
	return err.Error()
}

// session dials the gateway, says hello, waits for welcome and serves until the connection ends.
// It returns when the gateway welcomed the agent, or the zero time when it did not.
func (r *runner) session(ctx context.Context) (time.Time, error) {
	var never time.Time
	wsURL := "wss://" + strings.TrimPrefix(r.server, "https://") + "/agent/connect"
	if strings.HasPrefix(r.server, "http://") {
		wsURL = "ws://" + strings.TrimPrefix(r.server, "http://") + "/agent/connect"
	}
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	//nolint:bodyclose // coder/websocket: "You never need to close resp.Body yourself."
	ws, resp, err := websocket.Dial(dctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{
		"Authorization": {"Bearer " + r.cfg.Token}, "User-Agent": {"ct-agent/" + Version}}})
	cancel()
	if err != nil {
		if resp != nil {
			switch resp.StatusCode {
			case http.StatusUnauthorized:
				return never, errTokenRefused // loop reads the configuration once more before it gives up
			case http.StatusForbidden:
				return never, &fatalError{"the operator has disabled " + r.cfg.Box}
			}
			return never, fmt.Errorf("the gateway answered %d", resp.StatusCode)
		}
		return never, err
	}
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(readLimit)
	codec := proto.NewCodec(ws)
	hctx, hcancel := context.WithTimeout(ctx, welcomeTimeout)
	card := r.currentCard()
	err = codec.Send(hctx, proto.Frame{T: "hello", Card: &card})
	var w proto.Frame
	if err == nil {
		w, err = codec.Recv(hctx)
	}
	hcancel()
	if err != nil {
		return never, err
	}
	if w.T != "welcome" {
		return never, fmt.Errorf("the gateway answered hello with %q", w.T)
	}
	welcomedAt := r.env.Now()
	r.say("connected: %s is online at %s, sharing %s", r.cfg.Box, apiAddress(r.server, r.cfg.Box),
		strings.Join(modelNames(card.Models), ", "))
	return welcomedAt, r.serve(ctx, ws, codec)
}

// serve reads the gateway's frames until the connection ends or ctx does: it answers pings, relays
// each req in its own goroutine and aborts one on cancel. It pings every PingEvery and closes the
// connection after Silence with no frame. When it returns, every engine call it started has been
// aborted and has returned, so nothing keeps generating on this computer.
func (r *runner) serve(ctx context.Context, ws *websocket.Conn, codec *proto.Codec) error {
	// Frames and reads take ctx's values without its cancellation: a stop closes the websocket
	// cleanly (below), which ends the read, and an interrupted write would close it at once.
	noCancel := context.WithoutCancel(ctx)
	send := func(f proto.Frame) error {
		c, cancel := context.WithTimeout(noCancel, sendTimeout)
		defer cancel()
		return codec.Send(c, f)
	}
	reqCtx, cancelReqs := context.WithCancel(ctx) // the producer's Ctrl-C aborts engine calls too
	defer cancelReqs()
	var (
		mu       sync.Mutex
		inflight = map[uint64]context.CancelFunc{}
		reqs, bg sync.WaitGroup
		lastSeen atomic.Int64
		pongBusy atomic.Bool
		stop     = make(chan struct{})
	)
	lastSeen.Store(r.env.Now().UnixNano())
	bg.Add(3)
	go func() { // rescan: read the engine's list on each tick and send a new card in a later hello
		defer bg.Done()
		var tick <-chan time.Time // nil, which never fires, unless run polls
		if r.env.RescanEvery > 0 {
			var stopTick func()
			tick, stopTick = r.env.Ticker(r.env.RescanEvery)
			defer stopTick()
		}
		lastCard := r.env.Now()
		for {
			select {
			case <-stop:
				return
			case <-tick:
			}
			if !r.rescan(ctx) {
				continue
			}
			if wait := cardEvery - r.env.Now().Sub(lastCard); wait > 0 {
				select {
				case <-stop:
					return
				case <-r.env.After(wait):
				}
			}
			card := r.currentCard()
			if err := send(proto.Frame{T: "hello", Card: &card}); err != nil {
				r.say("sending the new model list failed: %v", err)
				continue
			}
			lastCard = r.env.Now()
			r.say("sent the gateway the shared models: %s", sharedText(card.Models))
		}
	}()
	go func() { // heartbeat; a close it decides on carries its reason, which the gateway's log shows
		defer bg.Done()
		for {
			select {
			case <-stop:
				return
			case <-r.env.After(r.env.PingEvery):
			}
			if quiet := r.env.Now().Sub(time.Unix(0, lastSeen.Load())); quiet >= r.env.Silence {
				why := fmt.Sprintf("no word from the gateway for %s", quiet.Round(time.Second))
				r.say("%s", why)
				_ = ws.Close(websocket.StatusGoingAway, why)
				return
			}
			if err := send(proto.Frame{T: "ping"}); err != nil {
				r.say("sending a ping failed: %v", err)
				_ = ws.Close(websocket.StatusGoingAway, "sending a ping failed")
				return
			}
		}
	}()
	go func() { // the producer stops the agent: close cleanly, so the box shows offline at once
		defer bg.Done()
		select {
		case <-ctx.Done():
			_ = ws.Close(websocket.StatusNormalClosure, "ct-agent stopped")
		case <-stop:
		}
	}()

	var err error
	for {
		var f proto.Frame
		if f, err = codec.Recv(noCancel); err != nil {
			break
		}
		lastSeen.Store(r.env.Now().UnixNano())
		switch f.T {
		case "ping":
			if pongBusy.CompareAndSwap(false, true) {
				bg.Add(1)
				go func() {
					defer bg.Done()
					_ = send(proto.Frame{T: "pong"})
					pongBusy.Store(false)
				}()
			}
		case "req":
			rc, cancel := context.WithCancel(reqCtx)
			mu.Lock()
			if old := inflight[f.ID]; old != nil {
				old() // an id reused while its request runs: the older one stops
			}
			inflight[f.ID] = cancel
			mu.Unlock()
			reqs.Add(1)
			go func() {
				defer reqs.Done()
				r.relay.serve(rc, send, f) // reload replaces relay only between sessions
				cancel()
				mu.Lock()
				delete(inflight, f.ID)
				mu.Unlock()
			}()
		case "cancel":
			mu.Lock()
			cancel := inflight[f.ID]
			mu.Unlock()
			if cancel != nil {
				cancel()
			}
		}
	}
	cancelReqs()
	reqs.Wait()
	close(stop)
	bg.Wait()
	return err
}

// relay answers the gateway's requests from the engine at base, for the shared models only.
// Chats for the models in native go to Ollama's /api/chat with thinking off (ollama_native.go),
// unless they carry a field that translation would drop (carriedNatively): those, and chats for
// every other model, go to /v1/chat/completions unchanged. On Ollama, a call through /v1 is
// followed by a keep-alive refresh (keepalive.go).
type relay struct {
	base       string
	client     *http.Client
	sharedMu   sync.RWMutex
	shared     map[string]bool  // replaced whole by setShared, read through isShared
	native     map[string]int   // model: the num_ctx its calls ask for
	keepAlive  time.Duration    // sent with each native chat and in each refresh; 0 sends none
	ollama     bool             // the engine is Ollama, so a call through its /v1 gets a refresh
	now        func() time.Time // the agent's clock, which times the refreshes
	allowTools bool             // producer opt-in for client-side OpenAI tool-calling fields
	endpoints  map[string]bool  // empty allows all endpoints; otherwise only listed capability names
	say        func(format string, args ...any)
	seq        atomic.Int64
	keptMu     sync.Mutex
	keptAt     map[string]time.Time // model: when Ollama last took its keep-alive from the agent
}

// filterCapabilities intersects probed capabilities with a producer's endpoint allowlist.
// When allow is empty, probed is returned unchanged. When probed is empty, nil is returned
// so the agent never advertises endpoints the engine did not report.
func filterCapabilities(probed, allow []string) []string {
	allowed := proto.NormalizeCapabilities(allow)
	if len(allowed) == 0 {
		return probed
	}
	if len(probed) == 0 {
		return nil
	}
	set := make(map[string]bool, len(allowed))
	for _, c := range allowed {
		set[c] = true
	}
	var out []string
	for _, c := range probed {
		if set[c] {
			out = append(out, c)
		}
	}
	return proto.NormalizeCapabilities(out)
}

func endpointCapability(path string) string {
	switch path {
	case "/v1/chat/completions":
		return proto.CapChat
	case "/v1/images/generations":
		return proto.CapImages
	case "/v1/audio/speech":
		return proto.CapSpeech
	case "/v1/audio/transcriptions":
		return proto.CapTranscriptions
	case "/v1/videos":
		return proto.CapVideos
	default:
		if _, _, ok := proto.ValidVideoJobPath(path); ok {
			return proto.CapVideos
		}
		return ""
	}
}

var (
	agentBlockedIntegrationKeys = []string{"integrations", "mcp_servers"}
	agentToolKeys               = []string{"tools", "tool_choice", "functions", "function_call"}
)

// checkChatPolicy enforces the producer's local security policy on a raw JSON chat completion body.
// Scanning the raw token stream catches duplicate top-level keys (such as "tools":[...],"tools":null)
// that map unmarshaling would overwrite. Vendor server-side MCP/integration keys are always refused
// with highest priority, and client-side tool-calling keys are refused unless --allow-tools is set.
// A JSON null value counts as absent for tool keys.
func (rl *relay) checkChatPolicy(rawBody []byte) string {
	dec := json.NewDecoder(bytes.NewReader(rawBody))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return ""
	}
	var toolErr string
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return "request body must be a JSON object"
		}
		k, ok := keyTok.(string)
		if !ok {
			return "request body must be a JSON object"
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return "request body must be a JSON object"
		}
		for _, b := range agentBlockedIntegrationKeys {
			if strings.EqualFold(k, b) {
				return "server-side tool integrations are not permitted on this box"
			}
		}
		if !rl.allowTools && toolErr == "" {
			for _, tk := range agentToolKeys {
				if strings.EqualFold(k, tk) && !bytes.Equal(bytes.TrimSpace(val), []byte("null")) {
					toolErr = "tool calls are disabled on this box"
				}
			}
		}
	}
	return toolErr
}

func (rl *relay) serve(ctx context.Context, send func(proto.Frame) error, req proto.Frame) {
	if capName := endpointCapability(req.Path); capName != "" && len(rl.endpoints) > 0 && !rl.endpoints[capName] {
		rl.say("refused %q %q: endpoint disabled by producer", req.Method, req.Path)
		reply(send, req.ID, http.StatusNotFound, "endpoint not shared on this box")
		return
	}
	switch {
	case req.Method == http.MethodGet && req.Path == "/v1/models":
		rl.models(ctx, send, req.ID)
	case req.Method == http.MethodPost && req.Path == "/v1/chat/completions":
		rl.chat(ctx, send, req)
	case req.Method == http.MethodPost && (req.Path == "/v1/images/generations" || req.Path == "/v1/audio/speech" || req.Path == "/v1/videos"):
		rl.jsonPost(ctx, send, req)
	case req.Method == http.MethodGet && func() bool { _, _, ok := proto.ValidVideoJobPath(req.Path); return ok }():
		rl.forwardMethod(ctx, send, req.ID, http.MethodGet, req.Path, "", nil, req.Path, "")
	case req.Method == http.MethodPost && req.Path == "/v1/audio/transcriptions":
		rl.transcription(ctx, send, req)
	default:
		rl.say("refused %q %q: endpoint not shared", req.Method, req.Path)
		reply(send, req.ID, http.StatusNotFound, "not found")
	}
}

// reply answers a request with a JSON error in the gateway's own shape.
func reply(send func(proto.Frame) error, id uint64, status int, msg string) {
	b, _ := json.Marshal(map[string]map[string]string{"error": {"message": msg}})
	for _, f := range []proto.Frame{
		{T: "head", ID: id, Status: status, Header: map[string]string{"Content-Type": "application/json"}},
		{T: "body", ID: id, Body: b},
		{T: "end", ID: id},
	} {
		if send(f) != nil {
			return
		}
	}
}

// models answers GET /v1/models with the engine's list, cut to the shared models.
func (rl *relay) models(ctx context.Context, send func(proto.Frame) error, id uint64) {
	n := rl.seq.Add(1)
	rl.say("request %d: model list", n)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rl.base+"/v1/models", nil)
	if err != nil {
		reply(send, id, http.StatusInternalServerError, "internal error")
		return
	}
	resp, err := rl.client.Do(req)
	if err != nil {
		rl.fail(ctx, send, id, n, "engine unavailable", err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxEngineJSON))
	if err != nil {
		rl.fail(ctx, send, id, n, "engine unavailable", err)
		return
	}
	if resp.StatusCode != http.StatusOK {
		rl.say("request %d failed: the engine answered %d", n, resp.StatusCode)
		reply(send, id, http.StatusBadGateway, fmt.Sprintf("engine answered %d", resp.StatusCode))
		return
	}
	rl.sharedMu.RLock()
	shared := rl.shared
	rl.sharedMu.RUnlock()
	list, err := filterModels(body, shared)
	if err != nil {
		rl.say("request %d failed: %v", n, err)
		reply(send, id, http.StatusBadGateway, "engine sent a model list ct-agent cannot read")
		return
	}
	for _, f := range []proto.Frame{
		{T: "head", ID: id, Status: http.StatusOK, Header: map[string]string{"Content-Type": "application/json"}},
		{T: "body", ID: id, Body: list},
		{T: "end", ID: id},
	} {
		if send(f) != nil {
			return
		}
	}
	rl.say("request %d done: 200", n)
}

// isShared reports whether model is shared now.
func (rl *relay) isShared(model string) bool {
	rl.sharedMu.RLock()
	defer rl.sharedMu.RUnlock()
	return rl.shared[model]
}

// setShared makes models the shared set. Calls already past the check carry on.
func (rl *relay) setShared(models []proto.Model) {
	m := make(map[string]bool, len(models))
	for _, x := range models {
		m[x.Name] = true
	}
	rl.sharedMu.Lock()
	rl.shared = m
	rl.sharedMu.Unlock()
}

// filterModels keeps the entries of an OpenAI model list whose id is shared; other fields stay.
func filterModels(body []byte, shared map[string]bool) ([]byte, error) {
	var list map[string]json.RawMessage
	if err := json.Unmarshal(body, &list); err != nil || list == nil {
		return nil, errors.New("the engine's model list is not a JSON object")
	}
	var data []json.RawMessage
	if err := json.Unmarshal(list["data"], &data); err != nil {
		return nil, errors.New("the engine's model list has no data")
	}
	kept := []json.RawMessage{}
	for _, d := range data {
		var m struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(d, &m) == nil && shared[m.ID] {
			kept = append(kept, d)
		}
	}
	list["data"], _ = json.Marshal(kept)
	return json.Marshal(list)
}

// fail ends a request whose engine call failed, quietly when the request was cancelled.
func (rl *relay) fail(ctx context.Context, send func(proto.Frame) error, id uint64, n int64, msg string, err error) {
	if ctx.Err() != nil {
		rl.say("request %d cancelled", n)
		return
	}
	rl.say("request %d failed: %s (%v)", n, msg, err)
	_ = send(proto.Frame{T: "error", ID: id, Err: msg})
}

// checkSharedJSON verifies a JSON request body names a single shared model and returns both the
// parsed object and model name. On failure it writes the 400 error reply and returns ok=false.
func (rl *relay) checkSharedJSON(send func(proto.Frame) error, req proto.Frame) (map[string]json.RawMessage, string, bool) {
	var body map[string]json.RawMessage
	if err := json.Unmarshal(req.Body, &body); err != nil || body == nil {
		reply(send, req.ID, http.StatusBadRequest, "request body must be a JSON object")
		return nil, "", false
	}
	if !proto.ModelKeyOnce(req.Body) { // the gateway refuses these first; the agent checks for itself
		reply(send, req.ID, http.StatusBadRequest, `request must name the model once, as "model"`)
		return nil, "", false
	}
	var model string
	if raw, ok := body["model"]; ok {
		_ = json.Unmarshal(raw, &model)
	}
	if model == "" {
		reply(send, req.ID, http.StatusBadRequest, "model is required")
		return nil, "", false
	}
	if !rl.isShared(model) {
		rl.say("refused a call for %q: not shared", model)
		reply(send, req.ID, http.StatusBadRequest, "model not shared: "+model)
		return nil, "", false
	}
	return body, model, true
}

// chat relays POST /v1/chat/completions to the engine for a shared model and streams the answer
// back as it comes. It prints the model and, when done, the engine's token counts; never text.
func (rl *relay) chat(ctx context.Context, send func(proto.Frame) error, req proto.Frame) {
	body, model, ok := rl.checkSharedJSON(send, req)
	if !ok {
		return
	}
	if msg := rl.checkChatPolicy(req.Body); msg != "" {
		rl.say("refused chat for %s: %s", model, msg)
		reply(send, req.ID, http.StatusBadRequest, msg)
		return
	}
	via := ""
	if _, ok := rl.native[model]; ok {
		if carriedNatively(body) {
			rl.serveNative(ctx, send, req, body, model)
			return
		}
		// A field the native chat would drop: the body goes to /v1 as it came, with the model's
		// thinking left on, so the field works as it does for every other model.
		via = ", through Ollama's OpenAI-compatible API: the native chat cannot carry the whole request"
	}
	rl.forward(ctx, send, req.ID, "/v1/chat/completions", "application/json", req.Body, model+via, model)
}

// jsonPost relays POST /v1/images/generations and POST /v1/audio/speech for a shared model.
func (rl *relay) jsonPost(ctx context.Context, send func(proto.Frame) error, req proto.Frame) {
	_, model, ok := rl.checkSharedJSON(send, req)
	if !ok {
		return
	}
	rl.forward(ctx, send, req.ID, req.Path, "application/json", req.Body, model+" ("+req.Path+")", model)
}

// transcription relays multipart/form-data POST /v1/audio/transcriptions for a shared model,
// preserving the Content-Type boundary and raw body bytes.
func (rl *relay) transcription(ctx context.Context, send func(proto.Frame) error, req proto.Frame) {
	var ct string
	for k, v := range req.Header {
		if http.CanonicalHeaderKey(k) == "Content-Type" {
			ct = v
			break
		}
	}
	model, err := proto.MultipartModel(ct, req.Body)
	if err != nil {
		reply(send, req.ID, http.StatusBadRequest, err.Error())
		return
	}
	if !rl.isShared(model) {
		rl.say("refused a call for %q: not shared", model)
		reply(send, req.ID, http.StatusBadRequest, "model not shared: "+model)
		return
	}
	rl.forward(ctx, send, req.ID, req.Path, ct, req.Body, model+" ("+req.Path+")", model)
}

// forward streams one validated POST call to rl.base+path and relays its response in chunks. keep
// is the shared model the call names, which a whole 2xx answer may keep loaded (forwardMethod).
func (rl *relay) forward(ctx context.Context, send func(proto.Frame) error, id uint64, path, contentType string, body []byte, label, keep string) {
	rl.forwardMethod(ctx, send, id, http.MethodPost, path, contentType, body, label, keep)
}

// forwardMethod streams one validated HTTP call to rl.base+path and relays its response in chunks.
// When keep names a model and the engine's answer goes out whole with a 2xx status, it settles
// before the end frame whether a keep-alive refresh is due (refreshDue), and sends the refresh
// after it (keepalive.go). An empty keep sends none.
func (rl *relay) forwardMethod(ctx context.Context, send func(proto.Frame) error, id uint64, method, path, contentType string, body []byte, label, keep string) {
	n := rl.seq.Add(1)
	start := time.Now()
	rl.say("request %d: %s", n, label)
	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}
	hreq, err := http.NewRequestWithContext(ctx, method, rl.base+path, bodyReader)
	if err != nil {
		reply(send, id, http.StatusInternalServerError, "internal error")
		return
	}
	if contentType != "" {
		hreq.Header.Set("Content-Type", contentType)
	}
	resp, err := rl.client.Do(hreq)
	if err != nil {
		rl.fail(ctx, send, id, n, "engine unavailable", err)
		return
	}
	defer func() { _ = resp.Body.Close() }() // before EOF this closes the engine connection, which ends the generation
	head := proto.Frame{T: "head", ID: id, Status: resp.StatusCode}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		head.Header = map[string]string{"Content-Type": ct}
	}
	if send(head) != nil {
		rl.say("request %d cancelled", n)
		return
	}
	m := newMeter(resp.Header.Get("Content-Type"))
	buf := make([]byte, chunkSize)
	for {
		k, rerr := resp.Body.Read(buf)
		if k > 0 {
			m.feed(buf[:k])
			if send(proto.Frame{T: "body", ID: id, Body: buf[:k]}) != nil {
				rl.say("request %d cancelled", n)
				return
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			rl.fail(ctx, send, id, n, "engine stopped mid-answer", rerr)
			return
		}
	}
	// Settled before the end frame, so a call that ends after this one sees its place in the window.
	// An end frame that fails leaves the place taken, as a refresh a dropped connection cuts short does.
	due := keep != "" && resp.StatusCode >= 200 && resp.StatusCode < 300 && rl.refreshDue(keep)
	if send(proto.Frame{T: "end", ID: id}) != nil {
		return
	}
	m.finish()
	rl.say("request %d done: %d%s, %.1f s", n, resp.StatusCode, m.tokens(), time.Since(start).Seconds())
	if due {
		rl.refresh(ctx, keep)
	}
}

// meter reads the engine's token counts beside the relay: the last "usage" object in an SSE
// stream, or the top-level usage of a JSON answer. It keeps at most one line or one JSON answer.
type meter struct {
	sse        bool
	buf        []byte
	overflow   bool
	have       bool
	prompt     int
	completion int
}

func newMeter(contentType string) *meter {
	mt, _, _ := mime.ParseMediaType(contentType)
	return &meter{
		sse:      mt == "text/event-stream",
		overflow: mt != "text/event-stream" && mt != "application/json",
	}
}

func (m *meter) feed(b []byte) {
	if !m.sse {
		if !m.overflow && len(m.buf)+len(b) <= maxEngineJSON {
			m.buf = append(m.buf, b...)
		} else {
			m.buf, m.overflow = nil, true
		}
		return
	}
	m.buf = append(m.buf, b...)
	for {
		i := bytes.IndexByte(m.buf, '\n')
		if i < 0 {
			break
		}
		m.line(m.buf[:i])
		m.buf = m.buf[i+1:]
	}
	if len(m.buf) > maxSSELine {
		m.buf = nil
	}
	m.buf = append([]byte(nil), m.buf...) // let the consumed part go
}

func (m *meter) line(l []byte) {
	data, ok := bytes.CutPrefix(bytes.TrimRight(l, "\r"), []byte("data:"))
	if ok && bytes.Contains(data, []byte(`"usage"`)) {
		m.usage(bytes.TrimSpace(data))
	}
}

func (m *meter) usage(b []byte) {
	var v struct {
		Usage *struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(b, &v) == nil && v.Usage != nil {
		m.have, m.prompt, m.completion = true, v.Usage.Prompt, v.Usage.Completion
	}
}

func (m *meter) finish() {
	if m.sse {
		m.line(m.buf)
	} else if !m.overflow {
		m.usage(m.buf)
	}
	m.buf = nil
}

func (m *meter) tokens() string {
	if !m.have {
		return ""
	}
	return fmt.Sprintf(", %d prompt + %d completion tokens", m.prompt, m.completion)
}
