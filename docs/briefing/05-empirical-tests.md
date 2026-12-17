# Relatório 5 — Testes empíricos executados

> **Data:** 2026-08-04 · Todos os resultados abaixo vêm de execução real nesta máquina.
> Claude Code CLI 2.1.221 · claude-swap 0.24.1 · teamclaude 1.1.11 · Linux, node 24.19.0

---

## 1. O método: testar sem risco

A descoberta que viabilizou tudo: **os arquivos `.enc` do cofre do claude-swap são base64 de JSON
legível**, com `accessToken` e `refreshToken` completos.

```bash
base64 -d < ~/.local/share/claude-swap/credentials/.creds-2-EMAIL.enc | jq keys
# → ["claudeAiOauth","mcpOAuth"]
```

Isso permite alimentar qualquer ferramenta com as duas contas **sem nenhum login no navegador**, e
testar tudo em diretórios isolados.

**Prova de que o método é seguro:** o `mtime` de `~/.claude/.credentials.json` permaneceu
`16:11:54` do início ao fim da bateria de testes, e os 7 servidores MCP continuam presentes. Nenhum
teste encostou na credencial viva.

---

## 2. Teste 1 — Isolamento por `CLAUDE_CONFIG_DIR`

**Pergunta:** o mecanismo da família claude-code-profiles / ccs funciona no CLI?

**Resultado: sim, mas exige DOIS arquivos.**

| Semeadura do diretório | `claude auth status` reporta |
|---|---|
| só `.credentials.json` | `loggedIn=true`, `subscriptionType=max`, **`email=null`** |
| `.credentials.json` **+** `.claude.json` | e-mail correto e distinto por diretório |

Ou seja: **a credencial prova quem você é, mas não diz quem você é.** A identidade mora no bloco
`oauthAccount` do `.claude.json`. É exatamente por isso que o claude-swap mexe nos dois arquivos, e
por que uma troca que só copia a credencial deixa o estado meio quebrado.

Descoberta secundária: com `CLAUDE_CONFIG_DIR` setado, o Claude Code procura o `.claude.json`
**dentro** do diretório de config, não na home.

**Chamadas reais à API, com as duas contas em paralelo:**

| Diretório | Conta | exit | Tempo |
|---|---|---|---|
| `cfg-1` | account-a@example.invalid | 0 | 5309 ms |
| `cfg-2` | account-b@example.invalid | 0 | 5338 ms |

As duas responderam corretamente. **Contas paralelas no CLI funcionam.**

---

## 3. Teste 2 — teamclaude como proxy

**Instalação isolada** (o `npm i -g` falhou por falta de permissão, o que acabou sendo melhor):

```bash
npm i --prefix <scratch>/tc @karpeleslab/teamclaude    # 1 pacote, 498 ms
export TEAMCLAUDE_CONFIG=<scratch>/teamclaude.json     # config isolada
export TEAMCLAUDE_DISABLE_AUTOUPDATE=1
```

**Importação sem navegador — funcionou nas duas contas:**

```
Detected Claude Max account: account-a@example.invalid    → Added account
Detected Claude Max account: account-b@example.invalid      → Added account
```

**Servidor no ar em 1 segundo**, porta 3456 (a 8080 estava ocupada por outro serviço).

### Resultados medidos

| Métrica | Valor |
|---|---|
| Latência direta (linha de base) | **5309 ms** |
| Latência através do proxy | **5581 ms** |
| **Overhead do proxy** | **+272 ms (~5%)** |
| Latência com conta fixada | 5722 ms |
| Requisições por `claude -p` | **3** (o CLI faz mais de uma chamada por prompt) |

### Fixação de conta — o teste decisivo para o seletor no VSCode

Apontando `ANTHROPIC_BASE_URL` para `http://127.0.0.1:3456/tc-acct/<email>`:

```
antes:  [conta1] req=3   [conta2] req=0
depois: [conta1] req=3   [conta2] req=3     ← a conta 2 atendeu
```

