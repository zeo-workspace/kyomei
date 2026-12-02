# 2 · Arquitetura

## 1. Chaveiro, não porteiro

Duas formas de resolver o problema do [Produto §1](01-produto.md). A escolha está fechada.

| | **Chaveiro** (escolhido) | Porteiro / relay |
|---|---|---|
| Onde mora a credencial | coordenador guarda o refresh; cliente recebe o access | só no servidor |
| Por onde passa o tráfego | **direto para a Anthropic** | pelo servidor |
| Latência | **zero** | +1,5 % a +71 %, medido |
| Busca de ferramentas MCP | preservada | preservável, se encaminhar `tool_reference` byte a byte |
| **Remote Control** | preservado | **perdido, sem volta** (v2.1.198+) |
| Se o serviço cair | todos seguem até o crachá expirar | ninguém trabalha |
| Já existe pronto | não | sim (CRS) |

O porteiro continua sendo o plano B. O que o tirou da mesa foi o [R9](../briefing/09-experimento-da-credencial-sem-refresh-token.md):
o cliente aceita crachá sem refresh token, então não há motivo para interpor um servidor no caminho da
requisição.

> **O que inverteria a decisão:** se vazão e cofre permanente em memória virassem o gargalo. Aí Rust
> voltaria à mesa junto ([R10 §6](../briefing/10-decisao-de-linguagem.md)).

## 2. Os dois papéis

```
┌─ COORDENADOR · uma máquina designada ────────┐
│  detém   refresh tokens das N assinaturas    │
│  faz     renovação (dono único, por desenho) │
│          leitura de quota  (user:profile)    │
│          escolha de conta                    │
│          registro de quem está usando o quê  │
│  entrega crachá de 5–8 h, refreshToken       │
│          OMITIDO, para quem provar ser da    │
│          equipe                              │
│  guarda  backup cifrado do cofre, fora dela  │
└──────────────────────────────────────────────┘
                    │ malha Tailscale
    ┌───────────────┼───────────────┐
┌───┴────┐     ┌────┴───┐      ┌────┴───┐
│cliente │     │cliente │      │cliente │
│  Ana   │     │ Bruno  │      │ Carla  │
└────────┘     └────────┘      └────────┘
```

**O coordenador é uma máquina designada, não um papel móvel.** Uma máquina sempre-ligada da equipe roda
o `kyomeid` com o cofre; as demais rodam o mesmo binário em modo cliente. Trocar de coordenador é um
**procedimento manual** (§4.3), não uma eleição.

**O cofre não sai da máquina designada.** Só o backup cifrado sai — e ele existe para o dia em que a
máquina não voltar. Isso preserva literalmente a linha "refresh token nunca trafega" da §5.

> **Isto reverte a decisão da sessão 5**, que previa eleição por lease. O motivo está por extenso na
> §4.1, e em uma frase: sem um ponto de serialização compartilhado, dois nós que veem o lease vencido
> ao mesmo tempo assumem **ambos** com época N+1 — o fencing só rejeita época *menor* — e os dois
> renovam o mesmo refresh token de uso único.

## 3. Os dois tokens que nunca se confundem

Erro fácil e caro: usar o mesmo objeto para as duas coisas.

| | **Convite** | **Crachá** |
|---|---|---|
| O que prova | que você é da equipe | que você pode falar com a Anthropic |
| Quem emite | o coordenador, uma vez por pessoa | o coordenador, sob demanda |
| Vida | longa, até ser revogado | 5–8 h |
| Revogável | ✅ **individualmente** | expira sozinho |
| Onde vive | config do cliente | `~/.claude/.credentials.json` ou variável de ambiente |

Se o convite **for** o crachá, tirar alguém da equipe derruba todo mundo. É exatamente o que acontece
quando se distribui `setup-token` (§6).

## 4. O coordenador designado — época, fencing e failover manual

### 4.1 Por que designado, e não eleito

O perigo de dois coordenadores simultâneos (*split-brain*) não é lentidão: é que **os dois renovam o
mesmo refresh token de uso único e matam a conta permanentemente**. Consenso mal resolvido aqui é dano
irreversível — e é isso que derruba a eleição.

**A eleição por lease foi desenhada e descartada.** Ela quebra numa pergunta simples: *onde o lease
mora?* Se A e B veem o lease vencido ao mesmo tempo, os dois assumem com **a mesma** época N+1.
O fencing rejeita época *menor*, não *igual* — então aceita os dois. Para que "assumir" seja uma
operação decidível é preciso um **compare-and-set linearizável** (`SET epoch=N+1 IF epoch==N`), e isso
exige um store compartilhado que o desenho não tinha.

