# 5 · Invariantes

> **Como usar.** Cada regra tem o **dano que evita** e **como testá-la**. Não são boas práticas — são
> condições sob as quais o projeto não destrói a credencial de alguém. Quase todas nasceram de um
> estrago real, próprio ou levantado no campo.
>
> Quem for implementar: leia esta página inteira antes da primeira linha do `internal/credential`.

---

## I-1 · Nunca substituir `.credentials.json` por inteiro

O arquivo guarda `mcpOAuth` junto com a conta. Nesta máquina são **7 servidores MCP**. Substituir o
arquivo apaga todos.

**Faça:** merge por chave — troque `claudeAiOauth`, **preserve** `mcpOAuth` e tudo mais.

**Teste:** compare **lista de chaves** *e* **valores não vazios**, antes e depois.

```bash
jq -S '.mcpOAuth | keys' ~/.claude/.credentials.json
```

| Observação | Diagnóstico |
|---|---|
| mesmas chaves, valores diferentes | **saudável** — tokens MCP renovam sozinhos (TTL de 1 h nos servidores Cloudflare) |
| chave ausente | **dano** — foi o que o `logout` causou |
| chave presente, valor vazio | **dano parcial** — é o dano que a lista de chaves sozinha não pega |

> ⚠️ **Não compare `sha256sum` do bloco.** Dá falso positivo: foi observado ao vivo mudar de
> `786d3c8f…` para `664fc713…` sem nenhuma troca de conta, só pela renovação horária dos tokens MCP.
> ([R6 anti-padrão 1](../briefing/06-handoff-e-brief-do-projeto.md), [R9 §3](../briefing/09-experimento-da-credencial-sem-refresh-token.md))

---

## I-2 · Omitir `refreshToken`. Nunca escrever valor de fachada

É contraintuitivo, e por isso é o erro que se comete.

| O que o agente escreve | O que o Claude Code faz |
|---|---|
| campo **ausente** | envia a requisição normalmente. **Nunca tenta renovar** |
| **placeholder** inválido | tenta renovar, falha, e **apaga o crachá recém-entregue** |

Medido: no caso do placeholder, `accessToken` foi de 33 para 0 caracteres, `expiresAt` para 0, e o
arquivo caiu de 317 para 174 bytes — **com as seis chaves ainda presentes**. Zero requisições enviadas.

Um placeholder parece mais completo e mais seguro. É o que destrói a credencial.
([R9 §3](../briefing/09-experimento-da-credencial-sem-refresh-token.md))

**Corolário — medido no [R11](../briefing/11-sessao-longa-e-a-margem-de-renovacao.md):** não existe
margem de antecedência a respeitar porque **não existe timer**. Foram medidas 2 h 15 min de sessão viva
com o crachá vencendo no meio: zero eventos, credencial intacta, `mtime` nunca mudou. O Claude Code
renova em exatamente dois momentos — **ao abrir a sessão** e **ao fazer uma requisição** — e em nenhum
outro.

Daí saem duas consequências que mudam o desenho, não só a documentação:

1. **O cliente nunca renova sozinho.** Manter o crachá fresco é trabalho do kyōmei, não dele. Ver
   **I-18**.
2. **Crachá vencido, sem o campo, não destrói nada.** É enviado e recusado com 401 (R11 §4). O pior
   caso é uma requisição perdida — é isso que torna um atraso do agente tolerável.

---

## I-3 · Os três locks, na ordem do Claude Code

```
adquirir:  .oauth_refresh.lock  →  .claude.lock  →  .claude.json.lock
soltar:    ordem inversa
```

É a única defesa real contra corrida com uma sessão viva. Ordem diferente da do Claude Code produz
deadlock; sem lock, produz credencial corrompida.

**Teste:** 100 trocas em laço com uma sessão do Claude Code aberta durante todo o teste.

---

## I-4 · Reler a credencial viva antes de arquivar

Entre **ler** e **escrever**, a sessão viva pode ter rotacionado o refresh token. Como esses tokens são
de uso único, gravar um snapshot velho **invalida o novo**.

**Nunca use snapshot em memória para arquivar o perfil que sai.** Releia do disco, sob a trava.

---

## I-5 · A sequência atômica da troca

Ordem literal. O passo 7 é o que falta quando se pensa só em "fazer merge".

```
1. adquirir os locks, na ordem do I-3
2. RELER a credencial viva do disco                    ← I-4
3. arquivar o perfil que sai, a partir dessa leitura
4. merge por chave: substituir claudeAiOauth,
   PRESERVAR mcpOAuth                                  ← I-1
5. escrever em arquivo temporário no MESMO diretório
6. fsync
7. rename() sobre o original                           ← atômico
8. soltar os locks na ordem inversa
```

