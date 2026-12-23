# 0045. Whoever holds a key can end or replace it

## Status

Proposed

## Context

Until this record a consumer key worked until the operator ran
`ct-gateway admin disable-key` on the server. Issue #254 measured it at commit
`6b8338c`: a key answered 200 after 3,650 days, fifteen guessed routes to end,
replace or report a key answered 404, a disabled key and a made-up one got the
same `401 invalid key`, and the messenger's Forget key left the key working.
The landing page's links carry the key in their address, which the browser's
history keeps. ADR 0005 gives keys the `ctk_` prefix so a leaked one is
recognizable on sight, and a finder had no way to end it.
`/.well-known/security.txt` answered 404.

The design was set out on #254 for Sev's review
(https://github.com/economyofwisdom/communitytokens.org/issues/254#issuecomment-7953468438).
Issue #117 keeps self-service owner key rotation for hardware-backed proof,
and #239 proposes `admin enable-key`.

## Decision

- `POST /api/keys/revoke` and `POST /api/keys/replace` take the key itself as
  `Authorization: Bearer`. Holding the key is the proof, so whoever finds a key
  can end it. Neither route takes a key id or a label: the label is public in
  the ledger.
- Revoke disables the key and records `keys.revoked_at`, a column added to
  `schema` and `addedColumns`. It answers `{"revoked":true}` and nothing else,
  again on a second revoke, which keeps the first time. It takes consumer,
  session and owner keys, an expired session key included.
- Replace mints a new key of the same kind (a 24-hour session key for a session
  key) through the same path as `POST /api/keys`, under `pause-keys` and the
  key limits, and then revokes the old key. The new key has its own id and
  label, no note and no vouches, so a finder who replaces a key gets what
  `POST /api/keys` gives anyone. A refused mint leaves the old key working.
  Replace refuses an owner key with 403: owner key rotation stays with the
  operator's `rotate-owner-key` until #117.
- A revoked key gets 401 `key revoked` on every route that takes a key: the
  boxes, the pool, `/mcp`, rooms, showcase, vouches and browser nodes. Only a
  caller who holds the secret sees that answer. A made-up key and a key the
  operator disabled keep 401 `invalid key`, and the two key routes give those
  the same bytes, a key id or label in place of a key included.
- The two routes share a window of 30 requests a minute per client address in
  gateway memory, with 429 and `Retry-After: 60` past it. A request whose
  `Origin` is another site gets 403, before the key is read.
- The messenger shows Revoke key beside Forget key on the site, acting on a
  second press within 6 seconds. It revokes the key and then forgets it as
  Forget does, `ct.messenger.session.v1` included (ADR 0041). A box host's
  messenger cannot reach the apex, so it shows no Revoke key. The landing
  page's key panel shows Revoke key and Replace key, each acting on a second
  press; Replace shows the new key masked, as a new key is shown.
- `GET /.well-known/security.txt` (RFC 9116) gives the contacts in
  `SECURITY.md`, an Expires 180 days after the request, and the revoke command
  for a found key. `SECURITY.md` gives the same command.

## Consequences

- A holder ends a leaked key in one request, and so does whoever finds it.
- Anyone who holds a key can also end it against its owner's wishes. That
  person could already spend the key's limits, and its owner gets another key
  from `POST /api/keys`.
- A key's vouches stay with its id. After a replace, the holder asks the
  vouchers again.
- A revoked owner key stops its box's vouches from counting, as a disabled one
  does (`docs/architecture/8-peer-vouching.md`), until the operator runs
  `rotate-owner-key`.
- Whoever holds a key learns, from `key revoked`, that it was revoked. A key is
  20 random bytes, so the answer tells nothing about which other keys exist.
- An `enable-key` command (#239) would turn a revoked key back on unless it
  checks `revoked_at`. This record asks that it refuse a revoked key, since its
  holder said it leaked; whichever of the two changes lands second adds that
  check.
- GitHub secret scanning and push protection are repository settings, and stay
  with Sev.

## Options turned down

- Revoke by key id or label. The label is public in the ledger, so anyone
  could end anyone's key.
- Carry the vouches, note or id over to the new key on replace. Whoever found
  a key would get a vouched key and lock its owner out.
- Answer `key revoked` for a key the operator disabled too. It would tell the
  holder of a moderated key why, which the operator decides.
- Answer 200 to a made-up key on revoke. A finder would be told a key was
  ended when nothing was.
- Replace without the key limits. Revoke and replace in a loop would mint keys
  without bound.
- A replace button in the messenger. A permanent key pasted there would be
  replaced by one the page never shows; a new session from the quick-start
  card does the same for a session key.
