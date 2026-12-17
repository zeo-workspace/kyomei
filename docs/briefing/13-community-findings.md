# Relatório 13 — Achados da comunidade: issues, PRs e código dos 13 projetos

> **Data:** 2026-08-07 · Levantamento por **seis agentes de pesquisa** em paralelo, com `gh` CLI
> autenticado e clone raso de cada repositório. Cada afirmação carrega número de issue/PR, caminho de
> arquivo ou constante — para que nada precise ser repesquisado.
>
> **Escopo:** o que a comunidade reporta e o que o código faz, **além** do que os relatórios 1–3 e 5 já
> registravam. Complementa o [R12](12-fichas-tecnicas-e-catalogo.md), que é a ficha de cada projeto.
>
> **Organização por tema, não por projeto** — os problemas atravessam projetos, e é assim que eles
> chegam para quem constrói.

---

## Índice

| § | Tema |
|---|---|
| 1 | [Enforcement: 19 casos, e o que separa quem caiu de quem não caiu](#1) |
| 2 | [Fingerprint: o que a Anthropic observa, medido](#2) |
| 3 | [O ciclo de vida do token: como as contas morrem](#3) |
| 4 | [Coalescência de renovação: quatro implementações, um padrão](#4) |
| 5 | [A credencial em disco: locks, escrita, merge](#5) |
| 6 | [Windows](#6) |
| 7 | [Autenticação e distribuição](#7) |
| 8 | [Padrões de código reutilizáveis](#8) |
| 9 | [Armadilhas operacionais](#9) |
| 10 | [Correções aos relatórios anteriores](#10) |

---

<a id="1"></a>
## 1. Enforcement: 19 casos, e o que separa quem caiu de quem não caiu

Fonte: `Wei-Shaw/claude-relay-service` (CRS), o único repositório do levantamento com banimentos
confirmados. Todos os relatos são **auto-declarados por usuários**; nenhum tem confirmação da Anthropic.
Provam associação temporal, não causa.

### 1.1 A tabela dos casos

| Issue | Data | Contas caídas | Tempo até cair | Topologia declarada | Pessoas | Recuperação |
|---|---|---|---|---|---|---|
| **#587** (`viktorcao`) | 2025-10-17 | 2 Max 20x, em sequência | — | — | — | Reembolso automático só via Stripe/web; App Store/Google Play exige pedido manual e a Apple nega reincidência |
| **#587** (`fenbie`) | 2025-10-20 e 2025-11-16 | múltiplas, ao longo de semanas | "poucos dias", depois "Max cai no dia seguinte" | (a) VPS com IP estático → banido · (b) vários IPs residenciais US → **também banido** | "multi-pessoa, alta frequência" | nenhuma |
| **#587** (`CaesarC`, `wangxiaobo775`) | 2025-10/11 | +1 cada | — | — | — | — |
| **#1048** (`liliie`) | 2026-03-03 | **5 contas na mesma noite** | 4 contas com 3 dias de uso, 1 com 1 dia | — | — | nenhuma |
| **#1048** (`WooHao`) | 2026-03-18 | 3 em sequência | — | excluiu "IP rotativo / login estrangeiro" como causa | multi-pessoa | nenhuma |
| **#1048** (`Yifan-D`) | 2026-04-03 | 1 | **poucas horas** | seguiu o tutorial "estável" (Cloudflare + Vultr) | — | conta comprada no Taobao |
| **#1048** (`zen010101`, `GreatAuk`) | 2026-03-03/04 | +1 cada | — | — | — | — |
| **#1147** (`taoso`) | 2026-04-12 | 1 | **1 dia**, logo após a 2ª pessoa | registro por pessoa real no exterior, banda larga residencial, **as 4 mitigações do CRS ligadas** | **2** | nenhuma. Consumo **< US$ 10** |
| **#1147** (`xyz-zz`) | 2026-04-16 | 2 | 5 dias sem pagar OK; caiu ao ativar 5x e rodar código | banda larga residencial | — | — |
| **#1115** (`butler-85`) | 2026-04-03 | 1+ | **1 dia** | IP residencial US "limpo" comprado no Xianyu + navegador anti-fingerprint | — | **apelou, negado sem justificativa**. > US$ 200/dia |
| **#1115** (`xxvcxxvc`) | 2026-03-27 | 1 | "usei um dia e caiu" | AWS Lightsail | — | — |
| **#1115** (`sgyy`) | 2026-03-27 | **0** | — | AWS Lightsail | — | **contradiz o anterior, mesmo provedor, 24 h de diferença** |
| **#1108** | 2026-03-21 | 1 | **estável > 6 meses**, caiu de repente | — | "só escrevo código" (`AndrewC776`) | `zlove2017`: "caiu logo depois que o Claude atualizou de versão" |
| **#927** | 2026-01-27 | 2+ (`lucasofxxf` confirma 2) | **segundos** | registrar → conversar 20 min → autorizar OAuth + fazer upgrade → **banido no ato do pagamento** | 1 | nenhuma |
| **#917** | 2026-01-22 | 1 | 1 dia (erro 400) | `wangxinxx`: banido **entre o pagamento e o redirect de login**. Proxies US/UK/SG, todos | — | nenhuma |
| **#907** | 2026-01-18 | **todas do pool, simultâneas** | — | — | — | nenhuma |
| **#1116** | 2026-03-26 | 1 | 2 dias após a compra | — | — | — |
| **#1052** (`qsirwyk`) | 2026-03-04 | 1 (Codex/OpenAI) | "2 mensagens, no dia seguinte não funcionava" | VPS US | — | — |
| **#1052** (`RedBlackTreei`) | 2026-04-28 | 2 | — | atribui à **troca de nó de VPN** | — | — |
| **#804** | 2025-12-15 | recorrente | — | cartão de crédito US próprio | — | — |
| **#1245** | 2026-07-29 | **0** — 403 `限流控制` | — | — | — | não é banimento, é rate limit |

**Descartar como evidência:** a issue **#1134** e o comentário longo de `AlvinTorres4` em **#587**
(2026-06-17) são **spam de afiliado de VPN**. O texto sobre "KYC Persona" que aparece ali não tem
corroboração em nenhum outro relato do repositório.

### 1.2 Os três casos de sobrevivência longa

| Quem | Duração | Configuração |
|---|---|---|
| `yunjun199321` (#587, #1048) | **~8 meses** (2025-10 a 2026-04), consumindo a cota Max semanal **por completo** | Vultr Singapura + **Cloudflare nuvem laranja** (esconde o IP real do servidor) + **Nginx removendo os headers que vazam o IP real** + CRS. **Sem CF WARP** — a proteção é só na perna cliente→VPS, não VPS→Anthropic (confirmado por ele em #587, 2026-03-20). **Uma pessoa só**, mas de 3 regiões (China continental, Singapura, Hong Kong) e até **5 terminais simultâneos**. Credita ao "IP do servidor estar limpo" e recomenda acrescentar um IP residencial limpo (#587, 2026-04-02) |
| `Pyroflux` (#1147, 2026-04-15) | 6 meses | **conta SG + cartão SG + VPS SG** — coerência total de jurisdição entre registro, pagamento e saída de rede |
| `xxvcxxvc` (#1115, 2026-04-03) | sobreviveu após ter caído antes | pagou com **vale-presente iOS da App Store US**, conta US, e **todo o tráfego saindo pelo mesmo IP** |

### 1.3 O que os dados descartam

| Explicação | Contraexemplo |
|---|---|
| **Infraestrutura** | AWS Lightsail aparece em #1115 como "muito estável" (`sgyy`) **e** "caí no primeiro dia" (`xxvcxxvc`), com 24 h de diferença |
| **Fingerprint mal feito** | o autor de **#1147** tinha as **quatro mitigações do CRS ligadas**, conta real registrada no exterior, banda larga residencial, **menos de US$ 10 de consumo** — e caiu no dia em que adicionou a **segunda pessoa** |
| **Rede limpa basta** | `Yifan-D` (#1048) seguiu o tutorial do sobrevivente mais longo e caiu em poucas horas — mas a conta era **comprada no Taobao**. A variável que mudou foi a **procedência da conta** |

**O único eixo que os três sobreviventes compartilham e nenhum dos casos de queda tem:**

> **uma pessoa só · conta de procedência própria · jurisdição coerente**

Rede limpa parece **necessária e claramente insuficiente**.

### 1.4 A teoria do volume

`WooHao` (#1048, 2026-03-18), que queimou três contas:

> *"Pro, x5 e x20 são todos contas **pessoais**. Se você consome mais de ~US$ 100/dia de forma
> sustentada, não é 'uma pessoa'."*

Regra prática dele: teto de **US$ 80–100/dia por conta**, dividido pelo número de chaves de API
(`80 ÷ nº de keys`); dias de folga deliberada depois de estourar; e

> *"**Compre x5 para uma pessoa em vez de x20 para várias**, porque Pro quase nunca cai — uma pessoa
> *consegue* esgotar um Pro."*

Corroboram: `butler-85` (#1115), banido no dia em que passou de US$ 200; e `fenbie` (#587), que observa
**probabilidade maior de cair aos sábados e domingos** — padrão de uso que não dorme.

### 1.5 Recuperação

**Uma única apelação documentada em todo o repositório** (#1115, `butler-85`), **negada sem
justificativa**. Nenhuma conta reativada. O reembolso, discutido só em #587, é sobre cobrança e não
sobre reativação.

### 1.6 O segundo vetor, do ccs

Independente do CRS, e sobre Google/Antigravity — não sobre a Anthropic. Registrado porque a mecânica é
transferível.

**Issue #509 do ccs** (aberto 2026-02-11, fechado 2026-02-21, resolvido na v7.47.0):

- **Causa:** uso concorrente de Gemini e Antigravity **na mesma conta Google**. Erro upstream literal:
  `Failed to login. Message: Gemini has been disabled in this account for violation of Terms of Service.`
- **Segundo vetor, do próprio mantenedor (`kaitranntt`):**
  > *"When an account hit 0% quota (429 error), please pause it and wait for the quota to be back then
  > resume. **Keep requesting when quota already exhausted will get your account marked by upstream.**"*
- **Como distinguir ban de verificação** (comentário de `CwithW`): abrir o painel Output → Antigravity.
  Se disser *"disabled … contact Google Cloud Support"* → banido. Se disser *"click this link to verify
  your account"* → só verificação de conta.
- **Escala:** `josephyooo` — *"~300 requests e 16M tokens com Sonnet 4.6 em 3 dias e minha conta foi
  desabilitada"*. `ruan-cat` (contribuidor) — 3 contas. `anaughtyboy` — 2 contas.

**Issue #524** (2026-02-11) formaliza:

> *"Community reports confirm a **second** account ban vector beyond cross-provider overlap: repeated
> rate limit hits without backing off cause the provider to interpret usage as abuse."*

**Issue #622** (2026-02-24 → 2026-02-26), *"[CRITICAL] Do not use Agr OAuth in CCS"*: o Antigravity
retirou oficialmente o suporte a OAuth de terceiros. A resposta do projeto **não** foi remover o
provedor — foi um **portão de responsabilidade**: `src/cliproxy/auth/antigravity-responsibility.ts`,
confirmação interativa de 4 passos terminando em digitar exatamente `I ACCEPT RISK`, ack versionado
(`ANTIGRAVITY_ACK_VERSION = '2026-02-24-antigravity-oauth-v2'`), bypass por `CCS_ACCEPT_AGY_RISK=1` ou
`--accept-agr-risk`.

### 1.7 Zero banimentos nos projetos de troca de credencial

No `claude-swap`, busca por `ban|banned|suspend|enforce|terms of service|ToS|violat|flagged|account
closed` em **217 issues e 398 comentários** retorna apenas #31 e #58 (perguntas) e um comentário de ToS.
**Nenhum incidente.**

No `CliGate`, nenhuma menção a ban/封号/风控 — mas a base de usuários é minúscula (271 downloads npm/mês),
então a ausência não é evidência.

No `better-ccflare`, nada de incidente real — mas dois **avisos preventivos** do próprio projeto:

- `bcf/README.md:403` — contas Claude OAuth são **automaticamente excluídas** do tráfego do Codex CLI
  porque *"Anthropic bans these when used outside Claude CLI"*.
- `bcf/docs/api-http.md:1124` e `docs/index.md:27` — *"⚠️ **WARNING:** Only use the session strategy.
  Other strategies can trigger Claude's anti-abuse systems and result in account bans."*

---

<a id="2"></a>
## 2. Fingerprint: o que a Anthropic observa, medido

### 2.1 O diagnóstico mais citado da comunidade

`qyb` (CRS #1048, 2026-03-06):

> *"Lutar contra o risk-control não tem futuro. **O ponto em que o CRS mais claramente perde para o
> sub2api é que o fingerprint de header não foi normalizado.** Com vários clientes CC de versões
> diferentes servidos pelo CRS, do lado do servidor parece o *mesmo device/account* fazendo upgrade e
> downgrade do CC repetidamente. […] Acho que o uso correto do CRS hoje é rachar uma conta Ultra entre
> poucas pessoas, **amarrando estritamente um cliente CC a um cliente OAuth do servidor**."*

Nota importante: esse comentário é de **março de 2026**, **três meses depois** de o CRS ter implementado
a normalização (commit `49645e8`, 2025-11-28) — ou ele não conhecia a feature, ou a considera
insuficiente.

### 2.2 A versão do cliente viaja no corpo da requisição

Descoberto por acidente (CRS #913 → commit `645ab43` de 2026-01-22; também #1103 e #972). A partir do
Claude Code **2.1.76**, em modo `-p`, o cliente injeta no array `system` uma entrada de texto:

```
x-anthropic-billing-header: cc_version=2.1.76.b57; cc_entrypoint=cli; cch=00000;
```

**A versão exata do cliente não vai só no User-Agent — vai no corpo.** O CRS a remove antes de
encaminhar (`_removeBillingHeaderFromSystem`, `claudeRelayService.js:1250`), mas o `cc_version` está
**hardcoded como `2.1.15.c5a`** no validador — o autor de #972 aponta que isso não escala.

Em #913, `next68` menciona `CLAUDE_CODE_ATTRIBUTION_HEADER: "0"`, variável **não documentada** extraída
do código do CC, e pergunta se afeta o risk-control. **Sem resposta.**

### 2.3 O User-Agent exato compra um rate limit mais permissivo

`realiti4` (claude-swap #103, 2026-07-11):

> *"If we send the exact User-Agent used by Claude Code, we don't seem to have this rate-limit problem.
> **Anything other than that exact Claude Code User-Agent gets a much stricter limit.**"*

Ele **recusou implementar**, por *"possible ToS concerns"*, e entregou polling adaptativo na v0.20.0.
Testes longos: o limite mais estrito se comporta como **orçamento de requisições deslizante em escala de
hora**, não como penalidade curta de retry.

### 2.4 O que o CRS de fato normaliza

`src/services/requestIdentityService.js`, aplicado **incondicionalmente** em
`_applyRequestIdentityTransform()` (`claudeRelayService.js:1596`, **sem toggle**):

**(1) Pinning dos headers Stainless por conta.** Os 8 headers do SDK Anthropic —
`x-stainless-{retry-count, timeout, lang, package-version, os, arch, runtime, runtime-version}` — do
**primeiro** cliente a usar a conta são gravados no Redis com `SET key NX`
(`fmt_claude_req:stainless_headers:<accountId>`, linha 165).

> `NX` = grava-uma-vez-só, **sem TTL, jamais atualizado**.

Todas as requisições seguintes têm esses headers **sobrescritos** pelo conjunto gravado
(`applyFingerprintToHeaders`). Exige ≥ 4 campos (`MIN_FINGERPRINT_FIELDS`); abaixo disso passa cru com
um aviso. Reemite com a capitalização correta (`X-Stainless-OS` etc.) via `STAINLESS_HEADER_CASE_MAP` —
o Node normaliza headers de entrada para minúsculas, e restaurar o casing importa.

**Efeito prático:** um único par SO/arquitetura/runtime por conta, **congelado no primeiro usuário**.

**(2) Normalização do `metadata.user_id`.** `rewriteUserId()` (linha 303): mantém o `deviceId` do
cliente, injeta o `account_uuid` **real** da conta, e substitui a sessão por
`sha256(accountId + '::' + sessionId)` formatado como UUIDv4 (`formatUuidFromSeed`). Suporta os dois
formatos — o antigo `user_{deviceId64hex}_account_{uuid}_session_{uuid}` e o JSON
`{"device_id","account_uuid","session_id"}` do CC v2.1.78+ (`metadataUserIdHelper.js`).

> **Buraco:** o `deviceId` do cliente **passa intacto**. N usuários = N device IDs na mesma conta.
> Só o toggle **opt-in** `useUnifiedClientId` fecha isso — e era justamente ele que o autor de #1147
> já tinha ligado quando caiu.

**(3) Whitelist de headers, não blacklist.** `headerFilter.filterForClaude()`
(`src/utils/headerFilter.js`) deixa passar **18 headers**. Tudo mais é descartado, incluindo
`x-forwarded-for`, `x-real-ip`, `cf-ray`, `cf-connecting-ip`, `cf-ipcountry`, `true-client-ip`,
`cdn-loop` — exatamente o que `yunjun199321` mandava tirar no Nginx. `accept-encoding` é
deliberadamente **não** repassado (o `zstd` do cliente quebra o axios no Node 18).

**(4) Fallback de UA:** `unifiedUA || headers['user-agent'] || 'claude-cli/1.0.119 (external, cli)'`
(`claudeRelayService.js:1645`). Defaults em `claudeCodeHeadersService.js:16-30`:
`claude-cli/1.0.57 (external, cli)`, `x-stainless-os: Windows`, `arch: x64`,
`runtime-version: v20.19.2`, `package-version: 0.55.1`.

### 2.5 O que ninguém tratou

- **HTTP/1.1 downgrade** — CRS #654 (`GongLe`, 2025-11-18): *"Uma opção é rebaixar a conexão upstream
  para HTTP/1.1 e apagar o máximo de fingerprint possível."* **Nunca implementado.**
- **TLS / JA3 / JA4 — nada, em nenhum projeto.** Nenhuma issue, PR ou linha de código no CRS. O CRS usa
  axios/Node, então a assinatura TLS é a do Node, que não é a do Claude Code real. Ninguém levantou.
  (O teamclaude **perdeu** o fingerprint TLS deliberadamente no PR #65 — ver [R12 §2.5](12-fichas-tecnicas-e-catalogo.md).)
- **Geo:** teamclaude PR #151 (merged 2026-08-04) nasceu porque o upstream responde
  **403 `Request not allowed`** a requisição de região inesperada, citando `anthropics/claude-code#30318`
  (requisição direta redirecionada a `app-unavailable-in-region`, a mesma via proxy tendo sucesso).
  **A Anthropic chaveia algo no IP de origem** — é checagem geográfica, não throttle, mas é o dado duro
  mais próximo.

### 2.6 Segregação por modelo

CRS #1199 (2026-06-01, 11 comentários): o upstream devolve
`anthropic-ratelimit-unified-overage-disabled-reason: org_level_disabled` e 429 constantes; o relator
conclui que a requisição do CRS está sendo classificada como **chamada de ferramenta externa**.

Achado dos comentaristas (`liugang`, `zhaozhonglei`): escolher **Sonnet com contexto de 1M** dispara 429
imediato, enquanto default/Sonnet/Haiku funcionam. Sinal de que a Anthropic **segrega o tratamento por
modelo/janela** para tráfego OAuth.

### 2.7 As mitigações que o CRS construiu, em ordem cronológica

| Data | Commit | O que faz |
|---|---|---|
| 2025-07-22 | `dabf3bf` | `claudeCodeHeadersService` — captura headers de um Claude Code real **por conta** e reaplica. `claude_code_headers:<accountId>`, TTL 7 dias. **Catraca monotônica de versão**: só sobrescreve se a versão do UA for *maior* (`compareVersions(...) <= 0 → return`), impedindo o efeito "cliente sobe e desce de versão" |
| 2025-09-03 | `39c49fe` | `useUnifiedUserAgent` — cache global `claude_code_user_agent:daily` (TTL 25 h) com o UA mais **novo** já visto. `captureAndGetUnifiedUserAgent()` em `claudeAccountService.js:3249` |
| 2025-09-08 | `e824858` | `useUnifiedClientId` — substitui a parte **deviceId** do `metadata.user_id` por um ID fixo por conta. `_replaceClientId()`, `claudeRelayService.js:1302`. Preserva a parte de sessão para sticky |
| 2025-11-28 | **`49645e8`** | **A central** — cria `requestIdentityService.js`, substituindo um addon binário fechado (`runtimeAddon.emitSync('fmtClaudeReq')`) por código aberto |
| 2025-12-09 → 12-19 | `f5d1c25`, `3b9c96d`, `638d2ff` | **Fila serial de mensagens de usuário** — serializa requisições em que a última mensagem é input humano de verdade (`isUserMessageRequest()` **exclui `tool_result`**), com **delay entre requisições**. `638d2ff` traz o toggle por conta |
| 2025-12-21 | `8ec8a59` | `interceptWarmup` — responde localmente a requisições de baixo valor. Detecção literal em `warmupInterceptor.js:56`: texto `=== 'Warmup'` ou contendo `Please write a 5-10 word title for the following conversation:` |
| 2026-02-18 | `ce7df12` (issue #990, PR #991) | Reconhece **403 + `permission_error`** como banimento permanente. Antes, `_isOrganizationDisabledError` só olhava HTTP 400 e o ramo genérico de 403 vinha antes no `else if` → conta banida entrava em **loop infinito** de "indisponível por 1800 s → volta → 403" |
| 2026-03-18 | `4b34717` | Compatibilidade com o formato JSON novo de `metadata.user_id` do CC v2.1.78+ |

**Todos os toggles anti-ban vêm desligados por padrão:** `useUnifiedUserAgent = false`,
`useUnifiedClientId = false`, `interceptWarmup = false`, `maxConcurrency = 0`,
`USER_MESSAGE_QUEUE_ENABLED = false`. **Só o pinning de Stainless é incondicional.**

**Não existe limite de concorrência por conta OAuth oficial no CRS.** O pedido é a issue **#459**
(2025-09-20), **aberta e sem resposta**. `maxConcurrentTasks` existe apenas para contas Claude
**Console** (`unifiedClaudeScheduler.js:897`). E o contador tem vazamento: **#744** — subagentes
paralelos do Claude Code não liberam o slot, a conta trava em 5/5 e **sobrevive a restart** (fica no
Redis); o workaround do relator foi limpar o Redis por cron.

---

<a id="3"></a>
## 3. O ciclo de vida do token: como as contas morrem

### 3.1 Os parâmetros reais do OAuth, confirmados por três implementações

| Parâmetro | Valor | Fonte |
|---|---|---|
| Endpoint de token | `https://platform.claude.com/v1/oauth/token` | claude-swap `oauth.py:18`; clauth `src/oauth.rs:25` |
| Client ID | `9d1c250a-e61b-44d9-88ed-5944d1962f5e` | claude-swap `oauth.py:19`; clauth `src/oauth.rs:125` |
| Corpo | **JSON**, não form-encoded: `{grant_type, refresh_token, client_id[, scope]}` | claude-swap; clauth `refresh_body` `:337` |
| User-Agent (clauth) | `axios/1.15.2` + `Accept: application/json, text/plain, */*` | clauth `TOKEN_USER_AGENT` `:83` |
| Escopos (clauth) | reordenados em **ordem canônica fixa** de 6 tokens, só para bater byte a byte com o cliente | clauth `CANONICAL_SCOPE_ORDER` `:96` |
| Buffer de expiração | **5 min** — considera expirado antes | claude-swap `OAUTH_EXPIRY_BUFFER_MS = 5*60*1000` (`oauth.py:17`) |

O clauth chegou a esses valores por captura de tráfego contra as versões **2.1.209 / 2.1.219**,
referenciada em um `docs/wire-parity.md` que **não está no repositório público**.

> **O refresh token rotaciona**, confirmado no código: claude-swap `oauth.py:135-138` (`if
> resp_data.get("refresh_token"): oauth["refreshToken"] = resp_data["refresh_token"]`), teamclaude
> `oauth.js:86` (cai de volta para o antigo se o upstream não devolver um), CC-Router
> `token-refresher.ts:71` (*"CRITICAL: refresh_token ROTATES — save the new one immediately or lose
> access permanently"*).

**Bônus não explorado:** a resposta de refresh pode trazer `account`/`organization` — **fonte de
identidade sem requisição extra** (claude-swap `_parse_token_account`, `oauth.py:163-188`; exige
`account.uuid` string não-vazia, o resto normalizado para str-ou-None).

### 3.2 Por que o caam desistiu de renovar — e por que isso não é evidência

Commit **`1ca325c`**, *"caam-g8mv: Disable Claude token refresh (CLAUDE-006)"*, 2026-01-21. Doc:
`docs/CLAUDE_AUTH_INVENTORY.md`, entrada **CLAUDE-006**, da auditoria "caam-nqjf".

**Nunca foi tentado de verdade.** O código removido carregava `TODO: Reverse engineer or find official
docs`, e as duas constantes estão marcadas no próprio arquivo
(`internal/refresh/claude.go:26-31`):

```go
ClaudeTokenURL = "https://api.anthropic.com/oauth/token"  // SPECULATIVE - do not use
ClaudeClientID = "claude-code-cli"                        // SPECULATIVE - do not use
```

Grant era **form-encoded** (`url.Values` + `application/x-www-form-urlencoded`).

**Ambas estão erradas** — host errado e client ID errado, e o corpo errado. O clauth renova em produção
com os valores da §3.1.

Razão declarada (`internal/refresh/refresh.go:99-113`): endpoint indocumentado, o Claude Code faz
refresh internamente, e refresh externo *"may cause auth corruption or undefined behavior"*. Ficou o
sentinela `ClaudeRefreshDisabled = true`. Virou política na issue #53 (commit `65f1e17`): o caam não
dirige a autenticação do Claude Code.

Contexto da mesma auditoria: **CLAUDE-002** removido porque *"Claude tokens are OPAQUE, not JWTs"*;
**CLAUDE-001** porque `email`/`accountId` sumiram do bloco `claudeAiOauth`.

### 3.3 O caso clauth #52 — o mais importante de todos os seis relatórios

**Três contas morreram em série em dois dias.** Issue #52, fechada pelo PR #53.

**Mecanismo diagnosticado:**

> Uma **sessão longa do Claude Code segura a cadeia de tokens da conta em memória** e só relê o store
> nos limites de token (~8 h). Depois de um switch, ela continua rotacionando a cadeia da conta
> **antiga** por até um ciclo inteiro, escrevendo no slot vivo, enquanto o refresher do clauth rotaciona
> as cópias armazenadas. **Dois escritores, uma cadeia de uso único: quem refrescar em segundo mata para
> os dois.**

**Solução adotada — dividir a credencial:**

```
claude setup-token  →  token estático de ~1 ano, SEM refresh token
                    →  é ESTE que os switches instalam no slot vivo
                    →  as sessões rodam em algo que NÃO PODE rotacionar

o par OAuth rotativo →  fica privado do clauth, só para polling de uso
                     →  escritor único restaurado
```

**Detalhe crítico, verificado ao vivo:** o `setup-token` **não substitui o par OAuth** — carrega apenas
`user:inference` e `user:sessions:claude_code`, então **`/api/oauth/usage` responde 403** para ele.

> Isso encaixa com o achado da §5.6: uma requisição mínima a `/v1/messages` devolve os headers de rate
> limit mesmo assim. Token de 1 ano nas máquinas + quota por requisição mínima é um par coerente.

### 3.4 O caso caam #19 — o guard não basta

Já registrávamos que a issue #19 mostrava uma conta Codex revogada permanentemente. **O follow-up é
novo, e é a lição:**

> O relator **re-quebrou uma conta com o fix já aplicado.** O guard só inspeciona o único arquivo vivo
> que o caam vai sobrescrever; **não enxerga outros processos segurando cópias divergentes da mesma
> família de token.**

Invariante que sai daí:

> **Uma cadeia rotativa precisa de exatamente um portador em processo.**
> Cópias de um login são o perigo; logins distintos não são.

### 3.5 A objeção arquitetural: caam #66, aberta

Conclusão do autor, e é uma objeção direta a um coordenador central:

> Convergência por **mtime/expiry é insegura** para OAuth rotativo usado em duas máquinas.

Propõe três modos, escolhidos **pelo método de autenticação, não pelo nome do provedor**:

| Modo | O que faz |
|---|---|
| `replicate` | sincroniza tudo — só para credencial que não rotaciona |
| `host-local` | sincroniza **metadados, nunca o payload** — **default proposto para OAuth rotativo** |
| `handoff` | transferência exclusiva em **duas fases**, com lease e rollback |

E **rejeita explicitamente um coordenador central de refresh**, com o argumento de que *o Claude Code é
dono do ciclo de vida do próprio refresh, e serializar isso significaria arrendar o processo inteiro*.

**Ler antes de fechar o desenho do servidor.**

### 3.6 Processo longo cacheia credencial em memória — três instâncias independentes

| Caso | O que acontece |
|---|---|
| `codex app-server` (caam #21) | troca correta em disco é **no-op silencioso por dias** |
| supervisor do Agent View do Claude Code (caam #49) | daemon fora de qualquer HOME de perfil, vaza requisições para a conta errada. Fix injeta `CLAUDE_CODE_DISABLE_AGENT_VIEW=1` |
| sessão longa do CC (clauth #52) | relê só nos limites de token (~8 h) |

> **O agente local não pode assumir que escrever o arquivo é o mesmo que trocar a conta.**

### 3.7 Como uma conta morta se apresenta — e por que 403 não conta

**clauth PR #25:** uma conta morta **muitas vezes devolve 429, não 401**. Um poller que trata todo 429
como "endpoint ocupado, sirvo o cache" **esconde um login morto para sempre**. Um 429 sobre um token já
vencido no relógio passa a perseguir o refresh; revogação confirmada põe a conta em quarentena
`auth_broken` — porque **instalar um token morto desloga toda sessão `claude` em execução**.

**clauth #47 (aberta)** propõe sonda tri-estado:

- **Só 401 significa token morto.**
- **403 fica indeterminado** — WAF e checagem geográfica respondem 403 para tokens vivos.
- **Falha de sonda nunca é memoizada.**
- Se o refresh de confirmação der certo, **o par novo tem de ser gravado de volta na hora** (a sonda
  consumiu o refresh de uso único), via **update cirúrgico de JSON preservando chaves estranhas como
  `mcpOAuth`**.

A mesma issue documenta um **deadlock em máquina headless**: enquanto o link vivo classifica
`Diverged`, a escrita de rotação é (corretamente) recusada **e** todo auto-switch adia para uma TUI que
ninguém vai abrir. Se o login vivo morre, a máquina trava.

### 3.8 Classificação de `invalid_grant` — a regra estreita do claude-swap

`oauth.py:144-158`. Permanente **só se** `code ∈ {400, 401, 403}` **E** o corpo contém `invalid_grant`
ou `invalid_client`. Qualquer ambiguidade fica **transiente**.

> *"A misclassified transient costs one retry, a misclassified permanent would wrongly quarantine a
> live token."*

O better-ccflare faz o equivalente com regex, mas com duas defesas contra falso positivo que valem
copiar (`bcf/packages/proxy/src/handlers/token-manager.ts:130-210`):

```
DEFINITIVE_AUTH_FAILURE_RE = /invalid_grant|invalid_refresh_token|refresh_token_reused/i
```

aplicada **apenas ao segmento do código de erro OAuth**, nunca à mensagem inteira, mais:

- `stripAccountFraming()` — uma conta chamada `test_invalid_grant` derrubaria a si mesma em qualquer falha
- `extractCodeSegment()` — um `error_description` não conforme não pode fabricar match

### 3.9 A regra de saúde correta — caam #22

| Estado | Diagnóstico |
|---|---|
| timestamp expirado **+ refresh token não vazio** | **saudável / renovável** |
| timestamp expirado **sem** refresh token | **crítico** |

O caam forçava crítico só por `TokenExpiresAt` no passado (`internal/health/status.go`) e emitia aviso
de re-login sem checar `HasRefreshToken` (`internal/warnings/warnings.go`).

### 3.10 O 429 "sem janela" — better-ccflare #301

Instrumentado por um usuário, com medições. **É um 429 escopado à requisição, não à conta.**

| Observação | |
|---|---|
| Headers | **apenas** `x-robots-tag: none` e `x-should-retry: true`. **Zero** `anthropic-ratelimit-*`, sem `retry-after` |
| A mesma conta | serviu **HTTP 200 dois segundos antes e 38 segundos depois**, mesmo modelo |
| Retry | 3 tentativas em 11,2 s → **3 respostas 429 byte-idênticas**. Nunca uma passou |
| Trocar de conta | **não ajuda** — 85 linhas com `failover_attempts=1`; a conta seguinte rejeita **a mesma requisição** |
| Quem é rejeitado | as requisições **sem atribuição de projeto**, chegando segundos depois do ping `/api/hello` de startup do cliente — **requisições de inicialização de sessão**. Turnos normais passam |
| Armadilha | `x-should-retry: true` **não** serve como discriminador — uma janela de 5 h genuinamente esgotada também manda isso |

**Tem cara de sinal anti-proxy no handshake de sessão.** O dano real não era a requisição falha (o
cliente aguenta) — era cada tentativa **bancar uma conta até o pool esvaziar**, até o tráfego normal
bater em `All accounts are temporarily unavailable`. Correção (PR #375, commits `aef70165`/`99d7ad33`):
parar de aplicar cooldown nesse caso (`windowless_429`).

### 3.11 O 529 é um terceiro caso, e ninguém trata

**teamclaude #156** (aberta 2026-08-04, **zero comentários**): um **529 Overloaded** é superficializado
ao cliente em vez de disparar failover. O pedido é explícito:

- marcar falha transiente **em nível de conta**
- backoff exponencial **limitado**
- rotacionar para a próxima disponível
- limitar retries internos
- **manter o estado transiente observável e separado do estado de quota**

Cita um fork (`jung-wan-kim/teamclaude`) que já implementa, e o PR #21 fechado sem merge.

### 3.12 A regra dos dois 429, repetida em três projetos

Do mantenedor do teamclaude, dita literalmente ao autor do tcr (issue #111, 2026-07-27):

> *"**The two kinds of 429 need opposite responses**, and getting that wrong burns through every account
> on what was only a momentary throttle."*

| Tipo | Escopo | Reação |
|---|---|---|
| **Rejeição de quota** (`unified-…-status: rejected`) | inequivocamente **por conta** | **rotacionar** |
| **429 de rate limit transiente** (balde RPM/ITPM/OTPM) | **duvidoso** — ver §3.13 | **nunca rotacionar**: absorver e retentar na mesma conta |

Implementação: `pauseAccount(index, retryAfterSeconds)` seta `pausedUntil` **sem** setar
`status='throttled'`, então `_isAvailable()` segue verdadeiro e a seleção **nunca sai da conta**.

O fork `pondzikk/teamclaude` tem o outro lado, em commit de 2026-07-20: *"don't bench a healthy account
on a low-utilization 'rejected' 429"*.

### 3.13 Por conta ou por IP? A pergunta segue aberta

**Ninguém rodou o teste decisivo.** Verificado via `gh api repos/KarpelesLab/teamclaude/issues/137/timeline`:
após o corpo há exatamente **dois eventos** — o comentário do mantenedor em **2026-07-27** e uma
cross-reference em 2026-08-04 (issue #156, que só cita #137 para delimitar escopo). **Total de
comentários: 1. Reações: 0.** Nenhum PR referencia #137 ou `failoverOnRateLimit`. A issue segue
**aberta**, com 11 dias de silêncio até 2026-08-07.

O relator (`@lawrns`) nunca voltou; roda o patch como transform de fonte ESM via `module.register()` e
ofereceu PR. O mantenedor aceitaria, com `failoverOnRateLimit` **desligado por padrão**.

**Correção de atribuição:** a teoria do escopo por IP **não está na issue #84**. A #84 (`@roderik`,
fechada 2026-07-08) tem três frases — 30 agentes a todo vapor, uma conta acabou, todos foram jogados na
próxima ao mesmo tempo, throttle, cascata; resposta: *"I'll see to add a storm detection / ramp up."*
**O argumento de escopo por IP vive no corpo do PR #90 e em `docs/proxy-modes.md`.** O que a #84
sustenta é o argumento de **cache**: *"Rotating just moves the same burst to the next account
(thundering herd, #84) and throws away the first account's KV cache."*

**Contradição documental interna:** `docs/proxy-modes.md:82` afirma escopo por IP **como fato** —
*"Some transient 429s key on the proxy's outbound IP, not the account, so rotating accounts doesn't
help"* — e `:91` (modo sx.org) reforça: *"on a 429 (**which is IP-based**), immediately retry that
request through sx.org's fresh egress IP."* Enquanto isso o mantenedor, em #137, diz que *"no longer
treat it as settled — it was last confirmed here in June"*.

**O curl do teste ainda funciona.** A forma de path `/tc-acct/` está deprecada em favor de `TC_ACCT`
(`docs/routing.md`), mas continua implementada para chamadas diretas ao proxy.

---

<a id="4"></a>
## 4. Coalescência de renovação: quatro implementações, um padrão

### 4.1 O que `singleflight` sozinho não resolve

**teamclaude** — `src/account-manager.js:1157-1215` (`ensureTokenFresh`) + `src/oauth.js:37-102`
(`refreshAccessToken`). Três camadas:

**A · Portões, antes de qualquer trava**
- `:1164` — sai se conta inexistente, `type !== 'oauth'`, ou sem `refreshToken`
- `:1166` — se `!force && !isTokenExpiringSoon(expiresAt)` → sai. Limiar de **5 min** (`oauth.js:118-121`)
- `:1178-1181` — **piso de refresh forçado**: `force && Date.now() - account._lastRefreshAt < FORCED_REFRESH_FLOOR_MS` (**10 000 ms**, `:13`) → retorna sem renovar

**B · Coalescência**
- `:1184` — `if (account._refreshPromise) return account._refreshPromise;`
- `:1186` — o líder atribui `account._refreshPromise = (async () => {...})()` **sincronamente**; o loop de eventos single-thread do Node torna o check-then-set atômico. **Um port em Go não pode copiar isso** — precisa de mutex ou `singleflight.Group`
- `:1210` (`finally`) — `_refreshPromise = null` **incondicionalmente**, sucesso ou falha

**C · Aplicação do resultado**
- Sucesso `:1190-1195` — grava `credential`, `refreshToken`, `expiresAt`, **depois** `_lastRefreshAt = Date.now()` (arma o piso), depois `_onTokenRefresh(idx, tokens)` → persistência
- Falha `:1196-1208` — `err.status ∈ {400,401,403}` → `status = 'error'` (fora da rotação até re-login). Qualquer outra (rede, 5xx após retries, timeout) → **mantém o token atual, status intocado**, retenta na próxima requisição. **Nenhum backoff no caminho transiente** — lacuna

**Retry, dentro de `refreshAccessToken`:**
- `maxRetries = 2` (até 3 tentativas), `baseDelayMs = 500`, atrasos 0 / 500 / 1000 ms. Exponencial, **sem jitter**
- Timeout por tentativa: `AbortSignal.timeout(TEAMCLAUDE_REFRESH_TIMEOUT_MS || 30_000)`. Comentário `oauth.js:40-43`: como os chamadores coalescem num único `_refreshPromise`, **um refresh travado trava todas as requisições daquela conta até reiniciar**
- Retenta **só** em 5xx (`:69`) e erros de rede (`:90-97`: `TimeoutError`, `AbortError`, `fetch failed`, `ECONNRESET`, `ECONNREFUSED`, `ETIMEDOUT`, `UND_ERR_CONNECT_TIMEOUT`). **4xx nunca é retentado**
- **Cada retry re-POSTa o MESMO refresh token.** Só é seguro porque 5xx/rede provavelmente não o consumiram. **Sem chave de idempotência**

**A lacuna, declarada no corpo do PR #139** (merged 2026-07-27):

> `if (account._refreshPromise)` só funde renovações que **se sobrepõem no tempo**. Quando o token vira,
> os 401 das requisições em voo chegam **escalonados**; o 401 de B chega depois de A ter terminado e
> limpado `_refreshPromise` → B não vê promessa, força a própria renovação, **rotaciona a família de
> novo**. N 401 obsoletos → **N rotações**.

**O piso de 10 s é um remendo temporal sobre esse buraco, não um conserto da coalescência.**

### 4.2 A persistência precisa da própria serialização

**teamclaude PR #96** (merged 2026-07-09), `src/config.js:120-146`. `atomicConfigUpdate` é um
read-modify-write de `~/.config/teamclaude.json`. Antes do PR **nada o serializava**:

> quando várias contas renovavam juntas, cada uma lia o mesmo arquivo e salvava por vez → **só o último
> gravador persistia seu refresh token rotacionado**; as demais ficavam com tokens já rotacionados e
> falhavam com `invalid_grant` no restart.

Correção: cadeia de promessas em nível de módulo (`configUpdateChain`). **Detalhe a copiar:**
`configUpdateChain.then(run, run)` — falha **não bloqueia a fila**.

> **Singleflight no refresh não basta; a escrita de persistência precisa da própria serialização.**

### 4.3 O padrão correto — tcr `src/manager/refresh.rs`

- `Arc<tokio::sync::Mutex<()>>` **por conta** em `Manager.refresh_locks` (`mod.rs:386`)
- `refresh_plan(idx, force, now)` (`refresh.rs:132-163`) decide **antes** da trava e devolve
  `(refresh_token, access_before)` — **um snapshot do access token que pretende substituir**
- Após adquirir a trava (`:36`), **re-checa**:
  ```rust
  if self.access_token(idx) != Some(access_before) { return false; }   // :43-45
  ```
  É o **compare-and-swap** que falta no teamclaude: um seguidor enfileirado atrás do líder vê um token
  *diferente* e **pula a chamada upstream inteira** — logo nunca re-POSTa o refresh token já
  rotacionado. **Fecha o buraco dos 401 escalonados estruturalmente, não por timer.**
  (O tcr chama isso de "bug #10" na numeração interna de `DESIGN.md`; o repo tem zero issues.)
- **Guarda para o caso que o CAS não pega:** uma falha **transiente** do líder deixa o access token
  *inalterado*, então o CAS passa. Por isso o líder carimba
  `refresh_retry_after_ms = now + REFRESH_RETRY_COOLDOWN_MS` (**2000 ms**, `mod.rs:88`) **ainda
  segurando a trava**, e os seguidores o checam **depois** do CAS (`:51-58`). Auto-expira
- Um **sucesso forçado re-arma** o mesmo cooldown (`cooldown_after = force.then(Self::cooldown_deadline)`,
  `:82`), colapsando uma manada de force-refreshes por 401 a uma rotação. **Dobrado na mesma escrita
  atômica** da instalação do token (`apply_refresh`, `:178-194`), para que limpar-vs-rearmar não possa
  ser sobrescrito por um deslize de ordenação
- `refresh_plan:159` deixa `force && is_expired` **sobrepor** o cooldown — um token morto na mão nunca
  fica preso sem poder renovar
- Rejeição de auth (400/401/403) → `status = Error` **mais `grow_error_backoff`** (`:201-214`): primeira
  rejeição arma `ERROR_REPROBE_BASE_MS = 60 s`, cada seguinte **dobra até `ERROR_REPROBE_CAP_MS = 30 min`**.
  Falha transiente deliberadamente **não** faz backoff (não prova nada)
- **`ensure_fresh_force` retorna `bool`** — `true` só se um token novo foi realmente aplicado. `false`
  (coalescido / suprimido por cooldown / falhou) diz ao braço de 401 do proxy para **rotacionar de conta
  em vez de retentar um token morto** (`proxy.rs:1084`, `:3683`). O equivalente do teamclaude não
  retorna nada, e o caminho de 401 retenta às cegas
- `oauth.rs:236-249` — **refresher offline** que nunca contata o endpoint, usado por `tcr status`,
  porque um segundo processo renovando **rotacionaria e portanto revogaria** a cópia do servidor em
  execução. **Relevante direto: apenas UM processo pode segurar o refresh token**

### 4.4 As outras duas implementações

**better-ccflare** — `refreshAccessTokenSafe`
(`bcf/packages/proxy/src/handlers/token-manager.ts:~310-415`) usa
`ctx.refreshInFlight: Map<accountId, Promise<string>>` (`proxy-types.ts:15`, instanciado em
`apps/server/src/server.ts:1106`). Constantes: `TOKEN_SAFETY_WINDOW_MS = 30 min`,
`TOKEN_REFRESH_BACKOFF_MS = 60 s`, `MAX_BACKOFF_RETRIES = 10`.

**Agravante próprio:** a escrita no banco é **assíncrona** (`ctx.asyncWriter.enqueue(...)`, `~330`) e as
contas são relidas do banco **por requisição** (`account-selector.ts:191`, `getAllAccounts()`):

```
1. Req A renova → Anthropic rotaciona (providers/anthropic/oauth.ts:162)
                → .finally() apaga a entrada do Map
                → escrita no banco fica ENFILEIRADA
2. Req B chega ms depois, lê as contas do banco — ainda com o refresh token VELHO
3. Req B dispara segunda rotação com token invalidado → invalid_grant / refresh_token_reused
4. setRequiresReauth(true) persistido, conta sai do roteamento (core/src/strategy.ts:57)
```

O próprio código documenta uma corrida adjacente como *"accepted race (documented, not synchronized)"*.

**clankermux fecha essa janela** (`cm/packages/proxy/src/handlers/token-manager.ts:118-172, 302-337`):

- `recentRefreshes: Map<accountId, {accessToken, expiresAt, at}>`, `REFRESH_COALESCE_WINDOW_MS = 10_000`,
  `RECENT_REFRESH_MIN_HEADROOM_MS = 60_000`
- **Ordem deliberada:** junta o in-flight **primeiro**, só depois consulta o cache de coalescência (o
  in-flight é sempre mais fresco)
- **Guarda contra servir token morto:** `getCoalescibleRecentRefresh` só devolve um token **diferente**
  do que o chamador já tem — então quem acabou de tomar 401 com o próprio token ainda força um refresh real
- Comentário nomeando a causa: *"two near-simultaneous refresh triggers each holding a stale `account`
  snapshot would race: the first wins and rotates, the second runs with the now-invalidated old token
  and fails with invalid_grant / refresh_token_reused."*
- **`pauseAccountIfActive(accountId, reason, expectedRefreshToken)`** — compare-and-swap no refresh
  token, para não sobrescrever um re-auth recém-feito. É a corrida que o pai declara aceita
- `OAUTH_REACTIVE_REFRESH_PROVIDERS` — **allowlist** (`anthropic`, `claude-oauth`, `codex`) para o
  refresh reativo pós-401, porque provedores OpenAI-compatible herdam um `refreshToken()` que só ecoa o
  refresh token como access token (caso Qwen); uma **denylist esquecida corromperia a credencial**

**CC-Router** — `src/proxy/token-refresher.ts:25-44`: a forma ingênua.
`const refreshLocks = new Map<string, Promise<boolean>>()` por `account.id`, `.get` / criar+`.set` /
`.delete` no `finally`. Mesma fraqueza de só-sobreposição, **sem** piso temporal e **sem** CAS.

**CliGate** — `src/account-manager.js:33` tem `refreshInFlight` por e-mail (`:457-471`) **só para
ChatGPT/Codex**. Claude (`src/claude-account-manager.js:256`) e Antigravity
(`src/antigravity-account-manager.js:225`) **não têm guarda nenhuma**: duas requisições concorrentes
disparam dois POSTs e dois `writeFileSync` (**não-atômicos, sem temp+rename**) sobre um refresh token
rotativo. Que o autor já tenha se queimado está no código: `src/account-manager.js:429-450` trata
`refresh_token_reused`. Um timer de auto-refresh de 10 min
(`src/claude-account-manager.js:335-346`) roda em paralelo com o caminho de requisição, **ampliando a
janela**.

### 4.5 O lock distribuído do CRS — correto, com dois furos

`src/services/tokenRefreshService.js` (143 linhas), chamado de `claudeAccountService.js:280`.

**Correto:**
- `SET token_refresh_lock:claude:<accountId> <uuid> NX EX 60` — atômico, valor único por tentativa,
  TTL 60 s (linha 23)
- Liberação por **script Lua** compare-and-delete (linhas 52-58): só apaga se o valor bater, evitando
  que um processo lento apague o lock de outro
- `finally` garante a liberação (linha 465)
- Mesmo mecanismo para `gemini` e `openai`, namespaces separados

**Furo 1 — o perdedor não espera, chuta** (`claudeAccountService.js:282-304`):

```js
if (!lockAcquired) {
  await new Promise((resolve) => setTimeout(resolve, 2000))
  const updatedData = await redis.getClaudeAccount(accountId)
  if (updatedData && updatedData.accessToken) {
    return { success: true, accessToken: this._decryptSensitiveData(updatedData.accessToken), ... }
  }
  throw new Error('Token refresh in progress by another process')
}
```

Sem polling, **sem verificação de `expiresAt`**. Se o refresh do vencedor demorar > 2 s, o perdedor lê o
**access token velho** e o devolve como sucesso — não checa se ainda é válido, só se existe. **Lock de
60 s contra espera de 2 s: descasamento de 30×.**

**Furo 2 — `this.lockValue` é um `Map` em memória do processo** (linha 12). Se o processo cair entre
adquirir e liberar, o lock só sai pelo TTL de 60 s, e **nenhuma outra instância consegue liberá-lo**,
porque só o processo original conhece o UUID.

**Inconsistência que ninguém notou:** o POST de refresh do CRS vai para `platform.claude.com` com UA
**hardcoded** `claude-cli/1.0.56 (external, cli)` + `Referer: https://claude.ai/` +
`Origin: https://claude.ai` (linhas 313-321) — uma versão de 2025 congelada, que **não acompanha nem o
UA unificado nem o pinning de Stainless**. Dois perfis de identidade para a mesma conta.

### 4.6 Ninguém resolve multi-processo

**better-ccflare #351** (fechada) enumera 7 categorias de estado por processo; o item 5 é literalmente o
mutex de refresh:

> *"Two instances can refresh the same account's OAuth token concurrently. **That is a token-refresh
> race against the provider.**"*

**A resolução foi tornar barulhento, não seguro:** PR #376 (heartbeat em `instance_heartbeats`, tick
5 s, expiry 30 s, `BETTER_CCFLARE_MULTI_INSTANCE=refuse` para falhar duro) + PR #377 (docs). Regra
operacional publicada: **uma instância por banco.**

**E a implementação virou bug encadeado** (`bcf/docs/reports/guard-phantom-heartbeat.md`): o cleanup do
caminho `refuse` **engole falhas de `DELETE`** (só loga aviso). A linha órfã carrega o `instance_id` do
processo anterior, e o filtro é `WHERE instance_id != THIS_INSTANCE_ID` — então o novo processo
**enxerga o próprio cadáver como par vivo e se recusa a subir por 30 s**. Encadeia com #383 (§9.1): o
crash loop gera as órfãs que o cleanup não consegue remover.

### 4.7 A receita para Go

```
sync.Mutex por conta                       ← não singleflight sozinho
  ↓ antes de travar: snapshot do access token
  ↓ adquire
  ↓ RE-COMPARA: token mudou? → retorna sem tocar na rede
  ↓ não mudou (falha transiente do líder)? → respeita cooldown curto
     que o líder carimbou AINDA SEGURANDO a trava
  ↓ força + expirado SOBREPÕE o cooldown
  ↓ rejeição de auth → backoff exponencial 60 s → 30 min
  ↓ transiente → SEM backoff
retorna bool: false = "não renovei, rotacione de conta"

+ fila de persistência separada, que não trava quando um item falha
```

`golang.org/x/sync/singleflight` cobre **apenas** a camada B. Tem `Forget()`, **não tem CAS** — o CAS é
seu.

---

<a id="5"></a>
## 5. A credencial em disco: locks, escrita, merge

### 5.1 O protocolo de lock do Claude Code — semântica exata

Fonte única: `src/claude_swap/claude_locks.py` (187 linhas). Origem: commit `55b21ae` / **PR #167**
(merged), **verificado contra o bundle do Claude Code 2.1.218**, helpers `uKi` (opções) e `CKi`
(aquisição dupla).

> **Os três artefatos são DIRETÓRIOS. A atomicidade do `mkdir` é o mutex** — compatível com o
> `proper-lockfile` do npm, que é o que o Claude Code usa.

| # | Função | Caminho | Staleness |
|---|---|---|---|
| 1 | `oauth_refresh_lock_dir()` | `<config_home>/.oauth_refresh.lock` | **60 s** |
| 2 | `credentials_lock_dir()` | `home.parent / (home.name + ".lock")` → `~/.claude.lock` | **60 s** |
| 3 | `config_lock_dir()` | `<global_config_path> + ".lock"` → `~/.claude.json.lock` | **10 s** |

`config_home` = `CLAUDE_CONFIG_DIR` ou `~/.claude`. O lock 3 segue o caminho legado se
`<config_home>/.config.json` existir.

**Constantes** (`claude_locks.py:46-61`):

```python
CREDENTIALS_STALENESS_S = 60.0   # o CC usa stale: 60000
CONFIG_STALENESS_S      = 10.0
TOUCH_INTERVAL_S        =  3.0   # o CC toca a cada 5000 ms; o cswap toca mais rápido por margem
DEFAULT_TIMEOUT_S       =  9.0   # POR LOCK → claude_credentials_lock tem pior caso ≈ 18 s
```

**Loop de aquisição** (`claude_locks.py:102-129`), ordem exata:

1. `lock_dir.parent.mkdir(parents=True, exist_ok=True)`; `start = time.monotonic()`
2. `os.mkdir(lock_dir)` → sucesso = adquirido, sai do loop
3. `FileExistsError` → **checa o timeout ANTES da staleness**; se `monotonic() - start > timeout` →
   levanta `ClaudeCodeLockTimeout`
4. `os.stat(lock_dir).st_mtime`. `FileNotFoundError` → `continue` **imediato**, sem dormir (o dono
   liberou entre o `mkdir` e o `stat`)
5. Se `time.time() - held_mtime > staleness` → `os.rmdir(lock_dir)`; se o `rmdir` der `OSError`,
   `sleep(0.05)` para não girar quente; `continue`. Perder a corrida `rmdir`/`mkdir` para outro
   pretendente só significa outra volta
6. Senão, `sleep(0.25 + random()*0.25)` — jitter de 250–500 ms — e volta ao passo 2

> ⚠️ **Armadilha:** a staleness usa **`time.time()` (relógio de parede)** enquanto o timeout usa
> **`time.monotonic()`**. Um salto de NTP ou um suspend distorce o julgamento de lock morto.

**Enquanto segurado:** thread daemon fazendo `os.utime(lock_dir)` a cada **3,0 s**, controlada por
`threading.Event`; em `OSError` a thread retorna em silêncio (lock roubado ou removido).

**Liberação** (`claude_locks.py:144-154`): seta o event, `toucher.join(timeout=1.0)`, `os.rmdir`.
`FileNotFoundError` → aviso *"Lock %s vanished while held (taken over as stale?)"*. Outro `OSError` →
aviso. **A liberação nunca levanta exceção.**

**`claude_credentials_lock()`** (`claude_locks.py:157-180`): adquire `.oauth_refresh.lock`
**primeiro**, depois o legado `~/.claude.lock`, ambos a 60 s. Espelha o `CKi` do Claude Code, que em
contenção no legado **libera o primário e retenta** (telemetria
`tengu_oauth_refresh_legacy_lock_contended`). **Espelhar par e ordem é o que impede deadlock
cswap ↔ Claude Code.** Testes: `tests/test_claude_locks.py:134-158`.

**Comportamento do Claude Code sob contenção:** retenta um lock de credenciais segurado **5 vezes** com
sleeps jitterados de 1–2 s antes de desistir (`claude_locks.py:16-17`). Segurar brevemente é totalmente
cooperativo.

**Por que segurar** (`claude_locks.py:19-25`): o refresh do Claude Code lê credenciais → POST → salva,
tudo sob os dois locks de credencial. Um swap dentro dessa janela seria **sobrescrito pelo token
refrescado da conta antiga**, e o backup recém-tirado ficaria com um refresh token pré-rotação. **Sob o
lock, o re-read double-checked do próprio Claude Code vê a credencial trocada (não-expirada) e aborta o
refresh.**

### 5.2 A armadilha de timing dos locks, medida no Windows

PR #210, comentário `a966b0d`. Com orçamento de aquisição de 9,0 s contra staleness de 10,0 s, o runner
Windows gasta > 1 s entre o `os.mkdir` e a primeira tentativa, e **a própria espera envelhece o
diretório até o limiar** — o pretendente **rouba um lock vivo** em vez de recusar.

| Orçamento | Idade do lock ao início | Resultado |
|---:|---:|---|
| 4,5 s | 0,0 s | recusado após 4,5 s |
| 4,5 s | 1,5 s | recusado após 4,5 s |
| 9,0 s | 0,0 s | recusado após 9,0 s |
| **9,0 s** | **1,5 s** | **ROUBADO após 8,8 s** |

> **Regra derivada:** o takeover ocorre **se e somente se** `idade_inicial + timeout > staleness`.
> O timeout por lock precisa de margem folgada contra a staleness, **e o Windows é onde a margem some**.

### 5.3 O lock próprio do claude-swap — eixo separado

`locking.py:FileLock` sobre `<backup_dir>/.lock` (`switcher.py:291`).

| | |
|---|---|
| POSIX | `fcntl.flock(LOCK_EX \| LOCK_NB)` — **advisory** |
| Windows | `msvcrt.locking(fd, LK_NBLCK, 1)` — 1 byte, **MANDATÓRIO** (`locking.py:46-48`) |
| Timeout | 10 s, poll de 0,1 s |
| Reentrância | **NÃO é reentrante** (`switcher.py:846`, `1225-1228`, `1689`) — re-adquirir no mesmo processo trava |
| Erro | `__enter__` levanta `LockError` no timeout |

> **Divergência semântica a tratar explicitamente em Go:** advisory no POSIX, mandatório no Windows.

### 5.4 A ordem de lock, invariante em todo o código

```
FileLock  →  claude_credentials_lock()  →  claude_config_lock()
```

- **Switch completo:** `with FileLock(self.lock_file), claude_credentials_lock(), claude_config_lock():`
  (`switcher.py:5092`). **Nenhuma I/O de rede sob os locks** (`switcher.py:5090`)
- **Refresh do token ativo:** só `FileLock + claude_credentials_lock()` (`switcher.py:2915-2916`); o
  **config lock é estreitado** para envolver apenas a chamada `_write_credentials` (`switcher.py:3175`).
  Razão em `switcher.py:2907-2914`: o Claude Code segura só os locks de credencial durante seu POST, e o
  config lock protege um read-modify-write local com orçamento de retry de ~10 s do lado dele —
  segurá-lo através de um POST lento esgotaria esses retries
- O POST nesse caminho roda **sob os locks**, mas com **`timeout_s = 6.0` explícito**, dentro do
  orçamento de 10 s do `FileLock` de um switch concorrente (`switcher.py:3113-3117`)
- **Perfil de sessão:** `session.py:863` usa `proper_lockfile(<session>/.claude.json.lock)` no splice de
  `mcpServers`, com **re-leitura de ambos os lados após adquirir**, para que um pretendente não
  sobrescreva com seu snapshot pré-lock

### 5.5 Os guardas TOCTOU do refresh travado

`switcher.py:2900-3200`. **Copiar literalmente:**

1. **Sequência do próprio Claude Code:** locks → re-read → decidir → POST → **persistir
   incondicionalmente** → liberar
2. **Dois guardas TOCTOU independentes sob o lock**, porque rotação e switch movem marcadores
   diferentes:
   - **identidade** — `oauthAccount` do `~/.claude.json`, comparando **e-mail *e* `organizationUuid`**
     (dois slots podem compartilhar e-mail em organizações diferentes)
   - **linhagem** — fingerprint do refresh token
3. **Recusar adotar um blob vivo com `accessToken` mas sem `refreshToken`**: um wipe de `invalid_grant`
   do Claude Code esvazia os campos de token mantendo os metadados (observado em **2.1.181**)
4. **Depois do POST a grant está consumida**, então o sucessor **tem** que sobreviver em pelo menos um
   store: tenta backup e live, tolera qualquer um falhar sozinho; se o **live** falhar, retorna
   sentinela `token expired` em vez de servir usage de uma credencial que o Claude Code não consegue usar
5. **Timeout de rede curto sob lock** (6 s), para não estourar o orçamento de aquisição de um switch
   concorrente

**Fingerprint de credencial** (`oauth.py:43-59`):

```python
"sha256:"      + sha256(refreshToken)   # quando há refresh token
                                        # sobrevive à rotação do access token,
                                        # então duas gerações da mesma linhagem comparam iguais
"sha256-full:" + sha256(conteúdo)       # quando não há
```

### 5.6 O merge de `mcpOAuth` — são CINCO chaves, e há uma sexta do lado do slot

Origem: **claude-swap #135** (fechada) — *"Account switch clobbers live MCP OAuth tokens (`mcpOAuth`)
with the target slot's stale snapshot"*, **PR #145** merged (#144 substituída). Código:
`credentials.py:115-198` + `switcher.py:_prepare_credentials_for_activation` (~linha 545). Testes:
`tests/test_switcher.py:7520-7770`.

```python
# credentials.py:125-138
SHARED_CREDENTIAL_KEYS = {
    "mcpOAuth", "mcpOAuthClientConfig", "mcpXaaIdp", "mcpXaaIdpConfig", "pluginSecrets"
}   # integrações OAuth DA MÁQUINA — rotacionam independentemente de qualquer slot;
    # na ativação, a cópia VIVA é a autoritativa

ACCOUNT_CREDENTIAL_KEYS = { "claudeAiOauth", "trustedDeviceToken" }
    # do slot. trustedDeviceToken é enrolado por (dispositivo, conta)
    # e re-enrolado a cada /login
```

**O merge** (`merge_shared_credential_fields`, `credentials.py:168-198`):

```python
composed = {k: v for k, v in target.items() if k not in SHARED_CREDENTIAL_KEYS}
composed.update(shared_fields)   # shared_fields vem da credencial VIVA
```

Ou seja: o slot alvo fornece **tudo exceto** as cinco chaves compartilhadas; a credencial viva fornece
**as cinco, presença *e* ausência** — uma chave compartilhada que a máquina não tem mais **não é
ressuscitada** do snapshot do slot.

**Casos de escape:**

- `shared_credential_fields(live)` retorna `None` se a credencial viva não for um objeto JSON de
  credencial (ausente, malformada, ou uma API key `sk-ant-api…` crua) → o blob armazenado é ativado
  **verbatim, sem alteração** (`switcher.py:558-566`)
- `merge_shared_credential_fields` devolve o target intocado se o target não for objeto JSON com
  `claudeAiOauth` — API keys gerenciadas e formatos legados opacos permanecem ativáveis literalmente
- **Chaves-irmãs desconhecidas ficam com o slot (fail-safe)**, mas com log em nível debug
  (*"a newer Claude Code?"*), para que uma chave compartilhada nova seja notada em vez de reintroduzir o
  bug silenciosamente (`credentials.py:154-166`)

**Racional** (`credentials.py:115-122`): restaurar uma chave compartilhada velha apenas re-pede
autenticação; carregar um campo vivo **ligado à conta** através de um switch apresentaria a credencial
de uma conta sob outra.

**O clauth protege `mcpOAuth` estruturalmente, não por caso especial:** ele nunca reescreve o arquivo
vivo campo a campo — ou substitui inteiro por um store, ou adota inteiro. As menções no código
(`src/claude.rs:271`, `:363`, `src/keychain.rs:147`) são guardas contra *apagar* o arquivo vivo (o que
levaria o `mcpOAuth` junto) e contra ler o registro macOS `-a "unknown"`, **que guarda `mcpOAuth` e não
o login**.

### 5.7 O hot-reload: mtime é o gatilho

`credentials.py:692-700`:

> *"Claude Code invalidates its memoized OAuth token only when this file's **mtime changes** or the file
> is absent."*

Confirmado pelo mantenedor em #47 e #37 (*"Windows and Linux actually don't even need to restart the
extension"*) e em `README:202`. **`os.replace` bumpa o mtime mesmo com conteúdo idêntico.**

### 5.8 O Claude Code SUBSTITUI o arquivo, não escreve através dele

clauth **#9** (fechada, rejeitando hardlinks): o Claude Code **não escreve através** do caminho — ele
faz **unlink + escrita nova, com inode novo**, tanto no re-login quanto no espelho do Keychain.
Hardlink foi rejeitado justamente porque **um symlink clobbado é visível e readotável, enquanto um
hardlink quebrado para de rastrear em silêncio**.

**Consequência para qualquer observador de arquivo** (`src/watchdog.rs` + `src/runtime.rs:2607`):

> **Observe o diretório pai, nunca o arquivo.** Todo publish é `rename(2)`, que desfaz o link do inode
> observado; o inotify então derruba o watch (`IN_DELETE_SELF` / `IN_IGNORED`) sem nada rearmar —
> **um watch de arquivo sobrevive a exatamente uma escrita**.

**Como saber que a escrita terminou:** parseie e **pule se `claudeAiOauth` for `None`` — `{}`
desserializa sem erro porque o campo é opcional, então **exigir presença é o teste de "escrita do Claude
Code concluída"**.

**Quem vence quando os dois lados divergem** (`resolve_credential_winner`, `:2702`):

> **mtime é o sinal primário; `expires_at` só desempata.**
>
> Racional documentado: *expiry é propriedade do token, não de qual login o usuário fez por último* — um
> rotate-all forçado carimbaria um `expires_at` marginalmente maior e **descartaria em silêncio o login
> fresco do Claude Code**, queimando a cadeia dele.

**Exceção:** se a fonte de instalação é `session-token.json` (o mint estático de ~1 ano do
`claude setup-token`), **um runtime divergente nunca é adotado** — mantém o canônico e relinka.

**Timings de produção do clauth:** debounce 200 ms · cooldown 500 ms medido **do fim** do último
reconcile (senão o reconcile se re-dispara sozinho, porque escreve dentro do diretório observado) ·
fallback 30 s. No modo sem symlink, espelho byte a byte com poll de **1 s** — e o comentário diz o
porquê do 1 s: *cada segundo a mais é outra janela em que um 401 poderia revogar uma cadeia já
rotacionada*.

**Recusa na instalação** (`src/claude.rs:445`, sob o state lock): se o caminho vivo é arquivo regular e
os bytes **diferem** do alvo:

```
bail!("refusing to replace .credentials.json: live file differs from profile '{name}'; resolve in TUI first")
```

**Nunca sobrescreve às cegas.**

**Classificação que tolera o clobber** (`src/claude.rs:212`, `classify_link_at`): se não é symlink,
**não** chama de divergência — compara o **access token** OAuth do arquivo vivo contra o armazenado.
Igual → considerado ligado. Foi o fix do PR #4 (o macOS pedia "credenciais não capturadas" a cada
switch). `live_login_is_stored` (`:318`) formaliza os dois lados: metade **estrutural** (symlink no slot
vivo é do clauth por construção) + metade **por conteúdo** (token igual a um dos stores) — e o
comentário diz que **a metade de conteúdo é o que carrega o Windows**, onde o slot vivo é sempre cópia.

### 5.9 A escrita atômica falha 44 % das vezes no Windows

**claude-swap PR #158.** 4000 ciclos de `tmpfile → replace` num diretório escaneado pelo Defender:

| | |
|---|---|
| **Falhas** | **1779 de 4000 (~44 %)** |
| Códigos | 5× `ERROR_ACCESS_DENIED` · 32× `ERROR_SHARING_VIOLATION` · 33× `ERROR_LOCK_VIOLATION` |
| Latência de pior caso | 33 ms |
| Correlação | com carga da máquina |

**Correção** (`fsutil.py:22-58`, `replace_with_retry`): 10 tentativas, backoff de 2 ms dobrando até teto
de 250 ms, **só no win32**; erros genuínos (source ausente, cross-device) sobem na primeira tentativa.
Commit de follow-up `c6ce266` estendeu à transferência.

> **Ainda aberto lá:** os `os.replace` de **diretórios** em `switcher.py` não foram cobertos (PR #158,
> "Deliberately out of scope"). `os.Rename` do Go tem exatamente o mesmo problema.

### 5.10 `~/.claude.json` é armadilha nas duas direções

- **Campos voláteis quebram identidade por hash de arquivo inteiro.** `changelogLastFetched` é reescrito
  a cada sessão (caam #11 / #13). Fix `c4d61bc`: passar a hashear **só `oauthAccount` / `userID` + os
  tokens**
- **Um bloco `oauthAccount` em cache faz o Claude Code reportar a conta errada *depois* de um switch
  correto** (clauth #17). Fix `f3b754a`: **apagar o bloco a cada switch** para o CC re-derivar
- **claude-swap #43:** trocar só o token não bastava — a extensão lê `oauthAccount` de `~/.claude.json`,
  viu divergência e **abriu a tela de login, revertendo para o slot anterior**. A resposta atual do
  cswap é emendar o bloco `oauthAccount` no `~/.claude.json` (`switcher.py:5227` e `5483`)
  **sob `claude_config_lock()`**. Para Windows + VSCode isso é obrigatório: **credencial e identidade no
  mesmo passo travado**
- **Em Claude Code v2.1.81, `~/.claude/.credentials.json` pode não existir** — a autenticação mora no
  `~/.claude.json`, que é "opcional" (relator do caam #11)
- **caam #16:** `.credentials.lock` **tem de ser arquivo real por perfil** — symlinká-lo faz duas
  sessões Claude fazerem flock no mesmo caminho e serializarem, matando o propósito. E `.claude.json`
  **tem de ser real** porque o Claude Code o reescreve a cada execução

### 5.11 Os buracos abertos do claude-swap que vale herdar resolvidos

| Issue | O que ninguém resolveu | O que fazer no dia 1 |
|---|---|---|
| **#218** (aberta) | **Strike de token morto sem saída**, node-local e ligado ao fingerprint. Dois nós com credencial byte-idêntica deram veredictos opostos. O nó condenador não recupera: o strike só solta em mudança de fingerprint, fingerprint só muda em refresh, e um slot com strike nunca refresca. `cswap import --force` de uma cópia boa **não** limpou. Só re-login quebrou — e isso rotaciona a linhagem que os outros nós usavam | **Verbo explícito de limpar strike.** Strike com TTL e re-teste, nunca permanente; import do operador anula |
| **#187** (aberta) | O perfil de sessão detém uma geração de refresh **mais nova** que o backup (o claude rotaciona dentro do perfil sem sincronizar de volta). Na expiração sem processo vivo o coletor cai no backup, esse refresh velho retorna `invalid_grant`, e a conta é marcada morta **sem que a linhagem do perfil tenha sido testada** | Registrar **qual store detém a linhagem mais nova**; nunca condenar a linhagem A com evidência do store B |
| **#217** + **#206** + **#161** (todas abertas) | O slot ativo é sondado com a credencial "viva"; quando o ativo é um perfil `CLAUDE_CONFIG_DIR`, isso resolve para o token do perfil **default** — a quota de uma conta é exibida e decidida sob o nome de outra. **Medido: 10 %/25 % mostrados para o slot 3 eram do slot 1; o real era 22 %/9 %.** O guarda de lockstep não disparou porque os `resets_at` diferiam por microssegundos. E #206 é o lado da escrita: `switch` grava no Keychain do perfil default e no arquivo-semente do perfil de sessão — *"when either side later refreshes, the OAuth rotation invalidates the other's copy"* | Resolver credencial por perfil **na leitura e na escrita**; validar toda amostra contra `email + organizationUuid` do slot e **descartar divergentes** |
| **#208** (aberta) | Valor congelado por 429 é consumido como medição exata; a conta ativa a 96 % **nunca dispara o threshold** | **Anexar idade e confiança** a qualquer valor usado num teste de limiar. Um lower bound monótono é seguro para "é um bom alvo?" e **inseguro** para "devo sair daqui?" |
| **#220** (aberta) | O limitador de `/api/oauth/usage` chaveia na **conta**, não em (token × UA) | Não planejar orçamento de polling como per-token; ter um `refresh` manual que ignora planos e TTL |
| **#165** (aberta) | Sem recuperação explícita para token expirado sob posse de um processo vivo | Verbo `recover` que **pede ao próprio dono que refresque**, com re-leitura e checagem de identidade depois |
| **#90** (aberta) | Sem supervisão como serviço. **No Windows é Task Scheduler, e nada existe** | Instalador de serviço desde o início |
| **#107** | Sem `login` próprio; ainda exige a dança logout/login/add | Um coordenador que faz o OAuth de navegador sozinho elimina a dança **e o risco de #117** |
| **#194** | Contas com headroom de extra-usage tratadas como esgotadas | Modelar extra-usage como **alvo de último recurso**, não como exaustão |
| **#157** (fechada, PR #160) | O claim cross-process de 10 s (`lastAttemptAt`) era **mais curto que o caminho que protegia** (5 s usage + 10 s refresh + 5 s retry, mais stagger de 250 ms/conta). Dois coletores corriam para a mesma linha | Correção deles, copiável: lease separado `claimUntil` de **90 s** + **`claimId` aleatório como fencing token**; aceitar resultado só se **identidade do slot E claimId** ainda casarem **sob o file lock**; commit atômico de medição + próximo plano; limpar o lease em sucesso, falha **e** sentinela; **revogar o claim quando as credenciais são refrescadas** |
| **#117** / PR #121 | O backup no momento do switch pode capturar a conta **errada** quando uma sessão viva escreve seu token no meio | Checagem de ownership que **falha aberta** quando não consegue verificar |
| **#95** | Mesma conta em vários PCs + sessões longas hibernadas + switches "2 → 2" repetidos, cada um logando "Backed up / Wrote / Updated" | Um **self-switch que re-faz backup** é exatamente a forma de envenenamento de slot de #79/#117 — detectar e virar no-op |
| **#96**, **#105**, **#192** (fechadas) | usage congela quando o claude rotaciona dentro do perfil · contas com refresh morto congelavam e retentavam para sempre sem sinal de "re-login needed" · itens de sessão compartilhados apontando para caminho não resolvido, e a **escrita atômica de um salto só do Claude Code destacou silenciosamente settings gerenciados por dotfiles** | — |

---

<a id="6"></a>
## 6. Windows

### 6.1 Onde mora a credencial — resolvido, e do melhor jeito possível

`credentials.py:635-690` (`_write_oauth_credentials`), comentário literal: *"Linux/WSL/Windows always
write the file"*. Caminho em `paths.py:80-82`:

```
<CLAUDE_CONFIG_DIR ou %USERPROFILE%>\.claude\.credentials.json
```

- **DPAPI: nada.** Grep por `DPAPI|CryptProtectData|win32security|icacls|ACL` no claude-swap retorna
  zero
- **Credential Manager: tentado e abandonado.** Issue #45 — `CredWrite` falha com **erro 1783** ("The
  stub received bad data") porque o Credential Manager guarda em **UTF-16** e o limite é ~2500 **bytes**
  = ~1250 caracteres; um `.credentials.json` de 1510 caracteres = **3020 bytes** e estoura. Migrado para
  arquivos base64 `.enc` em **PR #46 / v0.11.0**; migração write→verify→delete em
  `migrations.py:133-260` (`migrate_windows_keyring_to_files`)
- **Assimetria fácil de errar:** `paths.py:42-53` → `%USERPROFILE%\.claude.json` — na **home**, não
  dentro de `.claude\`. **Exceto** se `<config_home>\.config.json` existir (legado tem precedência)
- Raiz de backup do cswap no Windows: `~/.claude-swap-backup`, **sem XDG** (`paths.py:90-108`)

### 6.2 O buraco que ninguém fechou: permissões

**No claude-swap, *todo* `os.chmod(0o600)` está atrás de `if sys.platform != "win32"`** — nove lugares:
`credentials.py:471,487` · `session.py:591,596,614` · `mappings.py:123,132` · `settings.py:470,479` ·
`migrations.py:92` · `transfer.py:119`. O arquivo herda a ACL do diretório pai e nada mais.

**No clauth, `.mode(0o600)` e `mkdir_700` são `#[cfg(unix)]`**; no Windows degradam para
`std::fs::write` + rename **sem nenhuma restrição de ACL**. O README deles é preciso ao dizer "0600
permissions **on Unix**".

> **Oportunidade concreta:** DACL restrita ao SID do usuário, e/ou DPAPI (`CryptProtectData`) para o
> cofre em repouso. Seria o **primeiro projeto do levantamento** a fazer isso.

### 6.3 O `claude` no Windows é um shim, e três projetos tropeçaram nisso

| Projeto | Sintoma | Solução |
|---|---|---|
| claude-swap | `subprocess` com `"claude"` puro não resolve — **PATHEXT não é aplicado** | `shutil.which` (`session.py:644`, issue #54 / v0.13.1) |
| clauth | `Command::new` do Rust idem — *"npm installs `claude` as a `.cmd` shim that Rust's bare `Command::new` can't resolve (no PATHEXT search)"* | crate `which`, **preferindo o candidato `.exe`** (`Cargo.toml` `[target.'cfg(windows)'.dependencies]`, uso em `src/runtime.rs:2060-2076`) |
| ccs | `escapeShellArg` emitia aspas de **PowerShell**, mas `spawn(shell: true)` usa **cmd.exe** → `claude.cmd` nunca subia | issue **#465**, regressão da v7.36.0 |

> Em Go, `exec.LookPath` considera PATHEXT no Windows — **mas confirme antes de confiar**, e prefira
> resolver o caminho absoluto uma vez em vez de passar o nome cru para cada spawn.

### 6.4 Abrir o navegador para o login OAuth — a armadilha mais cara

`src/platform.rs` do clauth usa **`rundll32 url.dll,FileProtocolHandler`, e não `cmd /C start`**.
Comentário verificado em máquina Windows real:

> `cmd.exe` **re-tokeniza a linha de comando**, então cada `&` na query string quebra a URL em comandos
> separados (a biblioteca padrão só cita argumentos que contenham espaço, tab ou aspa), e os `%xx` do
> percent-encoding **correm risco de expansão de variável mesmo entre aspas**.

**Isso é diretamente o fluxo de login OAuth no Windows** — a URL de autorização é cheia de `&` e `%`.

Para comparação, o teamclaude usa apenas `start` vs `open`/`xdg-open` (`src/oauth.js:427`), sem essa
proteção.

### 6.5 Symlinks, junctions e o `rmtree` que destrói o alvo

- **Symlink no Windows exige Developer Mode ou o privilégio `SeCreateSymbolicLink`.** O ccs falhava sem
  ele e **`ccs sync` reportava sucesso com 0 de 3 instalados** (issue #45)
- **O clauth decide por probe em tempo de execução, não por `#ifdef`** (`detect_link_mode`,
  `src/runtime.rs:2108`): escreve `.clauth-probe-target`, tenta `symlink_file` para
  `.clauth-probe-link`, e qualquer falha cai para o modo de cópia. Consequências no modo cópia: a árvore
  vira `copy_tree`; o sufixo de sessão some e **todas as sessões do perfil compartilham uma árvore só**;
  troca de credencial por sessão é **recusada estruturalmente** (`SwapUnsupported::SharedRuntimeTree`,
  `src/runtime.rs:920`); e o reconcile vira espelho byte a byte de 1 s
- `create_symlink` do clauth tenta `symlink_file` e **cai para `std::fs::copy`** (`src/claude.rs:425`)
- **Junctions são invisíveis para `islink()`** — claude-swap PR #159 (aberto): junction é um reparse
  point que `os.path.islink()` reporta como `False`, então **`shutil.rmtree` recursa *através* dele e
  apagaria o `~/.claude/projects` real**. Exige `_is_reparse_link()` + `safe_rmtree()`
- O ccs usa **junction** para symlinks no Windows (`src/management/shared-manager/symlink-helpers.ts:76`)

> **Em Go: checar `FILE_ATTRIBUTE_REPARSE_POINT` antes de qualquer remoção recursiva.**

### 6.6 Encoding de console — dois crashes duros

- **claude-swap #12:** `UnicodeDecodeError` lendo `.claude.json` — `Path.read_text()` sem encoding usa a
  ANSI code page (cp1252)
- **claude-swap #113:** `UnicodeEncodeError` escrevendo `●`, `→`, `├─└` em console cp1252. **O pior caso
  crasheia *depois* do movimento destrutivo de slot em `add_account`, deixando o cofre parcialmente
  migrado.** Corrigido pelo PR #114: reconfigurar stdout/stderr para UTF-8 no início do `main()`

### 6.7 Locks e liveness de processo

| | |
|---|---|
| **claude-swap** | `msvcrt.locking(fd, LK_NBLCK, 1)` — 1 byte, **mandatório**. Liveness de PID via `OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION=0x1000)` + `CloseHandle` (`process_detection.py:73-86`). Normalização de path como chave: `os.path.normcase` (`mappings.py:29-38`) |
| **caam** | `internal/health/lock_windows.go` é um **no-op que retorna `nil`** — comentário literal: *"No-op for Windows to allow compilation without complex syscall logic"*. **Nenhuma serialização entre processos.** E `isProcessAlive` **sempre retorna `false`** (`internal/signals/process_windows.go`), com o comentário *"treat as unknown/dead so stale pid files do not block startup"* — **dois daemons podem rodar simultâneos** |
| **clauth** | ciente de que os locks do Windows são **mandatórios** (`LockFileEx`), o que muda como o próprio arquivo de lock é tratado (`src/daemon/mod.rs:69`) |

### 6.8 CI e distribuição

| Projeto | Runner Windows no CI? | Distribuição |
|---|---|---|
| **claude-swap** | ✅ **sim** — `.github/workflows/ci.yml`, job `test-windows`; ~1545 testes passam, 41 pulados (contra 3 no Linux) | — |
| **caam** | ❌ só cross-build `GOOS=windows GOARCH=amd64` (arm64 excluído), `.github/workflows/ci.yml:153-179`. **Só é possível porque não há cgo** (`modernc.org/sqlite`) | `caam_<version>_windows_amd64.zip`, Scoop documentado. Issue #26: o README apontava para um nome que a release nunca publicou |
| **better-ccflare** | ❌ todos os jobs em `ubuntu-latest`; o `.exe` sai de cross-compile do Bun (`release.yml:383`) | **`.exe` assinado com Authenticode via SignPath** (`.signpath/artifact-configuration.xml`) — só o PE; ELF/Mach-O passam sem assinatura. **Sem fricção de SmartScreen** |
| **CC-Router** | ✅ `windows-latest`, Node 20 e 22 (`.github/workflows/ci.yml:17`) — build, type-check, testes e smoke da CLI | — |
| **teamclaude** | ❌ nenhum | `serviceKind()` devolve `null` no Windows; instalar serviço retorna `{ok: false, error: 'No service integration for win32'}`. **PR #153 exclui Windows explicitamente** |
| **tcr** | ❌ **nenhum target `*-pc-windows-*`** em `dist-workspace.toml`. O passo "enable windows longpaths" em `release.yml:116` é boilerplate do cargo-dist, **não** significa artefato Windows | — |
| **CRS** | ❌ **zero** arquivos `.bat`/`.ps1`/`.cmd`. `package.json` chama bash direto. `scripts/manage.js` e `cli/index.js` **não têm nenhuma checagem de `process.platform`**. Redis é dependência dura | — |
| **CliGate** | **Windows é plataforma primária** — `electron-builder --win`, `CliGate.Setup.<ver>.exe` em todo release, 22 referências a `win32`. Controle de desktop é **exclusivo de Windows** (agente Python com `uiautomation`/`ctypes.user32`; macOS é stub e o helper Swift *"foi escrito às cegas no Windows, nunca compilado"*). **Sem Dockerfile** | — |

### 6.9 Interceptação no Windows custa um driver de kernel

O **CC-Router** é o único com interceptação real: chave Run do registro
`HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, valor `CC-Router-Interceptor`
(`src/interceptor/mitmproxy-manager.ts:38-39, 580-620`), lançando `mitmdump --mode local:Claude.exe`.

**Escopo por processo no Windows é WinDivert — um driver de kernel WFP** (comentário `:10`), que exige
**instalação de driver e elevação de admin** (`:172`: *"sudo on macOS/Linux, admin on Windows"*). CA via
`certutil` (`:189-190`). E `cc-router service` **não** tem serviço nativo — aponta para `pm2-installer`.

> **É o MITM com escopo de processo que força o driver.** Escrever o arquivo de credencial não precisa
> de nada disso.

### 6.10 Hooks de shell no Windows

Do `claude-code-profiles` (`claude-profile-init.ps1:318-338`):

| Shell | Mecanismo |
|---|---|
| **PowerShell 6+** | `$ExecutionContext.InvokeCommand.LocationChangedAction` — hook real de mudança de diretório, encadeado a qualquer handler anterior |
| **Windows PowerShell 5.1** | não tem esse hook → **embrulha `function global:prompt`**, guardando `$Script:CPPrevPrompt` e chamando-o |
| **cmd.exe** | ❌ **sem hook de `cd` e sem wrapper transparente** — exige `call claude-profile.cmd`; o modo automático está documentado como "not on cmd.exe" |

Guardado por `$Script:CPLocationHookInstalled` para que re-dot-sourcing não encadeie o handler nele
mesmo. `Invoke-CPAutoSwitch` (`265-312`) curto-circuita quando o diretório não mudou (o que também
limita os avisos a 1 por entrada de diretório, não 1 por prompt), **ignora providers não-FileSystem**
(`Registry:`, `Cert:`), e está todo em try/catch — *"Never let auto-switching break the prompt"*.

Caminhos: instalação em `%LOCALAPPDATA%\claude-profile`, profiles em `%LOCALAPPDATA%\claude-profiles\`.
**Git Bash/MSYS2 compartilha o mesmo diretório** e converte com `cygpath -w` antes de entregar ao
`claude.exe` nativo (issue #3, fechada).

Precedência (`ps1:276`): `use` explícito ganha de `.claude-profile` —
`if ($env:CLAUDE_CONFIG_DIR -and ($env:CLAUDE_CONFIG_DIR -ne $env:CLAUDE_PROFILE_AUTO_SET)) { return }`.
`CLAUDE_PROFILE_AUTO_SET` é **variável de ambiente, não de script**, de propósito: para que shells
aninhados saibam se o valor veio de auto-switch ou de escolha explícita. Validação de nome:
`^[A-Za-z0-9_-]+$` (`ps1:293`).

### 6.11 `ccs env` no PowerShell

`src/commands/env-command.ts`: `type ShellType = 'bash' | 'fish' | 'powershell'`; entradas aceitas
`auto|bash|zsh|fish|powershell` (`zsh` é remapeado para `bash`). `detectShell()` (`27-35`):

```ts
if (shell.includes('pwsh') || process.platform === 'win32') return 'powershell'
```

**Auto-seleciona PowerShell em win32, sem precisar de flag.** O ramo powershell emite
`$env:KEY = 'value'`, escapando `'` → `''`.

**Pegadinha:** todos os exemplos do help usam `eval $(ccs env ...)`, que é bash. Em PowerShell seria
`ccs env x --shell powershell | Invoke-Expression` — e isso **não está documentado em lugar nenhum**.

### 6.12 Outras armadilhas de Windows, uma linha cada

- **better-ccflare #63:** `npm i -g` gera `.cmd` com barra dupla (`nodejs\\node_modules`); causa é bug do
  npm (`npm/cli#969`), não do projeto. Workaround: `npx`, `.exe` pré-compilado, ou `bun install -g`
- **better-ccflare #44:** `--add-account` falha **em silêncio** por duas causas independentes — um
  adapter falso que devolve string vazia quando `--mode` é passado, e **`prompt()` não funcionar em
  binário compilado**. O segundo é problema de **binário**, não de sistema operacional, e reaparece em
  Windows nativo
- **ccs #85:** `ccs update` falha no PowerShell · **#871:** detecção do Codex prefere `codex.cmd`, exige
  `CCS_CODEX_PATH=codex.ps1` · **#990:** a v7.69.1 reescrevia `args` de MCP como string TOML via wrapper
  PowerShell
- **claude-swap #44** (`styris-ame`, Win 11): switch para conta 1 + `claude --resume` de uma sessão da
  conta 2 → `Please run /login · API Error: 401`. **Nunca reproduzido pelo mantenedor; fechada sem
  correção**
- **claude-swap `session.py:468-472`:** `os.exec*` desanexa do console de forma confusa no Windows — o
  cswap permanece como processo pai
- **caam:** PTY é stub `ErrNotSupported` (`internal/pty/controller_windows.go`) — **ConPTY nunca
  implementado**, então `caam run`/`exec` com auto-handoff, monitor e login em lote são **inertes**.
  Sinais: só `os.Interrupt`. `getSysProcAttr()` devolve struct vazio, com comentário admitindo que não há
  equivalente. Detecção de daemon do Codex explicitamente "unsupported"
- **better-ccflare `retry.ts:85-93`:** fallback de sleep síncrono usa
  `spawnSync("timeout", ["/t N"], {shell: true})` em win32

### 6.13 O que existe de tray/UI em Windows hoje

**claude-swap #215:** protótipo de tray em **PowerShell 5.1 + WinForms** (`dosxnjos/claude-usage-tray`),
**estritamente read-only**, que delega o switch ao `cswap`. O próprio autor removeu sua lógica de
switch, com a frase que resume o anti-padrão nº 3 do [R6](06-handoff-e-brief-do-projeto.md):

> *"Two engines over the same credentials is a race."*

Também existe `countzero/windows_switch_claude_account` (script PowerShell standalone, citado em #38) e
`John1106John/teamclaude-vscode-windows` (PowerShell, 2026-07-27, zero estrelas, não afiliado).

### 6.14 A extensão do VSCode e `CLAUDE_CONFIG_DIR` — issue #30538, aberta

Criada 2026-03-03, labels `bug` / `platform:macos` / `area:ide` / `platform:vscode`. **Último comentário
2026-06-19, sem resposta de mantenedor.**

Causa-raiz traçada por `pasrom` no `extension.js` minificado (extensão 2.1.70, comentário de
2026-03-06):

```js
IG() = process.env.CLAUDE_CONFIG_DIR ?? path.join(os.homedir(), ".claude")
```

**A extensão lê a variável corretamente.** O problema é que o **processo do extension host nunca a
recebe**:

- `terminal.integrated.env.*` só alcança processos de terminal
- `claudeCode.claudeProcessWrapper` só vale ao spawnar a CLI
- `claudeCode.environmentVariables` **não** propaga para o `process.env` do host

**Resultado:** o `claude` spawnado roda no config dir certo, mas **session picker, `settings.json`,
persistência de MCP/plugins, file history e plans todos leem `~/.claude`**.

**Confirmação específica de Windows** — `kdsrc`, extensão 2.1.178 e depois 2.1.181 (2026-06-19): no
Windows 11 o `claudeCode.environmentVariables` **alcança a CLI spawnada** (verificado com
`--user-data-dir` descartável e sem variável no ambiente), mas a metade do host continua reproduzindo:
*"older sessions open empty and plugins/MCP don't persist across sessions."* Ele escreveu uma extensão
pequena que injeta o config dir no host e **confirmou que resolve** — a correção seria uma única
configuração (`claudeCode.configDir`) lida pelos dois lados. `wildan2711` (Windows 11 + WSL) confirma o
mesmo.

**Único workaround que funciona:** lançar o VS Code de um shell com a variável exportada **e sem outra
instância do VS Code já aberta** (senão o launch se funde à instância existente e herda o ambiente
dela). `Piotr1215` acrescenta que `~/.claude/plugins/` também é hardcoded, afetando
`installed_plugins.json`.

Relacionadas: #4739 (travada — `/ide` falha com `CLAUDE_CONFIG_DIR` setado), #12719, #13840, #261
(adicionou o suporte na CLI), #24963.

> **Decisão que sai daí, e é firme:** o kyōmei **escreve e troca `~/.claude/.credentials.json` no
> caminho padrão**. Isolamento por config dir é apenas meio real dentro do VSCode, que é o alvo.

---

<a id="7"></a>
## 7. Autenticação e distribuição

### 7.1 O modo remoto do better-ccflare — o parente mais próximo do nosso desenho

**Onde a credencial fica:** em **texto claro no banco**.
`accounts.refresh_token TEXT / access_token TEXT / api_key TEXT`
(`bcf/packages/database/src/migrations.ts:116-118`). A única criptografia em repouso do projeto é
`PAYLOAD_ENCRYPTION_KEY` (AES-256-GCM), e ela cobre **payloads de requisição/resposta**, não credenciais
(`payload-encryption.ts:4-12`).

> **Quem lê o arquivo SQLite tem todos os refresh tokens.**

**Como o cliente autentica:** `ANTHROPIC_BASE_URL=https://servidor:8080` + `ANTHROPIC_AUTH_TOKEN=btr-…`
(`bcf/README.md:338-374`, Option 3). A chave é extraída de `x-api-key` ou `Authorization: Bearer`
(`extract-api-key.ts`). **Não há handshake, nonce, nem binding a máquina — é bearer puro.**

**Formato da chave `btr-`** (`bcf/packages/types/src/api-key.ts:88-95`):

```
randomBytes(32) → base64url → remove não-alfanuméricos → substring(0,32) → prefixo "btr-"
= 36 caracteres, ~190 bits
```

Armazenada como `scrypt(key, salt16B, 64B)` no formato `salt:hash`, comparada com `timingSafeEqual`
(`:97-125`).

> ⚠️ **`prefixLast8`** — os 8 últimos caracteres da chave — fica **em texto claro no banco**, usado como
> pré-filtro para evitar scrypt em chaves que não batem. **É exposto em toda resposta da API de
> listagem.** Reduz o espaço de busca de uma chave parcialmente vazada.

**Papéis:** `admin | api-only` (`api-key.ts:4`). `api-only` só alcança `/v1/*` e `/messages/*`;
`/api/debug/*` é admin-only **porque heap snapshots contêm segredos**.

### 7.2 As três falhas de autenticação, todas em `auth-service.ts`

**(1) A autenticação é implícita e reversível por acidente.**

```
isAuthenticationEnabled() = countActiveApiKeys() > 0
```

> Desabilitar ou apagar a última chave **não tranca a porta — remove a porta.** O servidor volta a
> aceitar qualquer requisição sem chave.

**(2) Corrida de confiança no bootstrap.** `POST /api/api-keys` é **isento de autenticação enquanto não
existir nenhuma chave** (`auth-service.ts:360-366`), e o handler **aceita `role: "admin"` no corpo da
requisição** (`handlers/api-keys.ts:39-54`). Quem alcançar a porta antes do operador criar a primeira
chave **cunha uma chave de administrador**.

**(3) Sem throttle de força bruta.** Nenhum contador de tentativas em `auth-service.ts` nem em
`handlers/api-keys.ts`.

**Pin de certificado: não existe.** Nenhuma referência a fingerprint/pinning no código. O caminho
self-signed é instalar a CA no cliente + `NODE_OPTIONS="--use-system-ca"` (`README:~440-470`). O único
`rejectUnauthorized: false` está no self-loop de keepalive, restrito a
`localhost/127.0.0.1/::1` (`cache-keepalive-scheduler.ts:170-177`).

**Revogação é imediata:** `getActiveApiKeys()` vai ao banco a cada requisição, **sem cache**
(`database-operations.ts:1756`). O preço é **1 scrypt por requisição proxiada** — **19,1 ms medidos** na
máquina do agente (a documentação afirma "< 10 ms"; **não bate**).

**Segredos internos fora de banda** (fix parcial da #216): `x-better-ccflare-internal-probe-secret`
(por processo, marca auto-refresh/keepalive) e `x-better-ccflare-local-control-secret` (persistido na
config, para o CLI notificar o próprio servidor). **Ambos falham fechado.** Token SSE de logs: 32 bytes
hex, TTL 60 s, **uso único** (`mintLogsStreamToken`).

**Lacuna para o nosso caso:** **#232** (aberta) — **não há como amarrar uma chave a um subconjunto de
contas**. Uma chave alcança o pool inteiro.

### 7.3 O modelo do clankermux — o que não copiar

`cm/packages/http-api/src/services/auth-service.ts` tem **118 linhas contra 400+ do pai**. A política
inteira:

```
/health            → público
/api/*             → PÚBLICO      ← toda a API de gestão, sem autenticação
/v1/*, /messages/* → api_key
resto              → público
```

Comentário explícito no código: *"The management surface (`/api/*`, `/health`) is unauthenticated —
trust boundary is 'can you reach the port.'"* **Papéis `admin`/`api-only` foram eliminados.**

Para 3–10 pessoas com acesso remoto, isso significa que **qualquer portador de chave — e qualquer um que
alcance a porta — administra contas**.

**Regressão de latência junto:** removeu o pré-filtro `prefixLast8`, então `validateApiKey` roda scrypt
contra **cada** chave ativa até casar. A 19,1 ms por scrypt, 10 usuários = **até 190 ms de autenticação
por requisição**.

> **Para nós isso é irrelevante e até bom:** o crachá é buscado 3 a 5 vezes por dia por máquina, não a
> cada requisição. Scrypt caro é aceitável — e desejável.

### 7.4 A origem do fork, e o que ele consolidou

O clankermux nasceu de uma **discordância documentada**: `d4rken` abriu a issue **#216** do
better-ccflare (*"Enabling API keys breaks internal ccflare routines"*), propondo colapsar o modelo de
autenticação; `tombii` discordou de abrir o dashboard. O README do fork fecha: *"After 30+ upstream PRs
I decided to have my own bespoke solution."*

**Repo correto: `d4rken/clankermux`** (6 estrelas, CalVer `2026.8.16`, push 2026-08-06, muito ativo).
`nuromancer/clankermux` é espelho parado (2026-07-24). Sem issues, 3 PRs, **zero releases**.

**"Menos estratégias" não é menos capacidade — é consolidação.** `StrategyName` caiu de 4 para 2
(`Session`, `LeastUsed`), e `session-affinity.ts` / `session-drain-soonest.ts` foram **deletados**. Mas a
lógica migrou para dentro de `cm/packages/load-balancer/src/strategies/index.ts` como comportamento
**incondicional**:

- seleção FEFO com `CAPACITY_BUCKET { HARVEST=0, UNKNOWN=1, NEAR_LIMIT=2 }`
- afinidade por projeto com `AFFINITY_REASSIGN_MIN_COOLDOWN_MS = 15 min` — **abaixo disso trata como
  throttle transitório e preserva o prompt cache**
- `MAX_AFFINITY_ENTRIES = 10_000`

> **O pai deixa você escolher a política; o fork escolheu uma e a embutiu.**

**Amputações:** `apps/cli`, `packages/cli-commands`, `packages/agents`. Sem CLI, sem Docker, sem
binários. Instalação = `git clone` + `bun install` + `bun run build` + systemd (`cm/deploy/systemd/`,
com `hardening.conf` e `stop-timeout.conf`) + **Caddy opcional na frente para segurar conexões novas
enquanto streams drenam entre restarts** (`cm/deploy/caddy/`). **Mantém compatibilidade:** prefixo
`btr-`, variáveis `BETTER_CCFLARE_*` e header `x-better-ccflare-account-id`.

### 7.5 O CliGate, como contraexemplo de segurança

Processo Node único (Express, porta 8081) que guarda refresh tokens de ChatGPT/Codex, Claude e
Antigravity/Gemini.

| | |
|---|---|
| Autenticação | **nenhuma.** O `ANTHROPIC_API_KEY=any-key` do README é **literal** |
| Bind | `app.listen(port)` **sem argumento de host** → **`0.0.0.0`**; dashboard e proxy expostos na LAN |
| Credenciais | **JSON puro, sem criptografia** (`~/.cligate/claude-accounts.json`, modo 0600). A única `crypto` do projeto é `randomBytes`/`randomUUID` |
| Efeito colateral | **escreve tokens renovados de volta no `~/.claude/.credentials.json` real do usuário** |
| Fingerprint | `grep -rni "stainless"` → **zero**. `src/claude-api.js:261-270` monta a requisição upstream com apenas `Authorization`, `anthropic-version`, `anthropic-beta`, `Content-Type` — **sem User-Agent nenhum**, então vai o UA default do undici. Nenhum device ID |
| Sticky | **não existe** — `sticky` e `round-robin` são aliases legados **silenciosamente remapeados para `sequential`** (`src/account-rotation/strategies/index.js:14-17`), que rotaciona a cada requisição |
| Codex | repassa `x-codex-installation-id` **verbatim** — um installation-id espalhado por todas as contas rotacionadas |

**Estado do projeto:** v1.4.2, AGPL-3.0, 119★/17 forks, criado 2026-03-24 (ex-"ProxyPool Hub").
**Dormente** — último commit 2026-06-28, última atividade em issue 2026-07-05 sem resposta, 271
downloads npm no último mês, ~700 downloads de binário somados em 19 releases. 7 issues + 1 PR + 1
discussão em 4,5 meses, e **três das sete issues vêm da mesma pessoa**.

**Modos de falha reportados:** #5 (aberta, a mais substantiva) — `No active account found` no
`/responses` do Codex com prioridade `apikey-first`, **o fallback para API key não assume**; mesmo
relator: *"mapeamento de modelo se perde com frequência"*, e o notificador de atualização in-app
**nunca disparou**, deixando o usuário na v1.0.9 com a v1.2.2 já lançada. #2 (fechada mas **não
resolvida**) — OAuth do Antigravity falha com `400 invalid_request: client_secret is missing`; o dono
fechou dizendo ter corrigido, e outro usuário respondeu 3 dias depois que **continua quebrado no
Windows**. #10 (aberta) — `codex: at least one binding is required`, erro bloqueante sem explicação, sem
resposta há um mês. #8 e #3 (abertas) — mapeamento de modelo inutilizável a menos que o CliGate escreva
o config do CLI do cliente, o que conflita com cc-switch/OpenCode.

### 7.6 Quotas por pessoa: só o CRS, e todos os toggles do lado errado

O CRS é o único verdadeiramente multi-usuário (chave por pessoa, quota individual, limite de custo
diário/total, LDAP, atribuição de uso, cartões de resgate, AES-256-CBC no Redis, proxy SOCKS5 por conta,
TTL de cooldown por classe de erro, teste de saúde por cron, `weeklyOpusCostLimit`).

Ver [R12 §2.9](12-fichas-tecnicas-e-catalogo.md) para a ficha. O que este relatório acrescenta está nas
§1, §2.7 e §4.5.

---

<a id="8"></a>
## 8. Padrões de código reutilizáveis

### 8.1 Escrita atômica — a variante boa do caam

`internal/authfile/authfile.go:1344` (`writeJSONFileAtomic`) e `:1380` (`copyFile`):

```go
os.MkdirAll(dir, 0700)
f, _ := os.CreateTemp(dir, filepath.Base(path)+".tmp.*")   // sufixo ALEATÓRIO
defer os.Remove(f.Name())
f.Write(data)
f.Chmod(0600)
f.Sync()
f.Close()
os.Rename(f.Name(), path)
```

> **O sufixo aleatório do `CreateTemp` é o ponto:** dois escritores concorrentes não colidem.
>
> **Falta `fsync` do diretório** — o rename não é durável contra queda de energia. Acrescentar.

**A variante fraca, que existe no mesmo repositório e não deve ser copiada:** nome de temp **fixo**
(`path + ".tmp"`) em `internal/health/storage.go` (`saveLocked`), `internal/refresh/claude.go`
(`writeAuthFile`), `internal/refresh/gemini.go:141`, `internal/sync/{state,pool,csv,identity}.go`. Pior:
`internal/provider/cursor/cursor.go:340` e `internal/provider/opencode/opencode.go:262` fazem
copy+rename **sem `Sync()`**.

> **Anti-padrão a evitar desde o dia 1:** o caam tem **seis ou mais implementações duplicadas** do mesmo
> helper (`internal/sync/algorithm.go:546`, `internal/provider/gemini/gemini.go:679`,
> `internal/testutil/extended_harness.go:796`…). **Não existe `internal/atomicfile`.** Faça um pacote
> único.

**A versão do clauth** (`src/profile.rs:1206`, `atomic_write_600`): `mkdir_700` no pai → remove temp
obsoleto → `OpenOptions::create_new(true).mode(0o600)` — **modo aplicado na criação, nunca herdado de um
arquivo mais frouxo** → write → rename → em falha do rename, remove o temp. Também **sem fsync**.

### 8.2 Locks — a melhor ideia dos seis repositórios

**`src/lock.rs` do clauth:** um flock consultivo em `~/.clauth/.lock` para toda mutação de estado
compartilhado, com:

- **espera limitada em 25 s** e um **tipo de erro próprio** (`StateLockTimeout`) que o chamador
  reconhece e re-tenta. Racional documentado: *flock bloqueante não tem deadline, e um fetcher segurando
  lease que esperasse para sempre travaria toda a TUI em silêncio, sem watchdog cobrindo a thread do
  scheduler*
- **reentrante por thread** (contador thread-local `DEPTH`), serializando threads do mesmo processo com
  um `Mutex` estático

**`src/lockorder.rs`: sistema de ranks selado.** Cada lock carrega um rank em tempo de compilação;
`RankGuard::enter` faz `debug_assert` de que você só toma rank **estritamente maior**; **tudo compila
fora em release**. `RotationGuard` (por perfil, segurado **através do round-trip HTTP de OAuth**) é o
rank mais externo.

> Isso resolve **por construção** a classe de bug que dominou o histórico do claude-swap — ordem de
> aquisição errada. Em Go: um tipo com rank + um teste, sem custo de execução.

**O padrão do caam** (`internal/health/storage.go`): `sync.RWMutex` **in-process** + `flock` em
`<path>.lock` (`os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)`), **tomados juntos ao redor de todo
o ciclo read-modify-write** (`UpdateProfile`, `RecordError`, `SetTokenExpiry`, `ClearErrors`,
`DecayPenalties`) — comentário repetido: *"Hold lock for entire read-modify-write cycle to prevent TOCTOU
race"*. Leituras puras pegam só o RWMutex. Mas `internal/health/lock_unix.go` usa
`syscall.Flock(LOCK_EX)` **bloqueante, sem timeout e sem context** — não copie essa parte.

### 8.3 Guards que valem copiar tal e qual

**Path traversal** (`internal/authfile/authfile.go:1837` `safeProfileDir` + `:1869`
`validateVaultSegment`): rejeita vazio/`.`/`..`, allowlist `[alnum _ - . @]`, `filepath.Abs` nos dois
lados, e exige `strings.HasPrefix(fullAbs, baseAbs+os.PathSeparator)`.

**SSRF no endpoint de token** (`internal/refresh/url_guard.go`): só `https` (`http` apenas em loopback),
host precisa ser **igual ou subdomínio** de um allowlist. Chamado **antes de toda requisição de token**.

**Frescor no restore — o padrão anti-brick, o mais importante**
(`internal/authfile/authfile.go:824-841`):

> Antes de sobrescrever o arquivo vivo com um snapshot: se for a **mesma identidade** e o vivo tiver
> `last_refresh`/`iat` **mais recente**, **pula a cópia e preserva o vivo**. Identidade diferente, vivo
> ausente ou vivo mais antigo caem no copy verbatim normal.

> ⚠️ **E a limitação, do follow-up da caam #19:** esse guard **não enxerga outros processos segurando
> cópias divergentes** da mesma família de token. Ver §3.4.

### 8.4 Servidor HTTP local e SQLite — do caam

**`internal/api/server.go`:** token bearer gerado com `crypto/rand`, persistido em
`$CAAM_HOME/.api_token` (ou `~/.config/caam/.api_token`), comparado com
**`crypto/subtle.ConstantTimeCompare`**; porta default 7891; SSE via `map[chan Event]struct{}` +
`sync.RWMutex`; `shutdownOnce sync.Once` + `closed atomic.Bool`.

**`internal/db/db.go`:** usa **`modernc.org/sqlite` — Go puro, sem cgo**, que é exatamente o que permite
`GOOS=windows go build` sem toolchain cruzada (confirma o argumento do
[R10 §3](10-decisao-de-linguagem.md)). **Recuperação de corrupção:** renomeia para
`<path>.corrupt.<RFC3339>` + os sidecars `-wal`/`-shm` e recria (`OpenAt`, `isCorruptSQLiteError`). WAL
com `Checkpoint()` explícito antes de backups de arquivo.

**Cascata de caminhos, repetida em três lugares** (`DefaultVaultPath()` `:377`, `DefaultHealthPath()`,
e o DB):

```
CAAM_HOME/data/vault  >  XDG_DATA_HOME/caam/vault  >  ~/.local/share/caam/vault
```

**Layout do cofre:** `vault/<tool>/<profile>/<basename do arquivo vivo>` (`ProfilePath` `:394`,
`BackupPath` `:400`). **Cópias de arquivo puras, sem criptografia em repouso** — os bundles AES-GCM são
apenas o formato de **export**. Perfis de sistema usam prefixo `_` (`IsSystemProfile` `:359`).

**Bibliotecas do caam** (`go.mod`, Go 1.24), como referência de stack:

```
cobra · bubbletea/bubbles/lipgloss · modernc.org/sqlite · fsnotify · creack/pty
chromedp · pkg/sftp · x/crypto · x/term · google/uuid · yaml.v3 · testify
logging com log/slog
```

### 8.5 O `delegate` do clauth — mecânica completa

Arquivos: `src/mcp/mod.rs` (defs das ferramentas + `run_delegate` em `:1099`), `src/mcp/jobs.rs` (job
store em disco), `src/runtime.rs:1681` (`ProfileRuntime::acquire`).

1. **Resolução e recusa** — `load_config()` → `config.find(profile)`; recusa perfil desabilitado
   (`:1107`); valida `cwd` existente (`:1111`)
2. **Locks** — `RotationGuard::acquire(name)` (**rank mais externo**, segurado através do round-trip
   HTTP de OAuth) e depois `with_state_lock` dentro de
   `ProfileRuntime::acquire(target, isolation, active_env_keys, follows_chain=false)`. O guard RAII fica
   vivo durante spawn+wait; **`follows_chain=false` é deliberado — um delegate nunca muda de conta no
   meio do prompt**
3. **Runtime isolado** — `~/.clauth/<profile>/runtime-<sid>/` como espelho de `~/.claude` por symlink
   (ou cópia), com PID file por sessão sob flock
4. **Binário** — `claude_command()` (`src/runtime.rs:2060-2076`), ver §6.3
5. **Ambiente** — `apply_delegate_env` (`:1073`), nesta ordem:
   `scrub_profile_env(command, active_env_keys)` remove o env do perfil **globalmente ativo** para não
   vazar → aplica o `env` do chamador → default `CLAUDE_CODE_MAX_OUTPUT_TOKENS=64000` (acima dos 32k do
   CC, para build longo não morrer no cap) → e por fim, **sempre e sem possibilidade de override**,
   `CLAUDE_CONFIG_DIR=<runtime dir>` e **`CLAUTH_MCP_DEPTH=depth+1`** — o **cap de recursão em
   profundidade 1**: um delegate não pode delegar de novo (subagentes *dentro* dele rodam, no mesmo
   perfil delegado)
6. **Comando** —
   `claude -p <prompt> --output-format stream-json --verbose --include-partial-messages`, stdout/stderr
   `piped`, **stdin `null`**. Mais `--strict-mcp-config` **só quando isolado** (delegate compartilhado
   herda os MCP servers do config-dir, para poder navegar código), `--model`, `--resume`, e por último os
   `args` do chamador. Notas do código: **`stream-json` recusa rodar sob `-p` sem `--verbose`**;
   `--include-partial-messages` é o que faz uma geração longa contar como **progresso em vez de
   silêncio**
7. **cwd** — workspace do resume > `cwd` do chamador > cwd do servidor MCP. Se resolver para o `$HOME`
   real, aplica `guard_home_project_settings`
8. **Drenagem de pipes em threads dedicadas desde o instante do spawn** (`:1210-1223`). O comentário é o
   achado: *um laço de `try_wait` que nunca lê faz o filho bloquear num pipe cheio (> ~64 KiB) e nunca
   sair — **um timeout falso que descarta um resultado válido***
9. **Dois prazos** — `timeout_secs` (parede, default = máximo = **3600 s**) e **`idle_secs` (default
   300 s)**. Mata só depois de o filho não emitir **nada** por `idle_secs`; **qualquer evento do stream
   reseta**. Ou seja: um delegate que trabalha nunca é cortado; o relógio de parede é só backstop.
   ⚠️ **Fixar `--output-format` via `args` desliga o deadline de idle**
10. **Morte com salvamento** — `child.kill()` + `wait()` fecha as pontas de escrita, os leitores chegam a
    EOF, e `timeout_envelope` devolve **a cauda do texto assistant já escrito** (cap **8 KiB**,
    `PARTIAL_TEXT_CAP`) como `partial_result`, junto com o `session_id`. O chamador passa esse id em
    `resume` e continua **em vez de pagar o trabalho de novo**
11. **Parse do envelope** — `parse_delegate_envelope` (`:1343`) colapsa três formas (objeto único, array
    `--verbose`, NDJSON) no evento terminal `type:"result"`. Motivo no doc-comment: um
    `--output-format json --verbose` do chamador **despejaria a transcrição inteira no contexto do
    chamador** — *"a multi-minute run leaks ~1000x the envelope"*
12. **Efeitos colaterais** — `throughput::record_success(profile, model, output_tokens, duration_api_ms)`;
    **`rate_limit_hint()` varre stderr + stdout + envelope por `rate limit|rate_limit|429|overloaded`** e
    grava `record_rate_limit` — **é o único jeito de o clauth ver um 429 de inferência**;
    `sessions::stamp_run_sessions` carimba as transcrições com o perfil; e `start::rescue_teardown`
    (opt-in `auto_rescue`, só isolado) levanta a transcrição do runtime descartável para o store global
    **antes** do drop
13. **Background** — `background: true` → `jobs::new_job_id` (`d-<epoch_ms>-<contador atômico>`),
    `write_running`, roda em `spawn_blocking` destacado, **retorna `{job_id}` na hora**. O resultado vai
    para **disco**, `~/.clauth/jobs/<job_id>.json` via `atomic_write_600`, e `src/mcp/jobs.rs` explica
    por quê: **o resultado precisa sobreviver à tool call E ser legível por outro processo** (o hook
    `PostToolUse` `mcp-await-job` que entrega o resultado automaticamente). `is_safe_job_id` (allowlist
    alfanumérica, ≤ 128) guarda o path join. **GC no boot:** `done` TTL 1 h, `running` TTL 4200 s (máximo
    timeout + folga), teto de 256 arquivos, varre `.tmp` órfão
14. **`delegate_result(job_id, wait_secs 0..=60)`** faz long-poll; com `monitor: true` no delegate
    original, um poll sobre job em execução devolve `elapsed_secs` + a **quota viva do alvo**

**Custo:** queima a **janela real de uso 5h/7d da conta alvo** (`README.md:279` e a própria descrição da
ferramenta: *"SPENDS that account's real usage window"*). Num perfil de API key são tokens faturados. Um
delegate **isolado custa menos tokens** porque não carrega memória do operador, plugins nem hooks no
contexto. **`list_profiles`, `which`, `switch` e `delegate_result` são todos custo zero.**

### 8.6 Storm control do teamclaude — mecânica e o que fazer melhor

Arquivos: `src/account-manager.js` — `_beginRamp:155`, `_rampCap:159-171`, `admit:180-197`,
`release:200-203`, `pauseAccount:211-222`. Chamada em `src/server.js:789`. Testes:
`test/storm-control.test.js`. Doc: `docs/routing.md#storm-control`. Origem: PR #89 (rampa) + **PR #90**
(política de 429).

**Mecânica:**
- Por conta: contador `inFlight` e timestamp `rampStartedAt`. **`_beginRamp` carimba `rampStartedAt`
  toda vez que uma conta se torna a atual** — seis sítios de chamada (`:532, :851, :937, :955, :991`)
- `_rampCap = startConc + floor(elapsed/stepMs) * stepConc`, e **`Infinity` quando
  `elapsed >= windowMs`** (o que também zera `rampStartedAt`)
- Defaults (`:125-135`): `startConc 1, stepConc 1, stepMs 250, windowMs 30_000, pollMs 50` →
  **concorrência 1 no instante da troca, +1 a cada 250 ms (≈ 4 req/s), ilimitado após 30 s**
- **`admit(index, isAborted)` é um laço de polling, não uma fila:** (1) se `pausedUntil` é futuro, dorme
  `min(restante, pollMs*4)` e reitera; (2) senão se `inFlight < cap`, `inFlight++`; (3) senão dorme
  `pollMs` e reitera. Retorna **false só se `isAborted()`** (o servidor passa `() => res.destroyed`).
  ⚠️ **Sem justiça, sem FIFO** — a ordem sob contenção é arbitrária
- **O slot é segurado só até os headers de resposta chegarem**, não pelo stream inteiro — uma completion
  de vários minutos não ocupa concorrência da rampa
- `_rampCap` clampa `elapsed >= 0` porque `pauseAccount` arma `rampStartedAt` **no futuro** (= fim da
  pausa)
- **`pauseAccount` estende, nunca encurta:** `pausedUntil = Math.max(existente, novo)`
- **Libera através de uma rampa nova.** Evidência medida no PR #90: 8 queries chegando durante uma pausa
  de ~300 ms foram admitidas em **300, 422, 513, 543, 623, 666, 727 e 758 ms** — escalonadas, não como
  segunda manada
- **Fail-open por construção:** `admit` sempre acaba retornando true (a pausa acaba, o cap vira
  Infinity). *Um portão capaz de travar a frota seria pior que a tempestade*
- **Absorção inline antes de superficializar:** 429 de rate-limit com `retry-after <= 60 s`
  (`TEAMCLAUDE_RATE_LIMIT_ABSORB_MAX_SECONDS`) é **dormido e retentado na mesma conta**; só esperas
  maiores viram 429 ao cliente (`server.js:900-907`)
- **Está LIGADO por padrão** (`ramp.enabled: true`, `:126`)

**Lição de graça, `makeAccount` `:44-48`:** uma divergência entre o formato de conta do construtor e o
de `addAccount` deixou contas adicionadas em runtime **sem `inFlight`**, o que **pendurou toda requisição
em `admit()`**. Em Go: **um único construtor para o struct de conta.**

**A lição arquitetural:**

> **A rampa é armada na conta, não por cliente.** Três pessoas convergindo na mesma conta fresca
> compartilham uma janela e um contador. **Logo uma rampa por processo — o que cada um teria rodando o
> próprio proxy — não resolve a tempestade.** É um argumento técnico a favor de um coordenador
> compartilhado, independente do problema do refresh token.

**O tcr não tem rampa equivalente** — o trabalho "storm" dele (`mod.rs:2275-2414`, testes U1/U2a-e) é
inteiramente sobre a tempestade de **refresh**, não de requisições; tem uma "anti-storm valve" separada
só para revalidation-serve acima do threshold (`mod.rs:476`). **Se portar o design de refresh do tcr,
ainda precisa do admit/ramp do teamclaude.**

### 8.7 O auto-update com SHA-256 do claude-code-profiles

`claude-profile.sh:159-275` · `claude-profile-init.ps1:62-70` e `703-780` · `claude-profile.cmd:568,
651-673`. **Sequência idêntica nas três implementações:**

1. `GET {api}/releases/latest` — timeouts 10 s connect / 30 s total
2. Extração e **validação estrita** da tag: regex `"tag_name"\s*:\s*"([^"]*)"`, remove o `v`, e
   **precisa casar `^[0-9]+\.[0-9]+\.[0-9]+$`** ou aborta
3. **Recusa de downgrade:** `if force==0 && installed != unknown && ! version_lt(installed, latest)` →
   morre com "already up to date". `_cp_version_lt` (`sh:110-130`) é comparação numérica escrita à mão,
   com `case "$x" in ''|*[!0-9]*) x=0` higienizando cada componente; o PowerShell usa `[version]` em
   try/catch, com `'unknown'` menor que tudo
4. **Temp dir criado DENTRO do install dir** — `mktemp -d "${install}/.update.XXXXXX"`. Comentário
   explícito (`ps1:729-731`): **mesmo volume, para que o move final seja rename atômico e não
   copy+delete cross-volume**
5. Baixa **3 assets** de `{assetBase}/v{version}/`: `SHA256SUMS`, `VERSION`, e **apenas o script do
   runtime em execução**. Timeouts 30 s / 60 s
6. Verifica **ambos** contra `SHA256SUMS`. `_cp_verify_checksum`: `grep -F " ${name}" | awk '{print $1}'
   | head -n1`, comparado com `sha256sum` ou `shasum -a 256` (**morre se nenhum existir**). PowerShell:
   `Get-FileHash -Algorithm SHA256`, comparação case-insensitive. cmd: `certutil -hashfile ... SHA256`
7. **Cross-check tag ↔ conteúdo:** o conteúdo do `VERSION` baixado precisa ser igual à tag da release,
   senão aborta. **Pega release mal-taggeada ou parcialmente atualizada**
8. Instalação atômica: `mv -f` / `Move-Item -Force`, script e depois VERSION. Temp dir removido em
   **todo** ponto de retorno — e **o shell evita `trap ... EXIT` de propósito** (`sh:176-181`): o arquivo
   é *sourced* num shell interativo de vida longa, então um trap persistiria pela sessão inteira e
   dispararia na hora errada
9. **Não faz hot-reload** — instrui a re-sourcar

**Check passivo, separado do comando:** cache `{installDir}/.update-check`, 3 linhas
(`timestamp\nversion\nnotified`), intervalo padrão 86400 s, escrita atômica. Falha de rede → **silêncio**,
mantém a versão em cache. **Falha local persistente de escrita → diagnóstico em stderr com rate limit,
via um arquivo marcador separado (`.update-check-diag`)** — para que um cache quebrado não suprima também
o aviso sobre si mesmo.

**Lado da release:** `.github/workflows/release.yml`, trigger em tag `v*.*.*`. **Falha a release se o
arquivo `VERSION` ≠ tag.**

**Três ressalvas antes de copiar para o F-6:**

- ⚠️ **O `SHA256SUMS` não é assinado** e vem pelo mesmo canal e mesma release que o artefato. Protege
  contra corrupção, download parcial e CDN mangling — **não contra release comprometida**. Acrescentar
  cosign/minisign, ou fixar o digest esperado no coordenador
- ⚠️ O workflow usa `actions/checkout@v4` — **tag mutável, não SHA-pinned**, contrário à regra de supply
  chain do projeto
- ⚠️ As constantes de update ainda apontam para `pegasusheavy/claude-code-profiles` (`sh:134-135`,
  `ps1:59-60`) enquanto o repositório é `quinnjr` — é a **issue #9, aberta**. Se forkar, troque as duas
  constantes ou o auto-update puxa do repositório de um terceiro

### 8.8 A detecção de ban do ccs — mecânica exata

Arquivo único: **`src/cliproxy/accounts/account-safety.ts`** (787 linhas, cabeçalho cita `issues/509`).
**Não há parsing de código HTTP** — toda a detecção é `String.includes` em minúsculas sobre a mensagem de
erro.

**`isBanResponse(errorMessage, provider?)`** — linhas 620-645, **o único que pausa**:

```
SHARED_BAN_PATTERNS (todos os provedores):
  'disabled in this account' · 'violation of terms of service' · 'account has been disabled'
  'account is disabled' · 'account has been suspended' · 'account has been banned'

ANTHROPIC_BAN_PATTERNS (só quando provider === 'claude'):
  'your account has been blocked' · 'account is blocked'
```

O **gate por provedor é deliberado** (comentário 629-631): evita falso positivo em erros Google/Codex que
mencionem "policy". O teste `src/cliproxy/__tests__/account-safety-ban-copy.test.ts` trava isso —
`'Request exceeds usage policy limits for your plan'` **deve** retornar `false` para todos.

**`isPossible403BanSignal(errorMessage)`** — linhas 363-366, literalmente
`lower.includes('403') || lower.includes('forbidden')`. **Substring na string de erro, não status
numérico.** `warnPossible403Ban()` (`372-394`) **só imprime, nunca pausa**, e só para
`BAN_WARNING_PROVIDERS = ['gemini','agy']`.

**O auto-pause** (`handleBanDetection()`, `657-675`): se `isBanResponse` for falso retorna sem efeito;
senão imprime aviso (e-mail mascarado, erro truncado em 120 chars) e chama `pauseAccount()`.

> **Quanto tempo pausa: indefinidamente.** Não há timer, não há auto-resume, não existe registro de
> expiração para ban. A saída instrui `ccs <provider> --resume <accountId>`. **É o oposto do pause de
> quota, que é temporizado.**

**Um único call site:** `src/cliproxy/executor/retry-handler.ts:63`, dentro de
`handleTokenExpiration()`.

> ⚠️ **Consequência importante para copiar: a detecção de ban só dispara quando o refresh do token OAuth
> falha — nunca sobre tráfego de inferência.** O `stdio` do processo filho é `'inherit'`, e a decisão de
> não interceptar streams está justificada na issue #524 (*"risks breaking interactive features (colors,
> ctrl+c, terminal resize)"*).

**Ban e quota são dois subsistemas que nunca se cruzam.** Não existe caminho de código em que um 429 vire
pause de ban:

| | Ban | Quota / rate limit |
|---|---|---|
| Sinal | as 6+2 substrings acima | **percentual de quota por polling**, não HTTP 429 |
| Onde | `account-safety.ts` ← `retry-handler.ts:63` | `src/cliproxy/quota/quota-manager.ts` |
| Ação | `pauseAccount()` **indefinido** | `pauseAccountForQuotaCooldown()` **com `until`** |
| Volta | **só manual** | `restoreExpiredQuotaPauses()` automático |

**Defaults** (`src/config/schemas/quota.ts`): `exhaustion_threshold: 5` (%), `warn_threshold: 20` (%),
`cooldown_minutes: 5`, `normal_interval_seconds: 300`, `critical_interval_seconds: 60`, `mode: 'hybrid'`.

**A salvaguarda que vale copiar** (`restoreExpiredQuotaPauses()`, `435-474`): **só retoma se
`account.pausedAt === entry.pausedAt`** — assim um pause **manual** nunca é desfeito automaticamente. E
em falha de resume **mantém o registro** para nova tentativa, em vez de deixar a conta presa sem
metadado.

**Estado em disco** (arquivos 0600, diretório 0700): `~/.ccs/cliproxy/auto-paused.json` (isolamento
cross-provider, indexado por PID) e `~/.ccs/cliproxy/quota-paused.json` (cooldowns temporizados).

### 8.9 Aviso de sessão concorrente — as duas primitivas do ccs

**A · Registro de PID vivo** (`account-safety.ts`):
- `isPidAlive(pid)` (`166-173`) = `process.kill(pid, 0)` em try/catch. **Caveat documentado no próprio
  código:** PID reciclado pelo SO adia a limpeza; auto-cura no próximo lançamento
- Registro de sessão: `{ initiator, pid, pausedAt, accounts: [{provider, accountId}] }`
- `enforceProviderIsolation()` (`523-591`):
  `otherActive = sessions.filter(s => s.initiator !== provider && isPidAlive(s.pid))`. **Se outra sessão
  de provedor diferente está viva, retorna 0 e cede** — não pausa por cima
- `cleanupStaleAutoPauses()` (`402-429`): PID morto → `resumeAccount()` de todas as contas daquela
  sessão. Roda no lançamento **antes** do enforcement
- `restoreAutoPausedAccounts()` (`598-616`) em `process.on('exit')` — com o detalhe que vale copiar:
  **pula o restore se `account.pausedAt > mySession.pausedAt`**, ou seja, se o handler de ban re-pausou a
  conta no meio, o exit **não a ressuscita**
- Wiring: `src/cliproxy/executor/account-resolution.ts:69-84` (`applyAccountSafetyGuards`)

**B · Sobreposição de e-mail entre lanes** — `src/cliproxy/accounts/account-safety-cross-lane.ts`
(164 linhas). **É o mais próximo do nosso F-5:**
- Compara o e-mail da conta recém-registrada com o de **toda lane nativa do Claude Code**: o login
  ambiente `~/.claude` e cada profile lane isolado
- E-mail lido **direto de `<configDir>/.claude.json` → `oauthAccount.emailAddress`**. Leitura de arquivo
  pura, **sem spawn de CLI**. O comentário explica: o schema `profiles.json` v3.0 removeu o campo e-mail,
  então o config por lane virou a fonte de verdade
- **Consultivo apenas** — escreve em stderr, **nunca bloqueia**. Arquivo corrompido/ausente é pulado em
  silêncio (*"a corrupt profile must never block or crash auth"*)
- **Um único call site:** `src/cliproxy/auth/oauth-handler.ts:1387`, logo após registrar a conta.
  **Não roda no lançamento da sessão**
- O cabeçalho nomeia o vetor com precisão: *"CLIProxy refreshes tokens server-side while the native
  profile may be logged in via the same account, creating concurrent token usage patterns that
  Google/Anthropic treat as suspicious."*

> **Conclusão do agente, que assino:** *"o desenho é single-machine e best-effort; para 3-10 pessoas em
> máquinas diferentes ele não sobrevive — vocês precisam de lease real no coordenador."*

**Deduplicação entre provedores** (mesmo arquivo): `GOOGLE_OAUTH_PROVIDERS = ['gemini', 'agy', 'codex']`
(linha 22) — ⚠️ **`codex` está no grupo "Google OAuth", provavelmente incorreto (Codex é OpenAI); não
copiar sem revisar**. **Identidade = string de e-mail em minúsculas, e nada mais** — sem `sub`, sem
account-id, **sem normalização de dots/plus do Gmail**. `detectCrossProviderDuplicates()` (`182-212`)
monta `Map<email, provider[]>` **pulando contas sem e-mail ou já pausadas**. TOCTOU aceito explicitamente
para CLI de usuário único (comentário `566-567`): relê o arquivo imediatamente antes de gravar para
estreitar a janela, e conta com auto-cura no próximo lançamento. `maskEmail()` (`678-682`) =
`local.slice(0,3) + '***@' + domain`, aplicado em **toda** saída.

---

<a id="9"></a>
## 9. Armadilhas operacionais

### 9.1 Postgres é cidadão de segunda classe — quatro quebras, um padrão

> **O padrão:** SQLite tem tipagem dinâmica, então o CI passa e o Postgres explode em produção.

| Issue | Estado | O quê |
|---|---|---|
| **#383** | **aberta** | `instance_heartbeats.started_at/last_heartbeat` criados como `INTEGER` (int4) mas recebem `Date.now()` em ms (~1.79e12) → `PostgresError: integer out of range` → **crash loop no startup da v3.5.47**. Workaround: `ALTER COLUMN ... TYPE bigint` + `DELETE FROM instance_heartbeats` |
| **#326** | fechada | v3.5.40 crashava no PG: alerta `auth_failure` usava `INSERT OR IGNORE` (**sintaxe SQLite**) |
| **#284** | fechada | `/context` disparava `ERR_POSTGRES_UNSUPPORTED_INTEGER_SIZE` |
| **#384** | **aberta** | Retenção roda `DELETE` **não-batelado**; com `statement_timeout` (padrão em PG gerenciado), uma vez que a tabela cresce demais **toda limpeza futura falha para sempre** — e **só loga**. **24 GB e 61 GB de `request_payloads` observados, encheram o disco do host.** Sem telemetria de sucesso da retenção |

> **A #384 é a lição do timer morto outra vez:** um subsistema que falha em silêncio e continua
> reportando saúde. Reforça o item de liveness — provar que a coisa **fez o trabalho**, não que o
> processo está vivo.

Reforça também o corte do R-72 no [R7 §7](07-catalogo-de-recursos-e-cronograma.md): **SQLite serve.**

### 9.2 Memória e timeouts no better-ccflare

- **#382** (aberta, v3.5.46 em Docker): **RSS de 11.325 MB com heap JS de 26 MB** — vazamento **nativo**,
  não de heap. Antecedente fechado: **#273**, vazamento do `fetch()` do Bun em streaming abortado
  (`oven-sh/bun#32659`) — **upstream, não corrigível no projeto**
- **#348** (aberta): timeout de **30 minutos** sobrevive à maioria dos clientes; requisições abandonadas
  ficam **invisíveis e nunca fazem failover**

### 9.3 Cadência de release perigosa

`bcf/DEPLOYMENT.md`: o pipeline **auto-bumpa a versão a cada merge em `main`**. Cadência medida:
**v3.5.44 → v3.5.47 em cerca de uma semana**, com o crash loop de Postgres (#383) entrando no meio.

> **Fixe a tag; não use `:latest`.**

O `claude-swap` tem o mesmo perfil: ~1 release por semana, linha 0.2x, e a **v0.24.0 trocou o protocolo
de lock inteiro**.

### 9.4 Daemons: singleton, fila e reaping

**clauth #57** — uma fila de standby sem limite acumulou **~25 daemons parqueados**, e não havia como
*perguntar* se um daemon estava rodando. **O fix é o modelo a copiar:**

- fila de **profundidade 1**
- `clauth daemon --status` que **não cria nada**
- `--replace` que **verifica se o PID é mesmo um `clauth daemon`** antes de mandar SIGTERM (reciclagem
  de PID)
- **o lock de singleton é tomado *antes* do GC e do walk de permissões**, para que uma instância
  redundante não toque a árvore do daemon vivo a caminho de se parquear

**caam #48** — `cmd.Wait()` reapeia **só o filho direto**; netos continuam escrevendo. Fix: `Setpgid` +
SIGTERM → SIGKILL **no grupo inteiro**.

### 9.5 Silêncio no lugar de erro — cinco instâncias do mesmo padrão

| Caso | O que acontecia |
|---|---|
| **caam #58** | `eval "$(caam env ...)"` **engole o exit code** — comando vazio retorna 0 e o launcher roda **na conta errada**. E o idiom quebrado era o do próprio `--help`. Fix: emitir `false` no stdout |
| **caam #60** | `filepath.Walk` não desce por uma raiz que é symlink, mas o caam imprimia **"Auth files: copied"** |
| **clauth #1** | ler `.credentials.json` inexistente no macOS e **salvar um perfil vazio** |
| **caam #59** | **verificação cosign falhando aberto** e instalando build não assinado |
| **caam #16** | `.credentials.lock` symlinkado faz duas sessões flockarem o mesmo caminho e **serializarem, matando o propósito** |

### 9.6 Dois achados de protocolo, do review do clauth #27

- Um `snapshot` com **JSON pretty-printed num protocolo newline-delimited** — cliente que lê por linha
  recebe JSON truncado. **O teste não pegou porque a fixture era compactada à mão**
- `SECURITY.md` documentando `security -w` (segredo em **argv**) depois de o código já ter migrado para
  `security -i` (**stdin**) — documentação de segurança desatualizada em relação ao código

### 9.7 Práticas de CI que valem copiar

- **tcr PR #2:** **ThreadSanitizer + miri + harness de stress concorrente no CI.** Notável dado que vamos
  portar concorrência de duas linguagens para uma terceira. O equivalente em Go é `go test -race` com um
  teste de stress de N goroutines renovando a mesma conta
- **tcr PR #17:** *"tirar persistência de config **do mutex do caminho de requisição**"* — lição de
  contenção direta para o port
- **tcr PR #18:** *"recusar escrever credencial em entrada adivinhada"*
- **tcr PR #23:** *"remove a lying floor, stop fabricating a healthy fleet, desync parked accounts"* — o
  título é a lição
- **claude-swap:** CI em `ubuntu-latest`, `windows-latest` e `macos-latest`; **Linux é alvo de primeira
  classe** e Windows tem job próprio

### 9.8 Sinais de mudança do lado do servidor

- **~2026-07-16:** o endpoint `/api/oauth/usage` mudou de comportamento (claude-swap #146, aberta,
  corroborado em #152: *"it appears to have changed server-side around July 16"*). **Desde então o
  servidor às vezes envia janelas de 5 h sem `resets_at`** — forma real observada em produção
- **claude-swap #152:** três probes de um mesmo episódio tinham `Retry-After` contando para o **mesmo
  deadline de relógio de parede** — **sondar NÃO re-arma o bloqueio**. E: *"I made agent scan Claude Code
  2.1.215 binary — the stale-fallback behavior you cite is real, but **it's bounded at exactly 1h there
  too**"*
- **claude-swap #152** (relato de campo, `codeslake`): `Retry-After: 3600` honrado, **4 bloqueios
  consecutivos em 32 h**, sem tempestade de 429 e sem flapping; os 429 foram **auto-infligidos por um
  proxy de debug**

### 9.9 O fallback de quota que substitui o polling

**claude-swap #220.** Um `/v1/messages` mínimo — **`claude-haiku-4-5`, `max_tokens: 1`, ~10 tokens** —
devolve nos headers:

```
anthropic-ratelimit-unified-5h-utilization · -5h-reset
anthropic-ratelimit-unified-7d-utilization · -7d-reset
anthropic-ratelimit-unified-status · -representative-claim
```

**Chegam inclusive num 429.** Limitações: **só janelas unificadas 5h/7d** — sem `limits[]` escopadas por
modelo, sem `extra_usage`. **Consome quota da própria conta.**

E o que o polling do endpoint dedicado tem de pior (mesma issue, medido em 2026-08-04):

- o limitador **chaveia na conta**, não em (token × UA)
- 429 `Retry-After: 0` para um token que **não fazia poll havia 22 h**
- 429 para um token **recém-emitido da mesma conta, que nunca tocara o endpoint**
- 429 tanto com UA `claude-swap/1.0` quanto com `claude-cli/...` **de primeira parte**
- uma conta **ociosa** respondeu 200 do mesmo IP no mesmo instante
- **correlaciona com carga de inferência da conta, não com volume de polling**

> Combinado com o achado do §3.3 (o `setup-token` recebe **403** em `/api/oauth/usage` por falta de
> escopo), a requisição mínima deixa de ser alternativa e vira **o caminho**.

---

<a id="10"></a>
## 10. Correções aos relatórios anteriores

Aplicadas nos documentos de origem; registradas aqui para rastreabilidade.

| # | Onde | O que dizíamos | O que é | Fonte |
|---|---|---|---|---|
| **C-1** | [R3 §6](03-matriz-de-recursos.md), [R12 §2.3](12-fichas-tecnicas-e-catalogo.md) | claude-code-profiles tem "~100 linhas de shell" | **3.013 linhas** em três runtimes: `.sh` 1031 · `.ps1` 862 · `.cmd` 824 · `install.sh` 161 · `install.ps1` 134. Com CI de release, checksums e updater completo. VERSION 1.2.1 | leitura direta do repositório |
| **C-2** | [R2 §5](02-dossie-aprofundado.md), [R12 §2.3](12-fichas-tecnicas-e-catalogo.md) | "no macOS o Keychain não é keyed pelo config dir" (issue #8 do cc-profiles) | **A issue #8 foi retratada pelo próprio autor e fechada como concluída sem mudança de código.** Instrumentando `/usr/bin/security` com um shim, ele mostrou que o Claude Code **deriva o service name por config dir**: `Claude Code-credentials-{first8(sha256(CLAUDE_CONFIG_DIR))}`. Prova empírica: `~/.claude` → `…-affa1db3`; `~/.claude-personal` → `…-540b45ef`. E **existe `CLAUDE_SECURESTORAGE_CONFIG_DIR`** para sobrepor. O que ele via era estado obsoleto de uma migração anterior. **`CLAUDE_CONFIG_DIR` sozinho basta no macOS** | comentários da issue #8 |
| **C-3** | [R12 §2.5](12-fichas-tecnicas-e-catalogo.md) | teamclaude tem "padrões todos desligados" | **O storm control vem LIGADO por padrão** (`ramp.enabled: true`). O que vem desligado é `distributeSessions`, `holdSeconds`, keep-warm e a sonda de quota | `src/account-manager.js:126` |
| **C-4** | [R10 §3](10-decisao-de-linguagem.md) | `singleflight` "é literalmente a primitiva que R-20 descreve", Go ganha "com folga" | **Incompleto.** `singleflight` cobre só a coalescência por sobreposição temporal — que é exatamente o que o teamclaude tem e ainda assim falha (PR #139). O padrão correto exige **compare-and-swap sob a trava**, que `singleflight` não oferece. Ver §4. **A decisão por Go não se inverte** (os argumentos de compilação cruzada, binário estático e SQLite sem cgo seguem de pé), mas o argumento nº 1 perde a folga | teamclaude PR #139 · tcr `refresh.rs:43-45` |
| **C-5** | [R3 §1](03-matriz-de-recursos.md), [R12 §2.2](12-fichas-tecnicas-e-catalogo.md) | "o caam **não consegue** renovar tokens da Claude" | **Nunca tentou de verdade.** As duas constantes estão marcadas `// SPECULATIVE - do not use` no próprio código, e **ambas estão erradas** (host e client ID). O clauth renova em produção com os valores corretos. Ver §3.2 | commit `1ca325c` · `internal/refresh/claude.go:26-31` |
| **C-6** | [R12 §1](12-fichas-tecnicas-e-catalogo.md) | clankermux sem dono identificado | **`d4rken/clankermux`.** `nuromancer/clankermux` é espelho parado. Nasceu da discordância documentada na issue #216 do better-ccflare. Ver §7.4 | — |
| **C-7** | [R8 §2](08-anatomia-da-credencial-e-arquiteturas.md) | "dias até o refresh token vencer" seria recurso novo, "o melhor retorno por linha de código do projeto" | **É nativo desde a v2.1.203** do Claude Code: aviso no arranque quando o login está a 3 dias de expirar, e linha `Login` em `/status` desde a 2.1.210. Continua útil **agregar** no painel do coordenador; o alerta individual já existe | [R14](14-superficies-nativas-do-claude-code.md) |
| **C-8** | [R12 §4.2](12-fichas-tecnicas-e-catalogo.md) | "no chaveiro o servidor não observa nada" (R-40 impossível) | **Parcialmente errado.** O hook `StopFailure` entrega o erro de API, e a requisição mínima de ~10 tokens entrega os headers de rate limit. Ver §9.9 e [R14](14-superficies-nativas-do-claude-code.md) | claude-swap #220 · doc de hooks |

---

## Apêndice · Rastreabilidade

**Clones rasos usados pelos agentes** (efêmeros, sob o scratchpad da sessão):
`cswap` · `teamclaude` · `tcr` · `ccrouter` · `bcf` (better-ccflare) · `cm` (clankermux) · `crs` ·
`ccs` · `ccp` (claude-code-profiles) · `caam` · `clauth`.

**HEAD do claude-swap na leitura:** `b872b73`, de 2026-08-04.

**Issues e PRs citados, por repositório:**

| Repositório | Referências |
|---|---|
| **claude-swap** | #12 · #37 · #38 · #43 · #44 · #45 · #47 · #54 · #56 · #58 · #79 · #87 · #90 · #95 · #96 · #103 · #105 · #107 · #113 · #114 · #117 · #121 · #124 · #135 · #144 · #145 · #146 · #152 · #153 · #157 · #158 · #159 · #160 · #161 · #164 · #165 · #167 · #169 · #179 · #182 · #187 · #189 · #192 · #193 · #194 · #198 · #206 · #207 · #208 · #210 · #215 · #217 · #218 · #220 · #14 · #15 · #31 |
| **teamclaude** | #9 · #19 · #46 · #57 · #65 · #72 · #83 · #84 · #89 · #90 · #95 · #96 · #98 · #104 · #106 · #108 · #110 · #111 · #116 · #117 · #120 · #128 · #137 · #139 · #146 · #151 · #153 · #154 · #155 · #156 · #157 · #159–#163 |
| **better-ccflare** | #44 · #63 · #135 · #216 · #232 · #273 · #301 · #326 · #348 · #351 · #375 · #376 · #377 · #382 · #383 · #384 |
| **CRS** | #459 · #583 · #587 · #654 · #744 · #804 · #907 · #913 · #917 · #927 · #972 · #990 · #991 · #1048 · #1052 · #1103 · #1108 · #1115 · #1116 · #1134 · #1147 · #1199 · #1245 |
| **ccs** | #45 · #85 · #465 · #509 · #524 · #619 · #622 · #871 · #990 |
| **caam** | #11 · #13 · #16 · #19 · #21 · #22 · #26 · #48 · #49 · #53 · #58 · #59 · #60 · #66 |
| **clauth** | #1 · #4 · #9 · #17 · #25 · #27 · #47 · #52 · #53 · #57 |
| **claude-code-profiles** | #3 · #8 · #9 |
| **CliGate** | #1 · #2 · #3 · #5 · #8 · #10 |
| **CC-Router** | #3 · #4 · #7 |
| **anthropics/claude-code** | #261 · #4739 · #12719 · #13840 · #24963 · #30318 · #30538 · #76561 |
| **externos** | `npm/cli#969` · `oven-sh/bun#32659` |

**Commits citados:** claude-swap `55b21ae`, `c6ce266`, `b872b73` · CRS `dabf3bf`, `39c49fe`, `e824858`,
`49645e8`, `f5d1c25`, `3b9c96d`, `638d2ff`, `8ec8a59`, `ce7df12`, `4b34717`, `645ab43` · caam `1ca325c`,
`65f1e17`, `c4d61bc` · clauth `f3b754a` · better-ccflare `aef70165`, `99d7ad33` · ccflare `3526bd2d`,
`00c01a0a`.

