#!/usr/bin/env bash
# Credential probe -- does Claude Code work with an access token and no refresh
# token? That question decides the whole team architecture (see docs/08 section 6),
# so it is answered before any product code is written.
#
# Nothing here touches the real credential. Every run gets a throwaway
# CLAUDE_CONFIG_DIR seeded with a fake token, and the API traffic is answered by
# a local capture server that never forwards anything upstream.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
OUT_DIR="${1:-$HERE/results}"
RUN_TIMEOUT="${RUN_TIMEOUT:-90}"
PROMPT="reply with exactly: ok"

# Fake, and shaped like the real thing only so that any format validation sees
# what it expects. It is never sent anywhere but the local capture server.
SEEDED_TOKEN="sk-ant-oat01-PROBEFAKE-DO-NOT-USE"
SENTINEL_REFRESH="sk-ant-ort01-PROBESENTINEL-INVALID"
CONTROL_REFRESH="sk-ant-ort01-PROBEFAKE-DO-NOT-USE"

for tool in claude jq python3 timeout shred; do
	command -v "$tool" >/dev/null || { echo "missing required tool: $tool" >&2; exit 1; }
done

mkdir -p "$OUT_DIR"
: > "$OUT_DIR/summary.ndjson"

pick_port() {
	python3 -c 'import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()'
}

wait_for_port() {
	local port="$1"
	for _ in $(seq 1 50); do
		if python3 -c "import socket,sys
s = socket.socket()
sys.exit(0 if s.connect_ex(('127.0.0.1', $port)) == 0 else 1)" 2>/dev/null; then
			return 0
		fi
		sleep 0.1
	done
	echo "port $port never came up" >&2
	return 1
}

# Records the shape of the credential file, never its contents. A renewed token
# is health, a missing key is damage -- so the invariant is the key list, not a
# hash of the values.
snapshot() {
	local file="$1"
	if [ ! -f "$file" ]; then
		echo '{"present":false}'
		return
	fi
	local meta
	meta=$(stat -c '{"size":%s,"mtime":%Y}' "$file")
	# value_lengths is shape, not content: it shows *which* field was blanked
	# when a write happens, without ever reading a secret out of the file.
	jq -c --argjson meta "$meta" \
		'{present:true, size:$meta.size, mtime:$meta.mtime,
		  keys_top:(keys), keys_oauth:((.claudeAiOauth // {}) | keys),
		  value_lengths:((.claudeAiOauth // {})
		    | map_values(if type == "string" then length
		                 elif type == "array" then length
		                 else . end))}' \
		"$file" 2>/dev/null || echo '{"present":true,"parsable":false}'
}

seed_config_dir() {
	local dir="$1" mode="$2" offset="$3" now expires refresh_expires
	now=$(date +%s)
	expires=$(( (now + offset) * 1000 ))
	refresh_expires=$(( (now + 2592000) * 1000 ))

	local base
	base=$(jq -n --arg t "$SEEDED_TOKEN" --argjson e "$expires" \
		'{claudeAiOauth:{accessToken:$t, expiresAt:$e,
		  scopes:["user:inference","user:profile"], subscriptionType:"max"}}')

	case "$mode" in
	absent)
		printf '%s\n' "$base" > "$dir/.credentials.json" ;;
	sentinel)
		jq --arg r "$SENTINEL_REFRESH" --argjson re "$refresh_expires" \
			'.claudeAiOauth += {refreshToken:$r, refreshTokenExpiresAt:$re}' \
			<<<"$base" > "$dir/.credentials.json" ;;
	present)
		jq --arg r "$CONTROL_REFRESH" --argjson re "$refresh_expires" \
			'.claudeAiOauth += {refreshToken:$r, refreshTokenExpiresAt:$re}' \
			<<<"$base" > "$dir/.credentials.json" ;;
	*)
		echo "unknown refresh mode: $mode" >&2; return 1 ;;
	esac
	chmod 600 "$dir/.credentials.json"

	cat > "$dir/.claude.json" <<-'EOF'
		{"oauthAccount":{"accountUuid":"00000000-0000-0000-0000-000000000000",
		"emailAddress":"probe@example.invalid",
		"organizationUuid":"00000000-0000-0000-0000-000000000001",
		"organizationName":"Probe"},"hasCompletedOnboarding":true}
	EOF
	echo '{"mcpServers":{}}' > "$dir/mcp.json"
}

