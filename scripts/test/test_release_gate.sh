#!/bin/bash
# shellcheck disable=SC2310 # the test calls the gate's functions in conditions to read their status
# Tests deploy/release-gate.sh, the release workflow's gate: a tag names a version, vX.Y.Z or
# vX.Y.Z-<pre-release>, and a pre-release suffix makes a pre-release. The tag's commit passes only
# when deploy.sh's origin_gate puts it on origin/main and ci_green finds its ci-status green in the
# workflow's repository, leaving the workflow's own run out. origin_gate and ci_green are stubbed
# here; scripts/test/test_deploy_gate.sh tests them.
#
# Usage: scripts/test/test_release_gate.sh
# bash 3.2 (macOS) or later.
set -euo pipefail
export LC_ALL=C

root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/ct-release-gate-test.XXXXXX")
trap 'rm -rf "${work}"' EXIT

# shellcheck source=deploy/release-gate.sh
source "${root}/deploy/release-gate.sh" # functions only: release-gate.sh runs main when executed
set +e

passed=0
failed=0
pass() {
	printf 'ok    %s\n' "$1"
	passed=$((passed + 1))
}
fail() {
	printf 'FAIL  %s\n' "$1"
	sed 's/^/      /' "${work}/out" 2>/dev/null
	failed=$((failed + 1))
}
kind_is() { # kind_is TAG WANT: release_kind TAG prints WANT
	local got
	got=$(release_kind "$1" 2>/dev/null) || got=refused
	if [[ "${got}" = "$2" ]]; then pass "$1 is ${2}"; else fail "$1 is $2 (got ${got})"; fi
}
kind_is v0.1.0 release
kind_is v10.20.30 release
kind_is v0.1.0-pre.1 prerelease
kind_is v0.1.13-rc.2 prerelease
kind_is v0.1.0-pre refused
kind_is 0.1.0 refused
kind_is v0.1 refused
kind_is v01.1.0 refused
kind_is 'v0.1.0-pre.1;x' refused
kind_is v0.1.0+build.1 refused

# The gate in a scratch repository with a tag; origin_gate and ci_green record their arguments.
repo=${work}/repo
git init -q "${repo}"
git -C "${repo}" -c user.name=t -c user.email=t@example.invalid -c commit.gpgsign=false \
	-c core.hooksPath="${work}/nohooks" commit -q --allow-empty -m 'test: one commit'
git -C "${repo}" -c tag.gpgsign=false tag v1.2.3-pre.4
commit=$(git -C "${repo}" rev-parse HEAD)
answer_branch=main
answer_ci=0
origin_gate() {
	echo "origin_gate $1" >>"${work}/calls"
	gate_branch=${answer_branch}
	[[ -n "${answer_branch}" ]]
}
ci_green() {
	echo "ci_green $*" >>"${work}/calls"
	return "${answer_ci}"
}
run() { # run TAG: the gate in the scratch repository; its output in out, GITHUB_OUTPUT in outputs
	: >"${work}/calls"
	: >"${work}/outputs"
	(cd "${repo}" && GITHUB_REPOSITORY=example/fork GITHUB_RUN_ID=77 GITHUB_OUTPUT=${work}/outputs \
		gate_main "$1") >"${work}/out" 2>&1
}
if run v1.2.3-pre.4 && grep -q -x -F "origin_gate ${commit}" "${work}/calls" &&
	grep -q -x -F "ci_green ${commit} example/fork 77" "${work}/calls" &&
	grep -q -x -F 'prerelease=true' "${work}/outputs" && grep -q -x -F 'version=1.2.3-pre.4' "${work}/outputs"; then
	pass "a tag on main with a green ci-status passes and writes prerelease and version"
else
	fail "a tag on main with a green ci-status passes and writes prerelease and version"
fi
answer_branch=build/demo
if ! run v1.2.3-pre.4 && grep -q "origin/main" "${work}/out" && ! grep -q '^ci_green' "${work}/calls" && [[ ! -s "${work}/outputs" ]]; then
	pass "a commit on build/demo alone is refused before ci-status is read"
else
	fail "a commit on build/demo alone is refused before ci-status is read"
fi
answer_branch=
if ! run v1.2.3-pre.4 && [[ ! -s "${work}/outputs" ]]; then pass "a commit off main is refused"; else fail "a commit off main is refused"; fi
answer_branch=main
answer_ci=1
if ! run v1.2.3-pre.4 && [[ ! -s "${work}/outputs" ]]; then pass "a commit without a green ci-status is refused"; else fail "a commit without a green ci-status is refused"; fi
answer_ci=0
if ! run v9.9.9 && grep -q 'v9.9.9' "${work}/out" && [[ ! -s "${work}/calls" ]]; then
	pass "a tag that does not exist is refused"
else
	fail "a tag that does not exist is refused"
fi
if ! run v1.2 && [[ ! -s "${work}/calls" ]]; then pass "a malformed tag is refused before git is read"; else fail "a malformed tag is refused before git is read"; fi

printf '\n%d passed, %d failed\n' "${passed}" "${failed}"
[[ "${failed}" -eq 0 ]]
