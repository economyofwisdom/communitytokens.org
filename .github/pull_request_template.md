## What changed

<!-- What the system does now, in one or two sentences. Name the plan task or the ledger ruling this carries out (definition of done, item 8). -->

## Definition of done

<!-- The eight items of docs/definition-of-done.md, word for word. Tick each one, or write `n/a: <reason>` after it. -->

- [ ] 1. Tests came first: each behaviour the change adds or fixes has a test that was written before the code, seen failing, and now passes. A bug fix carries a test that failed before the fix.
- [ ] 2. `./check.sh` passes on the final tree, and the pull request's Evidence holds its last line (`check.sh: 7 stages passed in N s (budget 60 s)`).
- [ ] 3. Docs and ADRs moved with the code: the design, plan or doc that describes the changed behaviour is edited in the same change, and a decision made or reversed has its record in `docs/adr/`.
- [ ] 4. Every new lint suppression gives its reason: a `//nolint` names its linter and a reason (`//nolint:errcheck // <reason>`), a `# shellcheck disable=` gives one on its line or the comment line above, and `.golangci.yml` is no looser.
- [ ] 5. Prompt and answer text stays out of storage and logs: the gateway and the agent write none of it to the database, a log or Caddy's logs, and ledger rows hold counts and timings.
- [ ] 6. Every figure on a card, the dashboard or the ledger was detected by the agent, declared by the producer (and marked declared), or counted by the gateway. A value the API lacks shows blank or a dash, and token counts the engine did not report stay empty.
- [ ] 7. Production deploys run from a commit whose `ci-status` is green: `deploy/deploy.sh` runs on a clean tree at a commit on `origin/main` with at least one `ci-status` check run, every one of them successful. Until the `deploy.sh` on `origin/main` holds the release gate, a commit on `origin/build/demo` deploys too.
- [ ] 8. The change carries out a plan task, ledger ruling or open GitHub issue, named in the pull request's What changed. Work outside these goes into an issue, plan or ledger first.

## Gate changes

<!-- Each gate file this pull request changes (check.sh, test.sh, .gitleaks.toml, .golangci.yml, go.mod, internal/agent/agent.go, LICENSE, or anything under scripts/, .githooks/, .claude/, tools/, .github/, deploy/, testdata/secrets/, web/vendor/, web/fonts/ or web/chat/fonts/), and why. Write `none` when it changes none. -->

## Evidence

<!-- The runners' own summary lines, pasted: `check.sh: 7 stages passed in N s (budget 60 s)`; `test.sh: ...` when the change needs the slower stages; the ci-status result with the run's link. For a new or slower stage, the `./check.sh budget` lines. For a deploy, deploy.sh's last lines. -->

## Verify it yourself

<!-- For a change to a gate file or to internal/gateway/hub.go, proxy.go or enroll.go: a fresh agent, with no part in the change, runs the new tests on the base and on the head and pastes the runners' summary lines with the commit SHA and date. The tests fail on the base and pass on the head. -->
