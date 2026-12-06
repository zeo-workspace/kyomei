#!/usr/bin/env bash
# Mid-turn swap probe (2026-12-06): which account serves each request of a turn when kyomei
# rewrites the badge under a RUNNING Claude Code session?
#
#     run_midturn_probe.sh REF_A REF_B [OUT_DIR]
#
# The in-place swap probe of 2026-12-03 proved the swap between two turns, with an exhausted
# account. This one needs no exhausted account: the session talks to the API through
# token-hash-proxy.mjs (ANTHROPIC_BASE_URL), which records the SHA-256 prefix of the bearer
# token of every request. Each `kyomei deliver` records the same prefix of the badge it wrote,
# so the summary shows, request by request, whose token went out.
#
#   T1  a turn waits on a tool for 40 s (python3, since the CLI refuses a bare `sleep`); REF_B
#       is delivered during the wait
#   T2  REF_B is delivered while a long answer is streaming; then one more turn
#   T3  a turn with thinking and a tool on REF_A; REF_B delivered; a follow-up turn that
#       sends the thinking blocks back
#   T4  two sessions on REF_A take turns while `kyomei renew REF_A` revokes the token they hold
#
# REF_A must have no session running on it (T4 renews it). Scratch config dirs only; they are
# forgotten and removed. No token, prompt text or answer beyond 120 characters is recorded.
# shellcheck disable=SC2016  # jq programs are single-quoted on purpose
set -euo pipefail

REF_A="${1:?usage: run_midturn_probe.sh REF_A REF_B [OUT_DIR]}"
REF_B="${2:?usage: run_midturn_probe.sh REF_A REF_B [OUT_DIR]}"
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
OUT_DIR="${3:-$HERE/results}"
CLAUDE_BIN="${CLAUDE_BIN:-claude}"
KYOMEI_BIN="${KYOMEI_BIN:-kyomei}"
ONLY="${ONLY:-T1 T2 T3 T4}"

for tool in "$CLAUDE_BIN" "$KYOMEI_BIN" jq node mkfifo sha256sum; do
	command -v "$tool" >/dev/null || {
		echo "missing required tool: $tool" >&2
		exit 1
	}
done

mkdir -p "$OUT_DIR"
stamp="$(date -u +%Y-%m-%dT%H%M%SZ)"
summary="$OUT_DIR/summary.$stamp.ndjson"
work="$(mktemp -d)"
proxy_log="$work/proxy.ndjson"
port="$(node -e 'const s=require("net").createServer().listen(0,"127.0.0.1",()=>{console.log(s.address().port);s.close()})')"
declare -a PIDS=() DIRS=()
declare -A FD=() SEEN=()

cleanup() {
	local pid dir name
	for name in "${!FD[@]}"; do eval "exec ${FD[$name]}>&-" 2>/dev/null || true; done
	for pid in "${PIDS[@]}"; do kill "$pid" 2>/dev/null || true; done
	for dir in "${DIRS[@]}"; do "$KYOMEI_BIN" forget --config-dir "$dir" >/dev/null 2>&1 || true; done
	kill "${proxy_pid:-}" 2>/dev/null || true
	rm -rf "$work"
}
trap cleanup EXIT

record() { jq -cn "$@" >>"$summary"; }

node "$HERE/token-hash-proxy.mjs" "$port" "$proxy_log" &
proxy_pid=$!
for _ in $(seq 50); do
	if grep -q '"listening"' "$proxy_log" 2>/dev/null; then break; fi
	sleep 0.1
done

# badge_hash <dir> -- the proxy's name for the token in <dir>'s badge.
badge_hash() { jq -rj '.claudeAiOauth.accessToken' "$1/.credentials.json" | sha256sum | cut -c1-12; }

deliver() {
	local test="$1" ref="$2" dir="$3" code=0
	"$KYOMEI_BIN" deliver "$ref" --config-dir "$dir" --json >"$work/deliver.json" 2>"$work/deliver.err" || code=$?
	record --arg test "$test" --arg ref "$ref" --arg dir "${dir##*/}" --argjson code "$code" --arg tok "$(badge_hash "$dir")" \
		'{test:$test, step:"deliver", ref:$ref, dir:$dir, exit:$code, tok:$tok}'
}

# start <name> <dir> [ENV=VALUE...] -- one stream-json session in <dir>, through the proxy.
start() {
	local name="$1" dir="$2" fd
	shift 2
	mkdir -p "$work/cwd-$name"
	mkfifo "$work/in-$name"
	(cd "$work/cwd-$name" && exec env -i HOME="$HOME" PATH="$PATH" TERM=dumb "$@" \
		CLAUDE_CONFIG_DIR="$dir" ANTHROPIC_BASE_URL="http://127.0.0.1:$port" \
		"$CLAUDE_BIN" -p --input-format stream-json --output-format stream-json --verbose \
		--model haiku --allowedTools 'Bash(python3:*)' 'Bash(echo:*)' \
		<"$work/in-$name" >"$work/out-$name" 2>"$work/err-$name") &
	PIDS+=("$!")
	exec {fd}>"$work/in-$name"
	FD[$name]="$fd"
	SEEN[$name]=0
}

send() {
	jq -cn --arg text "$2" '{type:"user", message:{role:"user", content:[{type:"text", text:$text}]}}' >&"${FD[$1]}"
}

