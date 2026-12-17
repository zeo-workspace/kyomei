# Relatório 15 — Os testes A, B e C, executados

> **Data:** 2026-08-07 (sessão 5) · Claude Code 2.1.224 · Conta: `account-a@example.invalid` (slot 1)
> **Aparato:** [`scripts/auth-doors-probe/`](scripts/auth-doors-probe/) · evidência bruta em
> `summary-ab.2026-08-07.ndjson` e `summary-c.2026-08-07.ndjson`.
>
> Executa os três testes que o [R14 §9](14-superficies-nativas-do-claude-code.md) marcava como
> bloqueadores, e que o [índice](README.md) declarava serem "o primeiro passo da próxima sessão".
> **Custo real: ~1 h**, contra a estimativa de 1 h 40.

---

## 1. Resumo executivo

| Teste | Pergunta | Resposta | Efeito no escopo |
|---|---|---|---|
| **A** | `apiKeyHelper` aceita crachá de assinatura? | ❌ **não** — mas duas portas vizinhas aceitam | **R-10, R-11 e R-12 continuam obrigatórios** |
| **B** | `claude setup-token` funciona? | ✅ **sim**, um ano, escopo `user:inference` | **F-1 e F-2 poderiam cair — mas F-4 desaconselha** |
| **C** | Uma credencial serve duas origens ao vivo? | ✅ **sim**, 22/22 disparos | **o chaveiro é viável** — a decisão central sobrevive |

**A arquitetura não muda.** Chaveiro, coordenador designado, Go. O que os testes fizeram foi trocar
suposições por medidas em três lugares onde o plano estava apoiado em expectativa — e revelar um
problema novo, o F-4, que nenhum documento anterior tinha visto.

---

## 2. Teste A — a porta certa não era a que procurávamos

### 2.1 O que foi medido

Seis casos, cada um com `CLAUDE_CONFIG_DIR` descartável. Isso importa por um motivo que também é
achado: **`apiKeyHelper` é lido do escopo de usuário, e o escopo de usuário é o `CLAUDE_CONFIG_DIR`** —
logo o teste nunca precisou tocar em `~/.claude/settings.json`.

| Caso | Porta | Alvo | Desfecho |
|---|---|---|---|
| A0 | `.credentials.json`, `refreshToken` **omitido** | API real | ✅ `ok` |
| A1 | `apiKeyHelper` | API real | ❌ `Invalid API key · Fix external API key` |
| A2 | `apiKeyHelper` | captor local | token **enviado**, em `X-Api-Key` **e** `Bearer` |
| A3 | `ANTHROPIC_AUTH_TOKEN` | API real | ✅ `ok` |
| A4 | `ANTHROPIC_AUTH_TOKEN` | captor local | token enviado, **só `Bearer`** |
| A5 | `CLAUDE_CODE_OAUTH_TOKEN` | API real | ✅ `ok` |

### 2.2 O mecanismo, não só o resultado

O A2 é o que torna o A1 interpretável. Sem ele, "falhou" poderia ser o helper não ter sido chamado, ou
o token ter sido alterado no caminho. O captor mostra que **o Claude Code chamou o script e enviou o
valor intacto** — a recusa é da Anthropic.

E o A4 isola a causa. A única diferença entre a porta que falha e as que passam é o header:

```
apiKeyHelper           →  X-Api-Key: <token>  +  Authorization: Bearer <token>   ❌
ANTHROPIC_AUTH_TOKEN   →                         Authorization: Bearer <token>   ✅
```

**O token de assinatura é aceito. O que o envenena é a presença do `X-Api-Key`** — com ele, o servidor
julga o valor como chave de API, e `sk-ant-oat01-…` não é uma chave de API válida.

Isso confirma por medição a ressalva 2 do [R14 §2.3](14-superficies-nativas-do-claude-code.md), que
suspeitava da classificação como "credencial de ambiente", e responde a pergunta que aquele documento
deixava em aberto: *"zero dos 13 projetos usa essa porta — ou ninguém percebeu, ou alguém tentou e não
funciona."* **Não funciona.**