Sem o `rename()`, um processo morto no meio deixa **credencial truncada** em vez de simplesmente
falhar. O temporário precisa estar no mesmo diretório, ou o `rename` deixa de ser atômico.

---

## I-6 · Nunca chamar `claude auth logout`

Revoga a **família inteira** de tokens. Login novo depois **não** revoga — a assimetria é o que torna o
erro irreversível. Foi o incidente que originou metade das cautelas deste documento.

**Detecção em tempo real:** hook `SessionEnd` com matcher `logout`.

---

## I-7 · Nunca usar symlink para `.credentials.json`

Escritas de credencial **substituem o symlink** (issue #76561 do Claude Code). O link vira arquivo
comum e o arranjo que dependia dele quebra em silêncio.

No Windows, o mesmo vale com mais força para **junctions**: tratá-las como diretório comum **destrói o
alvo**. Aconteceu com o próprio Claude Code (2.1.218) e com o claude-swap (PR #159).

---

## I-8 · Arquivar só a identidade de `.claude.json`, não o arquivo

O arquivo tem histórico de projetos, MRU, estado de UI e preferências. Medido: o claude-swap guarda
**232 KB por conta**, dos quais só uma fração é identidade.

Dois danos: **trocar de conta troca junto o seu histórico de trabalho** — algo que ninguém pediu e que
só se percebe ao sentir falta de um projeto na lista. E quanto maior o arquivo, maior a janela em que
uma escrita concorrente da sessão viva se perde.

**Faça:** ler `.claude.json`, trocar **apenas** `oauthAccount`, regravar com o mesmo `rename()` atômico.

---

## I-9 · Segredo nunca sai em texto claro

Encontrados nesta máquina, em texto claro, dentro de `teamclaude.json` e `tc-affinity.json`: o par
access + refresh token OAuth **das duas contas**. Ferramentas de proxy gravam isso naturalmente, no
diretório de trabalho, sem aviso.

| Regra | |
|---|---|
| Redação **no logger**, não no ponto de chamada | um `log.Info` esquecido não pode vazar |
| Nada de segredo em `export`, `--json`, `--debug` ou mensagem de erro | um `export` colado num issue vaza a conta |
| Cópia para documentação vai redigida **preservando prefixo e comprimento** | `sk-ant-ort01…REDACTED…(108 chars)` ensina o formato sem expor o valor |
| Captura de terminal (PTY) **nunca** volta inteira ao chamador | grave em arquivo `0600` e extraia com um leitor. É como o token de um ano vazou para o transcript em 07/08 ([R15 §7.1](../briefing/15-as-tres-portas-medidas.md)) |

**Teste:** `gitleaks --no-git` no repositório inteiro, e no artefato de qualquer `export`.

---

## I-10 · Só a máquina designada renova, e todo estado carrega época

A única operação irreversível do sistema tem **uma** dona, e ela é a máquina designada — não quem
ganhou uma eleição ([Arquitetura §4](02-arquitetura.md)).

```
estado publicado com época < a maior já vista  →  REJEITADO pelo cliente
coordenador que vê época maior na malha        →  NÃO assume, sai com código 3
```

**Por que a época sobrevive mesmo sem eleição.** Ela existe para o **failover manual**: você promove a
máquina B, e a A volta do conserto com o serviço habilitado. Nesse instante existem dois coordenadores
— não porque o desenho os permita, mas porque um humano esqueceu um passo.

**Conheça o alcance de cada metade, porque elas não cobrem a mesma coisa:**

| | Protege | Não protege |
|---|---|---|
| **Fencing** (cliente rejeita) | os clientes param de aceitar o zumbi | a chamada do zumbi à Anthropic — ela não passa por cliente nenhum |
| **Guarda de arranque** (pergunta à malha) | o caso comum: A volta e enxerga B | o zumbi **isolado** da malha, que não tem a quem perguntar |

**Logo o invariante inclui um passo humano:** o failover **desabilita** o coordenador antigo antes de
promover o novo. Época e fencing são a rede de segurança de quem esquecer — não o mecanismo principal.
Documentar o contrário seria mais bonito e menos verdadeiro.

**Teste:** subir dois coordenadores de propósito, com épocas diferentes; o cliente aceita só o maior, e
o menor recusa-se a renovar e sai com código 3.

---

## I-11 · Compare-and-swap antes de renovar

```
snapshot ANTES de travar  →  travar  →  se mudou, PULAR a chamada upstream
```

`singleflight` sozinho **não resolve**: ele colapsa só o que se sobrepõe no tempo, e os 401 obsoletos
chegam escalonados. **N 401 obsoletos → N rotações**, e cada rotação queima o token do anterior.
Detalhe em [Tecnologia §3](03-tecnologia.md).

E a persistência do resultado vai numa **fila serializada própria** — coalescer a renovação não basta.

---

## I-12 · Persistir o token rotacionado, sempre

Renovar rotaciona. Se o cofre não for reescrito ao fim da renovação, ele passa a guardar um token
**já morto**, e a conta cai no próximo uso.

Vale igual para a renovação de contas ociosas, que é justamente onde se esquece.

---

## I-13 · Healthcheck nunca devolve 5xx por pool vazio

Erro do better-ccflare: 503 com 0 contas gera **laço de reinício** no supervisor. O serviço está
saudável; o pool é que está vazio. São coisas diferentes.

**Faça:** 200 com estado degradado no corpo.

---

## I-14 · Sem afinidade de sessão, não rotacione por requisição

Round-robin puro custou **+71 % de latência** na medição, porque destrói o cache de prompt. Com
afinidade, o mesmo proxy custou +16 %.

Só se aplica se algum dia houver caminho de requisição. No chaveiro, a regra vira: **não troque de
conta no meio de uma sessão sem motivo**.

---

## I-15 · Respeitar o orçamento de polling

`/api/oauth/usage` é estrangulado. Medido em 07/08: **429 após ~12 leituras em poucos minutos**.

**Faça:** ~28–30 requisições por hora por token, com AIMD e jitter. Backoff ao receber 429, e nunca
poll síncrono no caminho de uma ação do usuário.

---

## I-16 · Verificação de assinatura falha fechada

Assinatura ausente ou inválida **recusa**. O lembrete é a issue #59 do caam: a verificação existia e
falhava aberta, o que é o mesmo que não existir.

---

## I-17 · Auditoria propaga metadado, nunca conteúdo

Pode trafegar: `pid`, início de sessão, versão do cliente, **hash** do `cwd`, percentual de quota.

Não pode: caminho real, nome de projeto, prompt, resposta.

O antimodelo é o ccflare, com histórico completo de prompts em SQLite **sem autenticação**. Preservar
esta regra é a razão nº 1 de ter escolhido o chaveiro em vez do relay.

---

## I-18 · Crachá tem piso de vida útil, e alguém o mantém fresco

Decorre do I-2: como o cliente **não tem timer** e **não renova sozinho**, o crachá só continua bom
enquanto o kyōmei o mantiver bom.

| Regra | Valor | Origem |
|---|---|---|
| Nunca **emitir** crachá com menos vida que o piso | **30 min** | decisão de desenho — 6× a margem medida, com folga para relógio dessincronizado |
| Reemitir proativamente quando restar menos que o limiar | **60 min** | decisão de desenho |
| Margem em que o próprio cliente decidiria renovar | 5 min (entre 5 e 6, medido) | [R11 §3](../briefing/11-sessao-longa-e-a-margem-de-renovacao.md) |

O access token vale 5–8 h, então a folga é enorme e o piso não custa nada. Mas um crachá entregue
já quase morto é ativamente perigoso: cai dentro da margem em que o cliente tenta renovar, e é aí que
mora o dano do I-2.

**A reemissão é uma escrita como qualquer outra.** Ela acontece com sessão viva, a cada 5–8 h, por
máquina — logo passa pela sequência inteira do **I-5**, com os locks do **I-3**. Não é um caso especial
mais barato.

**Custo de errar, e é visível ao usuário:** se o crachá vencer antes da reemissão, a requisição sai e
é recusada com 401. Como o `StopFailure` só age na mensagem **seguinte**
([Arquitetura §7](02-arquitetura.md)), o usuário perde **um turno**. Não há perda de credencial, mas
há atrito — é o que o limiar de 60 min existe para evitar.

**Teste:** sessão aberta atravessando o vencimento de um crachá; verificar que a reemissão ocorreu
antes, que `mcpOAuth` sobreviveu (I-1) e que nenhuma requisição levou 401.

---

## I-19 · O cofre tem backup cifrado, e a restauração é ensaiada

Nasceu de uma escolha, não de um estrago: ao adotar o **coordenador fixo**
([Arquitetura §4.1](02-arquitetura.md)), o failover deixou de ser automático. O que o substitui é este
invariante — e um failover cujo backup nunca foi restaurado **não é um plano, é uma esperança**.

O dano que evita é o pior do projeto inteiro: **perder o cofre é perder as N assinaturas**. Sem os
refresh tokens não há renovação, não há crachá, e a recuperação é refazer login por navegador em cada
conta — exatamente o oposto do item nº 1 de valor do produto ([Produto §4](01-produto.md)).

| Regra | Motivo |
|---|---|
| Backup **cifrado em repouso**, com chave que não vive na máquina designada | disco roubado não é comprometimento total |
| **Fora** da máquina designada | backup no mesmo disco não é backup |
| **Não trafega pela malha** — vai fora de banda | preserva a linha "refresh token nunca trafega" ([Arquitetura §5](02-arquitetura.md)) |
| Automático e datado, com retenção | um backup manual é um backup que não aconteceu |
| **Restauração ensaiada**, com data do último ensaio à vista | é o único passo que prova os outros quatro |

**Janela que ele precisa atender:** 8 h — a vida do crachá já entregue. Restaurar mais devagar que
isso significa a equipe parada ([Arquitetura §4.3](02-arquitetura.md)).

**Teste:** restaurar o backup numa máquina limpa, subir o `kyomeid` lá, e confirmar que ela emite
crachá válido. Ensaio registrado, com data — e a data aparece no `kyomei doctor`.

⚠️ **Sem restauração ensaiada, a Fase 3 não está pronta.** É o passo que o desenho anterior, com
failover automático, dispensava; ao trocar automação por procedimento, ele passou a ser obrigatório.

---

## Checklist da fase 0

O critério de pronto, em uma linha executável:

> **100 trocas em laço, com uma sessão do Claude Code aberta durante o teste, e ao final:
> as chaves de `mcpOAuth` idênticas, nenhum valor vazio, nenhum servidor desaparecido, e nenhuma
> entrada sem `refreshToken`.**

Cobre I-1, I-3, I-4, I-5 e I-8 de uma vez. É o primeiro teste a existir — **antes** do código que ele
testa.

---

## Onde cada invariante é provado

Um invariante sem fase que o verifique é uma boa intenção. Esta tabela é o contrato com o
[Roteiro](07-roteiro.md): **toda linha aqui tem entrega correspondente lá.**

| | Invariante | Fase | O que o prova |
|---|---|---|---|
| I-1 | não substituir o arquivo por inteiro | [0](07-roteiro.md#fase-0) | 100 trocas: chaves **e** valores não vazios |
| I-2 | omitir `refreshToken`, nunca placeholder | [3](07-roteiro.md#fase-3) | crachá emitido sem o campo; nenhuma credencial apagada |
| I-3 | os três locks, na ordem | [0](07-roteiro.md#fase-0) | 100 trocas com sessão viva, sem deadlock |
| I-4 | reler a credencial viva antes de arquivar | [0](07-roteiro.md#fase-0) | idem |
| I-5 | sequência atômica da troca | [0](07-roteiro.md#fase-0) | morte do processo no meio não deixa arquivo truncado |
| I-6 | nunca chamar `logout` | [1](07-roteiro.md#fase-1) | `kyomei-hook` dispara alarme em `SessionEnd`/`logout` |
| I-7 | nunca symlink/junction | [0](07-roteiro.md#fase-0) | escrita **recusa** quando o alvo não é arquivo comum |
| I-8 | arquivar só `oauthAccount` | [0](07-roteiro.md#fase-0) | histórico de projetos intacto após a troca |
| I-9 | segredo nunca em texto claro | [0](07-roteiro.md#fase-0) e [3](07-roteiro.md#fase-3) | `gitleaks --no-git` no repo e no artefato de `export` |
| I-10 | só a máquina designada renova; estado carrega época | [3](07-roteiro.md#fase-3) | dois coordenadores de propósito: cliente aceita só a época maior |
| I-11 | compare-and-swap antes de renovar | [1](07-roteiro.md#fase-1) | 20 concorrentes → 1 rotação |
| I-12 | persistir o token rotacionado | [1](07-roteiro.md#fase-1) | conta parada 7 dias continua viva |
| I-13 | healthcheck nunca 5xx por pool vazio | [4](07-roteiro.md#fase-4) | daemon com 0 contas responde 200 degradado |
| I-14 | sem afinidade, não rotacionar por requisição | [6](07-roteiro.md#fase-6) | **condicional** — só existe se houver caminho de requisição |
| I-15 | respeitar o orçamento de polling | [2](07-roteiro.md#fase-2) | 1 h de polling sem 429 |
| I-16 | verificação de assinatura falha fechada | [3](07-roteiro.md#fase-3) | binário com assinatura ausente/adulterada é **recusado** |
| I-17 | auditoria propaga metadado, nunca conteúdo | [3](07-roteiro.md#fase-3) | inspeção do tráfego da malha: nenhum `cwd` real |
| I-18 | piso de vida útil do crachá | [3](07-roteiro.md#fase-3) | sessão atravessa o vencimento sem 401 |
| I-19 | cofre com backup cifrado e restauração ensaiada | [3](07-roteiro.md#fase-3) | restaurar em máquina limpa e emitir crachá válido |
