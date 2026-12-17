# 3 · Tecnologia

## 1. Go, e por quê

Decisão derivada dos 98 recursos catalogados, não de gosto
([R10](../briefing/10-decisao-de-linguagem.md)). Sete dos onze grupos de recursos empatam entre Go e
Rust; a decisão vive em quatro, e **as vantagens do Go caem nas fases 1 a 4 — o caminho crítico**,
enquanto a grande vantagem do Rust (máquina de estados exaustiva) cai na fase 6, "sem prazo".

Os três argumentos que sobreviveram à revisão:

| Argumento | Peso |
|---|---|
| **Distribuir binário** para N máquinas heterogêneas: `GOOS=windows GOARCH=arm64 go build` de qualquer host, sem toolchain cruzada | decisivo |
| **SQLite em Go puro** (`modernc.org/sqlite`) — é o que viabiliza o cross-compile acima sem cgo | decisivo |
| **Ebuild**: `go-module.eclass` pede um tarball de dependências; `cargo.eclass` pede `CRATES=` com toda a árvore transitiva, regenerada a cada bump | recorrente, e o overlay é mantido nesta máquina |

**Dívida assumida:** o zoológico de estratégias de rotação em Go é *stringly-typed*. Mitigação barata —
uma tabela única de estratégias com **teste de exaustividade**, para que acrescentar uma estratégia sem
tratá-la em todos os pontos reprove no CI, e não em produção.

## 2. Regras de linguagem

Valem as regras globais de Go, e três específicas deste projeto:

- Tratar **todo** erro; embrulhar com `%w` e o identificador que reproduz o caso. `go vet` e
  `staticcheck` antes de fechar qualquer tarefa.
- `context.Context` com timeout em **todo** I/O de rede. Uma renovação pendurada segura a trava da
  conta.
- Estado compartilhado sob mutex; testes com `-race`, sempre.
- Logs estruturados com `log/slog`. **Biblioteca devolve erro, não loga** — só `main` e handlers logam.
- `cgo` **desligado** (`CGO_ENABLED=0`). É o que mantém o cross-compile trivial e o binário estático.

## 3. O padrão de renovação — o detalhe que decide tudo

O mecanismo que impede duas renovações de queimarem o mesmo refresh token. Errar aqui **mata a conta**,
então está escrito por extenso.

### 3.1 Por que `singleflight` não basta

`golang.org/x/sync/singleflight` colapsa chamadas que **se sobrepõem no tempo**. É o que o teamclaude
implementa — e ele ainda assim falha: os 401 de requisições em voo chegam **escalonados**, depois de o
líder já ter limpado a promessa, e cada retardatário força a própria renovação.
**N 401 obsoletos → N rotações.** `singleflight` tem `Forget()`, **não tem compare-and-swap**.
([R13 §4](../briefing/13-achados-da-comunidade.md))

### 3.2 O padrão correto

```
por conta:
  1. snapshot := token_atual              ← ANTES de travar
  2. adquirir mutex da conta
  3. se token_atual != snapshot:          ← COMPARE-AND-SWAP
        soltar trava e RETORNAR o token novo   (não chama a Anthropic)
  4. se em cooldown: soltar e retornar erro brando
  5. renovar upstream
  6. enfileirar a persistência na FILA SERIALIZADA (não gravar aqui)
  7. armar cooldown curto auto-expirante
  8. soltar mutex
```

