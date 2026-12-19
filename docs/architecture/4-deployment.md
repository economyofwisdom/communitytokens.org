# Deployment

Community Tokens runs on one small rented server in the Canadian region of Amazon Web Services, where Caddy answers the internet and the gateway keeps the cards, the ledger and the database. A producer's laptop runs ct-agent, which dials out to that server; the gateway sends consumers' chat calls down that connection, and ct-agent passes them to the language model on the same laptop, so the laptop needs no open port. New versions reach the server through one script on the operator's computer, which backs up the database before the switch and, when the new version fails its health check, switches back by itself to the release before it, if there is one.

Community Tokens is an initiative under the Economy of Wisdom Foundation, a not-for-profit society. This page is the deployment view of the architecture set; [README.md](README.md) lists the other pages. The programs on the host are described in [2-containers.md](2-containers.md), the gateway's insides in [3-components-gateway.md](3-components-gateway.md), the agent's in [3-components-agent.md](3-components-agent.md), and the checks a commit passes before it can ship in [7-delivery-and-gates.md](7-delivery-and-gates.md).

File paths that start with `/` are on the gateway host; file paths that start with `~` are on a producer's laptop; every other file path is in this repository. A path the gateway serves over HTTP is marked as one: it follows an HTTP method or a URL scheme, or the text calls it a route or a URL path, as in route `/agent/connect` or `GET /api/boxes`. Each fact carries the file and line it comes from.

## Where everything runs

The outer boxes are places: the AWS account, its region and firewall, the server, and the two kinds of computer outside it. Inside the server, each frame named after a `.service` is a systemd service, with the user it runs as.

```mermaid
flowchart TB
    consumer["Consumer<br/>browser, messenger or app with an API key"]
    le[("Let's Encrypt<br/>certificate authority")]

    subgraph aws [AWS]
        subgraph r53 [Route 53 hosted zone communitytokens.org]
            dnsapex["A record communitytokens.org<br/>35.183.74.165, TTL 300"]
            dnswild["A record for every box name<br/>35.183.74.165, TTL 300"]
        end
        subgraph region [Region ca-central-1, default VPC]
            eip["Elastic IP 35.183.74.165"]
            subgraph sg [Security group ct-gateway, TCP 80 and 443 open, TCP 22 from the operator address]
                subgraph ec2 [EC2 t4g.small, Ubuntu 24.04 arm64, 20 GB gp3, IMDSv2 only]
                    subgraph caddyunit [caddy.service, user caddy]
                        caddy["Caddy 2.11.9<br/>TCP 80 and 443 on every address"]
                    end
                    subgraph gwunit [ct-gateway.service, user ct]
                        gwpub["public listener<br/>127.0.0.1:8080"]
                        gwint["internal listener<br/>127.0.0.1:8081"]
                    end
                    certs[("/var/lib/caddy<br/>certificates and ACME account key")]
                    db[("/var/lib/ct/ct.db<br/>SQLite database")]
                    bak[("/var/lib/ct/backups<br/>a copy before each deploy")]
                    sshd["sshd on TCP 22<br/>from the Ubuntu image"]
                end
            end
        end
    end

    subgraph laptop [Producer laptop, macOS or Linux, arm64 or amd64]
        agent["ct-agent<br/>~/.communitytokens/bin/ct-agent"]
        agentcfg[("~/.communitytokens/config.json<br/>box token, mode 0600")]
        ollama["Ollama<br/>127.0.0.1:11434"]
    end

    subgraph opbox [Operator computer]
        deploysh["deploy/deploy.sh and deploy/admin.sh<br/>ssh, scp, gh, curl"]
    end

    github[("GitHub<br/>repository, CI results, Caddy releases")]

    consumer -->|"looks up box.communitytokens.org"| dnswild
    agent -->|"looks up communitytokens.org"| dnsapex
    consumer -->|"HTTPS 443"| eip
    agent -->|"WSS 443 /agent/connect, Bearer box token"| eip
    eip -->|"TCP 80 and 443"| caddy
    caddy -->|"HTTP, every apex and box request"| gwpub
    caddy -->|"GET /internal/tls-ask before a box certificate"| gwint
    caddy -->|"ACME over HTTPS"| le
    caddy --- certs
    gwpub -->|"reads and writes"| db
    gwpub -.->|"chat calls relayed down the open WebSocket"| agent
    agent -->|"HTTP on loopback only"| ollama
    agent --- agentcfg
    deploysh -->|"SSH 22 as ubuntu, host key pinned"| sshd
    db -.->|"copied before each deploy"| bak
    deploysh -->|"GET ci-status check runs and workflow runs"| github

    classDef ext fill:#ececec,stroke:#6b6b6b,color:#1c1c1c
    classDef store fill:#fdf3d8,stroke:#a07800,color:#1c1c1c
    classDef person fill:#dfe8fb,stroke:#3b5aa8,color:#111111
    class le,github,dnsapex,dnswild,ollama ext
    class certs,db,bak,agentcfg store
    class consumer person
```

Grey boxes are systems run by others; yellow cylinders hold data on disk.

