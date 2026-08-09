# Relatório 2 — Dossiê aprofundado: issues, PRs, risco real e ecossistema VSCode

> **Data:** 2026-08-04 · Dados extraídos via `gh` CLI (repos, issues, PRs, comentários, releases,
> contribuidores, cadência de commits), leitura direta dos termos da Anthropic e da documentação
> oficial do Claude Code, mais busca em Reddit/HN/Marketplace.
> **Complementa e corrige** o [Relatório 1](01-comparativo-inicial.md).

---

## Sumário executivo — o que mudou desde o Relatório 1

Cinco descobertas alteram a decisão:

1. **A Anthropic documenta oficialmente rodar várias contas lado a lado.** A variável
   `CLAUDE_CONFIG_DIR` aparece na documentação oficial com o texto *"Useful for running multiple
   accounts side by side"* e um exemplo de alias. Um funcionário da Anthropic recomendou exatamente
   isso na issue #261 do repositório do Claude Code. Isso muda a conversa de "gambiarra tolerada"
   para "mecanismo documentado".
2. **A Anthropic também documenta proxy local com injeção de credencial.** A página
   *Securely deploying AI agents* ensina a apontar `ANTHROPIC_BASE_URL` para `localhost` e diz que o
   proxy pode inspecionar e modificar as requisições, *"including injecting credentials"*.
3. **O aviso de banimento do ccflare é opinião não fundamentada.** Foi escrito dois dias após a
   criação do repositório, sem nenhum caso relatado. O commit de código que removeu as estratégias
   justifica com *"simplicity and clarity"*; a justificativa de banimento aparece só no commit de
   documentação, três minutos depois. Zero usuários do ccflare relataram banimento.
4. **Os banimentos reais e documentados existem — mas em outro perfil.** Estão concentrados no
   `claude-relay-service`, e envolvem **compartilhamento de conta entre várias pessoas** (拼车,
   "carona") hospedado em **VPS remota**. Um usuário solo no mesmo projeto relatou dois meses sem
   problema algum.
5. **Já existem ~6 extensões VSCode de troca de conta** — o Relatório 1 errou ao dizer que não
   existiam. A maior tem 2.599 instalações. Nenhuma dominou o espaço, mas o terreno não é virgem.

**Recomendação revisada:** continua sendo o **claude-swap**, mas por um motivo diferente e com uma
ressalva importante — ver a seção 6.

---

## 1. Risco real: termos de uso e banimentos

Esta é a seção mais importante do dossiê, porque foi a que mais mudou.

### 1.1 O que os termos realmente dizem

| Cláusula | Texto | Se aplica a você? |
|---|---|---|
| Consumer Terms §2 | "You may not share your Account login information, Anthropic API key, or Account credentials with anyone else." | **Não** — você é o único usuário |
| Consumer Terms §3.2 | proibição de revender o serviço | **Não** |
| Consumer Terms §3.7 | proibido acessar "through automated or non-human means, whether through a bot, script, or otherwise", exceto via API key ou permissão explícita | **Ambíguo** — é o ponto sensível |
| Múltiplas contas | **Não existe cláusula.** Verificado por leitura direta. | — |

A **Usage Policy** (vigente desde 2025-09-15) só menciona múltiplas contas em três contextos, todos
inaplicáveis: coordenar atividade **maliciosa** entre contas, **burlar um banimento** com outra conta,
e automação na **criação** de contas.

A página *Legal & Compliance* do Claude Code foi **suavizada** desde fevereiro de 2026. A frase dura
— *"Using OAuth tokens obtained through Claude Free, Pro, or Max accounts in any other product, tool,
or service … is not permitted"* — **não está mais lá**. O texto atual proíbe que desenvolvedores
terceiros ofereçam login Claude.ai ou roteiem requisições por credenciais Pro/Max
**"on behalf of their users"** — ou seja, servindo *outras pessoas*. Thariq Shihipar, da Anthropic,
pediu desculpas publicamente pela versão de fevereiro ter sido "confusa" e esclareceu que uso pessoal
local da própria assinatura está ok.

### 1.2 O que a Anthropic documenta que você pode fazer

Duas citações da documentação oficial, ambas favoráveis:

**Sobre múltiplas contas** (`env-vars`, sobre `CLAUDE_CONFIG_DIR`):
> "Override the configuration directory (default: `~/.claude`)… **Useful for running multiple accounts
> side by side: for example, `alias claude-work='CLAUDE_CONFIG_DIR=~/.claude-work claude'`**"

**Sobre proxy local** (`agent-sdk/secure-deployment`):
> "Claude Code supports two methods for routing sampling requests through a proxy…
> `export ANTHROPIC_BASE_URL="http://localhost:8080"` … Your proxy receives plaintext HTTP requests,
> can inspect and modify them (**including injecting credentials**), then forwards to the real API."

Existe ainda um `CLAUDE_SECURESTORAGE_CONFIG_DIR` (não documentado) que isola só as credenciais.

**Posição pública de funcionário da Anthropic:** Thariq Shihipar — *"We haven't changed anything here.
It's not against terms of service to have multiple MAX accounts."* Vários usuários relatam que o
suporte confirma até **três contas** por telefone/meio de pagamento.

### 1.3 Quem realmente é punido

| Categoria | Enforcement | Evidência |
|---|---|---|
| Compartilhar / revender contas | **Confirmado** | Anúncio público da Anthropic em 2025-07-28: *"A small number of users are violating our usage policies by sharing and reselling accounts… we're taking appropriate action"* |
| Ferramentas terceiras usando OAuth de assinatura | **Confirmado, mas virou cobrança** | Desde abril/2026 (anúncio de Boris Cherny) o uso por terceiros passou a consumir "extra usage" em vez de gerar banimento |
| Indivíduo com várias assinaturas legítimas | **Misto, causalidade nunca estabelecida** | Ver abaixo |

Os casos individuais, examinados um a um:

- **Banimento revertido:** usuário com 2 contas Max no mesmo notebook, mesma rede, sem ferramenta
  terceira. Conta **reinstaurada após recurso** — falso positivo.
- **O pior caso público (13 contas Max 20x banidas):** o dono rodava 10–15 terminais, um
  **"load optimizer" com rotação automática de token**, 12–16h por dia, com 5 compras em sequência.
  Depois tentou recuperar acesso com **VPN e cartões diferentes** — isso é evasão de banimento, que é
  violação explícita por si só. Não é um dado limpo.
