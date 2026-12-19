# 0028. Calls can be sealed to a box's key, beside today's path, with every function kept

## Status

Proposed

## Context

Today Caddy ends TLS on the gateway host and the gateway parses each call it relays (`deploy/Caddyfile`; `ShapeRequest` in `internal/gateway/proxy.go`). The ledger holds counts and timings, and the logs hold connection and error lines. The text of a call sits in the host's memory while it is relayed, so root on the host can read it.

Five sources ask for more than that:

- Issue #2 records Sev's decision of 11 December 2026: an end-to-end encrypted path is the intended default, a relay that cannot read the traffic is the fallback, and the gateway "never holds a key that can decrypt a call".
- Contributors asked on 17 December 2026 (issue #245) for encryption at the consumer and the agent, and pointed out that a gateway which brokers the key exchange is a man in the middle.
- Issue #117 records Sev's ruling of 13 December 2026: self-service owner key rotation must prove execution on the physical hardware.
- The gates design (`docs/design/2026-12-10-gates-design.json`) specifies releases signed with a key kept off the host. That part is unbuilt, and `deploy/install.sh` checks the agent against a hash from the same server.
- Pull request #232 proposes a gateway that avoids payload inspection, with planning on opt-in nodes. Its reviewer asked how a consumer finds a planner they trust without the gateway inspecting anything.

Sev set two conditions on 17 December 2026. The first: "making sure that we're still maintaining functionality. We can't trade off functionality for this." The second, on the open questions: "look it up online. Let's not make something up."

The design note `docs/design/2026-12-17-gateway-trust-model-design.md` holds the function inventory, the parity table, the adversaries, the stages, the sources and the open decisions.

## Decision

1. **Today's path stays.** Every caller, client and agent that works today keeps working unchanged. Sealing is added beside it and chosen per call. The one exception among calls is a body with a top-level key `ct_sealed` or `ct_flags` in any letter case: the exact spelling is read as a sealed call, and any other spelling is refused.
2. **The parity rule.** A call type is offered sealed once each of its functions, as the design note's parity table lists them, has a named home (the gateway on cleartext parameters, the agent, or the consumer's client) and a parity test that passes: a test that runs an existing test's scenario as a sealed call and expects what that test expects. Until then that call type stays on today's path, and the site names which types are sealed.
3. **Sealed fields inside today's shape.** A sealed chat call is an ordinary JSON body. `model`, the nine keys `ShapeRequest` reads or sets, and two capability flags stay in the clear. The text moves into one sealed field. The answer keeps the OpenAI shape with sealed content and a cleartext `usage` object. The gateway's shaping, rate limits, queue, token counts and attribution run on the cleartext keys with the code they have today. The design note's parity table lists what changes at the gateway: the first-token mark reads the presence of the sealed text field; tool and image detection read the two flags; the unified router picks among the boxes the call is sealed to, at most a fixed number, and sends each box only its own wrap; a refusal that belongs to one box moves the call on and one that belongs to the call returns to the caller; the body size bound covers the sealed form; the spelling guard takes the two new keys; the ledger row gains a `sealed` mark; and the refusal of `integrations` and `mcp_servers` moves to the client and the agent.
4. **The agent acts on a cleartext value only after it has checked it against the seal.** The sealed content repeats the caller's intent. The agent runs the gateway's own shaping function on that intent, so a cleartext limit is at or below the caller's, and every body the gateway passes today passes sealed while the gateway and the agent run the same shaping rules. A change to them ships in an agent release first. A named model must match, and the agent refuses a call that fails a check.
5. **A box's identity key is made on the producer's computer.** The private half leaves that computer in no request. The gateway records the public half at the browser-confirmed enrollment, in its own column, outside the card. An enrolled box binds a key with its owner key and without re-enrollment; the design note's decision 5 asks whether an operator's one-time code may stand in for a lost owner key. A box token alone never replaces a recorded key. A software key is accepted for sealing and for no owner-level act, which keeps the hardware rule of issue #117. The identity key signs one certificate that holds every current sealing key. The key's type is the design note's decision 3, which turns on whether the hardware key of issue #117 becomes the identity key.
6. **A consumer can pin a box key without the gateway.** The agent prints a share string with the key's fingerprint and a checksum, and the producer passes it on any channel. The consumer's client sends no sealable call in the clear on its own, it can limit a call to the boxes the consumer pinned, and it can name a box for each call.
7. **The site says what is true at each stage.** The key notice names the gateway as well as the producer. A test sends a canary through every path and scans the database file, its write-ahead log, a backup copy and the gateway's log. A sentence about sealing appears on a page once its stage has shipped.
8. **Published work is copied where it covers a part.** The answer key follows RFC 9458. The sealed stream and its end mark follow the chunked Oblivious HTTP draft. Suites carry their registered HPKE identifiers. The record of key changes is a Merkle log with a C2SP checkpoint, built so outside witnesses can sign it. The shape of the envelope is this project's own, since the checks found no published standard for sealing some fields of a body while a relay shapes the rest. The design note lists each part with its source and that source's status.

