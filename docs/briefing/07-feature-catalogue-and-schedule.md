# Relatório 7 — Catálogo completo de recursos e cronograma de desenvolvimento

> **Data:** 2026-08-04 (segunda sessão) · Consolida [R1](01-comparativo-inicial.md),
> [R2](02-dossie-aprofundado.md), [R3](03-matriz-de-recursos.md), [R5](05-testes-empiricos.md).
> **Novo requisito desta sessão:** o pool de contas passa a ser usado por **pessoas diferentes, cada
> uma no seu computador**, compartilhando as mesmas assinaturas.

---

## 1. O requisito novo muda a arquitetura — e o motivo é técnico, não jurídico

A decisão do [R6](06-handoff-e-brief-do-projeto.md) era **troca de credencial local, sem proxy**. Ela
não sobrevive ao requisito de equipe, e a razão não tem nada a ver com termos de uso.

### 1.1 O refresh token de uso único torna cópias mutuamente destrutivas

A Anthropic **rotaciona o refresh token a cada uso**: renovar consome o token atual e emite outro. Isso
é fato verificado por três fontes independentes no R5, e as issues coletadas dos projetos descrevem a
consequência com precisão:

> *"Anthropic rotates the refresh token on use, so N stale 401s rotate the family N times."*
>
> *"They race, only the last one's tokens land on disk, and the other accounts keep the refresh tokens
> that were just rotated away. On the next restart those stale tokens are rejected with
> `invalid_grant`."*
>
> *"Both hold one refresh token; […] rotates it on every refresh, so **whichever refreshes second is
> left with a dead one**."*

Traduzindo para o cenário de equipe:

```
Ana e Bruno têm a mesma conta.        t0   ambos com refresh token R1
Ana renova   → recebe R2              t1   Ana: R2 (viva) · Bruno: R1 (morta)
Bruno renova → R1 já foi consumida    t2   Bruno: invalid_grant, conta cai
```

Não é corrida rara nem azar: é o comportamento normal do protocolo. **Duas cópias da mesma credencial
em máquinas diferentes se matam mutuamente**, e a frequência é a da renovação (a cada 5–8 h por
máquina). O claude-swap registra isso na issue #164 — *"contas compartilhadas entre máquinas morriam
simultaneamente"*.

### 1.2 Só existem duas saídas, e as duas são um serviço central

| Saída | Como funciona | Vira, na prática |
|---|---|---|
| **A — Relay** | Ninguém tem a credencial. Um serviço central detém os tokens, faz todas as renovações e as máquinas falam com ele | um proxy — o que o CRS é |
| **B — Coordenador de credencial** | As máquinas têm cópia, mas só o serviço central pode renovar; a cada rotação ele empurra o token novo para todo mundo | um relay com passo extra, e uma janela de inconsistência a cada rotação |

Não há terceira opção. O **lock de arquivo local**, que é a defesa do desenho atual, não atravessa
máquinas — ele coordena processos no mesmo sistema de arquivos.

**Consequência para o projeto:** o núcleo "troca de credencial" continua válido e continua sendo a
primeira coisa a construir, mas ele deixa de ser o produto inteiro. Vira o **cliente local** de um
serviço de coordenação.

### 1.2.1 [rev.3] O custo real de cada saída, corrigido

A saída A reintroduz o proxy que o R6 havia descartado. Testado empiricamente
([R5, Teste 10](05-testes-empiricos.md)), o custo é menor do que se supunha:

| | Saída A · relay | Saída B · coordenador |
|---|---|---|
| Latência | +1,5% a +71% | **zero** — o tráfego não desvia |
| Busca de ferramentas MCP | ~~perdida~~ → **preservável** com `ENABLE_TOOL_SEARCH=true` | preservada |
| **Remote Control** | **perdido, sem volta** (v2.1.196+) | preservado |
| Se o serviço cair | ninguém trabalha | todos seguem até o token expirar |
| Já existe pronto | sim (CRS) | **não, em lugar nenhum** |

A ressalva da saída A: preservar a busca exige que o relay encaminhe os blocos `tool_reference`
**byte a byte**. A referência de protocolo é explícita — um gateway que inspeciona ou reescreve corpos
quebra isso do mesmo jeito que removê-los.