| Element in the diagram | What the code says | Source |
|---|---|---|
| Region `ca-central-1` | every `aws` call carries `--region ca-central-1` | `deploy/aws/create-infra.sh:13`, `:19`; `deploy/aws/infra.env:1` |
| Default VPC | looked up with `isDefault=true` | `deploy/aws/create-infra.sh:31` |
| Security group `ct-gateway` | TCP 80 and 443 from `0.0.0.0/0` and `::/0`; TCP 22 from the operator's single address, a /32 range | `deploy/aws/create-infra.sh:35-41`; `deploy/aws/infra.env:3` |
| EC2 `t4g.small` | Ubuntu 24.04 arm64 image from SSM, 20 GB `gp3` root volume, `HttpTokens=required` | `deploy/aws/create-infra.sh:48-53`; `deploy/aws/infra.env:2` |
| Elastic IP `35.183.74.165` | allocated once, associated with `--allow-reassociation` on every run | `deploy/aws/create-infra.sh:61-68`; `deploy/aws/infra.env:4-5` |
| Two A records, TTL 300 | `communitytokens.org` and `*.communitytokens.org`, both `UPSERT` to the Elastic IP | `deploy/aws/create-infra.sh:71-78`; `deploy/aws/infra.env:6` |
| `caddy.service`, user `caddy`, ports 80 and 443 | `User=caddy`; `CAP_NET_BIND_SERVICE` is its one capability | `deploy/caddy.service:12-15`, `:27-29` |
| Caddy 2.11.9 | pinned version, installed as `/usr/local/bin/caddy` | `deploy/remote.sh:41`, `:308` |
| `ct-gateway.service`, user `ct`, two listeners | `ExecStart=/opt/ct/ct-gateway serve --db /var/lib/ct/ct.db --listen 127.0.0.1:8080 --internal-listen 127.0.0.1:8081 --dl /opt/ct/dl` | `deploy/ct-gateway.service:13-15`; `cmd/ct-gateway/main.go:87-88` |
| Caddy to `127.0.0.1:8080` | `reverse_proxy 127.0.0.1:8080` with `flush_interval -1` for the apex and every box host | `deploy/Caddyfile:38-42`, `:49-57` |
| Caddy to `127.0.0.1:8081` | `on_demand_tls { ask http://127.0.0.1:8081/internal/tls-ask }` | `deploy/Caddyfile:10-14`; `internal/gateway/api.go:205-211` |
| Caddy to Let's Encrypt | `cert_issuer acme`, no account email | `deploy/Caddyfile:7-8` |
| `/var/lib/caddy` | Caddy's state folder, mode 0700, holds certificates and ACME account keys | `deploy/caddy.service:2-3`, `:22-23`; `deploy/remote.sh:329` |
| `/var/lib/ct/ct.db` | the gateway's `--db` flag and its default | `deploy/ct-gateway.service:15`; `cmd/ct-gateway/main.go:26` |
| `/var/lib/ct/backups`, copied from `ct.db` | the deploy job runs SQLite's online backup as user `ct` before each switch | `deploy/remote.sh:62`, `:378-391`, `:514` |
| sshd on TCP 22 | comes from the Ubuntu image; the repository opens the port in the security group and pins the host keys | `deploy/aws/create-infra.sh:41`; `deploy/aws/known_hosts:1-6` |
| ct-agent dials `wss://communitytokens.org/agent/connect` | default server `https://communitytokens.org`; header `Authorization: Bearer` with the box token | `internal/agent/agent.go:52-53`, `:1318-1329` |
| Gateway accepts the agent | route `/agent/connect` to `Hub.ServeAgent`, which looks the box up by the token's hash | `internal/gateway/api.go:158`; `internal/gateway/hub.go:414-427` |
| Chat calls relayed down the WebSocket | the box proxy checks the key and limits, relays through the hub and writes one ledger row per chat completion | `internal/gateway/proxy.go:57-60` |
| ct-agent to Ollama on loopback | Ollama at `http://127.0.0.1:11434`; the engine client dials loopback addresses only | `internal/engine/engine.go:22-25`; `internal/agent/agent.go:281-295` |
| `~/.communitytokens/config.json`, mode 0600 | what enroll saves and run reads, the box token included | `internal/agent/agent.go:79-84`, `:118` |
| Operator to sshd | `ssh` as `ubuntu`, `StrictHostKeyChecking=yes` against `deploy/aws/known_hosts` | `deploy/deploy.sh:108-114`; `deploy/aws/infra.env:7` |
| Operator to GitHub | two paginated `gh api` GETs, the release gate | `deploy/deploy.sh:216`, `:237` |

## How a producer's laptop reaches the network

ct-agent opens the connection, and each consumer chat call reaches the laptop back along it. The gateway answers `GET /v1/models` itself, from the box's card, and sends nothing to the agent for it (`internal/gateway/proxy.go:322-323`, `:443-444`); `POST /v1/chat/completions` is the one consumer request it relays through the hub (`internal/gateway/proxy.go:513`). We haven't found a listening socket in the agent's non-test code: a search of `cmd/ct-agent`, `internal/agent` and `internal/engine` for `Listen` finds one hit, in a test that starts a loopback server (`internal/engine/engine_test.go:303`).