### 2.3 Por que a fase 0 sobrevive mesmo com duas portas abertas

As portas que passam são **variáveis de ambiente**, e é aí que elas param de servir ao caso de uso que
originou o projeto:

| Superfície | A porta de ambiente serve? |
|---|---|
| CLI, headless, CI | ✅ **sim, e elimina escrita de arquivo por completo** — sem lock, sem merge, sem `rename()` |
| Extensão do VSCode | ⚠️ só com token de vida longa. O ambiente do extension host é fixado no arranque do editor; um crachá de 5–8 h não pode ser reentregue sem reiniciar o VSCode, e trocar de conta em sessão viva fica impossível |

A troca em sessão viva é a vantagem estrutural que o [R6 §3.1](06-handoff-e-brief-do-projeto.md) usou
para descartar o proxy. Ela exige escrever no arquivo que o processo já vai reler. **Logo R-10 (lock),
R-11 (escrita atômica) e R-12 (merge preservando `mcpOAuth`) continuam sendo a fase 0.**

O ganho real do teste A é outro: **um segundo modo de entrega, mais simples, para as superfícies que
não são o editor.** Vale como recurso, não como corte de escopo.

### 2.4 O A0 fecha a lacuna do R9

O [R9 §6](09-experimento-da-credencial-sem-refresh-token.md) registrava, entre o que ficou sem
cobertura: *"Aceitação no servidor. A sonda nunca validou token real contra a Anthropic."*

O A0 validou. Crachá real, `refreshToken` ausente, `api.anthropic.com` de verdade: **aceito**. A regra
de desenho do R9 — omitir o campo, nunca escrever fachada — passa a estar verificada nas duas pontas.

---

## 3. Teste B — funciona, e traz um problema que ninguém tinha visto

### 3.1 O que foi medido

| Medição | Resultado |
|---|---|
| Requisição de modelo com o token de 1 ano | ✅ exit 0 |
| `GET /api/oauth/usage` | ❌ **403** — *"does not meet scope requirement `user:profile`"* |
| `GET /api/oauth/profile` | ❌ 403 — *"any_of(user:profile, user:office)"* |
| Escopo pedido na URL de autorização | **`user:inference`, só** |
| Grava a credencial em disco? | **não** |
| Perturba a credencial de assinatura existente? | **não** — invariante idêntico antes e depois |

### 3.2 Duas correções ao que estava registrado

**O escopo é mais estreito do que o R13 mediu.** O [R13 §3.3](13-achados-da-comunidade.md) reporta
`user:inference` + `user:sessions:claude_code`. Na 2.1.224 a URL de autorização pede **apenas
`user:inference`**. O 403 no endpoint de uso continua valendo, mas por um motivo nomeado: falta
`user:profile`.

**Mintar não revoga.** O R6 media que `/login` não revoga a família e `logout` revoga; o comportamento
do `setup-token`, que usa *"o mesmo fluxo de `/login`"*, era inferência. Agora é medida: credencial
viva intacta, mesmo `refreshToken` de 108 caracteres, mesma expiração.

### 3.3 O escopo estreito é uma vantagem, não um defeito

Um token que só sabe inferir é **estruturalmente incapaz** de ler quota, ver perfil ou administrar a
conta. Isso dá de graça uma separação de privilégio que teria de ser construída:

```
coordenador  →  credencial de assinatura  →  lê quota, decide, renova
cliente      →  token user:inference      →  só consegue perguntar ao modelo
```

### 3.4 ⚠️ O problema novo: F-4 morre

O [R14 §2.2](14-superficies-nativas-do-claude-code.md) projetava que o `setup-token` **eliminaria F-1
(renovação com dono único) e F-2 (lock distribuído)**, porque um token que não rotaciona não tem o que
ser queimado. Isso está correto.

O que nenhum documento anterior notou é o outro lado:

> **F-4 — revogar o acesso de uma pessoa sem derrubar as demais — é incompatível com distribuir
> `setup-token`s.** Não existe UI de revogação por concessão (verificado em 06/08). Um token entregue a
> alguém que sai da equipe **vale um ano** e a única forma de matá-lo é *"Log out of all devices"*, que
> derruba todo mundo.