# await <test> <name> <label> [timeout] -- wait for the turn's result line and record it.
await() {
	local test="$1" name="$2" label="$3" deadline=$((SECONDS + ${4:-180})) line="" count
	while [ "$SECONDS" -lt "$deadline" ]; do
		count="$(grep -c '"type":"result"' "$work/out-$name" || true)"
		if [ "$count" -gt "${SEEN[$name]}" ]; then
			SEEN[$name]="$count"
			line="$(grep '"type":"result"' "$work/out-$name" | tail -1)"
			break
		fi
		sleep 0.5
	done
	record --arg test "$test" --arg name "$name" --arg label "$label" --argjson r "${line:-null}" \
		'{test:$test, step:"turn", session:$name, label:$label, answered:($r != null),
		  subtype:($r.subtype // null), isError:($r.is_error // null), turns:($r.num_turns // null),
		  text:(($r.result // "") | tostring | .[0:120])}'
}

# requests <test> <from-line> -- the model requests the proxy saw since <from-line>, in order.
requests() {
	tail -n "+$(($2 + 1))" "$proxy_log" |
		jq -c --arg test "$1" 'select(.path | test("/v1/messages$")) | {test:$test, step:"request", event, id, tok, status:(.status // null), ms:(.ms // null), at}' >>"$summary"
}
mark() { wc -l <"$proxy_log"; }

# wait_for <file> <pattern> [seconds]
wait_for() {
	local deadline=$((SECONDS + ${3:-60}))
	while [ "$SECONDS" -lt "$deadline" ]; do
		if grep -q "$2" "$1" 2>/dev/null; then return 0; fi
		sleep 0.3
	done
	return 1
}

new_dir() {
	local dir="$work/claude-$1"
	mkdir -m 700 "$dir"
	DIRS+=("$dir")
	printf '%s' "$dir"
}

record --arg claude "$("$CLAUDE_BIN" --version)" --arg kyomei "$("$KYOMEI_BIN" version)" --arg at "$stamp" --arg a "$REF_A" --arg b "$REF_B" \
	'{step:"start", at:$at, claudeVersion:$claude, kyomeiVersion:$kyomei, refA:$a, refB:$b}'

if [[ " $ONLY " == *" T1 "* ]]; then
	dir="$(new_dir t1)" from="$(mark)"
	deliver T1 "$REF_A" "$dir"
	start t1 "$dir"
	send t1 'Use the Bash tool to run exactly this command: python3 -c "import time; time.sleep(40); print(40)" -- and after it finishes reply with exactly: done'
	if wait_for "$work/out-t1" '"tool_use"' 60; then
		sleep 10
		deliver T1 "$REF_B" "$dir"
	else
		record '{test:"T1", step:"note", text:"no tool_use seen within 60 s; delivered nothing"}'
	fi
	await T1 t1 "turn-with-tool-wait" 180
	requests T1 "$from"
fi

if [[ " $ONLY " == *" T2 "* ]]; then
	dir="$(new_dir t2)" from="$(mark)"
	deliver T2 "$REF_A" "$dir"
	start t2 "$dir"
	send t2 'Write the integers from 1 to 1500, one per line, and nothing else.'
	# The answer is streaming once the proxy shows a model request started and not ended.
	for _ in $(seq 200); do
		started="$(tail -n "+$((from + 1))" "$proxy_log" | jq -r 'select(.path|test("/v1/messages$")) | select(.event=="start") | .id' | sort -u | wc -l)"
		ended="$(tail -n "+$((from + 1))" "$proxy_log" | jq -r 'select(.path|test("/v1/messages$")) | select(.event=="end") | .id' | sort -u | wc -l)"
		[ "$started" -gt "$ended" ] && [ "$started" -ge 1 ] && break
		sleep 0.2
	done
	sleep 2
	deliver T2 "$REF_B" "$dir"
	record --argjson started "$started" --argjson ended "$ended" '{test:"T2", step:"note", text:"delivered while a model request was open", started:$started, ended:$ended}'
	await T2 t2 "long-answer-streaming" 240
	send t2 'reply with exactly: ok'
	await T2 t2 "next-turn" 120
	requests T2 "$from"
fi

if [[ " $ONLY " == *" T3 "* ]]; then
	dir="$(new_dir t3)" from="$(mark)"
	deliver T3 "$REF_A" "$dir"
	start t3 "$dir" MAX_THINKING_TOKENS=4000
	send t3 'Think step by step about what 17 times 23 is. Then use the Bash tool to run: echo 391 -- and reply with the number only.'
	await T3 t3 "thinking-and-tool" 180
	record --argjson blocks "$(grep -c '"type":"thinking"' "$work/out-t3" || true)" '{test:"T3", step:"note", text:"output lines holding a thinking block", count:$blocks}'
	deliver T3 "$REF_B" "$dir"
	send t3 'Which number did you compute? Reply with the number only.'
	await T3 t3 "follow-up-under-the-other-account" 120
	requests T3 "$from"
fi

if [[ " $ONLY " == *" T4 "* ]]; then
	dir_a="$(new_dir t4a)" dir_b="$(new_dir t4b)" from="$(mark)"
	deliver T4 "$REF_A" "$dir_a"
	deliver T4 "$REF_A" "$dir_b"
	start t4a "$dir_a"
	start t4b "$dir_b"
	for round in 1 2 3 4 5 6 7 8; do
		send t4a 'reply with exactly: ok'
		send t4b 'reply with exactly: ok'
		if [ "$round" -eq 3 ]; then
			code=0
			"$KYOMEI_BIN" renew "$REF_A" >/dev/null 2>"$work/renew.err" || code=$?
			record --argjson code "$code" --arg a "$(badge_hash "$dir_a")" --arg b "$(badge_hash "$dir_b")" \
				'{test:"T4", step:"renew", exit:$code, tokAfterA:$a, tokAfterB:$b}'
		fi
		await T4 t4a "round-$round" 120
		await T4 t4b "round-$round" 120
	done
	requests T4 "$from"
fi

record --arg errors "$(cat "$work"/err-* 2>/dev/null | wc -l)" '{step:"end", sessionStderrLines:($errors | tonumber)}'
echo "recorded $summary"
