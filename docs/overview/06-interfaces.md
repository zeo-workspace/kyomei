# 6 · Interfaces

> A CLI é a superfície de referência. TUI, web e GUI são clientes do mesmo contrato JSON.
> **Se um recurso só existe na TUI, ele está no lugar errado.**

## 1. Contrato da CLI

### 1.1 As três regras

1. **`stdout` é dado. `stderr` é diagnóstico.** Sempre, em todo comando. É o que permite
   `kyomei list --json | jq` sem filtrar ruído.
2. **`--json` é global**, e a saída carrega `schemaVersion`. Consumidor que não checa a versão vai
   quebrar; consumidor que checa, degrada com elegância.
3. **O código de saída é resultado, não só erro.**

| Código | Significado |
|---|---|
| `0` | agiu com sucesso |
| `1` | erro |
| `2` | **nada a fazer** — não é falha |
| `3` | bloqueado (lock, quarentena, época perdida) |

> O `2` existe por uma razão operacional concreta: numa unit systemd, sem
> `SuccessExitStatus=0 2`, o caso **mais comum** — "nada a fazer" — seria marcado como falha, e o
> operador aprenderia a ignorar o vermelho.
>
> **E o `3` fica de fora de propósito.** "Bloqueado" não é rotina: lock preso, conta em quarentena ou
> época perdida são exatamente as situações em que alguém precisa olhar. Absolvê-lo no
> `SuccessExitStatus` faria uma quarentena permanente ficar verde para sempre — o mesmo erro que o `2`
> evita, na direção oposta.

### 1.2 Comandos

A coluna da direita é a [fase](07-roteiro.md) em que o comando passa a existir. **Comando sem fase é
comando órfão** — ou entra num roteiro, ou sai daqui.

```
                                                                      fase
kyomei list                     contas, quota, saúde                   0  (quota em 2)
kyomei which                    qual conta está ativa agora            0
kyomei switch <n|alias|email>   troca manual                           0
kyomei alias <n> <nome>         apelido                                0
kyomei import                   importa a credencial existente,        0
                                sem navegador
kyomei renew [<n>|--idle]       renova; --idle cobre as ociosas        1
kyomei suggest                  sugere a troca, NÃO executa            2
kyomei disable|enable <n>       segura a conta fora da rotação         2
kyomei watch                    stream NDJSON de eventos               2
kyomei doctor                   diagnóstico e reparo                   2  (completo em 6, R-73)
kyomei export [<n>...] --out F   arquivo cifrado por senha (argon2id);  3  (manual, adiantado
                                completo = move (a origem para de          em 2026-12-02; o
                                renovar); --access-only = copia crachás    automático é 3.3)
kyomei restore <arquivo>        mescla um export no cofre;             3
                                exit 2 = nada mais novo
kyomei reactivate <n>           conta exportada volta a renovar aqui   3
kyomeid serve                   daemon: coordenador + web local        3  (web em 5; feito
                                                                          2026-12-02 sem web)
kyomei join <url> --name <n>    pede entrada; mostra o código          3  (feito 2026-12-02)
kyomei pull [--watch]           busca e grava o crachá do membro       3  (feito 2026-12-02)
kyomei team pending|list|approve|assign|revoke                         3  (feito 2026-12-02)
kyomei run <n> -- <cmd>         roda um comando como outra conta,      5  (usa a entrega por
                                só naquele terminal                       ANTHROPIC_AUTH_TOKEN)
```

`suggest` merece nota: **sugerir em vez de executar** foi identificado como um dos dois buracos de todo
o levantamento, e é o que mantém o humano na decisão de troca — a defesa que o
[Produto §5](01-produto.md) lista como real.

### 1.3 Forma da saída

```jsonc
{
  "schemaVersion": 1,
  "activeAccountNumber": 1,           // fonte única — não há "active" por conta
  "accounts": [{
    "number": 1, "alias": "proton", "email": "…",
    "authStatus": "valid",            // valid | expiring | expired | invalid_grant
    "poolStatus": "eligible",         // eligible | disabled | quarantined | exported
    "accessOnly": false,              // restaurada de um export --access-only: não renova
    "usageStatus": "ok",              // ok | throttled
    "usage": {
      "fiveHour":  { "pct": 23.0, "resetsAt": "…" },
      "sevenDay":  { "pct": 7.0,  "resetsAt": "…",
                     "expectedPct": 17.6, "aheadOfPace": false,
                     "projectedExhaustionAt": "…", "willLastToReset": true },
      "scoped":    [{ "name": "Fable", "pct": 0.0 }]
    },
    "usageFetchedAt": "…", "usageAgeSeconds": 288.1,   // frescor explícito
    "nextRefreshAt": "…"
  }]
}
```

Três escolhas que valem explicar:

- **Três eixos, não um.** Estavam misturados: `quarantined` vivia em `usageStatus`, mas quarentena é
  consequência de `invalid_grant` — condição de **autenticação**, não de uso. Separados, cada campo
  responde uma pergunta e nunca contradiz o outro:

  | Campo | Pergunta | Quem decide |
  |---|---|---|
  | `authStatus` | a credencial está viva? | o servidor da Anthropic |
  | `poolStatus` | esta conta entra na rotação? | nós — `disabled` é escolha humana, `quarantined` é reação a `invalid_grant` |
  | `usageStatus` | há quota disponível? | a leitura de `/api/oauth/usage` |

- **`activeAccountNumber` é fonte única.** O `active: true` por conta era o mesmo fato escrito duas
  vezes, e duas fontes de verdade divergem no primeiro bug. Quem renderiza tabela compara
  `number == activeAccountNumber`.

