# research/ — material bruto da sessão de 2026-08-04

Resgatado do scratchpad efêmero (`c4edfc9e-…`, 1,7 GB) antes de ele expirar.
Guardado aqui só o que **não é reproduzível barato**; clones e builds foram descartados
porque um `git clone` os traz de volta.

As conclusões destiladas deste material estão em [`../`](../) — comece por lá.
Este diretório é a evidência de origem, não a leitura.

## Estrutura

| Diretório | O que é | Versionar? |
|---|---|---|
| `upstream/` | READMEs, docs e trechos de fonte dos projetos analisados, mais issues/comentários coletados do GitHub | **Não** — obra de terceiros, licenças variadas (AGPL-3.0 no CliGate, entre outras). Já está no `.gitignore`. |
| `evidence/` | Saída dos testes feitos nesta máquina + a matriz visual | Sim |
| `configs-redacted/` | Configs dos proxies testados, com segredos removidos | Sim |

## Sobre `configs-redacted/`

`teamclaude.json` e `tc-affinity.json` continham, em texto claro, o par
access token + refresh token OAuth das duas contas. Os valores foram substituídos por
`<prefixo>…REDACTED…(N chars)`, preservando prefixo e comprimento — o que documenta o
**formato** do credential sem expor o segredo.

Os originais ficaram no scratchpad e desaparecem com ele. **Não os recopie.**

> Os tokens redigidos aqui vieram de concessões OAuth extras mintadas em 2026-08-04 para
> testar o teamclaude. Continuam válidos até serem revogados ou rotacionados — mais um
> motivo para nunca versionar o original.

## Por que `upstream/` não é versionado

São READMEs e código de dez projetos de terceiros, com licenças distintas e nenhuma
atribuição no arquivo copiado. Servem de referência local durante o desenvolvimento;
redistribuí-los num repositório próprio seria outra coisa. Se o material for perdido,
os repositórios de origem estão listados em
[`../01-comparativo-inicial.md`](../01-comparativo-inicial.md).

## Coleta cara de refazer

`upstream/all.txt`, `all_bodies.txt` e `all_comments.txt` são issues e comentários
baixados da API do GitHub (~630 KB). Refazer custa cota de rate limit — foi o principal
motivo de resgatá-los.
