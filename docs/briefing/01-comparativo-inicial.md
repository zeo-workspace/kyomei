# Relatório 1 — Comparativo inicial de soluções multi-conta para Claude Code

> **Data:** 2026-08-04
> **Contexto:** contas Anthropic próprias (não compartilhadas). Objetivo: parar de interromper o
> trabalho para fazer login de novo, e poder escolher a conta (ou deixar no automático) dentro do VSCode.
> **Máquina:** Linux (Gentoo), bun 1.3.14 · node 24.19.0 · python 3.14.6 + uv 0.12.1

> ⚠️ **Duas afirmações deste relatório foram corrigidas pelo [Relatório 2](02-dossie-aprofundado.md):**
> 1. **"Nenhum projeto existente tem UI dentro do VSCode"** — **errado**. Existem ~6 extensões de troca
>    de conta no Marketplace, a maior com 2.599 instalações.
> 2. **O aviso de banimento citado do ccflare** é opinião não fundamentada do autor, escrita dois dias
>    após a criação do repositório, sem nenhum caso relatado. Os banimentos confirmados envolvem
>    compartilhamento de conta entre pessoas + VPS, não uso pessoal.
>
> O Relatório 2 também acrescenta que a Anthropic **documenta oficialmente** rodar várias contas lado a
> lado (`CLAUDE_CONFIG_DIR`) e proxies locais com injeção de credencial.

---

## 1. Resposta curta

A ideia **já existe** em várias implementações maduras. Não vale a pena escrever um proxy do zero —
o que não existe é a **camada de UI dentro do VSCode**, e é aí que está o valor de um projeto próprio.

Duas descobertas mudam o desenho da solução:

1. A extensão do Claude Code no VSCode **honra `ANTHROPIC_BASE_URL`** quando definido pela chave `env`
   do `settings.json` do Claude Code — global (`~/.claude/settings.json`) ou por projeto
   (`.claude/settings.json`). Logo, qualquer proxy local funciona dentro do VSCode.
2. No Linux, o Claude Code **relê `~/.claude/.credentials.json` quando o arquivo muda**. Trocar a conta
   por fora vale para uma sessão **já aberta** no VSCode, já na mensagem seguinte, sem reiniciar nada.
   É literalmente o requisito "não quero parar para logar".

Os três candidatos fazem **auto-refresh do token OAuth** — você loga uma vez por conta e não repete.

---

## 2. Duas famílias de solução

**Proxy local** — um servidor em `localhost` recebe as chamadas do Claude Code (via `ANTHROPIC_BASE_URL`
ou via proxy MITM) e distribui entre contas. Permite contas **simultâneas** e troca no meio do fluxo.

**Trocador de credencial** — reescreve o arquivo de login ativo do Claude Code. Mais simples, sem
componente de rede, sem MITM. No Linux vale para sessão já aberta (ver item 1).

---

## 3. Comparativo dos três candidatos

| | **claude-swap** | **teamclaude** | **ccflare** |
|---|---|---|---|
| Abordagem | Troca de credencial (sem proxy) | Proxy local (Node, zero deps) | Proxy local (Bun) |
| Stack / requisito | Python ≥3.12 (`uv tool install claude-swap`) | Node ≥20 (`npm i -g @karpeleslab/teamclaude`) | **Bun ≥1.2.8** (Node inviável) |
| Rotação automática | Sim — monitora uso oficial, troca a **90%**, anti-flap (histerese 10%); estratégias `best` (mais folga) e `consume-first` (gastar o que reseta antes) | Sim — lê headers de quota da Anthropic, troca a **98%**, rastreia quota **por modelo** (Fable/Sonnet/Opus separados) | Parcial — gruda numa conta por 5h, só troca em rate limit; **estratégia única** |
| Escolher conta manualmente | `cswap switch N --json` — afeta até sessão aberta | `TC_ACCT` por processo lançado; TUI para pin global; **sem endpoint HTTP** de troca | **Não existe** — só pausando as outras (hack global, mata o failover) |
| Gancho p/ extensão VSCode | **Pronto:** CLI `--json` + `cache/usage.json` (leitura sem custo de API) | Parcial: `GET /teamclaude/status`, `POST /teamclaude/reload` | REST completa e sem autenticação, mas sem seleção de conta |
| Contas em paralelo | `cswap run N` — uma conta por terminal via `CLAUDE_CONFIG_DIR` isolado | Nativo — distribui sessões entre contas simultaneamente | Não por request |
| Auto-refresh OAuth | Sim, inclusive de contas **inativas** (não apodrecem) | Sim, com coalescência e retry/backoff | Sim, com de-duplicação de refresh concorrente |
| Armazenamento de token | Arquivos base64 em `~/.local/share/claude-swap` (0600) | JSON plaintext em `~/.config/teamclaude.json` (0600) | **SQLite sem criptografia** + API de gestão **sem autenticação** |
| Manutenção | **Excelente** — commit em 2026-08-04, ~1900 testes, CI tem Linux como job principal | Boa — commit em 2026-07-28, 47 arquivos de teste, CI Node 20/22/24 | **Fraca** — histórico esmagado em 1 commit (2026-04-15), docs desatualizadas |
| Licença | MIT | MIT | MIT |

---

## 4. Detalhes técnicos relevantes

