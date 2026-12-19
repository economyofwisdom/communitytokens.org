#!/bin/bash
# shellcheck disable=SC2310 # the gate calls release_kind, origin_gate and ci_green in conditions to read their status
# The release workflow's gate (.github/workflows/release.yml, ADR 0037). It passes a tag only when:
#   - the tag reads vX.Y.Z, or vX.Y.Z-PRE for a pre-release (PRE: dot-separated parts, each of
#     letters, digits and hyphens, with at least one dot, as in pre.1 or rc.2);
#   - the tag's commit is on origin/main (deploy.sh's origin_gate, with build/demo not accepted);
#   - the commit passes deploy.sh's ci_green in GITHUB_REPOSITORY: at least one ci-status check
#     run, every attempt successful, and no other workflow run on it still going. The workflow's own
#     run, GITHUB_RUN_ID, is left out.
# The gate logic is deploy.sh's, sourced; this script only names the tag and the repository.
# On a pass it writes prerelease=true|false and version=X.Y.Z[-PRE] to GITHUB_OUTPUT.
#
# Usage: deploy/release-gate.sh TAG     (in a clone whose origin is the repository)
#        GH_TOKEN, GITHUB_REPOSITORY, GITHUB_RUN_ID and GITHUB_OUTPUT come from the workflow.
# bash 3.2 (macOS) or later.
set -euo pipefail

gate_here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=deploy/deploy.sh
source "${gate_here}/deploy.sh" # functions only: deploy.sh runs main when executed

# release_kind TAG: prints release or prerelease, or fails when TAG names no version.
release_kind() {
	local core='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)'
	if [[ "$1" =~ ${core}$ ]]; then
		echo release
	elif [[ "$1" =~ ${core}-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)+$ ]]; then
		echo prerelease
	else
		return 1
	fi
}

gate_main() {
	local tag=${1:-} kind commit
	if ! kind=$(release_kind "${tag}"); then
		echo "release-gate.sh: tag ${tag} is not vX.Y.Z or vX.Y.Z-PRE (as in v0.1.0-pre.1)" >&2
		return 1
	fi
	if ! commit=$(git rev-parse --verify --quiet "refs/tags/${tag}^{commit}"); then
		echo "release-gate.sh: tag ${tag} names no commit in this clone" >&2
		return 1
	fi
	step "Release gate for ${tag} (${kind}) at ${commit}"
	if ! origin_gate "${commit}" || [[ "${gate_branch}" != main ]]; then
		echo "release-gate.sh: ${commit} is not on origin/main; a release is built only from main" >&2
		return 1
	fi
	say "${commit} is on origin/main"
	if ! ci_green "${commit}" "${GITHUB_REPOSITORY:?}" "${GITHUB_RUN_ID:-}"; then
		echo "release-gate.sh: ci-status on ${commit} is not green" >&2
		return 1
	fi
	local prerelease=false
	if [[ "${kind}" = prerelease ]]; then prerelease=true; fi
	printf 'prerelease=%s\nversion=%s\n' "${prerelease}" "${tag#v}" >>"${GITHUB_OUTPUT:-/dev/stdout}"
}

# Run when executed; a test may source this file for its functions.
if [[ "${BASH_SOURCE[0]}" = "$0" ]]; then gate_main "$@"; fi
