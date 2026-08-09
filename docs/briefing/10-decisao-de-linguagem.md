# Relatório 10 — Go ou Rust, derivado dos 98 recursos

> **Data:** 2026-08-06 · Fecha a decisão 1 da [seção 6 do R7](07-catalogo-de-recursos-e-cronograma.md),
> que bloqueia a fase 0. Deriva do catálogo do [R7 §2](07-catalogo-de-recursos-e-cronograma.md) e das
> linguagens levantadas no [R3 §4](03-matriz-de-recursos.md).
> **Requisito desta sessão:** equipe de **3 pessoas hoje, menos de 10** adiante.

---

## 1. Método: por que o campo não decide

Linguagem dos 13 projetos catalogados:

| Linguagem | Projetos |
|---|---|
| **Node / TS / Bun** | 8 — ccs, teamclaude, better-ccflare, ccflare, CC-Router, CRS, CliGate, clankermux |
| Python | 1 — claude-swap |
| Go | 1 — caam |
| Shell | 1 — claude-code-profiles |
| **Rust** | 1 — `tcr` (porte do teamclaude) |

**Ninguém escolheu Go nem Rust de origem.** O campo escolheu JavaScript, já descartado no
[R6 §3.4](06-handoff-e-brief-do-projeto.md). Logo o comparativo não pode ser por popularidade nem por
"de quem copiar" — tem que ser **derivado da demanda técnica dos 98 recursos**.

Único sinal do campo sobre Rust: o `tcr` reimplementa um projeto Node e saiu **com menos escopo** — o
[R5](05-testes-empiricos.md) registra que ele não expõe endpoint de controle, que o original tem. Sinal
fraco, mas é o que existe.

## 2. A maioria dos recursos é indiferente

Agrupando os 98 por aquilo que de fato exigem de uma linguagem:

| Grupo | Recursos | Exigência | Go | Rust |
|---|---|---|---|---|
| A · Troca | R-01…R-08 | reescrever arquivo, variáveis de ambiente | = | = |
| B · Cofre | R-09…R-17 | `flock`, escrita atômica, AES-GCM, Argon2id, PKCE | = | **+** `zeroize` |
| C · Renovação | R-18…R-23 | HTTP com timeout, **coalescência de renovações** | **++** | − |
| D · Rotação | R-24…R-38 | máquina de estados com muitos casos | − | **++** |
| E · Quota/obs. | R-39…R-47 | polling AIMD, logs estruturados | **+** | = |
| F · Seleção | R-48…R-54 | nada de especial | = | = |
| G · Interfaces | R-55…R-67 | TUI, REST/SSE, **MCP**, dashboard embutido | **+** | = |
| H · Serviço | R-68…R-75 | daemon, SQLite/Postgres, ARM64, **distribuir binário** | **++** | − |
| I · Equipe | R-76…R-84 | JWT, quota por pessoa, cofre no servidor | = | **+** |
| J · Risco | R-85…R-90 | parsear erro do upstream, SOCKS5 | = | = |
| K · Amplitude | R-91…R-98 | tradução de protocolo | = | = |

**Sete dos onze grupos empatam.** A decisão vive em quatro.

## 3. Os quatro que decidem

### C · Coalescência de renovações (R-20) — ~~Go, com folga~~ · **[rev.6] a folga não existe**

~~`golang.org/x/sync/singleflight` é literalmente a primitiva que R-20 descreve: N chamadas concorrentes
para a mesma chave colapsam em uma execução. Em Rust não há equivalente estabelecido — escreve-se à mão
sobre `tokio` mais um mapa concorrente.~~

R-20 não é enfeite: é o mecanismo que impede duas renovações simultâneas de queimarem o mesmo refresh
token de uso único, que é o problema central do [R7 §1.1](07-catalogo-de-recursos-e-cronograma.md).

> **[rev.6] · 2026-08-07 — o argumento estava incompleto.** `singleflight` colapsa apenas chamadas que
> **se sobrepõem no tempo**. É exatamente o que o teamclaude implementa — e ele **ainda assim falha**: o
> corpo do PR #139 declara que os 401 de requisições em voo chegam **escalonados**, depois de o líder ter
> limpado a promessa, e cada retardatário força a própria renovação. **N 401 obsoletos → N rotações.**
>
> O padrão correto, que o **tcr (Rust)** implementa e quatro projetos convergiram para ele, exige um
> **compare-and-swap sob a trava**: tirar um snapshot do access token antes de travar e **re-comparar
> depois de adquirir**, para que um seguidor veja o token novo e **pule a chamada upstream inteira**.
> `singleflight` tem `Forget()`, **não tem CAS**.
>
> A receita em Go passa a ser `sync.Mutex` por conta + snapshot + CAS + cooldown curto auto-expirante —
> mais uma **fila de persistência separada** (teamclaude PR #96: coalescer o refresh não basta, a escrita
> do resultado precisa da própria serialização). Detalhes em
> [R13 §4](13-achados-da-comunidade.md).
>
> **A decisão por Go não se inverte** — os grupos H (distribuir binário), B/I e E seguem de pé, e
> `modernc.org/sqlite` em Go puro é o que viabiliza `GOOS=windows go build` sem toolchain cruzada
> (confirmado no caam, [R13 §8.4](13-achados-da-comunidade.md)). **Mas este grupo deixa de ser vantagem
> e passa a ser empate**: os dois lados precisam escrever o mesmo padrão à mão.

