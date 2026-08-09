# Relatório 14 — Superfícies nativas do Claude Code: o que a plataforma já oferece

> **Data:** 2026-08-07 · Levantado da documentação oficial (`code.claude.com/docs`), do CHANGELOG do
> repositório `anthropics/claude-code`, e por inspeção direta de `~/.claude` nesta máquina.
>
> **Por que existe:** três lacunas que o [R7 §3](07-catalogo-de-recursos-e-cronograma.md) declarava sem
> solução — detecção de erro sem proxy, uniformidade de versão de cliente, e visão de quem está usando o
> quê — **já são recursos nativos**. E há duas portas de autenticação que **nenhum dos 13 projetos do
> levantamento usa**.
>
> Complementa o [R13](13-achados-da-comunidade.md), que é o que a comunidade descobriu na marra.

---

## Índice

| § | Tema |
|---|---|
| 1 | [Hooks: 31 eventos, e um deles é o sensor de erro](#1) |
| 2 | [Autenticação: precedência, e duas portas inexploradas](#2) |
| 3 | [Onde mora a credencial, por plataforma](#3) |
| 4 | [Managed settings e version pinning — o F-6 sem código](#4) |
| 5 | [Superfícies locais observáveis](#5) |
| 6 | [Windows nativo, oficialmente](#6) |
| 7 | [Integridade de binário e assinatura](#7) |
| 8 | [Extrato do CHANGELOG relevante](#8) |
| 9 | [O que isso substitui no nosso catálogo](#9) |

---

<a id="1"></a>
## 1. Hooks: 31 eventos, e um deles é o sensor de erro

Fonte: [code.claude.com/docs/en/hooks](https://code.claude.com/docs/en/hooks). Configurados na chave
`hooks` de `settings.json`.

### 1.1 A lista completa

| # | Evento | Quando dispara |
|---|---|---|
| 1 | `SessionStart` | uma sessão começa ou é retomada |
| 2 | `Setup` | Claude Code inicia com `--init-only`, ou `--init`/`--maintenance` em modo `-p` |
| 3 | `UserPromptSubmit` | você envia um prompt, antes de o Claude processar |
| 4 | `UserPromptExpansion` | um comando digitado expande para um prompt |
| 5 | `PreToolUse` | antes de uma chamada de ferramenta executar |
| 6 | `PermissionRequest` | uma chamada de ferramenta precisa de decisão de permissão |
| 7 | `PermissionDenied` | uma chamada é negada pelo classificador de modo automático |
| 8 | `PostToolUse` | depois de uma chamada de ferramenta ter sucesso |
| 9 | `PostToolUseFailure` | depois de uma chamada de ferramenta falhar |
| 10 | `PostToolBatch` | depois de um lote inteiro de chamadas paralelas resolver |
| 11 | `Notification` | o Claude Code envia uma notificação |
| 12 | `MessageDisplay` | enquanto texto de mensagem do assistente é exibido |
| 13 | `SubagentStart` | um subagente é criado |
| 14 | `SubagentStop` | um subagente termina |
| 15 | `TaskCreated` | uma tarefa está sendo criada |
| 16 | `TaskCompleted` | uma tarefa está sendo marcada como concluída |
| 17 | `Stop` | o Claude termina de responder |
| 18 | **`StopFailure`** | **o turno termina por erro de API** |
| 19 | `TeammateIdle` | um colega de time de agentes vai ficar ocioso |
| 20 | `InstructionsLoaded` | um `CLAUDE.md` ou `.claude/rules/*.md` é carregado |
| 21 | `ConfigChange` | um arquivo de configuração muda durante a sessão |
| 22 | `CwdChanged` | o diretório de trabalho muda |
| 23 | `DirectoryAdded` | um diretório de trabalho é adicionado no meio da sessão |
| 24 | `FileChanged` | um arquivo observado muda em disco |
| 25 | `WorktreeCreate` | um worktree está sendo criado |
| 26 | `WorktreeRemove` | um worktree está sendo removido |
| 27 | `PreCompact` | antes da compactação de contexto |
| 28 | `PostCompact` | depois da compactação completar |
| 29 | `Elicitation` | um servidor MCP pede entrada do usuário durante uma tool call |
| 30 | `ElicitationResult` | depois de o usuário responder a uma elicitação MCP |
| 31 | `SessionEnd` | uma sessão termina |

### 1.2 `StopFailure` — o sensor que resolve a detecção de erro sem proxy

```jsonc
{
  "hooks": {
    "StopFailure": [
      {
        "matcher": "rate_limit|authentication_failed|overloaded|billing_error|oauth_org_not_allowed",
        "hooks": [ { "type": "command", "command": "/caminho/para/kyomei-hook" } ]
      }
    ]
  }
}
```

**Tipos de erro disponíveis no matcher:**

```
rate_limit · overloaded · authentication_failed · oauth_org_not_allowed · billing_error
invalid_request · model_not_found · server_error · max_output_tokens · unknown
```

**Limitação documentada:** *"Output and exit code are ignored"* — o hook **não pode bloquear a ação nem
devolver uma decisão**. Serve apenas para efeito colateral: registrar, notificar, agir por fora.

> **Consequência prática:** a requisição já falhou quando o hook roda. A troca de conta que ele dispara
> vale para a **próxima** mensagem — o que é aceitável, porque a troca pega em sessão viva
> ([R4 §4](04-viabilidade-vscode.md)).

### 1.3 `SessionEnd` — e o matcher que detecta o anti-padrão nº 1

Matcher filtra por motivo de término:

```
clear · resume · logout · prompt_input_exit · bypass_permissions_disabled · other
```

> **`logout` é ouro:** o anti-padrão nº 1 do [R6](06-handoff-e-brief-do-projeto.md) — *nunca
> `claude auth logout` com contas gerenciadas, porque revoga a família de tokens* — passa a ser
> **detectável em tempo real**, em vez de descoberto pelo estrago.

**Limitações:** saída e código de retorno também ignorados. E há um **orçamento de tempo compartilhado de
1,5 s** para todos os hooks de `SessionEnd` juntos (elevável até 60 s via `timeout` individual).

### 1.4 O que a documentação não diz

- **`SessionStart` dispara antes ou depois de o Claude Code ler a credencial?** Não documentado. `Setup`
  dispara antes do trabalho da sessão (mas só em `--init-only`/`--init`/`--maintenance`). **É um teste de
  ~15 minutos** e decide se a semeadura pega já na primeira sessão ou só na seguinte
- `SessionStart` recebe um campo `model` **opcional, não garantido**, e reporta
  `source: "resume"` / `"fork"` conforme o caso

### 1.5 Outros eventos com uso direto para nós

| Evento | Uso |
|---|---|
| `SessionStart` | buscar crachá fresco, escrever, **registrar a sessão no coordenador** (F-5) |
| `SessionEnd` | desregistrar a sessão; matcher `logout` como alarme |
| `ConfigChange` | detectar **outro gerenciador de credencial** mexendo — claude-swap #207/#153 |
| `PostToolUseFailure`, `PostToolBatch`, `SubagentStart`/`SubagentStop` | telemetria de uso mais fina, se quisermos |

### 1.6 Estado nesta máquina

`~/.claude/hooks/` existe e está **vazio**. Nem `settings.json` nem `settings.local.json` têm a chave
`hooks`. **Nada a preservar em merge — mas a chave é do usuário, e o merge terá que ser por chave, com a
mesma disciplina do `mcpOAuth`.**

---

<a id="2"></a>
## 2. Autenticação: precedência, e duas portas inexploradas

Fonte: [code.claude.com/docs/en/authentication](https://code.claude.com/docs/en/authentication).

### 2.1 A ordem de precedência, documentada

```
1. Credenciais de provedor de nuvem   (CLAUDE_CODE_USE_BEDROCK / _VERTEX / _FOUNDRY)
2. ANTHROPIC_AUTH_TOKEN               → header Authorization: Bearer
3. ANTHROPIC_API_KEY                  → header X-Api-Key
4. apiKeyHelper                       → saída de um script
5. CLAUDE_CODE_OAUTH_TOKEN            → token longo de claude setup-token
6. Credenciais OAuth de assinatura    → o que /login grava   ← o que estudamos 12 relatórios
```

Uma sessão de **Claude apps gateway** fica **fora** dessa lista: é seleção de provedor, e supera até
Bedrock/Vertex/Foundry.

**Detalhes que importam:**
- Com `ANTHROPIC_API_KEY` definido e assinatura ativa, **a chave prevalece depois de aprovada**. Em modo
  interativo você é perguntado uma vez e a escolha é lembrada; **em `-p` a chave é sempre usada quando
  presente**. Isso confirma o cuidado do [R9 §8](09-experimento-da-credencial-sem-refresh-token.md) de
  limpar as três variáveis em todo teste
- `apiKeyHelper`, `ANTHROPIC_API_KEY` e `ANTHROPIC_AUTH_TOKEN` **valem para o CLI e para as superfícies
  que o embrulham** — extensão do VS Code, Agent SDK, GitHub Actions. **O Claude Desktop e as sessões em
  nuvem não chamam `apiKeyHelper` nem leem essas variáveis** (usam OAuth)
- **Claude Code on the Web sempre usa as credenciais de assinatura** — variáveis no sandbox não
  sobrepõem

### 2.2 Porta A · `claude setup-token` — um token OAuth de um ano

```bash
claude setup-token
```

Da documentação:

> *"For CI pipelines, scripts, or other environments where interactive browser login isn't available,
> generate a **one-year OAuth token**. […] The command opens the same browser authorization flow as
> `/login`, and the token prints to the terminal after you approve access. **It does not save the token
> anywhere** — copy it and set it as `CLAUDE_CODE_OAUTH_TOKEN`."*
>
> *"This token **authenticates with your Claude subscription** and requires a Pro, Max, Team, or
> Enterprise plan."*

**O preço, explícito:**

> *"It can only make model requests, so it **can't establish Remote Control sessions or fetch claude.ai
> connectors**. MCP servers you configure locally still work."*

**E mais uma restrição:** *"Bare mode (`--bare`) does not read `CLAUDE_CODE_OAUTH_TOKEN`."*

**O que o [R13 §3.3](13-achados-da-comunidade.md) acrescenta, e que a documentação não diz:** o clauth
usa isso **em produção** desde a issue #52, exatamente para resolver o problema de dois escritores sobre
uma cadeia de uso único. E **os escopos são reduzidos** — `user:inference` + `user:sessions:claude_code`
— o que faz **`/api/oauth/usage` responder 403** para esse token (verificado ao vivo por eles).

> **Se isso valer para o nosso caso, F-1 (renovação com dono único) e F-2 (lock distribuído) deixam de
> ser obrigatórios**, porque um token que não rotaciona não tem o que ser queimado.

### 2.3 Porta B · `apiKeyHelper` — o cliente busca o crachá sozinho

Da documentação de autenticação:

> *"Configure the [`apiKeyHelper`] setting to run a shell script that returns an API key."*
>
> *"**Refresh intervals:** by default, `apiKeyHelper` is called **after 5 minutes or on HTTP 401
> response**. Set `CLAUDE_CODE_API_KEY_HELPER_TTL_MS` for custom refresh intervals."*
>
> *"**Slow helper notice:** if `apiKeyHelper` takes longer than 10 seconds to return a key, Claude Code
> displays a warning notice in the prompt bar showing the elapsed time."*
>
> *"**Helper failures:** when the script exits with an error, times out, or prints nothing, requests fail
> with `Your apiKeyHelper script is failing` **within three attempts**. Before v2.1.208, helper failures
> surfaced as a generic 401 after about ten silent retries."*

Da documentação de settings: roda pelo shell do sistema (`/bin/sh` no Unix, **`cmd` no Windows**), e a
saída é enviada **como `X-Api-Key` e como `Authorization: Bearer`**. Vive apenas no escopo de usuário
(`~/.claude/settings.json`), não em projeto nem local.

**Se um access token de assinatura for aceito por esse caminho, deixam de ser necessários:**

| Recurso | Por quê |
|---|---|
| **R-10** protocolo de lock | não há arquivo em disputa |
| **R-11** escrita atômica | não há escrita |
| **R-12** merge preservando `mcpOAuth` | o arquivo não é tocado |
| a margem de 5 min do [R11](11-sessao-longa-e-a-margem-de-renovacao.md) | o TTL do helper substitui |

**As três ressalvas, e a terceira é a mais séria:**

1. A saída vai nos **dois** headers. Um token `sk-ant-oat01-` provavelmente é aceito no `Bearer`. **Não
   medido.**
2. **A Anthropic classifica esse caminho como "credencial de ambiente", não como assinatura.** A
   documentação diz que `forceLoginOrgUUID` **bloqueia** sessões de `apiKeyHelper` *"since organization
   membership can't be verified for an environment credential"*. Categoria diferente.
3. **Zero dos 13 projetos do levantamento usa qualquer uma das duas portas.** Ou ninguém percebeu, ou
   alguém tentou e não funciona.

### 2.4 Aviso de expiração — nativo desde a v2.1.203

> *"When the login you created with `/login` is within **three days** of expiring, Claude Code shows a
> warning at startup: `Your login expires in 3 days · run /login to renew`."*
> Requer v2.1.203+. **Antes da v2.1.217 o aviso aparecia com cinco dias de antecedência.**

E `/status` mostra uma linha `Login` lendo `Expired — log in again`, com organização e e-mail salvos,
desde a **v2.1.210**. O aviso **nunca bloqueia uma requisição**.

**Não aparece** quando a credencial ativa vem de provedor de nuvem, `ANTHROPIC_API_KEY`,
`ANTHROPIC_AUTH_TOKEN` ou `apiKeyHelper`.

> **Corrige o [R8 §2](08-anatomia-da-credencial-e-arquiteturas.md)**, que apostava nisso como o melhor
> retorno por linha de código do projeto. Continua valendo **agregar** as N contas num painel — inclusive
> as que ninguém abriu, que é justamente onde o aviso individual não chega.

Documentação de erro correspondente: uma vez expirado e sem poder renovar, cada requisição falha com
`Login expired · Please run /login`. **Antes da v2.1.206 isso aparecia como erro de modelo.**

### 2.5 `forceLoginMethod` e `forceLoginOrgUUID`

Managed settings que restringem o login a uma organização Anthropic específica. **Não é o nosso caso**
(contas pessoais), mas o comportamento documentado tem dois detalhes informativos:

- Na v2.1.212+, **todos os caminhos de login** enforçam `forceLoginMethod` — terminal, extensão VS Code,
  Agent SDK, `claude setup-token`, `/install-github-app`, gateway. Antes, só o terminal
- `claude setup-token` e `/install-github-app` **enforçam apenas `forceLoginMethod`**, não o
  `forceLoginOrgUUID` — *"so they can mint a token in a different organization"*
- As duas chaves **bloqueiam sessões autenticadas por `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` ou
  `apiKeyHelper`** — ver §2.3, ressalva 2

---

<a id="3"></a>
## 3. Onde mora a credencial, por plataforma

Da documentação de autenticação, seção *Credential management*, **literal**:

> - *"On **macOS**, credentials are stored in the encrypted macOS Keychain."*
> - *"On **Linux**, credentials are stored in `~/.claude/.credentials.json` with file mode `0600`."*
> - *"On **Windows**, credentials are stored in `%USERPROFILE%\.claude\.credentials.json` and inherit the
>   access controls of your user profile directory, which restricts the file to your user account by
>   default."*
> - *"If you've set the `CLAUDE_CONFIG_DIR` environment variable **on Linux or Windows**, the
>   `.credentials.json` file lives under that directory instead."*
> - *"Claude Code manages `.credentials.json` through `/login` and `/logout`."*

| | Linux | **Windows** | macOS |
|---|---|---|---|
| Formato | arquivo JSON | **arquivo JSON** | Keychain criptografado |
| Caminho | `~/.claude/.credentials.json` | `%USERPROFILE%\.claude\.credentials.json` | service name derivado — ver abaixo |
| Permissão | `0600` | **herda a ACL do diretório de perfil** | — |
| `CLAUDE_CONFIG_DIR` respeitado | ✅ | ✅ **documentado** | ✅ (ver C-2 no [R13 §10](13-achados-da-comunidade.md)) |

**No macOS**, o service name é derivado do config dir —
`Claude Code-credentials-{first8(sha256(CLAUDE_CONFIG_DIR))}` — e existe
`CLAUDE_SECURESTORAGE_CONFIG_DIR` para sobrepor. Não documentado oficialmente; medido por instrumentação
na issue #8 do claude-code-profiles ([R13 §10, C-2](13-achados-da-comunidade.md)).

> **Windows nativo funciona como Linux.** Sem DPAPI, sem Credential Manager. O único diferente é o macOS,
> que está fora do escopo.
>
> **A única perda:** a ACL herdada não é equivalente ao `0600` — ver [R13 §6.2](13-achados-da-comunidade.md).

**Tipos de autenticação suportados no mesmo arquivo:** credenciais claude.ai, credenciais da API Claude,
Microsoft Foundry Auth, Bedrock Auth, Vertex Auth, e tokens de sessão do Claude apps gateway.

---

<a id="4"></a>
## 4. Managed settings e version pinning — o F-6 sem código

Fonte: [code.claude.com/docs/en/settings](https://code.claude.com/docs/en/settings).

### 4.1 Onde ficam os arquivos de configuração

| Escopo | macOS | Linux/WSL | **Windows** |
|---|---|---|---|
| Usuário | `~/.claude/settings.json` | `~/.claude/settings.json` | `%USERPROFILE%\.claude\settings.json` |
| Projeto | `.claude/settings.json` | idem | idem |
| Local | `.claude/settings.local.json` | idem | idem |
| **Gerenciado** | `/Library/Application Support/ClaudeCode/managed-settings.json` | `/etc/claude-code/managed-settings.json` | `C:\Program Files\ClaudeCode\managed-settings.json` |
| Gerenciado (drop-in) | `…/managed-settings.d/*.json` | `/etc/claude-code/managed-settings.d/*.json` | `C:\Program Files\ClaudeCode\managed-settings.d\*.json` |
| **Registro (Windows)** | — | — | `HKLM\SOFTWARE\Policies\ClaudeCode` (admin) e `HKCU\SOFTWARE\Policies\ClaudeCode` (usuário), valor `Settings` como JSON |

**Precedência, do mais forte para o mais fraco:**

```
1. Gerenciado (não sobreponível, salvo exceções documentadas)
2. Argumentos de linha de comando
3. Local  (.claude/settings.local.json)
4. Projeto (.claude/settings.json)
5. Usuário
```

**Regras de permissão mesclam entre escopos** em vez de sobrescrever; um valor restritivo do escopo
gerenciado prevalece.

> **Para o Windows, o registro é a via de Group Policy** — é como se distribui configuração para N
> máquinas sem tocar em cada uma.

### 4.2 As chaves de versão

| Chave | Onde pode aparecer | O que faz |
|---|---|---|
| `autoUpdatesChannel` | usuário, projeto, local, gerenciado | `"latest"` (default) ou `"stable"` — este último fica ~1 semana atrás e **pula releases com regressões graves** |
| `minimumVersion` | settings normais | **piso**: auto-update e `claude update` recusam instalar versão abaixo. Trocar de `latest` para `stable` via `/config` pergunta se você quer ficar na versão atual — e ficar **grava `minimumVersion`** |
| `requiredMinimumVersion` | **só gerenciado** | mínimo obrigatório da organização |
| `requiredMaximumVersion` | **só gerenciado** | máximo obrigatório; o auto-update também respeita esse teto |

**A afirmação central**, da documentação de setup:

> *"The `minimumVersion` pin only constrains updates. **To make Claude Code refuse to start outside a
> version range, use the managed settings `requiredMinimumVersion` and `requiredMaximumVersion`
> instead.**"*

**A ressalva**, da documentação de settings:

> *"`requiredMinimumVersion` and `requiredMaximumVersion` **fail open by design**: an **invalid value** is
> stripped rather than enforced, so a bad policy push cannot prevent Claude Code from starting."*

> **Leitura coerente das duas:** um valor **malformado** é descartado (proteção contra política
> quebrada); uma **versão fora da faixa** impede o arranque. **Vale confirmar empiricamente antes de
> depender disso.**

### 4.3 Como isso resolve o F-6

O [R7 §3](07-catalogo-de-recursos-e-cronograma.md) define **F-6 · uniformidade de versão de cliente**
como necessidade sem solução, e o §5 o lista entre "o que reduz risco de verdade". O
[R13 §2.2](13-achados-da-comunidade.md) mostra que **a versão viaja no corpo da requisição**
(`x-anthropic-billing-header: cc_version=…`), o que torna a uniformidade um requisito e não um
refinamento.

```jsonc
// C:\Program Files\ClaudeCode\managed-settings.json
// ou HKLM\SOFTWARE\Policies\ClaudeCode → Settings
{
  "autoUpdatesChannel": "stable",
  "requiredMinimumVersion": "2.1.220",
  "requiredMaximumVersion": "2.1.224"
}
```

> **F-6 deixa de ser código (R-74, auto-update próprio com SHA-256) e vira um arquivo de configuração
> distribuído.** O que sobra para nós é **distribuir e verificar** esse arquivo — e, se quisermos,
> **medir** a versão de cada máquina, que é grátis (§5.1).

### 4.4 Desligar auto-update

```jsonc
{ "env": { "DISABLE_AUTOUPDATER": "1" } }
```

`DISABLE_AUTOUPDATER` **só para a checagem em segundo plano**; `claude update` e `claude install`
continuam funcionando. Para bloquear **todos** os caminhos, incluindo atualização manual, usar
`DISABLE_UPDATES`. Homebrew, WinGet, apt, dnf e apk **não auto-atualizam por padrão**;
`CLAUDE_CODE_PACKAGE_MANAGER_AUTO_UPDATE=1` faz o Claude Code rodar o upgrade por você nos dois
primeiros.

> ⚠️ **No WinGet o upgrade pode falhar enquanto o Claude Code está rodando, porque o Windows trava o
> executável.**

### 4.5 Outras chaves relacionadas a credencial

| Chave | O que faz |
|---|---|
| `apiKeyHelper` | §2.3 |
| `awsAuthRefresh` | script que modifica o diretório `.aws` (ex.: `aws sso login --profile x`) |
| `awsCredentialExport` | script que imprime credenciais AWS em JSON |
| `sandbox.credentials` | mascaramento/negação de credenciais no sandbox — **só gerenciado** |

**`CLAUDE_SECURESTORAGE_CONFIG_DIR` não aparece na documentação.** Existe; ver §3.

---

<a id="5"></a>
## 5. Superfícies locais observáveis

Inspecionadas nesta máquina em 2026-08-07. **Tudo isto é leitura de arquivo — sem rede, sem quota, sem
observar tráfego.**

### 5.1 `~/.claude/sessions/{pid}.json` — resolve F-5 e mede F-6

Chaves presentes:

```
cwd · entrypoint · kind · messagingSocketPath · name · nameSource
peerProtocol · pid · procStart · sessionId · startedAt · version
```

| Campo | Uso |
|---|---|
| `pid`, `procStart`, `startedAt` | quem está rodando, desde quando — **F-5** |
| `cwd` | em qual projeto (hashear antes de propagar — ver [R13 §7](13-achados-da-comunidade.md) e a distinção metadado/conteúdo) |
| `sessionId` | correlacionar com o `metadata.user_id` que vai para a API |
| **`version`** | **a versão do cliente daquela sessão — F-6, de graça** |
| `entrypoint`, `kind` | CLI, extensão, background, etc. |

O `claude-swap` já lê esse diretório para detecção de sessão viva, junto com liveness de PID
(`process_detection.py:73-86`; no Windows,
`OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION=0x1000)` + `CloseHandle`).

### 5.2 `~/.claude/ide/{pid}.lock`

```
authToken · ideName · pid · runningInWindows · transport · workspaceFolders
```

Diz **qual editor** está aberto e em **quais pastas**. E o campo `runningInWindows` mostra que o cliente
distingue Windows nativo de WSL.

### 5.3 `~/.claude/projects/**/*.jsonl` — transcrições

**2.761 arquivos** nesta máquina. Campos estruturais presentes (contados sem ler conteúdo de conversa):

```
"type":"message" (103.446) · "type":"assistant" (51.469) · "stop_reason":"tool_use" (48.748)
"type":"user" (26.226) · "type":"tool_use" (24.014) · "type":"tool_result" (24.006)
"is_error":false (13.257) · "type":"thinking" (15.285) · "stop_reason":"end_turn" (2.702)
```

> **`is_error` existe** — erros de ferramenta são registrados. **Se um erro de API cai ali é hipótese não
> verificada**, e vale ~1 h para responder. Se cair, é um segundo sensor sem custo de rede, redundante
> com o `StopFailure`.

### 5.4 `~/.claude/daemon/`

```
control.key  (32 bytes)  ·  dispatch  (0 bytes)  ·  roster.json
roster.json → { proto: number, supervisorPid: number, updatedAt: number, workers: object }
```

O Claude Code tem um **daemon próprio com supervisor e workers**, usado para tarefas em segundo plano.
Nesta máquina os arquivos têm mtime de 2026-07-10 — inativo. **Não é superfície pública; anotado para não
ser confundido com o nosso.**

### 5.5 Todos os diretórios de `~/.claude`

```
agent-memory · agents · backups · cache · chrome · .claude · commands · daemon · debug
file-history · hooks · ide · jobs · node_modules · paste-cache · plugins · projects
rules · session-env · sessions · shell-snapshots · skills · tasks · teams
```

Relevantes para nós: `sessions`, `ide`, `projects`, `hooks`, `plugins` (hardcoded, ver
[R13 §6.14](13-achados-da-comunidade.md)), `debug`.

### 5.6 Estrutura real da credencial nesta máquina

```jsonc
{
  "claudeAiOauth": {
    "accessToken":            108 chars,   // prefixo sk-ant-oat01-
    "refreshToken":           108 chars,   // prefixo sk-ant-ort01-
    "expiresAt":               13 dígitos, // epoch em MILISSEGUNDOS
    "refreshTokenExpiresAt":   13 dígitos,
    "scopes":                  99 chars,
    "subscriptionType":         3 chars,   // "max"
    "rateLimitTier":           22 chars
  },
  "mcpOAuth": { /* 7 servidores */ },
  "organizationUuid": "…"
}
```

E em `~/.claude.json`: **`machineID` (64 caracteres hex = 256 bits)**, `userID` (64 chars), e o bloco
`oauthAccount` com 19 campos, entre eles `accountUuid`, `emailAddress`, `organizationUuid`,
`organizationRole`, `seatTier`, `userRateLimitTier`.

> `machineID` é o "Device ID" que o [R2 §1.4](02-dossie-aprofundado.md) descreve como enviado junto com
> `account_uuid` e `organization_uuid`. **Fica dentro do `CLAUDE_CONFIG_DIR`**, então um config dir novo
> gera um device novo.
>
> ⚠️ **O `.credentials.json` tem 5 chaves compartilhadas + 2 do slot** — ver
> [R13 §5.6](13-achados-da-comunidade.md). O bloco acima é o desta máquina, que não usa
> `trustedDeviceToken` nem os três `mcp*` extras.

---

<a id="6"></a>
## 6. Windows nativo, oficialmente

Fonte: [code.claude.com/docs/en/setup](https://code.claude.com/docs/en/setup).

### 6.1 Requisitos e instalação

| | |
|---|---|
| SO | **Windows 10 1809+** ou Windows Server 2019+ |
| Hardware | 4 GB+ RAM, x64 ou **ARM64** |
| Shell | Bash, Zsh, **PowerShell ou CMD** |
| PowerShell | `irm https://claude.ai/install.ps1 \| iex` |
| CMD | `curl -fsSL https://claude.ai/install.cmd -o install.cmd && install.cmd && del install.cmd` |
| WinGet | `winget install Anthropic.ClaudeCode` (**não auto-atualiza**) |
| npm | plataformas `win32-x64` e `win32-arm64` disponíveis; requer Node 22+ desde a v2.1.198 (mas o binário instalado **não usa Node em runtime**) |

**Não precisa de Administrador** para instalar.

### 6.2 A tabela oficial de escolha

| Opção | Requer | **Sandboxing** | Quando usar |
|---|---|---|---|
| **Windows nativo** | nada; Git for Windows é opcional | ❌ **não suportado** | projetos e ferramentas nativos de Windows |
| **WSL 2** | WSL 2 habilitado | ✅ suportado | toolchains Linux ou execução sandboxed |
| WSL 1 | WSL 1 habilitado | ❌ | se WSL 2 indisponível |

> **A única perda funcional documentada do Windows nativo é o sandboxing.**

### 6.3 Bash vs PowerShell como ferramenta

- **Sem Git for Windows:** o Claude Code roda comandos pela **ferramenta PowerShell**
- **Com Git for Windows:** usa **Git Bash** para a ferramenta Bash. Se não encontrar:

```jsonc
{ "env": { "CLAUDE_CODE_GIT_BASH_PATH": "C:\\Program Files\\Git\\bin\\bash.exe" } }
```

- Com Git for Windows instalado, a ferramenta PowerShell está em rollout progressivo como opção
  adicional: `CLAUDE_CODE_USE_POWERSHELL_TOOL=1` para optar, `0` para sair

### 6.4 Desinstalação — confirma os caminhos

```powershell
Remove-Item -Path "$env:USERPROFILE\.local\bin\claude.exe" -Force
Remove-Item -Path "$env:USERPROFILE\.local\share\claude" -Recurse -Force
Remove-Item -Path "$env:USERPROFILE\.claude" -Recurse -Force
Remove-Item -Path "$env:USERPROFILE\.claude.json" -Force
```

> **Confirma que `%USERPROFILE%\.claude` e `%USERPROFILE%\.claude.json` são os caminhos reais** — e note
> a mesma assimetria do Linux: **`.claude.json` fica na home, não dentro de `.claude\`**.

A extensão do VS Code, o plugin JetBrains e o app Desktop **também escrevem em `~/.claude/`** — o
diretório é recriado se qualquer um deles rodar depois da remoção.

---

<a id="7"></a>
## 7. Integridade de binário e assinatura

Relevante para o F-6 e para distribuir o nosso próprio binário com a mesma disciplina.

### 7.1 O que a Anthropic publica

- Cada release publica um **`manifest.json` com checksums SHA-256 de todos os binários**, e o manifesto é
  **assinado com GPG** — verificar a assinatura do manifesto verifica transitivamente cada binário
- Chave em `https://downloads.claude.ai/keys/claude-code.asc`; **fingerprint
  `31DD DE24 DDFA B679 F42D 7BD2 BAA9 29FF 1A7E CACE`**
- Assinaturas de manifesto disponíveis **a partir da release 2.1.89**; anteriores têm checksums sem
  assinatura destacada

```bash
REPO=https://downloads.claude.ai/claude-code-releases
VERSION=2.1.89
curl -fsSLO "$REPO/$VERSION/manifest.json"
curl -fsSLO "$REPO/$VERSION/manifest.json.sig"
gpg --verify manifest.json.sig manifest.json
```

### 7.2 Assinaturas de plataforma

| | |
|---|---|
| **macOS** | assinado por "Anthropic PBC" e **notarizado pela Apple**. `codesign --verify --verbose ./claude` |
| **Windows** | assinado por "Anthropic, PBC". `Get-AuthenticodeSignature .\claude.exe` |
| **Linux** | binários **não** são individualmente assinados; a integridade vem do manifesto GPG, ou do gerenciador de pacotes (apt/dnf/apk têm repositórios assinados) |

### 7.3 O contraste com o que o levantamento faz

| | |
|---|---|
| Anthropic | manifesto **assinado com GPG** + Authenticode + notarização Apple |
| better-ccflare | **`.exe` assinado com Authenticode via SignPath** — só o PE; ELF/Mach-O passam sem assinatura |
| caam | instalação assinada com **cosign** — mas a verificação **falhava aberta** (issue #59) |
| claude-code-profiles | **`SHA256SUMS` não assinado**, vindo pelo mesmo canal do artefato |

> **Para o kyōmei:** manifesto assinado (cosign ou minisign) + Authenticode no `.exe`. E a verificação
> **falha fechada** — a issue #59 do caam é o lembrete de por quê.

---

<a id="8"></a>
## 8. Extrato do CHANGELOG relevante

Filtrado do `CHANGELOG.md` de `anthropics/claude-code`, mais recente primeiro.

### Credenciais e autenticação

| Versão | Entrada |
|---|---|
| 2.1.224 | *"Added sandbox credential-masking options: `extract` and `onExtractNoMatch` for structured env values, `decode: "jwt"` with `maskClaims` for JWT-aware masking, and `awsPairs`/`sigv4`"* |
| 2.1.221 | *"Fixed Bedrock authentication with AWS SSO named profiles failing in desktop-managed sessions **on Windows machines that set a stray `HOME` environment variable**"* |
| 2.1.217 | *"Fixed corporate mTLS, TLS-verify, OAuth scope, and proxy settings being ignored in Claude Desktop sessions"* |
| 2.1.207 | *"Fixed an indefinite hang **on Windows** when AWS credential resolution stalls"* |
| 2.1.200 | *"Fixed background sessions silently stopping mid-turn after sleep/wake or when reopening a stalled session"* |

> **`HOME` "perdido" no ambiente Windows já causou bug de autenticação.** Anotar.

### Windows

| Versão | Entrada |
|---|---|
| 2.1.224 | *"Fixed **Windows paths with `\u`-prefixed segments** (like `C:\Users\unicorn`) being corrupted into CJK characters"* |
| 2.1.221 | *"Fixed `CLAUDE_CODE_GIT_BASH_PATH` on Windows exiting or being used as bash when the path isn't a bash/sh binary"* · *"Improved Windows startup: process creation times are now read via a **native kernel32 call** instead of spawning PowerShell"* |
| 2.1.218 | *"Fixed **Windows worktree removal deleting files outside the worktree** when an NTFS junction or directory symlink"* |
| 2.1.217 | *"Fixed PowerShell permission checks mishandling paths containing quote characters on Windows"* |
| 2.1.207 | *"Fixed `/background` and `claude --bg` failing with EUNKNOWN on Windows **when Group Policy blocks PowerShell 5.1**"* |
| 2.1.205 | *"Fixed a Windows crash when the directory Claude was launched from is deleted, locked, or unmounted"* |

> A entrada da 2.1.218 é a mesma classe do PR #159 do claude-swap ([R13 §6.5](13-achados-da-comunidade.md)):
> **junction tratada como diretório comum destrói o alvo.** Aconteceu com o próprio Claude Code.

### Hooks

| Versão | Entrada |
|---|---|
| 2.1.219 | *"Added `DirectoryAdded` hook that fires after `/add-dir` or the SDK `register_repo_root` control request registers a new working directory mid-session"* |
| 2.1.212 | *"Changed `SessionStart` hooks to report source `"fork"` when a session begins as a fork instead of `"resume"`"* |
| 2.1.207 | *"Plugin hooks/monitors/MCP headersHelper: `${user_config.*}` in shell-form commands is now rejected"* |

### MCP

| Versão | Entrada |
|---|---|
| 2.1.224 | *"Fixed MCP tools that connect mid-turn being deferred for tool search without their names announced to the model"* |
| 2.1.219 | *"Added HTTP status and error text to `claude mcp list` and `/mcp` when a server fails to connect"* |
| 2.1.218 | *"Fixed MCP servers from `--mcp-config` not being connected before the first turn in print mode"* |
| 2.1.211 | *"Fixed plugin MCP servers not reconnecting after an idle web session woke"* |
| 2.1.198 | *"Added startup notice when MCP servers need authentication, pointing at `/mcp`"* |
| 2.1.191 | *"Improved MCP OAuth: discovery and token requests now retry once after transient network errors"* |

### Proxy, base URL e Remote Control

| Versão | Entrada |
|---|---|
| 2.1.224 / 2.1.222 | *"Fixed stream idle timeout firing on custom `ANTHROPIC_BASE_URL` gateways despite server keep-alive pings"* |
| 2.1.221 | *"Improved tool search on Google Vertex AI: re-enabled for Claude 4.5-generation and newer models"* · *"Changed Remote Control auto-start so **repo-local settings can no longer turn it on**"* |
| 2.1.217 / 2.1.207 | *"Fixed startup connectivity check hanging behind an HTTPS proxy; it now uses the same proxy-aware transport as API requests"* |
| **2.1.198** | ***"Remote Control is now disabled when `ANTHROPIC_BASE_URL` points at a non-Anthropic host"*** — confirma o [R5 §3k](05-testes-empiricos.md) |

### Daemon e sessões em segundo plano

| Versão | Entrada |
|---|---|
| 2.1.224 | *"Fixed plugin install records being silently corrupted when the same plugin is installed in multiple projects"* |
| 2.1.212 | *"Added `/subtask` for launching subagents within a session"* |
| 2.1.207 | *"Fixed `claude rm` leaving the removed job in the daemon roster"* |
| 2.1.205 | *"Fixed background daemon auto-upgrade failure **silently killing all running background sessions**"* |
| 2.1.200 | *"Fixed background-agent daemon on Linux **killing itself and every running agent every ~50 seconds** after unclean shutdown"* |

---

<a id="9"></a>
## 9. O que isso substitui no nosso catálogo

| Item do catálogo | Estado antes | Estado agora |
|---|---|---|
| **R-33** gatilho por 429 · **R-34** por 529 | impossíveis no chaveiro (servidor cego ao tráfego) | ✅ **hook `StopFailure`** com matchers `rate_limit` e `overloaded` |
| Parte de **R-85** detecção de ban | dependia de parsear erro do upstream num proxy | ✅ matchers `oauth_org_not_allowed` e `billing_error` — **com a ressalva do [R13 §3.7](13-achados-da-comunidade.md): 403 é indeterminado, só 401 é conclusivo** |
| **F-5** quem está usando o quê | precisava de observação de tráfego | ✅ **ler `~/.claude/sessions/*.json`** |
| **F-6** uniformidade de versão | sem solução; era o único F-* sem fase | ✅ **managed settings + registro do Windows**, sem código |
| **R-74** auto-update com SHA-256 | seria a implementação do F-6 | ⬇️ **rebaixado** — a plataforma já faz. Sobra distribuir e verificar o arquivo de política |
| **R-40** quota passiva dos headers | "privilégio de quem tem o tráfego" | ✅ **requisição mínima de ~10 tokens** ([R13 §9.9](13-achados-da-comunidade.md)) — não é passiva, mas é barata e evita o endpoint estrangulado |
| Aviso de expiração do refresh token | seria recurso novo nosso | ⬇️ **nativo desde a v2.1.203.** Sobra **agregar** as N contas num painel |
| **F-1** dono único · **F-2** lock distribuído | obrigatórios | ⚠️ **possivelmente desnecessários** se `claude setup-token` servir — ver §2.2 e [R13 §3.3](13-achados-da-comunidade.md) |
| **R-10/R-11/R-12** lock, escrita atômica, merge | núcleo da fase 0 | ⚠️ **possivelmente desnecessários** se `apiKeyHelper` servir — ver §2.3 |

### Os testes que decidem

| # | Teste | Custo | O que decide |
|---|---|---|---|
| **A** | `apiKeyHelper` aceita access token de assinatura? Vem da assinatura ou de "extra usage"? | ~30 min | **elimina R-10, R-11, R-12 e a margem de 5 min** |
| **B** | `claude setup-token` — o token de 1 ano funciona? Escopos? Billing? | ~30 min | **elimina F-1 e F-2**. Já validado em produção pelo clauth, falta confirmar aqui |
| **C** | O mesmo token serve **duas origens simultâneas**? (Device IDs distintos → depois IPs distintos) | ~40 min | **se o chaveiro é viável.** Continua sendo o fundamental |
| **D** | `SessionStart` dispara antes ou depois da leitura da credencial? | ~15 min | se a semeadura pega já na primeira sessão |
| **E** | `StopFailure` dispara de fato num 429 real? | ~20 min | se a troca reativa existe |
| **F** | A requisição mínima de ~10 tokens devolve os headers de rate limit? | ~15 min | o mecanismo da fase 2 |
| **G** | `requiredMinimumVersion`/`requiredMaximumVersion` de fato impedem o arranque? | ~15 min | se o F-6 é mesmo grátis |
| **H** | Um erro de API aparece nos `.jsonl` de `projects/`? | ~1 h | segundo sensor, redundante com E |

**A, B e C somam ~1 h 40 min e podem cortar semanas de escopo.**
