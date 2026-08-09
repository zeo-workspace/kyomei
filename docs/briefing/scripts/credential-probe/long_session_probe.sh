#!/usr/bin/env bash
# Long-session probe -- the gap left open by run_probe.sh.
#
# run_probe.sh drives `claude -p`, which lives for seconds, so Claude Code's
# background refresh timer never fires. This one keeps interactive sessions
# alive for hours under a pty and watches what the timer does.
#
# Two sessions run side by side, each with its own capture server and forward
# proxy:
#
#   A · refreshToken ABSENT   -- does the keyring design survive hours, not just
#                                seconds?
#   B · refreshToken SENTINEL -- the instrument. A failing refresh blanks the
#                                credential (see README, case 05), so the moment
#                                the damage appears marks the moment the timer
#                                fired.
#
# Same safety rules as run_probe.sh: fake credentials, throwaway config dirs,
# the real ~/.claude is never touched, and no header value is ever recorded.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
OUT_DIR="${1:-$HERE/results-long}"
DURATION="${DURATION:-7200}"        # 2 h -- long enough for an hourly timer
POLL_EVERY="${POLL_EVERY:-30}"
EXPIRES_IN="${EXPIRES_IN:-600}"     # badge dies 10 min into the run
PROMPT_AT="${PROMPT_AT:-20}"        # when to type into the session, in seconds

SEEDED_TOKEN="sk-ant-oat01-PROBEFAKE-DO-NOT-USE"
SENTINEL_REFRESH="sk-ant-ort01-PROBESENTINEL-INVALID"

for tool in claude jq python3 script shred; do
	command -v "$tool" >/dev/null || { echo "missing required tool: $tool" >&2; exit 1; }
done

mkdir -p "$OUT_DIR"
: > "$OUT_DIR/timeline.ndjson"

pick_port() {
	python3 -c 'import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()'
}

# Shape only: which keys exist and how long each value is. Never the values.
# Case 05 taught that the damage to look for is "all keys present, values
# zeroed" -- a key list alone reports that as healthy.
snapshot() {
	local file="$1"
	[ -f "$file" ] || { echo '{"present":false}'; return; }
	local meta
	meta=$(stat -c '{"size":%s,"mtime":%Y}' "$file")
	jq -c --argjson meta "$meta" \
		'{present:true, size:$meta.size, mtime:$meta.mtime,
		  value_lengths:((.claudeAiOauth // {})
		    | map_values(if type == "string" then length
		                 elif type == "array" then length
		                 else . end))}' \
		"$file" 2>/dev/null || echo '{"present":true,"parsable":false}'
}

declare -A DIR API_PORT CONNECT_PORT API_PID CONNECT_PID SESSION_PID

start_variant() {
	local tag="$1" mode="$2" dir now expires

	dir=$(mktemp -d); DIR[$tag]="$dir"
	now=$(date +%s)
	expires=$(( (now + EXPIRES_IN) * 1000 ))

	local cred
	cred=$(jq -n --arg t "$SEEDED_TOKEN" --argjson e "$expires" \
		'{claudeAiOauth:{accessToken:$t, expiresAt:$e,
		  scopes:["user:inference","user:profile"], subscriptionType:"max"}}')
	if [ "$mode" = "sentinel" ]; then
		cred=$(jq --arg r "$SENTINEL_REFRESH" --argjson re "$(( (now + 2592000) * 1000 ))" \
			'.claudeAiOauth += {refreshToken:$r, refreshTokenExpiresAt:$re}' <<<"$cred")
	fi
	printf '%s\n' "$cred" > "$dir/.credentials.json"
	chmod 600 "$dir/.credentials.json"

	# hasTrustDialogAccepted keeps the interactive session from parking on the
	# "do you trust this folder?" prompt, which would freeze the whole run.
	jq -n --arg d "$dir" \
		'{oauthAccount:{accountUuid:"00000000-0000-0000-0000-000000000000",
		   emailAddress:"probe@example.invalid",
		   organizationUuid:"00000000-0000-0000-0000-000000000001",
		   organizationName:"Probe"},
		  hasCompletedOnboarding:true,
		  projects:{($d):{hasTrustDialogAccepted:true, allowedTools:[]}}}' \
		> "$dir/.claude.json"
	echo '{"mcpServers":{}}' > "$dir/mcp.json"

	API_PORT[$tag]=$(pick_port); CONNECT_PORT[$tag]=$(pick_port)
	: > "$OUT_DIR/$tag.api.ndjson"; : > "$OUT_DIR/$tag.connect.ndjson"

	PROBE_STATUS=400 PROBE_SEEDED_TOKEN="$SEEDED_TOKEN" \
		python3 "$HERE/probe_api.py" "${API_PORT[$tag]}" "$OUT_DIR/$tag.api.ndjson" &
	API_PID[$tag]=$!
	PROBE_CONNECT_MODE=tunnel \
		python3 "$HERE/probe_connect.py" "${CONNECT_PORT[$tag]}" "$OUT_DIR/$tag.connect.ndjson" &
	CONNECT_PID[$tag]=$!
	sleep 1

	# `tail -f` on a file keeps stdin open forever, so the session never sees
	# EOF and exits. Appending a line to that file types into the session.
	: > "$dir/stdin"
	(
		cd "$dir"
		tail -f "$dir/stdin" | setsid script -qfc "\
			env -u ANTHROPIC_API_KEY -u ANTHROPIC_AUTH_TOKEN -u CLAUDE_CODE_OAUTH_TOKEN \
			CLAUDE_CONFIG_DIR=$dir \
			ANTHROPIC_BASE_URL=http://127.0.0.1:${API_PORT[$tag]} \
			HTTPS_PROXY=http://127.0.0.1:${CONNECT_PORT[$tag]} \
			HTTP_PROXY=http://127.0.0.1:${CONNECT_PORT[$tag]} \
			NO_PROXY=127.0.0.1,localhost \
			CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 DISABLE_AUTOUPDATER=1 \
			claude --mcp-config $dir/mcp.json --strict-mcp-config" \
			"$dir/typescript"
	) >/dev/null 2>&1 &
	SESSION_PID[$tag]=$!

	echo "  $tag ($mode): dir=$dir api=${API_PORT[$tag]} connect=${CONNECT_PORT[$tag]}"
}

