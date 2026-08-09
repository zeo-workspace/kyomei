#!/usr/bin/env bash
# Observa qual conta do Claude Code está ativa e avisa quando a credencial muda.
#
# Serve para responder empiricamente: trocar de conta por fora atinge uma sessão
# já aberta no VSCode, ou é preciso recarregar a janela?
#
# NUNCA imprime access token, refresh token ou qualquer segredo — apenas e-mail da
# conta, organização, vencimento do token e contagem de sessões de IDE.
#
# Uso:  ./scripts/watch-claude-account.sh [intervalo_em_segundos]

set -euo pipefail

readonly INTERVAL="${1:-1}"
readonly CLAUDE_DIR="${CLAUDE_CONFIG_DIR:-$HOME/.claude}"
readonly CRED_FILE="$CLAUDE_DIR/.credentials.json"
readonly CONFIG_FILE="$HOME/.claude.json"
readonly IDE_DIR="$CLAUDE_DIR/ide"

if ! command -v jq >/dev/null 2>&1; then
  echo "erro: jq não encontrado no PATH. Instale-o para rodar este observador." >&2
  exit 1
fi

if [[ ! -f "$CRED_FILE" ]]; then
  echo "erro: $CRED_FILE não existe. Faça login no Claude Code primeiro." >&2
  exit 1
fi

# ── cores, só quando a saída é um terminal ────────────────────────────────────
if [[ -t 1 ]]; then
  readonly C_DIM=$'\033[2m' C_BOLD=$'\033[1m' C_OK=$'\033[32m'
  readonly C_WARN=$'\033[33m' C_HL=$'\033[36m' C_OFF=$'\033[0m'
else
  readonly C_DIM='' C_BOLD='' C_OK='' C_WARN='' C_HL='' C_OFF=''
fi

now() { date '+%H:%M:%S'; }

# E-mail e organização da conta ativa. Sem segredos.
active_account() {
  [[ -f "$CONFIG_FILE" ]] || { echo "(sem ~/.claude.json)"; return; }
  jq -r '
    .oauthAccount // empty
    | "\(.emailAddress // "?")  ·  org: \(.organizationName // "?")"
  ' "$CONFIG_FILE" 2>/dev/null | head -1 || echo "(falha ao ler oauthAccount)"
}

# Vencimento do token, em horário local. É um timestamp, não um segredo.
token_expiry() {
  local ms
  ms="$(jq -r '.claudeAiOauth.expiresAt // empty' "$CRED_FILE" 2>/dev/null || true)"
  [[ -n "$ms" ]] || { echo "?"; return; }
  local secs=$(( ms / 1000 ))
  local left=$(( secs - $(date +%s) ))
  if (( left > 0 )); then
    printf '%s (faltam %dh%02dm)' "$(date -d "@$secs" '+%H:%M:%S')" $(( left / 3600 )) $(( (left % 3600) / 60 ))
  else
    printf '%s (VENCIDO)' "$(date -d "@$secs" '+%H:%M:%S')"
  fi
}

# Quantas janelas de IDE estão com sessão aberta agora.
ide_sessions() {
  [[ -d "$IDE_DIR" ]] || { echo 0; return; }
  find "$IDE_DIR" -maxdepth 1 -name '*.lock' 2>/dev/null | wc -l
}

mtime_of() { stat -c '%Y' "$1" 2>/dev/null || echo 0; }

snapshot() {
  printf '%s  conta: %s%s%s\n' "$C_DIM$(now)$C_OFF" "$C_BOLD$C_HL" "$(active_account)" "$C_OFF"
  printf '%s  token expira em: %s   ·   sessões IDE abertas: %s\n' \
    "$C_DIM$(now)$C_OFF" "$(token_expiry)" "$(ide_sessions)"
}

printf '%sObservando %s%s\n' "$C_BOLD" "$CRED_FILE" "$C_OFF"
printf '%sIntervalo de %ss · Ctrl+C para sair · nenhum segredo é impresso%s\n\n' \
  "$C_DIM" "$INTERVAL" "$C_OFF"

snapshot
printf '\n%s— aguardando mudanças —%s\n\n' "$C_DIM" "$C_OFF"

last_cred_mtime="$(mtime_of "$CRED_FILE")"
last_config_mtime="$(mtime_of "$CONFIG_FILE")"
last_account="$(active_account)"

while true; do
  sleep "$INTERVAL"

  cred_mtime="$(mtime_of "$CRED_FILE")"
  config_mtime="$(mtime_of "$CONFIG_FILE")"

  if [[ "$cred_mtime" != "$last_cred_mtime" ]]; then
    printf '%s  %s.credentials.json mudou%s\n' "$C_DIM$(now)$C_OFF" "$C_WARN" "$C_OFF"
    last_cred_mtime="$cred_mtime"

    account="$(active_account)"
    if [[ "$account" != "$last_account" ]]; then
      printf '%s  %s→ TROCA DE CONTA%s\n' "$C_DIM$(now)$C_OFF" "$C_OK$C_BOLD" "$C_OFF"
      printf '%s     de:   %s\n' "$C_DIM$(now)$C_OFF" "$last_account"
      printf '%s     para: %s%s%s\n' "$C_DIM$(now)$C_OFF" "$C_BOLD$C_HL" "$account" "$C_OFF"
      last_account="$account"
    else
      printf '%s     mesma conta — provavelmente renovação de token\n' "$C_DIM$(now)$C_OFF"
    fi
    printf '%s     token expira em: %s   ·   sessões IDE: %s\n\n' \
      "$C_DIM$(now)$C_OFF" "$(token_expiry)" "$(ide_sessions)"

  elif [[ "$config_mtime" != "$last_config_mtime" ]]; then
    last_config_mtime="$config_mtime"
    account="$(active_account)"
    if [[ "$account" != "$last_account" ]]; then
      printf '%s  %s→ identidade mudou em ~/.claude.json%s\n' "$C_DIM$(now)$C_OFF" "$C_OK$C_BOLD" "$C_OFF"
      printf '%s     para: %s%s%s\n\n' "$C_DIM$(now)$C_OFF" "$C_BOLD$C_HL" "$account" "$C_OFF"
      last_account="$account"
    fi
  fi
done