- **`usageAgeSeconds` é obrigatório.** Quota é lida com orçamento (I-15), logo é sempre um pouco velha.
  Esconder isso faz a UI mentir com confiança.
- **A projeção semanal** (`expectedPct`, `aheadOfPace`, `projectedExhaustionAt`) é o que transforma um
  percentual em decisão. "75 %" não diz nada; "75 %, adiantado, esgota antes do reset" diz.

### 1.4 Eventos — NDJSON, um por linha

```jsonc
{"event":"switch","ts":"…","trigger":"proactive","from":{…},"to":{…},"dryRun":false}
{"event":"renew","ts":"…","account":1,"outcome":"rotated"}
{"event":"renew-skipped-cas","ts":"…","account":1}     // o CAS do I-11 funcionou
{"event":"renew-skipped-cooldown","ts":"…","account":1}
{"event":"coordinator-start","ts":"…","epoch":8}       // arrancou e incrementou
{"event":"stale-epoch-rejected","ts":"…","seen":7,"current":8}   // cliente recusou um zumbi
{"event":"startup-guard-blocked","ts":"…","mine":7,"seen":8}     // o zumbi se recusou a assumir
{"event":"vault-restore-drill","ts":"…","durationS":412,"ok":true}
{"event":"poll-throttled","ts":"…","retryAfterS":60}
```

**Nunca um segredo neste stream.** Nem redigido — simplesmente não vai.

## 2. Servidor MCP

O recurso mais valioso de todo o levantamento, e o único projeto que o tem é o clauth.

| Ferramenta | O que faz |
|---|---|
| `list` | contas e quota, para o modelo raciocinar sobre elas |
| `which` | conta ativa |
| `switch` | troca de dentro da sessão |
| **`delegate`** | **manda um prompt para outra conta sem trocar nada** |
| `delegate_result` | busca o resultado de uma delegação em background |

`delegate` é o que permite gastar a quota de uma conta ociosa sem interromper a sessão em curso.

## 3. Hooks do Claude Code

O que **consumimos** da plataforma ([Arquitetura §7](02-arquitetura.md)).

```jsonc
{
  "hooks": {
    "StopFailure": [{
      "matcher": "rate_limit|overloaded|authentication_failed|oauth_org_not_allowed|billing_error",
      "hooks": [{ "type": "command", "command": "kyomei-hook stop-failure" }]
    }],
    "SessionStart":  [{ "hooks": [{ "type": "command", "command": "kyomei-hook session-start" }] }],
    "SessionEnd":    [{ "matcher": "logout",
                        "hooks": [{ "type": "command", "command": "kyomei-hook logout-alarm" }] }],
    "ConfigChange":  [{ "hooks": [{ "type": "command", "command": "kyomei-hook config-change" }] }]
  }
}
```

Três limites documentados, que moldam o desenho do `kyomei-hook`:

| Limite | Consequência |
|---|---|
| *"Output and exit code are ignored"* em `StopFailure` e `SessionEnd` | o hook **não decide nada** — só provoca efeito colateral |
| A requisição **já falhou** quando `StopFailure` roda | a troca vale para a **próxima** mensagem. Aceitável: a troca pega em sessão viva |
| `SessionEnd` tem **1,5 s compartilhados** entre todos os seus hooks | o binário precisa ser minúsculo e devolver rápido. Trabalho pesado vai para o daemon, por socket |

⚠️ **`SessionStart` dispara antes ou depois de o Claude Code ler a credencial? Não documentado, não
medido.** Decide se a semeadura pega já na primeira sessão ou só na seguinte. Teste de ~15 min, ainda
pendente.

**A chave `hooks` é do usuário.** Mesclar com a mesma disciplina do `mcpOAuth` (I-1) — nunca
sobrescrever o bloco inteiro.

## 4. Plugin do Claude Code

Um plugin empacota **hooks + servidor MCP + slash commands + skills** num artefato só, instalável por
marketplace. Para 3–10 máquinas, isso troca *"edite seu `settings.json`"* por *"instale o plugin"*.

É o formato de entrega preferencial das superfícies do §2 e §3 — e o que torna a configuração
uniforme entre máquinas sem editar arquivo em cada uma.

## 5. Ordem das superfícies

Decidida, e nesta ordem exata:

```
CLI  →  TUI  →  Web local (servida pelo daemon)  →  Wails
```

| Superfície | Nota |
|---|---|
| **CLI** | a referência. Tudo que existe, existe aqui primeiro |
| **TUI** | `bubbletea`. Dashboard interativo para quem vive no terminal |
| **Web local** | servida pelo daemon em `localhost`. **Não tem toolchain de desktop e funciona igual nos três sistemas** |
| **Wails** | por último. Escolhido em vez de Tauri porque Tauri implicaria backend em Rust |

## 6. Vínculo com o diretório

- `.claude-profile` **commitável** no repositório: a conta segue a pasta, e o time herda a escolha.
- Vínculo diretório → conta na configuração local, para o que não é do time.
- Troca automática no `cd`, via hook de shell — **opcional, e só na CLI**.

> ⚠️ Isolamento por ambiente (`CLAUDE_CONFIG_DIR`, `$HOME` raso) **serve só à CLI**. A extensão do
> VSCode ignora `CLAUDE_CONFIG_DIR` (issue #30538) e enxerga o `$HOME` do processo do editor, que não
> varia por sessão. Documentar assim, para não gerar expectativa de funcionar no editor.
