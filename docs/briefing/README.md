# Índice dos relatórios — o briefing

> **Isto é a investigação, não a direção.** O que decidimos construir está em
> [`../overview/`](../overview/README.md), destilado destes relatórios. Quando os dois divergirem,
> **este é o fato** e o overview tem um erro a corrigir.
>
> **[rev.7]** Em 07/08 esta pasta virou `docs/briefing/`, e `research/` e `scripts/` vieram junto —
> por isso os links para eles são relativos a este diretório, não mais a `../`.

Investigação sobre usar várias contas Claude Code sem parar para logar, e o brief do projeto próprio
que saiu dela. Tudo produzido em **2026-08-04**, em duas sessões.

## Por onde começar

**Chegando agora?** Leia [06](06-handoff-e-brief-do-projeto.md) → [08](08-anatomia-da-credencial-e-arquiteturas.md) → [07](07-catalogo-de-recursos-e-cronograma.md).
São, nessa ordem: o resumo e as regras operacionais, como a credencial funciona, e o que construir.

**Vai escrever código?** ~~Comece pela seção 6 do [08](08-anatomia-da-credencial-e-arquiteturas.md) — é o
experimento de duas horas que pode derrubar a arquitetura antes de você investir semanas nela.~~
~~**[rev.4]** O experimento foi feito e passou — leia o [09](09-experimento-da-credencial-sem-refresh-token.md)
(a arquitetura sobrevive, e há uma regra contraintuitiva sobre `refreshToken`) e o
[10](10-decisao-de-linguagem.md) (a linguagem é Go). Depois, a fase 0 do
[07 §4](07-catalogo-de-recursos-e-cronograma.md).~~

~~**[rev.6] Vai escrever código? Não comece ainda.** Leia [14](14-superficies-nativas-do-claude-code.md)
primeiro — **três das nossas lacunas já são recursos nativos**, e há duas portas de autenticação que
podem eliminar metade da fase 0. Depois **rode os testes A, B e C** (§9 de lá, ~1 h 40 min). Só então o
[07 §4](07-catalogo-de-recursos-e-cronograma.md), com o escopo já reduzido.~~

**[rev.7] Vai escrever código? Agora pode.** Os testes A, B e C foram executados em 07/08 —
[R15](15-as-tres-portas-medidas.md). O escopo **não** encolheu: as duas portas de autenticação não
servem ao editor, então a fase 0 continua inteira. O que mudou é que o **chaveiro está medido** e a
fase 3 tem uma justificativa precisa. Leia [15 §1](15-as-tres-portas-medidas.md) e vá para a
[fase 0 do 07 §4](07-catalogo-de-recursos-e-cronograma.md).

**Vai desenhar o servidor?** Leia [13 §3](13-achados-da-comunidade.md) inteira antes — em especial a
**§3.3** (o clauth perdeu três contas e como resolveu) e a **§3.5** (a objeção do caam #66 a um
coordenador central).

**Vai decidir se o projeto deve existir?** [13 §1](13-achados-da-comunidade.md) — 19 casos de banimento,
com a topologia de cada um.

## Os relatórios

