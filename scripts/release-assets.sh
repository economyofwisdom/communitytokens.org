#!/bin/bash
# Prints the files a release uploads from DIR, one per line: each file DIR/SHA256SUMS lists, in its
# order, then SHA256SUMS. scripts/build.sh writes SHA256SUMS over every artefact it builds, so the
# release workflow (.github/workflows/release.yml, ADR 0037) reads its asset list from there and
# keeps no list of its own.
#
# It fails, and prints no name, when DIR has no SHA256SUMS, when a line is not a SHA-256 sum and a
# bare file name (no folder), or when a file it lists is not in DIR.
#
# Usage: scripts/release-assets.sh DIR
# bash 3.2 (macOS) or later.
set -euo pipefail
export LC_ALL=C

dir=${1:?usage: scripts/release-assets.sh DIR}
sums=${dir}/SHA256SUMS
if [[ ! -f "${sums}" ]]; then
	echo "release-assets.sh: ${sums} is missing" >&2
	exit 1
fi

names=()
while IFS= read -r line || [[ -n "${line}" ]]; do
	if [[ ! "${line}" =~ ^[0-9a-f]{64}\ [\ *]([A-Za-z0-9][A-Za-z0-9._-]*)$ ]]; then
		echo "release-assets.sh: SHA256SUMS line is not a sum and a file name: ${line}" >&2
		exit 1
	fi
	name=${BASH_REMATCH[1]}
	if [[ ! -f "${dir}/${name}" ]]; then
		echo "release-assets.sh: SHA256SUMS lists ${name}, which is not in ${dir}" >&2
		exit 1
	fi
	names+=("${name}")
done <"${sums}"
if [[ ${#names[@]} -eq 0 ]]; then
	echo "release-assets.sh: SHA256SUMS lists no file" >&2
	exit 1
fi

printf '%s\n' "${names[@]}" SHA256SUMS
