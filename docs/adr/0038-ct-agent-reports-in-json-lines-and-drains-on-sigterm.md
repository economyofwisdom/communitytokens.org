# 0038. ct-agent writes its reports as JSON lines for a program that runs it, and drains on SIGTERM

## Status

Proposed

## Context

A program that starts `ct-agent` for its user, such as a desktop model manager that runs the
engine as well, has to show what the agent does and stop it without cutting off callers. ADR 0021
and ADR 0022 let such a supervisor hold the box token and the engine key. What it reads back is
the human text, and that falls short in four ways, read from the code at main `0985bc3`:

- `run` prints timestamped lines (`runner.say` in `internal/agent/agent.go`). A supervisor can
  tell "connected" from "disconnected" only by matching their wording, and a call's model, status
  and token counts only by parsing `request N done: 200, 7 prompt + 3 completion tokens, 0.4 s`.
  A rewording breaks it.
- Every failure exits 1, and its kind lives in the message alone. A supervisor cannot tell an
  engine that is not up yet, which is worth a retry, from a refused box token, which needs a new
  enrollment.
- `enroll` prints the confirmation code inside prose, and `--no-save-token` prints the box token
  on a `ct-box-token: ` line among the others.
- SIGTERM and Ctrl-C both cancel run's context (`cmd/ct-agent/main.go`), and `serve` derives each
  call's context from it, so a stop aborts every call in flight. The comment on `stopSignals`
  says the agent "finishes the calls in flight", but `serve` cancels them first. A supervisor that
  restarts the agent, for an update or a new model, cuts off the callers it was serving. On
  Windows, Go delivers Ctrl-Break as `os.Interrupt`, the same as Ctrl-C (ADR 0031).

## Decision

- Each thing the agent reports to a supervisor is one value of package `internal/agent/event`,
  made at one place in the agent and written once: as one JSON line when a supervisor asked for
  them, and otherwise as its human text, the lines `ct-agent` printed before. Lines that are no
  report, such as the hardware and model lists or the `request N` lines, stay human text.
  `internal/agent/output_test.go` pins the human text, word for word, as it was before this
  change.
- `enroll --json` and `configure --json` write their result, and `run --events json` writes its
  events, on standard output, which then holds JSON lines alone; the human lines go to standard
  error. With `--json`, enroll and configure ask nothing, as with no terminal. `status` and
  `version` take no flag: a supervisor needs neither.
- Every line opens with `v` (1), `type` and `time`. Under version 1 a release may add fields,
  types and codes; a rename or a removal takes version 2.
- The results are `confirm` (the confirmation code and when it expires, written before enroll
  waits), `enrolled` (with `box_token` when `--no-save-token` leaves the token to the supervisor),
  `configured`, and `error`. The events of run are `starting`, `engine_detected`, `engine_lost`,
  `connected`, `disconnected` (with the retry delay), `call`, `shutting_down` and `stopped`.
- A `call` line carries the endpoint, model, status, outcome, the engine's token counts and the
  duration. It comes from the record each relayed call has already for the per-hop timings of
  ADR 0035 (`internal/agent/timing.go`), which now keeps these too: one record per call. Prompt
  and answer text appear in no line (definition of done, item 5).
- A failure writes an `error` line last, with a stable code (`usage`, `not_enrolled`,
  `config_invalid`, `engine_address`, `engine_unavailable`, `model_unavailable`,
  `gateway_unreachable`, `gateway_refused`, `token_refused`, `box_disabled`, `confirm_timeout`,
  `locked`, `stopped`, `internal`) and the message. The exit codes stay 0, 1 and 2.
- SIGTERM drains `run`: new calls get 503 `box is shutting down`, the calls in flight finish,
  and then the WebSocket closes with `ct-agent stopped` and `run` returns 0. The gateway's call
  limits already end a call that runs long, with a `cancel` frame, so the agent keeps no drain
  timer of its own. Ctrl-C still stops at once, and so does any signal during a drain.
- On Windows, Ctrl-Break drains: a console control handler of the agent's own, which Windows
  calls before Go's, takes `CTRL_BREAK_EVENT`. Ctrl-C, closing the console, logging off and
  shutting down stop at once. This replaces the stop clause of ADR 0031, under which Ctrl-Break
  stopped at once as Ctrl-C does.

## Consequences

- A supervisor reads one documented shape and branches on codes, and a rewording of the human
  lines breaks nothing. It can count calls, tokens and time per model on its own side.
- A person at a terminal sees the same text as before. The one new human line is the drain's,
  which only SIGTERM or Ctrl-Break, new behaviour, prints.
- A restart through SIGTERM no longer cuts off callers. While the box drains, the gateway keeps
  routing calls to it, and those get 503 until the connection closes: the relay protocol has no
  frame that says a box is draining.
- The field names become an interface the project keeps. A new type or code needs a row in
  `docs/architecture/3-components-agent.md`; `event_test.go` reads the types and codes from the
  source and fails when the page lacks one.
- `engine_lost` follows the calls: an engine that stops while the box is idle shows lost at the
  next call. A rescan of the engine's models (#252) also sees it. Whichever of #252 and this
  change lands second routes that rescan into `engine_lost` and adds a `models_changed` event,
  so one mechanism reports each.
- CI has no Windows runner (ADR 0031), and Wine delivers no Ctrl-Break to a process group, so
  the Windows drain runs only where a maintainer runs `go test ./cmd/ct-agent` on Windows.

## Options turned down

- **Parsing the human lines.** It needs nothing from the agent, and breaks with any rewording,
  which the house prose rules make frequent. The lines also leave out what a supervisor needs,
  such as whether a call reached the engine.
- **A local status HTTP endpoint.** It opens a port on the producer's computer that every local
  process can read, needs its own address and port choice on three systems, and gives a pull
  model to events that happen once, such as a call ending. The agent dials out and listens on
  nothing today (ADR 0002).
- **A status file.** It holds the last state alone, so a supervisor polls it and misses the
  events in between, and two writers or a crash mid-write need care a stream does not.
- **`log/slog` with a JSON handler.** It is in the standard library, but its records are log
  lines: a message string and attributes the call site chooses, with no type to branch on and no
  version. The human text would then come from the same handler and change shape, and `slog`
  would add a second output path beside `say` and `printf`.
- **Finer exit codes under `--json`, such as 2 to 6 by family.** The error line carries the code
  already, and `install.sh` and existing scripts read 0, 1 and 2. Two schemes would have to agree.
- **A `--drain-timeout` flag.** The gateway's call limits bound each call, and a supervisor that
  wants a shorter drain sends a second signal. A flag would add a third limit to keep in step.
- **`status --json` and `version --json`.** A supervisor needs neither yet; they can follow under
  version 1 when one does.
- **Draining on Ctrl-C too.** A producer pressing Ctrl-C at a terminal wants the box offline now;
  supervisors and service managers send SIGTERM.
- **Writing both the human text and the JSON line for a report.** Standard error would then hold
  the box token from `enroll --no-save-token --json`, which a supervisor may log.
