# 0107. An owner pauses the box, stops the agent and keeps it running with three commands

## Status

Proposed (#260). It amends ADR 0002 on the service and ADR 0026 on what can pause a box.

## Context

An owner who wanted the computer back had one way at first: Ctrl-C in the
terminal that ran `ct-agent run`. Issue #260 asks for a way to run the agent in
the background, a way to stop it, and a pause that keeps the connection.

`ct-agent stop` and `ct-agent service install|remove` came first, without a
record. ADR 0002 still said that a service "comes after the demo". ADR 0026
then gave a connected box a paused state, for sharing hours and for a drain.
The design of the hours left a pause by hand out of scope.

The agent listens on no port, so another command cannot call it. Two files on
disk connect them: `config.json`, and `config.json.lock`, which holds the
process id of the run.

## Decision

**Three commands for three wishes.**

| Wish | Command | What happens |
|---|---|---|
| Take a break, stay connected | `ct-agent pause`, then `ct-agent resume` | The box shows as paused and takes no new call. Calls in flight finish. |
| End the run | `ct-agent stop` | A drain (ADR 0038): calls in flight finish, the agent exits 0 and the box goes offline. On Windows it ends at once. |
| Run without a terminal | `ct-agent service install`, `service remove` | Writes or deletes a launchd agent or a systemd user unit that runs `ct-agent run` at login, and prints the command that loads or ends it. |

**The pause is a setting.** `ct-agent pause` saves `"paused": true` in
`config.json`, and `resume` clears it. Both need no engine, network or running
agent. They read the file and write all of it again, as `configure` does. Every
setting this version knows keeps its value, and a field it does not know is
dropped. `enroll` and `configure` read the pause again right before they save,
so a `pause` or `resume` made while they wait is kept. The pause therefore
outlasts a restart, an update, a login and a new enrollment, until `resume`. A
run that starts paused connects, says so in its first hello and prints how to
resume. `status` shows the pause.

**A running agent looks at the file's time and size every 2 seconds.** It reads
the file when either changed, and every 30 seconds in any case. New sharing
hours take the same path, so they apply as soon. The commands promise 5
seconds. They read the lock file and say whether an agent runs that takes the
change up, or that the next run starts paused.

**The pause and the sharing hours each hold the box on their own.** The box
serves when neither pauses it.

- `resume` outside the sharing hours leaves the box paused by its hours, and
  says when they begin.
- Hours that begin leave a box paused by hand as it is.
- Calls in flight at `pause` get all the time they need. The 2 minutes of ADR
  0026 belong to the end of the hours. They run from that moment for a box
  that is paused by hand too.

**In the rest, a pause by hand is the pause of ADR 0026.** The agent sends
`avail` with `paused` before its first refusal, with the new reason `manual`
and no time. The owner's own calls are refused too. Reads of a video job the
box took still pass. Ollama is asked to unload what the agent had it keep once
the last call has ended, and `resume` preloads again. A call the agent still
refuses carries `Retry-After: 30`, as in a drain, so the gateway counts it as
no failure of the box.

## Consequences

- The gateway needs no change. It pauses a box for any reason it does not know
  (ADR 0026).
- An agent from before 0.1.40 that is still running takes no notice of
  `pause`, and the command says to restart it. Such an agent also drops the
  field when its `configure` saves, so going back a version ends the pause.
- A box can stay paused because its owner forgot. `status` and each start of
  `run` say so, and the public card says paused with no time of return.
- An idle agent reads the file's time and size 30 times a minute.
- A box that changes between paused and serving more than 10 times in a minute
  reaches the gateway's limit on `avail` frames and connects again.
- The card gives no reason for the pause.
- Whether `install.sh` offers the service by default is open, and the
  maintainer's to settle. Until then the install command keeps its terminal.

## Options turned down

- **A signal to the running agent** (SIGUSR1 and SIGUSR2). Windows has none,
  and the pause would end with the process.
- **A local socket or port.** ADR 0002 has the agent open no port, and a socket
  would need its own access rules.
- **`stop` in place of a pause.** The box then shows offline, and coming back
  takes a new start of the agent.
- **A pause with an end, such as `pause 2h`.** Sharing hours cover the regular
  case. It can come later with the `until` that `avail` already has.
- **The owner's calls go through a paused box.** An owner pauses to have the
  computer's memory back, and a call would load the model again. ADR 0026
  refuses them for the hours, and one rule is easier to explain.
