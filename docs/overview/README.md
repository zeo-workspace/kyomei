# kyōmei — documentos de direção

> **O que é esta pasta.** O contrato do projeto: o que vamos construir, com quais regras, em que ordem.
> Escrita para ser lida **antes** de escrever código, e consultada **enquanto** se escreve.
>
> **O que ela não é.** Não é a investigação. As 15 sondagens que produziram estas decisões estão em
> [`../briefing/`](../briefing/README.md), e cada afirmação aqui aponta para a medição que a sustenta.
> Quando os dois divergirem, o briefing é o fato e este diretório é o erro — corrija aqui.

## Ordem de leitura

| # | Documento | Responde |
|---|---|---|
| 1 | [Produto](01-produto.md) | Que problema é esse, de quem, e o que explicitamente **não** vamos fazer |
| 2 | [Arquitetura](02-arquitetura.md) | Coordenador e cliente · por que chaveiro e não proxy · por que o coordenador é fixo, e como se faz o failover |
| 3 | [Tecnologia](03-tecnologia.md) | Go, dependências, o padrão de renovação, build, empacotamento, observabilidade |
| 4 | [Estrutura](04-estrutura.md) | Layout do repositório e fronteiras entre módulos |
| 5 | [**Invariantes**](05-invariantes.md) | **As regras que não se negociam.** Cada uma com o dano que ela evita e como testá-la |
| 6 | [Interfaces](06-interfaces.md) | Contrato de CLI, JSON, eventos, MCP, hooks e plugin |
| 7 | [Roteiro](07-roteiro.md) | As fases, o que cada uma entrega e o critério de pronto |
| 8 | [Glossário](08-glossario.md) | Crachá, chaveiro, época, slot — o vocabulário, fixado |
| 9 | [**ROADMAP**](ROADMAP.md) | **O plano executável**: tarefa a tarefa, com dependências, portões e o `DO NOT` de cada uma |

O **ROADMAP** é o único documento desta pasta **em inglês**, por decisão explícita: ele é lido enquanto
se implementa, ao lado de código e commits que são ingleses por convenção
([Estrutura §4](04-estrutura.md)). Ele não repete o *porquê* — aponta de volta para cá.

**Com pressa e vai codar?** [Invariantes](05-invariantes.md), [Roteiro §Fase 0](07-roteiro.md) e o
[ROADMAP §Stage 0](ROADMAP.md). São as três que impedem o erro caro.

## O projeto numa frase

**kyōmei** é um chaveiro de credenciais para o Claude Code: um coordenador guarda os *refresh tokens* de
várias assinaturas e entrega crachás de vida curta às máquinas da equipe, que nunca recebem o que
rotaciona — e por isso nunca se destroem mutuamente.

O nome é 共鳴, *ressonância*: várias fontes vibrando na mesma frequência. O identificador técnico é
`kyomei`, sem macron, porque *module path* de Go é ASCII.

## O estado das decisões

Tudo abaixo está fechado e medido. Reabrir exige contra-evidência, não preferência.

> **A maior delas foi reaberta e reescrita na revisão deste overview.** A eleição por lease caía num
> empate de época que mata conta em definitivo; a saída foi **voltar ao coordenador fixo** e trocar
> failover automático por **procedimento manual com backup ensaiado**. O raciocínio, com as três
> arquiteturas comparadas, está em [Arquitetura §4.1](02-arquitetura.md) — é o exemplo de como
> contra-evidência reabre uma decisão fechada.

| Decisão | Onde foi decidida | Onde foi medida |
|---|---|---|
| Chaveiro, não relay | [R7 §1.2](../briefing/07-catalogo-de-recursos-e-cronograma.md) | [R9](../briefing/09-experimento-da-credencial-sem-refresh-token.md), [R15 §4](../briefing/15-as-tres-portas-medidas.md) |
| Linguagem **Go** | [R10 §6](../briefing/10-decisao-de-linguagem.md) | — |
| Windows **nativo**, não WSL2 | sessão 4 | [R14 §6](../briefing/14-superficies-nativas-do-claude-code.md) |
| Superfícies: CLI → TUI → Web → Wails | sessão 4 | — |
| Malha **Tailscale** | sessão 4 | — ⚠️ não medido |
| **Coordenador fixo**, numa máquina designada | sessão 4, **revalidada** na revisão deste overview | — |
| ~~Eleição por lease~~ — **descartada**: o empate em N+1 mata a conta | sessão 5, revista na revisão | — |
| **Época + fencing**, agora a serviço do failover manual | revisão deste overview | — |
| **Backup do cofre com restauração ensaiada** | revisão deste overview | — |
| Crachá de assinatura como caminho principal | sessão 5 | [R15 §3.4](../briefing/15-as-tres-portas-medidas.md) |
| Escrever em `~/.claude/` no caminho padrão | sessão 4 | issue #30538 |
| Crachá tem **piso de vida útil** e é reemitido pelo kyōmei | revisão deste overview | [R11](../briefing/11-sessao-longa-e-a-margem-de-renovacao.md) |

## Convenção destes documentos

- **Afirmação medida** vem com link para o relatório e o número. Afirmação sem link é decisão de
  desenho, e pode ser discutida.
- **Suposição não verificada** é marcada `⚠️ não medido`. Nunca se apoie numa sem dizer que está.
- O que **não** vamos construir tem lugar próprio ([Produto §5](01-produto.md)) para não virar
  discussão a cada fase.