⚠️ **A mitigação intuitiva não funciona**, e vale registrar para não ser reproposta: *"blindar com o
CAS do [I-11](05-invariantes.md)"* falha porque aquele CAS é **por processo, contra o cofre local**.
Dois coordenadores têm dois cofres; cada um vê o próprio snapshot inalterado e renova.

As três arquiteturas comparadas:

| | **Fixo** *(escolhido)* | Raft embutido | Store designado + eleição |
|---|---|---|---|
| Empate de época | não existe eleição | impossível por construção | o CAS arbitra |
| Onde mora o cofre | **só na máquina designada** | replicado em todos os nós | no store |
| Refresh token trafega? | **nunca** | sim, para todos | sim, até o coordenador da vez |
| Disponibilidade da renovação | a máquina designada de pé | **quórum** — 2 de 3 nós | o store de pé |
| Failover | manual, a partir de backup | automático | automático |
| Custo na Fase 3 | ~2 sem | maior, e é onde Go perde para Rust | ~igual ao Raft, com a fragilidade do fixo |

O que decidiu: o Raft compra failover automático pagando com **quórum** — dois laptops fechados e
ninguém renova — e obriga o refresh token a existir em toda máquina, contra a §5. O store designado
tem a mesma fragilidade do fixo e ainda mantém eleição, época e fencing para testar. **O fixo remove o
modo de falha mais caro do projeto em vez de administrá-lo.**

O que se perde é failover automático. O custo é limitado e conhecido: quem já tem crachá segue
trabalhando por até 8 h (§8), e o procedimento manual da §4.3 cabe nesse prazo.

> **O que inverteria a decisão:** a equipe passar a depender de renovação 24/7 sem ninguém disponível
> para executar o failover — ou seja, crescer a ponto de o procedimento manual não caber na janela de
> 8 h. Aí o Raft volta à mesa, com o custo de quórum assumido.

**Efeito no catálogo:** **F-1** (renovação com dono único) passa a ser satisfeito *por construção* —
existe uma máquina, logo existe um dono. **F-2** (lock distribuído) **deixa de ser necessário**: não há
o que travar entre nós quando só um nó escreve.

### 4.2 O mecanismo — época e fencing sobrevivem

Sem eleição, ainda sobra um cenário de dois coordenadores: **o failover manual**. Você promove a
máquina B, e a máquina A volta do conserto com o serviço ainda habilitado.

```
1. Ao arrancar, o coordenador LÊ a época do cofre e a INCREMENTA.
2. Todo estado que ele publica carrega a época vigente.
3. FENCING: cliente REJEITA estado ou crachá com época menor que a maior que já viu.
4. GUARDA DE ARRANQUE: antes de renovar qualquer coisa, o coordenador pergunta à malha.
   Vendo época maior que a sua, ele NÃO assume — registra e sai com código 3.
```

**Os passos 3 e 4 têm alcances diferentes, e a diferença importa.** O fencing do passo 3 protege os
*clientes*: eles param de aceitar um zumbi. Ele **não** impede o zumbi de chamar a Anthropic e queimar
um refresh token, porque essa chamada não passa por cliente nenhum. Quem cobre isso é o passo 4 — e o
passo 4 é *best-effort*: um zumbi isolado da malha não pergunta a ninguém.

> **Portanto o passo 0 é procedimental, e é o que de fato carrega a garantia:** o failover da §4.3
> **desabilita** o coordenador antigo antes de promover o novo. Época e fencing são a rede de
> segurança para quando esse passo for esquecido — não substitutos dele. Está escrito assim porque
> fingir o contrário é como se perde uma conta.

### 4.3 O failover manual

Procedimento, não recurso. Precisa estar escrito e **ter sido ensaiado** antes de fazer falta.

```
1. DESABILITAR o coordenador antigo   (systemctl --user disable --now kyomeid)
   Inacessível? Tire-o da ACL do Tailscale — é o que impede o zumbi de voltar sozinho
2. Restaurar o backup cifrado do cofre na máquina nova
3. Subir o kyomeid lá             → a época incrementa sozinha (§4.2, passo 1)
4. Apontar os clientes para o novo endereço
5. Conferir: `kyomei list` em cada cliente mostra a época nova
```

**Janela aceitável: 8 h**, que é a vida do crachá já entregue. Dentro dela ninguém para de trabalhar.

**Backup do cofre**, que é o que torna o passo 2 possível: cifrado, fora da máquina designada, e com
**restauração testada** — backup nunca verificado é backup que não existe. É o [I-19](05-invariantes.md).

