# 7 · Roteiro

> Ordenado por **valor ÷ complexidade**, com cada fase entregando algo utilizável.
> Os códigos `R-nn` e `F-n` remetem ao catálogo de 98 recursos do
> [R7 §2](../briefing/07-catalogo-de-recursos-e-cronograma.md).
> **Total ~11 semanas.** As fases 0–2 valem para qualquer desenho; a bifurcação começa na 3.

| Fase | Duração | Entrega |
|---|---|---|
| [0 · Fundação](#fase-0) | 1 sem | troca local correta e testada |
| [1 · Não perder contas](#fase-1) | 1 sem | renovação, inclusive das ociosas |
| [2 · Decidir](#fase-2) | 2 sem | quota, projeção, sugestão — **já supera o claude-swap** |
| [3 · Coordenação](#fase-3) | 2 sem | **viabiliza a equipe** |
| [4 · Operar](#fase-4) | 2 sem | quota por pessoa, detecção de ban |
| [5 · Superfícies](#fase-5) | 3 sem | MCP `delegate`, TUI, web, Wails, plugin |
| [6 · Refinos](#fase-6) | sem prazo | o que não bloqueia nada |

A fase 3 caiu de 3 para 2 semanas, e o motivo não é otimismo: ao adotar o **coordenador fixo**
([Arquitetura §4.1](02-arquitetura.md)), eleição, lease e transferência de estado saíram do escopo.
**F-2** (lock distribuído) deixou de existir e **F-1** passou a ser satisfeito por construção.

O que entrou no lugar é menor, mas não é de graça: **backup do cofre com restauração ensaiada**
(I-19) e o **procedimento de failover manual**. Foi essa a troca — automação por procedimento.
Entraram também duas entregas que já faltavam antes: **reemissão proativa de crachá** (I-18, porque o
cliente não renova sozinho) e **release assinado** (I-16, obrigatório assim que o binário sai desta
máquina para outras duas).

---

<a id="fase-0"></a>
## Fase 0 — Fundação verificável · ~1 semana

Provar que a troca local é correta **antes** de qualquer coisa distribuída.

| Entrega | Recursos | Invariante |
|---|---|---|
| Teste de invariância do `mcpOAuth` — **escrito primeiro, antes do código** | R-12 | I-1 |
| Merge por chave + escrita atômica (`temp` → `fsync` → `rename`) | R-11, R-12 | I-1, I-5 |
| Os três locks, na ordem do Claude Code | R-10 | I-3 |
| Releitura da credencial viva antes de arquivar | — | I-4 |
| **Recusar escrita se o alvo for symlink ou junction** | — | **I-7** |
| Cofre local por slot, cifrado em repouso | R-09 | **I-9** |
| Arquivar só `oauthAccount` de `.claude.json` | — | I-8 |
| Import da credencial existente, sem navegador | R-16 | — |
| Trocar conta por número, e-mail ou apelido | R-48, R-49 | — |
| CLI com JSON versionado e códigos de saída | R-55, R-57 | — |

**Critério de pronto:**

> 100 trocas em laço, com uma sessão do Claude Code **aberta durante o teste**, e ao final: chaves de
> `mcpOAuth` idênticas, **nenhum valor vazio**, nenhum servidor desaparecido, nenhuma entrada sem
> `refreshToken`.

Compare **chaves e valores, não bytes** — tokens MCP renovam sozinhos e um teste de `sha256sum`
reprovaria execuções saudáveis (I-1).

> A fase 0 **não** foi eliminada pelas portas de autenticação do R15: elas são variáveis de ambiente, e
> o ambiente do extension host é fixado no arranque do editor. Trocar de conta em sessão viva continua
> exigindo escrever no arquivo. [R15 §2.3](../briefing/15-as-tres-portas-medidas.md)

---

<a id="fase-1"></a>
## Fase 1 — Não perder contas · ~1 semana

O problema mais reportado de todo o levantamento: contas paradas apodrecem.

| Entrega | Recursos | Invariante |
|---|---|---|
| Renovar ao usar + persistir o token rotacionado | R-18, R-23 | I-12 |
| **Renovar contas ociosas** | R-19 | I-12 |
| Compare-and-swap sob a trava + fila de persistência | R-20 | **I-11** |
| Quarentena de conta com `invalid_grant` | R-22 | — |
| Detecção da conta ativa por hash de conteúdo, sem arquivo de estado | R-15 | — |
| **`kyomei-hook` mínimo + alarme de `logout`** (`SessionEnd`, matcher `logout`) | — | **I-6** |

O alarme de `logout` entra aqui, e não junto com os outros hooks da fase 5, porque `logout` revoga a
**família inteira** de tokens (I-6): é o dano mais barato de detectar e o mais caro de sofrer. O binário
é minúsculo — [1,5 s compartilhados](06-interfaces.md) entre todos os hooks de `SessionEnd`.

**Critério de pronto:** uma conta deixada parada por 7 dias continua viva. E 20 renovações concorrentes
disparadas de propósito produzem **uma** rotação, com as outras 19 saindo por um dos dois ramos e
**dizendo qual**: `renew-skipped-cas` ou `renew-skipped-cooldown`. Pelo menos uma tem que ser
`-cas`, senão o compare-and-swap nunca foi exercitado e o teste está verde por acidente
([Tecnologia §7](03-tecnologia.md)).

---

<a id="fase-2"></a>
## Fase 2 — Decidir com informação · ~2 semanas

| Entrega | Recursos | Invariante |
|---|---|---|
| Ler quota com política de polling medida (AIMD, jitter) | R-39, R-41 | **I-15** |
| Projeção semanal (`expectedPct`, `aheadOfPace`, `projectedExhaustionAt`) | R-43 | — |
| Quota por família de modelo | R-42 | — |
| Escolher conta por folga e por reset-mais-próximo | R-26, R-27 | — |
| `disable` / `enable` | R-54 | — |
| Stream NDJSON de eventos | R-56 | — |
| **`suggest` — sugerir a troca em vez de executá-la** | novo | — |
| Unit systemd `--user` | R-68 | — |

> **A partir daqui o produto já supera o claude-swap para uso individual.
> Se a equipe não for adiante, pare aqui** — e o projeto terá valido.

⚠️ Ao instalar a unit systemd, três detalhes que já mataram a rotação por 36 h sem ninguém notar:
`SuccessExitStatus=0 2` — **sem o `3`**, que é "bloqueado" e deve ficar vermelho
([Interfaces §1.1](06-interfaces.md)) · `OnCalendar=` (não `OnBootSec=`, que num manager `--user`
ancora no boot do sistema e nunca dispara) · `loginctl enable-linger` se a operação for 24/7.
([R6 §4.5](../briefing/06-handoff-e-brief-do-projeto.md))

---

<a id="fase-3"></a>
## Fase 3 — O serviço de coordenação · ~2 semanas · ⚠️ ponto de virada

Onde o requisito de equipe entra. Sem esta fase, o pool se autodestrói.

| Entrega | Recursos | Invariante |
|---|---|---|
| Malha Tailscale entre nós — ⚠️ **medir primeiro**, nada foi sondado | — | — |
| **Coordenador designado**: época, fencing no cliente, guarda de arranque | F-1 | **I-10** |
| **Backup cifrado do cofre + restauração ensaiada** | — | **I-19** |
| **Procedimento de failover manual**, escrito e ensaiado uma vez | — | I-19 |
| Emissão de crachá: `refreshToken` **omitido** | F-3 | **I-2** |
| **Reemissão proativa antes do vencimento** — o cliente não tem timer | — | **I-18** |
| Convite por pessoa, distinto do crachá | R-76, R-84 | — |
| **Revogar uma pessoa sem derrubar as demais** | **F-4** | — |
| Autenticação na API de gestão (token estático por pessoa basta) | R-83 | — |
| Distribuição cifrada de credencial | R-14 | I-9 |
| Quem está usando o quê, agora — lendo `~/.claude/sessions/` | **F-5** | I-17 |
| **Release assinado** — manifesto SHA-256 + `cosign`/`minisign`, verificação **falha fechada** | — | **I-16** |
| Escotilha `setup-token`, com aviso explícito sobre F-4 | — | — |

**Fora do escopo, por decisão:** eleição, lease e transferência de estado entre nós. **F-2** (lock
distribuído) foi cancelado — não há o que travar entre máquinas quando só uma escreve.

O **release assinado** aparece nesta fase, e não antes, por um motivo simples: é aqui que o binário
deixa de rodar só na máquina que o compilou e passa a ser instalado em outras duas. Antes disso não há
o que verificar; a partir daqui, distribuir binário não assinado é distribuir superfície de ataque.

**Critério de pronto:** três máquinas, uma semana, **zero `invalid_grant`**. E mais quatro provas
pontuais:

1. **Failover manual ensaiado de ponta a ponta**, cronometrado: restaurar o backup numa máquina limpa,
   subir o `kyomeid` lá e emitir crachá válido — **dentro de 8 h**, com folga (I-19). Ensaio
   registrado com data.
2. **O zumbi é barrado.** Subir o coordenador antigo depois do failover: os clientes recusam a época
   velha, e ele próprio se recusa a renovar e sai com código 3 (I-10).
3. Uma sessão aberta atravessa o vencimento do crachá **sem nenhum 401** — a reemissão chegou antes
   (I-18).
4. Um binário com assinatura adulterada ou ausente é **recusado** na instalação (I-16).

> A prova 1 é a que substitui o failover automático que a arquitetura abriu mão de ter. **Não vale
> "está documentado"** — vale ter executado, com a data à vista no `kyomei doctor`.

---

<a id="fase-4"></a>
## Fase 4 — Operar em equipe · ~2 semanas

| Entrega | Recursos | Invariante |
|---|---|---|
| **Detecção de ban com auto-pause** — matchers do `StopFailure` | R-85 | — |
| Aviso de sessão concorrente | R-87 | — |
| Quota e atribuição de uso por pessoa — **relatório**, não cobrança | R-77, R-79 | I-17 |
| Limite de custo por pessoa e por modelo | R-78, R-82 | — |
| Teste de saúde agendado por conta | R-88 | — |
| Daemon com lock de instância única + `status.json` atômico, **health 200 com pool vazio** | R-69 | **I-13** |
| Uniformidade de versão: distribuir e **verificar** o managed settings | F-6 | — |

⚠️ Na detecção de ban: **403 é indeterminado, só 401 é conclusivo**
([R13 §3.7](../briefing/13-achados-da-comunidade.md)). Pausar por 403 sozinho produz falso positivo.

⚠️ **Sobre o F-6, um achado incidental que muda o desenho:** o
[R11 §6](../briefing/11-sessao-longa-e-a-margem-de-renovacao.md) registrou conexões a
`downloads.claude.ai:443` em **todas** as execuções, apesar de `DISABLE_AUTOUPDATER=1` **e**
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` estarem ligadas. As duas variáveis não entregam o que
prometem. Logo, uniformizar versão por variável de ambiente **não funciona** — por isso a entrega diz
*distribuir e **verificar***: o `requiredMinimumVersion`/`requiredMaximumVersion` do managed settings é
o mecanismo, e a verificação existe porque o mecanismo não é confiável sozinho.

---

<a id="fase-5"></a>
## Fase 5 — Superfícies · ~3 semanas, paralelizável

Nenhuma bloqueia as outras; cada uma é uma USE flag do ebuild.

| Entrega | Recursos |
|---|---|
| **Servidor MCP com `delegate`** — o recurso mais valioso do levantamento | R-62, R-63, R-64 |
| **Plugin do Claude Code** empacotando hooks + MCP + comandos + skills — inclui o `kyomei-hook` já feito na [fase 1](#fase-1) | novo |
| TUI | R-58 |
| Web local servida pelo daemon | R-59 |
| REST + SSE | R-60, R-61 |
| `.claude-profile` commitável; vínculo diretório → conta | R-50, R-51, R-52 |
| `env --ide vscode\|cursor` | R-66 |
| **Wails** — o instalável de desktop | R-67 |
| Entrega por `ANTHROPIC_AUTH_TOKEN` para CLI/CI | novo, do R15 |

**Ordem obrigatória:** CLI (já feita) → TUI → Web → Wails.

---

<a id="fase-6"></a>
## Fase 6 — Refinos · sem prazo

R-21 (keepalive que abre nova janela de 5 h no reset) · R-24 (stickiness — **é onde o [I-14](05-invariantes.md)
vive**: só passa a existir, e aí vira obrigatório, se algum dia houver caminho de requisição) ·
R-35 (circuit breaker) · R-37 (storm control) · R-40 (quota
passiva, com a requisição mínima de ~10 tokens) · R-45 (`stream_terminal_state`) · R-47 (pontuação de
saúde) · R-73 (`--doctor` completo) · R-93 (descoberta de modelos ao vivo).

---

## Cortado, e por quê

| Recurso | Motivo |
|---|---|
| R-80 · LDAP | identidade para 10 pessoas conhecidas não justifica diretório |
| R-81 · cartões de resgate | mecânica de revenda, e revenda está fora ([Produto §5](01-produto.md)) |
| R-72 · PostgreSQL multi-pod | SQLite serve; volta se houver mais de um nó de coordenação |
| R-74 · auto-update próprio com SHA-256 | a plataforma já faz. Sobra distribuir e verificar a política |
| R-04 · MITM sobre o Claude Desktop | superfície grande, benefício pequeno |
| R-90 · rotação de IP de saída | ver [Produto §5](01-produto.md) |

## Os 40 não alocados

O [R12](../briefing/12-fichas-tecnicas-e-catalogo.md) lista **40 dos 98 recursos sem fase**. Não são
esquecimento: a maioria é do grupo K (amplitude — outros provedores, outros CLIs, tradução de
protocolo) e não serve ao problema deste projeto. **Triá-los é tarefa da fase 6**, não antes.