**Assimetria que decide o desenho da saída B.** Só o *refresh token* é de uso único; o *access token*
não rotaciona e vale 5–8 h. Logo o coordenador pode guardar **apenas o refresh token** e distribuir
**somente access tokens** — e as máquinas ficam incapazes de se destruir mutuamente, porque nunca
recebem o que rotaciona.

~~⚠️ **Não verificado:** o Claude Code espera encontrar um refresh token no arquivo. Sem ele, ao chegar
perto da expiração, tentará renovar sozinho e falhará. O agente local precisa substituir o access token
antes disso. **É o primeiro teste da fase 3** e leva cerca de duas horas.~~

✅ **[rev.4] · 2026-08-06 — verificado, e a suposição estava errada.** O Claude Code **não** espera
encontrar um refresh token: com o campo ausente, ele envia a requisição normalmente e não tenta renovar
em momento algum. **Não há margem de antecedência a respeitar.**

O que existe é o inverso: com um refresh token **falso** no lugar de nenhum, ele tenta renovar, falha, e
**apaga o access token recém-entregue**. O agente local deve **omitir o campo**, nunca escrever um valor
de fachada. Ver [R9](09-experimento-da-credencial-sem-refresh-token.md).

### 1.3 O que isso significa para o risco

Registro factual, uma vez, sem repetir adiante:

- **Consumer Terms §2** — *"You may not share your Account login information, Anthropic API key, or
  Account credentials with anyone else."* No R2 essa cláusula estava marcada como não aplicável, com a
  justificativa literal *"você é o único usuário"*. É essa premissa que o novo requisito remove.
