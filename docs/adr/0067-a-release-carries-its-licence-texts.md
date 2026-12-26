# 0067. A release carries the project's licence and the licence texts of everything in its binaries

## Status

Proposed

## Context

- `scripts/build.sh` made the binaries, `install.sh`, `SHA256SUMS` and
  `BUILDINFO`. A GitHub release (ADR 0037) and the site's `/dl/` hand those
  binaries to other people with no licence text beside them.
- The project is under the AGPL-3.0 (ADR 0015), which asks that each recipient
  gets a copy of the licence with the program.
- The binaries link 18 modules under MIT, BSD, ISC and Apache-2.0 licences, and
  the Go standard library. Those licences ask that their copyright notice and
  text go with a binary, and Apache-2.0 asks the same of a `NOTICE` file, which
  wazero has.
- The gateway also embeds a vendored script, `web/vendor/web-llm.js`, and two
  font families.

## Decision

- `scripts/build.sh` puts `LICENSE` and `THIRD_PARTY_NOTICES` into its output
  and lists both in `SHA256SUMS`. `scripts/release-assets.sh` and the release
  workflow read that list, so a GitHub release carries both with no edit.
- `deploy/deploy.sh` uploads both, and `deploy/remote.sh` puts both into the
  release's `dl/`. The gateway serves them at `/dl/LICENSE` and
  `/dl/THIRD_PARTY_NOTICES` as plain text.
- After each `go build`, `scripts/build.sh` asks `go list -deps` for the
  packages of that program on that platform. The list has one source, the build
  matrix itself. `scripts/third-party-notices.sh` turns it into the notices.
- For each linked package the script takes every licence, copying, copyright,
  notice and patents file in the package's folder and in the folders above it,
  up to the module's. A module with several licence files, as SQLite's and
  libc's have, keeps them all. The Go standard library counts as a module whose
  folder is `GOROOT`, so the packages vendored in it bring their own texts.
- A linked package that no licence file covers stops the build. So does a
  script in `web/vendor/` or a font with no licence text beside it.
- `web/vendor/LICENSE-loglevel.txt` joins `LICENSE-web-llm.txt`: loglevel is
  bundled inside `web-llm.js`, and its MIT text was missing. The text is the
  `LICENSE-MIT` file of <https://github.com/pimterry/loglevel>.
- `web/vendor/NOTICE-tvm.txt` holds the `NOTICE` file of
  <https://github.com/apache/tvm>, whose web runtime is bundled inside
  `web-llm.js` too. Apache-2.0 asks that it goes with the code. The notices
  take every `LICENSE-*.txt` and `NOTICE-*.txt` in `web/vendor/`.
- The notices depend on the commit and the pinned Go toolchain alone: sections
  are sorted and no path of the building computer is printed. The script reads
  the module cache and uses no network.
- `scripts/test/test_build.sh` compares the notices with the modules
  `go version -m` finds in each finished binary.
  `scripts/test/test_third_party_notices.sh` tests the refusals.
- `LICENSE`, `web/vendor/`, `web/fonts/` and `web/chat/fonts/` become gate
  files, since a change there can stop a build.

## Consequences

- A release and `/dl/` grow by about 230 KB.
- A new dependency with no licence file fails CI's selftest, because `go.mod`
  is a gate file.
- One list covers every program, so a reader of the agent's notices also sees
  the modules of the gateway.
- The version and commit of `web-llm.js` stay unknown: the file and the
  repository name neither. Its WebAssembly parts hold compiled code whose
  notices are only those upstream's own licence file gives.
- `LICENSE-ARTWORK` stays out of the build output, though the gateway embeds
  the artwork. Adding it is a question for Sev.

## Options turned down

- `google/go-licenses` v2: it skips the standard library ("No license
  requirements for the Go standard library", `licenses/library.go`), keeps one
  licence file per library, reads one platform per run, and lists a package
  with no licence without failing. It would also add about twenty modules to
  the tools.
- A `THIRD_PARTY_NOTICES` file kept in the repository: it goes stale with each
  change to `go.mod`.
- Reading the module list from the finished binaries with `go version -m`: it
  names no package, so a licence file deeper in a module would be missed. The
  selftest uses it as the second opinion.