| # | Documento | O que responde |
|---|---|---|
| 1 | [Comparativo inicial](01-comparativo-inicial.md) | Que ferramentas existem? |
| 2 | [Dossiê aprofundado](02-dossie-aprofundado.md) | Issues, PRs, risco de banimento, ecossistema VSCode. **A seção 1 é a análise de risco.** |
| 3 | [Matriz de recursos](03-matriz-de-recursos.md) | 10 projetos × 22 dimensões, e o que cada um tem de único |
| 4 | [Viabilidade no VSCode](04-viabilidade-vscode.md) | A troca pega em sessão viva? (sim) · o incidente e suas correções |
| 5 | [Testes empíricos](05-testes-empiricos.md) | 10 testes com execução real: latências, `mcpOAuth`, busca de ferramentas |
| 6 | [Handoff e brief](06-handoff-e-brief-do-projeto.md) | Decisões, os 10 anti-padrões, estado da máquina |
| 7 | [Catálogo e cronograma](07-catalogo-de-recursos-e-cronograma.md) | 98 recursos catalogados e o plano em 6 fases |
| 8 | [Anatomia e arquiteturas](08-anatomia-da-credencial-e-arquiteturas.md) | Como a credencial funciona · porteiro vs chaveiro |
| 9 | [Experimento da credencial sem refresh token](09-experimento-da-credencial-sem-refresh-token.md) | O chaveiro é viável? (sim) · e a regra contraintuitiva que saiu dele |
| 10 | [Decisão de linguagem](10-decisao-de-linguagem.md) | Go ou Rust, derivado dos 98 recursos |
| 11 | [Sessão longa e a margem](11-sessao-longa-e-a-margem-de-renovacao.md) | Não há timer de fundo · a margem são **5 minutos** |
| 12 | [Fichas técnicas e catálogo](12-fichas-tecnicas-e-catalogo.md) | **Consulta.** Ficha dos 13 projetos + os 98 recursos com a fase de cada um · e os **40 não alocados** |
| 13 | [Achados da comunidade](13-achados-da-comunidade.md) | **Consulta, o maior.** Issues, PRs e código dos 13 projetos: 19 casos de banimento · fingerprint medido · o padrão correto de coalescência · locks · Windows · armadilhas |
| 14 | [Superfícies nativas do Claude Code](14-superficies-nativas-do-claude-code.md) | **Consulta.** 31 hooks · precedência de autenticação · `setup-token` e `apiKeyHelper` · onde mora a credencial por plataforma · managed settings |
| 15 | [As três portas, medidas](15-as-tres-portas-medidas.md) | Testes A, B e C executados · por que `apiKeyHelper` falha e `ANTHROPIC_AUTH_TOKEN` passa · **o chaveiro é viável** · e o F-4 que mata o `setup-token` como caminho principal |

## Decisões em vigor

| Decisão | Onde |
|---|---|
| Núcleo de troca de credencial, **não** proxy — para uso individual | [6 §3.1](06-handoff-e-brief-do-projeto.md) |
| Uso em equipe **força** uma arquitetura central | [7 §1](07-catalogo-de-recursos-e-cronograma.md) |
| Entre as duas centrais, o **chaveiro** — agora com experimento a favor | [8 §8](08-anatomia-da-credencial-e-arquiteturas.md), [9](09-experimento-da-credencial-sem-refresh-token.md) |
| **Linguagem: Go** | [10 §6](10-decisao-de-linguagem.md) |
| **Omitir `refreshToken`; nunca escrever valor de fachada** | [9 §3](09-experimento-da-credencial-sem-refresh-token.md) |
| **Entregar crachá com mais de 5 min de vida** — abaixo disso o cliente tenta renovar sozinho | [11 §3](11-sessao-longa-e-a-margem-de-renovacao.md) |
| Nunca `claude auth logout` com contas gerenciadas | [6 §3.3](06-handoff-e-brief-do-projeto.md), anti-padrão 2 |
| O invariante é a **lista de chaves** de `mcpOAuth`, não o hash — **e valores não vazios** | [6 §3.3](06-handoff-e-brief-do-projeto.md) anti-padrão 1, [9 §3](09-experimento-da-credencial-sem-refresh-token.md) |
| **Chaveiro medido**: uma credencial serve duas origens simultâneas | [15 §4](15-as-tres-portas-medidas.md) |
| **Crachá de assinatura como caminho principal; `setup-token` só como escotilha** — porque F-4 (revogar uma pessoa) é impossível com token de um ano | [15 §3.4](15-as-tres-portas-medidas.md) |
| **Entrega por variável de ambiente serve CLI/CI, não o editor** — a fase 0 sobrevive inteira | [15 §2.3](15-as-tres-portas-medidas.md) |
| **Eleição de líder: lease + época com fencing**, não quórum | [15 §3.4](15-as-tres-portas-medidas.md) |