| Step | What happens | Source |
|---|---|---|
| 1 | The installer puts ct-agent in `~/.communitytokens/bin` after checking it against `SHA256SUMS` from the site; it needs no administrator rights | `deploy/install.sh:2-10`, `:75-114` |
| 2 | ct-agent finds the engine: Ollama at `127.0.0.1:11434`, then LM Studio at `:1234`, vLLM at `:8000` and llama-server at `:8080` | `internal/engine/engine.go:22-25` |
| 3 | ct-agent accepts an engine address only as `http://` to a loopback IP address, any of `127.0.0.0/8` or `::1`; host names are refused, `localhost` included | `internal/agent/agent.go:267-279` |
| 4 | ct-agent dials `wss://communitytokens.org/agent/connect` on TCP 443, with a 15 second dial timeout, sending the box token as `Authorization: Bearer` | `internal/agent/agent.go:65`, `:1318-1329` |
| 5 | DNS answers with the Elastic IP; the security group admits TCP 443; Caddy ends TLS with the apex certificate and passes the connection to `127.0.0.1:8080` | `deploy/aws/create-infra.sh:40`, `:74`; `deploy/Caddyfile:38-42` |
| 6 | The gateway's hub accepts the WebSocket and looks the box up by the hash of its token | `internal/gateway/api.go:158`; `internal/gateway/hub.go:414-427` |
| 7 | A consumer calls `<box>.communitytokens.org/v1`. The gateway answers `GET /v1/models` from the box's card and relays `POST /v1/chat/completions` through the hub down the agent's WebSocket | `internal/gateway/api.go:179-185`; `internal/gateway/proxy.go:57-60` |
| 8 | ct-agent relays those calls, for the shared models only, to the engine on a loopback address; its HTTP client dials loopback addresses only, follows no redirect and uses no proxy | `internal/agent/agent.go:1-7`, `:281-295` |
| 9 | The engine's answer goes back up the same WebSocket to the gateway, then through Caddy to the consumer; Caddy's `flush_interval -1` passes streamed parts on as they arrive | `deploy/Caddyfile:39-41`, `:54-56` |

[5-dynamic-chat-call.md](5-dynamic-chat-call.md) follows one chat call through every hop, and [3-components-agent.md](3-components-agent.md) shows the agent's parts.

## AWS resources

`deploy/aws/create-infra.sh` creates these once, run by the operator with the AWS profile `communitytokens`, and writes their ids to `deploy/aws/infra.env`, which its header describes as "none of them secret" (`deploy/aws/create-infra.sh:7-10`).

| Resource | Value | Id in `infra.env` | Source |
|---|---|---|---|
| Region | `ca-central-1` | `REGION` | `deploy/aws/create-infra.sh:13`; `deploy/aws/infra.env:1` |
| Instance | `t4g.small`, tags `Name=ct-gateway`, `Project=communitytokens` | `INSTANCE_ID=i-08f06d5bc17b76414` | `deploy/aws/create-infra.sh:50-56`; `deploy/aws/infra.env:2` |
| Image | Ubuntu 24.04 arm64, `ebs-gp3`, read from the SSM parameter Canonical publishes | | `deploy/aws/create-infra.sh:48-49` |
| Root volume | device name `/dev/sda1` in the block device mapping, 20 GB, `gp3`, deleted with the instance | | `deploy/aws/create-infra.sh:52` |
| Instance metadata | IMDSv2 only (`HttpTokens=required`) | | `deploy/aws/create-infra.sh:53` |
| Key pair | `ct-gateway`, imported from the operator's existing public key; the script creates no private key | | `deploy/aws/create-infra.sh:16`, `:24-28` |
| Security group | `ct-gateway`, "Community Tokens gateway", in the default VPC | `SECURITY_GROUP_ID=sg-0ded9b6608500e884` | `deploy/aws/create-infra.sh:31-37`; `deploy/aws/infra.env:3` |
| Elastic IP | `35.183.74.165` | `ALLOCATION_ID=eipalloc-09266e4040d0ab371`, `ELASTIC_IP` | `deploy/aws/create-infra.sh:61-68`; `deploy/aws/infra.env:4-5` |
| Hosted zone | the existing Route 53 zone for `communitytokens.org`, looked up | `HOSTED_ZONE_ID=Z04366881W0NAF3IN6FA4` | `deploy/aws/create-infra.sh:71`; `deploy/aws/infra.env:6` |
| SSH user | `ubuntu` | `SSH_USER` | `deploy/aws/create-infra.sh:88`; `deploy/aws/infra.env:7` |

### Firewall (security group ingress)

| Protocol and port | From | Used by | Source |
|---|---|---|---|
| TCP 80 | anywhere, IPv4 and IPv6 | Caddy | `deploy/aws/create-infra.sh:39` |
| TCP 443 | anywhere, IPv4 and IPv6 | Caddy: the site, every box, the agent WebSocket, downloads | `deploy/aws/create-infra.sh:40` |
| TCP 22 | the operator's single address, a /32 range, read from `https://checkip.amazonaws.com` when the script ran | sshd, for `deploy.sh` and `admin.sh` | `deploy/aws/create-infra.sh:21`, `:41` |

UDP 443 stays closed, so Caddy serves HTTP/1.1 and HTTP/2 (`deploy/Caddyfile:16-19`). The script adds rules only when it creates the group, so a rerun from a new address keeps the old SSH rule; `deploy.sh` then stops and tells the operator to report and leave the group as it is (`deploy/aws/create-infra.sh:34-42`; `deploy/deploy.sh:145-151`).

### DNS

