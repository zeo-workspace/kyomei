#!/usr/bin/env bash
#
# The pre-push gate: one entry point, one exit code, six stages.
#
#   exit 0      every gate ran and every gate passed
#   exit != 0   a gate failed, or a gate could not run
#
# The rule that makes the exit code worth trusting: a tool that is missing is a
# FAILURE, never a skip (R4.3). A gate that quietly disables the third of itself
# that is inconvenient is not a gate.
#
# The stage list is docs/overview/03-technology.md section 8, "before any push".
#
# Usage: ./scripts/check.sh    (or `make check`, which runs exactly this)

set -euo pipefail

# ---------------------------------------------------------------------------
# The tool table
# ---------------------------------------------------------------------------

# GATE_TOOLS is THE table: every executable some stage needs, in stage order,
# each with the command that installs it. Adding a gate is one line here, one
# stage_* function, and one run_stage call.
#
# Fields are separated by '|': it cannot occur in a tool name, and no install
# command below contains one. The order is the order missing tools are reported
# in, which is why it is an ordered list and not an associative array: those
# iterate in hash order, so the report would come out shuffled.
#
# Each hint is a command that works on this machine (Gentoo + local overlay),
# with an upstream fallback for machines that are not.
#
# openssl, cosign and node belong to stage 4: the tests of the release's signature
# and of the arbiter Worker run them for real, and fail without them.
readonly GATE_TOOLS=(
	"go|emerge -av dev-lang/go  -- or install from https://go.dev/dl/"
	"staticcheck|emerge -av dev-go/staticcheck  -- or go install honnef.co/go/tools/cmd/staticcheck@latest"
	"openssl|emerge -av dev-libs/openssl  -- or install from https://openssl-library.org/source/"
	"cosign|emerge -av app-containers/cosign  -- or install from https://docs.sigstore.dev/cosign/system_config/installation/"
	"node|emerge -av net-libs/nodejs  -- or install from https://nodejs.org/"
	"gitleaks|emerge -av dev-vcs/gitleaks  -- or install from https://github.com/gitleaks/gitleaks#installing"
	"opengrep|emerge -av dev-util/opengrep-bin  -- or install from https://github.com/opengrep/opengrep#installation"
)

# OPENGREP_RULES is the registry ruleset for stage 6. Add coverage by appending
# another '--config=p/...' in stage_opengrep, not by widening this string.
readonly OPENGREP_RULES="p/golang"

# GITLEAKS_CONFIG is the committed exception list for stage 5. It is named here,
# and passed with --config below, so the exception is visible in the command
# instead of being picked up by magic: gitleaks would find ./.gitleaks.toml on
# its own, and a gate whose behaviour depends on a file nobody mentions is a
# gate whose behaviour nobody checks. Read that file before trusting this stage;
# it says what it excuses and why.
readonly GITLEAKS_CONFIG=".gitleaks.toml"

# ---------------------------------------------------------------------------
# Recursion guard
# ---------------------------------------------------------------------------

# KYOMEI_CHECK_RUNNING breaks a loop that is otherwise infinite: stage 4 below
# runs `go test -race ./...`, the module's gates_test.go invokes THIS script,
# and that script would reach stage 4 again. gates_test.go skips itself when it
# sees this variable.
#
# Deleting this export does not fail a test. It hangs the machine.
#
# The consequence, stated so nobody is surprised by it: under `make check` the
# gate runner does not test itself. gates_test.go is exercised by a bare
# `go test`, never from inside the runner.
export KYOMEI_CHECK_RUNNING=1

# ---------------------------------------------------------------------------
# Where we run
# ---------------------------------------------------------------------------

# The repository root comes from this file's own location, never from the
# caller's working directory, so `make check`, `./scripts/check.sh` and
# `bash /any/absolute/path/scripts/check.sh` all gate the same tree.
#
# Every expansion in this file is quoted. That is not style: this repository's
# path contains a space, and one unquoted expansion would make the runner fail
# in its own directory.
script_dir="${BASH_SOURCE[0]%/*}"
if [[ "${script_dir}" == "${BASH_SOURCE[0]}" ]]; then
	# Invoked as a bare name found on PATH: no directory part to strip.
	script_dir="."
