# Relatório 3 — Matriz de recursos: o que todos fazem, o que cada um tem de único

> **Data:** 2026-08-04 · Levantamento por leitura de README, docs internas e superfície de CLI/API de
> cada projeto, via `gh` e WebFetch.
> Complementa o [Relatório 1](01-comparativo-inicial.md) e o [Relatório 2](02-dossie-aprofundado.md).

**Projetos cobertos (10):** claude-swap · caam · claude-code-profiles · ccs · teamclaude ·
better-ccflare · ccflare · CC-Router · claude-relay-service (CRS) · CliGate

---

## 1. Achado que muda a decisão

**O `caam` não consegue renovar tokens da Claude.** A renovação está desabilitada em código
(`ClaudeRefreshDisabled = true`, com o endpoint marcado como especulativo) e o README diz literalmente:
*"CAAM cannot refresh Claude tokens — use `/login`"*. Ele renova tokens de Codex, Gemini e outros, mas
não da Claude.

> **[rev.6] · 2026-08-07 — "não consegue" é leitura errada: ele nunca tentou de verdade.** O commit
> `1ca325c` desabilitou um código cujas duas constantes estão marcadas **`// SPECULATIVE - do not use`**
> no próprio arquivo (`internal/refresh/claude.go:26-31`), e **ambas estão erradas**:
> `https://api.anthropic.com/oauth/token` (host errado) e `claude-code-cli` (client ID errado), com o
> grant em **form-encoded**.
>
> Os valores corretos, usados pelo **clauth em produção**: `https://platform.claude.com/v1/oauth/token`,
> client ID `9d1c250a-e61b-44d9-88ed-5944d1962f5e`, corpo em **JSON**, e os escopos reordenados em ordem
> canônica fixa para bater byte a byte com o cliente. **Renovar é perfeitamente viável.** Ver
> [R13 §3.1 e §3.2](13-achados-da-comunidade.md).
>
> O rebaixamento do caam continua correto **para o requisito original** — ele de fato não renova hoje —
> mas o motivo não é uma limitação da plataforma.

Como o seu requisito é exatamente **"não quero parar para logar"**, isso rebaixa o caam de segunda
opção para caso especial. Ele continua excelente em outras dimensões (sessões paralelas, vínculo por
diretório, interface para agentes), mas não resolve o problema central.

Quem **renova token de conta ociosa** — que é o que impede o apodrecimento das contas paradas:

| Projeto | Renova contas ociosas? |
|---|---|
| **claude-swap** | **Sim** — renova durante `cswap list`/`auto` e persiste o token rotacionado no backup |
| **better-ccflare** | **Sim** — buffer de 30 min + agendador que dispara keepalive sintético para **abrir uma nova janela de 5h** assim que a anterior reseta |
| **CliGate** | **Sim** — refresh de fundo a cada 55 min + no start + 5 min antes de expirar |
| **teamclaude** | Parcial — renova ao usar (5 min antes de expirar), com coalescência; sonda opcional desligada |
| **CRS** | Não proativamente — renova quando a conta é selecionada (60s de antecedência) |
| **CC-Router** | Sim, aparentemente (TUI mostra contagem por conta), não documentado explicitamente |
| **ccs** | Delegado ao CLIProxy; não documentado para ociosas |
| **claude-code-profiles** | **N/A** — quem renova é o próprio Claude Code dentro de cada perfil |
| **caam** | **Não, para Claude** (desabilitado em código) |
| **ccflare** | Sim (buffer de 30s), mas o projeto está abandonado |

---

## 2. O denominador comum — o que todos os 10 oferecem

1. **Gerenciar várias contas Claude sem o ciclo manual `logout` → `login`.** É a razão de existir de todos.
2. **Credenciais ficam locais**, na sua máquina (nenhum exige serviço hospedado de terceiros).
3. **Suportam o Claude Code** como cliente.
4. **Rodam em Linux.**
5. **Open source** — MIT em oito deles; CliGate é AGPL-3.0; caam é MIT com adendo que revoga direitos
   para Anthropic/OpenAI.