| Name | Type | Points to | TTL | Source |
|---|---|---|---|---|
| `communitytokens.org` | A | `35.183.74.165` | 300 | `deploy/aws/create-infra.sh:74` |
| `*.communitytokens.org` (every box, and `www`) | A | `35.183.74.165` | 300 | `deploy/aws/create-infra.sh:75` |

The script writes no AAAA record (`deploy/aws/create-infra.sh:73-75`). Caddy redirects `www.communitytokens.org` to the apex with a permanent redirect (`deploy/Caddyfile:45-47`). A box name gets its certificate on its first visit, once the gateway's internal listener answers 200 for it (`deploy/Caddyfile:10-14`, `:49-53`); the server holds no DNS credentials ([ADR 0004](../adr/0004-caddy-on-demand-tls.md)).

## Inside the gateway host

Three systemd units run on the host. Caddy and the gateway run all the time as their own users; a deploy job runs as root only while a deploy or rollback is under way.

```mermaid
flowchart TB
    opssh["Operator computer<br/>deploy.sh over SSH as ubuntu, then sudo"]
    internet["Internet<br/>TCP 80 and 443"]

    subgraph host [Gateway host ct-gateway]
        subgraph units [systemd units]
            caddysvc["caddy.service<br/>user caddy, restart on failure after 5 s"]
            gwsvc["ct-gateway.service<br/>user ct, restart always after 2 s<br/>may bind tcp 8080 and 8081, may reach localhost only"]
            jobsvc["ct-deploy-ID.service<br/>transient, root<br/>holds /run/ct-deploy.lock"]
        end
        subgraph relfiles [Releases, owned by root]
            optct["/opt/ct<br/>link to the current release"]
            relfolder["/opt/ct-releases/UTC-REV<br/>ct-gateway, dl/, config/, RELEASE"]
            prevfile["/opt/ct-releases/PREVIOUS<br/>path of the release before"]
        end
        subgraph statefiles [Gateway state, owned by ct, mode 0700]
            db[("/var/lib/ct/ct.db")]
            bak[("/var/lib/ct/backups<br/>ct-UTC-before-REV.db, mode 0600")]
        end
        subgraph caddyfiles [Caddy files]
            cbin["/usr/local/bin/caddy<br/>2.11.9, two checksums pinned"]
            cfile["/etc/caddy/Caddyfile"]
            cdata[("/var/lib/caddy<br/>owned by caddy, mode 0700")]
        end
        jobdir[("/var/lib/ct-deploy/ID<br/>log, exit, remote.sh, release, before/")]
    end

    internet --> caddysvc
    caddysvc -->|"runs"| cbin
    caddysvc -->|"reads"| cfile
    caddysvc -->|"keeps certificates in"| cdata
    caddysvc -->|"proxy to 127.0.0.1:8080, ask on 127.0.0.1:8081"| gwsvc
    gwsvc -->|"ExecStart /opt/ct/ct-gateway"| optct
    optct --> relfolder
    gwsvc -->|"reads and writes"| db
    opssh -->|"sudo remote.sh start"| jobsvc
    jobsvc -->|"log and verdict"| jobdir
    jobsvc -->|"setup saves the installed one to before/, then installs"| cfile
    jobsvc -->|"sqlite3 .backup as user ct"| bak
    jobsvc -->|"new folder, PREVIOUS, then the link"| optct
    jobsvc -->|"writes"| prevfile
    jobsvc -->|"restart and health check"| gwsvc

    classDef ext fill:#ececec,stroke:#6b6b6b,color:#1c1c1c
    classDef store fill:#fdf3d8,stroke:#a07800,color:#1c1c1c
    class opssh,internet ext
    class db,bak,cdata,jobdir store
```

### Users

| User | Created by | Runs | Source |
|---|---|---|---|
| `ubuntu` | the Ubuntu image | the SSH login for `deploy.sh` and `admin.sh`, which both connect with `ssh -o BatchMode=yes`; over that login `deploy.sh` runs `sudo bash` and `admin.sh` runs `sudo -u ct` | `deploy/aws/infra.env:7`; `deploy/deploy.sh:110-114`, `:311`; `deploy/admin.sh:47-56` |
| `root` | | `remote.sh` and every deploy or rollback job | `deploy/remote.sh:3`, `:130-132` |
| `ct` | `useradd --system --user-group --home-dir /var/lib/ct --no-create-home --shell /usr/sbin/nologin` | `ct-gateway.service`, the SQLite backups, `ct-gateway admin` | `deploy/remote.sh:281-285`, `:325`, `:385`; `deploy/ct-gateway.service:13-14`; `deploy/admin.sh:47` |
| `caddy` | the same `useradd` form, home `/var/lib/caddy` | `caddy.service`, and Caddyfile validation during setup | `deploy/remote.sh:277-279`, `:326`; `deploy/caddy.service:12-13` |

### systemd units

