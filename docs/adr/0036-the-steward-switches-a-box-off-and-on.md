# 0036. The gateway steward switches a box off and on, and ct-agent waits it out

## Status

Proposed

## Context

Sev, on 18 December 2026, in the ledger of this change
(`.superpowers/sdd/2026-12-18-box-pause/progress.md`, ruling 1): "Can I have,
on a gateway, to turn off the box ... so the box just turns gray?" and "I need
a PR to have an official script committed ... for the gateway steward."

Until this change the steward had one control over a box: `ct-gateway admin
disable-box`. It hides the box's card and ledger rows, the hub drops its agent
at the next heartbeat, and the next connect gets 403, which ends `ct-agent run`
with "the operator has disabled NAME". It has no undo command.

A stopgap script outside the repository switched a box off by changing the
token hash on its row, so the agent's connect got 401. `ct-agent run` takes 401
as a refused token: it reads its configuration three times and then ends
(`internal/agent/agent.go`, `runner.loop` and `runner.reload`). The producer
then had to start it again by hand after the box came back.

`runner.session` ends the run on 401 and 403 alone. Any other refusal, 503
included, is a failed connect, which the run loop tries again after 1, 2, 4 and
up to 30 s.

## Decision

- `boxes` gains `switched_off INTEGER NOT NULL DEFAULT 0`, added at open
  through `addedColumns`. `ct-gateway admin box-off NAME` sets it to 1 and
  `box-on NAME` sets it to 0. Both answer `no box NAME` for an unknown name,
  refuse a disabled box, and print what they did or that the box is already
  in that state. `deploy/admin.sh` runs them over SSH as it runs every admin
  command.
- From `box-off` on, each call reads the row: the box host answers 503 "box
  offline" and writes a 503 ledger row, as for any offline box; the pool
  leaves the box out of its candidates and its model list; a video job's
  status and download through the pool get 503 "box offline".
- A call that waited in the box's queue reads the row again when it gets a
  slot. If the box was switched off, disabled or released during the wait,
  the call ends there with 503 "box offline" and a 503 ledger row, and the
  agent never sees it. A call that runs without a wait pays for no second
  read.
- The hub's heartbeat reads the row every 15 s and closes the agent's
  connection with the reason "the gateway steward switched the box off".
  `/agent/connect` answers 503 "box switched off by the gateway steward"
  before the upgrade.
- The card stays on `/api/boxes` and `/api/boxes/NAME` and shows offline, the
  way the site draws any box whose agent has gone. The ledger rows and totals,
  the badges and the vouches stay.
- `box-on` clears the column, and the agent's next try is welcomed. The agent
  is unchanged.
- Enrolling the box again keeps the switch; `release-name` deletes the row and
  the switch with it.

## Consequences

- The producer does nothing. `ct-agent run` keeps running, prints one line per
  try, `could not connect (the gateway answered 503); reconnecting in 30s`
  once the delays reach their top, and comes back within 30 s of `box-on`.
- For up to 15 s after `box-off` the agent stays connected and the card shows
  online. Each call that arrives in that time, or that was waiting for a
  slot, gets 503. A call already running when `box-off` runs goes on until it
  ends, or until the heartbeat closes the connection and ends it with "box
  went offline".
- The 503's text stays on the gateway's side: the agent prints the status
  alone, so the producer reads "503" and learns the reason from the steward.
- An agent of a switched-off box dials the gateway after 1, 2, 4, 8 and 16 s,
  then every 30 s, and each dial reads one row.
- `box-off` revokes nothing. A box token that leaked is a case for
  `disable-box` or for enrolling the box again.

## Options turned down

- **Change the token hash, as the stopgap did.** The agent gets 401 and ends
  after reading its configuration, so the producer must restart it.
- **`disable-box` with an undo command.** 403 ends the agent at once, and the
  card and ledger rows disappear while the box is out.
- **Drop the agent the moment `box-off` runs.** The admin command is a second
  process with its own connection to the database and no line to the hub; a
  signal or an internal route would be a new channel to guard. The heartbeat's
  15 s matches `disable-box` and `disable-node`.
- **A close frame or a new frame that tells the agent to wait.** Every agent
  in the field would need an update to read it; 503 works with the agent as it
  ships.
- **A "switched off" state on the card.** The page shows offline today, which
  is what Sev asked to see; a state of its own is a page change for later.