6. **Alguma forma de escolher/preferir conta**, ainda que só por prioridade ou pausa das demais.

**O que quase todos têm (exceção anotada):**

- **Rotação ou failover automático** — todos, **exceto `claude-code-profiles`** (que é deliberadamente
  manual) e o `ccflare` (que só tem stickiness de 5h, sem estratégias).
- **Leitura de quota/uso da Anthropic** — todos, **exceto `claude-code-profiles`**.
- **Renovação automática de token OAuth** — todos, **exceto `claude-code-profiles`** (delega ao Claude
  Code) e **`caam` no caso específico da Claude**.

---

## 3. As três famílias de mecanismo

A escolha do mecanismo determina quase tudo o mais — principalmente o que acontece com uma sessão que
já está rodando.

### Família A — Troca de arquivo de credencial
**claude-swap · caam**

Reescrevem `~/.claude/.credentials.json` (e `oauthAccount` em `~/.claude.json`). Nada fica no caminho da
requisição, então não há fingerprint de rede nem superfície antiabuso.

- **claude-swap** faz isso com locking cuidadoso, reimplementando o protocolo de lock do próprio Claude
  Code. No Linux, a troca **afeta sessão já aberta** (o Claude Code detecta mudança de mtime).
- **caam** identifica o perfil ativo por **hash SHA-256 do conteúdo** dos arquivos de auth — não há
  arquivo de estado para dessincronizar. Mas avisa que trocar no meio da sessão *"pode causar erros de
  auth"*.

### Família B — Troca de diretório de configuração (variável de ambiente)
**claude-code-profiles · ccs (caminho principal)**

Cada conta é um `CLAUDE_CONFIG_DIR` completo e separado. É o mecanismo que a **própria Anthropic
documenta**. Sessão rodando não é afetada — a variável é lida no lançamento.

⚠️ Ressalva importante: a issue #30538 do Claude Code reporta que **a extensão do VSCode ignora
`CLAUDE_CONFIG_DIR`** (aberta, 35 👍). Funciona no CLI, mas pode não funcionar dentro do editor.

### Família C — Proxy no caminho da requisição
**teamclaude · better-ccflare · ccflare · CC-Router · CRS · CliGate**

Você aponta `ANTHROPIC_BASE_URL` (ou um proxy MITM) para `localhost`, e cada requisição é roteada
independentemente. **Vantagem estrutural:** o failover é por requisição e invisível para uma sessão viva
— nada de recarregar janela. **Custo:** existe fingerprint de rede, existe superfície de API de gestão, e
o cache de prompt não atravessa contas.

---

## 4. Matriz principal

Legenda: ✅ tem · ⚠️ parcial/com ressalva · ❌ não tem

