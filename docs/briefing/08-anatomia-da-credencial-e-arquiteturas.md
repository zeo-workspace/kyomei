# Relatório 8 — Anatomia da credencial e as duas arquiteturas de equipe

> **Data:** 2026-08-04 (segunda sessão) · Complementa o
> [Relatório 7](07-catalogo-de-recursos-e-cronograma.md), que estabeleceu **que** o requisito de equipe
> força uma arquitetura central. Este documento explica **como** a credencial funciona e **quais** são
> as duas arquiteturas possíveis.
>
> Escrito para ser lido antes de qualquer linha de código. Se você só tem tempo para uma seção, leia a
> **6** — é o experimento que pode derrubar a arquitetura escolhida.

---

## 1. Anatomia: existem três papéis, não dois

Nenhuma das ferramentas do levantamento guarda a sua senha. **A senha nunca sai da Anthropic.** O login
no navegador a converte, uma única vez, em credenciais de máquina.

| Papel | Analogia | Validade | Usado quantas vezes |
|---|---|---|---|
| **Authorization code** | senha de retirada | ~10 min | **1** — some em seguida |
| **Refresh token** | documento de identidade | ~30 dias | ~1× por dia |
| **Access token** | crachá de visitante | 5–8 h | **toda requisição** |

### 1.1 O fluxo do login, passo a passo

```
1. A ferramenta inventa um segredo aleatório (code_verifier), guarda consigo,
   e calcula o hash dele (code_challenge).

2. Abre o navegador enviando SÓ o hash:
   /oauth/authorize?client_id=…&code_challenge=<hash>&state=…

3. Você se autentica NO SITE DA ANTHROPIC e autoriza.
   ← a senha vai só para lá; a ferramenta nunca a vê

4. A Anthropic devolve um AUTHORIZATION CODE.
   ← é isto que você copia e cola

5. Nos bastidores, sem navegador, a ferramenta chama a Anthropic:
   "aqui está o código, e aqui está o segredo original"

6. A Anthropic confere que o segredo bate com o hash do passo 1
   e só então entrega access token + refresh token.
```

Esse mecanismo se chama **PKCE**. Ele existe porque o código do passo 4 trafega por lugares inseguros —
barra de endereço, histórico, às vezes logs. É como **rasgar uma nota ao meio**: quem interceptar o
código não tem a metade que ficou com a ferramenta.

**Isso explica um comportamento observado no [R5](05-testes-empiricos.md):** *"a sessão OAuth vive 10
minutos, e o código queima junto, porque está atrelado ao desafio PKCE daquela sessão."* Quando a sessão
morre, o `code_verifier` morre com ela — e o código, sozinho, não vale nada. Foi por isso que duas
tentativas de cadastro falharam.

### 1.2 A assimetria que decide toda a arquitetura

**O refresh token é de uso único: usá-lo o consome e emite outro. O access token não rotaciona.**

```
manhã:  usa o documento  → ganha crachá novo + documento novo
                            (o documento antigo morre aqui)
o dia:  usa o crachá     → entra, entra, entra…
                            (o crachá não muda nem se desgasta)
```

Duas cópias do **documento** se destroem mutuamente. Duas cópias do **crachá** convivem sem problema.

Toda a diferença entre as duas arquiteturas da seção 4 sai daqui.

### 1.3 O que existe no arquivo, medido

Campos reais de `~/.claude/.credentials.json → claudeAiOauth`, lidos em 2026-08-04:

| Campo | Observação |
|---|---|
| `accessToken` | prefixo `sk-ant-oat01-`, 108 caracteres |
| `refreshToken` | prefixo `sk-ant-ort01-`, 108 caracteres |
| `expiresAt` | epoch em **milissegundos** |
| `refreshTokenExpiresAt` | epoch em ms — ver seção 2 |
| `scopes` | 5 (abaixo) |
| `subscriptionType` | `max` |
| `rateLimitTier` | 22 caracteres |

Escopos concedidos: `user:inference` · `user:profile` · `user:sessions:claude_code` ·
`user:file_upload` · `user:mcp_servers`.

Chaves-irmãs no mesmo arquivo: `mcpOAuth` (7 servidores) e `organizationUuid`. **A identidade da conta
não está aqui** — mora em `oauthAccount`, dentro de `~/.claude.json`.

