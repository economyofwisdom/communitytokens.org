# 0052. Relay OpenAI embeddings as a capability of its own

## Status

Proposed

## Context

`ct-gateway` and `ct-agent` relay chat, images, speech, transcriptions and
videos (ADR 0011), each a capability a producer can leave out with
`--allow-endpoints` (ADR 0012). Both answered 404 to `POST /v1/embeddings`.
Issue #170 asks for it: Ollama, vLLM, llama-server, LM Studio and Pumas
Library serve embedding models on that route, and an embedding model runs on
a CPU or a small GPU that no chat model fits.

Two facts shape the design:

1. Ollama serves `/v1/embeddings` on every install, but only an embedding
   model answers it. Its `/api/show` says which: an embedding model lists the
   capability `embedding`, a chat model `completion`. Other OpenAI-compatible
   servers mount the route or not, which the endpoint probes already read.
   Pumas Library says what each model does in its `/v1/models` entries:
   `chat` in `capabilities`, and `text_embedding` in `capabilities` and
   `operations`.
2. An embeddings answer holds a vector per input. A batch of 2,048 inputs at
   1,024 dimensions is about 30 MB of JSON, past the 1 MiB the meter buffers,
   and the usage report comes after the vectors.

## Decision

- **The route.** Box hosts and the unified `/v1` (ADR 0016) relay
  `POST /v1/embeddings`. The gateway checks the body before the queue: a JSON
  object within `MaxBody` (1 MiB) naming a shared model once as `model`, and
  an `input` spelled exactly so that is a string or an array of 1 to
  `MaxEmbeddingInputs` (2,048, OpenAI's own limit) items. An array of numbers
  is one input as token ids. The body goes to the engine unchanged, so
  `encoding_format` and `dimensions` pass through. The answer goes out as
  `application/json` whatever type the agent names.
- **The capability.** `embeddings` joins `proto.Card.Capabilities`, the
  `--allow-endpoints` names and the `/mcp` capability filter. The agent's
  relay refuses it with 404 when the producer's list leaves it out, as for
  every endpoint. A producer who passed no `--allow-endpoints` shares it once
  the engine serves it, as with each capability before it.
- **What a model declares.** `proto.Model` gains `capabilities`
  (`omitempty`): the capabilities the engine declares for that model, of
  `chat` and `embeddings`. Detection reads Ollama's `/api/show` capabilities
  (`completion` for chat, `embedding`) and, from any OpenAI-shaped server,
  each `/v1/models` entry's `capabilities` and `operations` (`chat`,
  `embeddings`, `embedding`, `text_embedding`). A field of another shape is
  ignored, and the rest of the list reads as before.
- **What a box advertises.** The card's `Capabilities` is the probe's answer
  plus what the shared models declare, cut to the allowlist. On Ollama the
  probe answers chat alone, so an Ollama box advertises `embeddings` when it
  shares an embedding model. When every shared model declares what it does and
  none declares chat, chat is left out: a box that shares EmbeddingGemma alone
  advertises `embeddings` alone. A rescan that changes the shared models works
  the card's capabilities out again (ADR 0030).
- **Counting.** A call counts against the key's limits (ADR 0039) and takes a
  box slot. Its ledger row holds the engine's `prompt_tokens`, no completion
  count and no media kind. For an answer past the meter's buffer, the meter
  keeps the answer's last 4 KiB and reads the usage report there.
- **Routing "auto".** The unified router sends an embeddings call only to a
  box whose card advertises `embeddings`. For `model: "auto"` it takes a
  model the card says embeds, then one whose name matches the embedding
  pattern (`embed`, `minilm`, `bge`, `e5`, `gte`), then the first. Chat
  `auto` passes over a model the card says only embeds.
- **Pages.** An embeddings-only box shows no modality sticker, since none
  exists for embeddings yet; it shows no text sticker either. The messenger
  names the capability on a box and offers no embeddings action.
- **Keep-alive.** The agent sends Ollama no keep-alive refresh after an
  embeddings call: the refresh, `POST /api/generate`, refuses an embedding
  model.
- `ct-agent` 0.1.18 relays the route and reports the capability.

## Consequences

- A producer can share an embedding model from any engine that serves
  `/v1/embeddings`, and an older agent's box keeps answering the route with
  404, as before.
- Input text and vectors stay out of the database and the logs (definition of
  done, item 5): the gateway holds the answer in memory to read its usage, as
  it does for chat.
- The ledger counts embeddings as tokens. A batch answer whose usage report
  is not in its last 4 KiB gets no token count, and its row stays empty.
- On Ollama an embedding model unloads after Ollama's own 5-minute default
  once calls stop, since the OpenAI route takes no keep-alive.
- `ct-agent` 0.1.17 and older agents never report `embeddings`, so a card from
  them keeps its capabilities as before.

## Options turned down

- **Advertising embeddings on every Ollama box.** Ollama mounts the route on
  every install, but a box with chat models alone would then take embeddings
  calls that its engine refuses.
- **A media unit for embeddings.** Embedding models report tokens, as chat
  does; a unit of their own (ADR 0014) would put an estimate where a measured
  count exists.
- **Rewriting the body.** Capping or dropping inputs on the gateway would
  change what the caller asked for; the gateway refuses a batch past the cap
  with its reason.
