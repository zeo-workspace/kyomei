#!/usr/bin/env bash
# In-place swap probe (Zeo/kyomei quota swap proposal, P0, 2026-12-03).
#
# Does a RUNNING Claude Code session use a credential rewritten under it on its
# very next request? kyomei's automatic swap depends on it: the swap rewrites the
# badge in the project's Claude folder and never restarts the session.
#
# The proof cannot come from a token held in memory: REF_A must be an account
# that is OUT of quota (its weekly or 5 h window at 100 %), so a turn on it is
# refused. The probe opens one stream-json session on REF_A, sends a turn
# (expected: refused), delivers REF_B into the same folder in place, and sends
# another turn. Answered = the session re-read the credential.
#
# Nothing is revoked or renewed on purpose; the scratch folder is forgotten and
# removed at the end. Records no token: only results' subtype/is_error and the
# first words of a refusal.
# The jq programs below are single-quoted on purpose: $name is jq's, not the shell's.
# shellcheck disable=SC2016
set -euo pipefail

REF_A="${1:?usage: run_probe.sh EXHAUSTED_REF FRESH_REF [OUT_DIR]}"
REF_B="${2:?usage: run_probe.sh EXHAUSTED_REF FRESH_REF [OUT_DIR]}"
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
OUT_DIR="${3:-$HERE/results}"
CLAUDE_BIN="${CLAUDE_BIN:-claude}"
KYOMEI_BIN="${KYOMEI_BIN:-kyomei}"
TURN_TIMEOUT="${TURN_TIMEOUT:-180}"
PROMPT="reply with exactly: ok"

for tool in "$CLAUDE_BIN" "$KYOMEI_BIN" jq mkfifo; do
	command -v "$tool" >/dev/null || {
		echo "missing required tool: $tool" >&2
		exit 1
	}
done

mkdir -p "$OUT_DIR"
stamp="$(date -u +%Y-%m-%dT%H%M%SZ)"
summary="$OUT_DIR/summary.$stamp.ndjson"
work="$(mktemp -d)"
dir="$work/claude"
mkdir -m 700 "$dir"
cleanup() {
	exec 3>&- 2>/dev/null || true
	kill "${session_pid:-}" 2>/dev/null || true
	"$KYOMEI_BIN" forget --config-dir "$dir" >/dev/null 2>&1 || true
	rm -rf "$work"
}
trap cleanup EXIT

record() {
	jq -cn "$@" >>"$summary"
}

deliver() {
	local ref="$1" code=0
	"$KYOMEI_BIN" deliver "$ref" --config-dir "$dir" --json >"$work/deliver.json" 2>"$work/deliver.err" || code=$?
	record --arg ref "$ref" --argjson code "$code" \
		--argjson account "$(jq '.delivered.account // null' "$work/deliver.json" 2>/dev/null || echo null)" \
		'{step:"deliver", ref:$ref, exit:$code, account:$account}'
}

record --arg claude "$("$CLAUDE_BIN" --version)" --arg kyomei "$("$KYOMEI_BIN" version)" --arg at "$stamp" \
	'{step:"start", at:$at, claudeVersion:$claude, kyomeiVersion:$kyomei}'

deliver "$REF_A"
mkfifo "$work/in"
CLAUDE_CONFIG_DIR="$dir" ANTHROPIC_API_KEY="" ANTHROPIC_AUTH_TOKEN="" CLAUDE_CODE_OAUTH_TOKEN="" \
	"$CLAUDE_BIN" -p --input-format stream-json --output-format stream-json --verbose \
	--model haiku <"$work/in" >"$work/out" 2>"$work/err" &
session_pid=$!
exec 3>"$work/in"

results_seen=0
turn() {
	local label="$1"
	jq -cn --arg text "$PROMPT" '{type:"user", message:{role:"user", content:[{type:"text", text:$text}]}}' >&3
	local deadline=$((SECONDS + TURN_TIMEOUT)) line=""
	while [ "$SECONDS" -lt "$deadline" ]; do
		local count
		count="$(grep -c '"type":"result"' "$work/out" || true)"
		if [ "$count" -gt "$results_seen" ]; then
			results_seen="$count"
			line="$(grep '"type":"result"' "$work/out" | tail -1)"
			break
		fi
		sleep 1
	done
	record --arg label "$label" --argjson r "${line:-null}" \
		'{step:"turn", after:$label, answered:($r != null),
		  subtype:($r.subtype // null), isError:($r.is_error // null),
		  text:(($r.result // "") | tostring | .[0:120])}'
}

turn "session-on-$REF_A"
deliver "$REF_B"
turn "in-place-swap-to-$REF_B"

exec 3>&-
wait "$session_pid" || true
record --arg errLines "$(wc -l <"$work/err")" --arg rl "$(grep -c '"rate_limit_event"' "$work/out" || true)" \
	'{step:"end", sessionStderrLines:($errLines | tonumber), rateLimitEvents:($rl | tonumber)}'
echo "recorded $summary"