---

## 2. Achado: `refreshTokenExpiresAt` explica o apodrecimento de contas ociosas

O problema **mais reportado** de todo o levantamento é "contas paradas perdem o refresh token" —
issues #189 e #124 do claude-swap. O diagnóstico do mantenedor era uma suposição:

> *"pode ser simplesmente a Claude **revogando** o refresh token quando não vê atividade daquela conta"*

**Existe uma explicação mais simples, e ela está escrita no próprio arquivo.** Medição:

| Token | Vence em | Prazo |
|---|---|---|
| access | 05/08/2026 00:02 | ~8 h |
| refresh | 03/09/2026 03:15 | **~30 dias** |

O refresh token **tem prazo de validade próprio**, de cerca de 30 dias, e cada renovação emite outro com
prazo novo. Uma conta parada por 30 dias não está sendo punida — **o documento dela simplesmente
venceu**.

> **Confiança:** alta no dado (campo lido diretamente), média na conclusão. Não foi testado deixando uma
> conta parar por 30 dias. Mas a hipótese é consistente com todos os relatos e não exige supor nenhum
> comportamento não documentado do servidor.

**Por que isso importa para o projeto:** transforma um comportamento opaco em **um número que dá para
ler e exibir**. Nenhuma das 13 ferramentas do levantamento faz isso. Custa quase nada e converte

```
"sua conta morreu misteriosamente"
```

em

```
conta 2 (gmail) · documento vence em 3 dias · use-a ou ela cai
```

~~É recurso de **fase 1** do cronograma, e provavelmente o melhor retorno por linha de código de todo o
projeto.~~

> **[rev.6] · 2026-08-07 — já é nativo.** Desde o Claude Code **v2.1.203**, o cliente avisa no arranque
> quando o login está a **3 dias** de expirar (`Your login expires in 3 days · run /login to renew`), e
> desde a **v2.1.210** o `/status` mostra uma linha `Login` lendo `Expired — log in again`. Antes da
> v2.1.217 o aviso aparecia com cinco dias de antecedência. Ver
> [R14 §2.4](14-superficies-nativas-do-claude-code.md).
>
> **O que continua valendo:** o aviso nativo só alcança a conta que alguém abriu. **Agregar as N contas
> num painel — incluindo as ociosas, que são justamente as que apodrecem — continua sendo nosso.** A
> medição do prazo de ~30 dias e o diagnóstico do apodrecimento seguem corretos.

---

## 3. Por que a equipe força uma arquitetura central

Resumo; o desenvolvimento está no [R7 §1](07-catalogo-de-recursos-e-cronograma.md).

```
Ana e Bruno compartilham uma conta:
  t0  ambos com o documento D1
  t1  Ana renova   → Ana: D2 (viva) · Bruno: D1 (morta)
  t2  Bruno renova → invalid_grant, a conta dele cai
```

Não é corrida rara: é o comportamento normal do protocolo, disparando a cada 5–8 h por máquina. O
**lock de arquivo**, que é a defesa do desenho local, coordena processos no mesmo disco — **não
atravessa máquinas**.

Só há duas saídas, e ambas concentram o documento num lugar só.

---

## 4. As duas arquiteturas

### 4.1 Porteiro (relay)

Ninguém da equipe tem chave. Toda vez que alguém quer entrar, pede ao porteiro.

```
Ana ──┐
Bruno ─┼──> [ PORTEIRO ] ──> api.anthropic.com
Carla ─┘     tem tudo
```

O porteiro está no caminho de **toda requisição**. É o que o `claude-relay-service` é.

### 4.2 Chaveiro (coordenador de credencial)

Cada um tem o próprio crachá e entra sozinho. O chaveiro só entra em cena quando o documento precisa ser
usado.

```
        ┌──────────────────────────────┐
        │  CHAVEIRO                    │
        │  • guarda o documento        │
        │  • renova com antecedência   │
        │  • distribui só crachás      │
        └──────────────────────────────┘
             │crachá   │crachá   │crachá
             ▼         ▼         ▼
           [Ana]    [Bruno]   [Carla]
             │         │         │
             └─────────┴─────────┘
                       ▼
              api.anthropic.com
         (direto — sem desvio, sem perda)
```

