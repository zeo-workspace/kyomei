# Relatório 12 — Fichas técnicas dos 13 projetos e catálogo de recursos

> **Data:** 2026-08-07 · **Documento de consulta, não de investigação.** Nada foi pesquisado aqui:
> é a consolidação de [R1](01-comparativo-inicial.md), [R2](02-dossie-aprofundado.md),
> [R3](03-matriz-de-recursos.md), [R5](05-testes-empiricos.md) e [R7 §2](07-catalogo-de-recursos-e-cronograma.md)
> numa única superfície, para decidir escopo.
>
> **Serve para uma coisa:** responder "o que existe, quem faz, e o que disso o **kyōmei** vai usar".
>
> ⚠️ **[rev.6] · 2026-08-07 — este documento foi escrito ANTES do levantamento de campo.** O
> [R13](13-achados-da-comunidade.md) traz issues, PRs e leitura de código dos mesmos 13 projetos, e
> **corrige cinco afirmações daqui** (C-1, C-2, C-3, C-5, C-6 e C-8 na
> [§10 de lá](13-achados-da-comunidade.md)). As correções estão marcadas **[rev.6]** nos pontos
> afetados. E o [R14](14-superficies-nativas-do-claude-code.md) mostra que **três lacunas listadas na §4
> já são recursos nativos do Claude Code**.

---

## 1. Tabela mestra — os 13 num relance

| # | Projeto | ★ | Linguagem | Mecanismo | Manutenção | Testado aqui | Papel no kyōmei |
|---|---|---|---|---|---|---|---|
| 1 | **claude-swap** (`cswap`) | 1.522 | Python ≥3.12 | troca de credencial | ✅ excelente | ✅ completo | **referência principal** — é o que o agente local faz, menos o cofre |
| 2 | **caam** | 154 | Go | troca de credencial | ✅ ativa | ⚠️ parcial | referência de interface para agentes e de detecção por hash |
| 3 | **claude-code-profiles** | 58 | Shell | `CLAUDE_CONFIG_DIR` | ✅ ativa | ✅ mecanismo | referência do `.claude-profile` commitável |
| 4 | **ccs** | 2.780 | TS/Bun | env + proxy | ✅ ativa | ❌ | **única referência de risco tratado como engenharia** |
| 5 | **teamclaude** | 211 | Node, zero deps | proxy / MITM | ✅ ativa | ✅ completo | referência de quota por modelo e storm control |
| 6 | **better-ccflare** | 248 | TS/Bun | proxy | ✅ ativa | ✅ completo | **base do plano B** — proxy mais leve medido (+1,5%) |
| 7 | **ccflare** | 1.032 | TS/Bun | proxy | ❌ morto | ✅ (hash) | nenhum — histórico |
| 8 | **CC-Router** | 23 | Node/TS | proxy + MITM | ⚠️ parado | ✅ completo | nenhum |
| 9 | **CRS** (`claude-relay-service`) | 12.471 | Node | relay | ✅ ativa | ❌ | **referência de multi-usuário** — e os únicos banimentos confirmados |
| 10 | **CliGate** | 118 | Node/Electron | proxy | ⚠️ fraca | ❌ | nenhum |
| 11 | **clauth** | — | Rust | config-dir + daemon | ✅ ativa | ✅ completo | **referência do servidor MCP com `delegate`** |
| 12 | **tcr** (teamclaude-rs) | — | Rust | proxy | ⚠️ 0.1.0 | ✅ completo | contraexemplo — o porte saiu com menos escopo |
| 13 | **clankermux** (`d4rken/`) | 6 | TS/Bun | proxy | ✅ ativa | ✅ completo | **[rev.6]** a coalescência de refresh dele **é melhor que a do pai**; o modelo de auth é **pior** — `/api/*` público |

★ = estrelas no GitHub em 2026-08-04. Traço = não levantado (os três últimos apareceram só nos testes do R5).

**Três famílias de mecanismo**, e a escolha determina o que acontece com uma sessão já aberta:

| Família | Quem | Sessão viva |
|---|---|---|
| **A · troca do arquivo de credencial** | claude-swap, caam | ✅ pega (Linux, por `mtime`) |
| **B · troca de diretório de config** | claude-code-profiles, ccs, clauth | ❌ só no lançamento |
| **C · proxy no caminho da requisição** | os outros 8 | ✅ pega, por requisição |

O **kyōmei é família A** no cliente, com um servidor que nenhuma das três famílias tem.

---

## 2. Fichas técnicas

### 2.1 · claude-swap (`cswap`)

O que é: trocador de credencial local, uma conta ativa por vez, com rotação automática opcional.