| Recurso | claude-swap | caam | cc-profiles | ccs | teamclaude | better-ccflare | ccflare | CC-Router | CRS | CliGate |
|---|---|---|---|---|---|---|---|---|---|---|
| **Mecanismo** | troca cred. | troca cred. | config-dir | env + proxy | proxy | proxy | proxy | proxy | relay | proxy |
| **Linguagem** | Python | Go | Shell | TS/Bun | Node | TS/Bun | TS/Bun | Node/TS | Node | Node/Electron |
| Afeta sessão já rodando | ✅ (Linux) | ⚠️ quebra | ❌ | ❌ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Renova token ocioso | ✅ | ❌ (Claude) | n/a | ⚠️ | ⚠️ | ✅ | ⚠️ | ⚠️ | ❌ | ✅ |
| Rotação automática | ✅ | ✅ | ❌ | ✅ | ✅ | ✅ | ⚠️ | ✅ | ✅ | ✅ |
| Escolher conta manualmente | ✅ | ✅ | ✅ | ✅ | ⚠️ | ⚠️ prioridade | ❌ | ⚠️ | ⚠️ vínculo | ✅ |
| Contas em paralelo | ✅ | ✅✅ | ✅ | ✅ | ✅ | ✅ | ❌ | ✅ | ✅ | ⚠️ |
| Uso/quota real da Anthropic | ✅ | ✅ | ❌ | ✅ | ✅ | ✅✅ | ⚠️ | ⚠️ | ✅ | ✅ |
| TUI | ✅ | ✅ | ❌ | ❌ | ✅ | ❌ | ✅ | ✅ | ❌ | ❌ |
| Dashboard web | ❌ | ❌ | ❌ | ✅ | ❌ | ✅ | ✅ | ❌ | ✅ | ✅ |
| Vínculo por diretório | ⚠️ `map` | ✅ cascata | ✅✅ | ❌ | ❌ | ❌ | ❌ | ❌ | ❌ | ❌ |
| Saída JSON / API externa | ✅ JSON | ✅✅ JSON+REST | ❌ | ⚠️ | ⚠️ HTTP | ✅ REST+SSE | ✅ REST | ✅ REST | ✅✅ REST | ✅ REST |
| Auth na API de gestão | n/a | ✅ token | n/a | ⚠️ | ⚠️ loopback | ✅ opcional | ❌ | ⚠️ opcional | ✅ JWT | ❌ |
| Credencial criptografada | ❌ | ⚠️ só export | ❌ | ❌ | ❌ | ❌ | ❌ | ❌ | ✅ AES | ❌ |
| Serviço/daemon | ⚠️ crontab | ✅ | ❌ | ✅ Docker | ✅ systemd | ✅ systemd+Docker | ❌ | ✅ systemd | ✅ Docker | ⚠️ |
| Multi-usuário/time | ❌ | ❌ | ❌ | ❌ | ❌ | ⚠️ | ❌ | ⚠️ | ✅✅ | ❌ |
| Outros CLIs além do Claude | ❌ | ✅ 5 | ❌ | ✅✅ 14+ | ⚠️ em PR | ✅ 2 clientes | ⚠️ | ✅ 3 | ✅ 5 | ✅ 4 |
| Aviso de ToS no README | ⚠️ em issue | ✅ FAQ | ❌ n/a | ❌ | ✅ seção | ⚠️ | ⚠️ | ✅✅ forte | ✅✅ forte | ❌ |
| Manutenção | ✅ ativa | ✅ ativa | ✅ ativa | ✅ ativa | ✅ ativa | ✅ ativa | ❌ morto | ⚠️ parado | ✅ ativa | ⚠️ fraca |

---

## 5. Estratégias de rotação — os nomes variam, os conceitos se repetem

Existem basicamente **cinco conceitos**, com nomes diferentes em cada projeto:

| Conceito | Quem implementa (nome usado) |
|---|---|
| **Grudar numa conta por um período** (preserva cache de prompt) | ccflare e better-ccflare (`session`, janela de 5h) · CRS (`sticky sessions`, TTL 1h) · ccs (`session affinity`, TTL 1h) · teamclaude (`distributeSessions`, fixa por `session-id`) |
| **Revezar em ordem** | CC-Router (round-robin) · ccs (`round-robin`) · caam (`round_robin`) · CliGate (`sequential`) |
| **Escolher quem tem mais folga** | claude-swap (`best`) · better-ccflare (`least-used`) · CC-Router (menos carregada) |
| **Gastar primeiro o que reseta antes** (use-it-or-lose-it) | claude-swap (`consume-first`) · teamclaude (padrão) · better-ccflare (`session-drain-soonest`) |
| **Prioridade fixa definida por você** | CRS (priority + LRU no empate) · teamclaude (`priority`) · better-ccflare (`--set-priority`, 0-100) · ccs (`fill-first`) |

Dois têm estratégias que ninguém mais tem:
- **caam** — `smart`: combina cooldown, saúde da conta, recência, tier do plano e jitter, com pontuação
  de saúde 🟢🟡🔴⚪ e decaimento exponencial de penalidade (20% a cada 5 min).