**A chave do desenho:** o chaveiro distribui **apenas access tokens**. As máquinas ficam incapazes de se
destruir mutuamente porque nunca recebem o que rotaciona.

### 4.3 A conta de tráfego

Um `claude -p` gasta **3 requisições** (medido no R5). A 100 prompts por dia, por pessoa:

| | Vezes que o servidor entra no caminho |
|---|---|
| Porteiro | ~300 por dia, por pessoa |
| Chaveiro | ~3 a 5 por dia, por máquina |

**Cerca de cem vezes menos** — e cada passagem é onde nasce a latência.

### 4.4 Comparação

| | Porteiro | Chaveiro |
|---|---|---|
| Latência | +1,5% a +71% | **zero** |
| Busca de ferramentas MCP | preservável com `ENABLE_TOOL_SEARCH=true` ¹ | preservada |
| **Remote Control** | **perdido, sem volta** (v2.1.196+) | preservado |
| **Vê o conteúdo das conversas** | **sim — tudo, de todos** | **não, nunca** |
| Se o serviço cair | ninguém trabalha | todos seguem por horas |
| Troca de conta | por requisição | por sessão |
| Cache de prompt | frágil (ver ²) | intacto |
| Já existe pronto | sim (CRS) | **não, em lugar nenhum** |

¹ Exige que o relay encaminhe os blocos `tool_reference` **byte a byte**. A referência de protocolo de
gateway é explícita: um gateway que inspeciona ou reescreve corpos quebra isso do mesmo jeito que
removê-los. Medido no [R5, Teste 10](05-testes-empiricos.md).

² O `tcr` com round-robin trocava de conta **dentro do mesmo prompt** — as 3 requisições iam para 3
contas, cada uma com cache frio. Daí os +71%. Stickiness não é otimização num relay, é requisito.

### 4.5 O argumento que costuma decidir numa equipe

**O porteiro lê tudo.** Prompts, código, respostas — de todo mundo. Não é hipótese: o `ccflare` guardava
histórico completo de prompts em SQLite, sem autenticação nenhuma (R2 §4).

**O chaveiro trafega apenas tokens.** Nunca vê uma linha de código de ninguém.

Para um grupo de pessoas, isso costuma pesar mais do que a diferença de latência.

---

## 5. O chaveiro, passo a passo

### 5.1 Montagem — uma vez por conta

```
1. Alguém faz login normalmente no navegador, uma única vez.
2. Entrega o documento ao servidor.
3. Apaga a própria cópia.
```

A partir daqui **existe uma única cópia do documento**, e ela está no servidor.

### 5.2 O ciclo, que se repete sozinho

**Passo 1 — o servidor renova, com antecedência**

```
"o crachá da conta-1 vence em 1h" → usa o documento
                                  → recebe crachá novo + documento novo
                                  → guarda os dois, descarta os antigos
```

Como o crachá vale 5–8 h, há **horas de folga** antes de ele ser realmente necessário.

**Passo 2 — o servidor distribui só o crachá**

```
servidor → Ana:   crachá da conta-1, vale até 22h
servidor → Bruno: crachá da conta-2, vale até 22h
```

O documento não sai. Nunca.

**Passo 3 — o agente local escreve no arquivo**

```
recebe o crachá  →  escreve em ~/.claude/.credentials.json
                    merge por chave, preservando mcpOAuth
                    temp → fsync → rename (atômico)
                    sob os 3 locks do Claude Code
```

É exatamente o núcleo das fases 0–2 do cronograma.

**Passo 4 — o Claude Code trabalha**

```
lê o arquivo → fala DIRETO com api.anthropic.com
```

O servidor **não está nesse caminho**. Por isso a latência é zero e a busca de ferramentas MCP fica
intacta: `ANTHROPIC_BASE_URL` nem é tocada.

### 5.3 Como fica a troca de conta

Trocar de conta é **o servidor mandar outro crachá**:

```
servidor → Ana: "agora seu crachá é da conta-3"
agente local reescreve o arquivo
a sessão do VSCode assume na próxima renovação de token
```

Comportamento já confirmado empiricamente: a troca pega em sessão viva, sem recarregar a janela
([R4 §4](04-viabilidade-vscode.md)).

---

## 6. ~~⚠️ O experimento que pode derrubar tudo~~ · ✅ [rev.4] RESOLVIDO