fi
repo_root="$(cd -- "${script_dir}/.." && pwd -P)"
readonly repo_root
cd -- "${repo_root}"

# ---------------------------------------------------------------------------
# Output
# ---------------------------------------------------------------------------

# Progress goes to stdout, diagnostics to stderr. Keeping them apart is what
# lets a caller capture "which gate failed" (R4.2) without also capturing the
# normal chatter of six tools.

say() {
	printf '==> %s\n' "$*"
}

err() {
	printf 'check: %s\n' "$*" >&2
}

# ---------------------------------------------------------------------------
# Tools
# ---------------------------------------------------------------------------

# install_hint prints how to install tool, or says plainly that nobody recorded
# it. Saying so out loud still beats printing a bare tool name.
install_hint() {
	local tool="$1"
	local entry

	for entry in "${GATE_TOOLS[@]}"; do
		if [[ "${entry%%|*}" == "${tool}" ]]; then
			printf '%s\n' "${entry#*|}"
			return 0
		fi
	done

	printf 'no installation command recorded for %s in this script\n' "${tool}"
}

# require_tool returns non-zero, after naming the tool and how to install it on
# stderr, when tool is not on PATH (R4.3). It never returns "skip".
#
# The second argument is an optional hint, for the one tool whose name is not
# known until run time (see stage_test_race). Omit it and the table answers.
#
# Every caller invokes this in a condition, which shellcheck's optional SC2310
# flags because it suspends set -e. That is the point: set -e would kill the
# script here, before it could say which stage the missing tool belonged to.
require_tool() {
	local tool="$1"
	local hint="${2-}"

	if command -v -- "${tool}" >/dev/null 2>&1; then
		return 0
	fi

	if [[ -z "${hint}" ]]; then
		hint="$(install_hint "${tool}")"
	fi

	err "required tool not found on PATH: ${tool}"
	err "  install it with: ${hint}"
	return 1
}

# preflight checks every tool before any stage runs, and reports ALL the missing
# ones instead of stopping at the first: being sent to install staticcheck, then
# sent back ten minutes later for opengrep, is worse than one list.
#
# Every stage still re-checks its own tool in run_stage. That is the check the
# requirement asks for; this one only moves the bad news earlier.
preflight() {
	local entry
	local missing=0

	for entry in "${GATE_TOOLS[@]}"; do
		require_tool "${entry%%|*}" || missing=$((missing + 1))
	done

	if [[ "${missing}" -gt 0 ]]; then
		err "FAILED: ${missing} required tool(s) missing from PATH; no gate was run"
		exit 1
	fi
}

# ---------------------------------------------------------------------------
# Stages
# ---------------------------------------------------------------------------

# CGO_ENABLED is set per stage, on purpose. It is the one setting that cannot be
# global here, and either mistake is expensive:
#
#   cgo ON for the build   -> the gate stops proving what actually ships. The
#                             project builds with cgo OFF; that is what keeps
#                             the binary static and cross-compilation trivial
#                             (docs/overview/03-technology.md section 2).
#   cgo OFF for the tests  -> `go test -race` refuses to run at all:
#                             "-race requires cgo; enable cgo by setting
#                             CGO_ENABLED=1".
#
# Both values are written out rather than inherited, so the gate behaves the
# same whatever the caller exports.

stage_build() {
	CGO_ENABLED=0 go build ./...
}

# vet and staticcheck analyse the configuration that ships. With cgo off, the
# files a cgo build would pull in are not part of the package, so analysing with
# it on would report on code the binary does not contain.
stage_vet() {
	CGO_ENABLED=0 go vet ./...
}

stage_staticcheck() {
	CGO_ENABLED=0 staticcheck ./...
}

