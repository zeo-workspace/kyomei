#!/usr/bin/env bash
# Test C -- does one credential serve two origins at once?
#
# This is the load-bearing question of the whole design. The keyring architecture
# (report 8) assumes a coordinator can hand the same badge to several machines.
# If the server rejects concurrent use of one credential from two devices, the
# keyring is dead and only the relay survives.
#
# Two throwaway CLAUDE_CONFIG_DIRs stand in for two machines. Each gets its own
# machineID -- the 256-bit device identifier that report 2 section 1.4 describes
# as travelling with account_uuid and organization_uuid -- so the server sees two
# devices, which is the property under test. Same host and same IP, so this
# measures the credential rule and not the network story.
#
# Sequence, each stage only meaningful if the previous passed:
#   C0  one origin alone            control: the seeding works at all
#   C1  origin 1, then origin 2     sequential reuse
#   C2  both at the same instant    concurrent reuse -- the actual question
#   C3  alternating for a while     does anything degrade with repetition
#
# Run for two credential kinds, because they may be governed differently:
#   oat   the one-year setup-token  (CLAUDE_CODE_OAUTH_TOKEN)
#   sub   the subscription badge in .credentials.json, refreshToken OMITTED
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
OUT_DIR="${1:-$HERE/results-c}"
OAT_FILE="${OAT_FILE:?set OAT_FILE to the 0600 file holding the one-year token}"
REAL_CRED="$HOME/.claude/.credentials.json"
RUN_TIMEOUT="${RUN_TIMEOUT:-120}"
PROMPT="reply with exactly: ok"
C3_ROUNDS="${C3_ROUNDS:-3}"

for tool in claude jq timeout; do
	command -v "$tool" >/dev/null || { echo "missing required tool: $tool" >&2; exit 1; }
done
[ -r "$OAT_FILE" ] || { echo "cannot read $OAT_FILE" >&2; exit 1; }
[ -r "$REAL_CRED" ] || { echo "no live credential" >&2; exit 1; }

mkdir -p "$OUT_DIR"
: > "$OUT_DIR/summary.ndjson"

# Distinct 256-bit device identities, fixed rather than random so a rerun is
# comparable to this one.
MACHINE_1="1111111111111111111111111111111111111111111111111111111111111111"
MACHINE_2="2222222222222222222222222222222222222222222222222222222222222222"

make_origin() { # $1=dir  $2=machineID  $3=kind
	local dir="$1" mid="$2" kind="$3"
	mkdir -p "$dir"
	jq -n --arg mid "$mid" \
		'{machineID:$mid, hasCompletedOnboarding:true,
		  oauthAccount:{accountUuid:"00000000-0000-0000-0000-000000000000",
		                emailAddress:"probe@example.invalid",
		                organizationUuid:"00000000-0000-0000-0000-000000000001",
		                organizationName:"Probe"}}' > "$dir/.claude.json"
	echo '{"mcpServers":{}}' > "$dir/mcp.json"
	echo '{}' > "$dir/settings.json"
	if [ "$kind" = "sub" ]; then
		# refreshToken deliberately absent: R9 section 3 measured that a
		# placeholder makes the client wipe the badge it was just handed.
		jq '{claudeAiOauth:{accessToken:.claudeAiOauth.accessToken,
		     expiresAt:.claudeAiOauth.expiresAt,
		     scopes:.claudeAiOauth.scopes,
		     subscriptionType:.claudeAiOauth.subscriptionType}}' \
			"$REAL_CRED" > "$dir/.credentials.json"
		chmod 600 "$dir/.credentials.json"
	fi
}

# Fires one request from one origin. Writes its own result line so a concurrent
# pair can be reconstructed afterwards from the timestamps.
fire() { # $1=stage $2=origin_label $3=dir $4=kind
	local stage="$1" label="$2" dir="$3" kind="$4" rc=0 t0 t1
	local -a tok_env=()
	[ "$kind" = "oat" ] && tok_env=(CLAUDE_CODE_OAUTH_TOKEN="$(cat "$OAT_FILE")")

	t0=$(date -u +%s.%N)
	(
		cd "$dir"
		timeout "$RUN_TIMEOUT" env \
			-u ANTHROPIC_API_KEY -u ANTHROPIC_AUTH_TOKEN -u CLAUDE_CODE_OAUTH_TOKEN \
			CLAUDE_CONFIG_DIR="$dir" \
			"${tok_env[@]}" \
			DISABLE_AUTOUPDATER=1 \
			claude -p "$PROMPT" --mcp-config "$dir/mcp.json" --strict-mcp-config
	) > "$OUT_DIR/$stage-$label.out" 2> "$OUT_DIR/$stage-$label.err" || rc=$?
	t1=$(date -u +%s.%N)

	jq -nc --arg stage "$stage" --arg origin "$label" --arg kind "$kind" \
		--argjson rc "$rc" --argjson t0 "$t0" --argjson t1 "$t1" \
		--arg out "$(tr -d '\n' < "$OUT_DIR/$stage-$label.out" | head -c 300)" \
		--arg err "$(tr -d '\n' < "$OUT_DIR/$stage-$label.err" | head -c 300)" \
		'{stage:$stage, origin:$origin, kind:$kind, exit_code:$rc,
		  started:$t0, ended:$t1, seconds:(($t1-$t0)*1000|round/1000),
		  stdout:$out, stderr:$err}' >> "$OUT_DIR/summary.ndjson"
}

run_kind() {
	local kind="$1" d1 d2
	d1=$(mktemp -d); d2=$(mktemp -d)
	make_origin "$d1" "$MACHINE_1" "$kind"
	make_origin "$d2" "$MACHINE_2" "$kind"

	echo "== kind=$kind =="
	echo "  C0 single origin"
	fire "C0-$kind" origin1 "$d1" "$kind"

	echo "  C1 sequential"
	fire "C1-$kind" origin1 "$d1" "$kind"
	fire "C1-$kind" origin2 "$d2" "$kind"

	echo "  C2 concurrent"
	fire "C2-$kind" origin1 "$d1" "$kind" &
	local p1=$!
	fire "C2-$kind" origin2 "$d2" "$kind" &
	local p2=$!
	wait "$p1" "$p2"

	echo "  C3 alternating x$C3_ROUNDS"
	local i
	for i in $(seq 1 "$C3_ROUNDS"); do
		fire "C3-$kind-r$i" origin1 "$d1" "$kind"
		fire "C3-$kind-r$i" origin2 "$d2" "$kind"
	done

	for d in "$d1" "$d2"; do
		[ -f "$d/.credentials.json" ] && shred -u "$d/.credentials.json" 2>/dev/null
		rm -rf "$d"
	done
}

echo "test-C -- claude $(claude --version 2>/dev/null || echo '?')"
echo "results -> $OUT_DIR"
run_kind oat
run_kind sub
echo
echo "done -- $(wc -l < "$OUT_DIR/summary.ndjson") firings"
