#!/bin/bash
# Prints THIRD_PARTY_NOTICES: the licence and notice texts of everything third-party in a release.
# scripts/build.sh writes the result beside the binaries (ADR 0067).
#
# Standard input holds one line per package linked into a binary, from `go list -deps`, with tabs
# between the fields: MODULE, VERSION, the module's folder, the package's folder. The Go standard
# library comes as a module whose folder is GOROOT. Lines may repeat and come in any order.
#
# For each package it takes the licence, copying, copyright, notice and patents files in the
# package's folder and in each folder above it, up to the module's. Then come the texts of what the
# gateway embeds: each script WEB/vendor/NAME.js needs vendor/LICENSE-NAME.txt, and each font
# NAME.ttf or NAME-STYLE.ttf in WEB/fonts/ and WEB/chat/fonts/ needs OFL-NAME.txt beside it. Every
# other vendor/LICENSE-*.txt and vendor/NOTICE-*.txt is taken too: it covers code bundled inside a
# vendored script.
#
# It fails and prints no notices when a linked package has no licence text on that way (a NOTICE or
# PATENTS file alone is none, and so is an empty file), or when a script or font has none.
#
# The same input files give the same bytes: sections are sorted, and no path of this computer is
# printed. It reads files on this computer alone.
#
# Usage: scripts/third-party-notices.sh [WEB] <PACKAGES     (WEB defaults to the repository's web/)
# bash 3.2 (macOS) or later.
set -euo pipefail
export LC_ALL=C

root=$(cd "$(dirname "$0")/.." && pwd)
web=${1:-${root}/web}
tab=$'\t'
rule="================================================================================"
work=$(mktemp -d "${TMPDIR:-/tmp}/ct-notices.XXXXXX")
trap 'rm -rf "${work}"' EXIT
shopt -s nullglob nocaseglob nocasematch

bad=0
problem() {
	echo "third-party-notices.sh: $*" >&2
	bad=1
}

package_texts() { # package_texts MODULE VERSION TOP DIR: a line for each text that covers DIR
	local name=$1 version=$2 top=$3 dir=$4 f base licensed=0
	if [[ -z "${top}" || ! -d "${dir}" || ("${dir}" != "${top}" && "${dir}" != "${top}"/*) ]]; then
		problem "${name} ${version}: the package folder '${dir}' is not in the module folder '${top}'"
		return 0
	fi
	while :; do
		for f in "${dir}"/*licen[cs]e* "${dir}"/copying* "${dir}"/copyright* "${dir}"/notice* "${dir}"/patents*; do
			base=${f##*/}
			if [[ ! -f "${f}" || ! -s "${f}" || "${base}" = *.go ]]; then continue; fi
			if [[ "${base}" != notice* && "${base}" != patents* ]]; then licensed=1; fi
			printf '%s\t%s\t%s\t%s\n' "${name}" "${version}" "${f#"${top}"/}" "${f}"
		done
		if [[ "${dir}" = "${top}" ]]; then break; fi
		dir=${dir%/*}
	done
	# Homebrew keeps Go's LICENSE one folder above GOROOT.
	if [[ "${licensed}" -eq 0 && "${name}" = "Go standard library" && -s "${top}/../LICENSE" ]]; then
		printf '%s\t%s\tLICENSE\t%s\n' "${name}" "${version}" "${top}/../LICENSE"
		licensed=1
	fi
	if [[ "${licensed}" -eq 0 ]]; then
		problem "${name} ${version}: no licence file covers its package '${4#"${top}"}'"
	fi
}

sort -u >"${work}/packages"
if [[ ! -s "${work}/packages" ]]; then
	echo "third-party-notices.sh: no linked package on standard input" >&2
	exit 1
fi
# read joins empty fields between tabs, so a module with no folder is read with another separator.
tr '\t' '|' <"${work}/packages" >"${work}/fields"
while IFS='|' read -r name version top dir; do
	package_texts "${name}" "${version}" "${top}" "${dir}"
done <"${work}/fields" >"${work}/found"
sort -u "${work}/found" >"${work}/texts"

for f in "${web}"/vendor/*.js; do
	base=${f##*/}
	text=vendor/LICENSE-${base%.js}.txt
	if [[ ! -s "${web}/${text}" ]]; then problem "vendor/${base}: its licence text ${text} is missing"; fi
done
for dir in fonts chat/fonts; do
	for f in "${web}/${dir}"/*.ttf; do
		base=${f##*/}
		family=${base%.ttf}
		text=${dir}/OFL-${family%%-*}.txt
		if [[ ! -s "${web}/${text}" ]]; then problem "${dir}/${base}: its licence text ${text} is missing"; fi
	done
done
if [[ "${bad}" -ne 0 ]]; then exit 1; fi
for f in "${web}"/vendor/LICENSE-*.txt "${web}"/vendor/NOTICE-*.txt "${web}"/fonts/OFL-*.txt "${web}"/chat/fonts/OFL-*.txt; do
	printf '%s\n' "${f#"${web}"/}"
done >"${work}/embedded"

show() { # show FILE: its text, ended by a newline
	local last
	cat "$1"
	last=$(tail -c 1 "$1")
	if [[ -n "${last}" ]]; then echo; fi
}

cat <<'END'
Third-party software in Community Tokens

Community Tokens is free software under the GNU Affero General Public License
v3.0, whose text is in the file LICENSE beside this one. Its programs contain
the software named below, each part under its own licence. The list covers every
program of this release on every platform, so one program may hold fewer parts.

END
cut -f 1,2 "${work}/texts" | tr '\t' ' ' | sort -u | sed 's/^/  /'
sed 's#^#  web/#' "${work}/embedded"

section=
while IFS=${tab} read -r name version label f; do
	if [[ "${name} ${version}" != "${section}" ]]; then
		section="${name} ${version}"
		printf '\n%s\n%s\n%s\n' "${rule}" "${section}" "${rule}"
	fi
	printf '\n--- %s ---\n\n' "${label}"
	show "${f}"
done <"${work}/texts"
while IFS= read -r f; do
	printf '\n%s\n%s\n%s\n\n' "${rule}" "web/${f}" "${rule}"
	show "${web}/${f}"
done <"${work}/embedded"
