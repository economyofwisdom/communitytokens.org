<div align="center">

<a href="https://communitytokens.org"><img src="web/img/logo.png" width="96" alt="Community Tokens logo"></a>
&nbsp;&nbsp;&nbsp;&nbsp;
<a href="https://economyofwisdom.org/compute-community-centre/"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/img/economyofwisdom-logo-dark.png"><img src="web/img/economyofwisdom-logo.png" width="96" alt="Economy of Wisdom Foundation logo"></picture></a>

# CommunityTokens.org

**1999: The People Shared Music. 2026: The People Share Compute.**
**Public AI. By the People. For the People.**

*An open-source initiative under the [Economy of Wisdom Foundation](https://economyofwisdom.org/compute-community-centre/)*

<p>
  <a href="https://communitytokens.org"><strong>Live Network</strong></a> ·
  <a href="https://communitytokens.org/dashboard"><strong>Dashboard</strong></a> ·
  <a href="https://communitytokens.org/messenger"><strong>Messenger</strong></a> ·
  <a href="https://communitytokens.org/browser-node"><strong>BrowserNode.exe</strong></a> ·
  <a href="https://communitytokens.org/badges"><strong>Badges</strong></a> ·
  <a href="https://communitytokens.org/leaderboard"><strong>Leaderboard</strong></a> ·
  <a href="https://communitytokens.org/donate"><strong>Donate</strong></a>
</p>

<p>
  <a href="https://communitytokens.org/badges"><img src="web/img/badges/genesis-member@2x.png" width="88" height="31" alt="Genesis Member"></a>
  <a href="https://communitytokens.org/badges"><img src="web/img/badges/compute-provider@2x.png" width="88" height="31" alt="Compute Provider"></a>
  <a href="https://communitytokens.org/badges"><img src="web/img/badges/gpu-contributor@2x.png" width="88" height="31" alt="GPU Contributor"></a>
  <a href="https://communitytokens.org/badges"><img src="web/img/badges/friend-bringer@2x.png" width="88" height="31" alt="Friend Bringer"></a>
  <a href="https://communitytokens.org/badges"><img src="web/img/badges/modality-text@2x.png" width="88" height="31" alt="Text"></a>
  <a href="https://communitytokens.org/badges"><img src="web/img/badges/modality-images@2x.png" width="88" height="31" alt="Images"></a>
  <a href="https://communitytokens.org/badges"><img src="web/img/badges/modality-audio@2x.png" width="88" height="31" alt="Audio"></a>
  <a href="https://communitytokens.org/badges"><img src="web/img/badges/modality-video@2x.png" width="88" height="31" alt="Video"></a>
</p>

<a href="https://communitytokens.org"><img src="web/img/hero.png" width="760" alt="Community Tokens Vancouver retro pixel banner"></a>

</div>

---

## How Public AI works

<table>
  <tr>
    <td align="center" width="25%">
      <img src="web/img/step-share.png" width="64" alt="Share your computer"><br>
      <strong>1. Share compute</strong><br>
      Connect a Mac, PC or GPU rig with <code>ct-agent</code> (or open <code>BrowserNode.exe</code>). Zero open ports.
    </td>
    <td align="center" width="25%">
      <img src="web/img/step-key.png" width="64" alt="Get an API key"><br>
      <strong>2. Grab a key</strong><br>
      Get a free community key at <a href="https://communitytokens.org/#get-an-api-key">communitytokens.org</a>.
    </td>
    <td align="center" width="25%">
      <img src="web/img/step-relay.png" width="64" alt="Relay over WSS"><br>
      <strong>3. Talk to local AI</strong><br>
      Chat in Messenger, call OpenAI-compatible <code>/v1</code> endpoints, or connect via MCP.
    </td>
    <td align="center" width="25%">
      <img src="web/img/step-ledger.png" width="64" alt="Public ledger"><br>
      <strong>4. Transparent ledger</strong><br>
      Prompts stay private (zero storage). Counts and timings feed live stats, badges and the Hall of Fame.
    </td>
  </tr>
</table>

```mermaid
flowchart LR
    user["AI user<br/>Messenger, OpenAI SDK or MCP"]
    gateway["Community Gateway<br/>communitytokens.org"]
    agent["ct-agent<br/>dedicated box (outbound WSS)"]
    tab["BrowserNode.exe<br/>vouched WebGPU/WASM tab"]
    model["Local engines<br/>Ollama, LM Studio, vLLM, Strata,<br/>llama-server, ComfyUI, Whisper, Kokoro"]

    user -->|"API key + OpenAI call"| gateway
    agent -->|"dials out over WSS"| gateway
    gateway -.->|"relayed request"| agent
    agent -->|"loopback only (127.0.0.1)"| model
    tab -->|"vouched WSS (opt-in)"| gateway
```

---

## Jump in

<table>
  <tr>
    <td align="center" width="33%" valign="top">
      <img src="web/img/bear.png" width="76" alt="Compute Provider Bear"><br>
      <strong>Share a dedicated box</strong><br><br>
      Run Ollama, LM Studio, vLLM, Whisper, Kokoro or a video rig on loopback, then enrol at <a href="https://communitytokens.org/#share-your-computer">Share your computer</a>.<br><br>
      Outbound WSS only. Change models or media ports later with <code>ct-agent configure</code>.<br><br>
      An app that supervises <code>ct-agent</code> can keep the box token in its own keyring with <code>enroll --no-save-token</code> and <code>run --token-stdin</code> (<a href="docs/adr/0021-supervisor-held-box-token.md">ADR 0021</a>).
    </td>
    <td align="center" width="33%" valign="top">
      <img src="web/img/critter.png" width="76" alt="BrowserNode Critter"><br>
      <strong>Share a browser tab</strong><br><br>
      Open <a href="https://communitytokens.org/browser-node">BrowserNode.exe</a> in desktop Chrome, Edge or Brave to run WebGPU models locally with zero install.<br><br>
      Connect with a peer-vouched key to serve an opt-in API at <code>/api/browser-nodes/&lt;tab-id&gt;/v1</code>.
    </td>
    <td align="center" width="33%" valign="top">
      <img src="web/img/bunny.png" width="76" alt="AI User Bunny"><br>
      <strong>Use Public AI</strong><br><br>
      Chat in <a href="https://communitytokens.org/messenger">Public AI Messenger</a> (1-on-1, voice, Co-Create rooms) or point any OpenAI SDK at <code>https://&lt;box&gt;.communitytokens.org/v1</code>.<br><br>
      Supports chat, images, speech, transcription, video and MCP (<code>/mcp</code>): seven read-only directory tools for anyone, and approved community tools for a vouched key. Community tools run on Execution Nodes, behind one permission chain.
    </td>
  </tr>
</table>

---

## Share from Windows

`install.sh` is for macOS and Linux. On Windows 10 or 11, install `ct-agent` by hand from PowerShell. These steps download the agent for this PC and `SHA256SUMS` into `~\.communitytokens\bin`, refuse a download whose checksum does not match, then enroll and serve. Replace `CODE` with the code from [Share your computer](https://communitytokens.org/#share-your-computer).

```powershell
$ProgressPreference = 'SilentlyContinue'
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$file = "ct-agent-windows-$arch.exe"
$dir = Join-Path $HOME '.communitytokens\bin'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
Invoke-WebRequest "https://communitytokens.org/dl/SHA256SUMS" -OutFile "$dir\SHA256SUMS"
Invoke-WebRequest "https://communitytokens.org/dl/$file" -OutFile "$dir\$file.download"
$want = (Get-Content "$dir\SHA256SUMS" | Where-Object { $_ -match "^([0-9a-f]{64})  $([regex]::Escape($file))$" } | ForEach-Object { $Matches[1] })
$got = (Get-FileHash "$dir\$file.download" -Algorithm SHA256).Hash.ToLower()
if (-not $want -or $got -ne $want) { Remove-Item "$dir\$file.download"; throw "$file does not match SHA256SUMS; nothing was installed" }
Move-Item -Force "$dir\$file.download" "$dir\ct-agent.exe"
& "$dir\ct-agent.exe" enroll CODE
& "$dir\ct-agent.exe" run
```

To serve again later, run `~\.communitytokens\bin\ct-agent.exe run`. Ctrl-C or Ctrl-Break stops it. An app that supervises `ct-agent` on Windows passes inherited handle values to `--token-fd` and `--engine-key-fd`, and stops it with Ctrl-Break; [docs/architecture/3-components-agent.md](docs/architecture/3-components-agent.md#on-windows) has the details.

---

## Hack on it locally

Needs Go (version in `go.mod`) and `git`. Optional: Google Chrome for `./check.sh browser`.

```sh
git clone https://github.com/economyofwisdom/communitytokens.org.git
cd communitytokens.org
./check.sh setup   # enables git hooks + installs pinned tools into .tools/
./check.sh         # fmt, hygiene, lint, types, race tests, gitleaks, govulncheck
```

Run a local gateway on your own machine:

```sh
go run ./cmd/ct-gateway serve \
  --listen 127.0.0.1:8080 \
  --domain communitytokens.localhost \
  --origin http://communitytokens.localhost:8080 \
  --db ./dev.db
```

<details>
<summary><strong>Explore the repository layout</strong></summary>

| Folder | What it holds |
|---|---|
| `cmd/ct-gateway` | Gateway binary: web UI, OpenAI proxy, MCP server, WSS hub and admin CLI |
| `cmd/ct-agent` | Provider agent: enrolment, outbound WSS tunnel and loopback forwarding |
| `cmd/ct-exec` | Execution Node: runs approved tool plugins in a WebAssembly sandbox for the gateway (`docs/exec-node.md`) |
| `internal/agent` | Agent connection lifecycle, heartbeat, forwarding and configuration |
| `internal/execnode` | Execution Node: configuration, plugin loading, the gateway connection and signed tool calls |
| `internal/engine` | Auto-detection for Ollama, LM Studio, vLLM, Strata, llama-server and media engines |
| `internal/gateway` | Enrolment, hub, proxy, media metering, browser nodes, rooms, showcase, badges, leaderboard |
| `internal/proto` | Wire frames shared by the gateway and agent |
| `internal/plugin` | The plugin manifest: its parser, validation rules and argument check |
| `internal/plugkit` | The guest side of the plugin interface, for plugins written in Go (`docs/plugins.md`) |
| `internal/sandbox` | The wazero sandbox that runs one plugin call in a fresh instance |
| `internal/fetch` | A plugin's one way out: the host-checked HTTP request |
| `internal/store` | SQLite ledger, box registry, vouches, awards, showcases and browser-tab counts |
| `internal/badges` | Retro 88x31 badge and modality-sticker definitions and award rules |
| `internal/hw` | Hardware detection for box cards |
| `web/` | Retro Windows-98 site: landing page, dashboard, messenger, BrowserNode.exe, HeroProfile.exe, showcase, badges, leaderboard, donate |
| `examples/` | Multi-node agent examples: portfolio builder, photo catalog, community chronicles, CivicBrief (Vancouver council votes from the City's open data, every roll call kept), Modelfiles |
| `deploy/` | Production deploy script, `install.sh`, Caddyfile and systemd units |
| `docs/` | Architecture guides, ADRs (`docs/adr/`), `operations.md` and `repo-settings.md` |
| `test/` | Integration, end-to-end and headless Chrome browser tests |
| `tools/` | Command guard and pixel badge composer |
| `scripts/` | Build, gate-tool, coverage-floor and repository-settings scripts |

</details>

---

## Support Public AI

<div align="center">

<a href="https://communitytokens.org/donate"><img src="web/img/donate/support-public-ai-680.png" width="460" alt="Support Public AI. By the People. For the People."></a>
<br><br>
<a href="https://communitytokens.org/donate"><img src="web/img/donate/donate-button-240.png" width="180" alt="Donate to Community Tokens"></a>

<p>
  <strong>Donate:</strong> <a href="https://communitytokens.org/donate">https://communitytokens.org/donate</a><br>
  <sub>Operated by the Economy of Wisdom Foundation, a not-for-profit society (does not issue tax receipts).</sub>
</p>

</div>

---

## Community, governance and licences

<div align="center">
  <img src="web/img/bunny.png" width="52" alt="Bunny">
  <img src="web/img/bear.png" width="52" alt="Bear">
  <img src="web/img/critter.png" width="52" alt="Critter">
  <img src="web/img/wizard.png" width="52" alt="Wizard Lizard">
  <br>
  <em>Nerd Nodes Unite!</em>
</div>

- **Contribute:** Read [CONTRIBUTING.md](CONTRIBUTING.md) (branch rules, local gates and PR review workflow).
- **Community standards:** Read [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).
- **Security:** Report vulnerabilities privately via [SECURITY.md](SECURITY.md).
- **PR gates:** Pull requests to `main` must pass `ci-status` and receive one maintainer approval (repository administrators may merge directly to keep maintenance and releases moving).

### Licences

- **Source code (`LICENSE`):** [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE). Copyright 2026 Economy of Wisdom Foundation.
- **Artwork, mascots, badges and branding (`LICENSE-ARTWORK`):** [CC BY-NC-ND 4.0](LICENSE-ARTWORK). Protects original visual assets under `web/img/`, `web/chat/img/` and `tools/art/`, including April's mascots, pixel badges, stickers and banners.
- **Third-party components:** Go modules, web fonts (`web/fonts/OFL-*.txt`) and vendored `@mlc-ai/web-llm` (`web/vendor/LICENSE-web-llm.txt`, Apache-2.0) keep their own licences.
- **Partner logos:** the logos under `web/img/partners/` belong to their owners and sit outside both licences ([ADR 0027](docs/adr/0027-partner-logos-sit-outside-the-artwork-licence.md)).
- **City of Vancouver data:** the council voting records under `test/integration/testdata/civic-brief/` are under the [Open Government Licence - Vancouver](https://opendata.vancouver.ca/pages/licence/) (see that folder's `README.md`).