| Unit | User | Starts | Restart | Limits that matter here | Source |
|---|---|---|---|---|---|
| `caddy.service` | caddy | `/usr/local/bin/caddy run --config /etc/caddy/Caddyfile --adapter caddyfile` | on failure, after 5 s | one capability, `CAP_NET_BIND_SERVICE`; `ProtectSystem=strict`; state in `/var/lib/caddy` at mode 0700; reload through `/run/caddy/admin.sock` | `deploy/caddy.service:11-29`, `:32`; `deploy/Caddyfile:4-5` |
| `ct-gateway.service` | ct | `/opt/ct/ct-gateway serve` with the flags above | always, after 2 s, with no start limit | no capabilities; writable path `/var/lib/ct` only; `IPAddressDeny=any` with `IPAddressAllow=localhost`; binds `tcp:8080` and `tcp:8081` only; 20 s to stop, of which the gateway uses up to 15 s for requests in flight | `deploy/ct-gateway.service:9-25`, `:38-40`, `:57-63`; `cmd/ct-gateway/main.go:27` |
| `ct-deploy-ID.service` | root | `/bin/bash /var/lib/ct-deploy/ID/remote.sh job ID KIND`, through `systemd-run --collect` | none; removed when it ends | detached from the SSH session, so a dropped connection leaves the job to finish | `deploy/remote.sh:7-11`, `:121-135` |

Both long-running units are enabled on every deploy (`deploy/remote.sh:361`). Their logs go to the systemd journal; Caddy keeps no access log, and its log filter deletes the headers and query parameter that carry keys, tokens and enrollment codes (`deploy/Caddyfile:21-35`; `deploy/caddy.service:3`). [6-security-privacy-and-limits.md](6-security-privacy-and-limits.md) covers the hardening line by line.

### Listening ports

| Listener | Process | Who connects | Source |
|---|---|---|---|
| TCP 80 and 443, every address | Caddy | the internet, and the deploy health check run as root on `127.0.0.1:443` | `deploy/caddy.service:27-29`; `deploy/aws/create-infra.sh:39-40`; `deploy/remote.sh:420`, `:453` |
| `127.0.0.1:8080` | ct-gateway, public listener | Caddy, and the deploy health check run as root | `deploy/ct-gateway.service:15`; `deploy/Caddyfile:39`, `:54`; `deploy/remote.sh:419` |
| `127.0.0.1:8081` | ct-gateway, internal listener, one route: `GET /internal/tls-ask` | Caddy, before it gets a box certificate | `deploy/ct-gateway.service:15`; `internal/gateway/api.go:205-211` |
| unix `/run/caddy/admin.sock` | Caddy admin API | `caddy reload` from systemd | `deploy/Caddyfile:5`; `deploy/caddy.service:16`, `:24-25` |
| TCP 22 | sshd from the Ubuntu image | the operator's computer | `deploy/aws/create-infra.sh:41` |

The TLS approval route, `GET /internal/tls-ask`, is served on the internal listener alone (`internal/gateway/api.go:205-211`). On the public listener, the apex answers 404 for every URL path under `/internal/` (`internal/gateway/api.go:163`); a request to a box host goes to the box proxy, which answers `OPTIONS` on any path with 204 and every other request under `/internal/` with 404 (`internal/gateway/api.go:179-185`; `internal/gateway/proxy.go:247-261`).

### Connections out of the host

| From | To | When | Source |
|---|---|---|---|
| Caddy | Let's Encrypt, over HTTPS | to get and renew certificates | `deploy/Caddyfile:7-8` |
| Deploy job | `github.com`, Caddy's release download | only when the installed Caddy is another version; the download must match a pinned SHA-256 and SHA-512 before it is installed | `deploy/remote.sh:291-308` |
| Deploy job | the Ubuntu package mirrors set in the image | only when `sqlite3` is missing | `deploy/remote.sh:320-324` |
| ct-gateway | localhost only | always: agents and consumers come to it | `deploy/ct-gateway.service:57-60` |

## The producer laptop

| What | Where | Source |
|---|---|---|
| Install command | `curl -fsSL https://communitytokens.org/install.sh \| sh -s -- CODE`, given by the enrollment page. When a `ct-agent run` already serves this computer's box, the run the installer starts says so and exits 0, and the open run takes the new enrollment | `deploy/install.sh:3-5`, `:10-11`; `internal/gateway/enroll.go:293-295` |
| Downloads | the URL paths `/install.sh`, `/dl/SHA256SUMS` and `/dl/ct-agent-OS-ARCH` on the gateway, over HTTPS with TLS 1.2 or later | `deploy/install.sh:84-89`; `internal/gateway/api.go:156-157` |
| Versioned releases | a pushed tag `vX.Y.Z-PRE` publishes a GitHub pre-release, and `vX.Y.Z` a draft, with the same file names as `/dl/` and build provenance; the tag's commit must be on main with a green `ci-status` (ADR 0037) | `.github/workflows/release.yml`; `deploy/release-gate.sh` |
| Platforms | macOS or Linux, arm64 or amd64; under Rosetta the installer picks arm64 | `deploy/install.sh:56-73` |
| Agent binary | `~/.communitytokens/bin/ct-agent`, mode 0755, with `SHA256SUMS` beside it | `deploy/install.sh:77`, `:109-111` |
| Configuration | `~/.communitytokens/config.json`, mode 0600, holds the box token | `internal/agent/agent.go:79-84`, `:92-98`, `:118` |
| Engine | Ollama on `127.0.0.1:11434`, else LM Studio on `:1234`, vLLM on `:8000` or llama-server on `:8080` (the first that answers) | `internal/engine/engine.go:22-25` |
| Outbound connection | one WebSocket to `wss://communitytokens.org/agent/connect` | `internal/agent/agent.go:1318-1329` |
| Serve again later | `~/.communitytokens/bin/ct-agent run` | `deploy/install.sh:119-120`; `cmd/ct-agent/main.go:33` |