Follow-up records settle the rest when their stage starts: release signing as the gates design specifies it, the envelope with its suites and padding, key rotation and loss, the record of key changes and its witnesses, sealed media, sealed rooms, count integrity, receipts, content safety and planner nodes.

## Consequences

- A consumer who pins a box from a share string and calls that box by name gets a call whose text the gateway host cannot read, as long as the client and the box's agent are builds of the published source. One person holds the gateway and the release key, so a signed build can still disclose text. The producer's computer still reads every prompt, and the notice keeps saying so. Each shipped service the checks found that hides the text from a node's owner runs the model inside attested hardware, which a volunteer's computer lacks.
- The operator keeps four ways to reach a sealed call's text: a false key served to a first-time consumer, a box of its own that the gateway picks on the unified router's address, a box key replaced through a minted owner key, and a signed build that discloses. The design note says how a consumer stays outside the first three and what makes the fourth public.
- The gateway still learns who called which box and model, when, with which limits, the token counts, and the timing and padded size of each sealed part. Limits and the ledger need the counts.
- The caller's client carries a conversation, as it does today: each call holds the earlier turns, and every box a turn is sent to reads them. Calling one pinned box by name keeps a conversation on one producer.
- Browser nodes stay on today's path: a tab has no enrollment at which a key can be recorded, and the gateway builds its answer.
- Plugin tool calls through `/mcp` stay on today's path, since the gateway checks their arguments. A sealed tool call waits for a check on the tool node.
- The messenger stays on today's path until the consumer's client serves the messenger page. The dashboard's Try it stays on today's path, since only the gateway serves the dashboard. Sealing in a page the gateway serves protects against a reader of the host and gives no protection against an operator who changes the page.
- A refusal of `integrations` or `mcp_servers` that reaches the agent waits for a slot and writes a status 400 ledger row, where today's gateway refusal takes no slot and writes no row. The client's own scan keeps that rare.
- A sealed call names at most a fixed number of boxes, so it can have fewer failover targets than an unsealed call. The client can lower that number per call, so fewer boxes can open it.
- Rooms joined by code alone stay as they are. A sealed room is a new kind with its own key.
- The agent gains work: it opens, checks, seals and re-emits each sealed answer. A second request path adds tests, which must fit the 60 second budget.
- The key notice changes, which moves the text pinned by `TestPageCopy`, the demo design, the demo plan, the security architecture page and the handout.
- Media calls stay on today's path until their stage. Sealing them changes who measures some media figures, which ADR 0014 gave to the gateway, so that step gets its own record.
- Sealing proves no token count. A bound on each reported count and a measured byte figure ship in shadow first, and any change to what ranks a box gets its own record.
- The record of key changes brings `golang.org/x/mod` into `go.mod`, and its outside witnesses depend on a network that calls itself experimental.

## Options turned down

- **Sealing the whole body behind a cleartext header.** Oblivious HTTP and Tinfoil's EHBP are published forms of it. It hides the token limits too. It moves shaping, token counts, first-token marking and attribution out of the gateway, and the ledger's counts become the agent's report. More functions change homes, against the condition Sev set.
- **A tunnel between consumer and box now.** It is the direction of issue #2, and it can build on the Headscale direction ADR 0002 keeps for production. Limits, the queue and the ledger need new homes first (issues #20, #21, #22), the host opens no UDP port today, and the box would learn the caller's address. The identity key decided here signs the transport key there.
- **A key in the card.** Each opening hello replaces the card whole, so anyone with a copy of the box token could replace the key.
- **A statement alone.** It is honest and leaves the host able to read. It is the first stage of this decision.
- **Sealing in the hosted page as the main form.** The gateway serves that script, so the operator can change it.
- **One file key for sealing and for owner key rotation.** A file key copies as easily as the box token, which is the case the ruling in issue #117 closed. A hardware key that becomes the identity key may serve both, which is the design note's decision 3.
- **The gateway inside an attested enclave.** The enclave would hold a key that decrypts calls, which fails the test of issue #2, and it adds trust in a cloud vendor. It stays a possible complement for the call types that cannot be sealed.
- **A hash chain for the record of key changes.** It cannot produce the proof that a log only grew, which is what an outside witness checks.
- **A quorum of boxes on each call, to check answers.** A consumer wants one answer once. BOINC's own road map de-emphasizes replication, and its newest framework leaves it unused.