**Funciona.** Uma extensão do VSCode pode forçar uma conta específica só mudando a URL base — sem
mexer em credencial, sem reiniciar nada.

### Quota real capturada dos headers da Anthropic

| Conta | 5h | 7d |
|---|---|---|
| account-a@example.invalid | 36% | **82%** |
| account-b@example.invalid | 1% | 2% |

O proxy lê isso passivamente do tráfego, sem chamada extra à API — diferente do claude-swap, que faz
polling no endpoint `/api/oauth/usage`.

---

## 3b. Teste 3 — CC-Router como proxy round-robin

Instalado isolado (`npm i --prefix <scratch>/ccr ai-cc-router`), versão **0.6.2**.

**Cuidado descoberto:** o `cc-router setup` **reescreve o `~/.claude/settings.json` automaticamente**.
Foi evitado — o teste usou `start --accounts <path> --port 3457`, que permite isolamento total. O md5 do
`settings.json` foi conferido antes e depois: **inalterado**.

**Formato do `accounts.json`:** um **array puro**, não um objeto com chave `accounts`. Descoberto na
marra — a primeira tentativa quebrou com `TypeError: records.map is not a function`. Campos por conta:
`id`, `label`, `provider` (`anthropic_subscription`), `enabled`, `accessToken`, `refreshToken`,
`expiresAt`, `sessionLimitPercent`, `weeklyLimitPercent`.

**Resultado — round-robin funciona e distribui igualmente:**

```
2 prompts  →  acct-1 requests=2 errors=0 healthy=true
              acct-2 requests=2 errors=0 healthy=true
```

Diferença de comportamento relevante: o teamclaude manda **tudo para uma conta** até ela chegar a 98%
de quota, enquanto o CC-Router **alterna a cada requisição**. São filosofias opostas — e a do teamclaude
preserva cache de prompt, a do CC-Router não.

### Comparativo de latência (mesmo prompt, mesma máquina)

| Rota | Tempo | Overhead |
|---|---|---|
| Direto para `api.anthropic.com` | **5309 ms** | linha de base |
| Através do **teamclaude** | 5581 ms | **+272 ms (+5%)** |
| Através do **CC-Router** | 6041 ms | **+732 ms (+14%)** |