- **"Confirmado: bane quem tem múltiplas contas"** — o título não se sustenta na própria thread; as
  respostas principais citam o suporte confirmando que múltiplas contas Max são permitidas.
- **Conta suspensa em 3 minutos** — suspensa antes de qualquer rotação acontecer; é triagem
  antifraude de cadastro/pagamento, não detecção de rotação.

**Evidência negativa relevante:** buscas por `banned proxy` e `account banned switching` no repositório
oficial do Claude Code retornam **zero resultados**. Existem 20+ ferramentas públicas de troca de conta
no GitHub, várias com 100–1.500 estrelas e commits recentes, e **nenhuma issue em nenhuma delas relata
banimento atribuído à ferramenta**.

**Os únicos banimentos confirmados** aparecem no `claude-relay-service`:
- issue #587 (2025-10-17, 40 comentários): *"tive duas contas Claude MAX 20x banidas em sequência"*
- issue #1048 (2026-03-03, 21 comentários): *"todas as minhas cinco contas foram banidas ontem à noite"*
  — duraram de um a três dias.

Mas **todos** esses relatos envolvem **carona (拼车) entre várias pessoas + VPS remota**. O
contraexemplo na mesma thread é decisivo: um usuário com conta própria, servidor em Singapura e
Cloudflare, relata *"dois meses nessa configuração, sem banimento"*, e confirma *"uso sozinho"*.

O diagnóstico técnico mais citado na #1048 não é "trocou rápido demais", e sim **fingerprint**: clientes
Claude Code em versões diferentes atrás do mesmo relay parecem, do lado do servidor, um mesmo
dispositivo fazendo upgrade/downgrade repetido.

### 1.4 Sinais de detecção que existem de fato

Confirmados pela documentação e por captura de tráfego:
- Telemetria para `api.anthropic.com/api/event_logging/batch` (lotes a cada ~5s), `statsig.anthropic.com`
  e um endpoint Datadog.
- **Device ID** persistente (256 bits) em `~/.claude.json`, permanente até ser apagado, enviado junto
  com `account_uuid`, `organization_uuid`, `session_id`, `subscription_type`, `platform`, `arch`, `is_ci`.
- Headers `x-app: cli`, `User-Agent: claude-cli/2.x.x (external, cli)` e um header de billing com
  fingerprint de versão.
- URL do repositório git enviada como hash SHA256 (16 primeiros caracteres).

**Contraintuitivo, mas importante: mantenha a telemetria LIGADA.** Shihipar observou que ferramentas
terceiras geram tráfego incomum *"sem nenhuma da telemetria usual que o harness do Claude Code fornece"*.
Usar o binário `claude` real preserva justamente os sinais que fazem você parecer normal. Desligar
telemetria deixa você **mais** anômalo, não menos.

**Rumor sem fundamento:** a história de que "logar do quarto dispositivo gera banimento permanente sem
recurso" vem de um site que aparenta ser fazenda de conteúdo, e o projeto que ele cita não existe no
GitHub. A Anthropic não documenta limite de dispositivos.

### 1.5 Veredito de risco

| Comportamento | Risco | Por quê |
|---|---|---|
| Ter N assinaturas próprias no seu nome | **Muito baixo** | Sem cláusula proibindo; funcionário confirmou publicamente |
| Isolar com `CLAUDE_CONFIG_DIR` + alias, trocar manualmente | **Muito baixo** | Documentado pela própria Anthropic como o mecanismo pretendido |
| Proxy local no `ANTHROPIC_BASE_URL` na frente do binário `claude` oficial | **Baixo** | Documentado pela Anthropic, inclusive com injeção de credencial |
| Trocador de credencial que você aciona com um clique | **Baixo** | Efeito idêntico a `/login`; 20+ ferramentas públicas, zero banimentos relatados |
| **Daemon que rotaciona sozinho ao bater o limite, 24/7** | **Elevado** | É o único padrão presente no pior caso público; plausivelmente alcançado pelo §3.7 ("automated means"); contradiz "ordinary, individual usage" |
| Agentes autônomos 24/7, carga comercial em assinatura | **Alto** | Carga comercial pertence a API key, segundo a própria Anthropic |
| VPN / cartão novo / conta nova após qualquer ação | **Máximo** | Evasão de banimento é violação explícita |

**A linha que importa não é "uma conta vs. várias", nem "proxy vs. sem proxy". É acionado-por-humano
vs. autônomo.** Um trocador que você clica fica dentro de "ordinary, individual usage". Um rotacionador
que decide sozinho quando pular de conta para o trabalho nunca parar é o padrão presente em todos os
desfechos ruins que consegui documentar.

**Confiança:** alta na leitura dos termos (fontes primárias, lidas diretamente). Média no comportamento
de enforcement — a Anthropic nunca informa o motivo do banimento, então todo relato de usuário prova
associação temporal, não causa. Baixa nos detalhes de fingerprinting (vêm de análise de código vazado e
captura de pacotes, plausíveis e mutuamente corroborados, mas não oficiais).

**Dois hedges concretos:** mantenha a telemetria ligada, e jamais recorra a VPN/cartão novo/conta nova
se algo der errado.

---

## 2. claude-swap — dossiê

**Vitais:** 1.522★ / 160 forks · criado 2026-01-11 (7 meses) · último push **hoje** · MIT · Python ≥3.12 ·
~20k linhas, ~1.930 testes · 22 issues e 25 PRs abertos · versão **0.25.0b1** (`Development Status :: 4 - Beta`)

**Cadência:** 55+ releases desde janeiro, ~1 por semana. Commits/mês: jan 13 · fev 4 · mar 28 · abr 64 ·
mai 25 · jun 65 · **jul 100** · ago (4 dias) 26. Trajetória fortemente ascendente.

**Bus factor 1, mas suavizando:** `realiti4` (Onur Cetinkol) tem 299 contribuições contra 42 do segundo
colocado — ~70% da árvore. Porém, nos **últimos 100 commits**: realiti4 40, `codeslake` (Junyong Lee) 36.
Surgiu um co-mantenedor de fato nas últimas três semanas. A autoridade de merge continua só com realiti4.

**CI roda em ubuntu-latest, windows-latest e macos-latest.** Linux é alvo de primeira classe.

### Responsividade

Tempo até fechar issue (58 fechadas): mediana **2,15 dias**; 34% em menos de 24h; 76% em até 7 dias.
Isso é excepcionalmente responsivo.