O [R7 §3](07-catalogo-de-recursos-e-cronograma.md) classifica F-4 como obrigatório: *"é o que faz
alguém sair da equipe sem derrubar os demais"*. Então o teste B não simplifica o desenho — ele
**explicita um trade-off** que estava escondido:

| | Distribuir `setup-token` | Distribuir crachá de assinatura |
|---|---|---|
| F-1 · dono único da renovação | ✅ desnecessário | ⚠️ necessário |
| F-2 · lock distribuído | ✅ desnecessário | ⚠️ necessário (só para failover de líder) |
| **F-4 · revogar uma pessoa** | ❌ **impossível** | ✅ para de entregar; o crachá dela morre em ≤8 h |
| Ler quota no cliente | ❌ 403 | ✅ |

**Recomendação: crachá de assinatura como caminho principal, `setup-token` como escotilha** — para CI,
para uma máquina que não alcança a malha, e como plano de contingência se o coordenador ficar
indisponível por mais tempo que a vida de um crachá.

O custo dessa escolha (F-1 e F-2) é exatamente o que a eleição por **lease + época com fencing**
resolve, porque a operação destrutiva — renovar um refresh token de uso único — passa a ter dono único
por construção, e uma escrita com época velha é rejeitada.

---

## 4. Teste C — o fundamental, e passou limpo

### 4.1 Desenho

Dois `CLAUDE_CONFIG_DIR` com `machineID` distintos (o identificador de 256 bits que o
[R2 §1.4](02-dossie-aprofundado.md) descreve viajando com `account_uuid` e `organization_uuid`), no
mesmo host. Quatro etapas, cada uma só interpretável se a anterior passou, e o conjunto repetido para
as **duas formas de credencial**.

### 4.2 Resultado — 22 disparos, zero falhas

| Etapa | `oat` (token de 1 ano) | `sub` (crachá no arquivo, sem `refreshToken`) |
|---|---|---|
| C0 · origem única | ✅ | ✅ |
| C1 · sequencial | ✅ ✅ | ✅ ✅ |
| **C2 · simultâneo** | ✅ ✅ | ✅ ✅ |
| C3 · alternado ×3 | ✅ ×6 | ✅ ×6 |

A simultaneidade do C2 é **medida, não presumida**: os carimbos de início e fim se sobrepõem por
**3,22 s** (oat) e **5,21 s** (sub). Não são duas requisições em fila rápida.

### 4.3 O que isso não cobre

Registrado para que a conclusão não seja lida como mais larga do que é:

- **Mesmo host, mesmo IP.** Dois device IDs de uma origem de rede. A história de rede — que é o eixo
  dos banimentos no [R13 §1](13-achados-da-comunidade.md) — continua sem medição, e **não é medível
  aqui sem incorrer no risco que se quer avaliar**.
- **Onze disparos por forma**, em minutos. Não é uma prova de longa duração.
- **Conta com folga** (7% semanal). Nenhum 429 apareceu, mas nenhum era esperado.

---

## 5. Achados incidentais

| Achado | Consequência |
|---|---|
| **`/api/oauth/usage` devolveu 429** após ~12 leituras em poucos minutos | **R-41** (política de polling medida, ~28–30 req/h, AIMD, jitter) confirmado como obrigatório, não refinamento. O aparato precisou recuar do endpoint no meio da sessão |
| `extra_usage.is_enabled=false`, `spend.enabled=false`, `can_purchase_credits=false` | **não existe outro trilho de cobrança nesta conta** — uma requisição aceita só pode ter saído da assinatura. Responde a pergunta de billing dos testes A e B por eliminação, sem precisar de contador fino |
| `claude setup-token` escreve o prompt em `/dev/tty`, não em stdout | automatizar exige um PTY (`script -qfec`); redirecionar stdout devolve arquivo vazio com o processo vivo escutando o callback |
| A resposta 403 **nomeia o escopo que falta** | dá um sensor barato para distinguir "token sem escopo" de "token inválido" — útil para o diagnóstico do R-85 |

