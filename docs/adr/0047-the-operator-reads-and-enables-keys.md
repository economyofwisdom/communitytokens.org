# 0047. The operator reads one key, ranks keys by ledger rows, and enables a key, except a retired owner key

## Status

Proposed

## Context

`ct-gateway admin disable-key` sets `keys.disabled` to 1, and until this
change no command set it back to 0 (#239). An operator who disabled a key by
mistake, or for a while, had to run an `UPDATE` on the live database. The
running gateway honours that `UPDATE` on the key's next call.

The admin had no command that read one key's record or that counted a key's
ledger rows. `tool-refusals` prints refused tool calls by key label alone, and
`GET /api/ledger` returns the newest 500 rows with no filter by key.

`rotate-owner-key` mints a new owner key for a box and disables the old one.
The old key keeps `owner_box`, so its earlier calls on its own box stay out of
the consumer totals. The gateway grants owner rights from `owner_box` alone:
owner priority in the box's queue, profile edits, banter, and vouching for
the box (`authOwnerBox` in `internal/gateway/vouch.go`). A retired owner key
that was enabled again would hold all of these beside the new key.

`release-name` blanks `owner_box` on the released box's keys, so a former
owner key of a released box is a consumer key.

## Decision

- `ct-gateway admin enable-key ID` clears `keys.disabled` and prints the key's
  id and label. A key that is enabled already prints that, and the command
  changes nothing. A session key whose time has passed enables, and the output
  says it still answers 401.
- `enable-key` refuses a key whose `owner_box` names a box whose
  `owner_key_id` is another key. The refusal names the box and points to
  `rotate-owner-key`, which issues a new owner key. The check and the write
  are one `UPDATE`, so a rotation that lands between the lookup and the write
  cannot slip past it.
- `ct-gateway admin key-info ID` prints the key's id, label, owner box (a
  retired owner key marked), creation time, expiry time, disabled flag, the
  vouches that count for it, and its ledger rows by box and status. It prints
  no hash, address, note or secret.
- `ct-gateway admin top-keys [DAYS]` ranks keys by their ledger rows over DAYS
  UTC days, today included (7 by default), as `tool-calls` windows its counts.
  It prints the 20 keys with the most rows and counts the rest on one line.
  The count is labelled rows: a unified call that fails over writes a row for
  each box it tried and counts once against the key's limit.
- The three commands take a key by id or by the label the ledger shows, as
  `disable-key` does, through one store method, `KeyByRef`. A label that
  several keys share is refused, and the refusal names their ids.
- `key-info` and `top-keys` write nothing.
- The keys table gains no column: it records no time of disabling.
- `usage` gains no index on `key_id`. `key-info` scans the table once.

## Consequences

- Disabling a key can be undone with the admin, and a disabled voucher's
  owner key gets its box's vouches back at the next read.
- A key leaked from a box and retired by `rotate-owner-key` stays disabled,
  whatever the operator types.
- An operator who wants a retired owner key back as a consumer key has no
  command for it. Releasing the box's name blanks `owner_box` on its keys, and
  the key then enables.
- `key-info` takes about a second on a `usage` table of 1,000,000 rows. Each
  ledger write stays as it was.
- `top-keys` over seven days reads the rows through `usage_ts`.

## Alternatives considered

- Let `enable-key` enable a retired owner key, with a warning. The box would
  then have two owner keys, and the rotation was the remedy for a leaked one.
- Clear `owner_box` when `enable-key` enables a retired owner key. The key's
  earlier self-calls would then count as consumer calls in the totals, which
  is what `rotate-owner-key` keeps `owner_box` set to prevent.
- Add `keys.disabled_at`. `disable-key`, `rotate-owner-key` and any later path
  that ends a key would each have to write it, and the gateway reads the flag
  alone. It can come with a change that needs it.
- Add an index on `usage(key_id, ts)`. Every ledger write would pay for a read
  the operator runs by hand.
- Page `/api/ledger` by key. That is a public route with its own questions
  about what a key holder may see of other keys, apart from the operator's
  reads.
