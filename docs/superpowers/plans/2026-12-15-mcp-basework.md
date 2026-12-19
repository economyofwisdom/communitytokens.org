# MCP Basework Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The base that community tools plug into: `/mcp` on the MCP Go SDK as the keyed front door, Execution Nodes that dial in and run approved plugins in a WebAssembly sandbox, one permission chain, a counts-only ledger, signed receipts and kill switches. It adds no tool.

**Architecture:** The gateway serves `/mcp` through the SDK's stateless handler and builds the tool list for each request from the key it carries. A plugin tool call passes one chain of checks, then travels as a signed frame over a websocket the node dialled out, and the gateway writes one ledger row. The node (`ct-exec`) runs each call in a fresh wazero instance whose one way out is a host fetch that allows the manifest's hosts alone.

**Tech Stack:** Go 1.27.5, `github.com/modelcontextprotocol/go-sdk` v1.9.1, `github.com/google/jsonschema-go` v0.4.3 (draft 2020-12), `github.com/tetratelabs/wazero` v1.12.0, `github.com/coder/websocket`, SQLite (modernc), `crypto/ed25519`.

**Spec:** `docs/design/2026-12-15-mcp-basework-design.md` with ADRs 0017, 0018 and 0019 (accepted by the merge of #178). Where this plan pins a detail the spec leaves open, the plan's value is the decision and the stage's ADR records it.

## Stages

Each stage is one pull request and leaves working, tested software. A stage branches from the head of the one before it.

| Stage | Branch | Delivers |
|---|---|---|
| 1 | `feat/mcp-basework` | `/mcp` on the SDK with its guard, limiter and counts; the seven directory tools unchanged |
| 2 | `feat/mcp-nodes` | Tables, the manifest, wire frames, receipts, the node connection and the admin commands |
| 3 | `feat/mcp-chain` | One vouch check, the vouch cap, the NSFC hook, the permission chain and plugin tools on `/mcp` |
| 4 | `feat/mcp-sandbox` | The sandbox, the checked fetch, the plugin kit and the test plugin |
| 5 | `feat/mcp-exec` | `ct-exec`, the end-to-end test, the build and the release lists |
| 6 | `feat/mcp-conncore` | One connection core for the agent hub and the node hub, and one rate window |

The design's build order put the plugin kit and the test plugins last. They move into stage 4, since the sandbox's tests need a guest to run. Stage 5 holds the node program and the end-to-end test.

## Global Constraints

- The gateway runs no tool code and makes no outbound call. `internal/gateway` and `cmd/ct-gateway` import neither wazero nor the sandbox packages; stage 4 adds the depguard rule that enforces it.
- `ct-agent` is untouched: no file under `internal/agent/` or `cmd/ct-agent/` changes, and `internal/agent.Version` stays as it is.
- Tool arguments and tool results stay out of the database, the logs and Caddy's logs. The SDK's two `Logger` options stay nil. A log line about a tool call carries the node, the tool name, a status and a duration.
- The seven directory tools keep their names, descriptions, input schemas, annotations and results. Task 1.1's golden files hold them.
- Every refused plugin tool call answers with one fixed text, `toolRefused` (Task 3.4), whatever step refused it.
- Each kill switch and each revoked vouch applies on the next call, with no restart: the chain reads the database on every call.
- Manifest ceilings: timeout 30 000 ms, memory 256 MiB, result 262 144 bytes, 16 requests per call, response 4 194 304 bytes.
- Secrets: a node token is `cte_` plus 52 base32 characters and is stored as a SHA-256 hash. Tokens, keys and the receipt key stay out of files in the repository, commits, logs and chat. Examples write a key as `ctk_your_key`.
- Tests reach the loopback servers they start and nothing else. `time.Sleep` is forbidden by the linter: tests use the fake clock and channels.
- The coverage floor stays at 78.8. Logic lives in `internal/` with tests, and `cmd/ct-exec` stays thin.
- House prose on every doc, comment, commit and message string: no em dash, no "X, not Y", no filler words, Canadian spelling, and no sentence that opens with No, Nothing or Never.
- Commit subjects match `^(feat|fix|test|docs|build|ci|deploy|refactor|chore)(\([a-z0-9-]+\))?: ` within 72 characters, with no attribution lines.
- Rulings made while a stage runs go into `.superpowers/sdd/2026-12-15-mcp-basework/progress.md` in the worktree, and the pull request quotes the ruling it rests on.

## Closing a stage

Every stage ends with these steps, run by the coordinator on an otherwise idle machine.

- [ ] `./check.sh` passes, and its last line (`check.sh: 7 stages passed in N s (budget 60 s)`) goes into the pull request's Evidence.
- [ ] On macOS 27.2.1, where the test stage's sandbox refuses loopback (#177): run the six other stages one by one (`./check.sh fmt`, `hygiene`, `lint`, `types`, `secrets`, `vulns`), then `go test -race -shuffle=on -count=1 -timeout=120s -coverprofile=<tmp>/cover.out ./...`, and confirm `go tool cover -func=<tmp>/cover.out | tail -1` shows 78.8 or more. Evidence then says which stages ran, that the test stage did not, and gives the last lines of the direct run.
- [ ] A stage that changed a gate file runs `./check.sh selftest` and reports its last line.
- [ ] The pull request text follows `.github/pull_request_template.md`. Gate changes lists each gate file touched and why.
- [ ] The docs named in the stage's tasks are edited in the same branch.

## Review Focus

1. The gateway sits behind Caddy on a loopback listener and receives `Host: communitytokens.org`. The SDK's localhost protection answers 403 to that pairing unless it is switched off. A caller expects 200. (Task 1.2 `TestMCPBehindProxyHost`.)
2. Today's callers, the repository's own `examples/*.py` among them, send `Accept: application/json` alone. The SDK answers 400 to that header. A caller expects the answer it gets today. (Task 1.2 `TestMCPLegacyAccept`.)
3. The steward pauses tools, disables a plugin or a node, or a voucher revokes a vouch while a client holds a tool list from a minute ago. The client's next call is refused, with no restart. (Task 3.4 `TestKillSwitches`.)
4. A node drops its connection mid-call, answers after the deadline, or returns oversized or non-UTF-8 text. The caller gets one tool error within the deadline, the ledger gets one row, and a late answer is dropped. (Task 2.4 `TestNodeGoesOfflineMidCall`, `TestNodeCallTimeout`, `TestNodeResultTooLarge`, `TestNodeResultNotUTF8`, `TestNodeLateResultDropped`.)
5. A manifest host resolves to one public and one private address, to an IPv4-mapped IPv6 loopback, or the service redirects to a private address. The fetch refuses each and dials nothing. (Task 4.3 `TestFetchRefusesMixedAnswers`, `TestFetchRefusesMappedAddresses`, `TestFetchFollowsNoRedirect`.)

---

## Stage 1: `/mcp` on the SDK

Facts the probes established for SDK v1.9.1, which the tasks rely on:

- `mcp.NewStreamableHTTPHandler(getServer func(*http.Request) *mcp.Server, opts *mcp.StreamableHTTPOptions)`. A server built per request with 20 tools costs about 34 µs.
- With `Stateless: true` and `JSONResponse: true`: GET and DELETE answer 405 with `Allow: POST`; a notification answers 202 with no body; a Content-Type other than `application/json` answers 415; a body over `MaxRequestBodyBytes` answers 413; malformed JSON answers 400 as plain text; an unknown tool answers JSON-RPC -32602; `resources/list` answers an empty list.
- The handler requires `Accept` to hold both `application/json` and `text/event-stream`, and answers 400 otherwise.
- `initialize` echoes 2024-11-05 and 2025-03-26. Protocol 2026-07-28 is served per request in stateless mode alone, through the `Mcp-Protocol-Version`, `Mcp-Method` and `Mcp-Name` headers.
- `(*mcp.Server).AddTool(t *mcp.Tool, h mcp.ToolHandler)` takes `InputSchema` as a `map[string]any` and validates no arguments. `mcp.ToolAnnotations` holds `DestructiveHint` and `OpenWorldHint` as `*bool`.
- Every list result carries `ttlMs` and `cacheScope`, `"public"` unless `ServerOptions.SetCacheable` says otherwise.
- The handler checks no `Origin`.

### Task 1.1: Golden files for the seven directory tools

**Files:**
- Create: `internal/gateway/testdata/mcp/tools.golden.json`, `internal/gateway/testdata/mcp/calls.golden.json`
- Modify: `internal/gateway/mcp_test.go`

**Interfaces:**
- Produces: `TestMCPDirectoryToolsGolden` and its seeded environment helper `seedMCPEnv(t) *gwEnv` (the boxes, key, usage rows and vouch that `TestMCPProtocolAndReadOnlyTools` builds today, moved into the helper).

- [ ] **Step 1: Write `TestMCPDirectoryToolsGolden` against today's handler.** It posts `tools/list` and compares the `tools` array with `tools.golden.json` as decoded JSON. It then calls each of the seven tools once with fixed arguments on the fake clock and compares `content[0].text`, `structuredContent` and `isError` with `calls.golden.json`. A `-update` flag writes both files. Arguments: `ct_network_stats {}`, `ct_list_boxes {"status":"online","allow_tools_only":true}`, `ct_get_box {"name":"sev"}`, `ct_recent_ledger {"errors_only":true,"limit":10}`, `ct_leaderboard {}`, `ct_check_vouches {"subject_type":"key","subject_id":"alice1"}`, `ct_list_browser_nodes {}`, plus the error results of `ct_get_box {"name":"test-hidden"}` and `ct_check_vouches {"subject_type":"box","subject_id":"nobody"}`.
- [ ] **Step 2: Write the golden files** with `go test ./internal/gateway -run TestMCPDirectoryToolsGolden -update`, then run it twice without the flag under `-shuffle=on`. Expected: PASS both times. A field that differs between runs is a finding to report, and the tool stays in the file.
- [ ] **Step 3: Commit** `test(gateway): pin the seven directory tools in golden files`.

### Task 1.2: Serve `/mcp` through the SDK

**Files:**
- Modify: `go.mod`, `go.sum` (`go get github.com/modelcontextprotocol/go-sdk@v1.9.1`, then `go mod tidy`)
- Modify: `internal/gateway/mcp.go` (the hand-written JSON-RPC types and `handleMCP` go; the SDK wiring stays here)
- Create: `internal/gateway/mcp_tools.go` (the seven tools: definitions and handlers, moved from `mcpToolCatalog` and `callMCPTool`)
- Modify: `internal/gateway/api.go` (the two `/mcp` routes become one `m.Handle("/mcp", g.mcp)`; a `mcp http.Handler` field)
- Modify: `internal/gateway/mcp_test.go`
- Modify: `docs/architecture/3-components-gateway.md` (route table gains `/mcp`), `docs/architecture/2-containers.md` (apex routes)

**Interfaces:**
- Produces:
  - `const mcpServerVersion = "0.2.0"`; `mcpServerName` stays `communitytokens-gateway`.
  - `type directoryTool struct { def *mcp.Tool; call func(ctx context.Context, args json.RawMessage) (*mcp.CallToolResult, error) }`
  - `func (g *Gateway) directoryTools() []directoryTool`, in today's catalogue order.
  - `func (g *Gateway) mcpServer(r *http.Request) *mcp.Server`: a new server per request with the seven tools. Task 3.4 adds plugin tools here.
  - `func (g *Gateway) newMCPHandler() http.Handler`: the SDK handler with `Stateless: true, JSONResponse: true, DisableLocalhostProtection: true, MaxRequestBodyBytes: maxJSONBody`, wrapped so the request it sees always carries `Accept: application/json, text/event-stream`.
  - `func mcpText(text string, isError bool) *mcp.CallToolResult` and `func mcpJSON(v any) *mcp.CallToolResult` (indented JSON text plus `StructuredContent`, as `mcpJSONResult` gives today).

- [ ] **Step 1: Write the failing tests.**
  - `TestMCPViaSDKClient`: an `httptest.Server` over the gateway; `mcp.NewClient` with `&mcp.StreamableClientTransport{Endpoint: url + "/mcp", DisableStandaloneSSE: true}` lists seven tools and calls `ct_get_box {"name":"sev"}`; the text holds `"qwen4:35b-a3b"`.
  - `TestMCPLegacyAccept`: a raw POST with `Accept: application/json` alone, and one with no `Accept`, each answer 200 to `tools/list`.
  - `TestMCPBehindProxyHost`: through a loopback `httptest.Server`, a POST whose `Host` is `communitytokens.org` answers 200 to `ping`.
  - `TestMCPProtocolVersions`: `initialize` with 2024-11-05 and with 2025-03-26 echoes each; the result's `serverInfo` is `communitytokens-gateway` `0.2.0`; `capabilities` holds `tools` and no `logging`.
  - `TestMCPListIsPublicWithoutKey`: a keyless `tools/list` result holds `"cacheScope":"public"`.
  - In `TestMCPProtocolAndReadOnlyTools`: malformed JSON now answers 400, `resources/list` answers a result with an empty `resources` list, a method named `nope/nope` answers a JSON-RPC error, an unknown tool answers -32602, and the oversized body still answers 413. The assertions on `mcpToolDef`, `mcpToolResult` and `mcpError` move to local structs in the test.
- [ ] **Step 2: Run them.** `go test ./internal/gateway -run 'TestMCP' -count=1`. Expected: the new tests FAIL (404 on Accept or wrong version), and `TestMCPDirectoryToolsGolden` passes.
- [ ] **Step 3: Move the seven tools into `mcp_tools.go`.** Each `case` of `callMCPTool` becomes one `call` function with the same argument parsing and the same messages. Each definition keeps its `map[string]any` schema, and its annotations become `&mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, DestructiveHint: ptr(false), OpenWorldHint: ptr(false)}`. A store or encoding failure returns a plain `error`, which the SDK reports as -32603 with the text `internal error`.
- [ ] **Step 4: Wire the SDK in `mcp.go`.** `mcpServer` passes `&mcp.ServerOptions{Instructions: <today's text>, Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}}}` and adds each directory tool with `AddTool`. Store calls keep `context.WithoutCancel`.
- [ ] **Step 5: Run the package.** `go test ./internal/gateway -race -shuffle=on -count=1`. Expected: PASS, the golden test included.
- [ ] **Step 6: Commit** `feat(gateway): serve /mcp through the MCP Go SDK`. The pull request's Gate changes lists the modules `go mod tidy` added to `go.mod` (the probe saw `go-sdk`, `jsonschema-go`, `segmentio/asm`, `segmentio/encoding`, `yosida95/uritemplate/v3`, `golang.org/x/oauth2`, `x/sync` and `x/time`; ADR 0017 says ten, so the text gives the count that landed).

### Task 1.3: The guard, the limiter and the counts

**Files:**
- Create: `internal/gateway/mcp_guard.go`, `internal/gateway/mcp_guard_test.go`
- Create: `internal/store/mcpcounts.go`, `internal/store/mcpcounts_test.go`
- Modify: `internal/store/store.go` (schema), `internal/gateway/mcp.go` (wrap the handler, count in a receiving middleware), `internal/gateway/admin.go` (`mcp-counts`), `deploy/admin.sh` (header comment)
- Modify: `docs/architecture/6-security-privacy-and-limits.md` (the `/mcp` checks and limits), `docs/architecture/1-system-context.md` (admin command list)

**Interfaces:**
- Produces:
  - `type mcpCaller struct { key store.Key; keyed bool; addr string }` and `func mcpCallerOf(ctx context.Context) mcpCaller`, set on the request context by the guard.
  - `func (g *Gateway) guardMCP(next http.Handler) http.Handler`.
  - `type rateWindow struct{ ... }`, `func newRateWindow(perMinute int) *rateWindow`, `func (w *rateWindow) allow(id string, now time.Time) bool`. An id whose hits have all aged out leaves the map.
  - `const mcpAnonPerMinute = 60` (requests per client address) and `const mcpKeyPerMinute = 300` (requests per key id).
  - Table `mcp_counts (day TEXT NOT NULL, tool TEXT NOT NULL, keyed INTEGER NOT NULL CHECK (keyed IN (0,1)), calls INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (day, tool, keyed))`.
  - `func (s *Store) CountMCP(ctx context.Context, day, tool string, keyed bool) error` (upsert, plus one) and `func (s *Store) MCPCounts(ctx context.Context, sinceDay string) ([]MCPCount, error)` with `type MCPCount struct { Day, Tool string; Keyed bool; Calls int }`.
  - Admin: `mcp-counts [DAYS]   count directory tool calls by tool, with and without a key, over DAYS days (default 7)`.

The guard's checks on a POST, in order, each answering with `writeError`:

| Check | Refusal |
|---|---|
| Content-Type's media type is `application/json` | 415 `Content-Type must be application/json` |
| `Origin` is absent or equals `g.baseURL()` | 403 `cross-site requests are refused` |
| `Authorization` is absent, or a bearer that `Proxy.key` accepts | 401 `invalid key` |
| The window allows it: `mcpKeyPerMinute` by key id, or `mcpAnonPerMinute` by `clientIP(r)` | 429 `rate limit exceeded`, with `Retry-After: 60` |

A method other than POST passes straight to the SDK, which answers 405. The window bounds floods on the endpoint; the key's own call budget (`Proxy.allow`) is the chain's rate limit in Task 3.4.

The count: a receiving middleware on `tools/call` counts one for the tool's name when it is a directory tool and one under `(unknown)` otherwise, with the day as the UTC date `2006-01-02` of `g.now()`.

- [ ] **Step 1: Write the failing tests.**
  - `TestMCPGuardContentType`: `text/plain` answers 415 and no count row appears.
  - `TestMCPGuardOrigin`: `Origin: https://evil.example` answers 403; the site's own origin and no `Origin` answer 200.
  - `TestMCPGuardKey`: an unknown `ctk_` bearer and a disabled key answer 401; a valid key answers 200 and `mcpCallerOf` reports it (asserted through `TestMCPCounts`' keyed row).
  - `TestMCPServesNoOAuthMetadata`: `GET /.well-known/oauth-protected-resource` answers 404, and the 401 for a bad key carries no `WWW-Authenticate` header.
  - `TestMCPGuardAnonLimit`: the 61st request in one minute from one address answers 429 with `Retry-After: 60`; another address passes; one minute later on the fake clock the first address passes.
  - `TestMCPGuardKeyLimit`: the 301st keyed request in one minute answers 429, while a second key passes.
  - `TestRateWindowForgets`: after the window passes, `allow` on another id leaves no entry for the first.
  - `TestMCPCounts`: two keyless `ct_get_box` calls, one keyed call and one call to `no_such_tool` give exactly the rows `(day, ct_get_box, 0, 2)`, `(day, ct_get_box, 1, 1)`, `(day, (unknown), 0, 1)`; `tools/list` and `initialize` add none.
  - `TestMCPCountsAdmin`: `mcp-counts 7` prints those rows; `mcp-counts 0` and `mcp-counts x` return the usage error.
  - Store: `TestCountMCP` (upsert adds one; days stay apart; `MCPCounts` orders by day then tool).
- [ ] **Step 2: Run them.** `go test ./internal/gateway ./internal/store -run 'TestMCPGuard|TestRateWindow|TestMCPCounts|TestCountMCP' -count=1`. Expected: FAIL (undefined, then 200 where a refusal is expected).
- [ ] **Step 3: Implement** the table, the store methods, `rateWindow`, `guardMCP`, the middleware and the admin command, to the signatures above.
- [ ] **Step 4: Run** `go test ./internal/gateway ./internal/store -race -shuffle=on -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(gateway): guard, limit and count /mcp`. Gate changes: `deploy/admin.sh` (comment lists the new command).

Then close the stage.

---

## Stage 2: Tables, manifest, frames, receipts, node connection, admin

### Task 2.1: Tables and store methods

**Files:**
- Modify: `internal/store/store.go` (schema, `migrateVouchSubjects` in `Open`'s migration list), `internal/store/vouches.go` (`VouchSubjectNode = "node"`)
- Create: `internal/store/tools.go`, `internal/store/tools_test.go`

**Interfaces:**
- Produces the tables:

```sql
CREATE TABLE IF NOT EXISTS exec_nodes (
  name TEXT PRIMARY KEY, token_hash TEXT NOT NULL, created_at INTEGER NOT NULL,
  disabled INTEGER NOT NULL DEFAULT 0 CHECK (disabled IN (0,1)));
CREATE INDEX IF NOT EXISTS exec_nodes_token_hash ON exec_nodes(token_hash);
CREATE TABLE IF NOT EXISTS plugins (
  name TEXT PRIMARY KEY, manifest_json TEXT NOT NULL, sha256 TEXT NOT NULL,
  approved_at INTEGER NOT NULL, disabled INTEGER NOT NULL DEFAULT 0 CHECK (disabled IN (0,1)));
CREATE TABLE IF NOT EXISTS plugin_nodes (
  plugin TEXT NOT NULL, node TEXT NOT NULL, PRIMARY KEY (plugin, node));
CREATE TABLE IF NOT EXISTS tool_calls (
  id TEXT PRIMARY KEY, ts INTEGER NOT NULL, node TEXT NOT NULL DEFAULT '', tool TEXT NOT NULL,
  key_id TEXT NOT NULL, duration_ms INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL CHECK (status IN ('ok','tool_error','node_error','timeout','no_node')));
CREATE INDEX IF NOT EXISTS tool_calls_ts ON tool_calls(ts);
CREATE TABLE IF NOT EXISTS tool_refusals (
  key_id TEXT NOT NULL, step TEXT NOT NULL CHECK (step IN ('vouch','rate','schema','nsfc')),
  n INTEGER NOT NULL DEFAULT 0, last_at INTEGER NOT NULL, PRIMARY KEY (key_id, step));
```

- The `vouches` check becomes `subject_type IN ('box','key','node')`: in the schema for a new database, and by `migrateVouchSubjects` (a rebuild in one transaction, as `migrateEventKinds` does it) for an existing one.
- `var ErrNodeTaken = errors.New("node name is taken")`.
- Constants: `ToolOK = "ok"`, `ToolError = "tool_error"`, `ToolNodeError = "node_error"`, `ToolTimeout = "timeout"`, `ToolNoNode = "no_node"`; `RefusedVouch = "vouch"`, `RefusedRate = "rate"`, `RefusedSchema = "schema"`, `RefusedNSFC = "nsfc"`.
- Types and methods:

```go
type ExecNode struct { Name, TokenHash string; CreatedAt time.Time; Disabled bool }
func (s *Store) InsertExecNode(ctx context.Context, n ExecNode) error // ErrNodeTaken when the name exists
func (s *Store) GetExecNode(ctx context.Context, name string) (ExecNode, error)
func (s *Store) ExecNodeByTokenHash(ctx context.Context, hash string) (ExecNode, error)
func (s *Store) SetExecNodeDisabled(ctx context.Context, name string, disabled bool) error // ErrNoRows when absent
func (s *Store) ListExecNodes(ctx context.Context) ([]ExecNode, error) // by name

type Plugin struct { Name, ManifestJSON, SHA256 string; ApprovedAt time.Time; Disabled bool }
func (s *Store) ApprovePlugin(ctx context.Context, p Plugin, dropBindings bool) ([]string, error) // inserts, or replaces manifest, hash and time; disabled stays as it was; dropBindings removes the plugin's bindings in the same transaction and returns their nodes
func (s *Store) GetPlugin(ctx context.Context, name string) (Plugin, error)
func (s *Store) ListPlugins(ctx context.Context) ([]Plugin, error) // by name
func (s *Store) SetPluginDisabled(ctx context.Context, name string, disabled bool) error
func (s *Store) BindPlugin(ctx context.Context, plugin, node string) error   // idempotent
func (s *Store) UnbindPlugin(ctx context.Context, plugin, node string) error // ErrNoRows when absent
func (s *Store) PluginNodes(ctx context.Context, plugin string) ([]string, error)

type ToolCall struct { ID string; TS time.Time; Node, Tool, KeyID, Status string; DurationMS int }
func (s *Store) InsertToolCall(ctx context.Context, c ToolCall) error
type ToolCallCount struct { Tool, Node, Status string; N int }
func (s *Store) ToolCallCounts(ctx context.Context, since time.Time) ([]ToolCallCount, error)

func (s *Store) CountToolRefusal(ctx context.Context, keyID, step string, at time.Time) error
type ToolRefusal struct { KeyID, Label, Step string; N int; LastAt time.Time; Vouchers []string }
func (s *Store) ToolRefusals(ctx context.Context) ([]ToolRefusal, error) // Vouchers: the key's vouchers that count now
```

- [ ] **Step 1: Write the failing tests** in `tools_test.go`.
  - `TestExecNodes`: insert, get, by token hash, duplicate name gives `ErrNodeTaken`, disable and enable, list order.
  - `TestPlugins`: approve, approve again replaces the manifest and keeps `disabled`, disable, list.
  - `TestPluginNodes`: bind twice gives one row; unbind; unbind again gives `ErrNoRows`.
  - `TestToolCalls`: rows in, `ToolCallCounts` groups by tool, node and status and honours `since`; a status outside the five is refused by the database.
  - `TestToolRefusals`: three counts on one key and step give `n = 3` and the latest time; `ToolRefusals` returns the key's label and its vouchers that count, leaving out a disabled voucher box.
  - `TestVouchNodeMigration`: a database file made with the old `vouches` statement and two rows opens; both rows remain; a `node` vouch inserts; a second `Open` changes nothing.
  - `TestToolTablesHoldCountsAlone`: `PRAGMA table_info` gives exactly the columns above for `tool_calls`, `tool_refusals` and `mcp_counts`.
- [ ] **Step 2: Run** `go test ./internal/store -run 'TestExecNodes|TestPlugins|TestPluginNodes|TestToolCalls|TestToolRefusals|TestVouchNodeMigration|TestToolTables' -count=1`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** the schema, the migration and the methods.
- [ ] **Step 4: Run** `go test ./internal/store -race -shuffle=on -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(store): tables for nodes, plugins, tool calls and refusals`.

### Task 2.2: The plugin manifest

**Files:**
- Create: `internal/plugin/manifest.go`, `internal/plugin/manifest_test.go`, `internal/plugin/fuzz_test.go`

**Interfaces:**
- Produces:

```go
type Manifest struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
	SHA256      string          `json:"sha256"`
	Hosts       []Host          `json:"hosts"`
	Secrets     []string        `json:"secrets"`
	Limits      Limits          `json:"limits"`
}
type Host struct {
	Scheme       string   `json:"scheme"`
	Host         string   `json:"host"`
	Port         int      `json:"port"`
	Methods      []string `json:"methods"`
	Secret       string   `json:"secret,omitempty"`
	SecretHeader string   `json:"secret_header,omitempty"`
}
type Limits struct {
	TimeoutMS        int `json:"timeout_ms"`
	MemoryMB         int `json:"memory_mb"`
	MaxResultBytes   int `json:"max_result_bytes"`
	MaxRequests      int `json:"max_requests"`
	MaxResponseBytes int `json:"max_response_bytes"`
}
func Parse(b []byte) (Manifest, error)             // one JSON object, unknown fields refused, then Validate
func (m Manifest) Validate() error
func (m Manifest) CheckArgs(args json.RawMessage) error // args against InputSchema; null or empty counts as {}
func (m Manifest) Outbound() bool                  // it names at least one host
func (m Manifest) Allows(method, scheme, host string, port int) (Host, bool)
func FileSHA256(b []byte) string                   // lower-case hex
```

Validation rules, each with its own table case:

| Field | Rule |
|---|---|
| `name` | `^[a-z][a-z0-9_]{2,47}$`, and no `ct_` prefix (the directory tools hold it) |
| `description` | 1 to 1024 bytes of valid UTF-8 with no control character |
| `input_schema` | a JSON object of at most 16 384 bytes whose `type` is `object`, which resolves under draft 2020-12; it holds no `$ref`, `$dynamicRef` or `$defs` key anywhere, and no object or array sits deeper than 32 levels, unknown keywords included (ADR 0025) |
| `sha256` | 64 lower-case hex characters |
| `hosts` | at most 8; `scheme` is `https`; `host` is a lower-case DNS name with a dot, no trailing dot, no IP literal and no `localhost`; `port` 1 to 65535; `methods` a non-empty subset of `GET`, `POST` |
| `secret`, `secret_header` | given together; the secret is in `secrets`; the header matches `^[A-Za-z][A-Za-z0-9-]{0,63}$` and is none of `Host`, `Content-Length`, `Transfer-Encoding`, `Connection`, `Cookie` |
| `secrets` | at most 8, each `^[A-Z][A-Z0-9_]{1,47}$`, each used by a host |
| `limits.timeout_ms` | 100 to 30 000 |
| `limits.memory_mb` | 16 to 256 (the probe's smallest Go guest starts at 4 MiB) |
| `limits.max_result_bytes` | 1 to 262 144 |
| `limits.max_requests`, `limits.max_response_bytes` | both 0 with no hosts; with hosts, 1 to 16 and 1 to 4 194 304 |

- [ ] **Step 1: Write the failing tests.** `TestManifestValidate` (one valid manifest, then one mutation per rule, each expecting an error that names the field); `TestManifestParseStrict` (unknown field, two objects, an array); `TestCheckArgs` (schema with a required string and `additionalProperties: false`: missing, extra, wrong type and valid; `null` passes a schema with no required field); `TestAllows` (method, scheme, host and port each have to match; host compare is exact and lower-case); `FuzzManifestParse` (no panic; a manifest that parses also validates; its arguments are fuzzed too); `TestValidateBoundsSchema` (the schema walk refuses `$ref`, `$dynamicRef`, `$defs` and nesting past 32 levels, ADR 0025); `FuzzSchemaArgs` (`Validate`, then `CheckArgs` and the SDK's `AddTool`, end within 2 s with no panic).
- [ ] **Step 2: Run** `go test ./internal/plugin -count=1`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement.** `Validate` first walks the schema's raw JSON once and refuses a reference key or nesting past 32 levels (ADR 0025). `CheckArgs` unmarshals the schema into `jsonschema.Schema`, resolves it with `Resolve(nil)` and calls `Validate` on the decoded arguments.
- [ ] **Step 4: Run** `go test ./internal/plugin -race -shuffle=on -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(plugin): the plugin manifest and its checks`.

### Task 2.3: Wire frames and receipts

**Files:**
- Create: `internal/proto/tool.go`, `internal/proto/tool_test.go`
- Modify: `internal/proto/fuzz_test.go` (`FuzzDecodeToolFrame`), `internal/proto/frame.go` (the websocket send and receive bodies shared by `Codec` and `ToolCodec`)

**Interfaces:**
- Produces:

```go
// ToolFrame is one message on the Execution Node connection. T is one of:
// hello welcome call result ping pong.
type ToolFrame struct {
	T       string          `json:"t"`
	ID      uint64          `json:"id,omitempty"`
	Node    *NodeCard       `json:"node,omitempty"`     // hello
	Name    string          `json:"name,omitempty"`     // welcome: the node's name
	Key     []byte          `json:"key,omitempty"`      // welcome: the gateway's Ed25519 public key
	Tool    string          `json:"tool,omitempty"`     // call
	Args    json.RawMessage `json:"args,omitempty"`     // call
	Receipt []byte          `json:"receipt,omitempty"`  // call: the signed bytes
	Sig     []byte          `json:"sig,omitempty"`      // call
	Text    string          `json:"text,omitempty"`     // result
	IsError bool            `json:"is_error,omitempty"` // result: the tool reported an error
	Err     string          `json:"e,omitempty"`        // result: the node could not run the call
}
type NodeCard struct {
	Version  string       `json:"version"`
	OS       string       `json:"os"`
	Arch     string       `json:"arch"`
	MaxCalls int          `json:"max_calls"`
	Plugins  []NodePlugin `json:"plugins"`
}
type NodePlugin struct { Name string `json:"name"`; SHA256 string `json:"sha256"` }

const (
	ToolErrBusy     = "busy"
	ToolErrUnknown  = "unknown_plugin"
	ToolErrHash     = "hash_mismatch"
	ToolErrReceipt  = "bad_receipt"
	ToolErrTimeout  = "timeout"
	ToolErrSandbox  = "sandbox"
	ToolErrTooLarge = "too_large"
)

type ToolCodec struct{ ... }
func NewToolCodec(c *websocket.Conn) *ToolCodec
func (c *ToolCodec) Send(ctx context.Context, f ToolFrame) error
func (c *ToolCodec) Recv(ctx context.Context) (ToolFrame, error)
func DecodeToolFrame(b []byte) (ToolFrame, error)

type Receipt struct {
	V          int    `json:"v"`           // 1
	Gateway    string `json:"gateway"`     // the gateway's domain
	KeyID      string `json:"kid"`         // GatewayKeyID of the signing key
	Call       string `json:"call"`        // the tool call's id, which is the ledger row's id
	Node       string `json:"node"`
	Tool       string `json:"tool"`
	TS         int64  `json:"ts"`          // Unix seconds
	ArgsSHA256 string `json:"args_sha256"` // of the frame's Args bytes
}
func SignReceipt(priv ed25519.PrivateKey, r Receipt) (body, sig []byte, err error) // body is json.Marshal(r)
func VerifyReceipt(pub ed25519.PublicKey, body, sig []byte) (Receipt, error)       // signature first, then a strict decode
func GatewayKeyID(pub ed25519.PublicKey) string                                    // first 16 hex characters of the key's SHA-256
```

- [ ] **Step 1: Write the failing tests.** `TestReceiptRoundTrip`; `TestReceiptTamper` (one changed byte in the body, one in the signature, another key: each an error); `TestReceiptBytes` (a fixed receipt marshals to one exact JSON string held in the test); `TestToolFrameJSON` (`args` bytes survive a round trip unchanged; empty fields are omitted); `TestToolCodec` (send and receive over a loopback websocket); `FuzzDecodeToolFrame` (no panic).
- [ ] **Step 2: Run** `go test ./internal/proto -run 'TestReceipt|TestToolFrame|TestToolCodec' -count=1`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/proto -race -shuffle=on -count=1`. Expected: PASS, the agent's frame tests included.
- [ ] **Step 5: Commit** `feat(proto): tool frames and signed receipts`.

### Task 2.4: The receipt key and the node hub

**Files:**
- Create: `internal/gateway/gwkey.go`, `internal/gateway/gwkey_test.go`, `internal/gateway/nodehub.go`, `internal/gateway/nodehub_test.go`
- Modify: `internal/gateway/api.go` (`prefixNodeToken = "cte_"`; routes `m.HandleFunc("/exec/connect", ...)` and `GET /api/gateway-key`; a `nodes *NodeHub` field and `SetNodes`), `cmd/ct-gateway/main.go` (`--receipt-key PATH`, default `receipt-ed25519.key` beside the database; build the hub in `newSite`; close it at shutdown)
- Modify: `.gitleaks.toml` (a `cte_` rule), `testdata/secrets/` (its fixture), as ADR 0005 does for the other prefixes
- Create: `docs/adr/NNNN-execution-node-connection-and-receipts.md` (the next free number)
- Modify: `docs/operations.md` (the key file: where it lives, that backups hold it, that replacing it and restarting rotates it and nodes then pin the new key), `docs/architecture/3-components-gateway.md` (routes)

**Interfaces:**
- Consumes: `store.ExecNode` methods (2.1), `proto.ToolFrame`, `proto.ToolCodec`, `proto.SignReceipt`, `proto.GatewayKeyID` (2.3).
- Produces:

```go
// LoadOrCreateReceiptKey reads the gateway's Ed25519 key from path, or makes one there with mode
// 0600. The file holds the 32-byte seed in base64 and a newline. It refuses a file that group or
// others can read.
func LoadOrCreateReceiptKey(path string) (ed25519.PrivateKey, error)

type NodeHub struct {
	PingEvery, OfflineAfter, SendTimeout time.Duration // 15 s, 45 s, 10 s
	Grace                                time.Duration // 2 s past a call's timeout
	After                                func(time.Duration) <-chan time.Time
	// unexported: store, clock, key, domain, connections
}
func NewNodeHub(st *store.Store, now func() time.Time, key ed25519.PrivateKey, domain string) *NodeHub
func (h *NodeHub) ServeNode(w http.ResponseWriter, r *http.Request)
func (h *NodeHub) Hosting(plugin, sha256 string) []string // online nodes whose latest hello lists that plugin with that hash, sorted
type NodeCall struct { ID, Tool string; Args json.RawMessage; Timeout time.Duration; MaxResultBytes int }
func (h *NodeHub) Call(ctx context.Context, node string, c NodeCall) (text string, isError bool, err error)
func (h *NodeHub) PublicKey() ed25519.PublicKey
func (h *NodeHub) Close()
var ErrNodeOffline, ErrNodeLost, ErrNodeBusy, ErrNodeTimeout, ErrNodeFailed error

func (g *Gateway) SetNodes(h *NodeHub) // nil leaves the gateway with the directory tools alone
```

Behaviour the tests pin:

- `ServeNode`: `Authorization: Bearer cte_...`; a missing or unknown token answers 401 and a disabled node 403. The node sends `hello` with its card within 10 s, or the hub closes the socket. The hub answers `welcome` with the node's name and the public key. A second connection on one token replaces the first. A later `hello` replaces the card. The read limit is 1 MiB.
- Heartbeat as `Hub.heartbeat`: ping every `PingEvery`, close after `OfflineAfter` of silence, and close when the database shows the node disabled, deleted or given another token.
- `Call`: build the receipt (`V: 1`, the domain, the key id, `c.ID`, the node, the tool, `now()`, the SHA-256 of `c.Args`), sign it, send `call`, and wait for the `result` with that id until `c.Timeout + Grace`. Past that: `ErrNodeTimeout`, and a result that arrives later is dropped. The connection ending first: `ErrNodeLost`, or `ErrNodeOffline` when the frame was never written. `e` of `busy`: `ErrNodeBusy`. `e` of `timeout`: `ErrNodeTimeout`. Any other `e`, text that is invalid UTF-8, or text longer than `c.MaxResultBytes`: `ErrNodeFailed`.
- `GET /api/gateway-key` answers `{"alg":"ed25519","key_id":"...","public_key":"<base64>"}`.
- The hub's log lines name the node and a reason. They hold no arguments and no result text.

- [ ] **Step 1: Write the failing tests**, with a `fakeNode` helper beside `fakeAgent` that dials the test server and speaks `ToolFrame`.
  - `TestReceiptKeyFile`: a new path gets a 0600 file; a second load returns the same key; a 0644 file is refused; a file of garbage is refused.
  - `TestNodeConnectAuth`, `TestNodeHelloTimeout`, `TestNodeReplaced`, `TestNodeDisabledClosesConnection` (after `SetExecNodeDisabled`, the next heartbeat closes it and `Hosting` drops it).
  - `TestNodeCallRoundTrip`: the node receives the tool and the exact argument bytes; the receipt verifies under `PublicKey()` and holds the node, tool, call id, time and argument hash and no key label (ADR 0023); the result text comes back.
  - `TestNodeCallTimeout`, `TestNodeLateResultDropped`, `TestNodeGoesOfflineMidCall`, `TestNodeBusy`, `TestNodeResultTooLarge`, `TestNodeResultNotUTF8`, `TestNodeErrCodes` (`timeout` gives `ErrNodeTimeout`; each other `ToolErr*` but busy gives `ErrNodeFailed`).
  - `TestHosting`: a plugin under another hash is left out; an offline node is left out; a later `hello` without the plugin removes the node.
  - `TestGatewayKeyEndpoint`: the key id and public key match the hub's.
  - `TestNodeLogsHoldNoContent`: with the hub's log captured through a call and a failed call, no line holds the argument marker or the result marker.
- [ ] **Step 2: Run** `go test ./internal/gateway -run 'TestReceiptKeyFile|TestNode|TestHosting|TestGatewayKey' -count=1`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** `gwkey.go`, `nodehub.go`, the routes and the flag. Add the `cte_` gitleaks rule and fixture, and run `./check.sh secrets`. Expected: it passes and reports the new rule firing on its fixture.
- [ ] **Step 4: Write the ADR**, in ADR 0001's shape: the frames, the `cte_` prefix (extending ADR 0005), the receipt's bytes and what one proves, the key file and its rotation, node tokens issued by the steward's admin command, with self-service enrolment left for later work. Options turned down: the key in the settings table (database copies would hold a private key), a key per node (a receipt then proves less to a third party), reusing agent frames (a card and streaming the node has no use for).
- [ ] **Step 5: Run** `go test ./internal/gateway ./cmd/ct-gateway ./docs/... -race -shuffle=on -count=1`. Expected: PASS, `TestDocsHouseRules` included.
- [ ] **Step 6: Commit** `feat(gateway): execution node connection with signed receipts`. Gate changes: `.gitleaks.toml` and `testdata/secrets/` (the `cte_` rule and fixture).

### Task 2.5: Admin commands

**Files:**
- Modify: `internal/gateway/admin.go` (`AdminUsage` and the switch), `deploy/admin.sh` (header comment)
- Create: `internal/gateway/admin_tools_test.go`
- Modify: `docs/architecture/1-system-context.md` (admin command list), `docs/operations.md` (a "Tools and nodes" section: each switch and what it stops)

**Interfaces:**
- Consumes: the store methods (2.1), `plugin.Parse` (2.2), `directoryTools` names (1.2).
- Produces these usage lines and commands:

```
  add-node NAME            make an Execution Node and print its token, shown once
  disable-node NAME        turn a node away: its calls stop on the next call
  enable-node NAME         let a disabled node connect again
  nodes                    list nodes with their vouch counts, disabled ones marked
  approve-plugin FILE      approve the plugin manifest in FILE, in place of an earlier one of that name
  disable-plugin NAME      stop listing and forwarding a plugin's tool
  enable-plugin NAME       list and forward it again
  bind-plugin NAME NODE    let NODE run a plugin that has outbound hosts
  unbind-plugin NAME NODE  take that back
  plugins                  list approved plugins: hash, hosts, bound nodes, disabled ones marked
  pause-tools on|off       pause or resume every plugin tool
  tool-calls [DAYS]        count tool calls by tool, node and status over DAYS days (default 7)
  tool-refusals            count refusals by key label and step, with the boxes that vouched for each key
```

- `vouch` and `revoke-vouch` take `box|key|node`. A node vouch needs an existing node; BY is `steward` or an enabled box.
- `const settingToolsPaused = "tools_paused"` in `api.go`, `"1"` while paused.
- `add-node` takes a name that `validBoxName` accepts, stores the token's hash and prints the token alone on its line. `approve-plugin` refuses a manifest that fails `plugin.Parse` and a name a directory tool holds. `bind-plugin` refuses an unknown plugin or node.

- [ ] **Step 1: Write the failing tests**, one per command through `e.admin`: the row it leaves, the line it prints, and its refusals (a taken or invalid node name, an unknown node or plugin, an invalid manifest file, a directory tool's name, `pause-tools maybe`, `tool-calls 0`). `TestAddNodeToken`: the printed token is `cte_` plus 52 base32 characters, the row holds its hash, and the token appears in no other output. `TestVouchNode`: steward and box vouches count; an unknown node is refused. `TestToolRefusalsOutput`: the label, the step, the count and the vouchers print; the key id stays out.
- [ ] **Step 2: Run** `go test ./internal/gateway -run 'TestAdmin|TestAddNodeToken|TestVouchNode|TestToolRefusalsOutput' -count=1`. Expected: FAIL (unknown command).
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/gateway -race -shuffle=on -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(gateway): admin commands for nodes, plugins and tool counts`. Gate changes: `deploy/admin.sh` (comment).

Then close the stage.

---

## Stage 3: The permission chain

### Task 3.1: One vouch check

**Files:**
- Modify: `internal/gateway/vouch.go` (the shared check), `internal/gateway/proxy.go` (`callerVouched`), `internal/gateway/unified.go` (`canCallVouchedBox`), `internal/gateway/browser_node.go` (`verifyBrowserWorkerKeyHash`), `internal/gateway/showcase.go` (`authShowcasePublisher`)
- Modify: `internal/gateway/vouch_test.go`

**Interfaces:**
- Produces:

```go
type keyTrust int
const (
	trustNone    keyTrust = iota
	trustOwner            // the owner key of an enabled box
	trustVouched          // a key with at least one vouch that counts
)
func keyTrustOf(ctx context.Context, st *store.Store, key store.Key) (keyTrust, error)
```

Each of the four sites keeps its own extra rule (the proxy's own-box shortcut, the unified route's cache across candidates, the browser node's answer for an owner of a disabled box, the showcase's publisher name) and takes its yes or no from `keyTrustOf`.

- [ ] **Step 1: Write the failing test** `TestKeyTrustOf`: the owner of an enabled box is `trustOwner`; the owner of a disabled box is `trustNone`, and `trustVouched` once the key holds a vouch; a consumer key with a steward vouch is `trustVouched`; one whose only voucher box is disabled, or whose vouch is revoked, is `trustNone`.
- [ ] **Step 2: Run** `go test ./internal/gateway -run TestKeyTrustOf -count=1`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement `keyTrustOf`** and route the four sites through it.
- [ ] **Step 4: Run** `go test ./internal/gateway ./test/integration -race -shuffle=on -count=1`. Expected: PASS with the vouch, proxy, unified, browser node and showcase tests unchanged. A test that needs a changed assertion is a behaviour change: stop and record it in the ledger before going on.
- [ ] **Step 5: Commit** `refactor(gateway): one vouch check for every caller gate`. The pull request's Verify it yourself names `proxy.go`.

### Task 3.2: A box gives at most 20 key vouches

**Files:**
- Modify: `internal/store/vouches.go`, `internal/store/vouches_test.go`, `internal/gateway/vouch.go` (`addVouch`), `internal/gateway/admin.go` (`vouch`), `internal/gateway/vouch_test.go`
- Modify: `docs/architecture/6-security-privacy-and-limits.md` (the cap)

**Interfaces:**
- Produces: `const maxKeyVouchesPerBox = 20`; `func (s *Store) KeyVouchesGiven(ctx context.Context, voucher string) (int, error)` (the voucher's key vouches that are not revoked); the refusal text `This box has given 20 key vouches. Revoke one before giving another.`, as 409 from `POST /api/vouches` and as the admin command's error.

- [ ] **Step 1: Write the failing tests.** `TestVouchCap`: a box's first 20 key vouches pass and the 21st answers 409 with the text; after one revoke the next passes; vouching again for a key it already vouches for passes at 20; box vouches leave the count alone; the steward's 21st key vouch passes. `TestAdminVouchCap`: `vouch key ID BOX` refuses the 21st with the same text. `TestKeyVouchesGiven` in the store.
- [ ] **Step 2: Run** `go test ./internal/gateway ./internal/store -run 'TestVouchCap|TestAdminVouchCap|TestKeyVouchesGiven' -count=1`. Expected: FAIL.
- [ ] **Step 3: Implement.** The dashboard's vouch window shows the gateway's message for a refused vouch: read `web/` to confirm it prints the body's message for a 409, and add the case to `test/browser/vouch_test.go` when the page maps statuses itself.
- [ ] **Step 4: Run** `go test ./internal/gateway ./internal/store -race -shuffle=on -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(gateway): cap a box at 20 key vouches`.

### Task 3.3: The NSFC hook and the base rules

**Files:**
- Create: `internal/gateway/toolrules.go`, `internal/gateway/toolrules_test.go`
- Modify: `internal/gateway/fuzz_test.go` (`FuzzBaseToolChecks`), `internal/gateway/api.go` (a `toolChecks []ToolCheck` field, set in `NewGateway`)

**Interfaces:**
- Produces:

```go
// ToolCheck inspects one tool call before it is forwarded and reports whether to refuse it.
type ToolCheck func(ctx context.Context, tool string, args json.RawMessage) (refuse bool, err error)
func baseToolChecks() []ToolCheck
```

The base rules are deterministic and hold no content list. The rules that name content come with #173, and a classifier is one more `ToolCheck` appended to the list.

| Rule | Refuses |
|---|---|
| `args-depth` | JSON nested deeper than 8 |
| `args-control` | a key or string value holding U+0000 to U+001F other than tab, line feed and carriage return, U+007F, U+202A to U+202E, or U+2066 to U+2069 |

- [ ] **Step 1: Write the failing tests.** `TestBaseToolChecks`: each rule at its edge (depth 8 passes and 9 is refused; `"‮"` in a value and in a key is refused; a line feed passes), each refusal naming its rule. `TestToolChecksStopAtFirst`: with two checks that both refuse, the second never runs. `FuzzBaseToolChecks`: arbitrary bytes cause no panic.
- [ ] **Step 2: Run** `go test ./internal/gateway -run 'TestBaseToolChecks|TestToolChecksStopAtFirst' -count=1`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/gateway -race -shuffle=on -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(gateway): rule hook for tool calls with the base rules`.

### Task 3.4: The chain, and plugin tools on `/mcp`

**Files:**
- Create: `internal/gateway/toolchain.go`, `internal/gateway/toolchain_test.go`
- Modify: `internal/gateway/mcp.go` (`mcpServer` adds plugin tools for a keyed request; `SetCacheable` gives `private` to a keyed list)
- Modify: `README.md` (the `/mcp` lines), `examples/steward-agent.py` (the comment that calls `/mcp` strictly read-only), `docs/architecture/3-components-gateway.md`, `docs/architecture/6-security-privacy-and-limits.md` (the chain, what is stored, what a node operator can read)

**Interfaces:**
- Consumes: `mcpCallerOf` (1.3), `keyTrustOf` (3.1), `ToolCheck` (3.3), `NodeHub.Hosting` and `Call` (2.4), `plugin.Parse` and `CheckArgs` (2.2), the store methods (2.1), `Proxy.allow`, `settingToolsPaused` (2.5).
- Produces:

```go
const toolRefused = "This tool call was refused. Tool calls take a vouched key and follow the community's rules."
const toolUnavailable = "This tool is unavailable at the moment. Try again later."
func (g *Gateway) pluginTools(ctx context.Context) ([]store.Plugin, error) // approved and enabled, by name; empty while tools are paused or no hub is set
func (g *Gateway) callPluginTool(ctx context.Context, caller mcpCaller, name string, args json.RawMessage) *mcp.CallToolResult
```

The chain inside `callPluginTool`. Each step reads the database at call time.

| # | Step | On failure |
|---|---|---|
| 1 | The request carries a valid key | Plugin tools exist on keyed servers alone, so the SDK answers -32602 unknown tool |
| 2 | `tools_paused` is off, and the key is not in its NSFC cool-down | `toolRefused`, uncounted |
| 3 | The plugin is approved and enabled | `toolRefused`, uncounted |
| 4 | `keyTrustOf` is `trustOwner` or `trustVouched` | `toolRefused`, count `vouch` |
| 5 | `Proxy.allow(key.ID)` | `toolRefused`, count `rate` |
| 6 | `Manifest.CheckArgs` | `toolRefused`, count `schema` |
| 7 | Every `ToolCheck` | `toolRefused`, count `nsfc` |
| 8 | A node: in `Hosting(name, sha256)`, enabled, holding a vouch that counts, and bound to the plugin when the manifest names hosts | `toolUnavailable`, one row with status `no_node` |

Past step 8 the gateway picks among the nodes in turn, calls `NodeHub.Call` with the manifest's timeout and result cap, and on `ErrNodeBusy` or `ErrNodeOffline` tries each remaining node once. `ErrNodeLost` (the connection ended after the call frame went out) ends the call there with a `node_error` row naming that node. It writes one `tool_calls` row: `ok`, `tool_error` (the node's `is_error`), `node_error`, `timeout` or `no_node`, with the duration from the chain's start. `ok` and `tool_error` return the node's text; the other three return `toolUnavailable`. Every answer from this function is a tool result with text content; the refusals and failures set `isError`.

A keyed `tools/list` holds the seven directory tools, then the plugin tools by name. A plugin tool's name, description and schema come from its approved manifest, with `ReadOnlyHint: false`, `DestructiveHint: false` and `OpenWorldHint` true when the manifest names hosts.

- [ ] **Step 1: Write the failing tests**, on a gateway with a `fakeNode` (2.4), an approved test manifest and a vouched key.
  - `TestToolListKeyed`: keyless gives seven; keyed gives seven plus the plugin tools by name; the text equals the manifest's; an unvouched key gets the same list; the keyed result holds `"cacheScope":"private"`.
  - `TestToolCallHappyPath`: the node's text returns; one row holds the node, the tool, the key id, `ok` and a duration; the node saw the exact argument bytes.
  - `TestChainOrder`: a call that fails steps 2 to 8 at once is refused at step 2; fixing one step at a time moves the refusal to the next; the count recorded at each stage is none, none, `vouch`, `rate`, `schema`, `nsfc`, then a `no_node` row.
  - `TestRefusalsAreIdentical`: the result bytes for steps 2 to 7 are equal.
  - `TestKillSwitches`: with a tool list already fetched, each of `pause-tools on`, `disable-plugin`, `disable-node` and revoking the caller's only vouch, run through `e.admin`, refuses or fails the next call; undoing each restores it.
  - `TestNodeNeedsVouch`, `TestOutboundPluginNeedsBinding`, `TestNodeHashMismatchIsSkipped`, `TestBusyNodeFailsOver`, `TestToolErrorFromNode` (`tool_error` row, the node's text returned), `TestNodeTimeoutRow`, `TestOwnerKeyPassesVouchStep`.
  - `TestPluginToolWithoutKey`: a keyless call to a plugin tool's name answers -32602 and writes no row and no refusal.
  - `TestToolCallStoresNoContent`: after a passed call, a refused call and a failed call, a dump of every table and of the captured log holds neither the argument marker nor the result marker.
- [ ] **Step 2: Run** `go test ./internal/gateway -run 'TestToolList|TestToolCall|TestChain|TestRefusals|TestKillSwitches|TestNodeNeeds|TestOutbound|TestNodeHash|TestBusyNode|TestToolError|TestNodeTimeoutRow|TestOwnerKey|TestPluginToolWithoutKey' -count=1`. Expected: FAIL (undefined, then a list of seven).
- [ ] **Step 3: Implement** `toolchain.go` and the `mcpServer` change.
- [ ] **Step 4: Run** `go test ./internal/gateway ./test/integration -race -shuffle=on -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(gateway): permission chain and plugin tools on /mcp`.

Then close the stage. Before this stage's pull request, a review agent on the most capable model reads `toolchain.go`, `toolrules.go` and `keyTrustOf` against ADR 0019.

---

## Stage 4: The sandbox, the checked fetch and the plugin kit

Facts the probe measured for wazero v1.12.0 with a Go 1.27.5 `wasip1` guest on darwin/arm64:

- A plain `func main` guest runs under `InstantiateModule`, which calls `_start`. One runtime and one compiled module served 640 concurrent instances with no failure.
- A minimal guest is 4.2 MiB. Compiling it takes about 0.6 s once, 17 ms from a shared `wazero.NewCompilationCache()`, and a fresh instance runs in about 1.4 ms.
- `wazero.NewModuleConfig()` gives the guest no arguments, no environment, no directory, an empty stdin, discarded stdout and stderr, fake clocks and a fixed random source. The guest's `os.ReadFile`, `net.Dial` and `http.Get` all fail.
- `WithMemoryLimitPages` is a runtime option, so a memory cap means one runtime per plugin. A guest over its cap exits with code 2.
- A guest that loops forever stops at the context's deadline only with `WithCloseOnContextDone(true)`; the error satisfies `errors.Is(err, context.DeadlineExceeded)`.
- `os.Exit(1)` reaches the host as `*sys.ExitError` with code 1, and a panic as code 2.
- Host functions come from `NewHostModuleBuilder("ct")` with `WithGoModuleFunction`; the guest imports them with `//go:wasmimport ct <name>`, and the context given to `InstantiateModule` reaches each host call.
- wazero adds itself alone to `go.mod`.

The plugin interface this stage fixes, recorded in its ADR:

- A plugin is a WASI preview 1 command module. The call's arguments arrive as JSON on stdin. The result is UTF-8 text on stdout. Exit code 0 is a result, exit code 1 is a tool error whose message is the text on stdout, and any other end is a failure of the call.
- Host module `ct` exports `fetch(req unsafe.Pointer, reqLen uint32) int32`, which performs one request and returns the length of the response JSON it holds for this instance (or -1 for an unreadable request), and `fetch_read(out unsafe.Pointer, outCap uint32) int32`, which copies that JSON out and returns the bytes written (or -1 when none is held or it does not fit).
- Request JSON: `{"method":"GET","url":"https://...","headers":{"Accept":"..."},"body":"<base64>"}`. Response JSON: `{"status":200,"content_type":"application/json","body":"<base64>"}` or `{"error":"<code>"}` with a code from Task 4.3.
- The guest gets the wall clock, the monotonic clock, sleep and `crypto/rand`. It gets no arguments, environment, files or sockets, and its stderr is discarded.

### Task 4.1: The plugin kit and the test plugin

**Files:**
- Create: `internal/plugkit/plugkit.go`, `internal/plugkit/fetch_wasip1.go` (`//go:build wasip1`), `internal/plugkit/fetch_other.go` (`//go:build !wasip1`), `internal/plugkit/plugkit_test.go`
- Create: `internal/sandbox/testdata/testplugin/main.go`

**Interfaces:**
- Produces:

```go
type Request struct { Method, URL string; Header map[string]string; Body []byte }
type Response struct { Status int; ContentType string; Body []byte }
type FetchError struct{ Code string } // Error() gives "fetch refused: <code>"
func Fetch(req Request) (Response, error) // off wasip1: FetchError{Code: "no_host"}
func Run(handle func(args json.RawMessage) (string, error)) // stdin to handle to stdout; a handler error prints its text and exits 1
func run(in io.Reader, out io.Writer, handle func(json.RawMessage) (string, error)) int // Run's body, for native tests
func encodeRequest(Request) ([]byte, error); func decodeResponse([]byte) (Response, error)
```

- The test plugin calls `plugkit.Run` and switches on the `do` argument: `echo` (returns `text`), `fail` (handler error `text`), `exit3`, `panic`, `spin`, `hog` (allocates until it dies), `big` (writes `n` bytes), `counter` (increments a package variable and returns it), `readfile`, `env`, `dial`, `time`, `fetch` (one `plugkit.Fetch` of `request`, returning the status and body or the refusal code), `fetch_n` (`n` fetches).

- [ ] **Step 1: Write the failing tests** in `plugkit_test.go`: `TestRun` (arguments reach the handler; its text reaches the writer; a handler error gives exit 1 with the message; empty stdin reaches the handler as `{}`), `TestRequestResponseJSON` (the exact JSON shapes above; a body of arbitrary bytes survives), `TestFetchOffHost` (`no_host` in a native build).
- [ ] **Step 2: Run** `go test ./internal/plugkit -count=1`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** the kit and write the test plugin. The `wasip1` file needs `//nolint:gosec // G103: ...` reasons on its `unsafe` use.
- [ ] **Step 4: Run** `go test ./internal/plugkit -race -count=1` and `GOOS=wasip1 GOARCH=wasm go build -o <tmp>/testplugin.wasm ./internal/sandbox/testdata/testplugin`. Expected: PASS, and a `.wasm` file.
- [ ] **Step 5: Commit** `feat(plugkit): the guest side of the plugin interface, with a test plugin`.

### Task 4.2: The sandbox

**Files:**
- Modify: `go.mod`, `go.sum` (`go get github.com/tetratelabs/wazero@v1.12.0`)
- Create: `internal/sandbox/sandbox.go`, `internal/sandbox/sandbox_test.go`
- Modify: `.golangci.yml` (depguard: wazero is allowed in `internal/sandbox` alone; `internal/gateway` and `cmd/ct-gateway` may import none of `internal/sandbox`, `internal/fetch`, `internal/execnode`)
- Create: `docs/adr/NNNN-plugin-interface.md` (the next free number)

**Interfaces:**
- Consumes: `plugin.Limits` (2.2); the test plugin (4.1).
- Produces:

```go
// Fetcher answers one request JSON with one response JSON. A nil Fetcher refuses every request.
type Fetcher interface{ Fetch(ctx context.Context, req []byte) []byte }
type Result struct { Text string; IsError bool }
var ErrTimeout, ErrTooLarge, ErrCrashed error

type Plugin struct{ ... } // one wazero runtime with the plugin's memory cap, and its compiled module
type Cache struct{ ... } // compiled code shared by every plugin a process loads
func NewCache() *Cache
func Load(ctx context.Context, cache *Cache, wasm []byte, lim plugin.Limits) (*Plugin, error)
func (p *Plugin) Call(ctx context.Context, args []byte, f Fetcher) (Result, error)
func (p *Plugin) Close(ctx context.Context) error
```

`Load` builds the runtime with `WithCloseOnContextDone(true)`, `WithMemoryLimitPages(lim.MemoryMB * 16)` and the shared cache, instantiates WASI and the `ct` host module, and compiles the module. `Load` ends at its context's deadline while the compile runs on and fills the cache, and a load of a module another load is compiling waits for that compile. `Call` runs one fresh anonymous instance under a deadline of `lim.TimeoutMS`, which covers the instance's start, the guest's runtime start and its main, with stdin set to the arguments, stdout capped at `lim.MaxResultBytes`, stderr discarded, and `WithSysWalltime()`, `WithSysNanotime()`, `WithSysNanosleep()`, `WithRandSource(rand.Reader)`. The call's `Fetcher` and its held response travel in the context. Outcomes: exit 0 gives `Result{Text}`; exit 1 gives `IsError`; the deadline gives `ErrTimeout`; output past the cap gives `ErrTooLarge`; any other exit, or text that is invalid UTF-8, gives `ErrCrashed`.

- [ ] **Step 1: Write the failing tests.** A helper builds the test plugin once per test binary with `go build` (`GOOS=wasip1 GOARCH=wasm`) into a temporary directory and loads it once.
  - `TestCallEcho`, `TestCallToolError` (`fail` gives `IsError` and the message), `TestCallCrash` (`exit3` and `panic` give `ErrCrashed`).
  - `TestCallDeadline`: `spin` under a 200 ms limit returns `ErrTimeout`, and the call returns within 5 s.
  - `TestCallMemoryCap`: `hog` under 32 MiB returns `ErrCrashed` and the next `echo` call passes.
  - `TestCallResultCap`: `big` one byte past the cap returns `ErrTooLarge`; at the cap it passes.
  - `TestGuestHasNoAmbientAccess`: `readfile` of `/etc/passwd`, `env` and `dial` each report failure, an empty environment and no arguments.
  - `TestFreshInstancePerCall`: `counter` returns 1 on every call.
  - `TestConcurrentCalls`: 32 goroutines of 10 calls each all pass.
  - `TestFetchBridge`: a recording `Fetcher` receives the guest's exact request JSON; the guest receives its response, a 100 KiB body intact; a nil `Fetcher` gives the guest `not_allowed`.
  - `TestStderrIsDiscarded`: after `panic` with a marker in its text, neither the result nor the error holds the marker.
- [ ] **Step 2: Run** `go test ./internal/sandbox -count=1`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement.** Conversions between `uint64` stack values and offsets need `//nolint:gosec // G115: ...` reasons.
- [ ] **Step 4: Add the two depguard rules** and run `./check.sh lint`. Expected: it passes. A scratch file in `internal/gateway` that imports wazero, and one that imports `internal/sandbox`, each make it fail (remove both afterwards).
- [ ] **Step 5: Write the ADR**, in ADR 0001's shape, with the interface above and the manifest format of Task 2.2. Options turned down: a reactor module with exported functions (state would survive between callers), one fetch import that the guest retries with a larger buffer (the retry would send a second request), WASI sockets (wazero's are listen-only and bypass the checked fetch).
- [ ] **Step 6: Run** `go test ./internal/sandbox ./docs/... -race -shuffle=on -count=1` and note the package's wall time. Expected: PASS. A warm run above 15 s goes to the ledger with its cause before the stage closes, since `./check.sh` has a 60 s budget.
- [ ] **Step 7: Commit** `feat(sandbox): run plugins in wazero with caps and one host fetch`. Gate changes: `go.mod` (wazero v1.12.0), `.golangci.yml` (the depguard rule, a tightening).

### Task 4.3: The checked fetch

**Files:**
- Create: `internal/fetch/fetch.go`, `internal/fetch/addr.go`, `internal/fetch/fetch_test.go`, `internal/fetch/addr_test.go`, `internal/fetch/fuzz_test.go`

**Interfaces:**
- Consumes: `plugin.Manifest` and `Allows` (2.2); satisfies `sandbox.Fetcher` (4.2).
- Produces:

```go
func AddrAllowed(a netip.Addr) bool
type Guard struct{ ... } // a manifest, its secrets, a user agent; unexported resolve, dial and root-certificate seams for this package's tests
func New(m plugin.Manifest, secrets map[string]string, userAgent string) *Guard
func (g *Guard) Session() *Session                               // one per tool call; it counts requests
func (s *Session) Fetch(ctx context.Context, req []byte) []byte
```

`Fetch` applies these in order and answers `{"error":"<code>"}` at the first that fails:

| # | Check | Code |
|---|---|---|
| 1 | The request JSON decodes; the URL is absolute with no userinfo and no fragment; a body comes with POST alone and is at most 65 536 bytes | `bad_request` |
| 2 | The session has made fewer than `limits.max_requests` requests | `too_many_requests` |
| 3 | `Manifest.Allows(method, scheme, lower-case host, port)` | `not_allowed` |
| 4 | The host resolves, and every address it resolves to passes `AddrAllowed` | `address_refused` |
| 5 | The connection goes to the first checked address, with TLS for the host's name; a `Control` function on the dialler checks the socket's address again | `address_refused`, `unreachable` |
| 6 | The answer is no redirect: a 3xx status is never followed | `redirect` |
| 7 | The Content-Type is `text/*`, `application/json` or ends in `+json` | `bad_content_type` |
| 8 | The body, after any decompression, is at most `limits.max_response_bytes` | `too_large` |
| 9 | The call's deadline has not passed | `timeout` |

The request carries the guest's `Accept`, `Accept-Language` and `Content-Type` headers alone, `User-Agent: ct-exec/<version>`, and the manifest's secret header with the operator's value. The transport uses no proxy, keeps no connection alive and reuses none between requests.

`AddrAllowed` refuses: unspecified, loopback, private (10/8, 172.16/12, 192.168/16), link-local (169.254/16, fe80::/10), carrier NAT (100.64/10), 0.0.0.0/8, 192.0.0.0/24, 192.0.2.0/24, 198.18.0.0/15, 198.51.100.0/24, 203.0.113.0/24, multicast, 240.0.0.0/4, fc00::/7, 2001:db8::/32, 64:ff9b::/96, 2002::/16, 2001::/32, and an IPv4-mapped address whose IPv4 form is refused.

- [ ] **Step 1: Write the failing tests.**
  - `TestAddrAllowed`: for each range, its first and last address are refused and the neighbours outside it pass; `::ffff:127.0.0.1`, `::ffff:10.0.0.1` and `64:ff9b::7f00:1` are refused; `93.184.216.34` and `2606:4700::1111` pass.
  - `TestFetchAllowsManifestHost`: with the resolve seam answering `93.184.216.34`, the dial seam sees exactly `93.184.216.34:443` and connects to an `httptest` TLS server; the status, content type and body come back.
  - `TestFetchRefusesOffManifest`: another host, port, scheme and method each give `not_allowed`, and the resolve seam is never called.
  - `TestFetchRefusesURLTricks`: `https://api.test.example@evil.example/`, a trailing dot, an IP literal, a fragment and a backslash host each give `bad_request` or `not_allowed`, with no dial.
  - `TestFetchRefusesMixedAnswers`: answers of one public and one private address give `address_refused`, with no dial.
  - `TestFetchRefusesMappedAddresses`: the three mapped forms above give `address_refused`.
  - `TestDialControlChecksAgain`: the dialler's control function refuses `127.0.0.1:443` and `[::1]:443`.
  - `TestFetchFollowsNoRedirect`: a 302 to `http://169.254.169.254/` gives `redirect`; the server saw one request and the dial seam one call.
  - `TestFetchContentTypes`, `TestFetchSizeCap` (one byte past the cap; a gzip body that inflates to 10 MiB reads no more than the cap plus one), `TestFetchRequestCap`, `TestFetchDeadline`.
  - `TestFetchSecretHeader`: the server sees the operator's value; a guest header of that name, `Authorization`, `Cookie` and `Host` are dropped; the response JSON and every error hold no secret.
  - `FuzzFetchRequest`: arbitrary request bytes cause no panic, and the recording dial seam never sees an address `AddrAllowed` refuses or a host off the manifest.
- [ ] **Step 2: Run** `go test ./internal/fetch -count=1`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/fetch -race -shuffle=on -count=1` and `go test ./internal/fetch -run '^$' -fuzz FuzzFetchRequest -fuzztime 30s`. Expected: PASS, no crasher.
- [ ] **Step 5: Commit** `feat(fetch): the plugin's one way out, checked against its manifest`.

Then close the stage. Before this stage's pull request, two review agents on the most capable model read, one each, `internal/fetch` as an attacker who controls the guest and a DNS answer, and `internal/sandbox`'s host functions as an attacker who controls the guest's memory arguments.

---

## Stage 5: `ct-exec`, the end-to-end test and the release

### Task 5.1: Node configuration and plugin loading

**Files:**
- Create: `internal/execnode/config.go`, `internal/execnode/plugins.go`, `internal/execnode/config_test.go`, `internal/execnode/plugins_test.go`

**Interfaces:**
- Consumes: `plugin.Parse`, `plugin.FileSHA256` (2.2); `sandbox.Load`, `sandbox.Cache` (4.2).
- Produces:

```go
// Config is ct-exec's state, at <dir>/config.json with mode 0600. Token is the node token and is never printed.
type Config struct {
	Server     string   `json:"server"`
	Token      string   `json:"token"`
	GatewayKey string   `json:"gateway_key"` // base64 of the pinned Ed25519 public key; "" before the first connection
	MaxCalls   int      `json:"max_calls"`   // calls in flight; 0 means 4
	Enabled    []string `json:"enabled"`     // plugin names the operator switched on
}
func DefaultDir() (string, error) // ~/.communitytokens/exec
func LoadConfig(dir string) (Config, error); func SaveConfig(dir string, c Config) error // written whole, then renamed
func LoadSecrets(dir string) (map[string]string, error) // <dir>/secrets.json; refused when group or others can read it

type loadedPlugin struct { Manifest plugin.Manifest; Plugin *sandbox.Plugin }
type skippedPlugin struct { Name, Reason string } // Reason: "no manifest", "bad manifest", "hash mismatch", "missing secret", "load failed", "load ran past its deadline"
func loadPlugins(ctx context.Context, dir string, enabled []string, secrets map[string]string, cache *sandbox.Cache) ([]loadedPlugin, []skippedPlugin)
```

A plugin is the pair `<dir>/plugins/<name>.wasm` and `<dir>/plugins/<name>.json`. It loads when it is enabled, the manifest parses, the file's SHA-256 equals the manifest's, and every secret the manifest names has a value.

This package imports no wazero (the depguard rule of Task 4.2): the cache is `sandbox.NewCache()`.

- [ ] **Step 1: Write the failing tests.** `TestConfigRoundTrip` (mode 0600; a reader never sees a half-written file), `TestSecretsFileMode` (0644 is refused), `TestLoadPlugins` (one good plugin loads; one case per `Skipped` reason; a plugin outside `enabled` is neither loaded nor skipped).
- [ ] **Step 2: Run** `go test ./internal/execnode -count=1`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/execnode -race -shuffle=on -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(execnode): node configuration and plugin loading`.

### Task 5.2: The node loop

**Files:**
- Create: `internal/execnode/node.go`, `internal/execnode/node_test.go`
- Modify: `.golangci.yml` (depguard: `github.com/coder/websocket` is also allowed in `internal/execnode`)

**Interfaces:**
- Consumes: `proto.ToolFrame`, `proto.ToolCodec`, `proto.VerifyReceipt`, `proto.GatewayKeyID`, the `ToolErr*` codes (2.3); `loadPlugins`, `Config` (5.1); `fetch.New` (4.3); `sandbox.Plugin.Call` (4.2).
- Produces:

```go
type Env struct { Dir, Version string; Out io.Writer; Now func() time.Time /* plus the dial and backoff seams tests need */ }
func Run(ctx context.Context, env Env) error // connects, serves calls, reconnects with backoff, until ctx ends or a fatal error
```

Behaviour the tests pin:

- It dials `<server>/exec/connect` with `Authorization: Bearer <token>` and `User-Agent: ct-exec/<version>`, sends `hello` with its card (version, OS, architecture, `max_calls`, the loaded plugins with their hashes) and expects `welcome`.
- The first `welcome` pins the gateway's key into `config.json`. A later `welcome` with another key is a fatal error that names both key ids and runs no call.
- On `call`, in order: more than `max_calls` in flight answers `busy`; the receipt has to verify under the pinned key with `v` 1, this node's name, the frame's tool, the SHA-256 of the frame's arguments, a time within 120 s of now, and a call id unseen in the last 5 minutes, else `bad_receipt`; the plugin has to be loaded, else `unknown_plugin`. The node appends `{"receipt":"<base64>","sig":"<base64>"}` as one line to `<dir>/receipts.jsonl`, then runs the plugin with a fresh `fetch` session. `ErrTimeout`, `ErrTooLarge` and `ErrCrashed` answer `timeout`, `too_large` and `sandbox`.
- Before each call and every 5 s it checks the modification times of `config.json`, `secrets.json` and the plugin directory. A change reloads the plugins and sends a new `hello`, so `ct-exec disable NAME` applies on the next call. A plugin whose load ran past its 30 s deadline loads again at each recheck with no change, and a new `hello` follows when it loads; a plugin skipped for any other reason waits for a change.
- It answers `ping` with `pong`, and treats 45 s without a frame as a lost connection.
- Its output names connections, reloads, skipped plugins with their reason, and for each call the tool, a status and a duration. It holds no arguments, no results, no token and no secret.

- [ ] **Step 1: Write the failing tests**, against a `gateway.NodeHub` on an `httptest` server with the test plugin.
  - `TestNodeRunsCall`: `NodeHub.Call` returns the echo text.
  - `TestNodeRefusesBadReceipt`: one case each for an unsigned frame, another key, another node's name, another tool, altered arguments, a stale time and a replayed call id; each answers `bad_receipt` and the plugin never runs.
  - `TestNodePinsGatewayKey`: the first connection saves the key; a hub with another key gives the fatal error and no call runs.
  - `TestNodeBusy` (with `max_calls` 1 and one `spin` call in flight), `TestNodeUnknownPlugin`.
  - `TestNodeDisableAppliesOnNextCall`: after removing the name from `config.json`, the next call answers `unknown_plugin` and `Hosting` no longer lists the node.
  - `TestNodeKeepsReceipts`: the file's line verifies under the hub's public key, names the tool and the call id, and holds no key label and no argument text.
  - `TestNodeReconnects`: after the hub closes the socket, the node connects again and serves a call.
  - `TestNodeOutputHoldsNoContent`: the captured output holds neither the argument marker, the result marker, the token nor a secret.
- [ ] **Step 2: Run** `go test ./internal/execnode -run TestNode -count=1`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement**, and add the depguard entry.
- [ ] **Step 4: Run** `go test ./internal/execnode -race -shuffle=on -count=1` and `./check.sh lint`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(execnode): dial the gateway and run signed tool calls`. Gate changes: `.golangci.yml` (websocket allowed in `internal/execnode`, as it is in `internal/agent`).

### Task 5.3: The `ct-exec` command

**Files:**
- Create: `cmd/ct-exec/main.go`, `cmd/ct-exec/main_test.go`

**Interfaces:**
- Consumes: `execnode.Run`, `LoadConfig`, `SaveConfig`, `LoadSecrets`, `loadPlugins` (5.1, 5.2).
- Produces the commands, each taking `--dir PATH` (default `execnode.DefaultDir()`):

```
ct-exec enroll --server URL   read the node token from standard input and save the configuration
ct-exec enable NAME           switch a plugin on
ct-exec disable NAME          switch a plugin off: it applies on the next call
ct-exec secret NAME           read a secret's value from standard input and save it
ct-exec plugins               list plugins: enabled, hash matches, secrets present
ct-exec run                   connect and serve tool calls
ct-exec version
```

`main.version` and `main.revision` are stamped by the build, as the gateway's are. `enroll` takes a server URL that `https` or a loopback `http` address gives, and a token with the `cte_` prefix. The token and secret values come from standard input alone, so they stay out of the process list and the shell history.

- [ ] **Step 1: Write the failing tests**, through `run(ctx, args, stdin, stdout, stderr) int` as `cmd/ct-agent` tests do: `TestEnroll` (the file holds the server and token with mode 0600; a token without the prefix and an `http` URL off loopback are refused; the token is in no output), `TestEnableDisable`, `TestSecret` (the value is in no output; the file's mode is 0600), `TestPluginsList` (the three columns for a good plugin, a hash mismatch and a missing secret), `TestVersion`, `TestUsage` (an unknown command exits 2 with the usage).
- [ ] **Step 2: Run** `go test ./cmd/ct-exec -count=1`. Expected: FAIL (no package).
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./cmd/ct-exec -race -shuffle=on -count=1` and `./check.sh types`. Expected: PASS for all four targets.
- [ ] **Step 5: Commit** `feat(ct-exec): the Execution Node command`.

### Task 5.4: The end-to-end test

**Files:**
- Create: `test/integration/tools_e2e_test.go`

**Interfaces:**
- Consumes: everything above, in process: the gateway as `test/integration` builds it today, `gateway.NewNodeHub`, `execnode.Run`, the test plugin built with `go build`, and the SDK's client.

- [ ] **Step 1: Write `TestToolsEndToEnd`.** It starts a gateway with a receipt key, adds and vouches a node through `gateway.Admin`, approves three manifests for the test plugin (`test_echo` with no hosts; `test_fetch` with host `api.test.example`, bound to the node; `test_spin` with no hosts and a 500 ms timeout, the only short one), enrols a node directory with every plugin enabled and runs `execnode.Run`. Then, through `mcp.NewClient`:
  - A keyless client lists seven tools, and its call to `test_echo` is an unknown-tool error.
  - An unvouched key lists ten tools, and its call returns `toolRefused`.
  - After `vouch key`, the call returns the echoed text; `tool_calls` holds one `ok` row with the node, the tool and the key id; the node's `receipts.jsonl` line verifies under `GET /api/gateway-key`.
  - `test_fetch` asked for `https://other.test.example/` returns the plugin's text holding `not_allowed`.
  - `spin` on `test_spin`, under its manifest's 500 ms timeout, returns `toolUnavailable` and a `timeout` row. The other two manifests carry the 30000 ms limit, so a call that must answer never races the short one.
  - After `pause-tools on` the next call returns `toolRefused`; after `off` it passes; after `test_echo` leaves the node's `enabled` list, the next call returns `toolUnavailable`.
  - A dump of every table, the gateway's log and the node's output holds neither the argument marker nor the result marker.
- [ ] **Step 2: Run** `go test ./test/integration -run TestToolsEndToEnd -race -count=1`. Expected: PASS, since stages 1 to 4 and Tasks 5.1 to 5.3 built every part. A failure here is a defect in an earlier task: fix it there, with a test at that level first.
- [ ] **Step 3: Commit** `test(integration): tool call from an MCP client through a node and back`.

### Task 5.5: Build, release lists and operator docs

**Files:**
- Modify: `scripts/build.sh` (build `ct-exec-{darwin,linux}-{arm64,amd64}` with the gateway's `-X main.version` and `-X main.revision` flags), `scripts/test/test_build.sh` (the artefact list and its checks)
- Modify: `deploy/deploy.sh` (the binary list and both upload lists), `deploy/remote.sh` (the binary list, the `SHA256SUMS` check and the copy into `dl/`), `scripts/test/test_remote_switch.sh` (the uploaded files)
- Create: `deploy/ct-exec.service`
- Create: `docs/exec-node.md`, `docs/plugins.md`
- Modify: `README.md` (layout table: a `cmd/ct-exec` row, and the new `internal/` packages), `docs/architecture/2-containers.md` (download contents), `docs/architecture/4-deployment.md` and `docs/architecture/7-delivery-and-gates.md` (the file list and its count), `.github/ISSUE_TEMPLATE/bug_report.yml` (an Execution Node choice)

**Interfaces:**
- Produces the unit `deploy/ct-exec.service`: `User=ct-exec`, `ExecStart=/opt/ct-exec/ct-exec run --dir /var/lib/ct-exec`, `NoNewPrivileges=yes`, `ProtectSystem=strict`, `ReadWritePaths=/var/lib/ct-exec`, `ProtectHome=yes`, `PrivateTmp=yes`, `PrivateDevices=yes`, `RestrictAddressFamilies=AF_INET AF_INET6`, `SystemCallFilter=@system-service`, `IPAddressDeny=` holding the private, loopback, link-local and carrier NAT ranges of Task 4.3, and no `MemoryDenyWriteExecute`, since wazero's compiler maps executable memory (a comment in the unit says so).
- `docs/exec-node.md` covers: who runs a node and what they take on; that an operator can read the arguments and results of the calls their node runs; setting up as its own user on Linux and macOS; `enroll`, `enable`, `secret`; what `receipts.jsonl` holds and how to check a line against `GET /api/gateway-key`; the kill switches on both sides; that the build covers macOS and Linux, as `ct-agent`'s does.
- `docs/plugins.md` covers: the interface, `plugkit`, the manifest and its limits, building with `GOOS=wasip1 GOARCH=wasm`, and that a tool joins through a reviewed pull request holding its source and manifest.

- [ ] **Step 1: Change `test_build.sh` first** so it expects the four `ct-exec` files, then run `./check.sh selftest`. Expected: FAIL at "artefacts are exactly".
- [ ] **Step 2: Change `build.sh`**, then the deploy scripts and their selftest, and add the unit.
- [ ] **Step 3: Run** `./check.sh selftest` and `scripts/build.sh`. Expected: PASS; `dist/` holds the four `ct-exec` files in `SHA256SUMS`; `dist/ct-exec-darwin-arm64 version` prints the stamped version.
- [ ] **Step 4: Write the two docs** and the edits to the architecture pages. Run `go test ./docs/... -count=1`. Expected: PASS.
- [ ] **Step 5: Commit** `build: ship ct-exec beside the agent`. Gate changes: `scripts/build.sh`, `scripts/test/test_build.sh`, `scripts/test/test_remote_switch.sh`, `deploy/deploy.sh`, `deploy/remote.sh` and `deploy/ct-exec.service`, each with its reason.

Then close the stage.

## Stage 6: One connection core for Hub and NodeHub

Branch `feat/mcp-conncore` off `feat/mcp-exec`, its own pull request. Source: the architecture audit of the stack, findings 1 and 6: `NodeHub` copies `Hub`'s connection lifecycle and the copies have drifted, and the gateway keeps two sliding-window rate limiters.

### Task 6.1: Prove or clear the agent side's missing close state

Files: `internal/gateway/hub_test.go`.

- `nodeConn` records `shut` after `CloseNow` returns, so a send after the hub's close counts as unsent and the call fails over (`nodeConn.ended`, `NodeHub.Call`). `agentConn.closeWith` has no such state.
- Write a test: start a hub with one agent connection, run the gateway's close hook, then send a prompt to that box. Assert the caller gets the same error a box that is offline gives, and the ledger counts no answered call.
- If it fails, it is the bug Task 6.2 fixes. If it passes, the agent path has no observable fault: the pull request says so, and the test stays as the guard.

### Task 6.2: `wsConn`, the shared connection core

Files: new `internal/gateway/wsconn.go` and `wsconn_test.go`; `hub.go`, `nodehub.go`.

- `wsConn` holds the socket, `why`, `seen`, `shut`, `done`, and has `closeWith(reason)`, `closeReason(err, peer) string`, `touch`, `lastSeen`, `ended() bool`, `send(ctx, frame) error`, and `heartbeat(ctx, recheck func() bool, ping func() error)`.
- `agentConn` and `nodeConn` embed it and keep only their routing: `Stream` maps for agents, `chan nodeResult` for nodes, and each hub's `outcome` mapping.
- `ServeAgent` and `ServeNode` keep their own authentication and their own read loop; the open, ping, timeout and close sequence moves into `wsConn`.
- `connSet` holds each hub's accepted connections, its closed state and its wait group: the accept sequence and the shutdown in `Close` are one code for both hubs.
- One log shape for `closeReason`: the node side's, which leaves out `err.Error()` text and the peer's close text, since both can carry peer data.
- Tests: `wsconn_test.go` covers close once, close reason, heartbeat drop on a silent peer, send after close (with an injected clock). The existing hub, nodehub and nodestall tests pass unchanged.

### Task 6.3: One rate window

Files: `mcp_guard.go`, `proxy.go`, new `ratewindow.go` and its test.

- One `rateWindow` type: per-minute cap, optional per-day cap, and the idle sweep the MCP one has. `Proxy.allow` and the MCP guard both use it.
- Tests: a table over both caps and the sweep, on an injected clock. `proxy_test.go` and `mcp_guard_test.go` pass unchanged.

### Acceptance

- `./check.sh` passes on the branch head; `./check.sh integration` and `soak` pass, since both drive the agent hub.
- `go test -race -count=3 ./internal/gateway/` clean.
- Net lines removed from `internal/gateway` non-test code: about 150 or more.
- The pull request's Gate changes section is empty (no gate file touched) and its What changed cites this section.

## Left for later work

- Every tool, the Messenger's tool loop (#44), the NSFC guidelines text and its content rules (#173), and calls across gateways (#167).
- Self-service node enrolment and a node install script: the steward issues node tokens by hand in this base.
- Node vouches through `POST /api/vouches` and the dashboard: the steward records them with `admin vouch node`.
- A Windows build of `ct-exec`, which arrives with `ct-agent`'s.
- The notice at key issuance that a node operator can read a tool call's arguments and results, which ADR 0019 asks for before a tool ships.
- Counsel's review, which comes before any tool with outbound hosts is approved on a production gateway.