> **[rev.4] · 2026-08-06 — o experimento foi feito e o desenho passou.** O Claude Code aceita credencial
> com access token e **sem** refresh token: envia a requisição normalmente, não pede login, não corrompe
> o arquivo, e não tenta renovar. Não há margem de antecedência a respeitar.
>
> **Mas há uma regra nova, contraintuitiva:** com um refresh token **falso** no lugar de nenhum, ele
> tenta renovar, falha, e **apaga o crachá recém-entregue**. O agente local deve **omitir o campo**,
> nunca escrever um valor de fachada.
>
> Método, dados e ressalvas: [R9](09-experimento-da-credencial-sem-refresh-token.md) ·
> aparato em [`scripts/credential-probe/`](scripts/credential-probe/).
>
> O texto original da seção é preservado abaixo, como estava quando a pergunta ainda estava aberta.

**Faça isto antes de escrever o projeto.**

O Claude Code espera encontrar um **documento** no arquivo, não só um crachá. Quando o crachá se
aproximar do vencimento, ele vai tentar renovar sozinho. Sem documento, essa tentativa falha — e não
sabemos como ele reage.

| Se ele… | Então |
|---|---|
| falhar em silêncio e seguir com o crachá válido | ✅ o desenho funciona como está |
| pedir login | ⚠️ o agente local precisa trocar o crachá **antes**, com margem |
| corromper o arquivo | ❌ o desenho precisa mudar |

**Como testar, em ~2 horas:** o aparato de
[`scripts/tool-search-test/`](scripts/tool-search-test/) já faz quase tudo. Basta semear a credencial
falsa **sem** o campo `refreshToken` e observar o comportamento perto da expiração.

### 6.1 Um protótipo ainda mais barato

Dá para validar o conceito inteiro **em uma tarde**, sem escrever o projeto:

1. Numa máquina, o claude-swap continua como está — ele já renova e já guarda tudo.
2. Um script pega o **access token** recém-renovado e o envia para outra máquina.
3. Na outra máquina, ~50 linhas escrevem esse token no `.credentials.json`, com merge e `rename()`.

Não é o produto. É o experimento que responde à pergunta acima **na semana zero** em vez da semana nove.

---

## 7. Relação com o claude-swap

O agente local do chaveiro faz o que o claude-swap já faz. A diferença é **onde mora o documento**.

| | claude-swap | chaveiro |
|---|---|---|
| Cofre com refresh tokens | na sua máquina, `~/.local/share/claude-swap/` | **só no servidor** |
| Quem renova | o seu computador | **só o servidor** |
| Escopo | 1 pessoa, 1 máquina, N contas | N pessoas, N máquinas, N contas |

O cofre do claude-swap guarda documento **e** crachá — verificado no R5, onde se descobriu que os
arquivos `.enc` são base64 de um JSON com `accessToken` e `refreshToken`. Multiplique por três máquinas
e você tem três documentos. É aí que se matam.

**O que surpreende:** o pedaço que roda na máquina de cada um é **mais simples** que o claude-swap, não
mais complexo.

```
claude-swap local          agente do chaveiro
─────────────────          ──────────────────
guarda refresh tokens  →   ✗ não guarda
renova tokens          →   ✗ não renova
decide qual conta usar →   ✗ não decide
lida com invalid_grant →   ✗ não lida
escreve a credencial   →   ✓ escreve
respeita os locks      →   ✓ respeita
```

A complexidade não sumiu — **migrou para o servidor**, onde existe uma vez em vez de N. Para
comparação: o claude-swap tem ~20 mil linhas e ~1.930 testes.

---

## 8. Recomendação

**O chaveiro**, por três motivos em ordem de peso:

1. **Privacidade** — o servidor nunca vê o código de ninguém (§4.5).
2. **Tolerância a falha** — se ele cair, todos seguem por horas (§4.4).
3. **Latência zero** e Remote Control preservado.

O preço: **ninguém construiu isso ainda.** Não há de quem copiar, e o experimento da seção 6 continua
em aberto.

Se o experimento falhar, o porteiro é o plano B — e aí o `better-ccflare` é a base de referência, por
ser o mais leve medido (+1,5%) e ter o modo remoto em que a credencial fica no servidor e o cliente só
carrega uma chave curta.