## Shipping a new version

A deploy is one command on the operator's computer, `deploy/deploy.sh`. It refuses before it touches the server unless the commit is pushed, passed CI and matches the build in `dist/`. On the server, a job that outlives the SSH session takes a lock, backs up the database, switches to the new release and checks it. When the check fails, the job switches back by itself to the release before, or, on a first deploy with no release before it, stops with an error and leaves the new release in place.

```mermaid
sequenceDiagram
    autonumber
    actor op as Operator
    participant ds as deploy.sh on the operator computer
    participant gh as GitHub, origin and REST API
    participant sh as Host shell, ubuntu with sudo
    participant job as Job unit ct-deploy-ID, root
    participant db as SQLite ct.db
    participant gw as ct-gateway.service
    participant site as communitytokens.org from outside

    op->>ds: deploy/deploy.sh
    ds->>ds: read infra.env, refuse on 2026-12-16 without the override flag
    ds->>ds: working tree clean, REV is the 7-character commit
    ds->>gh: git fetch --prune, git ls-remote --heads
    gh-->>ds: HEAD is on origin/main, or on origin/build/demo until origin/main's deploy.sh holds the gate line
    ds->>gh: GET check runs named ci-status, every attempt
    gh-->>ds: every attempt completed with success
    ds->>gh: GET workflow runs for the commit
    gh-->>ds: none queued or in progress
    ds->>ds: dist matches SHA256SUMS, BUILDINFO and the agent version line
    ds->>sh: SSH with the pinned host key, scp 16 files to a staging folder
    ds->>sh: sudo remote.sh start STAGING REV
    sh->>sh: refuse when the deploy lock is held
    sh->>job: systemd-run ct-deploy-ID, detached from SSH
    sh-->>ds: job ID
    ds->>sh: remote.sh follow ID prints the job log
    job->>job: flock /run/ct-deploy.lock for the whole job
    job->>job: setup, users, pinned Caddy, save the installed units and Caddyfile to before/,<br/>then units and validated Caddyfile
    job->>job: check the upload, install /opt/ct-releases/UTC-REV
    job->>db: sqlite3 .backup, then integrity_check must answer ok
    job->>job: write PREVIOUS, then switch the /opt/ct link
    job->>gw: systemctl reset-failed, then restart
    job->>gw: health check, six steps
    alt healthy
        job->>job: prune releases and backups, write the release file<br/>(the new units and Caddyfile stay, and the release keeps them in config/)
        job-->>ds: verdict success
        ds->>site: GET /api/boxes, up to 30 tries
        ds->>site: GET /install.sh and /dl/SHA256SUMS, compare bytes with dist
        alt site checks pass
            ds-->>op: Done
            ds->>sh: remote.sh status, printed for the operator
        else site checks fail
            ds->>sh: start-rollback from the release this deploy made live
            sh->>job: rollback job, lock, backup, link to PREVIOUS, put back that release's config/, restart, health check
            ds-->>op: the site failed its checks from this computer
        end
    else unhealthy, with a release before
        job->>job: switch /opt/ct back, restore PREVIOUS,<br/>put back the units and Caddyfile from before/
        job->>gw: systemctl reset-failed, then restart
        job->>job: delete the new release
        job->>gw: health check the old release
        job-->>ds: verdict failed
        ds-->>op: deploy job failed on the host
    else unhealthy on a first deploy
        job->>job: put back the units and Caddyfile from before/, those that existed
        job-->>ds: verdict failed, the new release stays linked
        ds-->>op: deploy job failed on the host
    end
```

### Stages and what stops them