poll() {
	local tag="$1" elapsed="$2" alive=false
	kill -0 "${SESSION_PID[$tag]}" 2>/dev/null && alive=true
	jq -nc \
		--arg tag "$tag" --argjson elapsed "$elapsed" --argjson alive "$alive" \
		--arg ts "$(date -Is)" \
		--argjson cred "$(snapshot "${DIR[$tag]}/.credentials.json")" \
		--argjson api "$(wc -l < "$OUT_DIR/$tag.api.ndjson")" \
		--argjson connect "$(jq -s '[.[] | select(.target) | .target]
			| group_by(.) | map({key:.[0], value:length}) | from_entries' \
			"$OUT_DIR/$tag.connect.ndjson")" \
		'{ts:$ts, tag:$tag, elapsed_s:$elapsed, session_alive:$alive,
		  api_requests:$api, connect_hosts:$connect, credential:$cred}' \
		>> "$OUT_DIR/timeline.ndjson"
}

cleanup() {
	local tag
	for tag in A B; do
		[ -n "${SESSION_PID[$tag]:-}" ] && kill -- -"${SESSION_PID[$tag]}" 2>/dev/null || true
		[ -n "${API_PID[$tag]:-}" ] && kill "${API_PID[$tag]}" 2>/dev/null || true
		[ -n "${CONNECT_PID[$tag]:-}" ] && kill "${CONNECT_PID[$tag]}" 2>/dev/null || true
		if [ -n "${DIR[$tag]:-}" ]; then
			cp "${DIR[$tag]}/typescript" "$OUT_DIR/$tag.typescript" 2>/dev/null || true
			shred -u "${DIR[$tag]}/.credentials.json" 2>/dev/null || true
			rm -rf "${DIR[$tag]}"
		fi
	done
	pkill -f 'tail -f /tmp/.*/stdin' 2>/dev/null || true
}
trap cleanup EXIT

echo "long-session probe -- duration ${DURATION}s, poll ${POLL_EVERY}s, badge expires in ${EXPIRES_IN}s"
start_variant A absent
start_variant B sentinel

# elapsed_s counts from session launch, so the record covers the whole life of
# the session -- including the stretch before anything is typed. An earlier
# version started the clock after the prompt, which silently dropped every
# observation before it and made a long PROMPT_AT unreadable.
start=$(date +%s)
prompt_sent=false

while :; do
	elapsed=$(( $(date +%s) - start ))
	[ "$elapsed" -ge "$DURATION" ] && break

	# Set PROMPT_AT beyond EXPIRES_IN to type *after* the badge has died, which
	# is the case that matters once the refresh trigger is known to be
	# event-driven rather than clock-driven.
	if [ "$prompt_sent" = false ] && [ "$elapsed" -ge "$PROMPT_AT" ]; then
		for tag in A B; do printf 'oi\r' >> "${DIR[$tag]}/stdin"; done
		prompt_sent=true
		echo "  prompt sent at t=${elapsed}s"
	fi

	for tag in A B; do poll "$tag" "$elapsed"; done
	sleep "$POLL_EVERY"
done

for tag in A B; do poll "$tag" "$DURATION"; done
echo "done -- $(wc -l < "$OUT_DIR/timeline.ndjson") observations in $OUT_DIR/timeline.ndjson"
