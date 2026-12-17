# 8 · Glossário

> Vocabulário fixado. Estes termos aparecem nos 15 relatórios e nos documentos de direção com **este**
> significado — usar outro produz confusão cara, sobretudo entre *convite* e *crachá*.

## Do projeto

**kyōmei** · 共鳴, "ressonância". O projeto. Identificador técnico `kyomei`, sem macron, porque
*module path* de Go é ASCII.

**Chaveiro** · A arquitetura escolhida: o coordenador guarda os refresh tokens e distribui apenas
crachás. O tráfego vai direto para a Anthropic. Oposto de *porteiro*.

**Porteiro** *(relay)* · A alternativa descartada: ninguém tem credencial, todo o tráfego passa pelo
servidor. Continua como plano B. Custa latência e **mata o Remote Control**.

**Coordenador** · A **máquina designada** que detém os refresh tokens, renova e emite crachás. Roda o
mesmo binário de todos, em modo `serve`. Não é eleito: trocá-lo é procedimento manual
([Arquitetura §4.3](02-arquitetura.md)).

**Cliente** · Qualquer nó que consome crachás. O coordenador também é um.

**Crachá** · Um *access token* de vida curta (5–8 h) entregue pelo coordenador, **sempre sem
`refreshToken`**. É o que vai para `~/.claude/.credentials.json` ou para a variável de ambiente.

**Convite** · A credencial do kyōmei que prova pertencer à equipe. Longa, revogável **individualmente**.
**Nunca é o crachá** — se fosse, tirar uma pessoa derrubaria todo mundo.

**Época** · Inteiro monotônico que identifica o mandato do coordenador. Incrementa a cada arranque, e
todo estado publicado a carrega.

**Fencing** · A regra que faz o cliente **rejeitar** estado ou crachá com época menor que a maior que
ele já viu. Existe para o **failover manual**: cobre o dia em que o coordenador antigo volta do
conserto com o serviço habilitado. Não impede o zumbi de falar com a Anthropic — quem cobre isso é a
*guarda de arranque*, e antes dela o passo humano de desabilitar
([Arquitetura §4.2](02-arquitetura.md)).

**Guarda de arranque** · A verificação que o coordenador faz **antes de renovar qualquer coisa**: se a
malha mostrar época maior que a sua, ele não assume — registra `startup-guard-blocked` e sai com
código 3. É *best-effort*: um zumbi isolado da malha não tem a quem perguntar.

**Failover** · Aqui é **manual**, e é procedimento, não recurso: desabilitar o antigo → restaurar o
backup → subir → reapontar os clientes. Cabe na janela de 8 h da vida do crachá
([Arquitetura §4.3](02-arquitetura.md)).

**~~Lease~~** · *Descartado.* Era o aluguel com prazo que sustentaria a eleição. Caiu junto com ela:
sem um store linearizável, dois nós assumem com a mesma época N+1 e o fencing aceita os dois
([Arquitetura §4.1](02-arquitetura.md)). Registrado aqui porque o termo aparece nos relatórios do
briefing e no histórico das sessões 4 e 5.

**Slot** · Uma posição no cofre local, numerada, com um apelido opcional. `slot 1 = proton`.

**Quarentena** · Estado de uma conta cujo refresh token morreu (`invalid_grant`). Fica fora da rotação
e **falha explicitamente**, em vez de silenciosamente. No JSON é `poolStatus`, não `authStatus`: a
causa é de autenticação, mas a quarentena é **a nossa reação** a ela ([Interfaces §1.3](06-interfaces.md)).

**Rotação** · ⚠️ **Palavra sobrecarregada — sempre qualifique.** São três coisas distintas, e confundi-las
já produziu não-objetivo mal escrito:

| Uso | Significa | Automático? |
|---|---|---|
| **rotação do refresh token** | o servidor da Anthropic consome o token atual e emite outro a cada renovação | do servidor, e é a causa raiz do projeto |
| **troca de conta** *(preferir "troca")* | passar a usar outra assinatura | **não** — exige humano na decisão ([Produto §5](01-produto.md)) |
| **"estar na rotação"** | pertencer ao conjunto de contas elegíveis | é o `poolStatus` |

**Renovar** é automático e 24/7; **trocar** não é. Quando o texto disser só "rotação", leia o primeiro
sentido.

## Da plataforma

