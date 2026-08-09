# tool-search-test — a busca de ferramentas MCP sobrevive a um proxy?

Reproduz o [Teste 10](../../05-testes-empiricos.md) sem tocar em nenhuma credencial real.

**Resultado obtido em 2026-08-04**, Claude Code 2.1.222, com 60 ferramentas MCP sintéticas:

| | padrão | `ENABLE_TOOL_SEARCH=true` |
|---|---|---|
| ferramentas no corpo | 81 | **10** |
| sintéticas enviadas | 60 | **0** |
| tamanho do corpo | 116.970 B | **73.048 B** |

## Por que é seguro

- A credencial usada é **falsa**, num `CLAUDE_CONFIG_DIR` isolado — o token real nunca é enviado.
- `capture_proxy.py` **nunca grava headers**. Registra a *presença* do header de autorização, jamais o
  valor.
- Nada é encaminhado para a Anthropic: o captor responde 400 e encerra.

## Como rodar

```bash
D=$(mktemp -d)

# 1. credencial falsa + identidade falsa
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

# 2. servidor MCP sintético
echo "{\"mcpServers\":{\"faketools\":{\"command\":\"python3\",\"args\":[\"$PWD/fake_mcp.py\"]}}}" > "$D/mcp.json"

# 3. captor
python3 capture_proxy.py 8765 "$D/capture.ndjson" &

# 4. os dois cenários
for TS in "" "true"; do
  : > "$D/capture.ndjson"
  env CLAUDE_CONFIG_DIR="$D" ANTHROPIC_BASE_URL=http://127.0.0.1:8765 \
      ${TS:+ENABLE_TOOL_SEARCH=$TS} \
      claude -p "diga apenas ok" --mcp-config "$D/mcp.json" --strict-mcp-config >/dev/null 2>&1
  echo "ENABLE_TOOL_SEARCH=${TS:-<unset>}"
  jq -c '{n_tools, n_deferred}' "$D/capture.ndjson" | head -1
done

# 5. limpeza
pkill -f 'python3 .*capture_proxy' ; shred -u "$D/.credentials.json" ; rm -rf "$D"
```

> Cuidado com `pkill -f capture_proxy.py`: o padrão casa com a própria linha de comando do shell que o
> executa e mata o processo pai. Use `'python3 .*capture_proxy'`, como acima.

## Onde isto reaparece

Na **fase 3** do [cronograma](../../07-catalogo-de-recursos-e-cronograma.md), para responder a
pergunta ainda em aberto: o Claude Code funciona com um `.credentials.json` que contém **apenas access
token**, sem refresh token? O mesmo aparato responde — basta omitir o campo `refreshToken` da credencial
falsa e observar o comportamento perto da expiração.