| Stage | Where | Stops when | Source |
|---|---|---|---|
| Host address | operator | `infra.env` lacks a dotted `ELASTIC_IP` or a valid `SSH_USER`; the file is read as `KEY=VALUE` lines, and only those two keys are taken | `deploy/deploy.sh:77-91` |
| Demo-day refusal | operator | the Vancouver date is 2026-12-16 and `--demo-day-override` is absent | `deploy/deploy.sh:53`, `:93-100`, `:427` |
| Clean and on the gate's branch | operator | the working tree has changes; HEAD is on no branch the gate accepts after a pruning fetch. Once the `deploy.sh` on `origin/main` holds the line `readonly RELEASE_GATE=origin-main`, only `origin/main` counts; until then `origin/main` or `origin/build/demo` does, and no other branch ever does | `deploy/deploy.sh:10-22`, `:53-57`, `:168-202`, `:255-272` |
| Release gate | operator | `gh` is missing; zero `ci-status` check runs; any attempt not completed with success; any workflow run for the commit still queued or in progress. When CI cannot run (the organization's Actions minutes used up under a $0 spending limit), no new commit gets a green `ci-status`, every deploy is refused, and no flag gets past that; docs/operations.md, "When CI cannot run", gives the way back | `deploy/deploy.sh:205-252`, `:273-275`, `:21-23` |
| Build matches | operator | a `dist/` file is missing; `SHA256SUMS` fails; `dist/install.sh` differs from `deploy/install.sh`; `BUILDINFO` names another revision; this computer's agent binary prints another version line | `deploy/deploy.sh:277-295` |
| SSH | operator | the host key differs from `deploy/aws/known_hosts`, or SSH fails, for example from a new address | `deploy/deploy.sh:108-114`, `:145-151` |
| Upload and start | host | the revision is not 7 hex characters; the staging folder holds no `remote.sh`; the lock is held | `deploy/deploy.sh:303-316`; `deploy/remote.sh:137-144` |
| Lock | host job | another job holds `/run/ct-deploy.lock`; the job keeps the lock until it ends | `deploy/remote.sh:99-108`, `:208` |
| Setup | host job | the host is other than `aarch64`; the Caddy download fails either pinned checksum; `systemd-analyze verify caddy.service` complains; the Caddyfile fails `caddy validate`. Before it installs either unit or the Caddyfile, setup copies the installed ones into the job folder's `before/` | `deploy/remote.sh:315-376`, `:299-306`, `:238-245`, `:333-336` |
| Release check | host job | the upload fails `sha256sum --check --strict`; the gateway's version line names another revision; `BUILDINFO` is missing or names another revision | `deploy/remote.sh:482-498` |
| Backup | host job | the copy fails `PRAGMA integrity_check`, and the job stops before the switch. With no database yet, the backup is skipped | `deploy/remote.sh:378-391`, `:514` |
| Switch | host job | the forward switch writes `PREVIOUS` first, then replaces `/opt/ct` in one rename | `deploy/remote.sh:393-403`, `:515` |
| Health check | host job | any of the six checks below fails. With a release before, the job switches back, puts back the units and Caddyfile from `before/`, restarts the gateway, deletes the new release, checks the old one, and fails either way. A job that fails before its release is healthy puts those units and Caddyfile back as it ends (`finish`), so the old release never runs under a unit or Caddyfile made for the new one. On a first deploy, with no release before, it stops with an error and leaves the new release linked | `deploy/remote.sh:185-194`, `:246-275`, `:516-540` |
| Site checks | operator | `GET /api/boxes` fails 30 tries; `GET /install.sh` or `GET /dl/SHA256SUMS` answers bytes other than the file in `dist/`: deploy.sh starts a rollback job | `deploy/deploy.sh:343-375`, `:431-434` |

### Health check on the host

`retry N` runs a check up to N times, one second apart (`deploy/remote.sh:75-83`).

| Order | Check | Limit | Source |
|---|---|---|---|
| 1 | `systemctl is-active ct-gateway.service`; on failure, the last 20 journal lines | 30 tries | `deploy/remote.sh:424-428` |
| 2 | the running process is the new release's `ct-gateway` | | `deploy/remote.sh:429-434` |
| 3 | the process id is the same 3 seconds later, so the gateway is not restarting in a loop | 3 s | `deploy/remote.sh:435-441` |
| 4 | `systemd-analyze verify ct-gateway.service` is clean | | `deploy/remote.sh:443-447` |
| 5 | `http://127.0.0.1:8080/api/boxes` answers, with `Host: communitytokens.org` | 20 tries, 5 s each | `deploy/remote.sh:419`, `:448-452` |
| 6 | `https://communitytokens.org/api/boxes` answers through Caddy on `127.0.0.1:443` with a certificate curl accepts | 120 tries, 5 s each | `deploy/remote.sh:420`, `:453-457` |

### Rolling back by hand

`deploy/deploy.sh --rollback` reads the release `/opt/ct` names, uploads this checkout's `remote.sh`, and starts a rollback job that expects to leave that release (`deploy/deploy.sh:321-341`, `:416-425`). The host refuses when `/opt/ct` has moved on, so a late rollback leaves a later deploy in place (`deploy/remote.sh:146-162`). The job takes the lock, backs up the database as `ct-UTC-before-rollback.db`, points `/opt/ct` at the release in `PREVIOUS`, records the release it left in `PREVIOUS` so a second rollback returns to it, puts back the units and Caddyfile that release kept in its `config/` (when it has one), restarts and runs the same health check (`deploy/remote.sh:544-557`). The demo-day refusal applies here too; `--status` and `--follow JOB` run on any day (`deploy/deploy.sh:41-45`, `:404-415`).

Both deploy and rollback switch binaries and leave the database file in place. We haven't found code that restores a backup (a search of `deploy/` and `scripts/build.sh` for "restore" finds none).

## Files on the host

| Path | Owner, mode | What it holds | Written by | Source |
|---|---|---|---|---|
| `/opt/ct` | root, link | the current release; replaced by a new link and one rename | the switch | `deploy/remote.sh:53`, `:393-397` |
| `/opt/ct-releases/` | root, 0755 | one folder per release | setup | `deploy/remote.sh:52`, `:327` |
| `/opt/ct-releases/UTC-REV/ct-gateway` | root, 0755 | the gateway binary, from `ct-gateway-linux-arm64` | release | `deploy/remote.sh:500-503` |
| `/opt/ct-releases/UTC-REV/dl/` | root, 0755; files 0644 | the six agent binaries, the four `ct-exec` binaries, `install.sh` and `SHA256SUMS`, served at the URL paths `/install.sh` and `/dl/` | release | `deploy/remote.sh:65-67`, `:502-504`; `deploy/ct-gateway.service:15` |
| `/opt/ct-releases/UTC-REV/config/` | root, 0755; files 0644 | the two units and the Caddyfile this release runs under, which a rollback to it puts back. A release made before releases kept `config/` gets the units and Caddyfile it ran under, from the next deploy's `before/` | release | `deploy/remote.sh:232-236`, `:505-506`, `:517-528` |
| `/opt/ct-releases/UTC-REV/RELEASE` | root | revision, install time, the gateway's version line, the Go version line | release | `deploy/remote.sh:507-508` |
| `/opt/ct-releases/PREVIOUS` | root | the full path of the release before the current one | the three switches | `deploy/remote.sh:54`, `:399-411` |
| `/var/lib/ct/` | ct, 0700 | gateway state, the one path the gateway may write | setup | `deploy/remote.sh:60`, `:328`; `deploy/ct-gateway.service:24-25` |
| `/var/lib/ct/ct.db` | ct | the SQLite database: boxes, keys and the ledger, with secrets stored as hashes | the gateway | `deploy/remote.sh:61`; `deploy/ct-gateway.service:15`; `deploy/admin.sh:2-4` |
| `/var/lib/ct/backups/ct-UTC-before-REV.db` | ct, 0600 in a 0700 folder | a copy taken before each deploy, or before each rollback with `rollback` in the name | the deploy job | `deploy/remote.sh:62`, `:384-386`, `:514`, `:551` |
| `/usr/local/bin/caddy` | root, 0755 | Caddy 2.11.9 for linux/arm64 | setup | `deploy/remote.sh:41`, `:308` |
| `/etc/caddy/Caddyfile` | root, 0644 | from `deploy/Caddyfile`, validated first as `Caddyfile.new` | setup | `deploy/remote.sh:347-359` |
| `/var/lib/caddy/` | caddy, 0700 | certificates and ACME account keys | Caddy | `deploy/remote.sh:329`; `deploy/caddy.service:2-3`, `:22-23` |
| `/run/caddy/admin.sock` | caddy, folder 0700 | Caddy's admin socket, used for reloads | Caddy | `deploy/Caddyfile:5`; `deploy/caddy.service:24-25` |
| `/etc/systemd/system/ct-gateway.service` | root, 0644 | from `deploy/ct-gateway.service` | setup, when it changed | `deploy/remote.sh:337` |
| `/etc/systemd/system/caddy.service` | root, 0644 | from `deploy/caddy.service` | setup, when it changed | `deploy/remote.sh:339` |
| `/usr/local/lib/ct/deploy-remote.sh` | root, 0755 | the installed `remote.sh`, which `deploy.sh --status` runs | setup, when it changed | `deploy/remote.sh:332`; `deploy/deploy.sh:62`, `:408` |
| `/var/lib/ct-deploy/ID/` | root, 0700 | one job: `log`, `exit`, `remote.sh`, `release`, and `before/`, the units and Caddyfile installed when setup began; the uploaded files are deleted when the job ends | launch and finish | `deploy/remote.sh:121-129`, `:183-196` |
| `/run/ct-deploy.lock` | root | the deploy lock, taken with `flock` | the job | `deploy/remote.sh:48`, `:99-108` |
| `/run/ct-deploy.owner` | root | which job holds the lock, since when, and its process id | the job | `deploy/remote.sh:49`, `:106` |
| `/tmp/ct-deploy.XXXXXX` | ubuntu | the upload staging folder, moved into the job folder at start | deploy.sh | `deploy/deploy.sh:303`; `deploy/remote.sh:126` |

### What is kept

| What | Kept | When pruned | Source |
|---|---|---|---|
| Releases | the newest 5, plus the current and previous ones wherever they fall | after a healthy deploy | `deploy/remote.sh:63`, `:460-472`, `:517-528` |
| Database backups | the newest 20 | after a healthy deploy | `deploy/remote.sh:64`, `:473-478` |
| Job folders | the newest 20; a folder without a verdict stays | each time a job starts | `deploy/remote.sh:50`, `:110-119`, `:133` |

## Set outside the repository

These parts of the running system come from the Ubuntu image, AWS or Caddy's defaults; the repository does not configure them.

- sshd on TCP 22, and `sudo` without a password for `ubuntu`, come from the Ubuntu image. `deploy.sh` and `admin.sh` rely on both (`deploy/deploy.sh:110-114`, `:311`; `deploy/admin.sh:47-56`).
- Outbound rules on the security group: `create-infra.sh` sets none, so the group keeps the rule AWS gives a new group (`deploy/aws/create-infra.sh:34-42`).
- Caddy's redirect from HTTP on port 80 to HTTPS and its ACME challenge type are Caddy defaults; the Caddyfile sets neither (`deploy/Caddyfile:1-57`).
- The Ubuntu package mirrors are the image's apt configuration (`deploy/remote.sh:320-324`).

## Source of truth

- `deploy/aws/create-infra.sh`
- `deploy/aws/infra.env`
- `deploy/aws/known_hosts`
- `deploy/deploy.sh`
- `deploy/remote.sh`
- `deploy/admin.sh`
- `deploy/install.sh`
- `deploy/Caddyfile`
- `deploy/caddy.service`
- `deploy/ct-gateway.service`
- `cmd/ct-gateway/main.go`
- `cmd/ct-agent/main.go`
- `internal/gateway/api.go`
- `internal/gateway/hub.go`
- `internal/gateway/proxy.go`
- `internal/gateway/enroll.go`
- `internal/agent/agent.go`
- `internal/engine/engine.go`
- `docs/adr/0004-caddy-on-demand-tls.md`