**`.credentials.json`** · Onde a credencial mora, em `~/.claude/` no Linux e
`%USERPROFILE%\.claude\` no Windows. **Guarda `claudeAiOauth` e `mcpOAuth` no mesmo arquivo** — é a
razão do invariante I-1. No macOS é Keychain, e por isso o macOS está fora de escopo.

**`.claude.json`** · Arquivo **de identidade**, e note a assimetria: fica na *home*, não dentro de
`.claude/`. Contém `oauthAccount` (quem você é) e `machineID`.

**`mcpOAuth`** · Bloco do `.credentials.json` com os tokens dos servidores MCP. Nesta máquina, 7
servidores. **Perder isto é o dano nº 1** que este projeto precisa não causar.

**`machineID`** · Identificador de 256 bits em `.claude.json` — o "Device ID", enviado com
`account_uuid` e `organization_uuid`. Vive dentro do `CLAUDE_CONFIG_DIR`, então um config dir novo gera
um dispositivo novo.

**Refresh token** · O que rotaciona. **De uso único**: renovar consome o atual e emite outro. É a causa
raiz de todo o problema deste projeto. Prefixo `sk-ant-ort01-`, 108 caracteres.

**Access token** · O que **não** rotaciona. Vale 5–8 h. Prefixo `sk-ant-oat01-`, 108 caracteres.

**Margem de renovação** · A vida restante a partir da qual o Claude Code decide renovar sozinho:
**menos de 5 minutos** dispara, 6 ou mais não ([R11 §3](../briefing/11-sessao-longa-e-a-margem-de-renovacao.md)).
Importa por dois motivos opostos: com `refreshToken` **presente e inválido**, cair nessa margem é o que
apaga a credencial (I-2); com o campo **ausente**, nada dispara — nem na margem, nem depois do
vencimento. Não existe timer de fundo: o cliente só age ao **abrir a sessão** e ao **fazer uma
requisição**. É por isso que manter o crachá fresco é trabalho do kyōmei (I-18).

**`setup-token`** · Comando que minta um token OAuth de **um ano**, escopo `user:inference` apenas.
Não é salvo em lugar nenhum, não perturba a credencial existente, e **não tem UI de revogação** — é por
isso que serve como escotilha e não como fundação.

**`apiKeyHelper`** · Configuração que roda um script para obter a chave. **Não serve para crachá de
assinatura**: manda a saída em `X-Api-Key` *e* `Bearer`, e o `X-Api-Key` faz o servidor julgar o token
como chave de API inválida. Medido em [R15 §2](../briefing/15-as-tres-portas-medidas.md).

**`CLAUDE_CONFIG_DIR`** · Variável que move o diretório de configuração. Funciona no CLI; **a extensão
do VSCode a ignora** (issue #30538).

**Managed settings** · Configuração de escopo mais forte que tudo, em `/etc/claude-code/` ou
`C:\Program Files\ClaudeCode\`. É o que dá `requiredMinimumVersion` / `requiredMaximumVersion` — a
uniformidade de versão sem escrever código.

**`StopFailure`** · Hook que dispara quando o turno termina por erro de API. Matchers: `rate_limit`,
`overloaded`, `authentication_failed`, `oauth_org_not_allowed`, `billing_error`, e outros.
**Saída e código de retorno são ignorados** — não decide, só provoca efeito colateral.

**Remote Control** · Recurso desativado quando `ANTHROPIC_BASE_URL` aponta para host não-Anthropic
(desde a v2.1.198), **sem variável de escape**. É o custo real de qualquer proxy, e um dos motivos de
o chaveiro ter vencido.

## Do catálogo

**`R-nn`** · Um dos 98 recursos catalogados no [R7 §2](../briefing/07-catalogo-de-recursos-e-cronograma.md),
levantados de 13 projetos existentes.

**`F-n`** · Uma das 6 lacunas que o cenário de equipe exige e **nenhum projeto existente tem**
([R7 §3](../briefing/07-catalogo-de-recursos-e-cronograma.md)):

| | | Estado |
|---|---|---|
| **F-1** | renovação com dono único | satisfeito **por construção** — existe uma máquina, logo existe um dono |
| **F-2** | lock distribuído | ❌ **cancelado** — não há o que travar entre nós quando só um nó escreve |
| **F-3** | distribuição segura de credencial | fase 3 |
| **F-4** | **revogar o acesso de uma pessoa** — o que mata o `setup-token` como caminho principal | fase 3 |
| **F-5** | visão de quem está usando o quê agora | fase 3 |
| **F-6** | uniformidade de versão de cliente | fase 4 |

F-1 e F-2 mudaram de estado ao se adotar o coordenador fixo. Eram as duas lacunas que a eleição
existia para preencher — e desaparecem quando não há eleição.

**`I-n`** · Um invariante deste projeto. Ver [Invariantes](05-invariantes.md).