- **Os únicos banimentos confirmados** de todo o levantamento (CRS #587 e #1048) são deste perfil.
  Na #1048, **cinco contas caíram na mesma noite** — o enforcement atingiu o pool inteiro, não uma conta.
- O diagnóstico técnico mais citado naquelas threads **não** é "trocou rápido demais", e sim
  **fingerprint**: clientes de versões diferentes atrás do mesmo relay parecem, do lado do servidor, um
  mesmo dispositivo em upgrade/downgrade contínuo. Some-se a isso o **Device ID persistente de 256
  bits** em `~/.claude.json`, enviado com `account_uuid` e `organization_uuid`.

A decisão é do dono das assinaturas. O que este documento faz é planejar o trabalho pedido e ser
explícito sobre o que não vai construir (seção 5).

---

## 2. Catálogo completo de recursos

**13 projetos.** Dez da matriz do R3 (claude-swap, caam, claude-code-profiles, ccs, teamclaude,
better-ccflare, ccflare, CC-Router, CRS, CliGate) mais três que só apareceram nos testes do R5
(**clauth**, **teamclaude-rs/`tcr`**, **clankermux**).

Cada recurso tem um código (`R-nn`) usado pelo cronograma da seção 4.
Complexidade: **P** = dias · **M** = semanas · **G** = meses.

### A. Mecanismo de troca

| # | Recurso | Quem faz | Cx |
|---|---|---|---|
| R-01 | Reescrever `.credentials.json` + `oauthAccount` de `.claude.json` | claude-swap, caam | P |
| R-02 | `CLAUDE_CONFIG_DIR` por conta (diretório completo isolado) | claude-code-profiles, ccs, clauth | P |
| R-03 | Proxy em `ANTHROPIC_BASE_URL` com injeção de credencial | teamclaude, ccflare, better-ccflare, clankermux, CC-Router, CRS, CliGate, tcr | M |
| R-04 | MITM com CA própria (pega Claude Desktop, não só CLI) | teamclaude, CC-Router | G |
| R-05 | CA confiada só pelo processo filho, nunca no trust store do sistema | teamclaude | M |
| R-06 | Shallow profile — `$HOME` com auth real e o resto em symlink | caam | M |
| R-07 | Pin de conta por URL (`/tc-acct/<email>/v1/messages`) | teamclaude | P |
| R-08 | Pin de conta por variável de ambiente (`TC_ACCT`) | teamclaude | P |

### B. Cofre e credencial

| # | Recurso | Quem faz | Cx |
|---|---|---|---|
| R-09 | Cofre local de credenciais por slot | claude-swap, caam, clauth | P |
| R-10 | **Protocolo de lock compatível com o do Claude Code** (3 locks, na ordem) | **só claude-swap** | M |
| R-11 | Escrita atômica (temp + `rename`) | claude-swap, clauth | P |
| R-12 | **Preservar `mcpOAuth` no merge** (não substituir o arquivo) | claude-swap, clauth | P |
| R-13 | Criptografia em repouso | **só CRS** (AES-256-CBC no Redis) | M |
| R-14 | Bundles cifrados para transporte (AES-256-GCM + Argon2id) | **só caam** | M |
| R-15 | Detecção da conta ativa por hash de conteúdo (sem arquivo de estado) | **só caam** | P |
| R-16 | Import sem navegador, a partir da credencial existente | teamclaude, caam, CC-Router, CliGate | P |
| R-17 | Login OAuth próprio com PKCE | better-ccflare, clankermux, CRS, CliGate, clauth | M |

### C. Renovação de token

| # | Recurso | Quem faz | Cx |
|---|---|---|---|
| R-18 | Renovar ao usar (N min antes de expirar) | quase todos | P |
| R-19 | **Renovar contas ociosas** (impede o apodrecimento) | claude-swap, better-ccflare, CliGate | M |
| R-20 | Coalescência de renovações concorrentes | teamclaude | M |
| R-21 | **Keepalive sintético que abre nova janela de 5 h no reset** | **só better-ccflare** | M |
| R-22 | Quarentena de conta com `invalid_grant` | claude-swap, teamclaude | P |
| R-23 | Persistir o token rotacionado no cofre após renovar | claude-swap | P |

### D. Rotação e estratégias

| # | Recurso | Quem faz | Cx |
|---|---|---|---|
| R-24 | **Stickiness / afinidade de sessão** (preserva cache de prompt) | ccflare, better-ccflare, CRS, ccs, teamclaude, tcr | M |
| R-25 | Round-robin | CC-Router, ccs, caam, CliGate, tcr | P |
| R-26 | Escolher quem tem mais folga (`best` / `least-used`) | claude-swap, better-ccflare, CC-Router | P |
| R-27 | Gastar primeiro o que reseta antes (`consume-first`) | claude-swap, teamclaude, better-ccflare | M |
| R-28 | Prioridade fixa definida por você | CRS, teamclaude, better-ccflare, ccs | P |
| R-29 | Estratégia `smart` — cooldown + saúde + recência + tier + jitter | **só caam** | G |
| R-30 | **Combos** — cadeias de fallback (conta, modelo) por família | **só better-ccflare** | G |
| R-31 | Trocar estratégia ao vivo, sem reiniciar | better-ccflare | P |
| R-32 | Gatilho por limiar de quota (90% / 98%) | claude-swap, teamclaude | P |
| R-33 | Gatilho por 429 recebido | CC-Router, CRS, CliGate, better-ccflare, caam | P |
| R-34 | Tratamento separado de 529 (sobrecarga) | better-ccflare, CRS | P |
| R-35 | Circuit breaker por conta | **só better-ccflare** | M |
| R-36 | TTL de cooldown por classe de erro, ajustável por conta | **só CRS** | M |
| R-37 | **Storm control** — concorrência sobe de 1 após a troca | **só teamclaude** | M |
| R-38 | `holdSeconds` — segurar o cliente esperando quota em vez de 429 | **só teamclaude** | M |

### E. Quota e observabilidade

| # | Recurso | Quem faz | Cx |
|---|---|---|---|
| R-39 | Ler quota do endpoint `/api/oauth/usage` (polling) | claude-swap, caam | P |
| R-40 | **Ler quota passivamente dos headers da resposta** (custo zero) | teamclaude, better-ccflare | M |
| R-41 | **Política de polling medida** (~28–30 req/h, AIMD, jitter) | **só claude-swap** | M |
| R-42 | **Quota por família de modelo** (Fable/Sonnet/Opus separados) | **só teamclaude** | M |
| R-43 | **Projeção semanal** (`expectedPct`, `aheadOfPace`, `projectedExhaustionAt`) | **só claude-swap** | M |
| R-44 | Previsão e planejador de sessão (`limits --forecast`, `precheck`) | **só caam** | G |
| R-45 | `stream_terminal_state` — expõe o 200 que morreu no meio | **só better-ccflare** | M |
| R-46 | Histórico de requisições e analytics | better-ccflare, CRS, ccflare, CliGate | M |
| R-47 | Pontuação de saúde por conta (🟢🟡🔴) com decaimento de penalidade | **só caam** | M |

### F. Seleção e vínculo

| # | Recurso | Quem faz | Cx |
|---|---|---|---|
| R-48 | Trocar conta manualmente por número/e-mail | claude-swap, caam, ccs, CliGate | P |
| R-49 | Apelidos por conta | claude-swap | P |
| R-50 | Vínculo diretório → conta | claude-swap (`map`), caam (cascata) | P |
| R-51 | **`.claude-profile` commitável — a conta segue a pasta, o time herda** | **só claude-code-profiles** | P |
| R-52 | Troca automática no `cd` (hooks de shell) | claude-code-profiles | P |
| R-53 | Rodar como outra conta só naquele terminal (`run`) | claude-swap, caam | M |
| R-54 | `disable`/`enable` — segurar conta fora da rotação | claude-swap, teamclaude, CRS | P |

### G. Interfaces

| # | Recurso | Quem faz | Cx |
|---|---|---|---|
| R-55 | CLI com saída JSON versionada | claude-swap (`schema 1`), caam, clauth | P |
| R-56 | **NDJSON de eventos em stream** (`poll`, `switch`, `no-switch`…) | claude-swap, caam (`robot watch`) | P |
| R-57 | Códigos de saída como resultado (0/1/2/3) | claude-swap | P |
| R-58 | TUI / dashboard de terminal | claude-swap, caam, teamclaude, ccflare, CC-Router, clauth | M |
| R-59 | Dashboard web | ccs, better-ccflare, ccflare, CRS, CliGate | G |
| R-60 | REST de gestão | caam, better-ccflare, CC-Router, CRS, CliGate, teamclaude | M |
| R-61 | SSE / eventos ao vivo | better-ccflare, CliGate | M |
| R-62 | **Servidor MCP expondo as contas à sessão viva** | **só clauth** | M |
| R-63 | **`delegate` — mandar prompt para outra conta de dentro da sessão** | **só clauth** | G |
| R-64 | `delegate_result` — buscar resultado de delegação em background | **só clauth** | M |
| R-65 | Interface `robot` desenhada para agentes | **só caam** | M |
| R-66 | `env --ide vscode\|cursor\|windsurf` | **só ccs** | P |
| R-67 | Menu bar / mascote de desktop | claude-swap (macOS), CliGate | M |

### H. Serviço e operação

| # | Recurso | Quem faz | Cx |
|---|---|---|---|
| R-68 | Unit systemd (`--user`) | teamclaude (PR), CC-Router, better-ccflare | P |
| R-69 | **Daemon com lock de instância única + `status.json` atômico** | **só clauth** | M |
| R-70 | Deploy em Docker | ccs, CRS, better-ccflare | M |
| R-71 | Deploy remoto por SSH | **só ccs** | M |
| R-72 | PostgreSQL para multi-pod / Kubernetes | **só better-ccflare** | G |
| R-73 | `--doctor` / `--repair-db` | **só better-ccflare** | P |
| R-74 | Auto-update com verificação de SHA-256 e recusa de downgrade | **só claude-code-profiles** | P |
| R-75 | ARM64 documentado | **só better-ccflare** | P |

### I. Multi-usuário e equipe

| # | Recurso | Quem faz | Cx |
|---|---|---|---|
| R-76 | **Chave de API por pessoa, sobre um pool de contas** | **só CRS** | G |
| R-77 | **Quota individual por pessoa** | **só CRS** | M |
| R-78 | **Limite de custo diário/total por pessoa** | **só CRS** | M |
| R-79 | **Atribuição de uso por pessoa** | **só CRS** | M |
| R-80 | Integração LDAP | **só CRS** | G |
| R-81 | Cartões de resgate de quota (créditos) | **só CRS** | M |
| R-82 | `weeklyOpusCostLimit` — orçamento por modelo | **só CRS** | P |
| R-83 | Autenticação na API de gestão (JWT / token) | CRS, caam, better-ccflare | M |
| R-84 | Credencial fica no servidor; o cliente só tem uma chave curta | **só better-ccflare** (modo remoto) | M |

### J. Risco e segurança

| # | Recurso | Quem faz | Cx |
|---|---|---|---|
| R-85 | **Detecção de ban parseando o erro do upstream, com auto-pause** | **só ccs** | M |
| R-86 | Deduplicação de conta entre provedores | **só ccs** | P |
| R-87 | Aviso de sessão concorrente | **só ccs** | P |
| R-88 | Teste de saúde por conta, agendado | **só CRS** | P |
| R-89 | Proxy HTTP/SOCKS5 por conta (isola IP) | **só CRS** | M |
| R-90 | Rotação de IP de saída (proxy residencial) | **só teamclaude** | M |

### K. Amplitude

| # | Recurso | Quem faz | Cx |
|---|---|---|---|
| R-91 | Vários provedores de modelo (14+) | ccs, better-ccflare | G |
| R-92 | Vários CLIs além do Claude Code | ccs (5 runtimes), caam (5), CRS (5), CliGate (4) | G |
| R-93 | Descoberta de modelos ao vivo (`GET /v1/models`) | **só CC-Router** | P |
| R-94 | Tradução Anthropic-Messages ↔ OpenAI-Responses | CC-Router, CliGate | G |
| R-95 | Injeção de ferramentas (WebSearch etc.) em CLIs que não têm | **só ccs** | G |
| R-96 | Contexto por perfil: `isolated` vs `shared` com `context_group` | **só ccs** | G |
| R-97 | Canais de chat (Telegram, Feishu, DingTalk) | **só CliGate** | G |
| R-98 | Login em lote por painéis do WezTerm | **só caam** | P |

---

## 3. O que o cenário de equipe exige e **ninguém** tem

Cruzando a seção 2 com o problema da seção 1:

| Falta | Por que é necessário | Quem chega perto |
|---|---|---|
| **F-1 · Renovação com dono único** | Só um processo no mundo pode renovar cada conta, ou as cópias se matam (§1.1) | CRS (por ser central), ninguém no modelo distribuído |
| **F-2 · Lock distribuído** | R-10 coordena processos numa máquina; entre máquinas não vale nada | ninguém |
| **F-3 · Distribuição segura de credencial** | Levar token para outra máquina sem expor em texto puro | caam (R-14), mas manual e sem revogação |
| **F-4 · Revogação de acesso de uma pessoa** | Alguém sai da equipe e o acesso precisa cair sem derrubar os demais | CRS (chave por pessoa, R-76) |
| **F-5 · Visão de quem está usando o quê agora** | Duas pessoas na mesma conta estouram a janela de 5 h sem perceber | teamclaude (por sessão), nenhum entre máquinas |
| **F-6 · Uniformidade de versão de cliente** | Versões diferentes atrás do mesmo pool é o diagnóstico de fingerprint das threads de banimento | ninguém |

**F-1 e F-2 não são opcionais.** Sem eles, o pool se autodestrói em dias — independentemente de
qualquer política da Anthropic.

---

## 4. Cronograma

Ordenado por **valor ÷ complexidade**, com cada fase entregando algo utilizável. As fases 0–2 valem
para qualquer desenho; a bifurcação começa na fase 3.

### Fase 0 — Fundação verificável · ~1 semana

Objetivo: provar que a troca local é correta antes de qualquer coisa distribuída.

| Entrega | Recursos |
|---|---|
| Teste de invariância do `mcpOAuth` como primeiro caso de teste | R-12 |
| Merge por chave + escrita atômica (`temp` → `fsync` → `rename`) | R-11, R-12 |
| Protocolo de lock do Claude Code, os 3 locks na ordem | R-10 |
| Cofre local por slot | R-09 |
| Import da credencial existente, sem navegador | R-16 |
| Trocar conta por número/e-mail; apelidos | R-48, R-49 |
| CLI com JSON versionado e códigos de saída | R-55, R-57 |

**Critério de pronto** — **[rev.3] corrigido**: `jq -S '.mcpOAuth | keys'` idêntico após 100 trocas em
laço, com uma sessão do Claude Code aberta durante o teste. Nenhum servidor pode desaparecer, e nenhuma
entrada pode ficar sem `refreshToken`.

Compare **chaves, não bytes**: tokens MCP renovam sozinhos (TTL de 1 h nos servidores Cloudflare), então
um teste de `sha256sum` sobre o bloco inteiro reprova execuções saudáveis. Ver anti-padrão 1 do
[R6](06-handoff-e-brief-do-projeto.md).

**[rev.4] Chaves não bastam.** O [R9 §3](09-experimento-da-credencial-sem-refresh-token.md) mediu um
dano que a lista de chaves não detecta: as seis chaves presentes e **os valores zerados** (arquivo de
317 para 174 bytes). O critério passa a ser **chaves idênticas *e* nenhum valor vazio**.

### Fase 1 — Não perder contas · ~1 semana

O problema mais reportado de todo o levantamento: contas paradas apodrecem.

| Entrega | Recursos |
|---|---|
| Renovar ao usar + persistir o token rotacionado | R-18, R-23 |
| **Renovar contas ociosas** | R-19 |
| Quarentena de conta com `invalid_grant` | R-22 |
| Detecção da conta ativa por hash (sem arquivo de estado) | R-15 |

### Fase 2 — Decidir com informação · ~2 semanas

| Entrega | Recursos |
|---|---|
| Ler quota, com política de polling medida | R-39, R-41 |
| Projeção semanal | R-43 |
| Quota por família de modelo | R-42 |
| Escolher conta por folga e por reset-mais-próximo | R-26, R-27 |
| `disable`/`enable` | R-54 |
| Stream NDJSON de eventos | R-56 |
| **Sugerir a troca em vez de executá-la** — o buraco nº 2 do R3 §7 | novo |

> A partir daqui o produto já supera o claude-swap para uso individual. **Se a equipe não for
> adiante, pare aqui.**

### Fase 3 — O serviço de coordenação · ~4 semanas · ⚠️ ponto de virada

Onde o requisito de equipe entra. Sem esta fase, o pool se autodestrói (§1.1).

| Entrega | Recursos |
|---|---|
| **Renovação com dono único** — só o coordenador renova | **F-1** |
| **Lock distribuído** por conta | **F-2** |
| Autenticação na API de gestão | R-83 |
| Credencial no servidor, cliente só com chave curta | R-84 |
| Distribuição cifrada de credencial | R-14, **F-3** |
| Revogar acesso de uma pessoa sem derrubar as outras | **F-4**, R-76 |
| Quem está usando o quê, agora | **F-5** |

**Decisão de desenho a tomar aqui** (§1.2): relay puro ou coordenador de credencial. O relay é mais
simples de acertar e mais caro em latência; o coordenador preserva a busca de ferramentas MCP mas tem
uma janela de inconsistência a cada rotação.

### Fase 4 — Operar em equipe · ~3 semanas

| Entrega | Recursos |
|---|---|
| Quota individual e atribuição de uso por pessoa | R-77, R-79 |
| Limite de custo por pessoa e por modelo | R-78, R-82 |
| Detecção de ban com auto-pause | **R-85** |
| Aviso de sessão concorrente | R-87 |
| Teste de saúde agendado por conta | R-88 |
| Daemon com instância única + `status.json` | R-69 |
| Unit systemd | R-68 |

### Fase 5 — Superfícies · ~3 semanas, paralelizável

Nenhuma bloqueia as outras; cada uma é uma USE flag do ebuild.

| Entrega | Recursos |
|---|---|
| **Servidor MCP com `delegate`** — o recurso mais valioso do levantamento | R-62, R-63, R-64 |
| TUI | R-58 |
| `.claude-profile` commitável — a conta segue a pasta | R-51, R-52 |
| Vínculo diretório → conta | R-50 |
| `env --ide` para VSCode/Cursor | R-66 |
| REST + SSE | R-60, R-61 |

### Fase 6 — Refinos · sem prazo

R-21 (keepalive de janela), R-24 (stickiness — obrigatória se virar proxy), R-35 (circuit breaker),
R-37 (storm control), R-40 (quota passiva dos headers), R-45 (`stream_terminal_state`), R-47 (saúde),
R-73 (`--doctor`), R-93 (descoberta de modelos).

### Resumo

| Fase | Duração | Entrega |
|---|---|---|
| 0 · Fundação | 1 sem | troca local correta e testada |
| 1 · Não perder contas | 1 sem | renovação, inclusive ociosas |
| 2 · Decidir | 2 sem | quota, projeção, sugestão — **já supera o claude-swap** |
| 3 · Coordenação | ~~4 sem~~ **3 sem** | **viabiliza a equipe** |
| 4 · Operar | ~~3 sem~~ **2 sem** | quota por pessoa, detecção de ban |
| 5 · Superfícies | 3 sem | MCP `delegate`, TUI, IDE |
| **Total** | ~~~14 semanas~~ **~12 semanas** | **[rev.4]** após o reescopo para <10 pessoas (§7) |

---

## 5. O que este projeto **não** vai construir

Decidido aqui para não virar discussão a cada fase.

| Não fazer | Por quê |
|---|---|
| **R-90 · rotação de IP de saída / proxy residencial** | O propósito é parecer outra pessoa. Isso não reduz o risco — muda a violação de "compartilhar" para "ocultar" |
| **Falsificar Device ID, fingerprint TLS ou versão de cliente** | Mesmo motivo. Note que o R2 traz o inverso como conclusão: **manter a telemetria ligada** deixa o tráfego menos anômalo, não mais |
| **R-04 · MITM sobre o Claude Desktop** | Superfície grande, benefício pequeno, e o próprio mantenedor do claude-swap recusou embarcar MITM |
| Rotação autônoma 24/7 sem humano | É o único padrão presente em todos os desfechos ruins documentados (R2 §1.5) |
| Revenda, cobrança ou distribuição do pool fora da equipe | Consumer Terms §3.2, explícito |

**O que reduz risco de verdade**, e está no cronograma: uniformizar a versão do cliente entre as
máquinas (**F-6**), detectar ban cedo e pausar (**R-85**), avisar sobre sessões concorrentes (R-87), e
manter a decisão de troca com um humano.

---

## 6. ~~As três decisões abertas~~ · ✅ [rev.4] as três fechadas

| # | Decisão | Resolução · 2026-08-06 |
|---|---|---|
| 1 | **Linguagem** | **Go** — derivado dos 98 recursos em [R10](10-decisao-de-linguagem.md). As vantagens do Go caem nas fases 1–4 (caminho crítico); a do Rust cai na fase 6 |
| 2 | **Relay ou coordenador** | **Coordenador (chaveiro)** — o experimento do [R9](09-experimento-da-credencial-sem-refresh-token.md) removeu a incerteza que tornava o relay provável |
| 3 | **Tamanho da equipe** | **3 hoje, menos de 10** — acima do limiar; a fase 3 continua sendo código, não convenção. Reescopo em §7 |

---

## 7. [rev.4] Reescopo para 3–10 pessoas

O número não muda **o que** precisa existir, muda **de que tamanho**. F-1 e F-2 continuam obrigatórios —
o pool se autodestrói sem eles com duas pessoas ou com duzentas.

O que encolhe:

| Recurso | Como fica com <10 pessoas |
|---|---|
| R-76 · chave por pessoa | continua, mas 10 chaves cabem num arquivo versionado — sem banco de usuários |
| R-77/78/79 · quota, custo e atribuição por pessoa | vira **relatório**, não sistema de cobrança com bloqueio |
| **R-80 · LDAP** | ❌ cortado — identidade para 10 pessoas conhecidas não justifica diretório |
| **R-81 · cartões de resgate** | ❌ cortado — é mecânica de revenda, e revenda já está fora (§5) |
| **R-72 · PostgreSQL multi-pod** | ❌ cortado — SQLite serve; volta se houver mais de um nó |
| R-83 · auth na API de gestão | continua, e fica **mais simples**: token estático por pessoa basta |
| F-4 · revogar uma pessoa | continua obrigatório — é o que faz alguém sair da equipe sem derrubar os demais |

O que **cresce** de importância: **distribuir o binário**. Com N máquinas heterogêneas, compilação
cruzada e binário estático saem de detalhe para requisito — é um dos argumentos que decidiram a
linguagem em [R10 §3](10-decisao-de-linguagem.md).

**Efeito no cronograma:** fase 3 de ~4 para **~3 semanas**, fase 4 de ~3 para **~2**. Total de ~14 para
**~12 semanas**.
