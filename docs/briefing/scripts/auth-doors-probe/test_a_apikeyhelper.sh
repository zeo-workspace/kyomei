#!/usr/bin/env bash
# Test A -- does apiKeyHelper accept a *subscription* access token?
#
# Report 14 section 2.3 lists this as the door that would remove R-10 (the lock
# protocol), R-11 (atomic write), R-12 (mcpOAuth merge) and the five-minute
# margin, because nothing would ever write to the credential file. None of the
# thirteen surveyed projects uses it, so either nobody noticed or it does not
# work. This answers which.
#
# Nothing here writes to the real ~/.claude. Every case runs in a throwaway
# CLAUDE_CONFIG_DIR, which is also where Claude Code looks for the user-scope
# settings.json that carries apiKeyHelper -- so the real settings file is never
# touched either.
#
# The live access token IS read, because that is the thing under test. It is
# read at call time by the helper, never copied into a file this script keeps,
# and never printed. Access tokens do not rotate, so reading one consumes
# nothing.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
OUT_DIR="${1:-$HERE/results}"
REAL_CRED="$HOME/.claude/.credentials.json"
RUN_TIMEOUT="${RUN_TIMEOUT:-120}"
PROMPT="reply with exactly: ok"

for tool in claude jq python3 timeout curl; do
	command -v "$tool" >/dev/null || { echo "missing required tool: $tool" >&2; exit 1; }
done
[ -r "$REAL_CRED" ] || { echo "no live credential at $REAL_CRED" >&2; exit 1; }

mkdir -p "$OUT_DIR"
: > "$OUT_DIR/summary.ndjson"

pick_port() {
	python3 -c 'import socket
s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()'
}

wait_for_port() {
	for _ in $(seq 1 50); do
		python3 -c "import socket,sys
s = socket.socket(); sys.exit(0 if s.connect_ex(('127.0.0.1', $1)) == 0 else 1)" 2>/dev/null && return 0
		sleep 0.1
	done
	echo "port $1 never came up" >&2; return 1
}

