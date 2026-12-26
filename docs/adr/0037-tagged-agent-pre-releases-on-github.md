# 0037. A pushed version tag publishes ct-agent as a GitHub release, gated like a deploy

## Status

Proposed

## Context

ct-agent reaches producers one way today: `deploy/deploy.sh` uploads the
binaries that `scripts/build.sh` made, and `deploy/install.sh` fetches
`/dl/ct-agent-OS-ARCH` and `/dl/SHA256SUMS` from the site. The site serves one
build at a time, with no version in its name, and the repository has no tags
and no releases. A program that installs ct-agent for its users cannot pin a
version, choose one, or check a binary against a published release.

The gates design (`docs/design/2026-12-10-gates-design.json`) plans a
`release.yml` on `v*` tags: verify the tag's commit is on main with a green
`ci-status`, build once, scan, and create a draft that Sev rebuilds,
SSH-signs with `deploy/sign-release.sh` and publishes. That workflow and the
signing script were never built. Its tag rule accepts `vX.Y.Z` alone.

The repository is public (ADR 0015), so GitHub artifact attestations, which
the design turned down because they needed GitHub Enterprise Cloud on a
private repository, are available on the Free plan.

## Decision

- `.github/workflows/release.yml` runs on a pushed `v*` tag, in three jobs:
  - gate runs `deploy/release-gate.sh`, which sources `deploy/deploy.sh` and
    calls its `origin_gate` and `ci_green`: the tag reads `vX.Y.Z` or
    `vX.Y.Z-PRE` (PRE has at least one dot, as in `pre.1`), its commit is on
    `origin/main`, and its `ci-status` passes the deploy gate in the
    workflow's own repository, leaving the workflow's own run out of the runs
    still going.
  - build runs `scripts/build.sh` with `CT_VERSION` set from the tag, then
    `./check.sh vulns-binary`.
  - publish checks `SHA256SUMS`, records build provenance with
    `actions/attest-build-provenance` v4.2.2, and runs `gh release create`
    on the files `scripts/release-assets.sh` names.
- A tag with a pre-release suffix publishes a GitHub pre-release at once. A
  `vX.Y.Z` tag makes a draft, which waits for the signing step the gates
  design describes.
- The assets are each file `SHA256SUMS` lists, then `SHA256SUMS`, which
  `scripts/release-assets.sh` reads from the build. On today's main that is
  `ct-agent-{darwin,linux}-{arm64,amd64}`,
  `ct-agent-windows-{amd64,arm64}.exe` (ADR 0031),
  `ct-exec-{darwin,linux}-{arm64,amd64}`, `ct-gateway-linux-arm64`,
  `install.sh`, `LICENSE` and `THIRD_PARTY_NOTICES` (ADR 0067), and
  `SHA256SUMS`: the names the site serves under `/dl/`, so
  `install.sh` can later read either. A file `scripts/build.sh` adds joins
  the release with no edit to the workflow.
- `scripts/build.sh` stays the one build recipe. `CT_VERSION`, when set,
  replaces the version read from `internal/agent/agent.go`; a value that is
  not `X.Y.Z` or `X.Y.Z-PRE` stops the build.
- Pushing a release tag stays a maintainer's step: the command guard keeps
  denying `v*` tag pushes and `gh release` writes to agents (ADR 0007).

## Consequences

- An installer can name a version and fetch
  `releases/download/vX.Y.Z-PRE/ct-agent-OS-ARCH` with its `SHA256SUMS`, and
  check provenance with `gh attestation verify`.
- A pre-release carries GitHub's provenance and no SSH signature. A program
  that needs Sev's signature waits for a signed `vX.Y.Z`.
- A release costs about 8 billed minutes: the build, `vulns-binary` with its
  tool install, and three runner starts. The workflow restores no cache.
- deploy.sh and install.sh behave as before. `ci_green` takes an optional
  repository and run id, which deploy.sh leaves unset.
- A tag ruleset and immutable releases, planned in the gates design, keep a
  published release from changing; both are repository settings for Sev.

## Options turned down

- A second build recipe in the workflow: two recipes drift, and the release
  would ship bytes that deploy.sh never ships.
- Drafts for every tag until signing exists: no installer could use a release
  until `deploy/sign-release.sh` is built.
- A gate written in the workflow: the deploy gate is tested in
  `scripts/test/test_deploy_gate.sh`, and a copy would drift from it.
- An asset list kept in the workflow: it fell behind when `scripts/build.sh`
  added `ct-exec`, and the uploaded files then failed
  `sha256sum --check --strict SHA256SUMS`.