| Vitais | |
|---|---|
| Repo · licença | [realiti4/claude-swap](https://github.com/realiti4/claude-swap) · MIT |
| Tamanho | ~20 mil linhas · ~1.930 testes |
| Cadência | ~1 release/semana · 55+ releases desde jan/2026 |
| Bus factor | **1 para merge** — 70% da árvore de um autor, co-mantenedor de fato desde jul |
| Responsividade | mediana de **2,15 dias** para fechar issue; 34% em <24 h |
| Testado aqui | v0.24.1, e **é o que roda em produção nesta máquina** |

**Mecanismo.** Reescreve `~/.claude/.credentials.json` e faz splice de `oauthAccount` em `~/.claude.json`.
Cofre em `~/.local/share/claude-swap/credentials/*.enc` — que são **base64 de JSON legível**, não
criptografia (descoberto no R5 §1; é o que permitiu testar tudo sem login de navegador).

**O que ninguém mais tem:**

- **Protocolo de lock compatível com o do Claude Code** — `.oauth_refresh.lock`, `.claude.lock`,
  `.claude.json.lock`, adquiridos na mesma ordem. Toda I/O de rede acontece **antes** dos locks.
- **Política de polling medida** (~28–30 req/h por token) com backoff AIMD e jitter.
- **Projeção semanal** — `expectedPct`, `aheadOfPace`, `projectedExhaustionAt`, `willLastToReset`.
- Contrato JSON versionado e explicitamente aditivo (`SCHEMA_VERSION = 1`), com testes.

**Medido nesta máquina:** passa no teste de aceitação do `mcpOAuth` (7 servidores intactos em três
trocas). A troca **pega em sessão viva do VSCode sem recarregar a janela** ([R4 §4](04-viabilidade-vscode.md)).

**O que morde:**

| | |
|---|---|
| #189, #124 | contas ociosas perdem o refresh token — o problema mais reportado do levantamento |
| #146 | a Anthropic passou a aplicar bloqueios de ~1 h no `/api/oauth/usage` — throttling de quem faz polling |
| #207, #153 | dois gerenciadores de credencial simultâneos corrompem tudo. Custou "um dia de depuração" a um relator |
| #90 | sem serviço supervisionado no Linux; a resposta documentada é uma linha de crontab |
| histórico | praticamente todo bug grave foi **corrida de concorrência** sobre a credencial |

**Para o kyōmei:** é a referência mais direta. O agente local faz **um subconjunto** do que ele faz —
escreve a credencial e respeita os locks — e **nada** do resto (não guarda refresh token, não renova,
não decide, não trata `invalid_grant`). Ver [R8 §7](08-anatomia-da-credencial-e-arquiteturas.md).

---

### 2.2 · caam (`coding_agent_account_manager`)

O que é: gerenciador multi-CLI em Go, com sessões paralelas de verdade.

| Vitais | |
|---|---|
| Repo · licença | [Dicklesworthstone/coding_agent_account_manager](https://github.com/Dicklesworthstone/coding_agent_account_manager) · MIT **com adendo que revoga direitos para Anthropic/OpenAI** |
| Linguagem | Go — binário único, instalação assinada com cosign |
| Bus factor | 1, e o autor **recusa PRs externos por política** |

**⚠️ O achado que o rebaixou:** **não renova tokens da Claude.** `ClaudeRefreshDisabled = true` em
código, e o README diz literalmente *"CAAM cannot refresh Claude tokens — use `/login`"*. Renova Codex,
Gemini e outros. Como o requisito original era "não parar para logar", isso o tira da disputa.

> **[rev.6] — mas não porque seja inviável.** As duas constantes do código removido estão marcadas
> **`// SPECULATIVE - do not use`** e **ambas estão erradas** (host e client ID, mais o corpo em
> form-encoded em vez de JSON). O clauth renova em produção com os valores corretos. Ver
> [R13 §3.2](13-achados-da-comunidade.md), correção C-5.

**O que ninguém mais tem:**

- **Shallow profile** — um `$HOME` onde só os arquivos de auth são reais e todo o resto é symlink para
  o `~/` verdadeiro. N sessões simultâneas, cada uma na sua quota, compartilhando `~/.bashrc`, `~/.ssh`,
  `~/.gitconfig` e o histórico de conversas.
- **Detecção do perfil ativo por hash de conteúdo** — sem arquivo de estado para dessincronizar.
- **Interface `caam robot`** — subárvore de comandos desenhada para agentes, com `robot watch` emitindo
  JSON por linha, mais REST local com token.
- **Estratégia `smart`** — cooldown + saúde + recência + tier + jitter, com pontuação 🟢🟡🔴⚪ e decaimento
  exponencial de penalidade (20% a cada 5 min).
- **Bundles cifrados** para transporte (AES-256-GCM + Argon2id) — o único caminho de distribuição de
  credencial que existe no levantamento.
- `caam limits --forecast` e `caam precheck` — planejador de sessão.
- `caam wezterm login-all` — login em lote por painéis.

**O que morde:** avisa que trocar no meio da sessão *"pode causar erros de auth"*. A issue #19 mostra que
o malabarismo com arquivos de token **revogou permanentemente uma conta Codex** (sem equivalente do lado
Claude). Sessões shallow desabilitam o Agent View por padrão.

**Para o kyōmei:** três coisas a copiar — o hash de conteúdo (R-15), a interface `robot` (R-65) e os
bundles cifrados (R-14, que já está na fase 3).

---

### 2.3 · claude-code-profiles

O que é: ~~~100 linhas de shell~~ **[rev.6] 3.013 linhas em três runtimes** em volta de
`CLAUDE_CONFIG_DIR`.

| Vitais | |
|---|---|
| Repo · licença | [quinnjr/claude-code-profiles](https://github.com/quinnjr/claude-code-profiles) · MIT |
| **[rev.6] Tamanho real** | **3.013 linhas** — `.sh` 1031 · `.ps1` 862 · `.cmd` 824 · `install.sh` 161 · `install.ps1` 134. VERSION 1.2.1. Com CI de release, `SHA256SUMS` e updater completo |
| Superfície de risco | **zero** — nunca toca no tráfego, não faz nenhuma chamada à API |
| **[rev.6] macOS** | a issue #8 foi **retratada pelo autor**: o Keychain **é** derivado do config dir. Ver [R13 §10, C-2](13-achados-da-comunidade.md) |
| **[rev.6] Windows** | hooks funcionam em pwsh 6+ (`LocationChangedAction`) e em PS 5.1 (embrulhando `function global:prompt`); **cmd.exe não tem hook de `cd`**. Paths em `%LOCALAPPDATA%\claude-profiles\`. Detalhes em [R13 §6.10](13-achados-da-comunidade.md) |

**O que ninguém mais tem:**

- **`.claude-profile` commitável no repositório** — a conta segue a pasta, e o time inteiro herda.
  Troca automática no `cd` (hooks para zsh, bash, POSIX, PowerShell).
- **Auto-update que verifica SHA-256** do script e do VERSION antes de substituir, e **recusa downgrade**
  sem `--force`.
- Transparência total: você continua digitando `claude`, `claude --resume`, `claude -p`.

**O que morde:** não renova nada (delega ao Claude Code), não lê quota, não rotaciona. E a issue #30538
do Claude Code diz que **a extensão do VSCode ignora `CLAUDE_CONFIG_DIR`** — funciona no CLI, pode não
funcionar no editor.

**Para o kyōmei:** o `.claude-profile` (R-51) é a melhor resposta ao "qual conta este projeto usa" que
existe, e é barato. O auto-update com SHA-256 (R-74) é o embrião do **F-6**.

---

### 2.4 · ccs

O que é: switcher de amplitude máxima — 14+ provedores, 5 runtimes.

| Vitais | |
|---|---|
| Repo · licença | [kaitranntt/ccs](https://github.com/kaitranntt/ccs) · MIT |

**O que ninguém mais tem — e é o que importa aqui:**

> **É o único projeto do levantamento que trata risco de banimento como problema de engenharia, e não
> como aviso em documentação.** Depois de um evento real de enforcement (issue #509, conta Google
> desabilitada por rodar Gemini e Antigravity ao mesmo tempo), o mantenedor implementou:
>
> - **detecção de ban parseando a mensagem de erro do upstream, com auto-pause** (R-85)
> - deduplicação de conta entre provedores (R-86)
> - aviso de sessão concorrente (R-87)

Além disso: injeção de ferramentas (WebSearch, análise de imagem) para CLIs que não têm; modelo de
contexto `isolated` vs `shared` com `context_group`; `ccs env --ide vscode|cursor|windsurf`; deploy
remoto por SSH.

**Para o kyōmei:** R-85 já está na fase 4 e é o recurso de redução de risco mais concreto do levantamento
inteiro. R-87 também — com 3 pessoas na mesma conta, "alguém já está usando isso" é informação diária.

---

### 2.5 · teamclaude

O que é: proxy local em Node com zero dependências de runtime, e MITM opcional.

| Vitais | |
|---|---|
| Repo · licença | [KarpelesLab/teamclaude](https://github.com/KarpelesLab/teamclaude) · MIT |
| Tamanho | 47 arquivos de teste · X.509 implementado em JavaScript puro, sem openssl |
| Bus factor | **1, severo** — 152 de 176 commits (86%) |
| Testado aqui | v1.1.11 · overhead **+272 ms (+5%)** |

**O que ninguém mais tem:**

- **CA de MITM nunca instalada no trust store do sistema** — confiada só pelo processo `claude` filho,
  via `NODE_EXTRA_CA_CERTS`. A chave privada da CA nunca toca o disco.
- **Quota rastreada por família de modelo** — uma conta esgotada em Fable ainda serve Opus/Sonnet.
- **Storm control** — depois de trocar, a concorrência começa em 1 e sobe gradualmente.
- **`holdSeconds`** — segura o cliente esperando quota em vez de devolver 429.
- Reescrita de `account_uuid` no `metadata.user_id` para casar com o token injetado.
- Pin de conta por URL (`/tc-acct/<email>/`) e por env (`TC_ACCT`).

**Medido nesta máquina:** import sem navegador funcionou nas duas contas; servidor no ar em 1 s; **pin
por URL funciona** (`[conta1] req=3 · [conta2] req=3` depois de fixar). Quota lida passivamente dos
headers, sem chamada extra.

**O que morde:**

| | |
|---|---|
| #137 (aberta) | **429 nunca faz failover para conta ociosa saudável** — por design (#84). Com 3 contas, a requisição trava 60 s+ e o Claude Code aborta |
| padrões | `distributeSessions`, `holdSeconds`, keep-warm e sonda de quota vêm **todos desligados**. ⚠️ **[rev.6] o storm control NÃO** — `ramp.enabled: true` é o default ([R13 §8.6](13-achados-da-comunidade.md)) |
| PR #65 | fingerprint TLS **abandonado** — *"o upstream agora vê o fingerprint TLS/h2 do nosso Node"*. É o risco de detectabilidade mais concreto do dossiê |
| #9 | fork com malware distribuindo ZIP cru; 67 forks, auto-update ligado por padrão |
| #72 | o mantenedor está considerando **renomear o projeto** |

**Doutrina "passivo-apenas":** *"o teamclaude nunca origina chamadas à API da Anthropic, apenas observa
o tráfego que o Claude Code manda pelo proxy."* É o princípio que governa as rejeições dele — e é
exatamente o que o **chaveiro não pode fazer**, porque no chaveiro não passa tráfego nenhum. Ver §4.2.

---

### 2.6 · better-ccflare

O que é: o sucessor vivo do ccflare, e o proxy mais leve medido.

| Vitais | |
|---|---|
| Repo · licença | [tombii/better-ccflare](https://github.com/tombii/better-ccflare) · MIT |
| Testado aqui | overhead de **~77 ms (+1,5%)** — dentro do ruído |

**O que ninguém mais tem:**

- **Combos** — cadeias de fallback nomeadas atravessando provedores e modelos, uma por família
  (Opus/Sonnet/Haiku), com slots ordenados `(conta, modelo)` e cascata automática.
- **Modo remoto/headless** — credenciais OAuth ficam num servidor confiável e a máquina descartável só
  carrega uma chave `btr-`. **É o parente mais próximo do chaveiro que existe** (R-84).
- **Keepalive sintético que abre nova janela de 5 h** assim que a anterior reseta (R-21).
- **`stream_terminal_state`** (`complete`/`recovered`/`truncated`/`client_cancelled`) — expõe o 200 que
  morreu no meio.
- **Circuit breaker por conta** · PostgreSQL para multi-pod · `--doctor` / `--repair-db` · **único com
  ARM64 documentado**.

**Medido nesta máquina:** quatro estratégias funcionais, todas trocáveis ao vivo — o que confirma na
prática que a remoção delas no ccflare original era opinião, não restrição técnica. `/health` devolve
**503 com pool vazio**, o que causa laço de reinício sob supervisor antes do primeiro cadastro.

**Para o kyōmei:** é a **base do plano B**. Se a arquitetura virar porteiro, começa daqui — o overhead
está dentro do ruído e o modo remoto já é metade do desenho.

---

### 2.7 · ccflare — descartado

| | |
|---|---|
| Estado | último push **2026-04-19**; zero releases; zero tags |
| Silêncio | último comentário do dono em qualquer lugar do repo: **2025-08-19** |
| Segurança | **21 CVEs de dependência sem patch** (PR #61 sem revisão) · API de gestão **sem autenticação** · bind em `0.0.0.0` · tokens em texto puro no SQLite |
| Impacto | qualquer um na LAN — ou qualquer site via CSRF contra `localhost:8080` — lê **todo o histórico de prompts e respostas** |

**Por que ele ainda importa:** o aviso de banimento dele é a origem do medo que circula no ecossistema, e
é **opinião sem fonte**. O commit que removeu as estratégias justifica com *"for simplicity and clarity"*;
o commit de **documentação, três minutos depois**, é que introduz *"potential account bans"*. Zero
usuários relataram banimento. Escrito no segundo dia de vida do projeto.

**Para o kyōmei:** nada — exceto como lembrete de que o histórico de prompts em SQLite sem auth é o
retrato do que o porteiro faz e o chaveiro não.

---

### 2.8 · CC-Router

| Vitais | |
|---|---|
| Repo · licença | [VictorMinemu/CC-Router](https://github.com/VictorMinemu/CC-Router) · MIT |
| Testado aqui | v0.6.2 · overhead **+732 ms (+14%)** |

**Único do conjunto a interceptar o Claude Desktop / Cowork** via mitmproxy com escopo de processo — ao
custo de mitmproxy ≥ 11.1 e kernel ≥ 6.8 (eBPF). Também: descoberta de modelos ao vivo
(`GET /v1/models`), modo cliente sem instalação, tradução Anthropic-Messages → OpenAI-Responses.

**O que morde:** `cc-router setup` **reescreve o `~/.claude/settings.json` automaticamente** — foi
evitado no teste. O `accounts.json` é um **array puro**, não um objeto (descoberto na marra). E
`docs/security.md` afirma *"sem telemetria"* enquanto o README documenta telemetria Aptabase com
heartbeat de hora em hora.

**Comportamento oposto ao do teamclaude:** alterna conta **a cada requisição**, inclusive dentro do mesmo
`claude -p`. Cache de prompt frio toda vez.

---

### 2.9 · CRS (`claude-relay-service`)

O que é: o relay do mercado chinês, feito explicitamente para 拼车 ("carona" — compartilhamento entre
pessoas). **12.471★, o maior do levantamento.**

| Vitais | |
|---|---|
| Repo · licença | [Wei-Shaw/claude-relay-service](https://github.com/Wei-Shaw/claude-relay-service) · MIT |
| Infra | Redis obrigatório · Docker |

**O único verdadeiramente multi-usuário:**

- **Chave de API por pessoa** sobre um pool de contas (R-76) · quota individual (R-77) · limite de custo
  diário/total por pessoa (R-78) · atribuição de uso por pessoa (R-79) · **LDAP** (R-80)
- **Cartões de resgate de quota** — sistema de créditos (R-81)
- **Credenciais criptografadas em repouso** — AES-256-CBC no Redis. **O único que criptografa** (R-13)
- Proxy HTTP/SOCKS5 por conta, isolando IP (R-89) · TTL de cooldown por classe de erro (R-36) ·
  teste de saúde por cron (R-88) · `weeklyOpusCostLimit` (R-82)

**⚠️ E é onde estão os únicos banimentos confirmados de todo o levantamento:**

| Issue | Relato |
|---|---|
| #587 (2025-10-17, 40 comentários) | *"tive duas contas Claude MAX 20x banidas em sequência"* |
| #1048 (2026-03-03, 21 comentários) | *"todas as minhas cinco contas foram banidas ontem à noite"* — duraram de 1 a 3 dias |

Todos os relatos envolvem **carona entre várias pessoas + VPS remota**. O contraexemplo na mesma thread é
decisivo: um usuário com conta própria, servidor em Singapura, relata *"dois meses sem banimento"* e
confirma *"uso sozinho"*. O diagnóstico técnico mais citado na #1048 **não** é "trocou rápido demais" —
é **fingerprint**: clientes de versões diferentes atrás do mesmo relay parecem, do lado do servidor, um
mesmo dispositivo em upgrade/downgrade contínuo.

**Também:** versões ≤ v1.1.248 têm **bypass crítico de autenticação do admin**; o próprio projeto orienta
migrar para o sucessor (sub2api).

**Para o kyōmei:** é a referência de multi-usuário — e o aviso. O cenário de equipe deste projeto **é**
o perfil que aparece nesses dois relatos. Ver [R7 §1.3](07-catalogo-de-recursos-e-cronograma.md).

---

### 2.10 · CliGate

| Vitais | |
|---|---|
| Repo · licença | [codeking-ai/cligate](https://github.com/codeking-ai/cligate) · **AGPL-3.0** |

Escopo muito além de proxy: agente residente com memória, políticas, aprovações, tarefas agendadas, MCP,
ferramentas de shell/arquivo, automação de desktop, canais de chat (Telegram, Feishu, DingTalk), mascote
de desktop com SSE, transcrição de voz.

**O que morde:** API de gestão **sem nenhuma autenticação** (só CORS restrito a localhost), Node ≥ 24 +
Electron, documentação profunda só em chinês, e commits recentes intitulados `delete`, `delete`, `pet`.

**Para o kyōmei:** nada. Aparece no catálogo por completude e por ser um dos três que renovam contas
ociosas (refresh de fundo a cada 55 min + no start + 5 min antes de expirar).

---

### 2.11 · clauth

O que é: gerenciador de perfis em Rust com daemon e **servidor MCP**.

| Vitais | |
|---|---|
| Linguagem | Rust · testado aqui na **v0.14.0** |
| Armazenamento | `~/.clauth/profiles.toml` + `profiles/<nome>/credentials.json` |

**O recurso mais original de todo o levantamento.** `clauth mcp` responde JSON-RPC e expõe cinco
ferramentas à sessão viva do Claude Code:

| Ferramenta | O que faz |
|---|---|
| `list_profiles` | uso em cache, **zero quota** |
| `which` | qual perfil é dono da credencial desta sessão |
| `switch` | religa o perfil ativo global |
| **`delegate`** | **manda um prompt headless para outra conta** — gasta a janela dela, trava de profundidade 1 |
| `delegate_result` | busca resultado de um `delegate` em background |

> O `delegate` dispensa a troca de conta: você usa a quota da outra conta **de dentro da sessão atual**.
> É uma resposta melhor ao problema original do que um seletor.

**Também:** a melhor interface JSON do levantamento (`status --json` com `schema: 1` e ~18 campos por
perfil). E **conhece e protege o `mcpOAuth` explicitamente** — há comentários no fonte tratando
*"deleting the live file (and its unrelated `mcpOAuth`) outright"* como risco a evitar.

**Medido nesta máquina:** o teste de aceitação foi contornado semeando o armazenamento direto, porque
registrar conta exige TUI ou navegador. **Ponto de atenção não resolvido:** o código usa symlink, e a
issue #76561 do Claude Code relata que escritas de credencial **substituem symlinks**.

**Terceira fonte independente sobre sessão viva**, e a mais precisa porque diz *quando*:

> *"repoints the global `~/.claude` credentials THIS session reads; **Claude Code reloads them on its
> next token refresh**, so this session would start acting as the switched profile mid-task."*

**Para o kyōmei:** R-62/63/64 (servidor MCP com `delegate`) estão na fase 5 e são, na minha leitura, o
recurso de maior valor por linha de código de todo o catálogo.

---

### 2.12 · tcr (teamclaude-rs)

Porte do teamclaude para Rust, v0.1.0. Drop-in compatível com a config do original.

**Serve como contraexemplo, e é o único sinal do campo sobre Rust:** o porte **saiu com menos escopo** —
não expõe endpoint de controle, que o original tem. Sondagens em `/teamclaude/status` foram
**encaminhadas para a API real da Anthropic** (404).

**E entregou a demonstração mais clara de por que stickiness importa:**

| Configuração | Latência | Contas que atenderam |
|---|---|---|
| padrão (`sessionAffinity` desligado) | **9063 ms** | alternando 0,1,0,1… |
| `"sessionAffinity": true` | **6150 ms** | todas na mesma conta |

**Uma única flag corta 32% do tempo** — e o padrão do projeto é o lado errado dela. Round-robin estrito
alterna conta **dentro do mesmo `claude -p`**, e como o cache de prompt é escopado à conta, toda chamada
pega cache frio.

---

### 2.13 · clankermux

Fork de terceira geração (ccflare → better-ccflare → clankermux). Overhead medido **+189 ms (+3,7%)**.

**Tem menos estratégias que o pai** (2 contra 4), apesar de ser o fork mais recente. Nada de único.

---

## 3. Catálogo dos 98 recursos, com alocação

**Complexidade:** **P** = dias · **M** = semanas · **G** = meses.
**Onde:** fase do cronograma do [R7 §4](07-catalogo-de-recursos-e-cronograma.md) · ❌ = cortado
explicitamente · **—** = **não alocado a nenhuma fase** (é o que está aberto para debate).

### A · Mecanismo de troca

| # | Recurso | Quem faz | Cx | Onde |
|---|---|---|---|---|
| R-01 | Reescrever `.credentials.json` + `oauthAccount` de `.claude.json` | claude-swap, caam | P | **—** |
| R-02 | `CLAUDE_CONFIG_DIR` por conta (diretório completo isolado) | cc-profiles, ccs, clauth | P | **—** |
| R-03 | Proxy em `ANTHROPIC_BASE_URL` com injeção de credencial | 8 projetos | M | **—** (plano B) |
| R-04 | MITM com CA própria (pega Claude Desktop) | teamclaude, CC-Router | G | ❌ |
| R-05 | CA confiada só pelo processo filho | teamclaude | M | **—** (depende de R-04) |
| R-06 | Shallow profile — `$HOME` com auth real e o resto em symlink | caam | M | **—** |
| R-07 | Pin de conta por URL | teamclaude | P | **—** (depende de proxy) |
| R-08 | Pin de conta por variável de ambiente | teamclaude | P | **—** |

### B · Cofre e credencial

| # | Recurso | Quem faz | Cx | Onde |
|---|---|---|---|---|
| R-09 | Cofre local de credenciais por slot | claude-swap, caam, clauth | P | **0** |
| R-10 | **Protocolo de lock compatível com o do Claude Code** | **só claude-swap** | M | **0** |
| R-11 | Escrita atômica (temp + `rename`) | claude-swap, clauth | P | **0** |
| R-12 | **Preservar `mcpOAuth` no merge** | claude-swap, clauth | P | **0** |
| R-13 | **Criptografia em repouso** | **só CRS** | M | **—** ⚠️ |
| R-14 | Bundles cifrados para transporte (AES-256-GCM + Argon2id) | **só caam** | M | **3** |
| R-15 | Detecção da conta ativa por hash de conteúdo | **só caam** | P | **1** |
| R-16 | Import sem navegador, a partir da credencial existente | 4 projetos | P | **0** |
| R-17 | Login OAuth próprio com PKCE | 5 projetos | M | **—** ⚠️ |

### C · Renovação de token

| # | Recurso | Quem faz | Cx | Onde |
|---|---|---|---|---|
| R-18 | Renovar ao usar (N min antes de expirar) | quase todos | P | **1** |
| R-19 | **Renovar contas ociosas** | claude-swap, better-ccflare, CliGate | M | **1** |
| R-20 | **Coalescência de renovações concorrentes** | teamclaude | M | **—** ⚠️⚠️ |
| R-21 | Keepalive sintético que abre nova janela de 5 h | **só better-ccflare** | M | **6** |
| R-22 | Quarentena de conta com `invalid_grant` | claude-swap, teamclaude | P | **1** |
| R-23 | Persistir o token rotacionado no cofre | claude-swap | P | **1** |

### D · Rotação e estratégias

| # | Recurso | Quem faz | Cx | Onde |
|---|---|---|---|---|
| R-24 | **Stickiness / afinidade de sessão** | 6 projetos | M | **6** |
| R-25 | Round-robin | 5 projetos | P | **—** |
| R-26 | Escolher quem tem mais folga | claude-swap, better-ccflare, CC-Router | P | **2** |
| R-27 | Gastar primeiro o que reseta antes | claude-swap, teamclaude, better-ccflare | M | **2** |
| R-28 | Prioridade fixa definida por você | 4 projetos | P | **—** |
| R-29 | Estratégia `smart` | **só caam** | G | **—** |
| R-30 | **Combos** — cadeias de fallback | **só better-ccflare** | G | **—** |
| R-31 | Trocar estratégia ao vivo | better-ccflare | P | **—** |
| R-32 | Gatilho por limiar de quota (90% / 98%) | claude-swap, teamclaude | P | **—** ⚠️ |
| R-33 | Gatilho por 429 recebido | 5 projetos | P | **—** ⚠️ |
| R-34 | Tratamento separado de 529 | better-ccflare, CRS | P | **—** |
| R-35 | Circuit breaker por conta | **só better-ccflare** | M | **6** |
| R-36 | TTL de cooldown por classe de erro | **só CRS** | M | **—** |
| R-37 | **Storm control** | **só teamclaude** | M | **6** |
| R-38 | `holdSeconds` | **só teamclaude** | M | **—** (depende de proxy) |

### E · Quota e observabilidade

| # | Recurso | Quem faz | Cx | Onde |
|---|---|---|---|---|
| R-39 | Ler quota do endpoint `/api/oauth/usage` (polling) | claude-swap, caam | P | **2** |
| R-40 | **Ler quota passivamente dos headers** (custo zero) | teamclaude, better-ccflare | M | **6** ⚠️ |
| R-41 | **Política de polling medida** (~28–30 req/h, AIMD, jitter) | **só claude-swap** | M | **2** |
| R-42 | **Quota por família de modelo** | **só teamclaude** | M | **2** |
| R-43 | **Projeção semanal** | **só claude-swap** | M | **2** |
| R-44 | Previsão e planejador de sessão | **só caam** | G | **—** |
| R-45 | `stream_terminal_state` | **só better-ccflare** | M | **6** ⚠️ |
| R-46 | Histórico de requisições e analytics | 4 projetos | M | **—** ⚠️ |
| R-47 | Pontuação de saúde por conta | **só caam** | M | **6** |

### F · Seleção e vínculo

| # | Recurso | Quem faz | Cx | Onde |
|---|---|---|---|---|
| R-48 | Trocar conta manualmente por número/e-mail | 4 projetos | P | **0** |
| R-49 | Apelidos por conta | claude-swap | P | **0** |
| R-50 | Vínculo diretório → conta | claude-swap, caam | P | **5** |
| R-51 | **`.claude-profile` commitável** | **só cc-profiles** | P | **5** |
| R-52 | Troca automática no `cd` | cc-profiles | P | **5** |
| R-53 | Rodar como outra conta só naquele terminal | claude-swap, caam | M | **—** |
| R-54 | `disable`/`enable` | claude-swap, teamclaude, CRS | P | **2** |

### G · Interfaces

| # | Recurso | Quem faz | Cx | Onde |
|---|---|---|---|---|
| R-55 | CLI com saída JSON versionada | claude-swap, caam, clauth | P | **0** |
| R-56 | **NDJSON de eventos em stream** | claude-swap, caam | P | **2** |
| R-57 | Códigos de saída como resultado | claude-swap | P | **0** |
| R-58 | TUI / dashboard de terminal | 6 projetos | M | **5** |
| R-59 | Dashboard web | 5 projetos | G | **—** |
| R-60 | REST de gestão | 6 projetos | M | **5** |
| R-61 | SSE / eventos ao vivo | better-ccflare, CliGate | M | **5** |
| R-62 | **Servidor MCP expondo as contas à sessão viva** | **só clauth** | M | **5** |
| R-63 | **`delegate`** | **só clauth** | G | **5** |
| R-64 | `delegate_result` | **só clauth** | M | **5** |
| R-65 | Interface `robot` desenhada para agentes | **só caam** | M | **—** |
| R-66 | `env --ide vscode\|cursor\|windsurf` | **só ccs** | P | **5** |
| R-67 | Menu bar / mascote de desktop | claude-swap (macOS), CliGate | M | **—** |

### H · Serviço e operação

| # | Recurso | Quem faz | Cx | Onde |
|---|---|---|---|---|
| R-68 | Unit systemd (`--user`) | teamclaude, CC-Router, better-ccflare | P | **4** |
| R-69 | **Daemon com lock de instância única + `status.json` atômico** | **só clauth** | M | **4** |
| R-70 | Deploy em Docker | ccs, CRS, better-ccflare | M | **—** ⚠️ |
| R-71 | Deploy remoto por SSH | **só ccs** | M | **—** |
| R-72 | PostgreSQL para multi-pod / Kubernetes | **só better-ccflare** | G | ❌ |
| R-73 | `--doctor` / `--repair-db` | **só better-ccflare** | P | **6** |
| R-74 | Auto-update com SHA-256 e recusa de downgrade | **só cc-profiles** | P | **—** ⚠️ |
| R-75 | ARM64 documentado | **só better-ccflare** | P | **—** ⚠️ |

### I · Multi-usuário e equipe

| # | Recurso | Quem faz | Cx | Onde |
|---|---|---|---|---|
| R-76 | **Chave de API por pessoa, sobre um pool de contas** | **só CRS** | G | **3** |
| R-77 | **Quota individual por pessoa** | **só CRS** | M | **4** |
| R-78 | **Limite de custo diário/total por pessoa** | **só CRS** | M | **4** |
| R-79 | **Atribuição de uso por pessoa** | **só CRS** | M | **4** |
| R-80 | Integração LDAP | **só CRS** | G | ❌ |
| R-81 | Cartões de resgate de quota | **só CRS** | M | ❌ |
| R-82 | `weeklyOpusCostLimit` | **só CRS** | P | **4** |
| R-83 | Autenticação na API de gestão | CRS, caam, better-ccflare | M | **3** |
| R-84 | Credencial no servidor; cliente só com chave curta | **só better-ccflare** | M | **3** |

### J · Risco e segurança

| # | Recurso | Quem faz | Cx | Onde |
|---|---|---|---|---|
| R-85 | **Detecção de ban com auto-pause** | **só ccs** | M | **4** |
| R-86 | Deduplicação de conta entre provedores | **só ccs** | P | **—** |
| R-87 | Aviso de sessão concorrente | **só ccs** | P | **4** |
| R-88 | Teste de saúde por conta, agendado | **só CRS** | P | **4** |
| R-89 | Proxy HTTP/SOCKS5 por conta (isola IP) | **só CRS** | M | **—** |
| R-90 | Rotação de IP de saída (proxy residencial) | **só teamclaude** | M | ❌ |

### K · Amplitude

| # | Recurso | Quem faz | Cx | Onde |
|---|---|---|---|---|
| R-91 | Vários provedores de modelo (14+) | ccs, better-ccflare | G | **—** |
| R-92 | Vários CLIs além do Claude Code | ccs, caam, CRS, CliGate | G | **—** |
| R-93 | Descoberta de modelos ao vivo | **só CC-Router** | P | **6** |
| R-94 | Tradução Anthropic-Messages ↔ OpenAI-Responses | CC-Router, CliGate | G | **—** |
| R-95 | Injeção de ferramentas em CLIs que não têm | **só ccs** | G | **—** |
| R-96 | Contexto por perfil: `isolated` vs `shared` | **só ccs** | G | **—** |
| R-97 | Canais de chat (Telegram, Feishu, DingTalk) | **só CliGate** | G | **—** |
| R-98 | Login em lote por painéis do WezTerm | **só caam** | P | **—** |

### As 6 lacunas que ninguém preenche

Não são recursos existentes — são o que o cenário de equipe exige e **nenhum dos 13 tem**:

| # | Lacuna | Por que é necessária | Onde |
|---|---|---|---|
| **F-1** | Renovação com dono único | só um processo no mundo pode renovar cada conta, ou as cópias se matam | **3** |
| **F-2** | Lock distribuído | R-10 coordena processos numa máquina; entre máquinas não vale nada | **3** |
| **F-3** | Distribuição segura de credencial | levar token para outra máquina sem expor em texto puro | **3** |
| **F-4** | Revogação do acesso de uma pessoa | alguém sai da equipe sem derrubar os demais | **3** |
| **F-5** | Visão de quem está usando o quê agora | duas pessoas na mesma conta estouram a janela de 5 h sem perceber | **3** |
| **F-6** | Uniformidade de versão de cliente | é o diagnóstico de fingerprint das threads de banimento | **—** ⚠️ |

---

## 4. O que a contagem revela

### 4.1 · 40 dos 98 não estão em fase nenhuma

| | Quantos |
|---|---|
| Alocados a uma fase (0–6) | **53** |
| Cortados explicitamente ([R7 §5](07-catalogo-de-recursos-e-cronograma.md) e §7) | **5** — R-04, R-72, R-80, R-81, R-90 |
| **Não alocados** | **40** |

A maioria dos 40 é irrelevante para o chaveiro por construção: o grupo K inteiro (amplitude, 8), quase
todo o grupo A (mecanismos alternativos de troca, 7) e metade do D (estratégias de rotação de proxy, 10).
Isso é saudável — significa que o escopo foi cortado, não esquecido.

**Mas oito deles não são irrelevantes.** Estão marcados ⚠️ acima:

| # | Recurso | Por que a ausência incomoda |
|---|---|---|
| **R-20** | Coalescência de renovações | ⚠️⚠️ É o mecanismo que impede duas renovações simultâneas de queimarem o mesmo refresh token de uso único — **o problema central do [R7 §1.1](07-catalogo-de-recursos-e-cronograma.md)**. E foi um dos quatro fatores que decidiram Go ([R10 §3](10-decisao-de-linguagem.md)) |
| **R-13** | Criptografia em repouso | o servidor do chaveiro é o **único ponto do sistema com todos os refresh tokens juntos**. É exatamente onde criptografia em repouso deixa de ser enfeite |
| **R-17** | Login OAuth com PKCE | R-16 (import) cobre "já logado nesta máquina". Sem R-17, **toda conta nova exige alguém logar num navegador e exportar à mão** |
| **R-70** | Deploy em Docker | o servidor precisa rodar em algum lugar, e ninguém decidiu onde |
| **R-74 / F-6** | Auto-update com SHA-256 · uniformidade de versão | o [R7 §5](07-catalogo-de-recursos-e-cronograma.md) lista F-6 entre "o que reduz risco de verdade, **e está no cronograma**" — mas ele não está em fase nenhuma |
| **R-75** | ARM64 | o [R10 §3](10-decisao-de-linguagem.md) diz que deixou de ser refinamento quando as máquinas ficaram heterogêneas |
| **R-46** | Histórico de requisições | R-79 (atribuição de uso por pessoa, fase 4) precisa de onde ler |
| **R-32 / R-33** | Gatilhos por quota e por 429 | ver §4.2 — no chaveiro, quem os observa? |

### 4.2 · A consequência estrutural do chaveiro: ele é cego ao tráfego

> ⚠️ **[rev.6] · 2026-08-07 — esta seção está parcialmente errada.** O Claude Code expõe o hook
> **`StopFailure`**, com matcher por tipo de erro (`rate_limit`, `authentication_failed`, `overloaded`,
> `billing_error`, `oauth_org_not_allowed`) — **o cliente avisa o agente local, sem proxy e sem
> polling**. E a quota pode ser lida por uma **requisição mínima de ~10 tokens** que devolve os headers
> `anthropic-ratelimit-unified-*`, inclusive num 429.
>
> **O servidor continua cego; o agente local não.** Ver
> [R14 §1.2 e §9](14-superficies-nativas-do-claude-code.md) e
> [R13 §9.9](13-achados-da-comunidade.md). O texto original fica abaixo, como estava.

Esta é a implicação que o catálogo torna visível e que nenhum relatório anterior enunciou.

No **porteiro**, todas as requisições passam pelo servidor. Ele lê os headers
`anthropic-ratelimit-unified-*` de graça (R-40), vê cada 429 (R-33) e cada 529 (R-34), sabe quando um
stream morreu no meio (R-45) e tem histórico completo (R-46).

**No chaveiro nada disso passa por lugar nenhum.** O tráfego vai direto da máquina de cada pessoa para
`api.anthropic.com` — que é precisamente a vantagem do desenho ([R8 §4.5](08-anatomia-da-credencial-e-arquiteturas.md):
o servidor nunca vê o código de ninguém). O preço é que **o servidor não observa nada**.

Só há três saídas, e nenhuma é gratuita:

| Saída | Como funciona | Custo |
|---|---|---|
| **Polling** (R-39 + R-41) | o servidor consulta `/api/oauth/usage` por conta | é o endpoint que a Anthropic **está apertando** (claude-swap #146, bloqueios de ~1 h). Custa requisições e atrai atenção |
| **O agente local reporta** | cada máquina observa o próprio tráfego e envia resumo ao servidor | reintroduz um observador na máquina do usuário — mais código no cliente, que o [R8 §7](08-anatomia-da-credencial-e-arquiteturas.md) queria manter mínimo |
| **Não observar** | distribuir crachás e deixar o 429 ser problema de quem o recebe | perde R-32, R-33, R-85 (detecção de ban) e F-5 (quem está usando o quê) |

**A fase 2 inteira do cronograma assume observação.** Vale decidir qual das três saídas antes de
escrevê-la — e o polling, que é o que o claude-swap faz hoje nesta máquina, é o único já validado em
produção.

### 4.3 · A concentração de originalidade

Contando recursos que **um único projeto** implementa:

| Projeto | Recursos exclusivos |
|---|---|
| **CRS** | 8 — R-13, R-36, R-76, R-77, R-78, R-79, R-80, R-81, R-89 |
| **caam** | 7 — R-06, R-14, R-15, R-29, R-44, R-47, R-65, R-98 |
| **better-ccflare** | 6 — R-21, R-30, R-35, R-45, R-72, R-73, R-75, R-84 |
| **teamclaude** | 5 — R-05, R-37, R-38, R-42, R-90 |
| **clauth** | 4 — R-62, R-63, R-64, R-69 |
| **ccs** | 4 — R-85, R-86, R-87, R-95, R-96 |
| **claude-swap** | 3 — R-10, R-41, R-43 |
| **cc-profiles** | 2 — R-51, R-74 |
| **CC-Router** | 1 — R-93 |
| **CliGate** | 1 — R-97 |

Leitura: **o CRS é o único que resolveu equipe, e o caam o único que resolveu ergonomia.** Os três
recursos exclusivos do claude-swap são poucos mas são todos de **correção** — lock, política de polling
e projeção — que é justamente o que o kyōmei precisa herdar primeiro.

---

## 5. Estado do kyōmei quando este documento foi escrito

| | |
|---|---|
| Arquitetura | **chaveiro** (coordenador de credencial) — [R8 §4.2](08-anatomia-da-credencial-e-arquiteturas.md), confirmada pelo [R9](09-experimento-da-credencial-sem-refresh-token.md) |
| Linguagem | **Go** — [R10 §6](10-decisao-de-linguagem.md). Identificador técnico `kyomei` (module paths são ASCII); nome próprio **kyōmei** |
| Equipe | 3 hoje, menos de 10 |
| Cronograma | ~12 semanas em 6 fases — [R7 §4](07-catalogo-de-recursos-e-cronograma.md) |
| Código escrito | **zero linhas** |
| Última suposição estrutural aberta | **o mesmo access token serve duas origens ao mesmo tempo?** — teste desenhado, não executado |

**Regras de desenho já fixadas por medição:**

1. O agente local **omite `refreshToken`**. Nunca escreve valor de fachada — um valor falso faz o Claude
   Code apagar o crachá recém-entregue ([R9 §3](09-experimento-da-credencial-sem-refresh-token.md)).
2. **Entregar crachá com mais de 5 minutos de vida.** Abaixo disso o cliente tenta renovar sozinho
   ([R11 §3](11-sessao-longa-e-a-margem-de-renovacao.md)).
3. **Não existe timer de renovação de fundo.** O gatilho é por evento — arranque e requisição
   ([R11 §1](11-sessao-longa-e-a-margem-de-renovacao.md)).
4. O invariante de aceitação é **chaves idênticas *e* nenhum valor vazio** — nem hash, nem `mtime`
   ([R9 §3](09-experimento-da-credencial-sem-refresh-token.md), [R11 §7](11-sessao-longa-e-a-margem-de-renovacao.md)).
5. **Nunca dois gerenciadores de credencial ao mesmo tempo** ([R6](06-handoff-e-brief-do-projeto.md), anti-padrão).
