# Gateway trust model: proposed design

17 December 2026, revised the same day after two rounds of checks. A proposal for review. The decision is in ADR 0028. It gathers the contributors' threads of 17 December (recorded in issue #245), issues #2, #17, #20, #21, #22, #102, #117, #144 and #173, pull request #232, and published work from other networks and standards bodies, listed under Sources. File and line references are at commit `60cc164`, the head of main on 17 December 2026.

## The main point

Today the gateway reads every call it relays. This design adds a sealed call beside today's path. A sealed call carries its text encrypted to the box's key. The gateway keeps doing its work on the parameters that stay in the clear, so every function a caller has today keeps working. A call type is offered sealed once each of its functions has a named home and a passing parity test.

Where a published standard or a shipped system already covers a part, the design copies it and says which one. The parts that stay the design's own are named as such.

Sev's part: 30 decisions are listed under "Decisions for Sev". Six shape the rest: 1, 3, 7, 13, 21 and 24.

## Scope

A contributor asked on 17 December what the project is for, now that requests reach past shared inference. This design answers for one part.

- **Covered:** a consumer calling a producer's model through the gateway: chat and media calls, on a box's own host and on the shared address, from one client or from a session that talks to several boxes.
- **Compatible, with their own records:** planner nodes (the Task Creation Nodes of pull request #232) and tool nodes (ADR 0017, ADR 0019 and the execution-node records on main). They use the keys and the pinning decided here. "Planner nodes and delegated trust" below says how.
- **Outside:** running a caller's own code or workload on a volunteer's computer. That turns the threat around: the producer needs protection from the caller. BOINC and Charity Engine set entry conditions for it (a sandbox, limits the client enforces, egress through an allowlist, vetted submitters), and it needs its own requirements and record.

Three things this design does not attempt, with the reason:

- **Hiding the text from the producer.** Each shipped service the checks found that keeps a node's owner from reading a prompt runs the model inside attested hardware: Apple Private Cloud Compute, OpenPCC, Tinfoil and Telegram's Cocoon among them. A volunteer's own computer has none. BOINC, Petals and AI Horde each state the same limit in their own words.
- **Hiding who called from the gateway.** Limits, the ledger and vouching need the caller's key. One-time tokens (Privacy Pass, RFC 9576 to 9578) are the shipped way to keep limits and hide the caller, and they could be a later opt-in path.
- **Proof of a token count.** The checks found no shipped method that proves a count without reading the text, running the call again or trusted hardware.

## Terms

- **Sealed call:** a call whose text the caller's client encrypts to a box's key.
- **Identity key:** a box's long-lived signing key. The gateway records its public half in the box's row. A consumer's client pins it: the client stores the fingerprint and refuses another.
- **Sealing key:** a short-lived encryption key the identity key signs.
- **Share string:** the line `ct-agent key show` prints, with the box name, the gateway, the fingerprint and a checksum, for the producer to pass on.
- **Local client:** `ct-agent local`, from a signed release, running on the consumer's computer.
- **Plan:** the gateway's answer to `POST /v1/seal/plan`: the boxes a call could go to, each with its current sealing certificate.
- **Wrap:** the call's content key, encrypted for one box.
- **Intent:** the caller's own copy of the cleartext parameters, inside the seal.
- **Key record:** the public, append-only log of key changes. A **checkpoint** is the log's signed head. A **witness** is an outside party that signs a checkpoint after it has checked that the log only grew. A split record is one the gateway shows differently to different readers.
- **Parity test:** a test that runs an existing test's scenario as a sealed call and expects what that test expects.
- **Card:** what a box reports about itself: hardware, engine and models. **Hello:** the frame an agent sends when it connects; it carries the card.
- **Owner key:** the `ctk_` key shown once at Confirm, which proves who owns the box. **Confirm:** the last step of enrollment, where the producer types the terminal's code into the browser that started it.
- **Box host:** `<box>.communitytokens.org`, one box's own address. **Shared address:** the unified router's `/v1` (ADR 0016), where the gateway picks the box. Model `auto` lets it pick the model as well.
- **Candidate:** a box the gateway could send a call to.
- **Envelope:** the wire form of a sealed call: the `ct_sealed` object and the sealed answer fields. The envelope record is the follow-up ADR that settles it.
- **Think-off:** the fields the gateway merges to turn a model's thinking off, `{"think":false}` on Ollama.
- **Browser node:** a browser tab that serves a small model through the gateway (ADR 0016).
- **Meter:** the gateway code that reads counts and the first-token time from an answer. **Canary:** a marker string a test sends as a prompt and then searches for.
- **Planner node:** a box that reads a workload, splits it into subtasks and sends them to other boxes (pull request #232 calls it a Task Creation Node).
- **In shadow:** measured and stored, and used for no figure, rank or route.
- **Spelling guard:** the gateway's refusal of a key it shapes when the key is spelled in another letter case (`ShapeRequest`).
- **Steward:** the person who runs the gateway's admin commands.
- **Padme:** a published padding rule that adds at most about 12% to a length.
- **Stages:** 0, say what is true; 1, signed releases; 2, box keys; 3a, sealed chat to a named box; 3b, sealed chat on the shared address; 4, sealed media, rooms and the local messenger.

## The rule this design answers to

Sev, 17 December 2026: "making sure that we're still maintaining functionality. We can't trade off functionality for this."

Read strictly, that gives four rules:

1. Today's path stays as it is for every caller, client and agent. Two narrow exceptions are stated. From stage 3a, a body on today's path that holds a top-level key `ct_sealed` or `ct_flags` in any letter case no longer reaches the engine as it does today: the exact spelling is read as a sealed call, so `ct_sealed` beside `messages` is refused and `ct_flags` with no `ct_sealed` is refused, and any other spelling is refused. From stage 0, an address that tries many wrong room codes is slowed, if Sev rules for decision 25.
2. Sealing is added beside it and chosen per call.
3. Inside the sealed path each function has a home: the gateway on cleartext parameters, the agent, or the consumer's client.
4. A call type with a function that has no home yet stays on today's path, and the site says so. The messenger stays on today's path through stage 3, and the dashboard's Try it and tool calls through `/mcp` stay on it.

Sev, later on 17 December 2026, on the open questions: "look it up online. Let's not make something up." Each open question below therefore names the published answer it takes, or says that the checks found none.

## What the gateway reads today

- Caddy ends TLS on the gateway host and proxies plain HTTP to `127.0.0.1:8080` (`deploy/Caddyfile:38-42`, `:50-57`). Root on that host can read each prompt and answer in transit.
- `ShapeRequest` parses each chat body and writes it again with sorted keys. It carries `messages` as raw bytes and leaves them undecoded (`internal/gateway/proxy.go:922-925`, `:1001`).
- The gateway decodes call text in five places on the call path: the speech `input` string, to count its characters (`internal/gateway/media_meter.go:187-202`); each answer delta, to time the first token (`proxy.go:683-692`, `:750-756`); a buffered transcription answer's `text`, to tell a transcript from an error (`proxy.go:799-806`); a buffered image answer's `b64_json` and `url` strings, to count the images delivered (`media_meter.go:167-185`); and the whole browser-node path, where it builds the OpenAI answer itself (`internal/gateway/browser_node.go:690-909`). It holds a non-streamed answer of up to 1 MiB in memory to read `usage`. Every other read on the chat path is of structure, parameters or counts.
- On main since 17 December, the gateway also reads the arguments of each plugin tool call through `/mcp`: it checks them against the tool's schema and its rule checks before it forwards them to a tool node (`internal/gateway/toolchain.go:48-49`, `:264-270`; the rules are in `internal/gateway/toolrules.go:23-52`). It relays each result back as text (`toolchain.go:382-405`).
- The unified router writes into each answer: it adds the `communitytokens` object (`internal/gateway/unified.go:990-1092`).
- Failover sends the full request body to another box, and only before the consumer's first byte (`unified.go:722-749`, `:768-787`).
- The gateway tells the agent nothing about the caller. The frame it sends for a call carries a type, a request id the hub assigns, the method, the path, the body and a `Content-Type` header (`proxy.go:391-441`, `hub.go:684`). For a transcription that header is the caller's own value, and its multipart boundary can show which client library made the upload (`proxy.go:420-427`). One test checks that a chat frame holds no `Authorization` header (`internal/gateway/proxy_test.go:252`). A test of the whole header set is missing today.
- The gateway, the router and the agent keep no conversation between calls. Each chat call holds the whole conversation, and the router rotates the order of equally loaded boxes on every call to the shared address that has two or more candidates (`proxy.go:85`, `unified.go:583-628`).
- The `usage` and `events` tables hold counts, timings, model names and ids (`internal/store/store.go:43-48`, `:1305-1308`). Showcase HTML is stored by design (`store.go:69-83`). Rooms hold messages in memory. A room can be read until 45 minutes after its last post, and it leaves memory when the next room is created or its code is read. A room code is one of 16 words and a number, and reading a room by its code needs no key (`internal/gateway/rooms.go:16-33`, `:76-80`, `:222-247`, `:341-364`).
- A box has a bearer token and no key pair. `setCard` replaces the stored card whole on each opening hello, so a key placed in the card would be replaceable by anyone holding the box token (`internal/gateway/hub.go:292-317`).
- `install.sh` checks the agent against a `SHA256SUMS` served by the same host (`deploy/install.sh:86-107`). The gates design specifies a signature made off the host (`docs/design/2026-12-10-gates-design.json`, gate "Laptop reproduces and SSH-signs each release; install.sh verifies"). It is unbuilt.
- The key notice names the producer as a reader and, for tool calls, the Execution Node's operator. It leaves the gateway out (`web/index.html:317`).
- A reported token count is bounded only at 10,000,000. The count of calls that ranks a box leaves out the box owner's own keys and counts every other key (`store.go:1712-1720`), so a producer who takes a second key can add that key's daily limit of calls, 2,000 by default (`proxy.go:36`), to their own box.

## Who trusts whom

| Stage | A consumer trusts | A producer trusts |
|---|---|---|
| Today | The producer, who reads the text. The gateway host, which reads the text in transit. The pages and the agent binary the gateway serves. | The gateway for caller checks, slots and the answer cap. The gateway host for the agent binary and its hash. |
| 0. Say what is true | The same parties, now named in the notice. A test checks that the gateway writes no call text to disk or logs. | The same, plus the agent's own ceiling on answer length. |
| 1. Signed releases | The same for calls. | The maintainer's signing key, for a producer whose `install.sh` came from the GitHub release. A producer who pipes `install.sh` from the gateway host still trusts the host for the installer and the signer line inside it. |
| 2. Box keys | The same for calls. A box name maps to a key that the producer and outside readers can check. Consumers pin it from stage 3. | Its own key file. The key record shows a swap. |
| 3a and 3b. Sealed chat to a box pinned from a share string and called by name | The producer of that box, and the local client. The gateway host sees parameters, counts, lengths, timing and ciphertext. | The gateway for caller identity, slots, queue and the cap value. |
| 3a, to a named box pinned at first use; 3b, on the shared address | As above, plus the gateway: it picks the boxes on the shared address, and it served the key at first contact. Every box a turn is sealed to and sent to reads the conversation so far. | The same. |

The producer's computer reads every prompt at every stage. Issue #17 states that limit and this design keeps it in the notice.

In a sealed call the gateway knows who called and holds ciphertext, and the box reads the text and is told nothing about the caller. Oblivious HTTP (RFC 9458) names these two seats and says they must be different parties. Here the split holds between the gateway and a box someone else runs. A third-party relay in front of the gateway is the known way to hide the caller's address from the operator, and the project has no second operator.

## Adversaries

| Adversary | Today | After stage 3, with the local client |
|---|---|---|
| Reader of the host's disk, backups or journal | Finds counts, timings, model names, key ids and hashes, the address each key was requested from (`keys.ip`), box cards and showcase HTML. On main it also finds plugin manifests, Execution Node names and token hashes, a row for each tool call (tool, node, key id, time and status) and refusal counts for each key (`store.go:97-116`). The absence of call text rests on reading the code. | A gate scans the database file, its write-ahead log, a backup copy and the gateway's log for a canary. |
| Root on the host, or a memory dump | Reads each prompt and answer. Can swap the agent binary and its checksum together. | Sees ciphertext and parameters for sealed calls. A swapped agent fails the off-host signature when the installer came from the GitHub release. An installer piped from the host can be swapped with it. |
| Operator who changes the gateway or its database | Reads and changes everything. | Reads a sealed call in four ways. It serves a false key to a consumer who meets a box for the first time. It names a box it runs as a candidate on the shared address or under `auto`. It mints an owner key and binds a new box key, which stops pinned clients and passes first-time ones. It signs a changed client or agent, since one person holds the gateway and the release key. A consumer who pins a box from a share string and calls that box by name is outside the first three. The fourth stays open while one person signs the releases: a signature check passes on a build that person changed, and a consumer cannot check the build a box runs. Rebuilding the release, or a matching rebuild someone else published, shows a changed client (unsolved item 6). The operator can still refuse or delay service. It can also replace a caller's sealed content with its own: the box runs it, the row lands on the caller, and the caller's client fails to open the answer and says so. The caller's text stays closed. |
| Operator under a legal order | Can be made to capture text in transit. | Holds no key that can decrypt a sealed call to a box someone else runs, which is the test issue #2 sets. An order could still reach text through any of the four ways in the row above, or through a changed page. A signed build is checkable by rebuilding the release, a replaced box key stops pinned clients, and a box the operator runs is avoided by calling a pinned box by name. |
| Holder of a copied box token | Replaces the whole card and takes the box's calls. | Takes today's calls as before. Holds no identity key, so it publishes no sealing key. |
| Holder of a copied `~/.communitytokens` | Takes the box's calls. | Holds the token and the identity key when both are kept in files, so it signs sealing keys and opens sealed calls from then on, until the owner replaces the key. Calls sealed before the copy stay closed, apart from those under a sealing key still in the box's memory. It cannot rotate the key without the owner key. |
| Modified agent | Reads the text. Reports any token count up to 10,000,000. | The same. Text is the producer's to read by design. |
| Dishonest producer | Adds calls to their own box with a second key, up to that key's daily limit. Reports token counts the gateway cannot check. | The same through stage 4. "Counts" below names what ships in shadow at stage 0 and what waits for a ruling. |
| Producer who wants to know who is asking | Learns nothing from the gateway: the frame carries no key, address or user agent. A transcription frame carries the caller's `Content-Type` value. | The same, pinned by a test from stage 0. The gateway sends each box only its own wrap, so a box does not learn which other boxes a call was sealed to. A tunnel between consumer and box (approach C under Approaches) would give this up. |
| Dishonest consumer | Bounded by the gateway's shaping. | The same. A lie in the cleartext parameters is refused by the agent after opening. |

Bill C-22, the Lawful Access Act, 2026, received Royal Assent on 16 December 2026 (https://www.parl.ca/legisinfo/en/bill/45-1/c-22, read 17 December 2026). Whether and how it reaches a relay operator is a question for counsel, and this design takes no legal position. It is listed because the thread raised it.

## Approaches

Five were weighed.

**A. An opaque envelope with a cleartext control header.** The whole body is sealed. Published forms exist: Oblivious HTTP (RFC 9458), its chunked draft, and Tinfoil's EHBP all seal the whole body. The gateway would act on a header beside it, and shaping, token counts, first-token marking and attribution would move to the agent or the client. It hides the most. It also moves the most: nine function groups change homes, the ledger's token counts become the agent's report, and each moved function needs a second implementation or a shared package.

**B. Sealed fields inside today's shape.** The body stays an ordinary JSON object. The parameters the gateway works on stay in the clear, and the text moves into one sealed field. Most gateway functions run on the same keys they read today, with the tests they have today. The gateway sees `model`, the nine keys `ShapeRequest` shapes and the `usage` object, which it needs for limits and the ledger in any design. Venice and NEAR AI Cloud (in its version 3) ship sealed fields inside an OpenAI-shaped body, both with attested hardware at the worker. NEAR's version 4 wraps the whole request in one envelope, and its specification says replay prevention and authentication of the other request fields arrive with version 4. The intent object, the replay memory and the bound `info` in this design cover both.

**C. A tunnel between consumer and box**, which issue #2 names as the default. Issue #19 chooses the transport; WireGuard, Noise and the Headscale direction ADR 0002 keeps for production are the options. It takes the gateway out of the call. Limits, the queue and the ledger then need new homes (issues #20, #21, #22), UDP is closed on the host today, and the box would see the caller's address. It is the later step. The identity key from this design signs the box's transport key there, and the pin, the share string and the key record carry over. Headscale has no Tailnet Lock (its issue 1307, open since April 2023), so that step takes its protection against the control server from the identity key and the witnessed record.

**D. A statement alone.** Say what each party can read and prove the gateway stores no text. It is cheap and honest, and it leaves the host able to read. It is stage 0 here.

**E. The gateway inside an attested enclave.** It would shut out root on the host for every call type. It fails the test issue #2 sets, since the enclave holds a key. It adds trust in a cloud vendor, and TLS and storage would have to move inside. It is untested. It stays a possible complement for the call types that cannot be sealed.

**Chosen: B, with D as stage 0 and the key model built so that C can use it.** B is the approach under which the parity table has the fewest moves, and that is the test Sev set. The checks found no published standard for sealing some fields of a JSON body while a relay keeps, lowers and adds cleartext parameters, so the envelope's shape is the design's own.

## What is copied, and from where

| Part | Copied from | Status of the source | What stays the design's own |
|---|---|---|---|
| Suite names | The IANA HPKE registry: KEM `0x0010`, KDF `0x0001`, AEAD `0x0002` for suite 1; KEM `0x0050` for suite 2 | Registry; it lists `0x0050` with `draft-ietf-hpke-pq-04` as its reference, and the current revision is 05, a working group draft | Suite 2 is versioned and gets its own test vectors, since the draft holds none for this triple |
| The sealing key's published form | The key configuration of RFC 9458 section 3: key id, KEM id, public key, KDF and AEAD ids | RFC | The identity key's signature around it, and a key id longer than 8 bits |
| The answer key | RFC 9458 section 4.4: export a secret from the wrap's HPKE context, draw a random response nonce, and derive key and nonce with HKDF | RFC; the HPKE revision `draft-ietf-hpke-hpke-06`, in the RFC Editor queue, requires the fresh value | The label string, as RFC 9458 section 4.6 allows |
| Sealing a stream piece by piece, and the end mark | `draft-ietf-ohai-chunked-ohttp-08`: a counter folded into the nonce, and a last piece sealed with the extra data `final` | RFC Editor queue; shipped by Apple | The JSON fields that carry the pieces |
| One content key wrapped for each candidate | Apple Private Cloud Compute's request flow; the recipient list and `info` layout of `draft-ietf-jose-hpke-encrypt-22` | Shipped; RFC Editor queue | The envelope record chooses between a closed JWE profile and the design's own object with the same field meanings |
| A plan call that returns boxes with keys, and a local proxy that seals | Chutes | Shipped | Sealing to several boxes so the gateway can fail over |
| Replay memory | RFC 9458 section 6.5.1: remember the encapsulated key of each request inside a time window, and check the time | RFC | The length of the window: the life of the receiving key |
| An authenticated abort mark, shared test vectors, no downgrade | NEAR AI's end-to-end encryption specification, version 4 | Shipped | |
| Padding | OpenAI's `stream_options.include_obfuscation`; Cloudflare's padding field; Apple's power-of-two buckets; Padme with NEAR's minimums | Shipped | The rule and its default are decision 21 |
| The key record | An RFC 6962 Merkle log with a C2SP checkpoint as its head, signed as a C2SP signed note | RFC and tagged C2SP specifications; Go's checksum database runs on them | The entry format |
| Outside readers of the key record | The C2SP witness protocol and the public witness network; Sigsum as the fallback | Tagged specification; the network calls itself experimental and has no production list yet | Who submits checkpoints, since the gateway makes no outbound call |
| How a client uses the record | The `go` command's checksum database client: log key in the binary, stored checkpoint, consistency check, loud stop | Shipped | A read of every later entry, to show an entry is the newest for its box |
| A key change counts only when signed by a key the server never held | Tailscale Tailnet Lock, Keybase sigchains, OpenSSH host certificate authorities | Shipped | Decision 20 |
| Share string with a checksum and grouping | Tor onion addresses, Syncthing device IDs | Shipped | The `ctbox1` layout |
| Release signature made off the server | BOINC code signing; OpenBSD signify | Shipped | The gates design specifies it for this project and is unbuilt |
| A second signer for releases; a public log of release signatures; a home for rebuild results | GitHub artifact attestations; Sigsum as the age project uses it; Bitcoin Core's `guix.sigs` | Shipped | |
| A bound on each reported count; a measured figure beside the reported one; probes with an earned streak | BOINC CreditNew and adaptive replication; AI Horde's measured estimate; GarageAI's recount | Shipped | The numbers, which need measuring here |
| A public statement of who reads what; a map from each claim to its file | GarageAI; AI Horde's "what a caller can rely on" lists | Shipped | |
| The node decides what leaves its address | Tor exit policy | Shipped | For tool nodes, in their own record |
| A role claim a client can check against a key | The JWS signatures an A2A 1.0.0 Agent Card may carry | Published specification | The statement's fields; for planner nodes, in their own record |
| A narrowed key for a helper | LiteLLM virtual keys, OpenRouter key limits; macaroons for narrowing offline, as a new key kind minted from a gateway secret kept out of the database | Shipped | For planner nodes, in their own record |

The design's own, with no published source behind them: the intent object and the agent's check against it; the two flags; one certificate for all suites and its 24 hour, 25 hour and one hour figures; the labels and the signature form; the fingerprint's form; the fields of `info`; the two-hour bound on `ts`; the acceptance rule for shaped keys; the two kinds of refusal, their codes and the cooldown; the seal width switch; the contents of `ct_end`; sealed error bodies and their 4 KiB cut; the pin file; the freshness rule; the agent's check of its own entry; `moved` and `repaired` entries; the client's switches, per-box address and local log; reconnect jitter; the release key's successor rule; the installer's switch; client-side cache affinity; a child key that counts against its parent; and the fields of the role statement. Each figure among them is a first proposal for its follow-up record.

## The design

The sealed call and the wire changes below are a sketch, to show the parity table is reachable. Names and fields are settled in the envelope record when stage 3 starts. The fingerprint, the share string and the gateway origin's form ship in stage 2, so the key record's ADR settles those.

### Keys

1. **Release key.** The gates design's SSH Ed25519 key, held on Sev's laptop and absent from the host. It signs `SHA256SUMS`. The gates design allows a hardware key in its place (`ssh-keygen -t ed25519-sk`).
2. **Box identity key.** A signing key made by `ct-agent` on the producer's computer. It is stored in its own 0600 file under `~/.communitytokens`, or read from a descriptor in the manner of ADR 0021. The private half leaves the computer in no request. It is used for signing alone. Decision 3 settles its type.
3. **Sealing keys.** One HPKE key pair for each suite, made by the agent at each start and every 24 hours and held in memory. The identity key signs one certificate that lists every current sealing key: gateway origin, box, validity, the agent's clock reading, and for each key its id, its registered suite ids and its public key. One certificate for all suites means the gateway cannot leave the stronger suite out of a plan unnoticed. A client, the gateway and the agent's own check refuse a certificate valid for more than 25 hours. The agent keeps a replaced key until its certificate ends, and certificates overlap by one hour, so a call sealed before a change still opens.
4. **Per-call keys.** The client makes one content key per call, and a new one whenever it seals a call again.

Every message the identity key signs starts with its own fixed label and holds the signer's fingerprint, and a test checks that each kind fails to verify as every other kind. Signatures travel as 64 bytes, `r` then `s` with the low `s`, which a browser verifies without a parser. A certificate travels as one base64 string holding the exact bytes that were signed.

**The fingerprint** is the SHA-256 of the key's SubjectPublicKeyInfo encoding, which names the algorithm inside the hashed bytes. Go's `x509.MarshalPKIXPublicKey` and WebCrypto's `spki` export both produce it. **The gateway origin** is written as RFC 6454 computes and serializes an origin: scheme and host in lower case (section 4), then scheme, `://`, host, and the port only when it differs from the scheme's default (section 6.2), which leaves no trailing slash. A call to a box host uses the gateway's origin.

Copying the identity key file later opens no call sealed before the copy, except under a sealing key the box still holds. A sealing key can also sit in swap, a core dump or a hibernation image; the envelope record says whether the agent locks that memory. With the box token it opens later ones, until the key is replaced.

The standard library at go 1.27.5 ships `crypto/hpke`, so sealing adds no module. A program written for this review ran the sealing certificate, the wraps and the answer keys on that toolchain for both suites, in the earlier draft's form, and a script using only WebCrypto exchanged sealed bytes with it in both directions under Node. Still to run: a browser, one certificate for both suites, the signing labels, the 25 hour cap, a rotation entry, the possession proof at redeem and the key record. Two suites:

- Suite 1: DHKEM(P-256, HKDF-SHA256), HKDF-SHA256, AES-256-GCM. Mandatory. A browser can build it from WebCrypto with a maintained library such as `panva/hpke`. One wrap adds 230 bytes to the body.
- Suite 2: the hybrid of ML-KEM-768 and P-256 (`hpke.MLKEM768P256()`) with HKDF-SHA256 and AES-256-GCM, between Go ends. The client uses it whenever every box in the call offers it and says so when a call mixes suites. A call resists a later quantum reader only when every wrap is suite 2. One wrap adds 1,682 bytes.

A software identity key is accepted for sealing. It is refused as proof for owner key rotation or any other owner-level act, which keeps Sev's ruling of 13 December in issue #117.

### Where the key is recorded

- **New box.** The redeem body gains the public key and a signature proving possession. `ConfirmEnrollment` copies it into a new `boxes` column in the transaction that creates the box (`store.go:721-799`), outside `card_json`, so a hello cannot replace it. The terminal prints the fingerprint beside the confirmation code and the page shows it beside the machine facts. An agent that sends no key still enrolls, and its box takes today's calls.
- **Enrolled box.** `ct-agent key bind`, authorized by the owner key read from standard input, with no re-enrollment. Decision 5 asks whether a one-time code from `ct-gateway admin` authorizes it too, for a producer who lost the owner key.
- **Rotation.** `ct-agent key rotate`: the current key signs its successor, and the gateway accepts the change only with the owner key. A pinned client follows a rotation entry that carries the old key's signature. BOINC's client has taken a new code-signing key on the same rule for years. A lost or copied key is replaced with `key bind` under the same authorization as a first bind, and a pinned client stops at a replacement until it pins again. Decision 20 asks whether a recovery key the gateway never holds may sign a replacement so that pinned clients follow it.
- **Re-enrollment** keeps the recorded key unless the owner key authorized the start. A box token alone never replaces it. Today both proofs of possession leave the same value, the owner key id, in `enrollments.proof` (`internal/gateway/enroll.go:348-359`), and `ConfirmEnrollment` reads that value alone (`internal/store/store.go:730-731`, `:777`). Stage 2 adds a column that records which secret proved a re-enrollment. When the box token proved it and the redeem body carries a different key, Confirm keeps the recorded key and the page says so.
- **A gateway that moves** to a new origin appends a `moved` entry signed by each box's key. A client pins the fingerprint and treats the origin as the place to find the box. BOINC tied a project's identity to its address and lost volunteers at a move.

### A sealed chat call

```
POST /v1/chat/completions
{"model":"qwen3:8b","max_tokens":512,"stream":true,
 "ct_flags":{"tools":false,"images":false},
 "ct_sealed":{"v":1,"gw":"https://communitytokens.org","ts":1797500000,
   "ct":"..",
   "to":[{"box":"amber","kid":"..","enc":"..","wrap":".."},
         {"box":"birch","kid":"..","enc":"..","wrap":".."}]}}
```

- `gw` is the gateway origin, `ts` the client's time in seconds, `kid` the sealing key's id and `enc` the HPKE encapsulated key.
- The client asks `POST /v1/seal/plan` for the candidate boxes and their certificates, checks each certificate against its pin, and builds `to`. The plan request carries the model, the path, the two flags and any box list. A client may use one plan for a conversation for up to 60 seconds. When no box named in `to` is online with a current key, the gateway answers with one status that the local client reads as: ask for a new plan and send once more.
- The plan adds one round trip before the first sealed call of a conversation, and the seal adds little. Measured on 18 December 2026 from one client: a request to the gateway's `GET /api/boxes`, standing in for the plan, took a median of 74 ms on an open connection over 19 requests, and 343 ms on a new TLS connection. The latest 500 successful calls on the public ledger took a median of 2.5 s. With Go 1.27.5's `crypto/hpke` on one Apple silicon computer, sealing a 32 KiB body took a median of 0.03 ms for one box and 0.48 ms for 16 boxes with suite 1, and 0.05 ms and 0.77 ms with suite 2. Opening one wrap and the body took 0.03 ms with suite 1 and 0.05 ms with suite 2.
- The cleartext holds `model` and the nine keys `ShapeRequest` reads or sets (`shapedKeys`, `proxy.go:903-904`): `max_tokens`, `max_completion_tokens`, `num_predict`, `options`, `n`, `stream`, `stream_options`, `think` and `reasoning_effort`. `ct` holds every other top-level key the caller sent, with `messages`, the four tool keys and vendor keys among them, and an `intent` object that repeats each cleartext key as the caller wrote it.
- `ct_flags.tools` is true exactly when one of `tools`, `tool_choice`, `functions` or `function_call` is present and non-null at the top level, which is what the gateway and the agent look for today. Tool turns inside the history do not set it.
- One content key seals `ct`. It is wrapped once for each box in `to` with `hpke.NewSender`. The `info` for each wrap is a fixed byte string built from decoded values, each with a length prefix: a label, the suite ids, the gateway origin, the method and path, the box, the fingerprint of its identity key, the key id, the time and the SHA-256 of `ct`. A candidate box that opened its wrap therefore cannot change the call for the others. JSON bytes are never hashed or signed, because the gateway re-encodes the body.
- `to` holds at most a fixed number of boxes (decision 22 proposes 16). The plan returns that many in load order. The gateway's bound on a sealed body is one constant derived from 1 MiB of plaintext, its base64 form, the largest growth the padding rule allows, that number of boxes and the largest wrap, checked at the three places a chat body's size is checked today (`proxy.go:327-331`, `unified.go:240-252` and `proxy.go:919`).
- The gateway shapes the cleartext keys as it does today and relays `ct` unread; in `ct_sealed` it reads the box names and key ids in `to`. It sends each box only that box's wrap. It adds `ct_sealed` and `ct_flags` to its spelling guard and refuses a body that holds `ct_sealed` together with `messages` or a tool key. A body that holds `ct_sealed` never reaches the browser-node path, and that includes the `X-CT-Node-Kind: any` fallback.
- On a box host the gateway does not rewrite `auto`, so the local client resolves `auto` from the pinned box's model list before it seals. The intent keeps `auto` and the cleartext names the model.

### What the agent checks

The agent acts on a cleartext value only after it has checked it against the seal.

- It opens its wrap. It refuses an encapsulated key it has seen under that sealing key, and it keeps that memory for the key's whole life. It refuses a `ts` outside the validity of the sealing key the call is wrapped for, and a `ts` more than two hours behind its own clock. Two hours is a first figure: a call that fails over across 16 boxes can wait longer than that under the hub's limits. The envelope record sets the time bound and the box count together.
- The cleartext may hold `model`, the nine shaped keys, `ct_flags` and `ct_sealed`, and the agent refuses any other key.
- **The shaped keys.** The agent runs the gateway's own shaping function, moved to a shared package, on the intent, with its ceiling of 32768 as the cap. It accepts a cleartext whose four limit keys (`max_tokens`, `max_completion_tokens`, `num_predict` and `options.num_predict`) are at or below that result and whose other shaped keys equal it. One function then defines both sides, so every body `ShapeRequest` passes today passes sealed while both sides run the same shaping rules. A change to `ShapeRequest` therefore ships in an agent release first, and the gateway applies it to sealed calls for a box once that box's hello reports an agent version that holds it. The agent accepts a limit key the gateway removed, as the gateway removes an over-cap `num_predict` today. When the intent sets neither `think` nor `reasoning_effort`, the cleartext may add this model's own think-off fields, which the agent knows from its card.
- **Model and flags.** A named model must match; `auto` accepts any model the box shares. A flag that understates the content is refused.
- The agent then reads `stream_options.include_obfuscation` and removes it together with `ct_sealed` and `ct_flags`, so a call that turns padding off still takes the think-off native path. It runs its existing tool policy and shared-model check on the merged body, and calls the engine by the path it would use today, the think-off native path included.

**Refusals.** Two kinds are kept apart, because they fail differently.

- A refusal that belongs to one box moves the call to the next candidate: a key id the box no longer holds, a time outside that box's key, an encapsulated key it has seen. The gateway holds each box's current certificate, so it skips a candidate whose key id is stale before it sends, with no slot taken and no ledger row. For the cases it cannot see, the agent answers with a header the router reads. A box that refuses this way several times inside a window takes the ordinary 30 second cooldown. RFC 9458 section 6.5 forbids an automatic retry unless a signal shows the request was left unprocessed. Failover that follows a failure with no such signal departs from that rule, as today's path does: each box gets its own wrap, so no key repeats, and two boxes may both run one call.
- A refusal that belongs to the call returns to the caller at once: the intent check fails the same way on every box, so the call visits one box and stops.
- The header carries one code from a closed list, so the gateway and the local client can tell the two kinds apart while the details stay sealed. Codes for one box, where the router moves on: `unknown_key`, `stale_ts`, `replay` and `version`. Codes for the call, which return to the caller: `bad_seal`, `intent_mismatch`, `flag_understated` and `too_large`. The gateway reads a code outside the list as a refusal of the call, so an unknown code sends the call to no further box. Issue #217 proposes a refusal contract for a box that declines a request: a machine-readable code, and a move to the next box with no cooldown. Its decline joins this list as a code for one box, so both paths share one vocabulary. The envelope record and #217's record fix the header's name and the list together.

On a box host the refusal carries the box's current certificate. The local client checks it against its pin, seals again and sends the call once more, so its caller sees one answer. That second send is a second rate-limit hit on a box host. Encrypted Client Hello recovers from a stale key the same way.

### The answer

- A stream keeps the OpenAI shape. In each choice `index` and `finish_reason` stay clear. `delta.ct` seals the chunk's `content`, `reasoning_content` and `reasoning`, and the agent writes it only when one of them is non-empty, which are the three fields the meter reads today (`proxy.go:752`). `delta.ctx` seals every other field of the choice that can hold text: the role, tool calls, a refusal, log probabilities and engine extras.
- The answer key follows RFC 9458 section 4.4 with the project's own label. The box exports a secret from its wrap's HPKE context, draws 32 random bytes as a response nonce, and derives a key and a base nonce with HKDF-SHA256 for every suite. The response nonce travels in the clear ahead of the first sealed string. A box that was tried and failed cannot open another box's answer. The replay memory already refuses a second run of one wrap; the fresh nonce is the standard's rule and a second guard.
- Sealed strings follow the chunked Oblivious HTTP draft: one counter for the whole answer, folded into the nonce, across `ct` and `ctx` and every choice. The envelope record fixes the order of sealed strings inside one event, or carries the counter beside each string.
- The cleartext `usage` rides on the engine's own usage event as today. Before `[DONE]` the agent writes one closing event with `choices: []` and a top-level `ct_end`, sealed with the extra data `final`. It holds the box name, the model the box ran, the key record checkpoint the agent last verified, and the `usage` object when the engine reported one. The client names the checkpoint it holds inside the seal of its request, and the agent sends the full signed checkpoint only when its own differs, and the checkpoint's hash otherwise. A client treats a stream with no `ct_end` as cut. When a stream fails after it was opened, the agent writes an abort mark sealed the same way.
- A non-streamed answer is one JSON object. `message.ct` seals each choice's `message` and log probabilities, a top-level `ct_end` carries what it carries on a stream, and `finish_reason` and `usage` stay clear.
- Each box named in `to` can open the request if the gateway sends it there, and a request holds the earlier turns.
- The agent seals engine error bodies, cut to 4 KiB of plaintext first, and every refusal it makes after opening the call, so the client can tell a box's refusal from the gateway's. The cut, with the pad the envelope record picks, keeps a sealed refusal inside the 8 KiB the router keeps of a failed attempt, and a test sends the largest one through.
- One file of test vectors for both suites covers the request wrap, each answer field, the end mark and the abort mark. The Go client, the agent and any browser client run it.

### Padding

The gateway sees the length and arrival time of every sealed piece. Published attacks rebuild parts of an answer from token lengths, and RFC 9180 says HPKE ciphertext shows plaintext length. OpenAI, Cloudflare and Apple each ship padding against them, and NEAR pads its sealed frames. The Whisper Leak paper reports that other providers declined to fix. Decision 21 proposes that stage 3 pads inside the seal by default: each sealed piece of an answer, and the sealed request. The caller turns it off with `stream_options.include_obfuscation: false` in the intent, the switch OpenAI's API already has. The envelope record picks the rule (Apple's power-of-two buckets, or Padme, the rule of the PURBs paper, with a minimum) after measuring it against the 8 MiB stream buffer and the 1 MiB line limit of the meter.

Padding blurs sizes. Timing still shows, and a 2025 paper infers topics from size and timing together, so the site sentence keeps saying so. A non-streamed sealed call is the form that shows neither per-token length nor per-token timing.

### How a consumer learns a box key

1. **A share string from the producer.** `ct-agent key show` prints `ctbox1:<box>@<origin>:<code>`, where the code is base32 of the fingerprint, a two-byte checksum and a version byte, 56 characters, shown in groups. Onion addresses and Syncthing device IDs carry a check the same way, so a mistyped string reads as a typing error and a true mismatch reads as an alarm. The checksum uses SHA-256, which a page can compute. The string is parsed against a grammar for the box, the origin and the code. The producer passes it on any channel and the client pins it. The gateway takes no part. For a call addressed to that box, this answers the thread's man-in-the-middle point.
2. **First use.** The client pins the key the gateway serves once it holds a proof that the key's entry is in the key record, and has read every entry after it to confirm it is the newest for that box. When the checkpoint carries the witness signatures the client's policy asks for, the pin is witnessed. When it lacks them, the client still pins, prints the pin as unwitnessed, and shows that label on each answer from that box. A later mismatch stops every call to that box's own host and names both fingerprints. On the shared address the client drops that box and calls the rest (decision 8). The client prints each first-use pin.
3. **A signed box list.** `ct-agent local --boxes-from <file>` takes a file of share strings signed by a key off the server and seals to those boxes alone. A BOINC account manager signs the project URLs it hands out the same way, with its own key. It adds a check on the operator only when someone outside the operator signs it.
4. **Vouches.** The vouch window shows a subject box's fingerprint, so the voucher can check it with the producer. A key change leaves vouches standing, as ADR 0013 has them. A vouch is a row the gateway keeps, so it adds no check on the operator. A vouch signed by the voucher's box key and written to the key record would, and it is listed under later work.

The client keeps its pins in one file and can export and import it, so a consumer who moves to a second computer keeps them.

Among the networks read, those whose names are keys (Tor, Syncthing, Mycelium) have no first-contact gap. A box name derived from its key is the shipped answer to that gap, and decision 30 lists it as a later option.

### The key record

A public, append-only log built as Go's checksum database is: an RFC 6962 Merkle tree whose head is a C2SP checkpoint, signed as a signed note with an Ed25519 log key. Its tiles are served on the C2SP tlog-tiles paths. A hash chain, which the first draft of this design had, cannot produce the proof that a log only grew, and that proof is what a witness checks.

- **Entries.** Each holds the box, the key and the act: recorded, rotated, replaced, released, moved or repaired. A rotation entry carries the old key's signature. The entry's hash covers the signed bytes and leaves the signature out, since a P-256 signature has a second valid form. Confirm, `key bind`, `key rotate`, an owner-key replacement, `release-name` and admin `rotate-owner-key` each append one. An entry written with an operator's one-time code is marked.
- **Readers.** The gateway makes no outbound call, so others carry the checkpoints. A scheduled workflow, or any agent, fetches the signed checkpoint with its proof and posts it to each witness; a witness accepts a checkpoint on the log's own signature. The workflow publishes each cosigned checkpoint as a static file outside the gateway, at a place the key record's ADR names, and a client or an agent fetches it there, so the gateway gains no write route. The witness policy names each witness, its key and algorithm, and how many must sign. Until the witness network has a production list, the key record's ADR says what policy a release carries, and a first-use pin under it is labelled unwitnessed. The public witness network lists named operators on its staging list today, calls itself experimental and has no production list. A person applies for the log by email. One contributor outside the project can also run a witness. Sigsum's public log is the fallback for publishing a daily checkpoint hash.
- **Clients.** The local client and each agent behave as the `go` command does: the log's key and the witness policy are compiled into the signed release, the latest verified checkpoint is stored, each new checkpoint must be consistent with the stored one, and a failure stops sealed calls with both checkpoints shown. An agent whose own entry fails the check says so on its terminal, keeps serving today's calls and stops sending its certificate. It checks at connect and on a timer.
- **Freshness.** The log publishes a checkpoint on a timer when idle, and a reader checks the time on the witnesses' signatures, so an old checkpoint cannot hide a new entry.
- **Each agent also puts the last checkpoint it verified inside its sealed answer,** as the full signed note when it differs from the one the client named. A consumer who holds one true box key gets a true checkpoint that way. Two conflicting checkpoints signed by the log key are proof of a split record that anyone can check. Three ML-DSA-44 witness signatures add about 10 KiB, which counts against the meter's limit for a non-streamed answer.
- **Breaks.** A client stops sealed calls at the first inconsistent checkpoint, as the `go` command stops. That rule is the design's own and is stricter than Apple's: Apple's device alerts the user only if a new log has not resolved the inconsistency within seven days. The design takes Apple's rule for a restart: a record that must restart is replaced with a public note, and the old one stays readable. Once a witness has signed a size, a database restored to a smaller size can never be signed again under the same name, so the workflow that submits checkpoints also keeps a copy of the entries off the host.
- **When witnesses are silent**, for example when the organization's Actions minutes run out, a client serves pinned boxes as before and labels a first-use pin as unwitnessed.

An operator can still deceive a consumer who meets a box for the first time and holds no share string: the false key must sit in the one witnessed log, where the box's own agent sees it at its next check. That makes it detectable, after the first sealed call.

### The consumer's client

`ct-agent local`, a consumer mode in the same signed binary (issue #20). It listens on a loopback address, serves ordinary `/v1`, and seals and opens. An OpenAI client uses it by changing its `base_url`.

- **It sends no sealable call in the clear on its own.** When the gateway lacks the `seal` capability, a box has no certificate, or the plan is empty, it answers its caller with an error that says why and sends the gateway nothing. After a sealing failure it never tries a weaker suite or the clear path. `--allow-clear` relays a sealable call on today's path and marks each such answer `X-CT-Sealed: no`.
- **Call types with no sealed form yet have their own switch.** `--relay-unsealed-types` passes images, speech, transcriptions and video through on today's path, marked the same way, and leaves chat sealed. A user who wants a mixed session through one address sets it and keeps the promise on chat. `GET /v1/models` carries no text and is always relayed.
- **It can name a box per call.** Beside the shared `/v1` it serves `/box/<name>/v1`, and it rewrites `api_base` in the box lists it relays, so a script, a quorum or a peer review that calls several boxes in one session works through it. `--boxes amber,birch` limits it to those pinned boxes, and `--avoid-boxes` leaves named boxes out while the gateway picks among the rest. AI Horde and Petals give callers both lists.
- **It can narrow the seal.** A dishonest gateway can deliver one call to every box in `to`, and each of them can open it. `--seal-width <n>` seals each call to at most n boxes of the plan, from 1 to 16. The switch is opt-in, and 16 stays the default (decision 22). A smaller width trades failover breadth for fewer boxes that can read the call.
- **It keeps the parts a caller sees.** It passes through the gateway's status, the `X-CT-Box`, `X-CT-Model` and `X-CT-Node-Kind` headers and the `communitytokens` object, and fills in the ones a box host leaves out. It refuses a plaintext body over 1 MiB with today's 413, and it runs the gateway's scan for `integrations` and `mcp_servers` before it seals, answering with the gateway's own 400 text.
- **It shows what happened.** It keeps a local log of each sealed call's box, fingerprint and checkpoint, prints the boxes a call was sealed to, and compares the text it opened with the `usage` in `ct_end`.
- **It can serve the messenger** from its own embedded copy in stage 4. The hosted pages cannot reach a loopback client: their content security policy allows calls to the site and its box hosts alone (`internal/gateway/api.go:304-305`; on a box host, `internal/gateway/messenger.go:24-25`). On the local page the Get a key link and a room's invite link use the gateway's origin, since a loopback link opens for nobody else. The local page shows for each answer whether it was sealed and whether its box was pinned from a share string or at first use. A quorum or peer review there draws its panel from pinned boxes when a list is set, and says when the gateway chose the panel. Browser tabs stay on today's path and are left out of a sealed panel.

Sealing done by a page the gateway serves protects against a reader of the host and gives no protection against an operator who changes the page. The page tests also forbid browser storage, so such a page has nowhere to keep a pin between loads. Decision 27 asks whether that mode ships at all.

### Releases and the running build

The gates design already publishes each release on GitHub, as a draft that `sign-release.sh` signs and then publishes, and it specifies `GET /api/version`. Stage 1 builds that plan: `deploy/sign-release.sh`, `deploy/allowed_signers`, `SHA256SUMS.sig`, and `install.sh` and `deploy.sh` verifying before use. Pull request #237 builds the tag workflow issue #227 asks for. Stage 1 adds, each from shipped practice:

- **A rule for old tools, so no install is lost.** Signature checking arrived in OpenSSH 8.1. One `install.sh` serves both paths, since the gates design has the gateway's copy match the release's. By default it warns and continues on the checksum when `ssh-keygen` is absent or older than 8.1, and it always stops on a bad signature. The README's checked sequence runs it with a switch that stops in that case too. Tests cover a missing, empty, malformed and wrong-signer signature; the one BOINC signing failure the checks found was a check that passed on an error (CVE-2009-0126).
- **The version inside the signed data,** printed by the installer, so a person can see that an old signed release was served. A fresh install holds no earlier state and still installs it; a signed expiry date, the Update Framework's answer, goes to the release-signing record.
- **A second signer.** GitHub artifact attestations are open to public repositories on every current plan, and the repository is public since ADR 0015. The tag workflow attests each binary, and `gh attestation verify` checks it. A bad build then needs a public commit, a public workflow run and the laptop key.
- **An install path that does not pipe a script from the host it checks:** download `install.sh` from the release at a named tag, check it against a hash printed in the README on GitHub, then run it. Composer documents the same sequence.
- **A public log of every release signature,** once the first signed release works: Sigsum, as the age project uses it, with a proof file attached to each release. A signature made in secret for one victim then has no valid proof.
- **A home for rebuild results:** a directory where anyone commits the `SHA256SUMS` they built and their signature, as Bitcoin Core's `guix.sigs` does.
- **A successor rule for the release key,** and a backup signer kept offline.

A check built into the binary would be run by the binary it checks, so the design leaves it out for a first install. If the agent ever updates itself, the running binary verifies the next one against keys compiled in, as Tailscale and Syncthing do.

`GET /api/version` returns the release's version string and the gateway's commit, as the gateway reports them. A reader who rebuilds the commit can match it to `/dl/SHA256SUMS`. A signed build shows who published it and gives no proof of what a host runs.

### Say what is true

- The key notice and the messenger notice name the gateway, rooms and showcases. `README.md:63` ("Prompts stay private (zero storage)") and the browser-node label at `web/browser-node.html:167` change to match. The room sentence says that anyone who has or guesses a room's code can read it.
- `TestNoTextAtRest` sends a canary through every path, a plugin tool call among them, then scans the database file, its write-ahead log, a backup copy and the captured gateway log. The backup copy is made as `deploy/remote.sh` makes it, with SQLite's online backup. Showcases are excluded by name. A control subtest posts the canary as a showcase and requires the scanner to find it. Caddy's logs stay with `scripts/test/test_caddy_logs.sh`.
- A test pins that the frame sent to an agent carries no key, key hash, address or user agent of the caller, and names the one header that passes through: the `Content-Type` of a transcription upload.
- `AUDIT.md` maps each claim to the file that enforces it and the test that guards it. A test fails when a named file or test is missing.
- The agent multiplies each reconnect delay by a random factor between 0.5 and 1, so a gateway restart does not bring every agent back in the same second and no wait grows.

## Conversation context across machines

The caller's client carries the conversation. Each chat call holds every earlier turn, and the gateway, the router and the agent keep none of it between calls. When the next turn lands on another box, that box receives the whole history in the request. The router rotates the order of equally loaded boxes on each call to the shared address, so a long conversation there ends up, whole, on several producers' computers.

Sealing keeps that model. The history sits inside `ct` and is sealed again each turn. The gateway stops being a reader, and the producers who can read are the same as today: every box a turn is sent to. On the laptop that ran the checks, sealing a turn took under two milliseconds. It adds about a third more bytes before padding.

- **To keep a conversation on one producer,** call a pinned box by name, through `--boxes` with one name or the client's per-box address.
- **To keep a box's prompt cache warm,** the client can send the next turn to the box named in the last answer and fall back to the shared address when that box is busy. That needs no gateway change.
- **Gateway-side affinity stays out of stage 3.** The schedulers that route on the prompt's prefix read the prompt. AI Horde weighed affinity in October 2026 and chose to wait until the saving is measured. If a later record adds it, the signal is an opaque key the caller picks, with the meaning of OpenAI's `prompt_cache_key`: a soft preference among the boxes in `to`. A hash of the prompt would let the operator test guesses.
- **A split request.** A client or a planner node that fans a job out seals each piece to the box that runs it. A merge written by a model at the gateway needs plaintext and stays out. Fanning out separately sealed items and returning them in order, which issue #169 asks of the gateway, needs no plaintext; it is left open for its own record. Shared task state lives with the caller or on a tool node, as the comments on issue #144 already hold.

Petals keeps a client-side copy of the inputs and replays it to a replacement server, and the current MCP specification removed sessions; both are this model.

## Planner nodes and delegated trust

Pull request #232 proposes that a planner node reads a workload, splits it, and sends subtasks through the gateway to other boxes. Its record says the gateway "avoids payload inspection". That is the aim this design builds: it becomes true for sealed calls at stage 3, and today the gateway parses each body. A reviewer of #232 asked how a consumer finds a planner they trust when the gateway inspects nothing. This design gives that question four parts, for #232's own record to take up.

- **Trusting a planner.** A planner is a box with an identity key. The consumer gets its share string from the operator, pins it, and calls it by name, sealed. The gateway relays text it cannot read.
- **The role claim.** The agent signs a short statement with the identity key: box, gateway origin, roles, limits, egress policy and validity. It travels in its own frame, outside the card, as the sealing certificate does. The client checks it against the pin. The A2A 1.0.0 specification lets an Agent Card carry JWS signatures, and the statement copies that signing. Its fields are the design's own. A signature shows which key makes the claim and shows nothing about behaviour: a planner still reads the whole workload.
- **Delegation.** The consumer pins the planner, and the planner picks the workers, so slices of the consumer's text reach boxes the consumer never chose. The shipped answer is a narrowed key: the consumer mints a child key with a box list, a token budget and an end time, and the planner calls workers with that key. LiteLLM and OpenRouter ship that form. The gateway checks all three on cleartext parameters. A child key counts against its parent's limits, or delegation becomes a way around them.
- **What each worker sees.** The planner holds the workload and each subtask carries only its slice, sealed to the one box that runs it. The published names are orchestrator-workers, from Anthropic's engineering guidance, and context minimization, from a 2025 paper on agent design patterns.

**Where a content check can live.** Issue #173 places a safety check "at the Gateway / Execution Node boundary", and on main the gateway checks each tool call's arguments. A gateway cannot check arguments it cannot read. Under the parity rule a tool call therefore stays on today's path until a check on the tool node, after opening, has a passing parity test. Tor is the model: the node that touches the outside world publishes and enforces its own exit policy, and Tor tells volunteers not to run exits from home. A sealed path also needs a way to act on abuse without reading: a per-call commitment that travels in the clear beside `ct`, with its opening inside the seal, which the gateway signs as it relays and a producer can open for the steward. The key notice says so before it ships. Messaging services ship that under the name message franking. It belongs with receipts (#21).

## Counts

Volunteer computing's main lesson is to give credit only for work that was checked. BOINC does it with two hosts running the same job. That does not fit a call where the consumer wants one answer once, and BOINC's own road map of November 2026 de-emphasizes replication, and its newest framework, BUDA, leaves it unused. What fits, from the networks read:

- **A bound on each report, in shadow, at stage 0.** The gateway sets `max_tokens` on every chat call and sets `n` to 1 when a body holds one (`proxy.go:959`, `:974`). It compares each reported completion count with that limit and counts the reports above it. The ledger is unchanged. BOINC bounds each claimed credit the same way.
- **A measured figure beside the reported one, in shadow.** The gateway stores the byte length of each answer's content on today's path, and of its sealed pieces on a sealed call, in its own column, shown nowhere as tokens. With padding on, the sealed figure is a ceiling by bucket. AI Horde prices from a length it measures and keeps the worker's count as a claim. On a sealed call the box makes the ciphertext and can lengthen it, so the consumer's client is the party that can compare the opened text with the reported count.
- **Probes, in the count-integrity record.** An ordinary keyed client sends known prompts and compares the model name and the count, sealed when the box can seal, and its rows stay out of the ledger. A box earns a streak per model, quantization and engine version, as BOINC's adaptive replication counts consecutive valid results, and one failure resets it. A box learns no caller identity, so a probe is hidden only as far as its prompts vary: a fixed prompt set can be recognized by its content, and the record sets how the set changes.
- **What waits for Sev's ruling:** storing an over-limit count as empty, a ceiling on the calls that count toward rank, routing around a box that fails a check, and a probe a new box must pass before it serves the shared address. Each changes a figure or a route that exists today.

Decision 24 asks for the issue to be opened now and names the stage by which the record is due.

## Function parity

Each parity test runs the named test's scenario through a sealing test client and asserts what the named test asserts. For a gateway test that is the status, the headers, and the ledger row for every call the box served. Where the named test calls a function or reads a page's source, the parity test is a new end-to-end case named in the row. "Unchanged" means the gateway's code runs as today on the cleartext keys. A row marked 3a that names a `TestUnified` test is met in two steps: its box-host part gates 3a, and the named router test gates 3b.

| Function | Call type, stage | Home today | Home in a sealed call | Cleartext it needs | Parity test |
|---|---|---|---|---|---|
| Key check, rate limits, box lookup, vouched-only, endpoint list, models list | Chat, 3a | Gateway | Gateway, unchanged | Headers, path | `TestKeyLimits`, `TestPeerVouchingAndVouchedOnly`, `TestProxyErrors` |
| Body size limit | Chat, 3a | Gateway, 1 MiB for JSON and 10 MiB for an audio upload, checked in three places | Client refuses a plaintext body over 1 MiB with today's 413; the agent rechecks after opening; the gateway bounds the sealed body at one constant in the same three places | Length | new `TestSealedBodyLimitMatchesPlain`, run with suite 2 wraps |
| Model on card, model named once, spelling guard | Chat, 3a | Gateway, agent recheck | Unchanged, plus the agent's intent check and the two new keys in the guard. The one change to an unsealed body: a key that is, or folds to, `ct_sealed` or `ct_flags` is read as a sealed call or refused | `model`, key names | `TestShapeRequest`, `TestRejectsUnsharedModel`; new end-to-end case; a test that pins the refusal |
| Answer cap (live admin setting), `num_predict`, `n`, stream usage, think-off merge | Chat, 3a | Gateway | Gateway, unchanged; the agent runs the same shaping function on the intent | The nine shaped keys | `TestMaxTokensSetting`; `FuzzShapeRequest`, differential: for every body `ShapeRequest` passes, the agent accepts the shaped cleartext |
| Refusal of `integrations` and `mcp_servers` | Chat, 3a | Gateway, before the relay: no slot and no ledger row | Client, with the gateway's key scan and its 400 text; the agent, for a client that skips the scan, which writes a status 400 ledger row | None | `TestProducerToolControls`; `TestUnifiedEdgeCasesAndPrivacy`, the two integration-key bodies; new `TestLocalClientRefusesIntegrationKeys` |
| Tool policy | Chat, 3a | Agent enforces; unified router filters | Agent, on the opened content (`internal/agent/agent.go:1614-1658`); unified router on `ct_flags.tools` | One flag | `TestProducerToolControls`, `TestUnifiedVouchedAndAllowToolsFiltering`, with a history that holds tool turns and no top-level tool key |
| Slots, queue, owner first, time limits, cancel, back-pressure | Chat, 3a | Gateway | Gateway, unchanged | Stream flag | `TestOwnerFirst`, `TestFirstByteTimeout`, `TestCancelFreesSlot`, `TestStalledConsumerFreesSlot`; `TestSlotsAndQueue`; `TestQueueTimeout`, sealed, with its clock at 89 seconds |
| A named box with model `auto` | Chat, 3a | The shared address rewrites `auto`; a box host refuses it | The local client resolves `auto` from the pinned box's models before it seals | `model` | new `TestLocalClientResolvesAutoOnBoxHost` |
| Several named boxes in one session | Chat, 3a | The caller uses each box's `api_base` | The local client's per-box address | Path | new `TestLocalClientCallsTwoNamedBoxes` |
| Candidates and load order | Chat, 3b | Gateway, across every candidate | Gateway, among the boxes named in `to`, at most the fixed number; the plan reads the candidate list without advancing the rotation counter | `model`, `to[].box` | `TestUnifiedLoadBalancingAndFailover`, with a sealed case that asserts the split across two boxes |
| Model `auto` on the shared address | Chat, 3b | Gateway rewrites `model` | Unchanged: the cleartext key. `ct_end` seals the model the box ran | `model` | `TestUnifiedAutoModelAndAllModalities`, chat case |
| Image-part detection | Chat, 3b | Gateway reads part types | Client sets `ct_flags.images`; agent verifies | One flag | `TestUnifiedVisionFailoverAndCooldown` |
| Failover and cooldowns | Chat, 3b | Gateway resends the body before the first byte | Gateway resends the same body with the next box's wrap; a stale key id is skipped before the send; a per-box refusal moves on; a call-level refusal returns to the caller; repeated refusals cool a box down; on a box host the local client seals again once | Head status, `to`, `ct_flags.images` | new `TestUnifiedSealedFailover`; new `TestUnifiedSealedStaleKeySkipsCandidate`; new `TestUnifiedSealedIntentRefusalStopsAtOneBox`; new `TestLocalClientSealsAgainAfterStaleKey`; `TestUnified5xxFailoverAndCooldown`, `TestUnified415And404FailoverAndCapRanking` |
| Browser nodes as a fallback | Chat, 3b | `X-CT-Node-Kind: any` falls back to a tab | A sealed body never reaches a tab; the caller gets the ordinary box 503 | `ct_sealed` present | `TestUnifiedBrowserNodeOptIn`, with a sealed case |
| Error text | Chat, 3a | Gateway | Hub errors, the appended stream error and the agent's refusals before opening stay cleartext, and the client marks them unsealed; the agent seals engine error bodies and its refusals after opening | Status | `TestAgentDropEndsStreams`, `TestUnifiedReviewHardening`, `TestUnified5xxFailoverAndCooldown` |
| First-token time | Chat, 3a | Gateway decodes deltas | Gateway, at the first delta with a `ct` key; its own clock | Presence of `ct` | `TestUsageFromStream` in all three fields, same 250 ms; new case: a tool-call-only answer stores no first-token time |
| Token counts | Chat, 3a | Gateway reads `usage` | Unchanged: `usage` is cleartext; empty stays empty. The meter's limit for a sealed non-streamed answer rises to cover base64 and the largest growth the padding rule allows, so an answer that is counted today is counted sealed | `usage` | `TestUsageFromJSON`, with a 1,000,000 byte message sealed; `TestLedgerNullUsage` |
| Attribution object, response headers, content-type list, CORS | Chat, 3a | Gateway | Unchanged on the shared address (3b): the object lands in the cleartext outer answer. On a box host (3a) the gateway writes none, and the local client fills it in | None | `TestUnifiedNodeListAndBodyAttribution`, `TestRelayedContentTypes` |
| Ledger row, events, badges, equivalent tokens | Chat, 3a | Gateway | Unchanged, plus a `sealed` mark | Counts | `TestLedgerWhenTheConsumerLeaves`, `TestRulesIgnoreOwnerAndTestCalls` |
| Non-streamed calls (ADR 0010) | Chat, 3a | Gateway buffers to read `usage` | Unchanged at the gateway; the agent reads the engine's answer whole before it seals | `usage` | `TestUsageFromJSON`, `TestBatchTotalTimeout`, `TestNativeNotStreamed` |
| Think-off answer path (Ollama native chat) | Chat, 3a | Agent | Agent, on the opened and merged body; it seals what the path writes | None | `TestNativeStreamed`, `TestNativeNotStreamed`, `TestNativeHandsOffWhatItCannotCarry`, `TestNativeStripsLeadingThinkTags`; new case: a sealed call with `include_obfuscation` false takes the native path |
| Passthrough answer and the producer's printed counts | Chat, 3a | Agent forwards 32 KiB chunks unparsed | Agent parses the engine's events, feeds its meter, then seals | None | `TestStreamsAndCancels`; new `TestSealedPassthroughKeepsEngineFields` |
| Agent endpoint list, route list, cancel | Chat, 3a | Agent | Agent, unchanged: they read the path and frames | Path | `TestProducerEndpointAllowlist`, `TestOnlyAllowedPaths`, `TestStreamsAndCancels` |
| Stock OpenAI clients, old agents, old gateways | Chat, 3a | Today's path | Today's path, or `base_url` pointed at the local client | | Integration test with a plain HTTP client; new `TestLocalClientNeverFallsBackToClear` |
| Media through the local client | Media, 3a | Today's path | Today's path, relayed when `--relay-unsealed-types` is set and marked unsealed | | new `TestLocalClientRelaysUnsealedTypesAndKeepsChatSealed` |
| Images | Images, 4 | Gateway counts delivered items | Each `b64_json` holds a sealed string; the count is unchanged | `n`, item count | `TestMediaAccountingEndToEnd`, image case; `TestMeterImageCount` stays the meter's unit test |
| Speech | Speech, 4 | Gateway counts characters, reads the WAV header | The client declares the count and the agent verifies; the gateway measures bytes | Count, header fields, byte total | `TestMediaAccountingEndToEnd`, speech case; `TestMeterSpeechUnits` stays the meter's unit test |
| Transcriptions | Transcriptions, 4 | Gateway reads the upload header and checks for a transcript | The client declares, the agent verifies, the gateway measures length; `text` holds a sealed string | Header fields, length | `TestMediaAccountingEndToEnd`, transcription case; `TestMeterTranscriptionSeconds` stays the meter's unit test |
| Video and its job map | Video, 4 | Gateway | `id` and content type stay clear; the sealed-media record says how the later reads of one job are keyed, with the return key of decision 10 as its input | `id`, type | `TestVideoRelaySyncAsyncAndMetering` |
| Messenger quorum, peer review, tool loop, personas | Messenger, 4 | Browser, as ordinary calls to the pool, to box hosts and to tabs | The locally served messenger, through the client's per-box address. Tab members stay on today's path, labelled. Through stage 3 the messenger stays on today's path | As chat | `TestChatQuorumPeerReviewAndTools`, `TestChatSaveLoadAndPortablePersonas` and `TestChatMessenger` in `test/browser`, run against the local client; a new council test over dedicated boxes, since `TestMessengerCouncilE2E` runs across two tabs. CI skips the browser stage today (issue #223), so the messenger is offered sealed once that stage runs in CI |
| Rooms | Rooms, 4 | Gateway memory; the gateway cleans text and authors and caps length | Code-only rooms unchanged. A sealed room is a new kind with its key in the link fragment. Its record names the page that opens the link, the home of each cleaning function, and a rule that Ask AI in a sealed room sends only sealed calls. Ask AI in a code-only room posts the opened answer in the clear. The sealed rooms record says how that call is kept from carrying a `sealed` mark, since the gateway sees a sealed call like any other | Room code, lengths | `TestRoomsCreatePostStreamAndExpire`; new `TestSealedRoomHoldsNoText`; a behaviour test for Ask AI before its sealed twin |
| Plugin tool calls through `/mcp` | None | Gateway checks the arguments against the schema and the rule checks | **Stays on today's path,** until a check on the tool node has a parity test | | Existing tests, plus the canary in new `TestNoTextAtRest` |
| Showcases, banter, activity, ledger API, leaderboard, exports | None | Public or counts by purpose | Unchanged | None | Existing tests, plus new `TestNoTextAtRest` |
| Dashboard Try it | None | Browser, on a page the gateway serves | **Stays on today's path.** The local client serves no dashboard | | Its browser test, unchanged |
| Browser nodes | None | Gateway builds the answer | **Stays on today's path.** A sealed call that names a tab gets a clear refusal | | `TestUnifiedBrowserNodeOptIn` unchanged |

## Wire and data changes

Every change is additive. This table is part of the sketch.

| Change | Stage | Old agent | Old gateway | Old client |
|---|---|---|---|---|
| `GET /api/version`; a column for each answer's content bytes; a counter of reports above the limit | 0 | | 404 for the route | Unaffected |
| If Sev rules for decision 25: a 429 for an address that tries many wrong room codes, and longer new room codes | 0 | | | A reader of a room that exists is unaffected |
| `/dl/SHA256SUMS.sig`, `/dl/BUILDINFO`; an attestation and a proof file on each GitHub release | 1 | | 404 | |
| Redeem body keys for the public key and its possession signature | 2 | Sends none: enrollment completes with no recorded key and the box takes today's calls, until `key bind` | Ignores unknown keys (`api.go:422-436`, called for redeem at `enroll.go:328`) | |
| Store: `boxes.id_pubkey`, `enrollments.id_pubkey`, a column for the secret that proved a re-enrollment, the key record's tables | 2 | | Added through `schema` and `addedColumns` (`store.go:119-139`) | |
| Routes: `GET /api/boxes/{name}/key` with its proof; `/keylog/checkpoint` and the tile paths of C2SP tlog-tiles | 2 | | 404 | Unaffected |
| A gateway route for `key bind` and `key rotate`, authorized by the owner key | 2 | | 404 | Unaffected |
| `go.mod` gains `golang.org/x/mod` as a direct module, for the hashes and proofs of `sumdb/tlog` and the signed note of `sumdb/note`. The key record's ADR adds two parts x/mod lacks: the C2SP tile and entry-bundle paths, since `tlog` writes the checksum database's own path form, and a verifier for witness cosignature lines. It weighs Torchwood and Tessera's POSIX backend for both, and it tests partial tiles, which a small log serves for a long time | 2 | | | |
| A fingerprint field on `/api/boxes` and on the card the site draws, filled by the gateway from `boxes.id_pubkey` and from no hello | 2 | | Absent | Ignored |
| CLI: `ct-agent key show`, `key bind`, `key rotate`, `--box-key-fd` | 2 | | | |
| Request keys `ct_sealed`, `ct_flags`; answer fields `delta.ct`, `delta.ctx`, `message.ct`, `ct_end`, the response nonce and the abort mark | 3a | Receives none: the gateway answers a sealed call to a box with no recorded key with 400, and a sealed call to a box with no current certificate with the 503 an offline box gets. Calls on today's path to both boxes are unchanged | Lacks the `seal` field on `/api/site`; the local client stops and says so, and a plain client is unaffected | Sends none |
| A `seal` field on `/api/site` | 3a | | Absent | Ignored |
| An agent response header that carries a refusal code from the closed list; the box's current certificate in a box-host refusal | 3a | Sends none | Relays the refusal as today | |
| Local client: `/box/<name>/v1`; `X-CT-Sealed: no` on an answer relayed in the clear; `--seal-width`; pin export and import | 3a | | | |
| New frame `sealcert`, agent to gateway, kept with the connection so it ends when the connection does, and out of `card_json` | 3a | Sends none | Ignores unknown frame types (`hub.go:507-517`) | |
| A `sealed` column on the `usage` table; CLI `ct-agent local` with `--boxes`, `--avoid-boxes`, `--boxes-from`, `--allow-clear`, `--relay-unsealed-types`; an `install.sh` mode that installs the binary with no enrollment code | 3a | | | |
| `POST /v1/seal/plan`, answered after the key check and before the rate limit. In 3a it answers for a box list of one name; 3b adds the candidates the gateway picks | 3a | | 404 | Unaffected |

`POST /v1/seal/plan` returns the candidates today's call would get, with their certificates, and takes no rate-limit hit, like `GET /v1/models`. The names stay clear of PR #230's `avail` frame and its `state`, `until`, `spec`, `zone` and `schedule` keys.

Two tolerance tests come first, since no test pins either fact today: a frame with an unknown key decodes, and the hub ignores an unknown frame type.

## Stages

Each stage ships alone and leaves every function working.

| Stage | Ships | Gate changes | Docs that move | The site may say afterwards |
|---|---|---|---|---|
| 0 | New notices; `TestNoTextAtRest`; `AUDIT.md`; the test that an agent learns nothing about the caller; an agent ceiling of 32768, the gateway's own maximum, on the four limit keys (the agent treats a value above 32768 as the gateway treats one above its cap, lowering `max_tokens` and `max_completion_tokens` and removing `num_predict`, and it refuses none, so a call the gateway shaped is unchanged; a later raise of the gateway's maximum needs an agent release first); reconnect jitter; `GET /api/version`; the two tolerance tests; the bound on reported counts and the content-bytes column, both in shadow; a timer that drops an expired room from memory; if Sev rules for decision 25, a limit on wrong room codes per address and longer new codes; a goals and non-goals page | `agent.go` Version line | `docs/architecture/5-dynamic-chat-call.md`, `docs/architecture/6-security-privacy-and-limits.md`, the README, the demo design and plan, the handout | "Your prompts and answers pass through the gateway's memory on the way to the producer's computer, which reads them. The gateway stores, for each call, your key's id, the box, the model, counts and timings. It reads and checks the arguments of each plugin tool call, and stores the tool's name, the timing and whether a check refused the call. A showcase you publish is stored. A room holds its messages in memory until 45 minutes after the last one, and anyone who has or guesses its code can read it." |
| 1 | Signed releases, verified by `install.sh` and `deploy.sh`, with the rule for old tools; the version inside the signed data; the GitHub release with attestations; the checked install sequence in the README; the fail-closed tests; then the Sigsum proof and the rebuild directory | `deploy/`, `scripts/test/`, `.github/`, `check.sh` | ADR 0002's install bullet, definition of done item 7, the deploy rule in `CLAUDE.md`, `docs/operations.md`, hazard 15 on the security architecture page, the gates design's line on attestations | "Each release from version X on is signed with a key kept off the server. The signature shows who published a build. The installer checks it when your `ssh-keygen` is 8.1 or later." X is the first signed version. |
| 2 | Identity key, recorded at Confirm; `key bind` and `key rotate`; the key record as a witnessed log; the share string with its checksum; the fingerprint on the card; the agent's self-check on a timer; the workflow that carries checkpoints to witnesses | `agent.go` Version line; `go.mod`; `.github/workflows/` | Architecture pages 2, 3 and 6 | "A box whose card shows a fingerprint has a key recorded at the gateway. The gateway writes each key change it makes to a public record." A sentence on witnesses waits until named witnesses sign the record. |
| 3a | Sealed chat to a named box through `ct-agent local`, with the per-box address and the plan for a named box; suites 1 and 2; padding as decision 21 rules | `agent.go` Version line; `deploy/install.sh`; `scripts/build.sh` only if the client becomes its own binary | Architecture pages 3, 5 and 6; ADR 0002's consequence on what the gateway sees | "With the local client from a release you checked, and a box key the producer gave you, the gateway relays chat text it cannot read. If the gateway gave you the box key, you trust the gateway for that key, and the client says which kind of pin it used. The person who runs the gateway also signs the releases. Sealing does not show what software a box runs or that a box keeps nothing. The gateway still sees your key, which box and model you called, when, with which limits and settings, the token counts, the size of your request, and the timing and size of each piece of the answer. Sizes are padded unless you turn padding off. Ollama's `options` stay readable, stop strings included. Image generation, speech, transcriptions, video, plugin tool calls, rooms, the messenger and Try it stay on today's path." The padding sentence goes if Sev rules against decision 21. |
| 3b | Sealed chat on the shared address: the plan for the gateway's candidates, one wrap per candidate, failover, `auto`; first-use pins, labelled unwitnessed until named witnesses sign the record | `agent.go` Version line | The same pages | The 3a sentence, and: "On the shared address the gateway picks the boxes, and for a box you hold no key for it serves the key. A gateway that served a false key, or picked a box its operator runs, could read that call. Each turn can go to a different box, and every box a turn is sent to can read the whole conversation so far." |
| 4 | Sealed images, speech, transcriptions and video; sealed rooms; the locally served messenger | `agent.go` Version line | As each call type ships | The 3a sentence for each call type, once its parity tests pass |

Later: hardware keys (#117), signed receipts and abuse reports (#21), signed vouches on the key record, the direct path of #2, a sealed tool call with its node-side check, anonymous tokens as an opt-in path, a digest of per-box ledger totals published with each checkpoint (#101), the `Incremental: ?1` header on streamed answers (RFC 10036) once tested behind Caddy, and a Homebrew tap as a second install channel. Federation (#167) has its own per-gateway Ed25519 key.

**Order against open work, for Sev to rule on.** Pull requests #211 to #215 merged on 17 December, after the first checks behind this note ran. #215 rewrote the hub's connection code in `hub.go` and moved the rate window to `ratewindow.go`. `proxy.go`, `unified.go`, `api.go` and `store.go` each changed by under 60 lines. Open now: #216 (line references), #230 (producer schedules), #232 (planner nodes), #236 (the partner logos record, renumbered 0027) and #237 (the tag workflow). Stage 1 builds on #237. Stage 3 adds `sealcert` to `frame.go` and the hub's reader, so it lands after the code that follows #230.

## What stays unsolved

1. **Browser nodes.** A tab has no enrollment at which a key can be recorded, and the gateway builds its answer. These calls stay on today's path.
2. **A first-time consumer with no share string.** The checks found no shipped prevention when a server assigns the names and the consumer has no outside channel. A false key from the operator has to sit in the witnessed record, where the box's own agent sees it. A share string, a signed box list, or a box name derived from its key prevents it.
3. **Boxes the gateway picks.** On the shared address and under `auto` the gateway names the candidates. A box the operator runs is a true box with a true key, and its owner reads the text. `--boxes`, `--boxes-from` and `--avoid-boxes` narrow it.
4. **The owner key.** The gateway checks it and the operator can mint one, so the operator can replace a box key or release a name. Pinned clients stop, and a first-time client sees a replacement in the record. Decision 20 is the shipped remedy.
5. **The first install.** `install.sh` comes from the gateway host, so a changed host can serve a script that skips the signature check. The checked sequence from the GitHub release avoids it.
6. **One person holds the gateway and the release key.** A signed build can still disclose text. SLSA says of a producer who writes a harmful revision: "This kind of attack cannot be directly mitigated through SLSA controls." Attestations, the public log of signatures and published rebuilds make a bad build public and attributable, and a second maintainer's signature is the later remedy.
7. **A copied `~/.communitytokens`.** It holds the box token and the identity key when both are kept in files, and it opens sealed calls from then on until the owner replaces the key. A box whose supervisor holds them (ADR 0021) keeps neither there.
8. **Pages the gateway serves.** In-page sealing cannot bind an operator who changes the page. The local client can.
9. **Parameters, counts, lengths and timing.** The gateway still learns who called which box and model, when, with which limits and flags, how many tokens, the size of the request, and the arrival time of each sealed piece. Because each turn resends the history, the growth of the request shows the length of each new message and links calls into conversations. Ollama's `options` object, which can hold temperature, seed and stop strings, stays clear because the gateway shapes `options.num_predict`. Padding blurs sizes and leaves timing.
10. **Rooms joined by code alone.** A code the gateway issues cannot key a room the gateway cannot read. Those rooms stay as they are, labelled. A code is one of 144,000 and reading needs no key; decision 25 proposes a read limit and longer codes.
11. **Failover breadth.** A sealed call names at most a fixed number of boxes, where an unsealed call can reach every candidate. A caller who sets a smaller seal width has fewer still. A box that joins after the client asked for a plan is skipped for that call. A box with no recorded key serves no sealed call.
12. **Refusal.** The gateway can refuse sealed calls. The client then stops and sends no text in the clear, unless it was started with `--allow-clear`.
13. **A restored database.** It takes the key record back to an older size. Witnesses refuse that record from then on, each local client that holds a larger checkpoint stops its sealed calls, and each agent stops sending its certificate. Today's path keeps working. Sealed calls return once the log is replayed from the off-host copy of the entries.
14. **Proof of counts.** The gateway bounds a reported count and measures bytes. A bound proves no count.
15. **A shared prompt cache.** Callers who share a box share its cache, so the time to a first token can show that another caller sent the same opening text.
16. **Content safety.** The gateway screens no chat or media call today and cannot screen a sealed one. On main it checks plugin tool arguments against the tool's schema and two structural rules, depth and control characters, which hold no content list (`internal/gateway/toolrules.go:23-28`). AI Horde filters prompts at its coordinator, which sealing rules out here. A producer-side refusal list applied after opening, a report path that carries ids alone, and producer terms are the forms found; they need their own record and counsel's read, due before stage 3a ships.
17. **The hardware route for the identity key.** This agent has yet to produce a Secure Enclave or TPM signature. The agent is cross-built with cgo off, and Secure Enclave access needs Apple's frameworks, which may change the build that stage 1 makes reproducible.
18. **Plugin tool calls.** The gateway checks each call's arguments, so they stay on today's path. A sealed chat whose model calls a plugin tool sends those arguments through the gateway in the clear.

## Decisions for Sev

The six that shape the rest are 1, 3, 7, 13, 21 and 24.

1. Adopt the rule: sealed beside today's path, every function with a home before a call type is offered sealed. Recommended.
2. Change the key notice and the messenger notice. In each, the stage 0 text takes the place of the sentence on who reads the text, and the other sentences stay: in the key notice, the Execution Node sentence that main added on 17 December, the warning against personal information and the fair-use line (`web/web_test.go:745-748`); in the messenger notice, the warning and the words on saved files (`web/chat/messenger.html:56`). Two messenger sentences change with it: "This conversation stays in this tab; saved files stay on your device" becomes "Saved files stay on your device", and "The ledger records token counts only" becomes "The ledger records counts and timings". Sev approves both full texts word for word, since `TestPageCopy` pins the first. AI Horde tells its users to write as if posting in public; decide whether the notice carries a sentence of that kind. The change also moves the demo design, the demo plan, the security architecture page and the handout. Keys issued under the old notice keep working; decide whether their holders are shown the new text.
3. Identity key type. Recommended: P-256, with the hardware key of #117 as the box's identity key, on one condition. Before stage 2 fixes the format, a spike under #117 produces a Secure Enclave signature and a TPM signature from a build of this agent, run as an ordinary user.
   - The question behind it: does the hardware key of #117 become the identity key? Sev's ruling in #117 names Secure Enclave and TPM and no curve.
   - If yes: P-256, since it is the only elliptic curve Apple's Secure Enclave holds. CryptoKit also lists ML-DSA and ML-KEM keys there on current systems, and no Ed25519 key. The hardware key takes over through a rotation entry that pinned clients follow.
   - If the hardware key stays in its own column, as #117's proposed design has it: Ed25519, which matches the receipt key, the release key and the gateway key of #167.
   - In both cases the verifier takes the algorithm from the recorded key and the format version. The record marks the key type as declared, since the gateway cannot tell a hardware key from a file without attestation.
   - Issue #17 says the key type is chosen with #19. This decision settles it first, because the identity key is used for signing alone and the transport of #19 keeps its own key type.
4. Accept a software key for sealing, barred from every owner-level act. Recommended; the ruling in #117 names rotation, and its reach is Sev's call.
5. Bind an enrolled box's key with the owner key, and also with a one-time code from `ct-gateway admin`, as #117 proposes, for a producer who lost the owner key. Recommended over a bind by box token, which a copied `config.json` could use. The code would cover a first bind and a replacement, and the key record marks an entry made with it.
6. Ship the client as `ct-agent local`, with a per-box address. Recommended over a third binary. The README's "Zero open ports." (`README.md:48`) then reads "Zero open ports on the producer's side."
7. Two switches on the client: `--allow-clear` for sending a sealable call in the clear, and `--relay-unsealed-types` for the call types that have no sealed form yet. Recommended, so a mixed chat and media session keeps the promise on chat. Without the second switch a user of the client has no media until stage 4.
8. A replaced key is a hard stop for a call to that box's own host. On the unified router the client drops that box, reports both fingerprints, and calls the rest. Recommended.
9. A refusal that moves behind the seal (the two integration keys from a client that skips the scan, a shaped key inside the seal, an understated flag, a plaintext over 1 MiB) waits for a slot and writes a ledger row with its status, where today's refusal writes none. The client's own checks keep it rare. Accept it. Recommended.
10. Leave sealed media to stage 4 and its own record. Recommended. In it the client declares, the agent verifies, the gateway bounds, and the row is marked sealed. That record changes ADR 0014's rule that "Every unit is one the gateway measured on the call, or one the engine reported", after Sev's ruling on pull request #97, and definition of done item 6, which lists no figure declared by a consumer. It follows a period in which agents report in shadow and the gateway compares. One input for that record is a return key for video: the request carries a public key from the client, the box seals the finished video to it and keeps the ciphertext alone, so a restart before the download loses nothing, and the job `id` stays clear for the job map.
11. Stage 1. Build on pull request #237's tag workflow and add attestations to it; correct the gates design's line that attestations need Enterprise Cloud, which holds for private repositories; accept the warn-and-continue rule for old `ssh-keygen` on the gateway-served script; decide whether an unsigned pre-release may exist once the site says each release is signed; and settle the release key's custody (a hardware token, and whether it must also sign Sigsum entries) before the first signed release.
12. Publish the gateway's commit at `GET /api/version`. It names the operator's host and no volunteer's computer. Recommended.
13. Build the key record as a witnessed log in the C2SP form, with an Ed25519 log key, and take `golang.org/x/mod` into `go.mod` for it. Recommended: a change of format after stage 2 would break every stored checkpoint. It needs a person to apply to the witness network, and a ruling on which key signs checkpoints: the gateway key of issue #167 is the candidate, since issue #222 keeps the receipt key to receipts.
14. Run `TestNoTextAtRest` in the default `test` stage, which CI runs on every pull request, with the 60 second budget measured first. CI runs no `integration` job today (`.github/workflows/ci.yml`), so a slower home for the test means a new CI job.
15. Pull request #232's record says the gateway avoids payload inspection. Today the gateway parses each body, reads answer deltas and checks tool arguments. Word that sentence as the aim and cite this record for the stage at which it becomes true for sealed calls.
16. ADR numbers. Main holds 0021 to 0025, with two files numbered 0025. Open pull requests claim 0026 (#230 and #237, the same number twice), 0027 (#236) and 0029 (#232). This record takes 0028.
17. Have counsel read Bill C-22 before any page mentions it.
18. Open an issue that records the threads' requests and Sev's two conditions, before the pull request for these two files. Definition of done item 8 needs an issue, plan task or ledger ruling to cite, and this note and ADR 0028 then name that issue where they mention the threads. Sev agreed on 18 December 2026: issue #245 records them, and this note and ADR 0028 cite it.
19. This note's line references hold for `60cc164`. Check them again before any stage is planned.
20. A recovery key the gateway never holds. At Confirm the agent makes a second signing key, and its public half goes into the box's first record entry. A replacement entry signed by it lets pinned clients follow a lost or copied identity key, and an unsigned replacement stays a marked hard stop. Tailnet Lock, Keybase and SSH certificate authorities all rest on that rule. It gives the producer one more secret to keep. Recommended with the hardware key of #117, which is such a key. Decide whether a software recovery key may sign a replacement under the ruling in #117.
21. Pad sealed chat by default in stage 3, with the caller's opt-out. Recommended. It costs bytes and no function.
22. A sealed call names at most 16 boxes, and the gateway sends each box only its own wrap. Recommended. With more than 16 candidates a sealed call has fewer failover targets than an unsealed one. The client's opt-in `--seal-width` lowers the number for a caller who wants fewer boxes able to open a call, and 16 stays the default.
23. Split stage 3: 3a, sealed chat to a named box, then 3b, the shared address. Recommended. The plan, the multi-box wrap and sealed failover are the newest code, and 3a's site sentence carries the strong claim alone.
24. Counts. Ship the bound and the content-bytes column in shadow at stage 0. Open the count-integrity issue now, citing #9, #102 and #168, with its record due before stage 4. Recommended. Storing an over-limit count as empty, a ceiling on counted calls, routing around a box and a probe a new box must pass each need a ruling of their own.
25. Rooms. At stage 0, limit the wrong room codes one address may try, and make new codes longer. A read of a room that exists stays uncounted, so people who share one address keep reading. Someone who mistypes a code many times is slowed where today they are served, so this needs Sev's ruling against the condition. Recommended.
26. A producer's `--sealed-only` switch, enforced in the agent. A box that sets it stops serving clear calls, the hosted messenger and stock clients. It is the producer's choice, like `--vouched-only`, and it takes function from callers of that box, so it needs Sev's ruling against the condition.
27. Sealing in a page the gateway serves. Leave it out, or ship it at stage 4 with a label whose words Sev approves. Recommended: leave it out until a page has a place to keep a pin.
28. Send four points to pull request #232's record: the signed role statement, the narrowed key for delegation, the slice rule for workers, and the tool-node home for content checks.
29. Answer the scope question with a short goals and non-goals record, in the manner of Tor's design paper and AI Horde's rely-on lists. Recommended at stage 0.
30. A box name derived from its key, as an option beside chosen names. Later; it removes the first-contact gap for a box that takes it.

## Ideas gathered, and where each lands

| Idea | Source | Lands |
|---|---|---|
| The gateway relays text it cannot read | The threads; issue #2; pull request #232 | Stages 3a, 3b and 4 |
| A name checked against a key the producer hands over | SSH and Signal practice; Mycelium, Tor and Syncthing go further and make the name the key | Share string and pin, stage 2; decision 30 for the further step |
| Keys made offline, on the device | The threads | The agent makes the key; a consumer needs no long-lived key |
| Say in public what the relay and the producer can read | GarageAI; AI Horde; Petals | Stage 0 notices |
| A map from each claim to the file that enforces it | GarageAI | `AUDIT.md`, stage 0 |
| Hide the requester from the worker | AI Horde; Science United | Already true; stated and tested from stage 0 |
| Sign the client with a key kept off the server | BOINC; the gates design | Stage 1 |
| Signed releases | GeoMind states it; GarageAI wrote the design and had not switched it on at the time of reading | Stage 1 |
| A second signer, a public log of signatures, published rebuilds | GitHub attestations; Sigsum and age; Bitcoin Core | Stage 1 |
| Post-quantum key exchange | Go's `crypto/hpke` and `draft-ietf-hpke-pq`. GeoMind's site names it as something it will follow "as they are adopted" | Suite 2 |
| A key change needs a signature the server cannot make | Tailnet Lock; Keybase; SSH certificate authorities | Rotation entries now; decision 20 for replacements |
| A public log of key changes with outside witnesses | Certificate Transparency; Go's checksum database; C2SP; Signal's and WhatsApp's key transparency | Stage 2 |
| Enforce limits at the agent as well | Issue #22 | The agent's ceiling in stage 0 and its shaping check in stage 3 |
| Credit only for validated work; bound what counts; spot checks with an earned streak | BOINC; AI Horde; GarageAI | The bound and the measured figure in shadow at stage 0; probes and any effect on rank in the count-integrity record |
| Let callers name and avoid workers | AI Horde; Petals | `--boxes`, `--avoid-boxes`, stage 3 |
| Padding against length attacks | OpenAI; Cloudflare; Apple; NEAR | Decision 21, stage 3 |
| The node decides what leaves its address | Tor | Tool nodes' own record |
| A pinned approval for tool calls | GeoMind's site; the manifest pin on main | The execution-node records on main; approval of one call by a person is unrecorded |
| Region as a routing input, declared | GeoMind's site | Issues #105 and #167 |
| Split a request across boxes; a back channel | The threads; issues #144, #169 | "Conversation context across machines" |
| A planner the consumer can trust | Pull request #232 and its review | "Planner nodes and delegated trust"; decision 28 |
| Producer schedules | Issue #229, PR #230; BOINC's computing preferences and its sporadic-application states are the shipped form | PR #230's own record |
| Hosting workloads on volunteers' computers | The thread of 17 December; BOINC, Charity Engine | Outside this design; its own requirements |

Issue #102 names four projects. AI Horde was read in depth. Salad's security page was read. AIs@home's own trust statement was read by one checker. Public AI was not read.

## Risks

- **Main has moved.** The line references are at `60cc164`. Between `1bb2969`, where the first checks ran, and that commit, #215 rewrote the hub's connection code, which `hub.go` now shares with `wsconn.go`, and five other pull requests moved lines in the other cited files. The walk of a sealed call through the router ran at `1bb2969` and needs running again on main before stage 3 is planned.
- **Two parsers.** The gateway reads the cleartext keys and the agent merges them with the opened content. The agent refuses any shaped key or `model` inside the seal outside `intent`, and any duplicate, and it runs the gateway's own shaping function.
- **A second request path** adds tests. The parity run must fit inside the 60 second budget of `./check.sh`.
- **Drafts.** The hybrid KEM, the HPKE revision, the chunked stream rules and the JOSE recipient layout are drafts, three of them in the RFC Editor queue. The design copies their constructions under its own labels and claims no interoperability, and its own test vectors catch a change in a later toolchain.
- **Clock skew** on a producer's or a consumer's computer can put `ts` outside a sealing key's validity. The certificate carries the agent's clock reading so the client can warn before it seals.
- **Growth.** Base64 and padding count against the 8 MiB stream buffer (`hub.go:47`), the 4 MiB limit on one frame from an agent (`hub.go:46`) and the 1 MiB the gateway buffers for a non-streamed answer (`proxy.go:700-706`). The parity tests run at those edges.
- **Witnesses.** The public network is experimental. Its participation page asks witnesses for Ed25519 cosignature keys today. Version 1.1.0 of the witness protocol says witnesses should use ML-DSA-44, which Go 1.27 verifies and a browser may not, so the client's policy names an algorithm for each witness.
- **A scheduled workflow in the trust path.** Witnessed checkpoints stop when the workflow stops. The client's behaviour for that case is stated above.
- **A rollback** runs an older gateway on the new tables. That gateway changes boxes without writing the key record. On start, the new gateway compares each box's recorded key with its newest record entry and appends a `repaired` entry where they differ.
- **A site claim before its stage** would rest on parts that are unbuilt. The stages table holds each sentence back until its stage ships.

## Left to follow-up records

Release signing and the release key's successor; box key rotation and loss in full (#17); the envelope, its suites, padding and test vectors; the key record, its witnesses and its clients; sealed media; sealed rooms; count integrity; receipts and abuse reports (#21); content safety; planner nodes (pull request #232); fan-out of separately sealed items (#169); scope. Each is its own ADR when its stage starts.

A reviewer who read this note as the builder of stages 0 and 2 listed what those records and plans must still answer:

- **Stage 0:** the list of paths behind "every path" in `TestNoTextAtRest`, whether the answer carries a canary as well as the prompt, and how the test makes its backup inside the sandbox; the table and the empty-value rule for the count bound and the content-bytes column; the four limit keys on the native path; the limit and the address behind Caddy for decision 25; which notice gets which sentence; the format of `AUDIT.md`.
- **Stage 2:** where a cosigned checkpoint lives and what witness policy the first release carries; which library writes the tile paths and checks cosignatures; how a test gateway or a self-hosted gateway gets its log key, when the key is compiled into the release; the byte format of an entry, the act an admin `rotate-owner-key` writes, and what a pinned client does at `released`; which key signs checkpoints before issue #167's gateway key exists; what the possession signature covers at redeem; the three timers (idle checkpoint, agent self-check, the age a witness signature may reach).

## Sources

Read on 17 December 2026. Each was opened by a researcher and opened again by a second checker, apart from those marked in the last line.

- Oblivious HTTP, RFC 9458: https://www.rfc-editor.org/rfc/rfc9458.txt
- Chunked Oblivious HTTP: https://www.ietf.org/archive/id/draft-ietf-ohai-chunked-ohttp-08.txt
- HPKE revision: https://www.ietf.org/archive/id/draft-ietf-hpke-hpke-06.txt
- Post-quantum HPKE: https://www.ietf.org/archive/id/draft-ietf-hpke-pq-05.txt
- HPKE with JWE: https://www.ietf.org/archive/id/draft-ietf-jose-hpke-encrypt-22.txt
- Go `crypto/hpke`: https://pkg.go.dev/crypto/hpke
- Origin, RFC 6454 sections 4 and 6.2: https://www.rfc-editor.org/rfc/rfc6454.txt
- IANA HPKE registry: https://www.iana.org/assignments/hpke/hpke.xhtml
- HPKE, RFC 9180 section 9.7.6: https://www.rfc-editor.org/rfc/rfc9180.txt. Encrypted Client Hello, RFC 9849: https://www.rfc-editor.org/rfc/rfc9849.txt
- Incremental forwarding, RFC 10036: https://www.rfc-editor.org/rfc/rfc10036.txt
- Apple Private Cloud Compute security guide: https://security.apple.com/documentation/private-cloud-compute/
- Tinfoil EHBP: https://github.com/tinfoilsh/encrypted-http-body-protocol
- NEAR AI end-to-end encryption specification: https://github.com/nearai/inference-proxy/blob/main/docs/e2ee.md
- Venice: https://docs.venice.ai/guides/features/tee-e2ee-models.md
- Chutes: https://chutes.ai/news/end-to-end-encrypted-ai-inference-with-post-quantum-cryptography
- Token-length attack: https://arxiv.org/abs/2403.09751. Whisper Leak: https://arxiv.org/abs/2511.03675
- OpenAI stream obfuscation: https://developers.openai.com/api/reference/resources/chat
- Cloudflare's padding field: https://blog.cloudflare.com/ai-side-channel-attack-mitigated/. Padme: https://arxiv.org/abs/1806.03160. NEAR's padding minimums: https://docs.near.ai/cloud/guides/e2ee-chat-completions.md
- C2SP specifications (signed note, checkpoint, tiles, witness): https://c2sp.org/signed-note, https://c2sp.org/tlog-checkpoint, https://c2sp.org/tlog-tiles, https://c2sp.org/tlog-witness
- Certificate Transparency, RFC 6962: https://www.rfc-editor.org/rfc/rfc6962.html. Signal's key verification: https://signal.org/blog/automatic-key-verification/. WhatsApp's key directory and its outside auditor: https://blog.cloudflare.com/key-transparency/
- Apple Secure Enclave: https://developer.apple.com/documentation/security/protecting-keys-with-the-secure-enclave, https://developer.apple.com/documentation/cryptokit/secureenclave
- Keybase sigchains: https://book.keybase.io/docs/server. OpenSSH certificate authorities: https://man.openbsd.org/sshd
- Witness network: https://witness-network.org/
- Go checksum database: https://go.googlesource.com/proposal/+/master/design/25530-sumdb.md
- Sigsum: https://www.sigsum.org/. The age project's use of it: https://github.com/FiloSottile/age/blob/main/SIGSUM.md
- Tailnet Lock: https://tailscale.com/kb/1230/tailnet-lock-whitepaper. Headscale issue 1307: https://github.com/juanfont/headscale/issues/1307
- Tor onion address encoding: https://spec.torproject.org/rend-spec/encoding-onion-addresses.html. Tor relay types: https://community.torproject.org/relay/types-of-relays/
- Syncthing device IDs: https://docs.syncthing.net/dev/device-ids.html
- BOINC: https://arxiv.org/pdf/1903.01699, https://github.com/BOINC/boinc/wiki/Code-signing, https://github.com/BOINC/boinc/wiki/CreditNew, https://github.com/BOINC/boinc/wiki/Adaptive-Replication, https://github.com/BOINC/boinc/wiki/Road-map-as-of-Nov-2026
- AI Horde: its FAQ answers, as a file, at https://github.com/Haidra-Org/AiHordeFrontpage/blob/main/src/assets/data/faq.en.json, and its decision records at https://github.com/Haidra-Org/AI-Horde/tree/main/docs/decisions
- Charity Engine: https://charityengine.com/docs/Installing+Charity+Engine+on+Administered+Resources. Science United: https://github.com/BOINC/boinc/wiki/Account-managers
- Petals: https://arxiv.org/pdf/2209.01188
- GarageAI: https://www.garageai.eu/security, https://github.com/magnusfroste/garageai
- GeoMind: https://geomind.io/. Mycelium: https://github.com/threefoldtech/mycelium
- GitHub artifact attestations: https://docs.github.com/en/actions/concepts/security/artifact-attestations, and the plan note at https://docs.github.com/en/actions/how-tos/secure-your-work/use-artifact-attestations/use-artifact-attestations
- OpenSSH 8.1 release notes: https://www.openssh.org/txt/release-8.1. OpenBSD signify: https://man.openbsd.org/signify
- BOINC's signing failure, CVE-2009-0126: https://nvd.nist.gov/vuln/detail/CVE-2009-0126
- BOINC account manager signing and the Docking@Home move: https://github.com/BOINC/boinc/wiki/AccountManagement, https://github.com/BOINC/boinc/wiki/Master-URL
- Composer's installer check: https://getcomposer.org/doc/faqs/how-to-install-composer-programmatically.md
- Tailscale update signing: https://pkg.go.dev/tailscale.com/clientupdate/distsign. Syncthing release signing: https://docs.syncthing.net/dev/release-signing.html
- The Update Framework: https://theupdateframework.github.io/specification/latest/. SLSA threats: https://slsa.dev/spec/v1.2/threats
- Bitcoin Core rebuild signatures: https://github.com/bitcoin-core/guix.sigs
- A2A specification: https://raw.githubusercontent.com/a2aproject/A2A/main/docs/specification.md
- LiteLLM virtual keys: https://docs.litellm.ai/docs/proxy/virtual_keys. OpenRouter key limits: https://openrouter.ai/docs/guides/overview/auth/management-api-keys.md. Macaroons: https://research.google/pubs/macaroons-cookies-with-contextual-caveats-for-decentralized-authorization-in-the-cloud/
- MCP 2026-07-28 changes: https://modelcontextprotocol.io/specification/2026-07-28/changelog.md. OpenAI prompt caching: https://developers.openai.com/api/docs/guides/prompt-caching
- Orchestrator-workers: https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents. Agent design patterns, with context minimization: https://arxiv.org/html/2506.08837
- Tor's design paper: https://svn-archive.torproject.org/svn/projects/design-paper/tor-design.html
- Message franking: https://eprint.iacr.org/2017/664
- Privacy Pass, RFC 9576: https://www.rfc-editor.org/rfc/rfc9576.html
- Bill C-22: https://www.parl.ca/legisinfo/en/bill/45-1/c-22
- RFC 6454 and the Bill C-22 page were read by the author of this note and by one reviewer, outside the research rounds. GeoMind's site is a WebAssembly app, and its text was read from the bundle.
