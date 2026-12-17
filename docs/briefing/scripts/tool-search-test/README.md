# tool-search-test — does MCP tool search survive a proxy?

Reproduces [Test 10](../../05-empirical-tests.md) without touching any real credential.

**Result obtained on 2026-08-04**, Claude Code 2.1.222, with 60 synthetic MCP tools:

| | default | `ENABLE_TOOL_SEARCH=true` |
|---|---|---|
| tools in the body | 81 | **10** |
| synthetic ones sent | 60 | **0** |
| body size | 116,970 B | **73,048 B** |

## Why it is safe

- The credential used is **fake**, in an isolated `CLAUDE_CONFIG_DIR` — the real token is never sent.
- `capture_proxy.py` **never stores headers**. It records the *presence* of the authorization header,
  never the value.
- Nothing is forwarded to Anthropic: the capturer replies 400 and closes.

## How to run

```bash
D=$(mktemp -d)

# 1. fake credential + fake identity
FUT=$(( ($(date +%s) + 86400*30) * 1000 ))
cat > "$D/.credentials.json" <<EOF
{"claudeAiOauth":{"accessToken":"sk-ant-oat01-FAKE","refreshToken":"sk-ant-ort01-FAKE",
"expiresAt":$FUT,"refreshTokenExpiresAt":$FUT,"scopes":["user:inference"],"subscriptionType":"max"}}
EOF
cat > "$D/.claude.json" <<'EOF'
{"oauthAccount":{"accountUuid":"00000000-0000-0000-0000-000000000000",
"emailAddress":"test@example.invalid","organizationUuid":"00000000-0000-0000-0000-000000000001",
"organizationName":"Test"},"hasCompletedOnboarding":true}
EOF

# 2. synthetic MCP server
echo "{\"mcpServers\":{\"faketools\":{\"command\":\"python3\",\"args\":[\"$PWD/fake_mcp.py\"]}}}" > "$D/mcp.json"

# 3. capturer
python3 capture_proxy.py 8765 "$D/capture.ndjson" &

# 4. the two scenarios
for TS in "" "true"; do
  : > "$D/capture.ndjson"
  env CLAUDE_CONFIG_DIR="$D" ANTHROPIC_BASE_URL=http://127.0.0.1:8765 \
      ${TS:+ENABLE_TOOL_SEARCH=$TS} \
      claude -p "diga apenas ok" --mcp-config "$D/mcp.json" --strict-mcp-config >/dev/null 2>&1
  echo "ENABLE_TOOL_SEARCH=${TS:-<unset>}"
  jq -c '{n_tools, n_deferred}' "$D/capture.ndjson" | head -1
done

# 5. cleanup
pkill -f 'python3 .*capture_proxy' ; shred -u "$D/.credentials.json" ; rm -rf "$D"
```

> Beware of `pkill -f capture_proxy.py`: the pattern matches the command line of the very shell that
> runs it and kills the parent process. Use `'python3 .*capture_proxy'`, as above.

## Where this comes up again

In **phase 3** of the [schedule](../../07-feature-catalogue-and-schedule.md), to answer the
still-open question: does Claude Code work with a `.credentials.json` that contains **only an access
token**, with no refresh token? The same apparatus answers it — just omit the `refreshToken` field from
the fake credential and watch the behaviour near expiry.