### claude-swap
- Escreve `~/.claude/.credentials.json` (atômico, 0600) e faz splice de `oauthAccount` em `~/.claude.json`.
- **Locking cuidadoso:** reimplementa a semântica de lock do próprio Claude Code
  (`~/.claude/.oauth_refresh.lock`, `~/.claude.lock`, `~/.claude.json.lock`), adquirindo na mesma ordem
  para não dar deadlock. Toda a I/O de rede acontece **antes** dos locks.
- Polling de uso via `GET https://api.anthropic.com/api/oauth/usage`, com política de taxa medida
  empiricamente (~28–30 req/hora por token) e backoff AIMD.
- Detecta sessões vivas lendo `~/.claude/sessions/{pid}.json` e `~/.claude/ide/{port}.lock`
  (o valor `claude-vscode` aparece aí) — usado para avisos e heurística de espera.
- Contas cujo refresh token retorna `invalid_grant` são **colocadas em quarentena** e reportadas.
- Linux é a plataforma mais simples do código (macOS carrega toda a complexidade de Keychain);
  XDG respeitado; CI principal roda em `ubuntu-latest`.

### teamclaude
- Dois modos: **base-URL** (`ANTHROPIC_BASE_URL`, sem setup) e **MITM** (padrão desde 1.1.0, usa CA
  local gerada na hora, **nunca** instalada no trust store do sistema — só o `claude` filho confia).
- Rotação por quota lendo `anthropic-ratelimit-unified-{5h,7d,7d_oi}-*`. Seleção prefere a conta cuja
  janela semanal **reseta mais cedo** (gastar o que ia expirar).
- Em 429 **transitório não rotaciona de propósito** (issue #84): rotacionar moveria o burst e jogaria
  fora o cache de prompt. Pausa e repete na mesma conta.
- Reescreve `account_uuid` em `metadata.user_id` para casar com o token injetado — a troca fica
  invisível para o cliente.
- Zero dependências de runtime; flake Nix + módulo NixOS disponíveis.

### ccflare
- Só sobrou a estratégia `session` — a documentação afirma que as outras foram removidas porque
  "podem acionar os sistemas antiabuso da Claude e resultar em banimento de contas". **Este ponto
  precisa de investigação** (ver Relatório 2).
- Coluna `weight` existe mas é inerte (só exibição). `findAvailableForProvider` não tem `ORDER BY`.
- Se **nenhuma** conta é selecionável, encaminha a requisição **sem credencial** em vez de erro.
- Em resposta em streaming, o ramo de detecção de rate limit é ignorado — falha de failover.

---

## 5. Fragilidade comum aos três

Todos dependem de engenharia reversa do Claude Code e de superfícies não documentadas da Anthropic:

- O mesmo **`client_id` OAuth do Claude Code** (`9d1c250a-e61b-44d9-88ed-5944d1962f5e`) — revogável.
- Endpoints `claude.ai/oauth/authorize` e `platform.claude.com/v1/oauth/token`.
- Headers `anthropic-ratelimit-unified-*`, não documentados.
- O endpoint beta `/api/oauth/usage` (header `anthropic-beta: oauth-2025-04-20`).
- Formato de `~/.claude/.credentials.json` e nomes/semântica dos arquivos de lock.

Uma mudança do lado da Anthropic quebra qualquer um deles até sair correção.

---

## 6. Recomendação

**claude-swap** é o melhor encaixe: elimina o re-login (auto-refresh + troca válida em sessão viva no
Linux), auto-rotação madura, é o mais bem mantido, e já expõe as duas superfícies que uma extensão
VSCode precisaria — `cswap switch/list/status --json` para agir e `cache/usage.json` para exibir uso ao
vivo na status bar **sem gastar cota de API**.

**teamclaude** é a alternativa se o desejado for distribuição *simultânea* (várias sessões em contas
diferentes ao mesmo tempo, via proxy) em vez de "uma conta ativa por vez".

**ccflare** fica descartado: falta justamente a seleção de conta, a manutenção é a mais fraca, e o
modelo de segurança (tokens em claro + API sem auth) é o pior dos três.

### O que faltaria construir
Uma extensão VSCode pequena: item na status bar com conta ativa e % de uso (lendo `usage.json`),
comando de troca (chamando `cswap switch --json`) e um toggle para o modo automático (gerenciando o
daemon `cswap auto`). Nenhum projeto existente tem isso.

---

## 7. Fontes

- [ccflare](https://github.com/snipeship/ccflare) · [site](https://ccflare.com/)
- [teamclaude](https://github.com/KarpelesLab/teamclaude)
- [claude-swap](https://github.com/realiti4/claude-swap)
- [claude-relay-service](https://github.com/Wei-Shaw/claude-relay-service)
- [CC-Router](https://github.com/VictorMinemu/CC-Router)
- [coding_agent_account_manager](https://github.com/Dicklesworthstone/coding_agent_account_manager)
- [claude-code-profiles](https://github.com/quinnjr/claude-code-profiles)
- [gist: multi-conta no Claude Code](https://gist.github.com/yurukusa/d880ecc984af5d664f003daf85f956e3)
- [ProxyPool Hub](https://dev.to/codekingai/proxypool-hub-use-claude-code-codex-cli-gemini-cli-for-free-with-multi-account-pooling-43eo)
- Documentação oficial: [env-vars](https://code.claude.com/docs/en/env-vars.md) ·
  [settings](https://code.claude.com/docs/en/settings.md) ·
  [authentication](https://code.claude.com/docs/en/authentication.md)