## Onde paramos — fim da sessão 2 (2026-08-05)

### O requisito mudou no meio do caminho

A investigação inteira (relatórios 1 a 6) partiu de **uma pessoa, várias contas**. Na sessão 2 o
requisito passou a ser **várias pessoas compartilhando as mesmas contas**, cada uma no seu computador.

Isso invalidou a decisão central do [6 §3.1](06-handoff-e-brief-do-projeto.md) — "sem proxy" — por um
motivo técnico, não jurídico: o refresh token é de uso único, então duas cópias em máquinas diferentes
se destroem em dias ([7 §1](07-catalogo-de-recursos-e-cronograma.md)). O risco de ToS desse modelo está
registrado em [7 §1.3](07-catalogo-de-recursos-e-cronograma.md); a escolha foi tomada com ele à vista.

### O que foi construído

| Item | Estado |
|---|---|
| Rotação automática (`cswap-auto.timer`) | ✅ **validada em produção** — ver abaixo |
| Apelidos das contas | ✅ corrigidos (slot 1 = `proton`, slot 2 = `gmail`) |
| Material do scratchpad | ✅ 1,3 MB resgatados em `research/` |
| Relatórios 7 e 8, e este índice | ✅ escritos |
| Correções [rev.2] e [rev.3] nos relatórios 5 e 6 | ✅ aplicadas |
| **Código do projeto** | ⬜ **zero linhas** |

### A rotação automática funcionou sozinha

```json
{"event":"switch","ts":"2026-08-05T01:32:28Z","trigger":"proactive",
 "from":{"number":1,"email":"account-a@example.invalid"},
 "to":{"number":2,"email":"account-b@example.invalid"},"dryRun":false}
```

O poll imediatamente anterior mostrava a conta 1 em **90,0%** do limite semanal — exatamente o limiar.
Em 164 execuções houve 1 troca e 163 "nada a fazer". O mecanismo está aferido.

Note que **não há cron nesta máquina**: isso roda como systemd user timer
([6 §4.5](06-handoff-e-brief-do-projeto.md)).

### Estado da máquina

| | |
|---|---|
| Conta ativa | `account-b@example.invalid` (slot 2, alias `gmail`) |
| Slot 1 (`proton`) | 91% do semanal — reset em **06/08 04:59** |
| Slot 2 (`gmail`) | 8% do semanal — reset em 09/08 10:59 |
| Servidores MCP | 7, presentes |
| Backup pré-incidente | `~/.claude/.credentials.json.bak-2026-08-04` — **não apague** |

### ~~O primeiro passo da próxima sessão~~ · ✅ feito em 06/08

**O experimento de duas horas do [8 §6](08-anatomia-da-credencial-e-arquiteturas.md).** Ele responde se
o Claude Code aceita uma credencial com access token e **sem** refresh token.
→ **Resultado: sim.** [R9](09-experimento-da-credencial-sem-refresh-token.md), em ~1 h.

É a pergunta que decide entre as duas arquiteturas, e a resposta custa uma tarde. Descobri-la agora vale
mais do que qualquer código escrito antes dela.

## Onde paramos — fim da sessão 3 (2026-08-06)

| Item | Estado |
|---|---|
| Experimento do 8 §6 | ✅ **feito e passou** — [R9](09-experimento-da-credencial-sem-refresh-token.md) |
| Decisão de linguagem | ✅ **Go** — [R10](10-decisao-de-linguagem.md) |
| Tamanho da equipe | ✅ **3 hoje, <10** — reescopo em [7 §7](07-catalogo-de-recursos-e-cronograma.md), total caiu para ~12 semanas |
| Timer de rotação | ✅ **consertado** — estava parado há 36 h; ver abaixo |
| Concessões OAuth | ⚠️ **sem UI de revogação** — caducam sozinhas ~03/09 |
| **Código do projeto** | ⬜ **zero linhas** — mas as três decisões que o travavam caíram |

