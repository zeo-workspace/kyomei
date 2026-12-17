# Relatório 6 — Resumo da sessão e brief do projeto próprio

> **Sessão de 2026-08-04.** Documento de transferência: leia este primeiro numa sessão nova.
> **Decisão tomada ao final:** construir uma ferramenta própria, modular, reunindo o melhor de cada
> projeto analisado, com ebuild para Gentoo/Bentoo.
>
> **Revisado numa segunda sessão em 2026-08-04**, que releu este brief em busca de conflitos internos.
> As correções estão marcadas com **[rev.2]** ao longo do texto; a seção 4 foi atualizada para o
> estado real da máquina. Uma segunda rodada, marcada **[rev.3]**, corrigiu dois fatos após o Teste 10.
>
> ⚠️ **Este documento deixou de ser o mais recente.** A mesma sessão produziu:
> - **[Relatório 7](07-catalogo-de-recursos-e-cronograma.md)** — 98 recursos catalogados e o cronograma
>   em 6 fases. Contém um **requisito novo**: o pool de contas passa a ser usado por várias pessoas, o
>   que invalida a decisão "sem proxy" da seção 3.1 abaixo.
> - **[Relatório 8](08-anatomia-da-credencial-e-arquiteturas.md)** — como a credencial funciona por
>   dentro, e as duas arquiteturas possíveis para equipe.
>
> Comece pelo [índice](README.md).

---

## 1. O que foi feito nesta sessão

Partindo de "quero usar várias contas do Claude Code sem parar para logar, e escolher a conta dentro do
VSCode", a sessão percorreu:

1. **Levantamento** de 10 projetos existentes → [Relatório 1](01-comparativo-inicial.md)
2. **Dossiê profundo** (issues, PRs, comentários, risco de banimento, ecossistema VSCode) →
   [Relatório 2](02-dossie-aprofundado.md)
