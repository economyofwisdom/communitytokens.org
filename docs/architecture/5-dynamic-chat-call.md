# Dynamic view: one streamed chat call

A message to a shared model goes to the Community Tokens server, which passes it down a connection that the producer's laptop opened to the server earlier. The laptop's own model writes the answer, and each piece comes back along that connection and on to the person as it is written, while the server counts the call in a public ledger. The diagrams below follow that path, then the person who presses Stop partway through, then the laptop that goes to sleep.

This is the C4 dynamic view. It puts the containers from [2-containers.md](2-containers.md) and the components from [3-components-gateway.md](3-components-gateway.md) and [3-components-agent.md](3-components-agent.md) in the order they act for one call. How the laptop's connection came to be open is in [5-dynamic-enrollment.md](5-dynamic-enrollment.md); the limits and what stays private are in [6-security-privacy-and-limits.md](6-security-privacy-and-limits.md). The set starts at [README.md](README.md).

## How the laptop takes part

`ct-agent` makes every connection itself, and a chat call reaches the laptop over one of them:

| # | Mechanism | Code |
|---|---|---|
| 1 | We haven't found a listening socket in the agent's code: a search of `cmd/ct-agent`, `internal/agent`, `internal/engine`, `internal/hw` and `internal/proto` for `net.Listen`, `ListenAndServe` and `Serve(` outside tests finds none. | search run on commit `9517bad` |
| 2 | `ct-agent run` dials one WebSocket out to `wss://communitytokens.org/agent/connect`, with `Authorization: Bearer` and the box token, and `User-Agent: ct-agent/<version>`. | `internal/agent/agent.go:1322-1329` |
| 3 | Caddy terminates TLS for the apex and proxies the upgrade to the gateway on `127.0.0.1:8080`, where the route `/agent/connect` belongs to the hub. | `deploy/Caddyfile:38-42`, `internal/gateway/api.go:158` |
| 4 | The agent sends `hello` with its card; the hub answers `welcome`. From then on the box shows online. | `internal/agent/agent.go:1346-1358`, `internal/gateway/hub.go:453-474` |
| 5 | The gateway pushes each chat call down that WebSocket as a `req` frame. The agent calls the engine on a loopback address and streams `head`, `body` and `end` frames back up the same WebSocket. | `internal/gateway/hub.go:684-685`, `internal/agent/agent.go:1437-1453`, `internal/agent/agent.go:1796-1833` |
| 6 | The engine client's dialer connects only to loopback IP addresses, uses no proxy and follows no redirect, so a relayed call reaches the engine on that computer and nowhere else. | `internal/agent/agent.go:281-295` |
| 7 | Each frame is one WebSocket text message of JSON; bodies travel base64-encoded in the `b` field. | `internal/proto/frame.go:20-30`, `internal/proto/frame.go:270-279` |

## Where the call goes