### O timer estava morto e ninguém sabia

A rotação validada na sessão 2 **parou em 05/08 10:51** e ficou 36 h sem medir nada. Três defeitos na
unit, todos corrigidos:

| Defeito | Efeito |
|---|---|
| `OnBootSec=` num manager `--user` | âncora no boot do sistema; o manager reinicia no login, o timer vira `elapsed` com `Trigger: n/a` e nunca mais dispara |
| `Persistent=true` com timer monotônico | **inerte** — `systemd.timer(5)` diz que só vale com `OnCalendar=` |
| `Linger=no` | tudo morre no logout, justamente quando R-19 (renovar conta ociosa) importa |

O terceiro foi resolvido em 06/08 com `loginctl enable-linger otaku` — sem root e sem senha, porque o
polkit desta máquina concede `set-self-linger` com `allow_active=yes`. A rotação agora sobrevive ao
logout e sobe no boot.

Corrigido para `OnCalendar=*:0/5`, o que também faz `Persistent=` passar a valer — a execução de
recuperação disparou sozinha e mediu: conta 1 **resetou** (91% → 4%), conta 2 em 62%.

**Linger habilitado** em 06/08 — a rotação agora roda 24/7.

## Onde paramos — fim da sessão 4 (2026-08-07)

Sessão de **debate de escopo**, sem código. Seis agentes de pesquisa varreram os 13 projetos; a
documentação oficial do Claude Code foi levantada em paralelo.

| Item | Estado |
|---|---|
| Nome do projeto | ✅ **kyōmei** — identificador técnico `kyomei` (module paths do Go são ASCII) |
| Alvo de plataforma | ✅ **Windows 11 nativo** (VSCode e PowerShell), **não** WSL2 |
| Levantamento de campo | ✅ [R13](13-achados-da-comunidade.md) — 6 agentes, ~900 mil tokens de pesquisa |
| Superfícies nativas | ✅ [R14](14-superficies-nativas-do-claude-code.md) |
| Correções aos relatórios | ✅ **oito**, marcadas `[rev.6]` — índice em [R13 §10](13-achados-da-comunidade.md) |
| **Código do projeto** | ⬜ **zero linhas** |

### As cinco coisas que esta sessão mudou

1. **O risco de enforcement deixou de ser "não medido".** 19 casos no CRS, e o eixo que separa quem caiu
   de quem sobreviveu **não é infraestrutura nem fingerprint** — é **quantas pessoas por conta**. O caso
   #1147 tinha as quatro defesas ligadas, conta própria, banda larga residencial, **< US$ 10 de
   consumo**, e caiu no dia em que a segunda pessoa entrou. **Recuperação documentada: uma apelação,
   negada.** [R13 §1](13-achados-da-comunidade.md)
2. **Três lacunas nossas viraram recursos nativos** — detecção de erro (`StopFailure`), uniformidade de
   versão (managed settings), e quem-está-usando-o-quê (`~/.claude/sessions/`).
   [R14 §9](14-superficies-nativas-do-claude-code.md)
3. **Existem duas portas de autenticação que nenhum dos 13 projetos usa**, e uma delas — o token de
   **um ano** do `claude setup-token` — **já é usada em produção pelo clauth**, exatamente para resolver
   o problema de dois escritores sobre uma cadeia de uso único. Se valer aqui, **F-1 e F-2 deixam de ser
   obrigatórios**. [R14 §2](14-superficies-nativas-do-claude-code.md), [R13 §3.3](13-achados-da-comunidade.md)
4. **`singleflight` não resolve R-20** — o argumento nº 1 que decidiu a linguagem estava incompleto. O
   padrão correto exige **compare-and-swap sob a trava**, e quatro projetos convergiram para ele. A
   decisão por Go não se inverte. [R13 §4](13-achados-da-comunidade.md), [R10 §3 rev.6](10-decisao-de-linguagem.md)