run_case() {
	local name="$1" mode="$2" offset="$3" status="$4" connect_mode="${5:-tunnel}"
	local dir api_port connect_port api_pid connect_pid rc before after

	# PROBE_ONLY=<substring> runs a subset, for smoke-testing the harness itself.
	if [ -n "${PROBE_ONLY:-}" ] && [[ "$name" != *"$PROBE_ONLY"* ]]; then
		return 0
	fi

	dir=$(mktemp -d)
	seed_config_dir "$dir" "$mode" "$offset"
	before=$(snapshot "$dir/.credentials.json")

	api_port=$(pick_port)
	connect_port=$(pick_port)
	: > "$OUT_DIR/$name.api.ndjson"
	: > "$OUT_DIR/$name.connect.ndjson"

	PROBE_STATUS="$status" PROBE_SEEDED_TOKEN="$SEEDED_TOKEN" \
		python3 "$HERE/probe_api.py" "$api_port" "$OUT_DIR/$name.api.ndjson" &
	api_pid=$!
	PROBE_CONNECT_MODE="$connect_mode" \
		python3 "$HERE/probe_connect.py" "$connect_port" "$OUT_DIR/$name.connect.ndjson" &
	connect_pid=$!
	wait_for_port "$api_port"
	wait_for_port "$connect_port"

	echo "  -> $name (refresh=$mode, expires=${offset}s, status=$status)"

	# cd into the throwaway dir so no project CLAUDE.md or settings leak in.
	# The unset vars come first: any one of them set would make Claude Code skip
	# OAuth entirely and turn the whole run into a silent false positive.
	rc=0
	(
		cd "$dir"
		timeout "$RUN_TIMEOUT" env \
			-u ANTHROPIC_API_KEY -u ANTHROPIC_AUTH_TOKEN -u CLAUDE_CODE_OAUTH_TOKEN \
			CLAUDE_CONFIG_DIR="$dir" \
			ANTHROPIC_BASE_URL="http://127.0.0.1:$api_port" \
			HTTPS_PROXY="http://127.0.0.1:$connect_port" \
			HTTP_PROXY="http://127.0.0.1:$connect_port" \
			NO_PROXY="127.0.0.1,localhost" \
			CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 \
			DISABLE_AUTOUPDATER=1 \
			claude -p "$PROMPT" --mcp-config "$dir/mcp.json" --strict-mcp-config
	) > "$OUT_DIR/$name.stdout" 2> "$OUT_DIR/$name.stderr" || rc=$?

	after=$(snapshot "$dir/.credentials.json")

	kill "$api_pid" "$connect_pid" 2>/dev/null || true
	wait "$api_pid" "$connect_pid" 2>/dev/null || true

	# Counted per host, not just listed: a healthy control already dials
	# api.anthropic.com for background traffic, so only the delta against that
	# baseline can be read as a refresh attempt.
	jq -nc \
		--arg name "$name" --arg mode "$mode" --argjson offset "$offset" \
		--argjson status "$status" --argjson rc "$rc" \
		--argjson before "$before" --argjson after "$after" \
		--argjson api "$(jq -s '.' "$OUT_DIR/$name.api.ndjson")" \
		--argjson connect "$(jq -s '[.[] | select(.target) | .target]
			| group_by(.) | map({key:.[0], value:length}) | from_entries' \
			"$OUT_DIR/$name.connect.ndjson")" \
		--arg stderr_tail "$(tail -c 2000 "$OUT_DIR/$name.stderr")" \
		--arg stdout_tail "$(tail -c 2000 "$OUT_DIR/$name.stdout")" \
		'{name:$name, refresh:$mode, expires_offset_s:$offset, api_status:$status,
		  exit_code:$rc, requests:($api|length),
		  auth_matches_seeded:[$api[].auth_matches_seeded],
		  connect_hosts:$connect,
		  credential_before:$before, credential_after:$after,
		  credential_keys_changed:($before.keys_oauth != $after.keys_oauth),
		  credential_rewritten:($before.mtime != $after.mtime),
		  stdout:$stdout_tail, stderr:$stderr_tail}' \
		>> "$OUT_DIR/summary.ndjson"

	shred -u "$dir/.credentials.json" 2>/dev/null || true
	rm -rf "$dir"
}

echo "credential-probe -- claude $(claude --version 2>/dev/null || echo '?')"
echo "results -> $OUT_DIR"

#          name                  refresh    expires_offset  api_status
run_case "01-absent-far"        absent      2592000         400
run_case "02a-absent-60min"     absent         3600         400
run_case "02b-absent-15min"     absent          900         400
run_case "02c-absent-5min"      absent          300         400
run_case "02d-absent-1min"      absent           60         400
run_case "03-absent-expired"    absent          -60         400
run_case "04-absent-401"        absent      2592000         401
run_case "05-sentinel-expired"  sentinel        -60         400
run_case "06-control-healthy"   present     2592000         400
# Same control with the forward proxy refusing every CONNECT. If the outcome
# matches case 06, the background traffic to api.anthropic.com is inert and can
# be subtracted from every other reading without argument.
run_case "07-control-offline"   present     2592000         400   refuse

# Margin sweep. Once the long-session probe showed the refresh trigger is
# event-driven rather than clock-driven, the only question left is how much life
# a badge must have at startup for Claude Code to accept it instead of trying to
# renew. A failing renewal blanks the credential, so the offset where the wipe
# first appears IS the margin -- the number the keyring's agent needs.
run_case "08a-margin-30min"     sentinel       1800         400
run_case "08b-margin-15min"     sentinel        900         400
run_case "08c-margin-10min"     sentinel        600         400
run_case "08d-margin-5min"      sentinel        300         400
run_case "08e-margin-2min"      sentinel        120         400
run_case "08f-margin-9min"      sentinel        540         400
run_case "08g-margin-8min"      sentinel        480         400
run_case "08h-margin-7min"      sentinel        420         400
run_case "08i-margin-6min"      sentinel        360         400

echo
echo "done -- $(wc -l < "$OUT_DIR/summary.ndjson") cases in $OUT_DIR/summary.ndjson"