3. **Matriz de recursos** de 10 projetos × 22 dimensões → [Relatório 3](03-matriz-de-recursos.md)
   e a [página visual](https://claude.ai/code/artifact/115530df-8b4e-4d99-867d-f1cd3ed1bb3d)
4. **Viabilidade no VSCode**, com incidente e correções → [Relatório 4](04-viabilidade-vscode.md)
5. **Nove ferramentas testadas com execução real** → [Relatório 5](05-testes-empiricos.md)

---

## 2. Conclusões que valem como base para o novo projeto

### 2.1 Fatos verificados (não opinião)

| Fato | Como foi verificado |
|---|---|
| A troca de conta **pega numa sessão viva do VSCode**, sem reload | testado pelo usuário no painel |
| Credencial e identidade são **arquivos separados** — `.credentials.json` prova, `.claude.json` (`oauthAccount`) diz quem | teste com `CLAUDE_CONFIG_DIR` isolado: só a credencial dá `email=null` |
| A extensão do VSCode **ignora `CLAUDE_CONFIG_DIR`** | issue #30538, com análise de causa raiz no `extension.js` |
| `claude auth logout` **revoga** a família de tokens; login novo **não** | incidente + verificação após mintar grant novo |
| Refresh tokens **rotacionam e são de uso único** | 3 fontes independentes + incidente próprio |
| `.credentials.json` guarda `mcpOAuth` junto com `claudeAiOauth` | inspeção estrutural; 7 servidores na máquina |
| ~~Proxy via `ANTHROPIC_BASE_URL` **desabilita busca de ferramentas MCP e Remote Control**~~ · **[rev.3] parcialmente errado**, ver 2.1.1 | documentação oficial |
| Anthropic **documenta** rodar várias contas (`CLAUDE_CONFIG_DIR`) e proxies locais com injeção de credencial | documentação oficial |
| Não há cláusula proibindo múltiplas contas próprias | leitura direta dos termos |
| Banimentos documentados envolvem **compartilhamento entre pessoas + VPS**, não uso individual | issues do claude-relay-service |

### 2.1.1 [rev.3] Correção: proxy e MCP

O fato riscado acima juntava duas coisas com destinos diferentes. Testado empiricamente
([R5, Teste 10](05-testes-empiricos.md)):

| Sob `ANTHROPIC_BASE_URL` customizada | Situação real |
|---|---|
| **Busca de ferramentas MCP** | desligada **por padrão**, volta com `ENABLE_TOOL_SEARCH=true` — desde que o proxy encaminhe os blocos `tool_reference` sem modificar |
| **Remote Control** | desativado desde a v2.1.196, **sem variável de escape** |

Medição: com 60 ferramentas MCP e a variável ligada, foram enviadas **10 ferramentas em vez de 81**, e o
corpo caiu de 116.970 para 73.048 bytes — comportamento idêntico ao de uma conexão direta.

**O que muda para a decisão:** o argumento "proxy mata o MCP" cai. Sobra o argumento de latência, que é
suficiente para uso individual — e o custo real de um proxy passa a ser o **Remote Control**.

### 2.2 Latências medidas

| Rota | Média | Overhead |
|---|---|---|
| Direto | 5047 ms | — |
| better-ccflare | 5124 ms | +1,5% |
| clankermux | 5236 ms | +3,7% |
| teamclaude (Node) | 5581 ms | +5% |
| CC-Router | 6041 ms | +14% |
| tcr com `sessionAffinity` | 6150 ms | +16% |
| tcr padrão (round-robin) | 9063 ms | **+71%** |

**Lição:** rotação por requisição sem afinidade de sessão destrói o cache de prompt e custa caro.

---

## 3. Brief do projeto próprio

### 3.1 Decisão de arquitetura recomendada

**Núcleo de troca de credencial, não proxy.** Motivos, todos medidos nesta sessão:
- Proxy custa de 1,5% a 71% de latência.
- Proxy com `ANTHROPIC_BASE_URL` **desabilita a busca de ferramentas MCP** — inviável para quem tem 7
  servidores configurados.
- Proxy introduz fingerprint TLS próprio (o teamclaude abriu mão do fingerprint exato do Claude Code).
- Troca de credencial **funciona em sessão viva**, o que era a única vantagem estrutural do proxy.

**Modular, com o núcleo separado das superfícies:**

```
core        →  vault, troca, renovação, leitura de quota, locks
  ├ cli     →  comandos + saída JSON versionada
  ├ tui     →  dashboard interativo
  ├ mcp     →  servidor stdio: list/which/switch/delegate
  └ daemon  →  supervisor com lock de instância única + feed status.json
```

### 3.2 O melhor de cada um — o que copiar

| De | Recurso | Por quê |
|---|---|---|
| **claude-swap** | Protocolo de lock compatível com o do Claude Code (`.oauth_refresh.lock`, `.claude.lock`, `.claude.json.lock`, na mesma ordem) | única defesa real contra corrida com sessão viva |
| **claude-swap** | Renovação de contas **ociosas** | sem isso, contas paradas têm o refresh token revogado pela Anthropic |
| **claude-swap** | Política de polling medida (~28–30 req/h por token, backoff AIMD, jitter) | o endpoint `/api/oauth/usage` é throttlado |
| **claude-swap** | Quarentena de conta com refresh token morto | falha explícita em vez de silenciosa |
| **claude-swap** | Projeção semanal: `expectedPct`, `aheadOfPace`, `projectedExhaustionAt`, `willLastToReset` | decisão informada, não só percentual |
| **caam** | **Shallow profiles**: `$HOME` onde só os arquivos de auth são reais, resto em symlink | contas paralelas sem duplicar `.gitconfig`, `.ssh`, histórico — ⚠️ **[rev.2] somente CLI**, ver 3.2.1 |
| **caam** | Detecção do perfil ativo por **hash de conteúdo** — **[rev.2]** do subobjeto `.claude.json → oauthAccount`, **não** do arquivo inteiro | elimina arquivo de estado que dessincroniza |
| **caam** | Interface `robot` + `--json` global (stdout=dado, stderr=diagnóstico) | contrato para agentes |
| **claude-code-profiles** | Arquivo `.claude-profile` **commitável** no repo | conta segue a pasta; time herda |
| **ccs** | **Detecção de ban** parseando o erro do upstream, com auto-pause | único que trata risco como engenharia |
| **teamclaude** | Quota por **família de modelo** (Fable/Sonnet/Opus separados) | conta esgotada num modelo ainda serve outros |
| **teamclaude** | Storm control: concorrência começa em 1 e sobe após troca | evita derrubar a conta nova com rebanho |
| **better-ccflare** | Keepalive que **abre nova janela de 5h** assim que a anterior reseta | recupera quota que seria perdida |
| **better-ccflare** | Estratégias nomeadas e trocáveis ao vivo | `session`, `least-used`, `session-affinity`, `session-drain-soonest` |
| **clauth** | **Servidor MCP com `delegate`** | usar a quota de outra conta **de dentro da sessão**, sem trocar nada — o recurso mais valioso do levantamento |
| **clauth** | JSON `schema: 1` rico (`auth_status`, `stale`, `windows`, `next_refresh_at`) | melhor contrato para UI externa |
| **clauth** | Daemon com lock de instância única + `status.json` atômico | supervisão de verdade |
| **CC-Router** | Descoberta de modelos ao vivo | evita lista hardcoded que apodrece |

### 3.2.1 [rev.2] Isolamento por ambiente serve só à CLI

Os dois recursos acima que dependem de **isolar o ambiente do processo** — os shallow profiles do caam
(troca de `$HOME`) e qualquer variante com `CLAUDE_CONFIG_DIR` — **não atendem ao caso de uso que
originou este projeto**, que é escolher a conta dentro do VSCode.

Motivo, encadeando dois fatos já verificados na seção 2.1:

- a extensão do VSCode **ignora `CLAUDE_CONFIG_DIR`** (issue #30538);
- o `$HOME` que a extensão enxerga é o do processo do VSCode, que não varia por sessão.

Consequência prática para o desenho: **o núcleo não pode se apoiar em ambiente isolado.** Ele tem de
agir sobre os arquivos que o processo já vai ler — `~/.claude/.credentials.json` e `~/.claude.json` —
que é justamente o que torna a troca visível numa sessão viva. Perfis por ambiente continuam válidos,
mas como recurso **exclusivo da superfície CLI**, e devem ser documentados assim para não gerar
expectativa de funcionar no editor.

### 3.2.2 [rev.2] A sequência atômica da troca

Os anti-padrões 1 e 3 (abaixo) descrevem, juntos, uma janela de corrida que o texto original não
fechava: entre **ler** a credencial e **escrevê-la**, a sessão viva pode ter rotacionado o refresh
token — e como esses tokens são de uso único, gravar um snapshot velho **invalida o novo**.

A troca precisa, portanto, desta ordem literal:

```
1. adquirir os locks, na ordem do Claude Code:
     .oauth_refresh.lock → .claude.lock → .claude.json.lock
2. RELER a credencial viva do disco          ← nunca usar snapshot em memória
3. arquivar o perfil que sai, a partir dessa leitura
4. merge por chave: substituir claudeAiOauth, PRESERVAR mcpOAuth
5. escrever em arquivo temporário no MESMO diretório
6. fsync
7. rename() sobre o original                 ← atômico; sem isso, um processo morto
                                                no meio deixa credencial truncada
8. soltar os locks na ordem inversa
```

O passo 7 é o que falta quando se pensa só em "fazer merge": sem `rename()`, uma interrupção entre a
abertura e o fim da escrita destrói a credencial em vez de simplesmente falhar.

A mesma regra vale para a **renovação de contas ociosas** (recurso do claude-swap, seção 3.2): renovar
rotaciona o refresh token da conta parada, logo o perfil arquivado precisa ser **reescrito** ao fim da
renovação, ou o cofre passa a guardar um token já morto.

### 3.3 Anti-padrões — o que NÃO fazer

1. **Nunca substituir `.credentials.json` por inteiro.** Ele guarda `mcpOAuth` junto com a conta.
   Faça merge por chave. Torne isso um **teste automatizado** — mas comparando **presença**, não bytes:
   ```bash
   jq -S '.mcpOAuth | keys' ~/.claude/.credentials.json    # mesmas chaves antes e depois
   ```
   **[rev.3]** A versão anterior deste anti-padrão mandava comparar o `sha256sum` do bloco inteiro.
   **Isso dá falso positivo:** tokens MCP renovam sozinhos — os quatro servidores Cloudflare desta
   máquina têm TTL de 1 hora — e o hash muda sem que nada de errado tenha acontecido. Foi observado ao
   vivo: `786d3c8f…` → `664fc713…` sem nenhuma troca de conta no intervalo.

   | Observação | Diagnóstico |
   |---|---|
   | mesmas chaves, valores diferentes | **saudável** (renovação natural) |
   | chave ausente | **dano** — foi o que o `logout` causou |
   | chave presente sem `refreshToken` | **dano parcial** |

   O `sha256sum` continua servindo como verificação rápida, com as duas leituras a segundos uma da
   outra. Como teste automatizado, use as chaves.
2. **Nunca chamar `claude auth logout`** — revoga a família de tokens.
3. **Nunca confiar num snapshot único.** Refresh tokens rotacionam; releia a credencial viva antes de
   arquivar o perfil que está saindo.
4. **Não retornar 5xx no healthcheck quando o pool está vazio** (erro do better-ccflare: 503 com 0
   contas gera laço de reinício em supervisor).
5. **Não usar round-robin sem afinidade de sessão** — custa 71% de latência.
6. **Não exigir navegador quando dá para importar** a credencial existente.
7. **Se usar sessão OAuth com TTL, não faça 10 minutos** — duas tentativas expiraram nesta sessão.
8. **Não usar symlink para `.credentials.json`** — a issue #76561 do Claude Code diz que escritas de
   credencial substituem symlinks.
9. **[rev.2] Não arquivar o `.claude.json` inteiro** — arquive só o subobjeto de identidade.
   Medido nesta máquina: o claude-swap guarda **232 KB por conta** em
   `~/.local/share/claude-swap/configs/`. Só uma fração disso é identidade (`oauthAccount`); o resto é
   histórico de projetos, MRU, estado de UI e preferências.

   O efeito colateral é que **trocar de conta troca junto o seu histórico de trabalho** — algo que
   ninguém pediu e que ninguém percebe até sentir falta de um projeto na lista. Pior: quanto maior o
   arquivo, maior a janela em que uma escrita concorrente da sessão viva pode ser perdida.

   Regra para o núcleo: ler `.claude.json`, trocar **apenas** a chave `oauthAccount`, regravar com o
   mesmo `rename()` atômico da seção 3.2.2. O que não é identidade não é assunto do gerenciador de
   contas.
10. **[rev.2] Não deixar credencial em config de proxy sem redigir.** Encontrados nesta máquina, em
    texto claro, dentro de `teamclaude.json` e `tc-affinity.json`: o par access token + refresh token
    OAuth **das duas contas** (108 chars cada, prefixos `sk-ant-oat01` / `sk-ant-ort01`). Ferramentas
    de proxy gravam isso naturalmente, no diretório de trabalho, sem aviso.

    Se o projeto próprio vier a exportar config, os segredos saem por padrão — e um `export` que
    alguém cola num issue vaza a conta. Cópias para documentação vão redigidas, preservando prefixo e
    comprimento (`sk-ant-ort01…REDACTED…(108 chars)`), que ensina o formato sem expor o valor.

### 3.4 Escolha de linguagem, pensando no ebuild

| Opção | Ebuild | Observação |
|---|---|---|
| **Rust** | `cargo.eclass`, `CRATES=` gerado com `pycargoebuild` | binário único, sem runtime; é o que clauth e tcr usam |
| **Go** | `go-module.eclass`, `EGO_SUM` ou vendor | binário único; é o que caam e cux usam |
| **Python** | `distutils-r1` + PEP517 | mais dependências em runtime; é o que claude-swap usa |

**Recomendação: Rust ou Go.** Binário estático simplifica o ebuild, elimina dependência de runtime e
casa com a natureza do problema (processo curto, muita manipulação de arquivo com lock).

### 3.5 Ebuild — pontos de atenção

- Categoria provável: `app-misc/` ou `dev-util/`.
- `RESTRICT="network-sandbox"` **não** deve ser necessário se as crates/módulos forem vendorizadas.
- O binário precisa de acesso a `~/.claude/` em runtime — nada de instalação com permissões especiais.
- Se houver plugin MCP, instalar o manifesto em local previsível e documentar como registrá-lo.
- Considerar USE flags para as superfícies opcionais: `tui`, `mcp`, `daemon`.
- Usar os agentes do plugin `bentoo-dev` disponíveis na sessão (`ebuild-creator`, `qa-checker`).

---

## 4. Estado da máquina ao fim da sessão

### 4.1 Persistente

| Item | Estado |
|---|---|
| **claude-swap 0.24.1** | instalado via `uv tool` — binários em `~/.local/bin` (**fora do PATH**; rode `uv tool update-shell`, ou chame por caminho absoluto) |
| Cofre do claude-swap | `~/.local/share/claude-swap/` — 2 contas, ambas `ok` |
| Backup de credencial | `~/.claude/.credentials.json.bak-2026-08-04` — **única cópia completa de antes do incidente** |
| `scripts/watch-claude-account.sh` | observador de credencial, shellcheck-limpo, testado |
| Docs 01–06 | neste diretório |
| **[rev.2]** `research/` | material bruto resgatado do scratchpad — ver `research/README.md` |
| **[rev.2]** `cswap-auto.timer` | rotação automática ativa — ver 4.5 |

### 4.2 Efêmero — **[rev.2] resgatado no que importava**

Os ~1,7 GB do scratchpad eram, em quase toda a massa, **clones e builds** (`bcf` 880 MB, `ckm`
698 MB, `ccr` 33 MB, `rust-tools` 21 MB): recuperáveis com um `git clone`, e por isso descartados.

Os 1,3 MB insubstituíveis foram salvos em `research/`: as issues e comentários coletados da API do
GitHub (~630 KB, caros de rebaixar por causa do rate limit), os READMEs e docs dos dez projetos, os
logs dos testes feitos nesta máquina e os configs dos proxies — estes **redigidos**, ver anti-padrão 10.

Os binários compilados (teamclaude, teamclaude-rs, clauth, CC-Router, better-ccflare, clankermux)
**precisarão ser recompilados** se houver nova rodada de medição.

### 4.3 Contas

| Slot | Conta | 5h | 7d | Reset semanal |
|---|---|---|---|---|
| 1 (alias `proton`) | account-a@example.invalid | 3% | **87%** | 6/ago 04:59 |
| 2 (alias `gmail`) | account-b@example.invalid | 3% | 2% | 9/ago 10:59 |

✅ **[rev.2]** Os apelidos estavam trocados em relação aos e-mails e **foram corrigidos**.
Para evitar colisão de nome, o procedimento foi soltar os dois antes de reatribuir:
`cswap alias 1 --unset` → `cswap alias 2 --unset` → `cswap alias 1 proton` → `cswap alias 2 gmail`.

⚠️ A conta 2 tem **3 concessões OAuth extras** mintadas hoje (better-ccflare, clankermux, e uma
expirada). Coexistem sem problema, mas ficam ativas.

### 4.4 Hashes de integridade (inalterados durante toda a sessão)

```
mcpOAuth:      786d3c8f9cbb7161
settings.json: 5eca859774ca59cb…
```

**[rev.2]** Reverificado na segunda sessão, antes e depois de cada operação em conta. O hash completo
do `mcpOAuth` é:

```
786d3c8f9cbb71619d931b0197136f528b546da40529835a30289299948c7890
```

Permaneceu idêntico, com os 7 servidores MCP presentes.

**[rev.3] Mas não use este número como alvo fixo.** Mais tarde na mesma sessão ele virou
`664fc713…` — sem nenhuma troca de conta, apenas pela renovação horária dos tokens da Cloudflare
(`mtime` da credencial às 21:19:08). O invariante do projeto é a **lista de chaves**, não o hash;
ver anti-padrão 1.

### 4.5 [rev.2] Rotação automática — via systemd, não cron

**Esta máquina não tem cron algum** (nenhum `crontab`, `cronie`, `dcron`, `fcron` ou `anacron`). A
linha de crontab sugerida na versão anterior deste documento falha com exit 127. Instalar um daemon de
cron só para isso seria desnecessário: o `systemd --user` já está ativo.

Configuração instalada em `~/.config/systemd/user/`:

| Unit | Papel |
|---|---|
| `cswap-auto.service` | `Type=oneshot`, roda `cswap auto --once --json` |
| `cswap-auto.timer` | `OnUnitActiveSec=5min`, com `RandomizedDelaySec=30` |

Três detalhes que o cron não daria de graça:

- **`SuccessExitStatus=0 2 3`** — o `cswap auto --once` usa o código de saída como resultado
  (0 trocou · 1 erro · 2 nada a fazer · 3 bloqueado). Sem essa linha, o systemd marcaria como falha o
  caso mais comum, que é "nada a fazer".
- **`RandomizedDelaySec=30`** — o endpoint `/api/oauth/usage` é throttlado; o jitter evita que as
  consultas caiam sempre no mesmo segundo.
- **stdout → arquivo, stderr → journal** — um evento JSON por linha em `~/.cswap-auto.log` (dado),
  diagnóstico no journal. É a mesma separação stdout/stderr elogiada no caam, na seção 3.2.

Chamar por **caminho absoluto** (`/home/otaku/.local/bin/cswap`) é obrigatório: o diretório não está
no PATH. Validado com `env -i HOME=… PATH=/usr/bin:/bin` antes de ativar.

⚠️ **`Linger=no`** para este usuário: o timer para no logout e volta no login. Para o caso de uso é
adequado — sem sessão aberta não há consumo a rotacionar, e evita polling ocioso. Operação 24/7 exigiria
`loginctl enable-linger otaku`, que precisa de root.

Desativar: `systemctl --user disable --now cswap-auto.timer`.

---

## 5. Próximos passos sugeridos

1. ✅ **[rev.2] Feito** — rotação automática ligada, mas **via systemd user timer**, não cron. Ver 4.5.
2. ✅ **[rev.2] Feito** — apelidos corrigidos. Ver 4.3.
3. **Iniciar o projeto**: escolher linguagem, montar o núcleo com o teste de invariância do `mcpOAuth`
   como primeiro caso de teste, e só depois as superfícies. **[rev.2]** A linguagem continua **em
   aberto** entre Rust e Go — é o que bloqueia este passo.
4. **Criar o ebuild** com os agentes do `bentoo-dev`.
5. Lembrar da regra global: **`.epic` no `.gitignore` antes de qualquer commit** (já criado neste
   projeto). **[rev.2]** O `.gitignore` também passou a cobrir `research/upstream/` (obra de terceiros)
   e padrões de arquivo de credencial.
6. **[rev.2] Pendência de segurança:** as 3 concessões OAuth extras mintadas em 2026-08-04 para testar
   better-ccflare, clankermux e teamclaude **continuam válidas**. Os arquivos que as continham morreram
   com o scratchpad, mas os grants seguem ativos do lado da Anthropic. Revogá-las é uma tarefa à parte,
   ainda não feita.