5. **Windows nativo é viável e mapeado** — credencial é arquivo no mesmo formato, `CLAUDE_CONFIG_DIR`
   funciona, e há **13 armadilhas específicas** já catalogadas. [R13 §6](13-achados-da-comunidade.md)

### Decisões de desenho tomadas nesta sessão

| Decisão | Motivo |
|---|---|
| **Escrever em `~/.claude/.credentials.json` no caminho padrão**, sem `CLAUDE_CONFIG_DIR` | a issue #30538 do Claude Code é real e confirmada em Windows 11: a extensão do VSCode **lê a variável**, mas o extension host não a recebe — session picker, MCP, plugins e history leem `~/.claude` |
| **Descentralização: coordenador designado + mesh, não Raft** | consenso mal resolvido sobre refresh token de uso único **mata a conta permanentemente**; com 3 nós o quorum dá *menos* disponibilidade; e o problema dura no máximo 5–8 h. Época monotônica no estado desde o dia 1, para que a promoção manual seja um acréscimo |
| **Auditoria propaga metadados, nunca conteúdo** | preserva a razão nº 1 de ter escolhido o chaveiro; o antimodelo é o ccflare, com histórico completo de prompts em SQLite sem autenticação |
| **UI: TUI → web local servida pelo daemon → Wails** | Tauri implicaria backend em Rust; a web local não tem toolchain de desktop e funciona igual nos três sistemas |
| **Mesh: Tailscale, não Headscale** | Headscale **exige um servidor com IP público** — não elimina a nuvem, só troca quem a opera |

### ⚠️ O primeiro passo da próxima sessão

**Rodar os testes A, B e C — ~1 h 40 min no total, e podem cortar semanas de escopo.** A tabela completa
dos oito testes está em [R14 §9](14-superficies-nativas-do-claude-code.md).

| # | Teste | O que decide |
|---|---|---|
| **A** | `apiKeyHelper` aceita access token de assinatura? | **elimina R-10, R-11, R-12** e a margem de 5 min |
| **B** | `claude setup-token` — token de 1 ano funciona? Escopos? Billing vem da assinatura? | **elimina F-1 e F-2** |
| **C** | O mesmo token serve **duas origens simultâneas**? | **se o chaveiro é viável** — continua sendo o fundamental |

O aparato do teste C está desenhado (dois `CLAUDE_CONFIG_DIR` com `machineID` distintos, ordem
C0→C1→C2→C3, `refreshToken` omitido) e nunca foi executado.

### A pergunta que o dono das assinaturas precisa responder antes do código

Os dados do [R13 §1](13-achados-da-comunidade.md) apontam que **a configuração de menor risco para três
pessoas é três assinaturas, uma por pessoa** — e o conselho de quem se queimou é literalmente *"compre
x5 para uma pessoa em vez de x20 para várias"*. Nesse mundo o kyōmei continua tendo valor: vira a
ferramenta que cada pessoa usa para rotacionar entre as **próprias** contas — o caso individual do
[R6](06-handoff-e-brief-do-projeto.md), **sem F-1, F-2 nem F-4**, com risco baixo.

A decisão é do dono das assinaturas, como o [R7 §1.3](07-catalogo-de-recursos-e-cronograma.md) já
registrava. O que mudou é que agora há dado.

## Onde paramos — fim da sessão 5 (2026-08-07)

Primeira sessão com **execução, não levantamento**: os três testes bloqueadores foram rodados em ~1 h.

| Item | Estado |
|---|---|
| Testes A, B e C | ✅ **executados** — [R15](15-as-tres-portas-medidas.md) |
| Aparato | ✅ [`scripts/auth-doors-probe/`](scripts/auth-doors-probe/), `shellcheck` limpo |
| Chaveiro | ✅ **viável, medido** — 22 disparos, 2 origens, 0 falhas |
| Ordem das superfícies | ✅ CLI → TUI → Web → Wails, confirmada; Wails no fim |
| Eleição de líder | ✅ **lease + época com fencing** (não quórum) |
| Credencial da máquina | ✅ intacta — invariante verificado 3× |
| **Código do projeto** | ⬜ **zero linhas** — mas nenhuma decisão trava mais |