Step 0 happens when `ct-agent run` starts, and again after every disconnect or failed dial once the reconnect delay has passed, as steps 18 to 27 of [the laptop that goes to sleep](#the-laptop-that-goes-to-sleep) show (`internal/agent/agent.go:1208-1253`, `internal/agent/agent.go:1320-1330`). Steps 1 to 11 happen for every call.

```mermaid
flowchart LR
    subgraph device ["Consumer device"]
        consumer["Consumer: messenger, dashboard Try it, curl or an OpenAI SDK"]
    end
    subgraph host ["AWS EC2 host"]
        caddy["Caddy: TLS on port 443"]
        subgraph gw ["ct-gateway process"]
            proxy["Proxy: checks, shaping, SSE relay"]
            hub["Hub: slots, frames, heartbeat"]
        end
        db[("SQLite: usage and events")]
    end
    subgraph laptop ["Producer computer"]
        agent["ct-agent"]
        ollama["Ollama on 127.0.0.1:11434"]
    end
    agent ==>|"0: WebSocket dialled out to /agent/connect"| caddy
    caddy ==>|"0: upgrade passed to the hub"| hub
    consumer -->|"1: POST /v1/chat/completions"| caddy
    caddy -->|"2: HTTP to 127.0.0.1:8080"| proxy
    proxy -->|"3: Do: slot, then req"| hub
    hub -->|"4: req frame on the step 0 WebSocket"| agent
    agent -->|"5: HTTP on loopback"| ollama
    ollama -.->|"6: answer as it is written"| agent
    agent -.->|"7: head, body and end frames"| hub
    hub -.->|"8: pieces in order"| proxy
    proxy -.->|"9: SSE, flushed per piece"| caddy
    caddy -.->|"10: SSE"| consumer
    proxy -->|"11: one usage row, counts and timings"| db
    classDef ext fill:#ececec,stroke:#6b6b6b,color:#1c1814
    classDef store fill:#fbf1d9,stroke:#9a7a1c,color:#1c1814
    class consumer,ollama ext
    class db store
```

Grey marks the external systems at each end: the consumer's client and the producer's engine. The yellow cylinder is the data store. Frames in steps 4 and 7 pass through Caddy on the step 0 WebSocket.

## One streamed chat call

```mermaid
sequenceDiagram
    autonumber
    participant consumer as Consumer
    participant caddy as Caddy
    participant proxy as Gateway proxy
    participant hub as Gateway hub
    participant agent as ct-agent
    participant ollama as Ollama
    participant ledger as Ledger (SQLite)

    Note over hub,agent: Open before the call: the WebSocket ct-agent dialled out.<br/>Its frames pass through Caddy, which these arrows leave out.
    consumer->>caddy: POST {box}.communitytokens.org/v1/chat/completions<br/>Bearer key, stream true
    Note right of caddy: First visit to a box name: Caddy asks the gateway's<br/>internal tls-ask, then gets a certificate
    caddy->>proxy: reverse proxy to 127.0.0.1:8080, flush_interval -1
    proxy->>proxy: box name, route, key, rate limit, box enabled and online
    proxy->>proxy: read the answer cap (at most once in 2 s), shape the body:<br/>max_tokens at most the cap, include_usage true
    proxy->>hub: Do(box, owner, req)
    hub->>hub: take one of 2 slots, or wait in line up to 90 s
    hub->>agent: req frame: id, POST, /v1/chat/completions, shaped body
    agent->>agent: goroutine for this id, model shared?
    agent->>ollama: POST /api/chat with think false (native)<br/>or POST /v1/chat/completions (passthrough, and any chat<br/>the native chat cannot carry whole)
    ollama-->>agent: answer streams as it is generated
    agent->>hub: head frame: status 200, text/event-stream
    agent->>hub: body frame: first piece
    hub-->>proxy: Do returns: head and first body within 5 min (streamed)
    proxy-->>caddy: 200 text/event-stream, headers flushed
    caddy-->>consumer: headers passed on at once
    loop each piece, starting with the one from step 12
        hub-->>proxy: Stream.Next returns the piece
        proxy-->>caddy: meter reads it, then write and flush, within 30 s
        caddy-->>consumer: SSE event passed on at once
        agent->>hub: next body frame
    end
    Note over agent,ollama: The last pieces carry the usage report<br/>and data: [DONE]
    agent->>hub: end frame
    Note over agent: Terminal line: request done, status, token counts, seconds
    hub-->>proxy: Stream.Next returns EOF
    proxy->>hub: Stream.Close: slot freed, no cancel needed
    proxy->>ledger: one usage row and one call event
    proxy-->>caddy: response complete
    caddy-->>consumer: response complete
```

| Step | What happens | Code |
|---|---|---|
| 1 | The consumer's client sends the call with its key in `Authorization: Bearer`. The messenger, the dashboard's Try it, and the curl and Python examples the landing page writes all ask for `stream: true`. | `web/chat/messenger.js:4666-4672`, `web/dashboard.js:1480-1486`, `web/app.js:509-532` |
| Note | On the first visit to a box name, Caddy asks `http://127.0.0.1:8081/internal/tls-ask` and gets a certificate on demand; the gateway answers 200 only for the apex, `www` and enrolled boxes. The live test measured 4.94 s for that first call. | `deploy/Caddyfile:10-14`, `deploy/Caddyfile:49-53`, `internal/gateway/api.go:324-347`, `docs/demo/test-log.md:22` |
| 2 | Caddy's box-host block proxies to the gateway's public listener with `flush_interval -1`. A POST on a box host goes to the proxy. | `deploy/Caddyfile:49-57`, `internal/gateway/api.go:179-185` |
| 3 | Checks in order: box name from the host (404 `unknown box`), route (404), key found by its SHA-256 and enabled (401 `invalid key`), 120 calls a minute and 2000 a day per key by default (429 `rate limit`), box row (404), box enabled (503), box online in the hub (503 `box offline`, which writes a ledger row). | `internal/gateway/proxy.go:251-320` |
| 4 | `ShapeRequest`: the body is a JSON object of at most 1 MiB, names `model` once and the model is shared; `max_tokens` stays when it is 1 to the answer cap and is set to the cap otherwise (the cap is the `max_tokens` setting, 1 to 32768 and 4096 while `admin max-tokens` has set none, which the proxy reads from the database at most once in 2 s; a failed read is 500 `internal error`); `n` becomes 1 when sent; `stream_options.include_usage` becomes true; the model's `{"think":false}` is merged when the caller set neither `think` nor `reasoning_effort`. | `internal/gateway/proxy.go:326-348`, `internal/gateway/proxy.go:29-36`, `internal/gateway/proxy.go:97-121`, `internal/gateway/proxy.go:902-1018` |
| 5 | The proxy builds the `req` frame and hands it to the hub. `owner` is true when the key is this box's owner key. | `internal/gateway/proxy.go:404-405`, `:351`, `internal/gateway/proxy.go:513` |
| 6 | Two calls run at once per box. When both slots are busy the call waits in a list of up to 20, owners ahead of consumers, for up to 90 s, then gets 429 `box busy`. | `internal/gateway/hub.go:108`, `internal/gateway/hub.go:540-611` |
| 7 | The hub gives the call a new id, starts the 10 minute Total timer and writes the frame with a 10 s deadline (a failed write is 503 `box went offline`). The frame carries the method, path, `Content-Type` and shaped body; the consumer's key and other headers stay at the gateway. | `internal/gateway/hub.go:662-689`, `internal/gateway/proxy.go:404-405` |
| 8 | The agent starts a goroutine and keeps its cancel function under the id, then checks the body again: a JSON object, `model` named once, the model shared. A refusal goes back as `head`, `body`, `end` with status 400. | `internal/agent/agent.go:1437-1453`, `internal/agent/agent.go:1719-1742` |
| 9 | An Ollama model whose card turns thinking off takes the native path when Ollama passed the native chat check at start-up and the body holds only fields the native chat carries: the agent rebuilds the body for `POST /api/chat` with `think: false`, `keep_alive` and, when the model's Modelfile sets one, `num_ctx`. Every other shared model, those on LM Studio, vLLM and llama-server included, goes to `POST /v1/chat/completions` byte for byte, and so does a native model's chat whose body carries `tools`, `response_format`, a `think` or `reasoning_effort` of the caller's, an image part or another field the native chat would drop, with the model's thinking left on. | `internal/agent/agent.go:1147-1164`, `internal/agent/agent.go:1730-1742`, `internal/agent/ollama_native.go:59-138`, `internal/agent/ollama_native.go:470-478`, `internal/agent/ollama_native.go:551-571`, `internal/engine/engine.go:22-25` |
| 10 | Ollama streams NDJSON lines on `/api/chat`, or SSE on `/v1/chat/completions`. | `internal/agent/ollama_native.go:664-666`, `internal/agent/agent.go:1810-1813` |
| 11 | `head` carries the engine's status and `Content-Type`. For a streamed call on the native path, a 200 from the engine goes out as 200 `text/event-stream`. | `internal/agent/agent.go:1802-1806`, `internal/agent/ollama_native.go:622`, `internal/agent/ollama_native.go:660` |
| 12 | `body` carries up to 32 KiB of what the engine sent (passthrough) or one translated SSE event (native). | `internal/agent/agent.go:1811-1820`, `internal/agent/ollama_native.go:663` |
| 13 | `Do` returns once a head and a first body have arrived. For a streamed call, 5 minutes without them is 504 `box timed out`. A batch call's first body is the whole answer, so it waits up to the 10 minute Total (ADR 0010). | `internal/gateway/hub.go:690-712` |
| 14 | The proxy keeps the head's status, keeps `Content-Type` only when it is JSON or SSE (anything else goes out as JSON), adds `Cache-Control: no-cache` for SSE, then writes and flushes the headers, within a 30 s write deadline that every later write and flush gets too (`Proxy.WriteTimeout`). | `internal/gateway/proxy.go:528-588`, `internal/gateway/proxy.go:66-68`, `internal/gateway/proxy.go:164` |
| 15 | Caddy passes the headers on at once. | `deploy/Caddyfile:54-56` |
| 16 | `Stream.Next` returns the buffered pieces in order. | `internal/gateway/hub.go:791-817` |
| 17 | The meter reads each `data:` line before the write: the first piece with content or reasoning sets the first-token time, and the last `usage` object sets the token counts. The proxy then writes and flushes the piece within the 30 s deadline; a consumer who stops reading fails that write, which ends the call as a departure (status 499) and frees the slot. | `internal/gateway/proxy.go:601-604`, `internal/gateway/proxy.go:694-761` |
| 18 | Caddy flushes each piece to the consumer. | `deploy/Caddyfile:54-56` |
| 19 | The agent sends the next piece. The hub holds up to 8 MiB for a consumer who reads slowly, then fails the call with 502 `consumer too slow`. | `internal/gateway/hub.go:757-766` |
| Note | The native path writes the finish, usage and `data: [DONE]` events itself; the passthrough relays the engine's own. The gateway asked for the usage report at step 4. | `internal/agent/ollama_native.go:693-699`, `internal/gateway/proxy.go:977-988` |
| 20 | `end` follows the engine's last byte. The agent's terminal prints the request number, status, token counts and seconds, and prints no prompt or answer text. After a call through the passthrough on Ollama with a 2xx answer, the agent then sends Ollama its own `POST /api/generate` with the model and `keep_alive` and no prompt, at most once per model in half the keep-alive, so the model stays loaded for `--keep-alive` as after a native chat ([3-components-agent.md](3-components-agent.md#keeping-a-model-loaded)). | `internal/agent/agent.go:1821-1833`, `internal/agent/ollama_native.go:577-585`, `internal/agent/ollama_native.go:699-700`, `internal/agent/agent.go:1921-1933`, `internal/agent/keepalive.go:70-98` |
| 21 | `Stream.Next` returns `io.EOF`, which ends the relay loop. | `internal/gateway/hub.go:802-808`, `internal/gateway/proxy.go:588-589` |
| 22 | `Stream.Close` stops the Total timer, removes the stream and hands the slot to the first waiter. The agent has ended the request, so no `cancel` goes out. | `internal/gateway/hub.go:821-838`, `internal/gateway/proxy.go:526` |
| 23 | One `usage` row: id, arrival time, box, key id, model, prompt and completion tokens (NULL without a usage report, and for a count outside 0 to 10,000,000, which only a modified agent or another server on the engine port could send), time to first token counted from arrival so it includes the queue, duration, status and test flag. The same transaction writes a `call` event. The ledger keeps no prompt or answer text. | `internal/gateway/proxy.go:353`, `internal/gateway/proxy.go:462-483`, `internal/store/store.go:380-396` |
| 24, 25 | The handler returns and the response closes. | `internal/gateway/proxy.go:351-358` |

Measured on production on 11 December 2026: the first streamed token reached the gateway's ledger in 0.10 to 0.92 s and curl on the test laptop in 0.37 to 1.19 s (`docs/demo/test-log.md:15-16`, `docs/demo/test-log.md:68-69`). `qwen4:35b-a3b`, loaded cold, took 11.35 s to its first token in the browser walk (`docs/demo/test-log.md:39`).

### When an answer reaches the cap

The answer cap is one setting for the whole site: `max_tokens` in the `settings` table, which `ct-gateway admin max-tokens N` writes (1 to 32768; 4096 while none is set). The proxy reads it at most once every 2 s, so a change applies within 2 s without a restart (`internal/gateway/proxy.go:97-121`, `internal/gateway/admin.go:128-142`). The messenger learns the cap from `/api/site` on the apex, which it asks every 10 s, and from `/_/status` on a box host, which it asks every 2 s (`internal/gateway/api.go:1222-1235`, `internal/gateway/messenger.go:58-68`, `web/chat/messenger.js:70-71`, `:529-531`, `:5465-5480`).

When an answer ends with the engine's `finish_reason` `length`, or with completion tokens equal to the cap, the messenger puts a line under it, "This answer stopped at the 4,096-token limit.", which names the cap it last heard, and a Continue button. Continue sends "Continue from where you stopped." as the next message, with the cut answer still in the conversation; the button goes once it is used or any other message is sent. Once a conversation's prompt and answer tokens reach 80% of the model's context from its card, the messenger adds a second line, once per conversation: "This conversation is near the model's 32,768-token context." The line needs the engine's usage report, and says nothing without one (`web/chat/messenger.js:4391-4403`, `:4876-4887`).

### What the consumer gets when the relay fails

| Error | Status | Text the consumer sees | Raised at |
|---|---|---|---|
| Both slots busy past 90 s, or the wait list full | 429 | `box busy` | `internal/gateway/hub.go:565`, `internal/gateway/hub.go:589` |
| Box has no connection | 503 | `box offline` | `internal/gateway/proxy.go:314-315`, `internal/gateway/hub.go:544`, `internal/gateway/hub.go:665` |
| Connection lost during the call | 503 | `box went offline` | `internal/gateway/hub.go:490`, `internal/gateway/hub.go:688` |
| First byte or Total timer fired | 504 | `box timed out` | `internal/gateway/hub.go:672`, `internal/gateway/hub.go:709` |
| Agent sent an `error` frame, a body before its head, or `end` before its head | 502 | `box error: <message>` | `internal/gateway/hub.go:34-42`, `internal/gateway/hub.go:698-703`, `internal/gateway/hub.go:759-770` |
| Over 8 MiB held for a slow reader | 502 | `consumer too slow` | `internal/gateway/hub.go:761-762` |
| Consumer left, or a write to the consumer took over 30 s | 499, ledger only | none, the consumer is gone | `internal/gateway/proxy.go:217-218`, `internal/gateway/proxy.go:563-585` |

Before the first body these go out as a JSON error with that status. Once the headers have gone out, the proxy ends an SSE stream with the event `data: {"error":{"message":"<text>"}}`, and cuts a JSON answer off so a partial body cannot look complete; either way the ledger records the error's status (`internal/gateway/proxy.go:207-223`, `internal/gateway/proxy.go:355-357`, `internal/gateway/proxy.go:591-599`).

## The consumer who leaves mid-answer

```mermaid
sequenceDiagram
    autonumber
    participant consumer as Consumer
    participant caddy as Caddy
    participant proxy as Gateway proxy
    participant hub as Gateway hub
    participant agent as ct-agent
    participant ollama as Ollama
    participant ledger as Ledger (SQLite)

    Note over consumer,ollama: The answer is streaming, as in steps 16 to 19 above
    consumer->>consumer: Stop pressed: AbortController.abort()
    consumer-xcaddy: connection or HTTP/2 stream closes
    Note over consumer: The messenger keeps the partial answer and shows "Stopped."
    caddy-xproxy: upstream request ends, request context cancelled
    proxy->>proxy: relay loop: Stream.Next returns the context error, status 499
    proxy->>hub: Stream.Close: Total timer stopped, slot to the first waiter
    par at the same time
        hub->>agent: cancel frame with the id, 10 s send deadline
    and
        proxy->>ledger: usage row, status 499
    end
    agent->>agent: the cancel function kept for that id runs
    agent-xollama: engine request aborted, connection closed
    agent->>agent: prints request N cancelled, sends no error frame
    opt a body frame was already on its way
        agent->>hub: body frame for that id
        hub->>hub: dropped, since no stream holds that id
    end
```

| Step | What happens | Code |
|---|---|---|
| 1 | The messenger's Stop button aborts the fetch, and so does the dashboard's Try it form when it is submitted again while its call runs. A curl or SDK client leaves by ending its process or closing the connection. | `web/chat/messenger.js:4543`, `web/chat/messenger.js:5404-5408`, `web/dashboard.js:1154-1161` |
| 2 | The browser closes the connection or the HTTP/2 stream. | browser behaviour |
| Note | The messenger keeps any partial answer in the conversation, notes `Stopped.` or `Stopped before the first token.`, and asks for the slot count again at once. | `web/chat/messenger.js:4746-4756`, `web/chat/messenger.js:4893` |
| 3 | Caddy ends its upstream request, which ends the gateway's request context. This rests on Caddy and Go's `net/http`; the Caddyfile configures a plain `reverse_proxy`. | `deploy/Caddyfile:54-56` |
| 4 | `Stream.Next` returns the context error, or the next write fails; either way the status is 499. | `internal/gateway/hub.go:810-815`, `internal/gateway/proxy.go:591-594`, `internal/gateway/proxy.go:603`, `internal/gateway/proxy.go:217-218` |
| 5 | The deferred `Stream.Close` stops the Total timer, removes the stream and frees the slot at once, to the first waiter when there is one. | `internal/gateway/proxy.go:526`, `internal/gateway/hub.go:821-834` |
| 6 | The agent has not ended the request, so `Close` sends `{"t":"cancel","id":N}` from a goroutine, with the hub's 10 s send deadline. | `internal/gateway/hub.go:827`, `internal/gateway/hub.go:835-837`, `internal/gateway/hub.go:360-362`, `internal/gateway/wsconn.go:193-216` |
| 7 | The ledger row records 499. It keeps the first-token time when one arrived; the token counts stay NULL unless the usage event had arrived, and that event comes at the end of a stream. | `internal/gateway/proxy.go:353`, `internal/gateway/proxy.go:465-483` |
| 8 | The agent finds the cancel function stored under that id and calls it. | `internal/agent/agent.go:1454-1460` |
| 9 | The engine request's context ends, and the deferred close shuts the engine connection. The code comment says this ends the generation; that part rests on Ollama. | `internal/agent/agent.go:1801`, `internal/agent/ollama_native.go:576` |
| 10 | The failed read reaches `fail`, which sees the cancelled context, prints `request N cancelled` and sends no `error` frame. | `internal/agent/agent.go:1679-1684` |
| 11, 12 | A frame still arriving for that id finds no stream and is dropped. | `internal/gateway/hub.go:393-400` |

Tests: the agent sees `cancel` and the slot frees within 2 s (`TestCancelFreesSlot`, `internal/gateway/hub_test.go:571`); the ledger records 499 mid-stream and 200 after `[DONE]` (`TestLedgerWhenTheConsumerLeaves`, `internal/gateway/proxy_test.go:549`); the agent side is `TestStreamsAndCancels` (`internal/agent/agent_test.go:812`).

The consumer can also leave earlier:

| Where the call was | What happens | Reaches the agent | Ledger | Code |
|---|---|---|---|---|
| Waiting for a slot | removed from the wait list | none | 499, no counts | `internal/gateway/hub.go:590-591`, `internal/gateway/hub.go:607-611`, `internal/gateway/proxy.go:514-519` |
| `req` sent, first body not yet back | `Do` sees the context end and closes the stream | `cancel` | 499 | `internal/gateway/hub.go:710-712`, `internal/gateway/hub.go:835-837` |
| Streaming | the diagram above | `cancel` | 499 | as above |

The gateway sends `cancel` on its own when the First byte or Total timer fires and when a slow consumer passes 8 MiB (`internal/gateway/hub.go:672`, `internal/gateway/hub.go:708-709`, `internal/gateway/hub.go:761-762`, `internal/gateway/hub.go:827-837`).

## The laptop that goes to sleep

```mermaid
sequenceDiagram
    autonumber
    participant consumer as Consumer
    participant proxy as Gateway proxy
    participant hub as Gateway hub
    participant store as SQLite
    participant agent as ct-agent

    Note over consumer,agent: Caddy carries every arrow to and from the gateway, left out here for room
    loop every 15 s while the laptop is awake
        hub->>agent: ping
        agent-->>hub: pong
        agent->>hub: ping
        hub-->>agent: pong
    end
    Note over agent: The laptop sleeps: ct-agent sends and reads nothing
    hub-xagent: pings every 15 s go unanswered
    Note over hub: For up to 45 s the card still shows online
    consumer->>proxy: chat call in that window
    proxy->>hub: Do: slot taken
    hub-xagent: req frame, unanswered
    hub->>hub: 45 s since the last frame: close the socket, reason no heartbeat
    hub->>hub: read loop ends, box marked offline
    hub-->>proxy: open streams fail: box went offline
    proxy->>store: usage row, status 503
    proxy-->>consumer: 503 box went offline
    hub->>store: connection row closed, box_offline event
    consumer->>proxy: next chat call
    proxy->>store: usage row, status 503, empty model
    proxy-->>consumer: 503 box offline
    Note over agent: The laptop wakes
    agent->>agent: read fails on the closed connection, or the silence check closes it
    agent->>agent: engine calls cancelled, then wait 1 s before dialling
    agent->>hub: dial wss://communitytokens.org/agent/connect with the box token
    hub->>hub: token hash known, box enabled, WebSocket accepted
    agent->>hub: hello with the card
    hub->>store: card saved in boxes.card_json
    hub-->>agent: welcome with the box name
    hub->>store: connection row opened, box_online event
    hub->>hub: box marked online
    agent->>agent: prints connected: the box is online, sharing its models
```

| Step | What happens | Code |
|---|---|---|
| 1 to 4 | Each side sends `ping` every 15 s and answers a `ping` with `pong`, one outstanding at a time. Any frame received, of any type, counts as a sign of life. The heartbeat is these JSON frames: we haven't found a WebSocket control ping (`.Ping(`) in `internal/` or `cmd/`. | `internal/gateway/hub.go:511-512`, `internal/gateway/wsconn.go:218-227`, `internal/gateway/hub.go:481`, `internal/gateway/wsconn.go:266`, `internal/agent/agent.go:1404-1408`, `internal/agent/agent.go:1428-1436` |
| 5 | The gateway keeps pinging on its 15 s schedule, and the pings get no answer. | `internal/gateway/wsconn.go:241-270`, `internal/gateway/hub.go:522-537` |
| 6 to 8 | A call in this window takes a slot and its `req` goes to a connection that cannot answer. It waits for its first body until the close at step 9. The live test sent no call in this window. | `internal/gateway/hub.go:657-712`, `docs/demo/test-log.md:88` |
| 9 | The gateway's heartbeat waits the smaller of 15 s and the time left until 45 s of silence. At 45 s it closes the socket with the reason `no heartbeat`. | `internal/gateway/wsconn.go:244-257` |
| 10 | The hub's read loop ends and the box's connection is cleared, so the box shows offline. The gateway logs `box <name>: connection closed after <time up>: <reason>`. The reason is the hub's own when the hub closed the socket: `no heartbeat`, a send past the 10 s send timeout, a newer connection on the same box token, a disabled, released or re-enrolled box, Confirm, or shutdown. Otherwise it is how the agent's side ended: the agent's close frame and its status (`StatusNormalClosure` on Ctrl-C; from agent 0.1.3, `StatusGoingAway` when its own heartbeat ends the connection, and the agent's own output names why), or a connection that ended without one (the agent's process ended, a write timed out, or the network cut it), or a frame the gateway cannot read. The line carries no text the agent sent: the close frame's text and a read error's detail stay out of the log. | `wsConn.closeReason` in `internal/gateway/wsconn.go` |
| 11 | Every open stream on that connection fails with `box went offline`. | `internal/gateway/hub.go:490`, `internal/gateway/hub.go:402-412` |
| 12, 13 | The proxy writes the ledger row with 503 and answers 503 `box went offline` as JSON, since no head had arrived. A call that was already streaming gets the final SSE error event instead. | `internal/gateway/proxy.go:213-214`, `internal/gateway/proxy.go:351-353`, `internal/gateway/proxy.go:514-519`, `internal/gateway/proxy.go:591-599` |
| 14 | `CloseConnection` sets `disconnected_at` and, when no other row is open for the box, writes a `box_offline` event. | `internal/gateway/hub.go:492-494`, `internal/store/store.go:357-385` |
| 15 to 17 | A new call finds the box offline before shaping: 503 `box offline`, with a ledger row whose model is empty. The card shows `offline` with the disconnect time as last seen, and the messenger shows `<box> is offline`; a status read that has not finished within 5 seconds counts as failed (`READ_TIMEOUT`), so a phone that leaves the Wi-Fi shows a failed check in the status bar within seconds. | `internal/gateway/proxy.go:314-319`, `internal/gateway/api.go:862`, `internal/gateway/api.go:868-877`, `web/chat/messenger.js:74`, `:708`, `:751-761` |
| 18 | On wake, a read on the closed connection fails, or the agent's own check finds 45 s or more since the last frame. That check runs every 15 s, so it closes at the first check at or after 45 s, with a close frame that says so. | `internal/agent/agent.go:1396-1403`, `internal/agent/agent.go:1423-1425` |
| 19 | The agent cancels every engine call and waits for them to return. The connection lasted more than 15 s past its welcome, so the reconnect delay starts again at 1 s; failed dials double it up to 30 s. | `internal/agent/agent.go:1463-1467`, `internal/agent/agent.go:1222-1240`, `internal/agent/agent.go:63`, `internal/agent/agent.go:73` |
| 20 | The agent dials with `Authorization: Bearer` and the box token, within 15 s. | `internal/agent/agent.go:1320-1330` |
| 21 | The hub looks up the token's SHA-256, refuses a disabled box (403) and accepts the WebSocket with a 4 MiB read limit. | `internal/gateway/hub.go:417-459` |
| 22 | The agent sends `hello` with the card it built when `run` started; the hub waits up to 10 s for it. | `internal/agent/agent.go:1346-1347`, `internal/gateway/hub.go:453-459` |
| 23 | The hub keeps the card in memory and saves it in `boxes.card_json`. | `internal/gateway/hub.go:460`, `internal/gateway/hub.go:287-317` |
| 24 | The hub sends `welcome` with the box name; the agent waits up to 10 s for it. | `internal/gateway/hub.go:461`, `internal/agent/agent.go:1348-1358` |
| 25 | `OpenConnection` inserts a `connections` row and, when no other row is open, a `box_online` event. | `internal/gateway/hub.go:464-469`, `internal/store/store.go:329-355` |
| 26 | The hub sets the box's connection, closes any older one, logs `box <name>: online` and starts the heartbeat. | `internal/gateway/hub.go:469-481` |
| 27 | The agent prints `connected: <box> is online at <address>, sharing <models>`. | `internal/agent/agent.go:1359-1361` |

Measured on production with the agent frozen by `SIGSTOP` to stand in for sleep: the card went offline after 45.1 to 45.3 s, and came back online 1.4 to 1.45 s after the process was thawed (`docs/demo/test-log.md:40-41`, `docs/demo/test-log.md:72`). A frozen process differs from a closed lid. Whether the agent's silence check counts time asleep depends on the operating system's clock, since it measures with `time.Now` differences (`internal/agent/agent.go:1398`).

When the producer stops the agent with Ctrl-C, the WebSocket closes with the reason `ct-agent stopped` and the gateway marks the box offline when its read ends; measured at 0.16 to 0.42 s (`internal/agent/agent.go:1411-1418`, `internal/gateway/hub.go:483-490`, `docs/demo/test-log.md:17`, `docs/demo/test-log.md:43`, `docs/demo/test-log.md:70`).

A drop too short for the gateway to notice ends differently. The agent dials again while the hub still holds the old socket: the hub records the new connection first, points the box at it and closes the old socket. The box stays online throughout, the old connection's streams fail with `box went offline`, and the journal writes neither `box_offline` nor `box_online` (`internal/gateway/hub.go:464-477`, `internal/gateway/hub.go:485-494`, `internal/store/store.go:357-359`, `TestReconnectReplacesConnection` at `internal/gateway/hub_test.go:1055`).

What the agent does with each answer to its dial:

| Answer | Agent does | Code |
|---|---|---|
| 101 upgrade, then `welcome` | serves frames: the box is online | `internal/agent/agent.go:1356-1362` |
| 401 | reads its config file again, up to three times, for a new token after a re-enrollment; ends when none is there | `internal/agent/agent.go:1334-1335`, `internal/agent/agent.go:1235-1252`, `internal/agent/agent.go:1267-1302` |
| 403 | ends with `the operator has disabled <box>` | `internal/agent/agent.go:1336-1337` |
| any other status, a network error, or no `welcome` within 10 s | tries again after the reconnect delay | `internal/agent/agent.go:1339-1341`, `internal/agent/agent.go:1230-1240` |

## Frames

Every frame is one WebSocket text message holding a JSON object. Keys other than `t` are left out when empty, `b` is base64, and either side closes the connection on a frame it cannot decode. Both sides read at most 4 MiB per message (`internal/proto/frame.go:20-30`, `internal/proto/frame.go:245-289`, `internal/gateway/hub.go:46`, `internal/agent/agent.go:64`).

| Type (`t`) | Direction | Fields | When it is sent | Code |
|---|---|---|---|---|
| `hello` | agent to gateway | `card` | first frame on every connection, within 10 s of the upgrade | `internal/agent/agent.go:1347`, `internal/gateway/hub.go:453-458` |
| `hello` (later) | agent to gateway | `card` | after a rescan (a `--rescan-every` tick, every 30 s by default), when it changed the shared models; the hub replaces the card at most once every 10 s, so new calls route on the new models and calls in flight finish | `internal/agent/agent.go` (`serve`), `internal/gateway/hub.go` (`read`, `setCard`) |
| `welcome` | gateway to agent | `h.box` | after the hello is accepted and the card saved | `internal/gateway/hub.go:461` |
| `req` | gateway to agent | `id`, `m`, `p`, `h` (`Content-Type: application/json`), `b` | once per relayed chat call, after a slot is taken | `internal/gateway/proxy.go:404-405`, `internal/gateway/hub.go:684-685` |
| `head` | agent to gateway | `id`, `s`, `h` (`Content-Type`) | when the engine answers, once per request | `internal/agent/agent.go:1802-1806`, `internal/agent/ollama_native.go:660` |
| `body` | agent to gateway | `id`, `b` | passthrough: each engine read of up to 32 KiB; native: one SSE event per frame | `internal/agent/agent.go:1811-1820`, `internal/agent/ollama_native.go:663` |
| `end` | agent to gateway | `id` | after the last `body` | `internal/agent/agent.go:1829`, `internal/agent/ollama_native.go:699` |
| `error` | agent to gateway | `id`, `e` | `engine unavailable`: the engine call failed before an answer came, or on the native path the engine answered a status other than 200 and its error body could not be read. `engine stopped mid-answer`: a read of the answer failed partway; on the native path that includes an answer ending without its done line and a line over 1 MiB. `engine sent an answer ct-agent cannot read`: on the native path, a streamed line was not JSON, after the 200 `head` had gone out. Held back for a cancelled request | `internal/agent/agent.go:1679-1687`, `internal/agent/agent.go:1796-1799`, `internal/agent/agent.go:1824-1827`, `internal/agent/ollama_native.go:571-574`, `internal/agent/ollama_native.go:597-602`, `internal/agent/ollama_native.go:623-626`, `internal/agent/ollama_native.go:660`, `internal/agent/ollama_native.go:666-671`, `internal/agent/ollama_native.go:705-710`, `internal/agent/ollama_native.go:719-726`, `internal/agent/agent.go:71` |
| `cancel` | gateway to agent | `id` | `Stream.Close` while the agent has not ended the request: the consumer left, the First byte or Total timer fired, or the consumer read too slowly | `internal/gateway/hub.go:827`, `internal/gateway/hub.go:835-837` |
| `ping` | both ways | none | every 15 s from each side | `internal/gateway/hub.go:481`, `internal/gateway/wsconn.go:266`, `internal/agent/agent.go:1404` |
| `pong` | both ways | none | in answer to a `ping`, one outstanding at a time | `internal/gateway/hub.go:511-512`, `internal/gateway/wsconn.go:218-227`, `internal/agent/agent.go:1428-1436` |

The request id comes from one counter the hub shares across all boxes (`internal/gateway/hub.go:73`, `internal/gateway/hub.go:662`). The agent reads only `t` from `welcome` and ignores frame types other than `ping`, `req` and `cancel` (`internal/agent/agent.go:1356`, `internal/agent/agent.go:1427-1461`).

## Timers

| Timer | Value | Side | Counts from | When it fires | What follows | Code |
|---|---|---|---|---|---|---|
| Heartbeat | 15 s | both | the welcome, then each ping | each interval | sends `ping`; the gateway also reads the box row and closes the connection when the box was disabled, released or enrolled again | `internal/gateway/hub.go:108`, `internal/gateway/wsconn.go:258-269`, `internal/gateway/hub.go:526-537`, `internal/agent/agent.go:197-199`, `internal/agent/agent.go:1390-1410` |
| Offline | 45 s | both | the last frame received | no frame for 45 s | the gateway closes at 45 s and marks the box offline; the agent closes at its first 15 s check at or after 45 s, with the close frame `no word from the gateway for 45s`, and reconnects; open calls get 503 `box went offline` | `internal/gateway/hub.go:108-110`, `internal/gateway/wsconn.go:244-257`, `internal/agent/agent.go:200-202`, `internal/agent/agent.go:1398-1403` |
| Queue wait | 90 s | gateway | the call joining the wait list | no slot in 90 s | 429 `box busy`; nothing reaches the agent | `internal/gateway/hub.go:108`, `internal/gateway/hub.go:581`, `internal/gateway/hub.go:588-589` |
| First byte | 5 min, streamed calls only | gateway | the `req` frame being sent | no head with a first body in 5 min | 504 `box timed out`; `cancel` to the agent. A batch call waits up to Total (ADR 0010) | `internal/gateway/hub.go:108-110`, `internal/gateway/hub.go:674-677`, `internal/gateway/hub.go:708-709` |
| Total | 10 min | gateway | the `req` frame being sent; queue time is left out | the call still running at 10 minutes | the final SSE event `box timed out`, or 504 `box timed out` for a batch call with no answer yet; a ledger row with 504, and `cancel` to the agent. A batch call with no answer at 5 minutes gets the log line `box <name>: batch call <id> has had no answer for 5m0s; the 10m0s limit ends it` | `internal/gateway/hub.go:59`, `internal/gateway/hub.go:108-110`, `internal/gateway/hub.go:672`, `internal/gateway/hub.go:827-837` |

Other limits on this path:

| Limit | Value | Code |
|---|---|---|
| Frame write deadline | 10 s per frame, on both sides | `internal/gateway/hub.go:110`, `internal/gateway/hub.go:361-363`, `internal/agent/agent.go:67`, `internal/agent/agent.go:1373-1377` |
| Hello and welcome | 10 s: the gateway's wait for `hello`, and the agent's for sending `hello` and receiving `welcome` | `internal/gateway/hub.go:45`, `internal/gateway/hub.go:453-459`, `internal/agent/agent.go:66`, `internal/agent/agent.go:1346-1352` |
| Dial | 15 s | `internal/agent/agent.go:65`, `internal/agent/agent.go:1326` |
| Reconnect delay | 1 s, doubling to 30 s; back to 1 s after a connection that lasted 15 s past its welcome | `internal/agent/agent.go:63`, `internal/agent/agent.go:73`, `internal/agent/agent.go:1222-1234` |
| Slots and wait list | 2 running and 20 waiting per box | `internal/gateway/hub.go:108` |
| Body held for a slow reader | 8 MiB per call, then 502 `consumer too slow` | `internal/gateway/hub.go:47`, `internal/gateway/hub.go:761-762` |
| Rate limit | 120 chat calls a minute and 2000 a day per key by default, changed live by `ct-gateway admin rate-limit`, counted in memory | `internal/gateway/proxy.go:163`, `internal/gateway/proxy.go:226-235`, `internal/gateway/ratewindow.go:22-44` |
| Request body and `max_tokens` | 1 MiB, and the answer cap: 4096 until `admin max-tokens` sets another, from 1 to 32768, read at most once in 2 s | `internal/gateway/proxy.go:29-36`, `internal/gateway/proxy.go:97-121` |
| Write to the consumer | 30 s for each write and flush of a relayed answer | `internal/gateway/proxy.go:66-68`, `internal/gateway/proxy.go:164`, `internal/gateway/proxy.go:563-585` |
| Gateway HTTP server | write timeout left at zero, so an answer can stream for its 10 minutes; the relay sets a 30 s deadline for each write itself | `cmd/ct-gateway/main.go:209-212` |

## Source of truth

- `deploy/Caddyfile`
- `cmd/ct-gateway/main.go`
- `internal/gateway/api.go`
- `internal/gateway/proxy.go`
- `internal/gateway/hub.go`
- `internal/store/store.go`
- `internal/proto/frame.go`
- `internal/agent/agent.go`
- `internal/agent/ollama_native.go`
- `internal/engine/engine.go`
- `web/chat/messenger.js`
- `web/dashboard.js`
- `web/app.js`
- `internal/gateway/hub_test.go`
- `internal/gateway/proxy_test.go`
- `internal/agent/agent_test.go`
- `docs/demo/test-log.md`
