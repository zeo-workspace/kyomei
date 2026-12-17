# Relatório 9 — O experimento que podia derrubar tudo, e não derrubou

> **Data:** 2026-08-06 · Claude Code 2.1.223 · Fecha a pergunta aberta da
> [seção 6 do R8](08-anatomia-da-credencial-e-arquiteturas.md).
> **Aparato:** [`scripts/credential-probe/`](scripts/credential-probe/) · evidência bruta em
> `summary.2026-08-06.ndjson`.

---

## 1. A pergunta e a resposta

O chaveiro só existe se o Claude Code aceitar uma credencial com **access token e sem refresh token**.
É o que permite ao servidor guardar todos os refresh tokens e distribuir apenas crachás de vida curta —
e é o que impede as máquinas de se matarem, já que elas nunca recebem o que rotaciona
([R7 §1.1](07-catalogo-de-recursos-e-cronograma.md)).

**Resposta: sim.** Em sete cenários sem `refreshToken`, o Claude Code enviou a requisição normalmente,
com o crachá semeado, e **não tocou no arquivo de credencial**.

| Hipótese do R8 §6 | Desfecho medido |
|---|---|
| Falha em silêncio e segue com o crachá válido | ✅ **é o que acontece** |
| Pede login | não ocorreu |
| Corrompe o arquivo | só com refresh token **falso** — ver §3 |

## 2. Não existe margem a respeitar

A escada de vencimentos — 60 min, 15 min, 5 min, 1 min e já vencido — deu **resultado idêntico em todos
os degraus**: duas requisições, ambas com o crachá semeado, arquivo intacto.

Sem documento no arquivo, **não há verificação proativa que bloqueie a requisição**. O agente local não
corre contra nenhum relógio interno do cliente.

> ⚠️ Isso é sobre o **cliente**, não sobre o servidor. Um crachá vencido continua sendo recusado pela
> Anthropic (caso 04: `Failed to authenticate. API Error: 401`). O agente precisa manter o crachá fresco
> por razão funcional — só não precisa se antecipar a uma renovação que o cliente nunca tenta.

## 3. O achado que inverte a intuição

O caso 05 — `refreshToken` sentinela inválido, crachá vencido — foi o único a causar dano:

```
requisições enviadas:  0        nem tentou falar com a API
accessToken            33 →  0  caracteres
expiresAt       <timestamp> →  0
refreshToken           34 →  0
```
> `Failed to authenticate: OAuth session expired and could not be refreshed`

Ele tenta renovar, falha, e **apaga o crachá que o agente acabou de entregar**. As seis chaves continuam
presentes; o arquivo cai de 317 para 174 bytes. Comparar por lista de chaves não pegaria isso — foi o
comprimento dos valores que revelou.

**Regra de desenho, e é contraintuitiva:**

> O agente local **omite o campo `refreshToken`**. Nunca escreve um valor de fachada.

Um placeholder parece mais completo e mais seguro. É o que destrói a credencial.

### Corolário para o teste de aceitação

O invariante do R6 (anti-padrão 1) — comparar a **lista de chaves** do `mcpOAuth`, não o hash — continua
correto para o que foi escrito. Mas o caso 05 mostra um dano que a lista de chaves não detecta: valores
zerados com chaves intactas. **A fase 0 precisa verificar chaves *e* que os valores não estão vazios.**

## 4. Achados incidentais

| Achado | Consequência |
|---|---|
| A renovação disca **`platform.claude.com:443`** | confirma por observação o que o [R1](01-comparativo-inicial.md) trazia da documentação |
| Toda execução abre 1 conexão a `api.anthropic.com:443`, mesmo no controle saudável | tráfego de fundo inerte; sem o caso 07 (controle com proxy recusando tudo, desfecho idêntico) não haveria licença para subtraí-lo |
| Erros saem em **stdout**, não em stderr | `stderr` vazio nas dez execuções — relevante para quem for automatizar em cima |

## 5. Rigor: três defeitos corrigidos durante a montagem

Registrados porque cada um teria produzido uma resposta errada com aparência de certa.

| Defeito | Por que invalidaria |
|---|---|
| Reusar o captor do Teste 10, que sempre responde **400** | 400 não é gatilho de renovação; **401 é**. Só o caminho proativo seria testado, e o reativo — o que o chaveiro dispara todo dia — ficaria sem cobertura. Daí o caso 04 e um captor próprio |
| Medir o header de autorização como **booleano de presença** | "renovou com sucesso" e "usou o que estava lá" ficariam indistinguíveis. Trocado por comparação de igualdade contra o falso semeado, sem gravar valor |
| Cenários 5 e 6 eram **o mesmo teste** | ambos com token falso e crachá vencido. Um controle que também falha não é controle. O 6 virou a linha de base saudável |

E um quarto, achado pelo teste de fumaça: o tráfego de fundo para `api.anthropic.com` existe em toda
execução. Sem medi-lo, qualquer CONNECT seria lido como tentativa de renovação.

## 6. O que continua sem cobertura

- ~~**Sessões longas.** `claude -p` vive segundos; o timer de renovação de hora em hora nunca disparou.
  Cobrir exige deixar uma sessão interativa aberta.~~
  ✅ **[rev.5] coberto pelo [R11](11-sessao-longa-e-a-margem-de-renovacao.md)** — e a premissa estava
  errada: **não existe timer de hora em hora**. O gatilho é por evento (arranque e requisição), a margem
  são **5 minutos**, e uma sessão ociosa atravessa o vencimento sem que nada aconteça.
- **O prompt de login.** Headless não renderiza um. A ausência aqui é evidência, não prova.
- **Aceitação no servidor.** A sonda nunca validou token real contra a Anthropic.

## 7. Efeito sobre as decisões do projeto

| Antes | Agora |
|---|---|
| R8 §6: "o experimento continua em aberto" | ✅ fechado, a favor do chaveiro |
| R7 §1.2.1: "⚠️ não verificado — o Claude Code espera um refresh token" | ✅ verificado: **não espera**, desde que o campo esteja ausente |
| R7, fase 3: "primeiro teste da fase 3, ~2 h" | ✅ antecipado para a semana zero, ~1 h |

O **porteiro (relay)** continua existindo como plano B, mas perdeu a razão que o tornava provável.

---

## 8. Segurança do próprio experimento

Nenhuma credencial real foi lida ou escrita. Cada execução usou `CLAUDE_CONFIG_DIR` descartável com
token falso; `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` e `CLAUDE_CODE_OAUTH_TOKEN` foram removidas do
ambiente a cada caso — qualquer uma delas definida faria o Claude Code pular o OAuth e transformar tudo
num falso positivo silencioso. Só o caso 05 alcançou a rede, com um token que nunca foi válido.

Verificações executadas: `shellcheck` limpo · `python3 -m py_compile` limpo · `gitleaks --no-git` sem
vazamentos.
