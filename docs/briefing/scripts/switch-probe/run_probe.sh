#!/usr/bin/env bash
# Switch probe -- does a live Claude Code session keep working while
# `kyomei switch` moves the host between two accounts? (story 003, R9.1)
#
# One `claude -p` session stays open in stream-json mode for the whole run.
# The script switches the host A -> B -> A and sends one turn after each
# switch, recording whether the turn came back. The harness in the repository
# proves the files stay whole under a lock-following writer; only the real
# Claude Code can say it accepts the badge it is handed mid-session.
#
# This WRITES the real host login: run it only on a machine whose vault holds
# both accounts, and expect the host to end on account A. The host's own login,
# if kyomei never saw it, is adopted into the vault by the first switch -- that
# is the feature under test, not a side effect.
#
# Nothing secret is recorded: `kyomei list --json` carries no token, and the
# session's answers are reduced to whether a result arrived and its subtype.
#
# usage: run_probe.sh REF_A REF_B [OUT_DIR]
# The single-quoted $names below are jq variables, not shell expansions.
# shellcheck disable=SC2016
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REF_A="${1:?usage: run_probe.sh REF_A REF_B [OUT_DIR]}"
REF_B="${2:?usage: run_probe.sh REF_A REF_B [OUT_DIR]}"
OUT_DIR="${3:-$HERE/results}"
TURN_TIMEOUT="${TURN_TIMEOUT:-120}"
PROMPT="reply with exactly: ok"

for tool in claude kyomei jq timeout mkfifo; do
	command -v "$tool" >/dev/null || {
		echo "missing required tool: $tool" >&2
		exit 1
	}
done

# A kyomei without `switch` (a release older than story 003) fails every
# switch with exit 1, and the run would record a session that never moved.
if ! grep -q '^  switch ' < <(kyomei help 2>/dev/null); then
	echo "$(command -v kyomei) has no \`switch\` command; build one and put it first on PATH:" >&2
	echo "  go build -o /tmp/kyomei-probe/kyomei ./cmd/kyomei && PATH=/tmp/kyomei-probe:\$PATH $0 REF_A REF_B" >&2
	exit 1
fi

list="$(kyomei list --json)"
accounts="$(jq '.accounts | length' <<<"$list")"
if [ "$accounts" -lt 2 ]; then
	echo "the vault holds $accounts account(s); the probe needs two (kyomei add)" >&2
	exit 1
fi
# Each REF must name an account: a slot number, an alias or an e-mail. A
# placeholder copied from the usage line would otherwise be three exit-1
# switches and a run that proves nothing.
for ref in "$REF_A" "$REF_B"; do
	if ! jq -e --arg r "$ref" \
		'any(.accounts[]; (.number | tostring) == $r or .alias == $r or .email == $r)' <<<"$list" >/dev/null; then
		echo "no account in the vault answers to \"$ref\"; use a number, alias or e-mail from \`kyomei list\`" >&2
		exit 1
	fi
done
if [ "$REF_A" = "$REF_B" ]; then
	echo "REF_A and REF_B are the same account; the probe switches between two" >&2
	exit 1
fi

mkdir -p "$OUT_DIR"
stamp="$(date -u +%Y-%m-%dT%H%M%SZ)"
summary="$OUT_DIR/summary.$stamp.ndjson"
work="$(mktemp -d)"
trap 'exec 3>&- 2>/dev/null || true; kill "${session_pid:-}" 2>/dev/null || true; rm -rf "$work"' EXIT

record() {
	jq -cn "$@" >>"$summary"
}

record --arg claude "$(claude --version)" --arg kyomei "$(kyomei version)" --arg at "$stamp" \
	'{step:"start", at:$at, claudeVersion:$claude, kyomeiVersion:$kyomei}'

# The session reads user turns from a FIFO, so the same process sees every
# switch; its output is one JSON event per line.
mkfifo "$work/in"
claude -p --input-format stream-json --output-format stream-json --verbose \
	<"$work/in" >"$work/out" 2>"$work/err" &
session_pid=$!
exec 3>"$work/in"

results_seen=0
turn() {
	local label="$1"
	jq -cn --arg text "$PROMPT" '{type:"user", message:{role:"user", content:[{type:"text", text:$text}]}}' >&3
	local deadline=$((SECONDS + TURN_TIMEOUT)) subtype=""
	while [ "$SECONDS" -lt "$deadline" ]; do
		local count
		count="$(grep -c '"type":"result"' "$work/out" || true)"
		if [ "$count" -gt "$results_seen" ]; then
			results_seen="$count"
			subtype="$(grep '"type":"result"' "$work/out" | tail -1 | jq -r '.subtype // "unknown"')"
			break
		fi
		sleep 1
	done
	record --arg label "$label" --arg subtype "$subtype" \
		'{step:"turn", after:$label, answered:($subtype != ""), subtype:(if $subtype == "" then null else $subtype end)}'
}

switch_to() {
	local ref="$1" code=0
	kyomei switch "$ref" --json >"$work/switch.json" 2>"$work/switch.err" || code=$?
	record --arg ref "$ref" --argjson code "$code" --slurpfile out <(cat "$work/switch.json" 2>/dev/null || true) \
		--argjson list "$(kyomei list --json)" \
		'{step:"switch", ref:$ref, exit:$code, result:($out[0] // null), activeAccountNumber:$list.activeAccountNumber}'
}

turn "session-start"
switch_to "$REF_A"
turn "switch-$REF_A"
switch_to "$REF_B"
turn "switch-$REF_B"
switch_to "$REF_A"
turn "switch-back-$REF_A"

exec 3>&-
wait "$session_pid" || true
record --arg errLines "$(wc -l <"$work/err")" '{step:"end", sessionStderrLines:($errLines | tonumber)}'
echo "recorded $summary"