---

## 6. Efeito sobre o catálogo e o cronograma

| Item | Antes ([R14 §9](14-superficies-nativas-do-claude-code.md)) | Depois |
|---|---|---|
| **R-10/R-11/R-12** | "possivelmente desnecessários se `apiKeyHelper` servir" | ❌ **necessários** — a porta não serve, e a de ambiente não atende o editor |
| **F-1 · dono único** | "possivelmente desnecessário" | ⚠️ **necessário** no caminho principal, pelo F-4 |
| **F-2 · lock distribuído** | "possivelmente desnecessário" | ⚠️ **necessário**, mas reduzido: só protege o failover de líder |
| **F-4 · revogar uma pessoa** | obrigatório, sem obstáculo conhecido | ⚠️ **é o que decide a arquitetura** — ver §3.4 |
| **Chaveiro** | viável em teoria (R9), sem teste de duas origens | ✅ **viável, medido** |
| **R-41 · polling medido** | fase 2 | ✅ confirmado obrigatório, com 429 observado |
| Entrega por variável de ambiente | não catalogado | ➕ **recurso novo** — modo simples para CLI/CI, sem escrita de arquivo |

**Nenhuma fase sai do cronograma.** A fase 0 sobrevive inteira; a fase 3 ganha uma justificativa mais
precisa (F-4, não F-1) e uma mecânica definida (lease + época com fencing).

---

## 7. Segurança do próprio experimento

| | |
|---|---|
| Credencial real | **nunca escrita**. Todos os casos em `CLAUDE_CONFIG_DIR` descartável, destruído com `shred` |
| Access token real | **lido** — é o objeto de estudo. Access tokens não rotacionam, então ler não consome |
| Invariante do `mcpOAuth` | verificado 3 vezes: antes, após o teste B e ao final. **Idêntico nas três** |
| Backup | `~/.claude/.credentials.json.bak-abc-20260807T133602Z` |
| Timer de rotação | **parado durante os testes** (evitaria troca e renovação de conta ociosa no meio das medições), **religado e confirmado agendado** ao final |
| Verificações | `shellcheck` limpo nos dois scripts |

### 7.1 ⚠️ Incidente: o token de um ano vazou para o transcript

O `setup-token` foi executado sob `script -qfec` para obter um PTY. A captura do PTY foi gravada em
arquivo `0600` **e também devolvida ao agente como saída da tarefa** — o que colocou o token, em texto
claro, no transcript da sessão em `~/.claude/projects/**/*.jsonl`.

| | |
|---|---|
| Exposição | local, na mesma máquina que já guarda a credencial em texto claro |
| Agravante | **vale um ano** e **não tem UI de revogação** |
| Vetor real | transcript é a coisa que se cola em issue |

**Tratar a concessão como queimada.** A mitigação disponível é *"Log out of all devices"* em
`claude.ai/settings/account`, que revoga tudo e exige `/login` nas duas contas — recuperável, mas com
custo. Ver a decisão em aberto no [índice](README.md).

**Lição para o aparato:** capturar PTY em arquivo **e** ler o arquivo com um extrator, nunca deixar a
saída do processo chegar inteira ao chamador. O anti-padrão 10 do
[R6](06-handoff-e-brief-do-projeto.md) falava de config de proxy; vale igual para captura de terminal.

### 7.2 Um defeito de extração, e por que ele aparece aqui

A primeira extração do token juntou a tela inteira antes de casar o padrão, e a expressão avançou por
22 caracteres de texto vizinho: 130 em vez de 108. A API respondeu `token_invalid`, o que **teria sido
lido como "o teste B falhou"** se o formato não tivesse sido conferido contra o comprimento conhecido.

Registrado na mesma linha dos três defeitos do [R9 §5](09-experimento-da-credencial-sem-refresh-token.md):
um erro de aparato que produz uma resposta errada com aparência de certa. A correção foi delimitar a
região antes de casar, e **validar o comprimento antes de usar**.