- **better-ccflare** — **Combos**: cadeias de fallback nomeadas atravessando provedores e modelos, uma
  por família (Opus/Sonnet/Haiku), com slots ordenados `(conta, modelo)` e cascata automática pulando
  slots indisponíveis.

**Gatilhos de rotação** também variam, e a diferença importa:
- **Limiar de quota** (antes de estourar): claude-swap 90%, teamclaude 98%
- **Erro 429 recebido**: CC-Router, CRS, CliGate, better-ccflare, caam (`caam run` reexecuta)
- **529 sobrecarga**: só better-ccflare e CRS tratam separadamente
- **Circuit breaker** por conta/provedor: só better-ccflare
- ⚠️ **teamclaude deliberadamente NÃO rotaciona em 429 transitório** (issue #137 aberta) — é a maior
  divergência de comportamento do conjunto

---

## 6. O que cada projeto tem de único

### claude-swap
- **Protocolo de lock compatível com o do Claude Code** — reimplementa a semântica dos locks
  (`.oauth_refresh.lock`, `.claude.lock`, `.claude.json.lock`) e adquire na mesma ordem, evitando corrida
  com uma sessão viva. Nenhum outro faz isso.
- **Política de polling medida empiricamente** (~28–30 req/hora por token) com backoff AIMD e jitter,
  para não ser bloqueado pelo endpoint de uso.
- **Quarentena de conta** cujo refresh token retornou `invalid_grant`.
- **Indicador de ritmo semanal**: `expectedPct`, `aheadOfPace`, `projectedExhaustionAt`, `willLastToReset`.
- Contrato JSON versionado e **explicitamente aditivo** (`SCHEMA_VERSION = 1`), com testes.

### caam
- **Shallow profiles** — um `$HOME` onde só os arquivos de auth são reais e todo o resto é symlink para
  o `~/` verdadeiro. Você roda N sessões simultâneas, cada uma em sua quota, **compartilhando**
  `~/.bashrc`, `~/.gitconfig`, `~/.ssh` e o histórico de conversas. Ninguém mais faz isso.
- **Detecção do perfil ativo por hash de conteúdo** — sem arquivo de estado para dessincronizar.
- **Interface `caam robot`** — subárvore de comandos feita para agentes/orquestradores, com
  `robot watch` emitindo JSON por linha, mais um REST local (`caam serve --port 7891`) com token.
- **Previsão**: `caam limits --forecast` e `caam precheck` (planejador de sessão) dizem quando vale
  começar e qual o melhor momento de trocar.
- **Integração WezTerm** — `caam wezterm login-all` faz `/login` em lote por painéis.
- **Bundles criptografados** para transferência (AES-256-GCM + Argon2id).

### claude-code-profiles

> **[rev.6]** Duas correções: ele **não tem "~100 linhas de shell"** — são **3.013 linhas** em três
> runtimes (`.sh` 1031 · `.ps1` 862 · `.cmd` 824), com CI de release, checksums e updater completo. E a
> **issue #8 foi retratada pelo próprio autor**: o Keychain do macOS **é** derivado do config dir
> (`Claude Code-credentials-{first8(sha256(CLAUDE_CONFIG_DIR))}`), e existe
> `CLAUDE_SECURESTORAGE_CONFIG_DIR`. Ver [R13 §10](13-achados-da-comunidade.md), C-1 e C-2.

- **Arquivo `.claude-profile` commitável no repositório** — a conta segue a pasta, e o time inteiro herda
  a configuração. Troca automática no `cd` (hooks para zsh, bash, POSIX, PowerShell).
- **Transparência total** — você continua digitando `claude`, `claude --resume`, `claude -p`.
- **Auto-update que verifica SHA-256** do script e do arquivo VERSION antes de substituir, e recusa
  downgrade sem `--force`.
- **Zero superfície de risco** — nunca toca no tráfego, não faz nenhuma chamada à API.

### ccs
- **Maior amplitude de provedores** — 14+ provedores OAuth e vários de API/local, mais 5 runtimes
  (Claude Code, Codex, Droid, Cursor, OpenCode).
- **Injeção de ferramentas** — provisiona WebSearch e análise de imagem para CLIs de terceiros que não
  têm isso nativamente.
- **Modelo de contexto por perfil** — `isolated` vs `shared` com `context_group`, e `continuity_mode:
  deeper` sincronizando `session-env`, `file-history`, `shell-snapshots` e `todos`.
- **O único que trata risco de banimento como engenharia**: após um caso real de enforcement, implementou
  deduplicação de conta entre provedores, **detecção de ban parseando o erro do upstream com auto-pause**
  e aviso de sessão concorrente.
- `ccs env --ide vscode|cursor|windsurf` — exporta ambiente para extensões de IDE.
- Deploy remoto por SSH: `ccs docker up --host meu-servidor`.

### teamclaude
- **Zero dependências de runtime** e X.509 implementado em JavaScript puro (sem openssl).
- **CA de MITM nunca instalada no trust store do sistema** — confiada só pelo processo `claude` filho.
- **Quota rastreada por família de modelo** — uma conta esgotada em Fable ainda serve Opus/Sonnet.
- **Storm control** — após trocar, a concorrência começa em 1 e sobe gradualmente, para um rebanho de
  agentes não derrubar a conta nova.
- **Reescrita de `account_uuid`** no `metadata.user_id` para casar com o token injetado — a troca fica
  invisível ao cliente.
- **Modo proxy residencial** (sx.org) — rotaciona **IP de saída** em vez de conta.
- `holdSeconds` — segura a conexão do cliente aberta esperando quota em vez de devolver 429.

### better-ccflare
- **Combos** — cadeias de fallback entre provedores e modelos (descrito na seção 5).
- **Amplitude de backends**: 14+, incluindo Bedrock (SigV4), Vertex AI, Ollama local, NanoGPT, z.ai,
  Minimax, OpenRouter, Qwen, xAI.
- **Modo remoto/headless** — credenciais OAuth ficam num servidor confiável; a VPS descartável só tem
  uma chave `btr-`.
- **`stream_terminal_state`** (`complete`/`recovered`/`truncated`/`client_cancelled`) — torna visível um
  200 que morreu no meio.
- **PostgreSQL** para Kubernetes multi-pod; SSL/TLS embutido; `--doctor`, `--repair-db`.
- **Agendador que abre nova janela de 5h** com keepalive sintético assim que a anterior reseta.
- Único com **ARM64** documentado (Raspberry Pi, Graviton, Ampere).

### ccflare — descartado
Nada de único que os outros não façam melhor. Mantido na matriz só como referência histórica: abandonado
desde abril de 2026, 21 CVEs de dependência sem patch, API de gestão sem autenticação, e o
`.env.example` ainda anuncia estratégias que foram removidas do código.

### CC-Router
- **Interceptação do Claude Desktop / Cowork** via mitmproxy com escopo de processo — único do conjunto.
  Custo no Linux: exige mitmproxy ≥ 11.1 e kernel ≥ 6.8 (eBPF).
- **Modo cliente sem instalação** — `cc-router client connect <url>` aponta a máquina para um router remoto.
- **Descoberta de modelos ao vivo** via `GET /v1/models`, com prefixo por provedor.
- Roteamento cruzado Anthropic-Messages → OpenAI-Responses.
- ⚠️ Contradição documental: `docs/security.md` afirma *"sem telemetria, sem analytics"*, mas o README
  documenta telemetria Aptabase com heartbeat de hora em hora (opt-out via `DO_NOT_TRACK=1`).

### CRS (claude-relay-service)
- **O único verdadeiramente multi-usuário**: chaves de API por pessoa, quotas individuais, limites de
  custo diário/total, **LDAP**, e atribuição de uso por usuário.
- **Cartões de resgate de quota** (`POST /users/redeem-card`) — sistema de créditos.
- **Credenciais criptografadas em repouso** (AES-256-CBC no Redis) — o único que criptografa.
- **Proxy HTTP/SOCKS5 por conta** — isolamento de IP por conta.
- **TTL de cooldown por classe de erro** (503, 5xx, overload, auth, timeout), sobrescrevível por conta.
- **Teste de saúde por cron** configurável por conta.
- `weeklyOpusCostLimit` — orçamento específico para Opus.
- ⚠️ Versões ≤ v1.1.248 têm **bypass crítico de autenticação do admin**; o próprio projeto orienta migrar
  para o sucessor (sub2api).

### CliGate
- **Escopo muito além de proxy**: agente residente com memória, políticas, aprovações, tarefas agendadas,
  MCP, ferramentas de shell/arquivo e automação de desktop.
- **Canais de chat** — Telegram, Feishu e DingTalk com aprovação de pareamento.
- **Registro de preços editável** (`PUT /api/pricing`) e geração de imagens com cobrança por imagem.
- Mascote de desktop com stream SSE, transcrição de voz (Whisper).
- ⚠️ API de gestão **sem nenhuma autenticação** (só CORS restrito a localhost), Node ≥ 24, documentação
  profunda só em chinês, commits recentes intitulados `delete`, `delete`, `pet`.

---

## 7. Recursos que **ninguém** oferece

Vale saber onde estão os buracos — é aí que estaria o valor de construir algo:

1. **Seletor de conta nativo dentro do VSCode integrado a um rotacionador.** As ~6 extensões existentes
   trocam credencial por conta própria; nenhuma conversa com claude-swap, caam ou teamclaude.
2. **Sugestão de troca em vez de troca automática.** Todos são "manual" ou "automático total". Ninguém
   oferece *"a conta A está em 88%, quer trocar?"* — que é justamente o desenho de menor risco segundo o
   Relatório 2.
3. **Preservação de cache de prompt entre contas.** Impossível (o cache é escopado à organização); todos
   só mitigam evitando trocas.
4. **Criptografia local de credencial em repouso** — só o CRS faz, e ele é o de perfil de risco mais alto
   por outros motivos. Todos os demais deixam token OAuth em texto puro no disco.
5. **Vínculo por diretório num projeto que também rotacione.** Quem tem vínculo por pasta
   (claude-code-profiles, caam) é fraco em rotação; quem rotaciona bem não tem vínculo por pasta.

---

## 8. Leitura rápida por necessidade

| Se o que você quer é… | Use |
|---|---|
| Nunca mais parar para logar, com troca manual e rotação opcional | **claude-swap** |
| Várias contas rodando **ao mesmo tempo** compartilhando shell/git/ssh | **caam** (mas ele não renova token Claude) |
| O mais simples possível, conta seguindo a pasta do projeto | **claude-code-profiles** |
| Failover invisível para sessão viva, muitos provedores, dashboard | **better-ccflare** |
| Proxy enxuto, sem dependências, rotação por quota e por modelo | **teamclaude** |
| Compartilhar assinaturas com um time, com quota por pessoa | **CRS** (maior risco de ToS) |
| Trocar entre muitos provedores/CLIs diferentes | **ccs** |

---

## 9. Fontes

Todos os dados vieram de leitura direta de README, `docs/` e superfície de CLI/API via `gh api` e
WebFetch, em 2026-08-04:

[claude-swap](https://github.com/realiti4/claude-swap) ·
[caam](https://github.com/Dicklesworthstone/coding_agent_account_manager) ·
[claude-code-profiles](https://github.com/quinnjr/claude-code-profiles) ·
[ccs](https://github.com/kaitranntt/ccs) ·
[teamclaude](https://github.com/KarpelesLab/teamclaude) ·
[better-ccflare](https://github.com/tombii/better-ccflare) ·
[ccflare](https://github.com/snipeship/ccflare) ·
[CC-Router](https://github.com/VictorMinemu/CC-Router) ·
[claude-relay-service](https://github.com/Wei-Shaw/claude-relay-service) ·
[CliGate](https://github.com/codeking-ai/cligate)