### 4.4 Regras de operação do coordenador

| Regra | Motivo |
|---|---|
| Só a máquina designada renova refresh token | é a única operação irreversível |
| Antes de renovar: relê o token do cofre, compara com o snapshot, e **pula se já mudou** | compare-and-swap: um retardatário não força uma segunda rotação ([R13 §4](../briefing/13-achados-da-comunidade.md)) |
| Persistência do resultado numa **fila serializada própria** | coalescer a renovação não basta; a escrita precisa da própria ordem (teamclaude PR #96) |
| A época entra no estado **desde o primeiro commit** | o failover manual precisa dela desde o dia 1, e acrescentá-la depois é refatoração |

> ⚠️ **`singleflight` não resolve isto.** Ele colapsa apenas chamadas que se sobrepõem no tempo. Os 401
> obsoletos chegam escalonados, depois de o líder ter limpado a promessa — e cada retardatário força
> a própria renovação. **N 401 obsoletos → N rotações.** O padrão correto exige o CAS sob a trava.
> Detalhe em [Tecnologia §3](03-tecnologia.md).
>
> Com o coordenador fixo esse CAS passa a ser **suficiente**, e não só necessário: há um cofre só, logo
> o snapshot que ele compara é o estado real da conta. Era exatamente isso que faltava no desenho com
> eleição.

## 5. A malha

> **Substituída em 2026-12-02** pela [proposta de coordenador por túnel](../TEAM-COORDINATOR-PROPOSAL.md),
> aceita e implementada: membros que são outras pessoas, transporte agnóstico publicado primeiro por
> Cloudflare Tunnel + Access, requisições assinadas por membro e o crachá cifrado para a chave de
> cada membro (HPKE), para que o transporte nunca carregue um token utilizável. O texto abaixo é o
> registro da decisão anterior; a tabela do que trafega continua valendo.

**Tailscale, não Headscale.** Headscale exige um servidor com IP público — não elimina a nuvem, apenas
troca quem a opera. O Tailscale dá identidade por nó, NAT traversal e ACL sem servidor nosso.

> ⚠️ **não medido.** Nenhuma sondagem do briefing tocou na malha: nem NAT traversal entre as máquinas
> reais da equipe, nem latência. É decisão de desenho, não resultado. O primeiro experimento da
> [Fase 3](07-roteiro.md) deveria ser esse.

Com o coordenador fixo, a malha ficou mais simples do que seria: ela transporta crachás e metadados
**de um endereço conhecido**, sem precisar descobrir quem manda.

**O que trafega na malha:**

| Trafega | Nunca trafega |
|---|---|
| crachás (access token, vida curta) | **refresh tokens** — nem cifrados, nem no failover |
| metadados de sessão: `pid`, início, versão do cliente, **hash** do `cwd` | caminho real, nome de projeto |
| percentual de quota por conta | conteúdo de prompt ou resposta |
| época vigente do coordenador | — |

A primeira linha da direita ficou **literal** ao escolher o coordenador fixo: o cofre não se replica, e
o backup cifrado sai por outro caminho, fora de banda ([I-19](05-invariantes.md)) — não pela malha.

A regra "auditoria propaga metadado, nunca conteúdo" preserva a razão nº 1 de ter escolhido o chaveiro.
O antimodelo é o ccflare, com histórico completo de prompts em SQLite sem autenticação.

## 6. Três modos de entrega do crachá

Medidos no [R15 §2](../briefing/15-as-tres-portas-medidas.md). O cliente escolhe pelo que a superfície
permite.

| Modo | Como | Serve | Custo |
|---|---|---|---|
| **Arquivo** *(principal)* | escreve `~/.claude/.credentials.json`, `refreshToken` omitido | **editor** — é o único que permite trocar de conta em sessão viva | exige lock, merge e escrita atômica: toda a [Fase 0](07-roteiro.md) |
| **Ambiente** | `ANTHROPIC_AUTH_TOKEN=<crachá>` | CLI, headless, CI | não escreve arquivo nenhum. Mas o ambiente do extension host é fixado no arranque do editor — não serve para troca ao vivo |
| **`setup-token`** *(escotilha)* | token de 1 ano em `CLAUDE_CODE_OAUTH_TOKEN` | máquina fora da malha, CI, contingência | **F-4 morre**: não há UI de revogação. Ver abaixo |

**Entregar não é uma vez só.** O crachá vale 5–8 h e o cliente **não tem timer**: ele não renova nada
sozinho, nem percebe o vencimento ([R11](../briefing/11-sessao-longa-e-a-margem-de-renovacao.md)).
Manter o crachá vivo é trabalho recorrente do kyōmei — a cada 5–8 h, por máquina, e no modo *arquivo*
isso significa a sequência atômica inteira do [I-5](05-invariantes.md) com sessão viva. Regras de piso
e limiar no **I-18**.

### 6.1 Por que `apiKeyHelper` não está na lista

Ele manda a saída em **`X-Api-Key` e `Authorization: Bearer`**. A presença do `X-Api-Key` faz o servidor
julgar o valor como chave de API, e um `sk-ant-oat01-…` não é uma chave de API válida — resposta
`Invalid API key`. As portas que mandam só `Bearer` aceitam **o mesmo token, sem alteração**.
Medido em [R15 §2.2](../briefing/15-as-tres-portas-medidas.md).

### 6.2 Por que `setup-token` é escotilha e não fundação

Ele dissolve o problema que F-1 e F-2 endereçavam — um token que não rotaciona não tem o que ser
queimado, então não precisa de dono único nem de trava. Mas:

> Vale **um ano** e **não existe UI de revogação por concessão**. A única ação é *"Log out of all
> devices"*, que derruba todo mundo. **Quem sai da equipe leva o acesso junto.**

E o escopo é `user:inference` apenas: o portador **não consegue ler quota** (`/api/oauth/usage` → 403,
falta `user:profile`). Isso é bom como separação de privilégio, e ruim como caminho único.

## 7. Sensores — o que já é nativo

Não construir o que a plataforma dá ([R14](../briefing/14-superficies-nativas-do-claude-code.md)).

| Precisamos saber | Sensor nativo |
|---|---|
| A requisição bateu em rate limit / sobrecarga / erro de auth | hook **`StopFailure`**, matchers `rate_limit`, `overloaded`, `authentication_failed`, `oauth_org_not_allowed`, `billing_error` |
| Alguém rodou `logout` (o anti-padrão nº 1) | hook `SessionEnd`, matcher `logout` |
| Outro gerenciador mexeu na config | hook `ConfigChange` |
| Quem está usando o quê, agora | ler `~/.claude/sessions/{pid}.json` |
| Qual versão de cliente cada máquina roda | o campo `version` do mesmo arquivo |
| Uniformizar a versão entre máquinas | `managed-settings.json` com `requiredMinimumVersion` / `requiredMaximumVersion` — **sem código** |

⚠️ **Limite do `StopFailure`:** *"output and exit code are ignored"*. Ele não bloqueia nem decide — só
provoca efeito colateral. A requisição **já falhou** quando o hook roda, então a troca que ele dispara
vale para a **próxima** mensagem. Aceitável, porque a troca pega em sessão viva.

## 8. Modos de falha

| Falha | O que acontece | O que o desenho garante |
|---|---|---|
| Coordenador cai e volta rápido | clientes seguem com o crachá em mãos | nada a fazer: a janela útil é de **8 h** e a maioria das quedas cabe nela |
| Coordenador cai e **não volta** | failover manual (§4.3) dentro das 8 h | backup cifrado e restauração ensaiada ([I-19](05-invariantes.md)). ⚠️ **É trabalho humano** — o preço assumido ao escolher o coordenador fixo |
| Coordenador antigo volta como zumbi, depois do failover | tenta publicar estado com época velha | **rejeitado pelo fencing** nos clientes, e barrado pela guarda de arranque antes de renovar (§4.2) |
| Zumbi isolado da malha, com o serviço habilitado | não vê ninguém, se acha coordenador | ⚠️ **sem defesa técnica** — cobre-se pelo passo 1 do failover: desabilitar, ou tirar da ACL |
| Dois coordenadores simultâneos | — | **não ocorre por desenho**: só uma máquina roda em modo coordenador |
| Malha cai para um cliente | ele fica sem crachá novo | escotilha `setup-token`, se autorizada |
| Crachá vence antes da reemissão | a requisição sai e leva **401**; o usuário perde um turno | credencial **intacta** — o campo ausente garante que nada seja apagado (I-2). Limiar de reemissão no I-18 |
| Duas renovações concorrentes | — | CAS sob a trava: a segunda vê o token novo e pula. Com cofre único o CAS é **suficiente**, não só necessário (§4.4) |
| Pool vazio | healthcheck responde **200 com estado degradado** | ⚠️ **nunca 5xx** — 503 com 0 contas gera laço de reinício no supervisor |
| Conta com `invalid_grant` | quarentena explícita, fora da rotação | falha visível, não silenciosa |
| Ban detectado | auto-pause da conta | matchers do `StopFailure`, com a ressalva de que **403 é indeterminado, só 401 é conclusivo** |