### H · Distribuir o binário — Go, e o peso subiu com o requisito de equipe

São 3 pessoas indo para menos de 10, cada uma na sua máquina. Alguém compila para todas:

| | Go | Rust |
|---|---|---|
| Compilação cruzada | `GOOS=linux GOARCH=arm64 go build`, de qualquer host, sem instalar nada | `rustup target add` + linker por alvo |
| Estático de verdade | padrão | exige `musl` e cuidado extra |
| SQLite sem C (R-46) | `modernc.org/sqlite`, Go puro | `rusqlite` com C embutido ou do sistema |

R-75 (ARM64) deixa de ser refinamento quando alguém da equipe usa outra arquitetura.

### D · Zoológico de estratégias (R-24…R-38) — Rust, com folga

Quinze recursos que são todos variações de máquina de estados: stickiness, circuit breaker, TTL de
cooldown por classe de erro, storm control, combos. `enum` mais `match` exaustivo faz o compilador
apontar o caso esquecido; em Go a estratégia vira string e o caso esquecido aparece em produção.

### B/I · Higiene de memória — Rust, mas menos do que parece

`zeroize` apaga segredo da memória; o coletor de lixo do Go não dá essa garantia.

No **cliente** o argumento é fraco: o access token vai para o disco em texto puro de qualquer jeito — é
o formato que o Claude Code exige, conforme o [R9](09-experimento-da-credencial-sem-refresh-token.md).
No **servidor do chaveiro**, que guarda todos os refresh tokens e nunca os escreve em disco do cliente,
o argumento é real.

## 4. O desempate: onde cada vantagem cai no cronograma

```
Fase 0  Fundação        B, F           empate
Fase 1  Não perder      C ★            Go
Fase 2  Decidir         D (núcleo), E  misto, Go leve
Fase 3  Coordenação     C ★, I, H ★    Go, com a ressalva de memória p/ Rust
Fase 4  Operar          H ★, I, J      Go
Fase 5  Superfícies     G              Go leve
Fase 6  Refinos         D ★★           Rust
```

**As vantagens do Go caem nas fases 1 a 4 — o caminho crítico. A grande vantagem do Rust cai na fase 6**,
que o próprio R7 marca como "sem prazo".

E o que sobra do grupo D nas fases 2 e 3 é a parte simples: R-26 (mais folga), R-27 (reseta antes),
R-32 (limiar de quota). Os monstros de estado — R-29 `smart`, R-30 combos, R-35 circuit breaker, R-36,
R-37 storm control — são todos "só caam" ou "só better-ccflare" e estão no fim da fila.

## 5. O fator local: empacotamento Gentoo

O overlay é mantido nesta máquina, o que torna o custo concreto e recorrente:

| | Go | Rust |
|---|---|---|
| Eclass | `go-module.eclass` | `cargo.eclass` |
| Dependências no ebuild | um tarball de dependências | `CRATES=` enumerando **toda** a árvore transitiva |
| Custo por bump de versão | regenerar um tarball | regenerar centenas de linhas |

## 6. Veredito

**Go.**

Não por gosto e não por ser mais fácil: porque as vantagens dele coincidem com o caminho crítico deste
catálogo, e a vantagem do Rust coincide com a fase que talvez nunca chegue.

**O que inverteria a decisão:** se a arquitetura virasse **porteiro (relay)**. Aí vazão no caminho da
requisição e cofre permanente em memória no servidor passariam a mandar, e os dois pontos fortes do Rust
sairiam da fase 6 para o núcleo. O experimento do [R9](09-experimento-da-credencial-sem-refresh-token.md)
é justamente o que tornou esse cenário improvável.

**Dívida assumida com a escolha:** o grupo D em Go é stringly-typed por natureza. Mitigação barata —
uma tabela única de estratégias com teste de exaustividade, para que acrescentar uma estratégia sem
tratá-la em todos os pontos reprove no CI em vez de em produção.