# Shape of the credential file, never its contents -- same discipline as the R9
# probe: a renewed value is health, a missing key is damage, and a blanked value
# is the damage that a key list alone would miss.
snapshot() {
	[ -f "$1" ] || { echo '{"present":false}'; return; }
	jq -c --argjson meta "$(stat -c '{"size":%s,"mtime":%Y}' "$1")" \
		'{present:true, size:$meta.size, mtime:$meta.mtime, keys_top:(keys),
		  keys_oauth:((.claudeAiOauth // {}) | keys),
		  value_lengths:((.claudeAiOauth // {})
		    | map_values(if type == "string" then length else . end))}' "$1" \
		2>/dev/null || echo '{"present":true,"parsable":false}'
}

# Subscription utilization, to the one decimal the endpoint exposes. Read before
# and after so a request that lands can be attributed. Note extra_usage is
# reported too: with it disabled on the account, an accepted request cannot have
# been billed anywhere but the subscription.
usage_snapshot() {
	local tok
	tok=$(jq -r '.claudeAiOauth.accessToken' "$REAL_CRED")
	curl -sS --max-time 20 \
		-H "Authorization: Bearer $tok" \
		-H "anthropic-beta: oauth-2025-04-20" \
		-H "User-Agent: claude-cli/2.1.224 (external, cli)" \
		https://api.anthropic.com/api/oauth/usage 2>/dev/null \
		| jq -c '{five_hour:.five_hour.utilization, seven_day:.seven_day.utilization,
		          extra_usage_enabled:.extra_usage.is_enabled}' 2>/dev/null \
		|| echo '{"error":"usage read failed"}'
}

# A throwaway config dir that looks onboarded, with no MCP servers, so the run
# exercises authentication and nothing else.
seed_dir() {
	local dir="$1"
	cat > "$dir/.claude.json" <<-'EOF'
		{"oauthAccount":{"accountUuid":"00000000-0000-0000-0000-000000000000",
		"emailAddress":"probe@example.invalid",
		"organizationUuid":"00000000-0000-0000-0000-000000000001",
		"organizationName":"Probe"},"hasCompletedOnboarding":true}
	EOF
	echo '{"mcpServers":{}}' > "$dir/mcp.json"
}

# Prints the live access token on stdout. This is the artifact under test: in
# production it would be the kyomei agent handing out a short-lived badge.
write_helper() {
	cat > "$1/helper.sh" <<-EOF
		#!/usr/bin/env bash
		set -euo pipefail
		jq -r '.claudeAiOauth.accessToken' "$REAL_CRED"
	EOF
	chmod 700 "$1/helper.sh"
}

# mode: helper    -> apiKeyHelper set, NO credential file (forces the door open)
#       seeded    -> credential file with the live badge, refreshToken OMITTED
#                    (R9 section 3: a placeholder refresh token destroys the badge)
#       authtoken -> ANTHROPIC_AUTH_TOKEN, precedence 2. Added after A1 failed:
#                    apiKeyHelper output goes out as BOTH X-Api-Key and Bearer,
#                    and X-Api-Key is the likelier one the server honours, so a
#                    subscription token would be judged as a malformed API key.
#                    This door sends Bearer only -- the shape the OAuth path uses.
#       oauthtoken -> CLAUDE_CODE_OAUTH_TOKEN, precedence 5. Intended for the
#                    setup-token of test B; tried here with an access token to
#                    separate "wrong token kind" from "wrong door".
# target: real  -> api.anthropic.com, answers "is it accepted"
#         capture -> local server, answers "which header carries it"
run_case() {
	local name="$1" mode="$2" target="$3"
	local dir rc port pid before after usage_before usage_after api_log
	local -a token_env=()

	dir=$(mktemp -d)
	seed_dir "$dir"
	api_log="$OUT_DIR/$name.api.ndjson"
	: > "$api_log"

	case "$mode" in
	helper)
		write_helper "$dir"
		jq -n --arg h "$dir/helper.sh" '{apiKeyHelper:$h}' > "$dir/settings.json"
		;;
	seeded)
		# refreshToken deliberately absent -- see the header comment.
		jq '{claudeAiOauth:{accessToken:.claudeAiOauth.accessToken,
		     expiresAt:.claudeAiOauth.expiresAt,
		     scopes:.claudeAiOauth.scopes,
		     subscriptionType:.claudeAiOauth.subscriptionType}}' \
			"$REAL_CRED" > "$dir/.credentials.json"
		chmod 600 "$dir/.credentials.json"
		echo '{}' > "$dir/settings.json"
		;;
	authtoken)
		echo '{}' > "$dir/settings.json"
		token_env=(ANTHROPIC_AUTH_TOKEN="$(jq -r '.claudeAiOauth.accessToken' "$REAL_CRED")")
		;;
	oauthtoken)
		echo '{}' > "$dir/settings.json"
		token_env=(CLAUDE_CODE_OAUTH_TOKEN="$(jq -r '.claudeAiOauth.accessToken' "$REAL_CRED")")
		;;
	*) echo "unknown mode: $mode" >&2; return 1 ;;
	esac

	local -a base_url_env=()
	if [ "$target" = "capture" ]; then
		port=$(pick_port)
		PROBE_STATUS=400 PROBE_SEEDED_TOKEN="$(jq -r '.claudeAiOauth.accessToken' "$REAL_CRED")" \
			python3 "$HERE/../credential-probe/probe_api.py" "$port" "$api_log" &
		pid=$!
		wait_for_port "$port"
		base_url_env=(ANTHROPIC_BASE_URL="http://127.0.0.1:$port")
	fi

	before=$(snapshot "$dir/.credentials.json")
	usage_before=$([ "$target" = real ] && usage_snapshot || echo 'null')

	echo "  -> $name (mode=$mode, target=$target)"

	# The three unsets come first: any one of them set makes Claude Code skip
	# the path under test and turn the run into a silent false positive.
	rc=0
	(
		cd "$dir"
		timeout "$RUN_TIMEOUT" env \
			-u ANTHROPIC_API_KEY -u ANTHROPIC_AUTH_TOKEN -u CLAUDE_CODE_OAUTH_TOKEN \
			CLAUDE_CONFIG_DIR="$dir" \
			"${token_env[@]}" \
			"${base_url_env[@]}" \
			DISABLE_AUTOUPDATER=1 \
			claude -p "$PROMPT" --mcp-config "$dir/mcp.json" --strict-mcp-config
	) > "$OUT_DIR/$name.stdout" 2> "$OUT_DIR/$name.stderr" || rc=$?

	after=$(snapshot "$dir/.credentials.json")
	usage_after=$([ "$target" = real ] && usage_snapshot || echo 'null')

	if [ "$target" = "capture" ]; then
		kill "$pid" 2>/dev/null || true
		wait "$pid" 2>/dev/null || true
	fi

	jq -nc \
		--arg name "$name" --arg mode "$mode" --arg target "$target" \
		--argjson rc "$rc" --argjson before "$before" --argjson after "$after" \
		--argjson usage_before "$usage_before" --argjson usage_after "$usage_after" \
		--argjson api "$(jq -s '.' "$api_log")" \
		--arg stdout_tail "$(tail -c 1500 "$OUT_DIR/$name.stdout")" \
		--arg stderr_tail "$(tail -c 1500 "$OUT_DIR/$name.stderr")" \
		'{name:$name, mode:$mode, target:$target, exit_code:$rc,
		  captured_requests:($api|length),
		  header_shape:[$api[] | {auth_matches_seeded, used_api_key_header}],
		  credential_before:$before, credential_after:$after,
		  credential_rewritten:($before.mtime != $after.mtime),
		  usage_before:$usage_before, usage_after:$usage_after,
		  stdout:$stdout_tail, stderr:$stderr_tail}' >> "$OUT_DIR/summary.ndjson"

	[ -f "$dir/.credentials.json" ] && shred -u "$dir/.credentials.json" 2>/dev/null
	rm -rf "$dir"
}

echo "test-A -- claude $(claude --version 2>/dev/null || echo '?')"
echo "results -> $OUT_DIR"

#         name                  mode        target
run_case "A0-seeded-real"       seeded      real     # control: badge in a file, real API
run_case "A1-helper-real"       helper      real     # the question: helper, real API
run_case "A2-helper-capture"    helper      capture  # which header carries the token
run_case "A3-authtoken-real"    authtoken   real     # Bearer-only door, real API
run_case "A4-authtoken-capture" authtoken   capture  # confirm Bearer-only shape
run_case "A5-oauthtoken-real"   oauthtoken  real     # wrong door or wrong token kind?

echo
echo "done -- $(wc -l < "$OUT_DIR/summary.ndjson") cases"
