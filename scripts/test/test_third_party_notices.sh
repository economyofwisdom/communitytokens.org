#!/bin/bash
# Tests scripts/third-party-notices.sh on made-up modules: every licence and notice text on the way
# from a linked package to its module's root is there, the bytes do not depend on the input's order,
# and a module, vendored script or font with no licence text fails with nothing printed.
#
# Usage: scripts/test/test_third_party_notices.sh
# bash 3.2 (macOS) or later.
set -euo pipefail
export LC_ALL=C

root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/ct-notices-test.XXXXXX")
trap 'rm -rf "${work}"' EXIT

passed=0
failed=0
pass() {
	printf 'ok    %s\n' "$1"
	passed=$((passed + 1))
}
fail() {
	printf 'FAIL  %s\n' "$1"
	failed=$((failed + 1))
}
expect() { # expect NAME COMMAND...: pass when COMMAND succeeds
	local name=$1
	shift
	if "$@"; then pass "${name}"; else fail "${name}"; fi
}
notices() { # notices LINES WEB: run the script on the file LINES; its output in out, its errors in err
	"${root}/scripts/third-party-notices.sh" "$2" <"$1" >"${work}/out" 2>"${work}/err"
}
has() { grep -Fqx -- "$1" "${work}/out"; }
lacks() { ! grep -Fqx -- "$1" "${work}/out"; }
lines_with() { # lines_with N FLAGS TEXT: grep FLAGS counts N lines of the notices with TEXT
	local n
	n=$(grep "$2" -- "$3" "${work}/out" || true)
	[[ "${n}" = "$1" ]]
}
refuses() { # refuses LINES WEB NAME: the script fails, prints nothing and names NAME
	if "${root}/scripts/third-party-notices.sh" "$2" <"$1" >"${work}/out" 2>"${work}/err"; then return 1; fi
	if [[ -s "${work}/out" ]]; then return 1; fi
	grep -Fq -- "$3" "${work}/err"
}
put() { # put FILE TEXT
	mkdir -p "${1%/*}"
	printf '%s\n' "$2" >"$1"
}

m=${work}/mod
web=${work}/web
put "${m}/one/LICENSE" "licence of one"
put "${m}/one/NOTICE" "notice of one"
put "${m}/one/pkg/deep/COPYING" "licence of the deep package"
put "${m}/one/pkg/license.go" "package pkg"
put "${m}/one/testdata/LICENSE" "licence of unlinked test data"
put "${m}/two/LICENSE.txt" "licence of two"
printf 'no newline at the end' >"${m}/two/LICENSE-3RD-PARTY.md"
put "${web}/vendor/run.js" "script"
put "${web}/vendor/LICENSE-run.txt" "licence of run.js"
put "${web}/vendor/NOTICE-part.txt" "notice of a part of run.js"
put "${web}/fonts/Face-Regular.ttf" "font"
put "${web}/fonts/OFL-Face.txt" "licence of Face"
printf 'example.com/two\tv2.0.0\t%s\t%s\n' "${m}/two" "${m}/two" >"${work}/lines"
printf 'example.com/one\tv1.0.0\t%s\t%s\n' "${m}/one" "${m}/one/pkg/deep" >>"${work}/lines"
printf 'example.com/one\tv1.0.0\t%s\t%s\n' "${m}/one" "${m}/one" >>"${work}/lines"

expect "two licensed modules pass" notices "${work}/lines" "${web}"
cp "${work}/out" "${work}/first"
for line in "example.com/one v1.0.0" "licence of one" "notice of one" "licence of the deep package" \
	"example.com/two v2.0.0" "licence of two" "no newline at the end" "licence of run.js" \
	"notice of a part of run.js" "licence of Face"; do
	expect "the notices hold: ${line}" has "${line}"
done
printf 'example.com/one\tv1.0.0\t%s\t%s\n' "${m}/one" "${m}/one/pkg/deep" >"${work}/deep"
expect "a module linked through a deep package alone passes" notices "${work}/deep" "${web}"
expect "its own licence comes too" has "licence of one"
cp "${work}/first" "${work}/out"
expect "a licence outside the linked packages stays out" lacks "licence of unlinked test data"
expect "a Go source file named after a licence stays out" lacks "package pkg"
expect "one text appears once" lines_with 1 -Fcx 'licence of one'
expect "the notices name no folder of this computer" lines_with 0 -Fc "${work}"

sort -r "${work}/lines" >"${work}/shuffled"
cat "${work}/lines" >>"${work}/shuffled"
expect "the same modules in another order, some twice, pass" notices "${work}/shuffled" "${web}"
expect "they give the same bytes" cmp -s "${work}/out" "${work}/first"

put "${m}/bare/bare.go" "package bare"
printf 'example.com/bare\tv0.1.0\t%s\t%s\n' "${m}/bare" "${m}/bare" | cat "${work}/lines" - >"${work}/bare"
expect "a module with no licence file is refused" refuses "${work}/bare" "${web}" "example.com/bare v0.1.0"
put "${m}/bare/NOTICE" "a notice alone"
expect "a module with a NOTICE and no licence file is refused" refuses "${work}/bare" "${web}" "example.com/bare v0.1.0"
: >"${m}/bare/LICENSE"
expect "a module with an empty licence file is refused" refuses "${work}/bare" "${web}" "example.com/bare v0.1.0"
put "${m}/half/sub/LICENSE" "licence of sub alone"
printf 'example.com/half\tv0.2.0\t%s\t%s\n' "${m}/half" "${m}/half/sub" >"${work}/half"
mkdir -p "${m}/half/other"
printf 'example.com/half\tv0.2.0\t%s\t%s\n' "${m}/half" "${m}/half/other" >>"${work}/half"
expect "a linked package its module's licences do not reach is refused" refuses "${work}/half" "${web}" "example.com/half v0.2.0"
printf 'example.com/gone\tv0.3.0\t\t\n' >"${work}/gone"
expect "a module with no folder is refused" refuses "${work}/gone" "${web}" "example.com/gone v0.3.0"
: >"${work}/empty"
expect "an empty list is refused" refuses "${work}/empty" "${web}" "no linked package"

put "${m}/brew/LICENSE" "licence of Go"
mkdir -p "${m}/brew/libexec/src/fmt"
printf 'Go standard library\tgo1.0.0\t%s\t%s\n' "${m}/brew/libexec" "${m}/brew/libexec/src/fmt" >"${work}/brew"
expect "Go's licence one folder above GOROOT, as Homebrew keeps it, counts" notices "${work}/brew" "${web}"
expect "the notices hold: licence of Go" has "licence of Go"

put "${web}/vendor/new.js" "script"
expect "a vendored script with no licence text is refused" refuses "${work}/lines" "${web}" "vendor/new.js"
rm "${web}/vendor/new.js"
put "${web}/fonts/Other.ttf" "font"
expect "a font with no licence text is refused" refuses "${work}/lines" "${web}" "fonts/Other.ttf"

printf '\n%d passed, %d failed\n' "${passed}" "${failed}"
[[ "${failed}" -eq 0 ]]