### As três coisas que esta sessão mudou

1. **A fase 0 não encolheu, e agora sabemos por quê.** `apiKeyHelper` **não** aceita crachá de
   assinatura — o `X-Api-Key` que ele adiciona faz o servidor julgar o token como chave de API. As
   portas que mandam só `Bearer` aceitam o mesmo token sem alteração, mas são variáveis de ambiente, e
   o ambiente do extension host do VSCode é fixado no arranque. Trocar de conta em sessão viva
   continua exigindo escrever no arquivo. [R15 §2](15-as-tres-portas-medidas.md)
2. **O `setup-token` funciona — e é por isso que não deve ser o caminho principal.** Ele elimina F-1 e
   F-2, como o R14 previa. Mas um token de **um ano sem UI de revogação** torna **F-4 impossível**:
   quem sai da equipe leva o acesso junto. O trade-off estava escondido.
   [R15 §3.4](15-as-tres-portas-medidas.md)
3. **O chaveiro deixou de ser aposta.** Duas origens com `machineID` distintos, sobreposição temporal
   medida de 3,2 s e 5,2 s, 22 disparos sem uma falha. [R15 §4](15-as-tres-portas-medidas.md)

### ⚠️ O primeiro passo da próxima sessão

**Escrever a fase 0** — [07 §4](07-catalogo-de-recursos-e-cronograma.md), com o teste de invariância do
`mcpOAuth` como primeiro caso. Não há mais teste bloqueando.

## Em aberto

0. ⚠️ **O token de um ano vazou para o transcript desta sessão** ([15 §7.1](15-as-tres-portas-medidas.md)).
   Concessão criada em 07/08 na conta `proton`, válida até ~08/2027, **sem UI de revogação**.
   A única mitigação é *"Log out of all devices"*, que exige `/login` nas duas contas.
   **Decisão pendente do dono das assinaturas.**
1. **Revogar as 3 concessões OAuth extras** ([6 §5](06-handoff-e-brief-do-projeto.md), item 6).
   Verificado em 06/08 no navegador: `claude.ai/settings/account` lista 10 sessões, **todas de navegador
   ou Claude Desktop** — não há UI de revogação por concessão. A única ação global é *"Log out of all
   devices"*, que derrubaria a credencial que funciona. **Caducam sozinhas por volta de 2026-09-03**,
   pelos ~30 dias de `refreshTokenExpiresAt` medidos no [R8 §2](08-anatomia-da-credencial-e-arquiteturas.md).
2. ~~**Sessão longa**~~ ✅ **feito em 07/08** — [R11](11-sessao-longa-e-a-margem-de-renovacao.md). Não
   existe timer de fundo; a margem são 5 minutos.
3. **`downloads.claude.ai` ignora as duas variáveis** que deveriam desligar tráfego não essencial
   ([R11 §6](11-sessao-longa-e-a-margem-de-renovacao.md)) — relevante para o F-6.

## Fora de `docs/`

| Caminho | Conteúdo |
|---|---|
| [`scripts/watch-claude-account.sh`](scripts/watch-claude-account.sh) | Observador de credencial, sem imprimir segredos |
| [`scripts/tool-search-test/`](scripts/tool-search-test/) | Reproduz o Teste 10 — **congelado**, o captor dele sempre responde 400 |
| [`scripts/credential-probe/`](scripts/credential-probe/) | Aparato do [R9](09-experimento-da-credencial-sem-refresh-token.md) — 10 cenários, evidência bruta em `summary.2026-08-06.ndjson` |
| [`research/`](research/) | Material bruto resgatado do scratchpad — ver o README de lá |

## Convenção

Correções feitas depois da redação original vêm marcadas com **[rev.2]** (revisão do brief) e
**[rev.3]** (após o Teste 10). O texto original é preservado, riscado quando errado — para que a
correção continue legível como correção.
