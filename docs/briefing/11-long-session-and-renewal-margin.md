# Relatório 11 — Sessão longa: não há timer, e a margem são 5 minutos

> **Data:** 2026-08-07 · Claude Code 2.1.223 · Fecha a lacuna declarada no
> [R9 §6](09-experimento-da-credencial-sem-refresh-token.md): "sessões longas não cobertas".
> **Aparato:** [`scripts/credential-probe/long_session_probe.sh`](scripts/credential-probe/) ·
> evidência bruta em `idle-session-2h`, `margin-sweep` e `request-after-expiry` (`.2026-08-07.ndjson`).

---

## 1. As três perguntas e as três respostas

| Pergunta | Resposta |
|---|---|
| Existe um timer de fundo que renove sozinho numa sessão aberta? | **Não.** 2 h 15 min de sessão viva, crachá vencido no meio, zero eventos |
| Com quanta vida restante o Claude Code decide renovar? | **Menos de 5 min** dispara; 6 min ou mais, não |
| Numa sessão já aberta cujo crachá morreu, a próxima mensagem dispara renovação? | **Sim** — o gatilho é por evento, não por relógio |

Juntas elas dizem que o Claude Code renova em dois momentos — **ao abrir a sessão** e **ao fazer uma
requisição** — e em nenhum outro.

## 2. Teste 1 — a sessão ociosa de 2 h 15 min

Duas sessões interativas sob pty, cada uma com captor e proxy próprios, com o crachá vencendo em
t=60 min e 75 minutos de observação depois disso.

| | `refreshToken` | sessão viva | requisições | credencial | `platform.claude.com` |
|---|---|---|---|---|---|
| A | ausente | 271/271 | 2 | **intacta**, `mtime` nunca mudou | nunca |
| B | sentinela | 271/271 | 2 | **intacta** | nunca |

**A variante B é o que torna isto conclusivo.** Ela *tem* refresh token; se existisse um timer de fundo,
ele teria disparado, falhado e apagado a credencial — o dano do [R9 §3](09-experimento-da-credencial-sem-refresh-token.md).
Nada aconteceu. O vencimento passou despercebido pelas duas.

## 3. Teste 2 — a margem, por varredura

Nove execuções de arranque com refresh token sentinela, variando a vida restante do crachá. Como uma
renovação que falha apaga a credencial, **o ponto onde o apagamento aparece é a margem**.

```
30 min  15 min  10 min   9 min   8 min   7 min   6 min │  5 min   2 min
  ✓       ✓       ✓       ✓       ✓       ✓       ✓    │    ✗       ✗
       usa o crachá como está · 2 requisições           │ renova → apaga · 0 requisições
```

**A margem está entre 5 e 6 minutos**, quase certamente 5 exatos. O campo corrobora: o
[R3 §1](03-matriz-de-recursos.md) registra teamclaude e CliGate renovando "5 min antes de expirar" —
os dois copiaram a constante do cliente.

Nenhuma das 13 ferramentas do levantamento publica esse número.

## 4. Teste 3 — digitar depois do vencimento

Crachá com 15 min de vida no arranque (fora da margem, então nada dispara ao abrir), vencendo em
t=15 min, com a primeira mensagem digitada em t=17 min — **dois minutos depois de morto**.

| | ao atravessar o vencimento, ocioso | na primeira mensagem depois |
|---|---|---|
| A · sem `refreshToken` | nada | **envia com o crachá vencido**, credencial intacta |
| B · sentinela | nada | **tenta renovar → apaga → a requisição nunca sai** |

A variante A é o comportamento que o chaveiro quer: o pior caso é uma requisição recusada pelo servidor,
não uma credencial destruída.

## 5. O que isto muda para o chaveiro

1. **Não há corrida contra relógio nenhum.** O agente local não precisa se antecipar a um timer, porque
   não existe timer. Ele só precisa que o crachá esteja bom nos momentos em que o cliente age.
2. **Entregar crachá com mais de 5 minutos de vida.** Como o access token vale 5–8 h, a folga é enorme —
   mas um crachá entregue com menos que isso é ativamente perigoso.
3. **Com o campo ausente, um crachá vencido não causa dano.** Ele é enviado e recusado com 401. Isso
   torna o desenho tolerante a falha: se o agente atrasar, o custo é uma requisição perdida.
4. **A regra do R9 sai reforçada.** Todo o dano observado nos três testes, sem exceção, veio de um
   `refreshToken` presente e inválido. Nenhum veio da ausência do campo.

## 6. Achado incidental

`downloads.claude.ai:443` recebeu conexões em **todas** as execuções, apesar de
`DISABLE_AUTOUPDATER=1` **e** `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`. Não afeta estes testes, mas
contradiz o que as duas variáveis prometem — e é relevante para o **F-6** do
[R7 §3](07-catalogo-de-recursos-e-cronograma.md), que trata de uniformizar a versão de cliente entre as
máquinas da equipe.

## 7. Rigor: três defeitos corrigidos

| Defeito | Como apareceu | Correção |
|---|---|---|
| O relógio do registro zerava **depois** do prompt, não no lançamento da sessão | com `PROMPT_AT=1020`, os primeiros 17 min sumiam do registro | `elapsed_s` passa a contar do lançamento; o prompt é enviado de dentro do laço |
| Minha chave de transição na análise **excluía** `api_requests` | fez parecer que nenhuma requisição havia ocorrido em 2 h | chave corrigida; o dado sempre esteve no registro |
| `credential_rewritten` por `mtime` deu **falso negativo** | caso 08e: apagado, mas escrito dentro do mesmo segundo | o comprimento dos valores pegou o que o `mtime` não pegou — é por isso que ele existe |

O terceiro é o mais instrutivo: confirma, agora por acidente, a decisão do
[R9 §3](09-experimento-da-credencial-sem-refresh-token.md) de verificar **forma dos valores**, não só
lista de chaves nem carimbo de tempo.

## 8. O que continua sem cobertura

- **Aceitação no servidor.** Nenhum teste validou token real contra a Anthropic; o captor é local.
- **Sessões de dias.** Foram medidas 2 h 15 min. Nada indica um timer de período maior, mas nada o exclui.
- **Renovação dos tokens `mcpOAuth`**, que é mecanismo separado do `claudeAiOauth` e não foi tocado aqui.
