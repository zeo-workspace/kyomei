# Documentação do kyōmei

Dois diretórios, com papéis diferentes — e a diferença importa.

| | O que é | Quando ler |
|---|---|---|
| [**`overview/`**](overview/README.md) | **Direção.** O que vamos construir, com quais regras, em que ordem | antes de escrever código, e enquanto escreve |
| [**`briefing/`**](briefing/README.md) | **Investigação.** As 15 sondagens que produziram essas decisões, com a evidência bruta | quando precisar saber *por que* uma decisão é o que é, ou contestá-la |

Fora dos dois, na raiz de `docs/`: [`TEAM-COORDINATOR-PROPOSAL.md`](TEAM-COORDINATOR-PROPOSAL.md) —
coordenador de equipe por túnel (2026-12-02, aceito e implementado), que substitui a §5 da arquitetura.

## A regra entre os dois

**O briefing é o fato; o overview é a interpretação.** Quando divergirem, o briefing está certo e o
overview tem um erro a corrigir. Toda afirmação medida no overview aponta para o relatório que a
sustenta.

## Por onde começar

**Chegou agora e vai construir?**
[`overview/README.md`](overview/README.md) → [`overview/05-invariantes.md`](overview/05-invariantes.md)
→ [`overview/07-roteiro.md`](overview/07-roteiro.md).

**Quer entender de onde isso veio?**
[`briefing/README.md`](briefing/README.md) → o relatório
[06](briefing/06-handoff-e-brief-do-projeto.md) (as decisões e os 10 anti-padrões) →
[15](briefing/15-as-tres-portas-medidas.md) (as três portas de autenticação, medidas).

**Vai mexer em credencial?**
[`overview/05-invariantes.md`](overview/05-invariantes.md), inteiro, antes da primeira linha.

## O que também vive no briefing

| Caminho | Conteúdo |
|---|---|
| [`briefing/scripts/`](briefing/scripts/) | O aparato das sondas — reaproveitável nos testes do projeto |
| [`briefing/research/`](briefing/research/) | Material bruto dos 13 projetos analisados. `research/upstream/` é obra de terceiros e não é versionado |