O teamclaude é quase três vezes mais leve. Provável explicação: ele usa transporte HTTP/1.1 com pool de
sockets (mudança feita na issue #106), enquanto o CC-Router acrescenta camadas de tradução de protocolo.

---

## 3c. Teste 4 — o claude-swap preserva os logins de MCP?

**Origem da pergunta:** o README do `MAbbasRaza/claude-code-multi-account-manager` documenta que trocar
`.credentials.json` por inteiro **destrói os logins de MCP**, porque o arquivo guarda `mcpOAuth` ao lado
de `claudeAiOauth`. Ele propõe um teste de aceitação: conferir se o bloco `mcpOAuth` continua
byte-idêntico depois de uma troca.

**Aplicado ao claude-swap 0.24.1, com 7 servidores MCP:**

```
ANTES          conta=account-a@example.invalid   mcp=7  hash=786d3c8f9cbb7161
após → 2       conta=account-b@example.invalid     mcp=7  hash=786d3c8f9cbb7161
de volta → 1   conta=account-a@example.invalid   mcp=7  hash=786d3c8f9cbb7161
```

**PASSA.** Hash idêntico nas três leituras. O claude-swap troca a conta sem tocar num byte do bloco
`mcpOAuth`.

**Isto encerra a dúvida da seção 8 do [Relatório 4](04-viabilidade-vscode.md):** o dano aos refresh
tokens de MCP **não** foi causado pelo claude-swap. Foi o `claude auth logout`. As duas hipóteses que eu
não conseguia separar agora estão separadas por evidência.

> **Use este teste como critério de aceitação** para qualquer ferramenta de troca de credencial, antes
> de confiar nela com MCP configurados:
> ```bash
> jq -Sc '.mcpOAuth' ~/.claude/.credentials.json | sha256sum   # antes e depois da troca
> ```

### ⚠️ [rev.3] Este critério tem falso positivo — corrigido

**O hash acima só vale numa janela curta.** Descoberto em 2026-08-04, na segunda sessão: os tokens MCP
**renovam sozinhos**. Os quatro servidores Cloudflare desta máquina têm TTL de **1 hora** e reescrevem
suas entradas em `mcpOAuth` sem que ninguém faça nada.

Medido: o hash mudou de `786d3c8f…` para `664fc713…` entre duas verificações, com `mtime` da credencial
em 21:19:08 — **enquanto nenhuma troca de conta acontecia**. Só a renovação natural da Cloudflare.

Um teste que compara bytes acusa dano onde houve saúde. O que importa não é se o conteúdo mudou, e sim
se **algum servidor sumiu**:

```bash
# CORRETO — compara presença, não conteúdo
jq -S '.mcpOAuth | keys' ~/.claude/.credentials.json    # antes e depois da troca
```

| Observação | Diagnóstico |
|---|---|
| Mesmas chaves, valores diferentes | **saudável** — renovação natural |
| Chave ausente depois | **dano** — foi isso que o `logout` causou |
| Chave presente mas sem `refreshToken` | **dano parcial** — vale checar também |

O hash bruto continua útil como **verificação rápida**, desde que as duas leituras fiquem a segundos
uma da outra. Como **teste automatizado**, use a comparação de chaves.

---

## 3d. Teste 5 — teamclaude-rs (`tcr`), e o custo do padrão

Compilado do fonte (`cargo install --root <scratch>/rust-tools --git ... --locked`), versão **0.1.0**.
Não há binário pronto; cargo 1.97.1 já estava na máquina.

**Reaproveitou a config do teamclaude Node sem alteração** — é drop-in compatível. `tcr --config <path>`
e `--port` dão isolamento total (o `--config` só vale na forma de servidor, não nos subcomandos).

### Achado 1 — não tem API de gestão

Sondagens em `/teamclaude/status` foram **encaminhadas para a API real da Anthropic** (HTTP 404), uma por
conta, alternadamente. Ao contrário do teamclaude Node, o `tcr` **não expõe endpoint de controle** — o
estado só sai pelos subcomandos `status` / `accounts`, que leem o caminho de config padrão.
**Isso o torna pior para um seletor no VSCode**, que precisaria de superfície HTTP.

### Achado 2 — o padrão custa 47% de latência

Com a config padrão, ele faz **round-robin estrito, alternando conta a cada chamada** — inclusive dentro
de um mesmo `claude -p`. Como o cache de prompt da Anthropic é escopado à conta, toda chamada pega cache
frio.

| Configuração | Latência | Contas que atenderam |
|---|---|---|
| padrão (`sessionAffinity` desligado) | **9063 ms** | alternando 0,1,0,1… |
| `"sessionAffinity": true` | **6150 ms** | todas na mesma conta |

**Uma única flag de configuração corta 32% do tempo.** É a demonstração empírica mais clara de por que
a stickiness importa — e o padrão do projeto é o lado errado dela.

### Tabela consolidada de latência (mesmo prompt, mesma máquina)

| Rota | Latência | Overhead |
|---|---|---|
| Direto para `api.anthropic.com` | **5309 ms** | linha de base |
| teamclaude (Node) | 5581 ms | +5% |
| CC-Router | 6041 ms | +14% |
| tcr **com** `sessionAffinity` | 6150 ms | +16% |
| tcr **padrão** | 9063 ms | **+71%** |

O teamclaude Node continua o mais leve — provavelmente pelo transporte HTTP/1.1 com pool de sockets
adotado na issue #106 dele, somado à sua stickiness de 98% por padrão.

---

## 3e. Teste 6 — clauth (parcial, por limitação de interface)

Compilado de crates.io, versão **0.14.0**. Superfície rica: `start` (perfil com `CLAUDE_CONFIG_DIR`
próprio), `which`, `list`, `status --json`, `daemon`, `resume`, e um **servidor MCP** (`clauth mcp`) que
expõe os perfis a uma sessão viva do Claude Code.

**Não foi possível executar o teste de aceitação.** Registrar uma conta exige a TUI (ação
"+ new from current profile") ou `clauth login`, que abre o navegador. Não há caminho de import por CLI —
`login` só aceita `--base-url`/`--api-key` para contas de API key.

**O que deu para verificar, por leitura de código:**

- Ele **conhece e protege o `mcpOAuth` explicitamente**. Comentários em `src/claude.rs`:
  *"deleting the live file (and its unrelated `mcpOAuth`) outright"* (como risco a evitar) e
  *"keeping unrelated keys like `mcpOAuth`"*. Em `src/keychain.rs`: *"`account = "unknown"` holds MCP
  tokens (`mcpOAuth`), not the login"*.
- Documenta o escopo da troca: *"Uma troca substitui esses dois no lugar e deixa o resto de `~/.claude/`
  intacto"* — os dois sendo `.credentials.json` e o bloco `env` do `settings.json`.
- **Ponto de atenção não resolvido:** o código usa symlink (`symlink_metadata`,
  `force_link_profile_credentials`). A issue #76561 do Claude Code relata que escritas de credencial
  **substituem symlinks** — vale verificar antes de confiar.

**Veredito parcial:** desenho consciente dos riscos certos, e o plugin MCP é o recurso mais interessante
do levantamento inteiro (trocar de conta de dentro da sessão, sem extensão). Mas o teste de aceitação
fica pendente de uma sessão interativa.

---

## 3f. Teste 7 — better-ccflare (com login de navegador)

Compilado do fonte (`bun install` + `bun run build`; o binário sai em `apps/cli/dist/`, não em
`dist/`). Rodado com `BETTER_CCFLARE_DB_PATH` apontando para um banco descartável.

**Cadastro da conta:** exigiu OAuth no navegador. O caminho de menor atrito foi
`POST /api/oauth/init` → o usuário abre a URL e autoriza → `POST /api/oauth/callback` com
`{sessionId, code}`, aceitando o código no formato `código#state`.

⚠️ **A sessão OAuth vive 10 minutos.** Duas tentativas expiraram antes de completar. O código também
queima junto, porque está atrelado ao desafio PKCE daquela sessão.

### Latência — o mais leve de todos

Medida com linha de base refeita **na mesma conta e no mesmo momento**, para ser justa:

| Rota | Medições | Média |
|---|---|---|
| Direto (conta 2, agora) | 4615, 5478 ms | **5047 ms** |
| Através do better-ccflare | 5082, 5166 ms | **5124 ms** |

**Overhead de ~77 ms (+1,5%)** — dentro do ruído. É o proxy mais leve do conjunto testado.

### Quatro estratégias, todas funcionais

`GET /api/strategies` devolve `["session","least-used","session-affinity","session-drain-soonest"]`, e
todas trocam ao vivo por `POST /api/config/strategy`. **O ccflare original tinha só `session`** — o autor
havia removido as demais alegando risco de banimento. O fork restaurou o leque, confirmando na prática
que aquela remoção era opinião, não restrição técnica.

### Outros achados

- **`/health` devolve HTTP 503 quando o pool está vazio.** Quem colocar esse endpoint atrás de um
  supervisor ou healthcheck de container terá laço de reinício antes do primeiro cadastro.
- Lê o rate limit real dos headers: `allowed_warning (2076m)`, com `rateLimitReset` em ISO.
- Contabiliza ~6 requisições por `claude -p`, contra 3 do teamclaude — granularidades diferentes.
- **Teste de aceitação do `mcpOAuth`: passa trivialmente** (hash `786d3c8f9cbb7161` antes e depois).
  Esperado: proxies não tocam em `~/.claude/`.

---

## 3g. Correção ao modelo de risco: grant novo ≠ revogação

**Descoberta empírica desta rodada.** Depois de mintar uma família de tokens totalmente nova para a
conta 2 via OAuth no navegador, verifiquei o cofre do claude-swap:

```
2: account-b@example.invalid
   • stored backup: fresh, refresh token yes, expires 23:53
```

**A cópia guardada continuou válida.** Ou seja:

| Ação | Efeito nas outras cópias |
|---|---|
| `claude auth logout` | **revoga** a família — todas as cópias morrem |
| Novo login OAuth (navegador) | **grant paralelo** — as cópias existentes sobrevivem |
| Uso do refresh token | rotaciona: quem tiver a cópia antiga fica obsoleto |

Isso corrige o alerta que eu havia dado. O perigo real de registrar uma conta em várias ferramentas
**não é o cadastro em si** — é duas delas *renovando* o mesmo token concorrentemente. Cadastrar é
seguro; deixar dois proxies ativos sobre as mesmas contas é que não é.

---

## 3h. Teste 8 — clauth, completo (semeando o perfil, sem TUI e sem navegador)

A TUI e o `clauth login` exigiam interação. **Contornado semeando o armazenamento direto**, depois de
descobrir a estrutura no fonte:

```
~/.clauth/profiles.toml              →  profiles = ["conta2"]
~/.clauth/profiles/conta2/credentials.json  →  cópia do cofre do claude-swap
~/.clauth/profiles/conta2/config.toml       →  vazio (todos os campos são Option/default)
```

Reconhecimento imediato, com o plano lido da credencial: `conta2  Max`.

### Interface JSON — a melhor do levantamento

`clauth status --json` devolve `schema: 1`, com `active_profile`, `pending_switch`, `wrap_off`,
`refresh_interval_ms` e, por perfil: `name`, `active`, `provider`, `tier`, `has_live_session`,
`auth_status`, `fetch_status`, `stale`, `fetched_at`, `next_refresh_at`, `auto_start`,
`bell_threshold`, `fallback`, `windows`, `third_party`.

### Servidor MCP — o recurso mais original do levantamento

`clauth mcp` responde JSON-RPC e expõe **cinco ferramentas**:

| Ferramenta | O que faz |
|---|---|
| `list_profiles` | uso em cache, **zero quota** |
| `which` | qual perfil é dono da credencial da sessão |
| `switch` | religa o perfil ativo global |
| **`delegate`** | **manda um prompt headless para outra conta** — gasta a janela dela, trava de profundidade 1 |
| `delegate_result` | busca resultado de um `delegate` em background |

O `delegate` dispensa a troca de conta: você usa a quota da outra conta **de dentro da sessão atual**.
É uma resposta melhor ao problema original do que um seletor.

### Terceira fonte sobre a sessão viva

As instruções do MCP afirmam, sobre o `switch`:

> *"repoints the global `~/.claude` credentials THIS session reads; **Claude Code reloads them on its
> next token refresh**, so this session would start acting as the switched profile mid-task."*

É a afirmação mais precisa que encontrei, porque diz **quando**: na próxima renovação de token, não
instantaneamente. Alinha com a issue #47 do claude-swap.

---

## 3i. Teste 9 — clankermux

Fork de terceira geração (ccflare → better-ccflare → clankermux). Compilado com bun; isolado por
`CLANKERMUX_DB_PATH` e `CLANKERMUX_CONFIG_PATH`. Cadastro por OAuth de navegador, mesmo fluxo
`POST /api/oauth/init` → autorizar → `POST /api/oauth/callback`.

| Métrica | Valor |
|---|---|
| Latência | 4905, 5567 ms → média **5236 ms** |
| Overhead sobre a base (5047 ms) | **+189 ms (+3,7%)** |
| Estratégias | **2** — `session`, `least-used` |
| `/health` | forma idêntica à do better-ccflare (mesma linhagem) |

**Tem menos estratégias que o better-ccflare** (2 contra 4), apesar de ser o fork mais recente.

---

## 3j. Tabela final de latência

Todas as medições com o mesmo prompt. A base foi refeita na conta 2 no mesmo período dos testes de
proxy, para comparação justa.

| Rota | Média | Overhead |
|---|---|---|
| **Direto** (base recente, conta 2) | **5047 ms** | — |
| better-ccflare | 5124 ms | **+1,5%** |
| clankermux | 5236 ms | +3,7% |
| teamclaude (Node) | 5581 ms | +5%¹ |
| CC-Router | 6041 ms | +14%¹ |
| tcr **com** `sessionAffinity` | 6150 ms | +16%¹ |
| tcr **padrão** | 9063 ms | **+71%**¹ |

¹ medidos contra a base anterior (5309 ms, conta 1); a diferença entre as duas bases é ~5%, dentro do
ruído, mas vale saber que não foram simultâneos.

---

## 3k. [rev.3] Teste 10 — a busca de ferramentas MCP atrás de um proxy

**Pergunta:** um proxy em `ANTHROPIC_BASE_URL` realmente elimina a busca de ferramentas MCP? Essa
afirmação sustentava a decisão "não use proxy" do [Relatório 6](06-handoff-e-brief-do-projeto.md).

**Resposta: não elimina. Vem desligada por padrão e pode ser religada.**

### O que a documentação oficial diz

Texto literal da página `env-vars`, sobre `ANTHROPIC_BASE_URL`:

> *"When set to a non-first-party host, MCP tool search is disabled by default. **Set
> `ENABLE_TOOL_SEARCH=true` if your proxy forwards `tool_reference` blocks.** As of v2.1.196, Remote
> Control is disabled when this points at a host other than `api.anthropic.com`."*

São **duas restrições diferentes**, e só uma tem volta.

### Método — sem risco à credencial

1. `CLAUDE_CONFIG_DIR` isolado, semeado com credencial **falsa** (o token real nunca sai)
2. Servidor MCP sintético em stdio expondo **60 ferramentas**
3. Servidor HTTP local que **só captura** o campo `tools` do corpo e devolve 400
4. Mesma pergunta nos dois cenários, variando apenas `ENABLE_TOOL_SEARCH`

Claude Code 2.1.222.

### Resultado

| Métrica | Padrão | `ENABLE_TOOL_SEARCH=true` |
|---|---|---|
| Ferramentas enviadas no corpo | **81** | **10** |
| Das 60 sintéticas, quantas foram enviadas | 60 | **0** |
| Ferramenta `ToolSearch` presente | não | **sim** |
| `DeferredToolPlaceholder` presente | não | **sim** |
| Tamanho do corpo | **116.970 bytes** | **73.048 bytes** |

Com a variável ligada, as 60 ferramentas ficaram atrás da busca e o corpo encolheu **37%** — o mesmo
comportamento de uma conexão direta.

### Conclusão, e a condição que ela impõe

A busca **funciona** atrás de um proxy, mas com um requisito duro: o proxy precisa encaminhar os blocos
`tool_reference` **sem modificá-los**. A referência de protocolo de gateway é explícita — *"a gateway
that rewrites or redacts request bodies for content inspection breaks the pairing the same way
stripping does, so inspect without modifying."*

**O que continua perdido sem volta: o Remote Control.** Desde a v2.1.196, desativado sob base URL
customizada, sem variável de escape.

---

## 4. O que dá para testar automaticamente

| Ferramenta | Automatizável? | Como |
|---|---|---|
| **claude-code-profiles** / família config-dir | ✅ **comprovado** | semear `CLAUDE_CONFIG_DIR` com os dois arquivos |
| **teamclaude** | ✅ **comprovado** | `teamclaude import --from <arquivo do cofre>` |
| **CC-Router** | ✅ provável | o `setup` dele lê `~/.claude/.credentials.json` no Linux |
| **caam** | ✅ provável | importa arquivos de auth (`caam auth import`) |
| **ccs** | ⚠️ parcial | detecta login nativo, mas a superfície é grande |
| **better-ccflare** | ⚠️ parcial | contas Claude exigem OAuth no navegador |
| **CliGate** | ⚠️ parcial | tem `/accounts/import`, mas exige Node ≥24 e Electron |
| **CRS** | ❌ | exige Redis e colagem manual de authorization code |

**A única não automatizável — agora resolvida pelo usuário:** ✅ **a troca pega numa sessão já aberta do
VSCode.** Verificado em 2026-08-04 com o painel aberto, trocando de conta por fora e testando uma após a
outra, **sem recarregar a janela**. Ver [Relatório 4 §4](04-viabilidade-vscode.md).

---

## 5. Conclusões

1. **O mecanismo `CLAUDE_CONFIG_DIR` é sólido no CLI** — e continua sendo o caminho documentado pela
   Anthropic. O problema dele é só dentro da extensão do VSCode (issue #30538).
2. **Identidade e credencial são coisas separadas.** Qualquer ferramenta que troque só uma das duas
   deixa o estado inconsistente.
3. **O overhead de um proxy é pequeno**: 272 ms, ~5%. Não é motivo para descartar a abordagem.
4. **A fixação de conta por URL funciona** e é o caminho mais limpo para um seletor no VSCode — muito
   melhor que trocar credencial, porque não há arquivo em disputa nem risco de corrida.
5. **Um `claude -p` gasta 3 requisições**, não uma. Relevante para quem calcula consumo.
6. **A conta 1 está em 82% da semana** e a conta 2 em 2%. O limiar de troca automática do claude-swap é
   90%, o do teamclaude é 98%.

---

## 5b. Conclusão da investigação

Com a confirmação de que a troca vale em sessão viva, a decisão fecha:

**Use o claude-swap, e só ele.** Ele passa no teste de aceitação do `mcpOAuth`, renova contas ociosas,
implementa o protocolo de lock do próprio Claude Code (importante com vários editores abertos), e a
troca é assumida pela sessão do VSCode sem reload. Nenhum proxy é necessário — e proxies custam de 1,5%
a 71% de latência, além de desabilitarem a busca de ferramentas MCP quando usam `ANTHROPIC_BASE_URL`.

> **[rev.3] Correção à última frase.** A busca de ferramentas MCP **não** é perdida: vem desligada por
> padrão e volta com `ENABLE_TOOL_SEARCH=true`, desde que o proxy encaminhe os blocos `tool_reference`
> intactos. Medido no [Teste 10](#3k-rev3-teste-10--a-busca-de-ferramentas-mcp-atrás-de-um-proxy).
> O que um proxy perde mesmo, sem volta, é o **Remote Control** (v2.1.196+).
>
> A conclusão desta seção continua válida **para uso individual** — o argumento de latência basta. Ela
> não sobrevive ao requisito de equipe, pelo motivo técnico da seção 1 do
> [Relatório 7](07-catalogo-de-recursos-e-cronograma.md).

**A extensão VSCode que imaginamos no início não precisa existir.** O que restaria dela — um seletor —
já é resolvido por `cswap switch` num terminal. Se quiser algo mais integrado, o caminho é o **plugin
MCP do clauth**, cuja ferramenta `delegate` permite usar a quota da outra conta de dentro da conversa,
sem trocar nada.

**Regras operacionais que saíram dos incidentes:**
1. Nunca `claude auth logout` com contas gerenciadas — revoga a família de tokens.
2. Feche os editores antes de `cswap add` — a captura não pode competir com uma sessão viva.
3. Confira com `cswap list --token-status`, não com `cswap list`.
4. Nunca dois gerenciadores de credencial ao mesmo tempo, nem dois proxies sobre as mesmas contas.
5. Faça o backup antes: `cp ~/.claude/.credentials.json ~/.claude/.credentials.json.bak-$(date +%F)`.

---

## 6. Limpeza feita

- Servidor teamclaude encerrado.
- Arquivos-semente com token em texto puro **apagados com `shred`**.
- Restam no scratchpad, **contendo tokens**: `cfg-1/`, `cfg-2/` e `teamclaude.json`.
  Para purgar: `rm -rf <scratchpad>/{cfg-1,cfg-2,teamclaude.json,tc}`
- Nada foi instalado no sistema: o teamclaude vive só em `<scratchpad>/tc/node_modules`.
- Estado verificado ao fim: conta viva intacta, as duas do cofre `ok`, 7 MCP presentes,
  `mtime` da credencial inalterado.