### Problemas recorrentes que te afetariam

**1. Morte do refresh token de contas ociosas — o mais reportado.** Issues #189 e #124. Diagnóstico do
mantenedor: *"os access tokens vivem de 5 a 8 horas e são renovados pelo refresh token. No seu caso o
**refresh token em si está expirando**… pode ser simplesmente a **Claude revogando o refresh token
quando não vê atividade daquela conta**."* Ou seja: **é comportamento da Anthropic, não bug**. Contas
paradas apodrecem. Mitigação: rodar `cswap list` (ou `cswap auto`) com regularidade, o que renova as
contas inativas. Um usuário no Fedora 43 relatou que a versão 0.24.0 resolveu para ele; a issue segue
aberta.

**2. O endpoint de uso está sendo apertado pela Anthropic.** Issue #146: a leitura da janela de 5h
quebrou em 2026-07-16 por mudança do servidor. Mantenedor: *"em sondagens anteriores desse endpoint eu
só via `Retry-After: 0`, então **a própria regra de rate limit parece ter mudado**"* — a Anthropic passou
a aplicar bloqueios de ~1 hora no `/api/oauth/usage`. É o sinal mais adversarial que existe no
repositório: não é punição, é throttling de quem faz polling.

**3. Nunca rode dois gerenciadores de credencial ao mesmo tempo.** Duas issues (#207, #153) que pareciam
corrupção causada pelo cswap eram, na verdade, **outra ferramenta** escrevendo em
`~/.claude/.credentials.json` por trás dele — um app de menu bar de terceiros e o switcher embutido do
Orca. Custou "um dia de depuração" a um dos relatores. Se você construir uma extensão VSCode, ela deve
**chamar o cswap**, nunca escrever credencial por conta própria.

### Bugs históricos (todos corrigidos)

| # | Data | Gravidade | Tempo até corrigir |
|---|---|---|---|
| #117 | 2026-07-09 | **Envenenamento de slot** — a troca fazia backup da credencial da conta errada depois que uma sessão viva do Claude Code reescrevia seu token; os dois slots viravam a mesma conta | 1,2 dias |
| #135 | 2026-07-13 | A troca **sobrescrevia tokens OAuth de MCP ativos** com o snapshot velho | 8,7 dias |
| #79 | 2026-07-02 | `--switch-to` no slot atual **destruía credenciais importadas boas** | 1,2 dias |
| #164 | 2026-07-22 | Contas compartilhadas entre máquinas morriam simultaneamente | 5,4 dias |
| #179 | 2026-07-24 | `OverflowError` após ~1024 falhas seguidas; uso parava de atualizar para sempre | 3,1 dias |

Praticamente todo bug grave foi uma **corrida de concorrência** sobre `~/.claude/.credentials.json`. A
v0.24.0 atacou a raiz adotando o **protocolo de lock do próprio Claude Code** (PR #167).

### Banimento — posição do mantenedor

Duas issues no tema (#31 "Will this lead to an account ban?" e #58 "Не банят?"), **ambas fechadas no
mesmo dia**, e **zero relatos de banimento em todo o repositório**. Resposta idêntica nas duas:

> "`claude-swap` não cria acesso extra nem contorna os limites da Claude. Ele apenas salva e restaura o
> mesmo estado local de login/config do Claude Code que você mudaria manualmente rodando
> `claude logout` / `claude login` toda vez. Então, se ambas as contas Max são contas legítimas que você
> tem direito de usar sob os termos da Anthropic, alternar entre elas com o `cswap` deveria ser
> equivalente a deslogar de uma e logar na outra."

E sobre o próprio uso: *"Sim, eu também tenho duas contas e alterno entre elas para gerenciar os limites
de sessão."*

**Ressalva honesta que a resposta dele subestima:** o cswap **faz suas próprias chamadas** ao endpoint
não documentado `/api/oauth/usage`, continuamente, para cada conta gerenciada. A issue #146 mostra a
Anthropic apertando exatamente esse endpoint.

Duas funcionalidades propostas ficam em terreno mais frágil, e o próprio mantenedor disse isso:
- **#107** (`cswap login` próprio): o contribuidor escreveu que *"reusa o client id e os endpoints OAuth
  do próprio Claude Code, então é um **fluxo de engenharia reversa, não uma API suportada**, e vai
  quebrar no dia em que a Anthropic mudar."* Não foi mergeado.
- **#198 / PR #210** (`pin`, exige proxy MITM): mantenedor — ***"para ser honesto, estou um pouco
  hesitante em embarcar um proxy MITM na ferramenta."*** Pediu que vivesse em pacote separado.

### VSCode — o mantenedor já respondeu, e é a citação mais importante do dossiê

**Issue #47** (pedido para expor notificação de troca de credencial via WebSocket do IDE) — **fechada
como não acionável**:

> "No **Windows e Linux** você nem precisa reiniciar a extensão. Eles usam **armazenamento em arquivo
> para credenciais**, e o próprio Claude Code tem uma função que **detecta mudanças de mtime** — se o
> arquivo de credenciais muda, ele atualiza o cache. Então já deveria simplesmente funcionar. No Mac,
> como as credenciais ficam no Keychain, o cache precisa expirar primeiro. Mas esse TTL é de 30 segundos."
>
> "Sua sugestão exigiria que a **extensão VS Code do Claude Code, que é closed-source, expusesse esses
> métodos primeiro**, então não há nada acionável do lado do claude-swap. … Com base nisso, estou
> fechando este pedido."

**Issue #17** (compatibilidade com a extensão VSCode) — fechada em 0,11 dia: *"já suporta a extensão do
VS Code porque a extensão lê as configs do Claude Code por baixo dos panos. Só feche e reabra a extensão
depois de trocar."*

⚠️ **Atenção à contradição:** a #17 diz "feche e reabra"; a #47 diz "no Linux nem precisa reiniciar".
Extensões de terceiros no Marketplace também instruem a recarregar a janela. **Isso precisa ser testado
empiricamente na sua máquina antes de qualquer decisão de arquitetura** — é o item nº 1 da seção 7.

**Issue #19** (conta diferente por janela do VSCode) — fechada: *"sessões por aba no VS Code
provavelmente **não são possíveis**"*. A resposta foi o `cswap run <n>`, que roda contas alternativas em
terminais enquanto o VSCode fica na conta padrão.

### Superfície para automação

Contrato JSON versionado e explicitamente aditivo (`SCHEMA_VERSION = 1`, camelCase, com testes):
- `cswap list --json` — todas as contas + uso/quota, com `usageFetchedAt`, `lastGoodUsage`, `disabled`,
  e projeção semanal (`expectedPct`, `aheadOfPace`, `projectedExhaustionAt`, `willLastToReset`)
- `cswap status --json` — conta ativa · `cswap switch [n] --json` — troca e resultado
- `cswap auto --json` — **stream NDJSON** com eventos `poll`, `switch`, `no-switch`,
  `account-quarantined`, `all-exhausted`, `error`
- `cswap auto --once` — códigos de saída: `0` trocou, `1` erro, `2` nada a fazer, `3` bloqueado

Não há daemon HTTP nem socket — você chama o binário e lê JSON. Para uma extensão VSCode isso é
suficiente e é, provavelmente, a interface mais estável.

### Roadmap: aceito e rejeitado

Entregue recentemente: estratégia `consume-first`, temas, indicador de ritmo semanal, `cswap move`/`swap`,
apelidos por conta, `disable`/`enable`, perfis de sessão `cswap run`, espelhamento de MCP, XDG no Linux.

Aberto e desejado: **`cswap service install`** (systemd/launchd — issue #90, com implementação pronta em
fork, sem resposta do mantenedor). *Hoje, no Linux, a resposta documentada é uma linha de crontab:*
`*/5 * * * * cswap auto --once --json >> ~/.cswap-auto.log`.

Rejeitado ou resistido: integração via WebSocket do IDE (#47, closed), conta por janela (#19,
"provavelmente impossível"), suporte a Codex (*"é por isso que estou hesitante em assumir o fardo de
manutenção"*), proxy MITM (#198, tem que ser pacote separado), suporte ao app desktop (#14, aberto desde
abril **sem resposta**, 5+ pedidos da comunidade).

### O que morderia você, em ordem

1. **Morte de refresh token de conta ociosa** (#189, #124) — mitigue rodando `cswap list`/`auto` com
   regularidade.
2. **Nunca rode um segundo gerenciador de credencial** (#207, #153).
3. **As decisões do `auto` dependem de um endpoint que a Anthropic está mexendo** (#146, #208).
4. **Bus factor 1 para merge**, com 25 PRs abertos, alguns gigantescos (#216 tem +32.517 linhas).
5. **Churn de versão** — ~1 release/semana, linha 0.2x. Fixe a versão; a v0.24.0 trocou o protocolo de
   lock inteiro.
6. **`cswap auto` no Linux não tem serviço supervisionado** (#90 aberto). E atenção: um daemon `auto` de
   longa duração **continua executando o código com que subiu** — reinicie após cada upgrade.

---

## 3. teamclaude — dossiê

**Vitais:** 211★ / **67 forks** · criado 2026-03-24 (4,4 meses) · último push hoje · MIT · JavaScript ESM,
**zero dependências de runtime**, Node ≥20 · 47 arquivos de teste · 5 issues e 3 PRs abertos

**Bus factor 1, severo:** MagicalTux (Mark Karpelès) tem **152 de 176 commits (86%)**. Segundo colocado:
7 commits. Toda decisão arquitetural é dele — e ele diz isso explicitamente na #154: *"essa decisão é
minha, não algo a resolver por ordem de merge."*

**Releases:** 13 tags, todas em um mês (v1.0.9 em 27/06 → v1.1.11 em 27/07). **Nenhuma release desde
2026-07-27**, embora 7 PRs tenham sido mergeados em 04/08 — o master está à frente do npm. Como o
auto-update instala do npm, um checkout git e um `npm install` são hoje produtos diferentes.

**Buraco de atividade:** maio de 2026 teve **zero commits** (~6 semanas de silêncio).

### O defeito que mais te afetaria

**Issue #137 (aberta):** *"429 de rate limit nunca faz failover para uma conta ociosa saudável."* Num
throttle por minuto, o teamclaude **deliberadamente não rotaciona**. Com 3 contas — uma throttled e uma
conta Max ociosa em 9% da semana — a requisição trava 60s+ e retorna 429, e o Claude Code aborta.

Isso é **por design**, decidido na issue #84 ("storming"): ~30 agentes a todo vapor, uma conta acabou, o
rebanho inteiro caiu na próxima ao mesmo tempo, throttled, cascata. Duas conclusões que ainda governam o
comportamento: (1) controle de tempestade — após trocar, a concorrência começa em 1 e sobe; (2) **nunca
rotacionar em 429 transitório**, só em rejeição de quota, porque rotacionar só move o burst e joga fora o
cache KV da primeira conta.

**Para um pequeno conjunto de assinaturas pessoais, esse é exatamente o cenário para o qual você
adotaria a ferramenta.** O mantenedor reabriu a questão em 2026-07-27: *"quero ser direto: não trato mais
isso como resolvido — foi confirmado pela última vez em junho e o upstream pode muito bem ter mudado."*
Ele propôs um teste decisivo (`curl` numa requisição fixada na conta B via `/tc-acct/<B>/` enquanto A
está throttled; 200 = o limite é por conta, 429 = é por IP) e se ofereceu para mergear a correção com
`failoverOnRateLimit` desligado por padrão. **Ninguém rodou esse teste.**

### Outras armadilhas

- **Padrões conservadores a ponto de surpreender.** `distributeSessions`, `holdSeconds`, keep-warm e a
  sonda de quota estão **todos desligados**. De fábrica, a rotação é puramente por quota a 98% — com
  duas contas saudáveis você vai ver uma conta atender tudo e concluir que está quebrado. É literalmente
  a issue #104, cuja resposta foi "isso é normal".
- **Estado envenenado** (#46): um `teamclaude.state.json` velho causou **429 sintético permanente**
  ("All N accounts exhausted") sem nenhuma chamada upstream — cache de `unified7d: 0.98` de antes de um
  upgrade Pro→Max. Corrigido, mas lembre-se: `rm ~/.config/teamclaude.state.json` é seguro.
- **Fork com malware** (#9, 2026-05-06): *"seu projeto teamclaude está sendo soft-forkado e usado para
  distribuir malware"*. O sinal era um commit de README trocando links de download por um ZIP cru. Por
  isso o README diz que o teamclaude **nunca** é distribuído como binário. Com 67 forks, confira o que
  você instala — e note que o **auto-update vem ligado por padrão** (`TEAMCLAUDE_DISABLE_AUTOUPDATE=1`).
- **Fingerprint TLS abandonado** (PR #65, palavras do mantenedor): *"o upstream agora vê o fingerprint
  TLS/h2 do nosso Node em vez do byte-exato da Claude — é o custo do design terminante, escolhido em
  favor da correção."* Versões antigas repassavam bytes para preservar o fingerprint exato. **É o risco
  de detectabilidade mais concreto de todo o dossiê**, e foi uma troca consciente.
- **Quebra mensal por mudança do Claude Code:** Remote Control com 403 (#57), Remote Control de novo
  (#110), anexos de imagem sumindo (#83), `/advisor fable` sem rotear (#98), Fable travando o pipeline
  (#116), crash de stream no Node 18 (#128). Essa cadência é seu imposto de manutenção.

### MITM — melhor do que eu esperava

**Praticamente nenhum problema de certificado reportado.** A CA é gerada por uma implementação X.509 em
JavaScript puro (sem openssl, sem dependências), guardada no diretório de config, e confiada **apenas
pelo processo `claude` lançado com `NODE_EXTRA_CA_CERTS` — nunca instalada no trust store do sistema**.
A chave privada da CA nunca é escrita em disco; o TLS para a Anthropic continua totalmente verificado.
Há autoteste embutido.

### Linux

Bem servido, sem issues abertas específicas de Linux. PR #153 (mergeado em 04/08, **ainda não lançado**)
adiciona `teamclaude service install` com **unit systemd `--user`**. PR #117 traz flake Nix + módulos
NixOS/Home Manager. A única issue específica de SO é de macOS. Fricção conhecida: rodar headless como
serviço significa **sem TUI**, e o `teamclaude status` é pobre — foi exatamente a queixa de dois usuários
no PR #19.

### Superfície de controle para uma extensão

| Superfície | Auth | O que dá |
|---|---|---|
| `GET /teamclaude/status` | **isenta em loopback** | JSON completo: conta atual, threshold, rotas, sessões, e por conta: nome, tipo, org, prioridade, disabled, status, sessões, quota, uso, `rateLimitedUntil`, `pausedUntil` |
| `POST /teamclaude/reload` | idem | Re-sincroniza contas do arquivo de config sem reiniciar |
| `GET /tc-acct/<nome-ou-índice>/v1/messages` | idem | **Pin por requisição.** Marcado como deprecado (não funciona dentro de túnel CONNECT), mas implementado e testado |
| `TC_ACCT` (env) | — | Pin por sessão, funciona nos dois modos |

**O mecanismo de troca que você usaria:** o `syncAccountsFromDisk` lê mudanças de `priority` e `disabled`
no reload. Então: **escrever `priority` no JSON de config → `POST /teamclaude/reload` → a conta preferida
muda ao vivo.** Como prioridade mais alta preempta a conta atual saudável, isso troca de verdade. É seu
"endpoint de switch" hoje, em duas chamadas, sem reiniciar e sem TUI.

**O mantenedor é receptivo?** Ninguém nunca pediu um endpoint de troca, então não há rejeição. Os sinais
adjacentes são positivos: ele aceitou expor `inFlight` por conta *"para monitoramento externo"*; no
comentário mais recente do repositório destacou que pegaria *"o commit de observabilidade (conta servindo
e modelo resolvido por sessão, expostos no `/teamclaude/status`)"* de qualquer jeito; e quando perguntaram
sobre usar o proxy com multiplexadores de agente (#108), ele respondeu com um guia completo e **entregou
o `teamclaude env` (PR #120) para tornar aquilo um one-liner**. Contra-sinal: no PR #19 (dashboard web)
ele perguntou *"não tenho certeza de que um dashboard web acrescente muito em relação à TUI, você tem uma
justificativa?"* e acabou fechando por staleness — não por mérito.

### Roadmap

Em andamento: PR #95 (multi-provider, do próprio mantenedor) vs. PR #154 (arquitetura concorrente de um
contribuidor) — decisão de design pendente. PR #146 reestrutura o README de 48KB em `docs/`.
**Issue #72: ele está considerando renomear o projeto**, citando *"a atitude geral da Anthropic quanto a
proteger o que é um primeiro nome bastante comum"*. **Conte com mudança do nome do pacote npm.**

**Doutrina "passivo-apenas"** — o princípio que governa as rejeições: *"o teamclaude é passivo-apenas —
ele nunca origina chamadas à API da Anthropic, apenas observa o tráfego que o Claude Code manda pelo
proxy."* Por isso foram rejeitados: failover em 429 (#13/#21 — argumento de que o throttle é keyed no
**IP de saída**, não na conta, logo trocar de conta não ajudaria), sonda de quota em background (#14,
#16 — depois entrou opt-in e desligada), barra de quota semanal do Sonnet (#1).

---

## 4. ccflare — descartado, e o motivo importa

**Vitais:** 1.032★ / 137 forks · último push **2026-04-19** · MIT · **zero releases, zero tags**

**O projeto está efetivamente abandonado:**

| Mês | Commits |
|---|---|
| 2025-07 | 66 |
| 2025-08 | 33 |
| 2025-09 a 2026-03 | **0** |
| 2026-04 | **1** (o squash "ccflare v2") |
| 2026-05 a 2026-08 | **0** |

- **Último comentário do dono em qualquer lugar do repositório: 2025-08-19.** Quase **12 meses** de
  silêncio com os usuários.
- **Último PR mergeado: #35, em 2025-08-24.** Todos os PRs abertos desde então (12 abertos + ~8 fechados
  sem merge) nunca entraram — incluindo suporte a Sonnet 4.5.
- Em 2026-04-19 ele fechou 6 issues antigas em lote **sem um único comentário** e sumiu de novo.
- **PR #61 "remediate 21 dependency vulnerabilities (bun audit)"** (2026-07-23) — sem revisão. A árvore
  publicada tem **21 CVEs de dependência sem patch**.
- Issues abertas com **zero comentários**: #51 (jan/2026, pedindo autenticação na API), #57 (jul/2026,
  bug bem diagnosticado **com PR anexo**), #59.
- A comunidade já migrou: as próprias issues (#25, #27, #28, #42, #43) redirecionam para o fork
  **`tombii/better-ccflare`** (248★, push em 2026-08-01, com CODEOWNERS e automação de release).

**As 1k estrelas são um artefato do 3º trimestre de 2025.**

### O aviso de banimento — anatomia de uma afirmação sem fonte

Foi decidido unilateralmente, em código, **dois dias após a criação do repositório**. Não houve issue,
discussão ou relato de usuário antes. A aba de discussões está desabilitada, e buscar `ban` em todas as
issues retorna **zero resultados**.

- **Commit `3526bd2d` (2025-07-27)** remove 105 linhas de estratégias. Justificativa do próprio commit:
  *"for simplicity and clarity"* e *"improves maintainability"*. **Banimento não é mencionado.**
- **Commit `00c01a0a`, três minutos depois** — commit de *documentação* — introduz a justificativa:
  *"due to account safety concerns and Claude anti-abuse heuristics… prevent user confusion and
  potential account bans."*

O texto que ficou na documentação afirma que round-robin "cria padrões suspeitos" e "padrões de uso não
naturais". **É julgamento a priori do autor no segundo dia de projeto, não post-mortem de banimentos
observados.** A documentação, aliás, se contradiz sobre a duração da sessão (5h num arquivo, 1h em
outro), e o `.env.example` **até hoje anuncia as estratégias removidas**, entregando configuração
inválida a quem copiar.

### Segurança — o projeto documenta os próprios buracos e nunca os fechou

O `docs/security.md`, com cabeçalho *"Last Security Review: July 30, 2025"* (nunca revisado), lista como
**ações imediatas necessárias**: sem autenticação em nenhum endpoint, bind em `0.0.0.0`, tokens OAuth em
texto puro no SQLite, sem HTTPS, sem CORS. **Verifiquei o código: os quatro continuam verdadeiros no
HEAD.** `grep` por encriptação retorna zero; `grep` por guarda de autenticação retorna zero.

Impacto prático: qualquer um na sua LAN — ou qualquer site que seu navegador visite, via CSRF sem CORS
contra `localhost:8080` — pode enumerar, adicionar ou apagar contas e ler todo o histórico de prompts e
respostas.

### E não serve para o que você quer

Buscas por `vscode`, `extension`, `IDE`, `cursor` em todas as issues: **zero resultados**. A
`SessionStrategy` escolhe **uma conta global** e ignora completamente o `RequestMeta` — não há header,
query param ou config para dizer "essa requisição vai na conta X". O único jeito de tocar numa conta
específica é **pausar todas as outras** pela API sem autenticação.

---

## 5. Alternativas — levantamento

| Repo | ★ | Último push | Licença | Mecanismo | O que é |
|---|---|---|---|---|---|
| `Wei-Shaw/claude-relay-service` | **12.471** | 2026-07-31 | MIT | Proxy | Relay do mercado chinês, feito para **拼车 (carona/compartilhamento)** |
| `kaitranntt/ccs` | **2.780** | 2026-08-03 | MIT | Proxy + perfis | Switcher entre Claude/Gemini/Copilot/OpenRouter com dashboard |
| `tombii/better-ccflare` | 248 | 2026-08-01 | MIT | Proxy | **Sucessor vivo do ccflare** |
| `Dicklesworthstone/coding_agent_account_manager` (caam) | 154 | **hoje** | MIT + adendo | Troca de credencial | CLI em Go, troca sub-100ms |
| `codeking-ai/cligate` (ex-proxypool-hub) | 118 | 2026-06-28 | AGPL-3.0 | Proxy | Gateway multi-CLI |
| `quinnjr/claude-code-profiles` | 58 | 2026-07-30 | MIT | Troca de config-dir | Wrapper shell sobre `CLAUDE_CONFIG_DIR` |
| `VictorMinemu/CC-Router` | 23 | 2026-06-05 | MIT | Proxy | Round-robin; **stale, issues sem resposta** |

**Dois merecem atenção real para o seu caso:**

**`caam` — o melhor encaixe estrutural.** É troca de credencial, não proxy: nada fica no caminho da
requisição, logo **não há fingerprint a normalizar, não há superfície antiabuso e não há API de gestão
sem autenticação**. O recurso `shallow-profile` / `shallow-spawn` é exatamente **pin de conta por
sessão** — a coisa que o ccflare estruturalmente não faz — mantendo `~/.gitconfig`, `~/.ssh` e
`~/.claude/projects` compartilhados. Binário Go, nativo de Linux, com instalação assinada (cosign). O
FAQ dele argumenta: *"**É contra os termos de uso?** Não. Você está usando suas próprias assinaturas
legitimamente compradas. O `caam` só gerencia arquivos de auth locais — não compartilha contas, não
burla rate limits, não modifica tráfego de API."*
Riscos: bus factor 1 e o autor **recusa PRs externos** por política; a licença tem um adendo que revoga
todos os direitos para Anthropic/OpenAI (irrelevante para uso privado, problema se virar produto); e a
issue #19 mostra que o malabarismo com arquivos de token pode revogar permanentemente uma conta Codex
(não houve equivalente do lado Claude). Alerta relevante para integração com IDE: as sessões shallow
**desabilitam o Agent View por padrão** porque o daemon supervisor `--bg` não fica preso ao `HOME`
shallow e vazaria requisições para a conta errada.

**`quinnjr/claude-code-profiles` — a coisa mais simples que funcionaria.** ~~~100 linhas de shell~~ em
volta do `CLAUDE_CONFIG_DIR`, MIT, ativo (v1.2.0 em 30/07), **zero superfície de ToS** porque nunca toca
no tráfego. ~~A issue #8 confirma que **Linux é exatamente onde o mecanismo dele é sólido** (no macOS o
Keychain não é keyed pelo config dir e todos os perfis dividem uma credencial).~~

> **[rev.6] · 2026-08-07 — as duas afirmações riscadas estão erradas.**
>
> **(a) Tamanho:** são **3.013 linhas** em três runtimes — `.sh` 1031, `.ps1` 862, `.cmd` 824, mais os
> instaladores — com CI de release, `SHA256SUMS` e updater com recusa de downgrade.
>
> **(b) macOS:** **a issue #8 foi retratada pelo próprio autor e fechada como concluída, sem mudança de
> código.** Instrumentando `/usr/bin/security` com um shim, ele mostrou que o Claude Code **deriva o
> service name do Keychain a partir do config dir**: `Claude Code-credentials-{first8(sha256(CLAUDE_CONFIG_DIR))}`.
> Prova empírica no comentário: `~/.claude` → `…-affa1db3`; `~/.claude-personal` → `…-540b45ef`. E existe
> **`CLAUDE_SECURESTORAGE_CONFIG_DIR`** para sobrepor. O que ele via era estado obsoleto de uma migração
> anterior. **`CLAUDE_CONFIG_DIR` sozinho basta no macOS**, e não há wrapper de Keychain no código dele.
>
> Ver [R13 §10](13-achados-da-comunidade.md), correções C-1 e C-2. O novo dotfile
`.claude-profile` com troca automática ao `cd` dá seleção de conta por projeto de graça — o que é,
possivelmente, uma história melhor para VSCode do que um seletor, já que a conta segue a pasta do
workspace.

**Descartados:** o `claude-relay-service` é feito para compartilhamento e carrega os **únicos banimentos
confirmados** deste levantamento; o `CC-Router` é stale, com issues sem resposta e um README que admite o
risco de ToS; o `cligate` tem commits literalmente intitulados `delete`, `delete`, `pet`.

**Menção honrosa:** o `ccs` (2.780★) é **o único projeto do levantamento que trata risco de banimento
como problema de engenharia** e não como aviso em documentação: após um evento real de enforcement
(#509, uma conta Google desabilitada por rodar Gemini e Antigravity ao mesmo tempo), o mantenedor
implementou deduplicação de conta entre provedores, **detecção de ban/desativação parseando as
mensagens de erro do upstream com auto-pause**, e avisos de conflito de sessão concorrente.

---

## 6. Ecossistema VSCode

### 6.1 Já existe prior art — o Relatório 1 errou

Extensões que trocam contas OAuth de verdade (dados do Marketplace via API):

| Extensão | Instalações | Atualizada |
|---|---|---|
| `sairambkrishnan.claude-code-profile-switcher` | **2.599** | 2026-04-02 |
| `leog.claude-code-config-dir-patcher` | 319 | 2026-06-29 |
| `faisalsannan.account-switcher-for-claude-code` | 286 | 2026-08-01 |
| `tundak.claude-code-profile-manager` | 279 | 2026-05-09 |
| `KrzysztofZander.claude-code-account-switcher` — troca `.credentials.json`, % de uso ao vivo, status bar | 269 | 2026-07-23 |
| `DercasDrol.claude-parallel-accounts` — conta por janela | 45 | 2026-07-13 |

Mais ~8 abaixo de 200 instalações. **Categoria diferente, base muito maior, fácil de confundir:**
trocadores de *provedor/endpoint* (mexem em `ANTHROPIC_BASE_URL` + API key, não em login OAuth) —
`Skyrain.vs-cc-switch` tem **7.504** instalações.

**Ninguém venceu.** Nenhuma passa de 2,6k instalações, a maioria está abaixo de 300 e tem menos de seis
meses. Há espaço, mas não é território virgem.

### 6.2 Como a extensão oficial resolve credenciais

**Ela lança o CLI como processo filho — documentado, não inferido:** *"The extension bundles its own copy
of the CLI for the chat panel."* E a costura que prova isso é a configuração `claudeCode.claudeProcessWrapper`:
*"Executable used to launch the Claude process. The bundled binary path is passed as an argument when
present."*

Dois pontos de injeção de ambiente: a configuração `claudeCode.environmentVariables` do VSCode e o bloco
`env` no `settings.json` do Claude Code (*"aplicado a toda sessão e aos subprocessos que o Claude Code
lança"*). A documentação confirma que `apiKeyHelper`, `ANTHROPIC_API_KEY` e `ANTHROPIC_AUTH_TOKEN`
*"se aplicam ao CLI e às superfícies que o embrulham, incluindo a extensão do VS Code."*

**Bugs conhecidos da extensão que restringem qualquer projeto:**
- **#30538 — a extensão VSCode ignora `CLAUDE_CONFIG_DIR`** (aberta, 35 👍). ⚠️ Isso é sério: derruba o
  desenho "um config dir por conta" *dentro do VSCode*, embora funcione no CLI.
- #72261 — `claudeCode.environmentVariables` sendo ignorada (regressão)
- #78020 — split-brain entre Keychain e `.credentials.json` no macOS revoga a família de tokens
- #76561 — escritas de credencial **substituem symlinks**; instâncias concorrentes se atropelam

### 6.3 Mecânica de extensão — os três recursos existem

- **Status bar:** trivial (`window.createStatusBarItem`). Começa oculto (chame `.show()`); prioridade
  maior = mais à esquerda.
- **Rodar CLI:** sem restrição (`child_process`, `vscode.tasks` ou `createTerminal`).
- **Observar arquivo fora do workspace: suportado desde o VSCode 1.64 (jan/2022).** Receita:
  `new RelativePattern(Uri.file(path.join(os.homedir(), '.claude')), '.credentials.json')` — não
  recursivo, imune a `files.watcherExclude`. Ressalvas: um glob em string **não** adiciona pastas ao
  watcher; watchers recursivos sofrem com exclusões; symlinks não são seguidos automaticamente (e o bug
  #76561 pode deixar o watcher surdo).
- **Ativação:** um item de status bar **não é um ponto de `contributes`**, então a extensão precisa
  declarar `onStartupFinished` explicitamente ou só ativa quando um comando roda.

### 6.4 A Anthropic está em silêncio sobre multi-conta nativo

Todas as issues relevantes estão **abertas, sem responsável, e sem um único comentário de alguém da
Anthropic** (verificado programaticamente — o único não-usuário que comenta é o bot de staleness):

| Issue | Estado | 👍 | Resposta oficial |
|---|---|---|---|
| #20131 Multi-Account Profile Support | aberta desde 2026-01-22 | **108** | nenhuma (41 comentários, todos da comunidade) |
| #24963 Support for multiple accounts / profiles | aberta desde 2026-02-11 | **62** | nenhuma |
| #30031 tipo `gh auth switch` | aberta desde 2026-03-02 | **57** | nenhuma |
| **#55621 Multi-account support na extensão VSCode** | aberta desde 2026-05-02 | **51** | nenhuma |
| #22872 troca pessoal/trabalho "abismal" | aberta | 21 | nenhuma |

**~280 👍 nas quatro principais, ao longo de sete meses, com zero engajamento oficial**; duplicatas são
fechadas por staleness em vez de triadas. O único contraponto é a issue #261 (de 2025), onde um
funcionário **respondeu recomendando `CLAUDE_CONFIG_DIR`** como solução. A Anthropic depois entregou
encanamento adjacente (`CLAUDE_SECURESTORAGE_CONFIG_DIR`) mas deixou sem documentar — o que se lê como
"tolerado, porém não suportado".

---

## 7. Recomendação revisada

### 7.1 A decisão

**Continua sendo o claude-swap**, e agora por um motivo mais forte do que "é o mais bem mantido": ele é
**acionado por humano**, que é justamente o lado seguro da linha traçada na seção 1.5. O teamclaude, por
ser um rotacionador autônomo, fica do lado elevado dessa linha — e ainda tem o defeito #137, que quebra
exatamente o caso de uso de um pequeno conjunto de contas pessoais.

Ordem de preferência:

1. **claude-swap** — troca manual + `auto` opcional, o mais mantido, superfície JSON pronta.
2. **caam** — se preferir Go/binário único e pin por sessão de verdade (`shallow-profile`); mais limpo em
   ToS, porém bus factor 1 e sem PRs externos.
3. **claude-code-profiles** — se quiser o mínimo absoluto: shell sobre `CLAUDE_CONFIG_DIR`, com troca
   automática por diretório. Zero superfície de risco.
4. **teamclaude** — só se você realmente precisar de **contas simultâneas** via proxy, aceitar o
   defeito #137 e ligar `distributeSessions`.
5. ~~ccflare~~ — descartado (abandonado, 21 CVEs, sem autenticação, sem seleção de conta).

### 7.2 Como reduzir o risco, concretamente

- Use o binário `claude` oficial sempre; nunca um frontend terceiro falando `/v1/messages` com credencial
  OAuth.
- **Mantenha a telemetria ligada** (contraintuitivo, mas desligá-la te deixa mais anômalo).
- Prefira **acionar a troca** a deixar um daemon decidindo 24/7. Se quiser automação, faça-a **sugerir** e
  você confirma com um clique.
- Rode tudo em localhost; nada de VPS, nada de VPN.
- Rode `cswap list` regularmente para as contas ociosas não perderem o refresh token.
- **Jamais** rode dois gerenciadores de credencial simultaneamente.

### 7.3 O que testar antes de decidir a arquitetura

**O teste nº 1, que resolve a contradição documental:** com o VSCode aberto e uma conversa ativa, rodar
`cswap switch` por fora e verificar se a próxima mensagem sai pela nova conta **sem recarregar a janela**.
A issue #47 do claude-swap afirma que sim no Linux (detecção de mtime); a issue #17 do mesmo repositório e
os READMEs das extensões do Marketplace dizem que é preciso recarregar. **Uma dessas afirmações está
desatualizada, e qual delas define todo o desenho da extensão.**

**Teste nº 2, se o teamclaude entrar em jogo:** o curl que o mantenedor propôs na #137 — com a conta A
throttled, mandar uma requisição fixada na conta B via `/tc-acct/<B>/`. Resposta 200 significa que o
limite é por conta e o failover vale a pena; 429 significa que é por IP e trocar de conta não ajuda. É a
contribuição de maior valor que alguém poderia dar àquele projeto agora.

**Teste nº 3:** confirmar se o bug #30538 (extensão VSCode ignorando `CLAUDE_CONFIG_DIR`) ainda acontece
na sua versão — porque ele derruba a abordagem de isolamento por config dir dentro do editor.

### 7.4 Se ainda quiser construir algo

O nicho que sobra, considerando as extensões já existentes, é a combinação que nenhuma delas tem:
**uso ao vivo por conta na status bar + troca por clique + sugestão automática (não rotação automática)**,
lendo o `cache/usage.json` do claude-swap (que não custa cota de API) e chamando `cswap switch --json`
para agir. Trate a extensão como **controladora** do claude-swap e do `claude` oficial — nunca como
cliente que fala com a API usando credencial OAuth.

---

## 8. Fontes principais

**Repositórios analisados via `gh`:** [realiti4/claude-swap](https://github.com/realiti4/claude-swap) ·
[KarpelesLab/teamclaude](https://github.com/KarpelesLab/teamclaude) ·
[snipeship/ccflare](https://github.com/snipeship/ccflare) ·
[tombii/better-ccflare](https://github.com/tombii/better-ccflare) ·
[Wei-Shaw/claude-relay-service](https://github.com/Wei-Shaw/claude-relay-service) ·
[kaitranntt/ccs](https://github.com/kaitranntt/ccs) ·
[Dicklesworthstone/coding_agent_account_manager](https://github.com/Dicklesworthstone/coding_agent_account_manager) ·
[quinnjr/claude-code-profiles](https://github.com/quinnjr/claude-code-profiles) ·
[VictorMinemu/CC-Router](https://github.com/VictorMinemu/CC-Router) ·
[codeking-ai/cligate](https://github.com/codeking-ai/cligate)

**Termos e políticas:** [Consumer Terms](https://www.anthropic.com/legal/consumer-terms) ·
[Usage Policy](https://www.anthropic.com/legal/aup) ·
[Claude Code Legal & Compliance](https://code.claude.com/docs/en/legal-and-compliance)

**Documentação Claude Code:** [env-vars](https://code.claude.com/docs/en/env-vars) ·
[settings](https://code.claude.com/docs/en/settings) ·
[authentication](https://code.claude.com/docs/en/authentication) ·
[secure-deployment](https://code.claude.com/docs/en/agent-sdk/secure-deployment) ·
[llm-gateway](https://code.claude.com/docs/en/llm-gateway) ·
[vs-code](https://code.claude.com/docs/en/vs-code)

**Enforcement:** [@AnthropicAI 2025-07-28](https://x.com/AnthropicAI/status/1949898513019466140) ·
[TechCrunch](https://techcrunch.com/2025/07/28/anthropic-unveils-new-rate-limits-to-curb-claude-code-power-users/) ·
[The Register 2026-02-20](https://www.theregister.com/software/2026/02/20/anthropic-clarifies-ban-on-third-party-tool-access-to-claude/5014546)

**Issues oficiais de multi-conta:** [#20131](https://github.com/anthropics/claude-code/issues/20131) ·
[#24963](https://github.com/anthropics/claude-code/issues/24963) ·
[#30031](https://github.com/anthropics/claude-code/issues/30031) ·
[#55621](https://github.com/anthropics/claude-code/issues/55621) ·
[#30538](https://github.com/anthropics/claude-code/issues/30538) ·
[#261](https://github.com/anthropics/claude-code/issues/261)
