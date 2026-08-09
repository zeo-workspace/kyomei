# Relatório 4 — O que funciona dentro da extensão do VSCode

> **Data:** 2026-08-04 · Baseado na documentação oficial da extensão, na análise de causa raiz da
> issue #30538 do repositório do Claude Code, e na inspeção do ambiente local desta máquina.

---

## 1. Resposta curta

A extensão do VSCode divide os dez projetos em três grupos. O critério é simples: **como a extensão
descobre qual conta usar.**

| Grupo | Projetos | Funciona? |
|---|---|---|
| Trocam `~/.claude/.credentials.json` | claude-swap, caam | ✅ **Sim** |
| Usam `ANTHROPIC_BASE_URL` (proxy) | teamclaude, better-ccflare, CC-Router, CRS, CliGate | ✅ **Sim** |
| Trocam `CLAUDE_CONFIG_DIR` | claude-code-profiles, ccs (caminho principal), perfis isolados do caam | ❌ **Não confiável** |

---

## 2. Por que cada grupo funciona ou não

### ✅ Troca de credencial — funciona

A extensão **embute a própria cópia do CLI** (a documentação diz: *"The extension bundles its own copy
of the CLI for the chat panel"*), e essa cópia lê `~/.claude/.credentials.json` como qualquer instalação
normal. Reescrever esse arquivo é, para todos os efeitos, o mesmo que ter feito `/login` com outra conta.

O mantenedor do claude-swap fechou a issue #17 exatamente com esse argumento: *"já suporta a extensão do
VS Code porque a extensão lê as configs do Claude Code por baixo dos panos."*

### ✅ Proxy via `ANTHROPIC_BASE_URL` — funciona

A documentação oficial é explícita sobre o `settings.json` do Claude Code:

> **Claude Code settings** in `~/.claude/settings.json`: **shared between the extension and CLI**.
> Use for allowed commands, **environment variables**, hooks, and MCP servers.

Então basta acrescentar o bloco `env`:

```json
{
  "env": {
    "ANTHROPIC_BASE_URL": "http://localhost:8080"
  }
}
```

Existe também a configuração `claudeCode.environmentVariables` na própria extensão
(*"Set environment variables for the Claude process"*), mas a documentação recomenda o `settings.json`
justamente por ser compartilhado com o CLI.

Duas configurações auxiliares úteis nesse cenário:
- **`claudeCode.disableLoginPrompt`** — *"Skip authentication prompts (for third-party provider setups)"*.
  É o que evita a tela de login quando quem injeta a credencial é o proxy.
- **`claudeCode.claudeProcessWrapper`** — *"Executable used to launch the Claude process. The bundled
  binary path is passed as an argument when present."* É a única costura documentada para envolver o
  processo que a extensão lança.

⚠️ **Custo de qualquer rota por proxy:** a documentação avisa que apontar `ANTHROPIC_BASE_URL` para fora
de `api.anthropic.com` **desabilita a busca de ferramentas MCP e o Remote Control**.

### ❌ Troca de `CLAUDE_CONFIG_DIR` — não funciona de forma confiável

A issue **#30538** está aberta desde 2026-03-02. Um usuário rastreou a causa no `extension.js` minificado
da versão 2.1.70 e o diagnóstico é decisivo — a função interna que resolve o diretório **lê**
`process.env.CLAUDE_CONFIG_DIR` corretamente, mas o **processo host da extensão nunca recebe a variável**:

> - `terminal.integrated.env.*` só se aplica a processos de terminal, não ao host da extensão
> - `claudeCode.claudeProcessWrapper` só vale na hora de lançar o processo do CLI, não quando a própria
>   extensão lista sessões
> - `claudeCode.environmentVariables` também não propaga para o host da extensão

Outro usuário confirma que é regressão: *"eu usava essa alternativa como variável de bash até o mês
passado"*. Um terceiro rebateu a marcação de duplicata: *"esta issue é mais ampla: a extensão do VS Code
ignora `CLAUDE_CONFIG_DIR` inteiramente — auth, config, credenciais — não só para detecção de IDE."*

Isso derruba, **dentro da extensão**: o `claude-code-profiles` inteiro, o caminho principal do `ccs`, e os
perfis isolados/shallow do `caam`. No terminal os três continuam funcionando normalmente.

Curiosidade que confirma o escopo do bug: a documentação diz que o *lock file* do servidor MCP do IDE
**respeita** a variável (*"If `CLAUDE_CONFIG_DIR` is set, the lock file is written to
`$CLAUDE_CONFIG_DIR/ide/` instead"*). Ou seja, o lado CLI honra; o lado extensão não recebe.

---

## 3. Ambiente medido nesta máquina (2026-08-04)

| Item | Estado |
|---|---|
| Claude Code CLI | **2.1.221** |
| Extensão no VS Code | `anthropic.claude-code-2.1.221-linux-x64` (VS Code 1.131.0) |
| Extensão no VSCodium | `anthropic.claude-code-2.1.220-linux-x64` (VSCodium 1.126) |
| `~/.claude/.credentials.json` | existe, permissão **600** ✅ |
| `~/.claude.json` | existe, permissão 600 |
| `~/.claude/settings.json` | existe, permissão 644, **sem bloco `env`** — acrescentar não conflita |
| Sessões IDE ativas | **4 locks** em `~/.claude/ide/` |
| claude-swap | não instalado |

**Dois pontos de atenção que vieram da medição:**

1. **Você roda VS Code e VSCodium ao mesmo tempo, com versões diferentes da extensão (2.1.221 e 2.1.220),
   compartilhando o mesmo `~/.claude`.** Havia 4 locks de sessão IDE ativos no momento da inspeção. Isso é
   exatamente o cenário de corrida sobre `.credentials.json` que gerou os bugs mais graves do claude-swap
   (#117 envenenamento de slot, #135 sobrescrita de token MCP). É mais um motivo para escolher a
   ferramenta que implementa o protocolo de lock do Claude Code, e não uma que escreve o arquivo direto.

2. **Versões diferentes da extensão nos dois editores** é, coincidentemente, o mesmo sinal que usuários do
   `claude-relay-service` apontaram como causa provável de fingerprint inconsistente. Ali o contexto era
   compartilhamento entre pessoas via VPS, então não se aplica ao seu caso — mas vale manter os dois
   editores na mesma versão por higiene.

---

## 4. ✅ RESOLVIDO — a troca pega em sessão já aberta

> **Verificado pelo usuário em 2026-08-04, na própria máquina:** com o painel do Claude Code aberto no
> VSCode, um `cswap switch` por fora **é assumido pela mesma sessão**, testando uma conta após a outra.
> **Não é preciso recarregar a janela.**

Isso confirma a versão da issue #47 do claude-swap e invalida a instrução de "feche e reabra" da #17,
que estava desatualizada. Também bate com as outras duas fontes independentes:

| Fonte | Afirmação | Situação |
|---|---|---|
| claude-swap #47 (mantenedor) | no Linux o Claude Code detecta mudança de mtime e não precisa reiniciar | ✅ **confirmado** |
| MCP do clauth | *"Claude Code reloads them on its next token refresh, so this session would start acting as the switched profile mid-task"* | ✅ compatível — a troca vale a partir da renovação seguinte |
| claude-swap #17 / READMEs do Marketplace | "feche e reabra a extensão" | ❌ desatualizado |

**Consequência prática:** o desenho mais simples vence. Não é preciso proxy, nem extensão que force
reload, nem seletor complexo — `cswap switch` já resolve dentro do editor.

<details>
<summary>Registro histórico: como a pergunta estava formulada</summary>

**A troca de conta pega numa sessão já aberta, ou é preciso recarregar a janela?**

As evidências se contradizem:

| Fonte | Afirma |
|---|---|
| claude-swap #47 (mantenedor) | *"No Windows e Linux você nem precisa reiniciar a extensão. Eles usam armazenamento em arquivo, e o Claude Code tem uma função que **detecta mudanças de mtime** — se o arquivo de credenciais muda, ele atualiza o cache."* |
| claude-swap #17 (mesmo mantenedor) | *"Só feche e reabra a extensão depois de trocar."* |
| Extensões do Marketplace | Os READMEs instruem recarregar a janela |
| Documentação oficial | Menciona **Developer: Reload Window** quando a tela de login não reaparece sozinha |

Uma dessas afirmações está desatualizada. **É o único item que muda o desenho de qualquer automação em
cima disso**, e por isso é o primeiro teste a rodar — ver [`scripts/watch-claude-account.sh`](scripts/watch-claude-account.sh)
e a seção 5.

Mesmo no pior caso, a diferença é pequena: recarregar a janela é um comando de paleta, bem melhor que
refazer login.

</details>

---

## 5. Roteiro do teste

**Objetivo:** determinar se trocar a conta por fora atinge uma conversa já aberta no VSCode.

**Pré-requisito:** duas contas Anthropic já logadas no claude-swap. A instalação (`uv tool install
claude-swap`) e os logins exigem sua ação — não foram feitos.

**Procedimento:**

1. Num terminal, deixe o observador rodando:
   ```bash
   ./scripts/watch-claude-account.sh
   ```
   Ele imprime a conta ativa, o vencimento do token e as sessões IDE abertas, e avisa a cada mudança do
   arquivo de credenciais. **Nunca imprime token nenhum.**

2. No VSCode, abra o painel do Claude Code e mande uma mensagem qualquer. Confirme no observador qual
   conta está ativa.

3. Em outro terminal, troque a conta: `cswap switch 2`

4. Observe: o script deve registrar a mudança de mtime em `~/.claude/.credentials.json` e a nova conta.

5. **O teste em si:** volte ao VSCode, **na mesma conversa**, e mande outra mensagem. Depois rode
   `/usage` no painel e veja qual conta ele reporta.

**Como ler o resultado:**

| Resultado | Conclusão |
|---|---|
| `/usage` mostra a conta nova, sem recarregar | A detecção de mtime funciona. Uma extensão de troca fica trivial. |
| `/usage` mostra a conta antiga, e só muda após **Developer: Reload Window** | É preciso recarregar. A automação tem que disparar `workbench.action.reloadWindow` junto com a troca. |
| Erro de autenticação ou pedido de `/login` | Corrida de credencial. Provavelmente por causa dos dois editores rodando ao mesmo tempo — repita com só um aberto. |

**Repita com o VSCodium fechado** se o resultado for inconsistente: com quatro locks de IDE ativos, há
mais de um processo lendo e escrevendo o mesmo estado.

---

## 6. Recomendação para uso no VSCode

**claude-swap.** Está no grupo que funciona, é o único trocador de credencial que renova token de conta
ociosa, e é o único do conjunto inteiro que reimplementa o protocolo de lock do próprio Claude Code —
o que importa muito no seu caso, porque você roda vários editores em paralelo.

**Se o teste mostrar que o reload é obrigatório e isso incomodar**, a alternativa é proxy, e o
**better-ccflare** é o mais completo: o failover acontece por requisição, é invisível para a sessão viva,
ele renova contas ociosas e ainda abre uma nova janela de 5h sozinho. O custo é ter um processo no
caminho do tráfego e perder MCP tool search e Remote Control.

**Não use, para uso dentro do editor:** claude-code-profiles e ccs — não por qualidade, mas porque o
mecanismo deles é justamente o que a extensão ignora.

---

## 7. Login das duas contas — roteiro verificado

> Superfície de comandos confirmada por execução em 2026-08-04 com **claude-swap 0.24.1** e
> **Claude Code CLI 2.1.221** nesta máquina.

### O que foi verificado

- **Não existe `cswap login`.** O claude-swap não faz OAuth próprio — ele reaproveita o login do
  Claude Code. O comando é `cswap add`, que registra *a conta atualmente logada*.
- O Claude Code 2.1.221 expõe `claude auth login`, `claude auth logout` e `claude auth status`.
- `cswap status` é read-only e reporta corretamente: `account-a@example.invalid (not managed)`.
- ⚠️ **`cswap list` não é read-only no primeiro uso.** Ele pergunta *"No managed accounts found. Add
  current account to managed list? [Y/n]"* e, sem terminal interativo, **quebra com `EOFError` e
  traceback**. Nada é adicionado, mas é um detalhe a conhecer.
- ✅ **`cswap list --json` e `cswap status --json` não disparam esse prompt** — devolvem JSON válido com
  exit 0 mesmo sem contas e sem TTY. A interface que uma extensão consumiria está sólida.
- `~/.local/bin` **não está no PATH** desta máquina. Rode `uv tool update-shell` ou acrescente
  `export PATH="$HOME/.local/bin:$PATH"` ao seu shell.

### Sequência

**Antes de tudo — feche o VS Code e o VSCodium.** Havia 4 sessões de IDE ativas na inspeção. Toda a
classe de bugs mais graves do claude-swap (#117 envenenamento de slot, #135 sobrescrita de token MCP)
acontece quando uma sessão viva reescreve a credencial no meio da operação.

> 🛑 **CORREÇÃO — 2026-08-04.** A primeira versão deste roteiro mandava rodar `claude auth logout`
> entre as contas. **Estava errado e quebrou a conta 1** (`usageStatus: relogin_required`, com a
> mensagem do próprio claude-swap: *"refresh token dead"*). O README oficial do claude-swap **nunca
> menciona logout** — ele diz apenas *"Log in with another account, then: `cswap add`"*.
> **Nunca rode `claude auth logout` com contas gerenciadas** — ver seção 8.

```bash
# 0. PATH e backup
export PATH="$HOME/.local/bin:$PATH"
cp ~/.claude/.credentials.json ~/.claude/.credentials.json.bak-$(date +%F)

# 1. registra a conta que já está logada  →  vira o slot 1
cswap add

# 2. entra com a segunda conta — SEM logout. O login substitui a credencial viva.
claude auth login --email conta2@exemplo.com

# 3. registra a segunda conta  →  vira o slot 2
cswap add

# 4. confere
cswap list --token-status
```

A partir daí:

```bash
cswap switch 1        # volta para a conta 1
cswap switch 2        # vai para a conta 2
cswap switch          # rotaciona para a próxima
cswap switch --strategy best   # pula para a que tem mais quota sobrando
cswap alias 1 pessoal          # apelido curto, opcional
```

### O que não dá para automatizar

O passo 2 exige **navegador e suas credenciais** — é OAuth interativo. Nenhuma ferramenta do
levantamento contorna isso; todas dependem de você fazer o login uma vez por conta. A promessa delas é
que essa seja *a última vez*, porque a partir daí o token é renovado sozinho.

### Alternativa: token de longa duração

O Claude Code 2.1.221 tem `claude setup-token`, que gera um token OAuth de longa duração, e o claude-swap
aceita registrá-lo direto:

```bash
cswap add-token sk-ant-oat01-... --email conta2@exemplo.com
```

Ainda assim é preciso estar logado como a conta 2 para *gerar* o token dela — o passo interativo não
desaparece, só muda de lugar. Vale se você quiser registrar uma conta a partir de outra máquina.

### Desfazer

```bash
cswap remove 2              # tira uma conta do gerenciamento
cswap purge                 # remove todos os dados do claude-swap
uv tool uninstall claude-swap
cp ~/.claude/.credentials.json.bak-AAAA-MM-DD ~/.claude/.credentials.json   # restaura o login
```

---

## 8. Incidente: conta 1 exigindo novo login

**O que aconteceu (2026-08-04):** após seguir a primeira versão do roteiro da seção 7, a conta 1 ficou
inutilizável. Diagnóstico do próprio claude-swap:

```
1: account-a@example.invalid
   re-login needed — refresh token dead; log in with Claude Code, then run: cswap add
   • stored backup: fresh, refresh token yes, expires 19:53 in 3h 57m

2: account-b@example.invalid (active)   ├ 5h: 0%   ├ 7d: 2%   └ Fable: 0%
   • active profile: fresh, refresh token yes, expires 23:53 in 7h 57m
```

**O detalhe que fecha o diagnóstico:** o backup guardado está **fresh**, com refresh token presente e
access token válido por mais 4 horas. Ou seja, **o token não expirou — ele foi invalidado do lado do
servidor**. No código do claude-swap (`switcher.py:3582`), o sentinela `USAGE_RELOGIN_REQUIRED` é
levantado quando a renovação retorna **`invalid_grant`**.

**Duas causas possíveis, ambas compatíveis com a evidência:**

1. **`claude auth logout` revogou a família de tokens da conta 1 no servidor.** Foi o passo que a
   primeira versão do roteiro mandava executar, e que o README oficial não tem. É a hipótese mais
   provável.
2. **Token de renovação consumido por uma sessão viva.** Havia **7 sessões do Claude Code em 4 projetos**
   rodando durante a operação. Se uma delas rotacionou o refresh token depois que o `cswap add` capturou
   a credencial, o cofre ficou com um token já gasto — que também devolve `invalid_grant`. É o problema
   descrito na issue #196 do claude-swap (*"Never consume a stale refresh token"*).

Em ambos os casos o reparo é o mesmo.

### Reparo, sem quebrar a conta 2

A ordem importa: o passo 1 força o claude-swap a guardar uma cópia **fresca** da conta 2 antes de sair
dela. Sem isso, a conta 2 corre o risco de repetir o mesmo problema.

```bash
export PATH="$HOME/.local/bin:$PATH"

# 1. guarda a conta 2 fresca no slot 2 e ativa o slot 1 (credencial morta, momentâneo)
cswap switch 1

# 2. reautentica a conta 1 — SEM logout
claude auth login --email account-a@example.invalid

# 3. regrava a conta 1 já com token novo
cswap add --slot 1

# 4. confere: as duas devem aparecer sem aviso
cswap list --token-status

# 5. opcional: volta para a conta 2
cswap switch 2
```

**Antes de começar, feche as outras janelas do VS Code.** Havia 7 sessões ativas em 4 projetos; deixe no
máximo uma aberta durante a operação.

### Dano colateral: refresh tokens de MCP perdidos

Descoberto ao comparar o backup das 15:52 com o arquivo já reparado.

**Histórico de tamanho de `~/.claude/.credentials.json`:**

| Momento | Tamanho | Evento |
|---|---|---|
| 15:18 | **14.238 bytes** | estado original |
| 15:52 | 14.238 bytes | backup manual criado ✅ |
| 15:53 | **509 bytes** | após `logout` + login da conta 2 |
| 16:11 | 3.828 bytes | após o reparo |

509 bytes é o tamanho de um login feito do zero — só o bloco `claudeAiOauth`.

**Comparação campo a campo (backup × atual):** 89 campos contra 69. Os 7 servidores MCP continuam
presentes, mas **todos perderam `refreshToken`, `expiresAt` e `scope`**, e todos os access tokens
mudaram. Afetados: `cloudflare-api`, `cloudflare-bindings`, `cloudflare-builds`,
`cloudflare-observability`, `figma`, `resend` (plugin) e `resend` (avulso).

**Consequência:** os MCP funcionam enquanto os access tokens atuais valerem, mas **sem refresh token não
se renovam sozinhos**. Quando expirarem, exigem reautenticação manual via `/mcp`.

**Causa — duas hipóteses, sem cravar:**
1. O `claude auth logout` limpou o arquivo inteiro (MCP junto), e o login seguinte recriou só a parte da
   conta. O salto para 509 bytes favorece essa leitura.
2. Issue #135 do claude-swap — *"Account switch clobbers live MCP OAuth tokens with the target slot's
   stale snapshot"*. Consta como corrigida na 0.24.1, mas o sintoma bate.

**Por que NÃO restaurar o `mcpOAuth` do backup:** se aqueles refresh tokens já foram rotacionados,
reintroduzi-los pode revogar a concessão inteira do lado do provedor — o modo de falha documentado na
issue #19 do caam, onde reintroduzir um refresh token consumido revogou permanentemente uma conta. O
risco de piorar supera o ganho. **Reautentique via `/mcp` quando necessário.**

**Guarde `~/.claude/.credentials.json.bak-2026-08-04`** — é a única cópia completa do estado anterior, e
os metadados (`serverUrl`, `clientId`, `redirectUri`) servem para reconfigurar se algo ficar irrecuperável.

### Regras que saíram deste incidente

- **Nunca `claude auth logout` com contas gerenciadas.** Para trocar de conta use `claude auth login`
  (que substitui a credencial viva) ou `cswap switch`.
- **Feche os editores antes de `cswap add`.** A captura da credencial não pode competir com uma sessão
  viva que pode rotacionar o token no mesmo instante.
- **Confira com `cswap list --token-status` depois de cada adição**, não com `cswap list` — o
  `--token-status` mostra o estado do backup guardado, que é onde o problema aparece.
- **O backup manual não é opcional.** Sem o `.bak` das 15:52 não haveria como sequer *saber* que os
  refresh tokens de MCP tinham sumido. Faça o `cp` antes de qualquer operação.
- **Verifique o tamanho do arquivo depois de operar.** Uma queda brusca (14 KB → 0,5 KB) é o sinal mais
  rápido de que algo além da conta foi apagado:
  ```bash
  stat -c '%s bytes' ~/.claude/.credentials.json
  jq -r '.mcpOAuth | keys[]' ~/.claude/.credentials.json | wc -l   # quantos MCP autenticados
  ```