stage_test_race() {
	# -race needs cgo, and cgo needs a C compiler. Without this check its
	# absence surfaces as a cgo build error carrying no way to fix it, which is
	# precisely what R4.3 exists to prevent. The compiler is the one required
	# tool whose NAME is only known at run time, so it is asked for rather than
	# tabled: it is x86_64-pc-linux-gnu-gcc here and plain gcc or clang
	# elsewhere.
	local cc
	cc="$(CGO_ENABLED=1 go env CC)"
	if [[ -n "${cc}" ]]; then
		require_tool "${cc}" "emerge -av sys-devel/gcc  -- or any C compiler; go names the one it wants under 'go env CC'" || return 1
	fi

	CGO_ENABLED=1 go test -race ./...
}

# --no-git scans the working tree as ordinary files instead of walking history:
# the question here is what is about to be pushed, not what once was. gitleaks
# exits 1 when it finds something and 0 when it does not.
#
# The scope is the WHOLE TREE, never the changed files. The leak that matters is
# the one already committed, and a scan limited to this push's diff is exactly
# the scan that cannot see it. Measured here: --no-git walks the filesystem and
# honours neither .gitignore nor any ignore list, so gitignored artefacts --
# testdata/**/*.materialized.json above all -- are read like everything else.
# That is what makes "zero findings, including over testdata/" (R6.5) a claim
# about the tree rather than about a subset of it.
#
# --redact prints file, line and rule but replaces the matched value with a
# placeholder. A gate that echoes the credential it just found turns its own log
# into the second copy of the leak, and gate output is precisely what gets
# pasted into an issue (I-9).
stage_gitleaks() {
	gitleaks detect --no-git --source . --config "${GITLEAKS_CONFIG}" --redact
}

# --error is load-bearing: without it opengrep prints its findings and still
# exits 0, which would leave this stage decorative.
#
# --no-git-ignore is load-bearing for a different reason: without it opengrep
# builds its target list from git and skips every gitignored file, and says so
# in one easily-missed line ("Scan was limited to files tracked by git").
# Measured on this tree: 141 files without it, 233 with. A file that is ignored
# or not yet added is the state a file is in immediately before someone commits
# it -- the one moment a gate is meant to be looking.
#
# The other half of the scope fix is ./.semgrepignore, which replaces opengrep's
# built-in ignore list. That default drops *_test.go, and this project's entire
# test suite is Go test files. See that file; it exists to make the skip list
# shorter.
#
# This is the only stage that needs the network: the p/ ruleset is fetched from
# the registry on every run and is not cached between runs.
stage_opengrep() {
	opengrep scan --config="${OPENGREP_RULES}" --error --no-git-ignore .
}

# ---------------------------------------------------------------------------
# Stage runner
# ---------------------------------------------------------------------------

stage_index=0

# run_stage announces a stage, verifies its tool is installed, runs it, and
# turns a non-zero exit into a message that says WHICH stage failed (R4.2). It
# exits with the stage's own code, so the number the caller sees still carries
# information.
run_stage() {
	local name="$1"
	local tool="$2"
	local fn="$3"
	local code=0

	stage_index=$((stage_index + 1))
	say "stage ${stage_index}: ${name}"

	if ! require_tool "${tool}"; then
		err "FAILED at stage ${stage_index} (${name}): its tool is not installed"
		exit 1
	fi

	"${fn}" || code=$?

	if [[ "${code}" -ne 0 ]]; then
		# The code, not the tool name: a stage can also fail before its tool
		# runs, and saying "go exited 1" when go never ran is a lie that costs
		# somebody an hour.
		err "FAILED at stage ${stage_index} (${name}): exit ${code}"
		exit "${code}"
	fi
}

main() {
	# The gate takes no arguments, and says so instead of ignoring them. There
	# is deliberately no flag that skips a stage: that flag is how a gate
	# becomes decorative.
	if [[ "$#" -gt 0 ]]; then
		err "this gate takes no arguments (got: $*); every stage always runs"
		exit 2
	fi

	say "gating ${repo_root}"

	preflight

	run_stage "go build"      go          stage_build
	run_stage "go vet"        go          stage_vet
	run_stage "staticcheck"   staticcheck stage_staticcheck
	run_stage "go test -race" go          stage_test_race
	run_stage "gitleaks"      gitleaks    stage_gitleaks
	run_stage "opengrep"      opengrep    stage_opengrep

	say "all ${stage_index} gates passed"
}

main "$@"