O passo 3 é o que `singleflight` não faz: o seguidor **enxerga o resultado do líder e pula a chamada
inteira**. O passo 6 é o segundo achado: coalescer a renovação não basta — a *escrita* do resultado
precisa da própria serialização (teamclaude PR #96).

### 3.3 Nunca esquecer

Renovar **rotaciona** o refresh token da conta. Portanto o perfil arquivado no cofre precisa ser
**reescrito** ao fim da renovação, ou o cofre passa a guardar um token já morto. Vale igual para a
renovação de contas ociosas.

## 4. Dependências

Regra geral: justificar por que a biblioteca padrão não basta antes de adicionar qualquer coisa.

| Necessidade | Escolha | Observação |
|---|---|---|
| SQLite | `modernc.org/sqlite` | **Go puro.** Não trocar por `mattn/go-sqlite3`: traz cgo e mata o cross-compile |
| TUI | `bubbletea` + `lipgloss` | fase 5 |
| CLI | `cobra` ou `flag` da stdlib | preferir a stdlib enquanto couber |
| HTTP | `net/http` | não há razão para cliente externo |
| Lock de arquivo | `github.com/gofrs/flock` | precisa funcionar em Windows; ver [Invariantes §3](05-invariantes.md) |
| Log | `log/slog` | com redação **no logger**, nunca no ponto de chamada |
| Traços | `go.opentelemetry.io/otel` | propagar pelo `context.Context` |
| Desktop | **Wails** | fase 5, por último. Evita Rust, que Tauri exigiria |

**Higiene de suprimentos:** evitar versão publicada há menos de 7 dias · lockfile commitado ·
`go mod verify` · nenhuma Action do GitHub por tag mutável, sempre por SHA.

## 5. Build e distribuição

```
CGO_ENABLED=0 GOOS={linux,windows} GOARCH={amd64,arm64} go build -trimpath \
  -ldflags "-s -w -X main.version=$VERSION"
```

Quatro alvos. ARM64 deixa de ser refinamento quando alguém da equipe usa outra arquitetura.

**Integridade — falha fechada.** A referência é o que a Anthropic faz: manifesto com SHA-256 de todos os
binários, **assinado com GPG**, mais Authenticode no `.exe`. Nós fazemos o mesmo, com `cosign` ou
`minisign`.

> A verificação **recusa** quando a assinatura falta ou não confere. O lembrete é a issue #59 do caam:
> a verificação existia e **falhava aberta**, o que é o mesmo que não existir.

**Empacotamento Gentoo:** categoria `app-misc/` ou `dev-util/`, `go-module.eclass`, dependências
vendorizadas (dispensa `RESTRICT="network-sandbox"`). USE flags para as superfícies opcionais:
`tui`, `mcp`, `daemon`, `gui`. Usar os agentes `bentoo-dev` (`ebuild-creator`, `qa-checker`).

## 6. Windows — o que é diferente

Windows 11 **nativo**, não WSL2 ([R14 §6](../briefing/14-superficies-nativas-do-claude-code.md)).
A credencial é o mesmo arquivo JSON no mesmo formato; não há DPAPI nem Credential Manager envolvido.

| Ponto | Cuidado |
|---|---|
| Caminho | `%USERPROFILE%\.claude\.credentials.json` — e `.claude.json` fica **na home**, fora de `.claude\` |
| Permissão | herda a ACL do perfil; **não é equivalente a `0600`**. Restringir explicitamente |
| Junctions e symlinks de diretório | tratá-las como diretório comum **destrói o alvo**. Aconteceu com o próprio Claude Code (2.1.218) e com o claude-swap (PR #159) |
| Caminhos com `\u` | `C:\Users\unicorn` já virou CJK por bug de escape (2.1.224). Nunca montar caminho por concatenação de string |
| Liveness de processo | `OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION)` + `CloseHandle`, não spawn de PowerShell |
| `HOME` espúrio no ambiente | já causou bug de autenticação (2.1.221). Resolver a home pela API, não pela variável |
| Política para N máquinas | registro: `HKLM\SOFTWARE\Policies\ClaudeCode`, valor `Settings` com JSON |

> ⚠️ **não medido — os três locks do [I-3](05-invariantes.md) no Windows.** O invariante manda seguir a
> ordem que o Claude Code usa, e essa ordem foi observada no Linux. Que o cliente use **os mesmos três
> arquivos, na mesma ordem, com a mesma semântica** no Windows é suposição, não medição — e a
> semântica de lock difere entre os sistemas (no Windows o lock é obrigatório, não consultivo).
> Custo de errar: deadlock ou credencial corrompida com sessão viva. Medir antes da primeira entrega
> de Windows.

## 7. Observabilidade

Sem isto, a coordenação distribuída é indepurável.

- **Um evento JSON por linha.** Log que humano grepa mas máquina não parseia é meio log.
- **Logar nas fronteiras:** entrada e saída de processo, toda chamada externa, todo erro. Dentro de
  função, propagar.
- **Nunca logar segredo**, nem em debug. Redação no logger. Cópia para documentação vai redigida
  preservando prefixo e comprimento: `sk-ant-ort01…REDACTED…(108 chars)` — ensina o formato sem expor.
- **Níveis com significado:** ERROR = humano precisa agir · WARN = degradou e se recuperou ·
  INFO = evento de negócio · DEBUG = desligado em produção.
- **Daemon expõe** health e readiness, e permite subir o nível de log sem redeploy.
- Eventos que **precisam** existir: `switch`, `renew`, `renew-skipped-cas`,
  **`renew-skipped-cooldown`**, `quarantine`, `coordinator-start`, `epoch-bump`,
  `stale-epoch-rejected`, **`startup-guard-blocked`**, `badge-issued`, `badge-denied`,
  **`vault-backup`**, **`vault-restore-drill`**, `poll`, `poll-throttled`.

> **Saíram** `lease-acquired` e `lease-lost`: não há mais lease
> ([Arquitetura §4.1](02-arquitetura.md)). **Entraram** os três que o coordenador fixo tornou
> observáveis — `startup-guard-blocked` é um zumbi que se recusou a assumir, e os dois de `vault-*`
> são o que faz o backup do [I-19](05-invariantes.md) ser auditável em vez de prometido.

> **Por que o `renew-skipped-cooldown` é separado do `-cas`.** São os passos 3 e 4 do §3.2, e o
> critério de pronto da [Fase 1](07-roteiro.md) conta um deles: *"20 renovações concorrentes → 1
> rotação, 19 com `renew-skipped-cas`"*. Se os retardatários saírem pelo **cooldown** e os dois ramos
> compartilharem o mesmo evento, o teste não distingue "o CAS funcionou" de "o CAS nunca foi
> exercitado". Um evento por ramo, sempre.

## 8. Testes — local, e com evidência

Vale a regra global: **local é o padrão, e o resultado local É a prova de que o trabalho está feito.**
Nada é reportado como pronto sem saída de execução colada.

| Nível | O que cobre |
|---|---|
| Unidade | merge de credencial, ordem de locks, CAS da renovação, máquina de estados |
| Integração | 100 trocas em laço **com sessão do Claude Code aberta** — o critério da fase 0 |
| Distribuído | 3 nós em contêineres, matando o coordenador no meio; verificar época e fencing |
| Ponta a ponta | 3 máquinas reais, uma semana, contando `invalid_grant` |

O aparato existente é reaproveitável e já está no repositório:
[`credential-probe/`](../briefing/scripts/credential-probe/) (captor local que responde 400 ou 401,
sem falar com a Anthropic) e [`auth-doors-probe/`](../briefing/scripts/auth-doors-probe/).

**Antes de qualquer push:** `go vet` · `staticcheck` · `go test -race` · `gitleaks` · `opengrep` ·
`trivy` na imagem, se houver. Havendo workflow de CI, reproduzir com `act` antes — mirrorando o
**ambiente** do runner (checkout limpo, sem `node_modules`, sem `.env` local), não só o comando.
