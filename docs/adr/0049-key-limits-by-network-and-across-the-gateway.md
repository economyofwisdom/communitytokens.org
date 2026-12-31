# 0049. New keys are limited by network and across the gateway

## Status

Proposed

## Context

`POST /api/keys` admitted 5 consumer keys an hour from one client address
(`key_rate`, admin `key-rate N`) and had no other count. Issue #242 measured
it at commit `60cc164`: the 254 host addresses of one /24 minted 1,270 keys
with the clock held, two IPv6 addresses in one /64 counted apart, and 3,000
/24 and 300 /64 networks minted 3,300 keys. Issuance had no ceiling across
addresses, and the admin had `pause-keys`, for every request, and `key-rate`,
for one address.

Each key keeps its address for one hour, the window the limit counts over,
and the store blanks it after (`docs/architecture/6-security-privacy-and-limits.md`).
Issues #13 and #23 ask whether a client address is kept at all and whether it
is personal information. A design that links keys past the hour waits for
them.

## Decision

- A new key is held to three counts of the consumer keys made in the past
  hour, owner keys aside: from its address (`key_rate`, 5), from its network
  (`key_subnet_rate`, 20) and from anywhere (`key_ceiling`, 500).
- The network is the address's /24 for IPv4, an IPv4 address written as IPv6
  included, and its /64 for IPv6. A new column, `keys.net`, holds it, added to
  `schema` and `addedColumns`; the indexes `keys_net (net, created_at)` and
  `keys_created (created_at)` serve the counts.
- ADR 0102 counts an IPv6 address by its /64 in every limit per address, and
  `keys.ip` holds that /64. For IPv6 the address and the network are then the
  same count, and since the limit by network is never the lower of the two,
  `key_rate` decides there.
- `keys.net` lives as long as `keys.ip`: the store blanks both at the first key
  issue or database open past the hour. Keys stay unlinked past the hour, so
  #13 and #23 stay open.
- The three counts and the insert are one statement, so two requests cannot
  both pass a count.
- The limit by network is never below the limit by address, so `key-rate N`
  alone still opens a venue whose people share one address
  (`docs/operations.md`).
- `ct-gateway admin key-subnet-rate N` and `key-ceiling N` write the settings,
  a whole number of 1 or more. They follow ADR 0009: the next key request reads
  them, with no restart.
- A refused key gets 429 with `Retry-After` and `retry_at`, and its message
  names the most specific limit that refused it:
  `key limit reached: 20 keys an hour from one /24 network`, and
  `key limit reached: 500 new keys an hour across the gateway`. The address
  limit's message stays as it was.

## Consequences

- One IPv4 /24 mints 20 keys an hour by default, one IPv6 /64 mints 5, and the
  whole gateway 500, however many addresses a flood spreads over.
- A crowd larger than 500 an hour, or many addresses in one network, needs the
  steward to raise a setting first. When the ceiling is spent, every new
  visitor waits for the oldest key of the hour to leave the count.
- The store keeps one more private value per key for the hour it already kept
  the address.
- Each key request reads two more settings and runs two more counts, each on
  an index.

## Options turned down

- Count the network from `keys.ip` in SQL. SQLite has no address functions,
  and the canonical IPv6 text form compresses zeros, so a text prefix does not
  name a /64.
- Keep a hashed address or a prefix past the hour. It links keys across hours,
  which waits for #13 and #23.
- A `serve` flag for each figure. A change would restart the gateway, which
  drops the boxes' tunnels (ADR 0009).
- Let the network limit sit below the address limit. A venue behind one
  address would need two commands, and the steps in `docs/operations.md` and
  `docs/demo/script.md` would stop at 20.
