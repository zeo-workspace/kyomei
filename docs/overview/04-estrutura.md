# 4 · Estrutura do repositório

## 1. Layout

```
kyomei/
├── cmd/
│   ├── kyomei/              CLI — o binário principal
│   ├── kyomeid/             daemon: coordenador + servidor local
│   └── kyomei-hook/         executável minúsculo chamado pelos hooks do Claude Code
│
├── internal/
│   ├── credential/          ⚠️  O NÚCLEO. Ler, mesclar, escrever, travar.
│   │   ├── file.go              leitura e escrita atômica
│   │   ├── merge.go             merge por chave, preservando mcpOAuth
│   │   ├── lock.go              os 3 locks, na ordem do Claude Code
│   │   └── identity.go          o subobjeto oauthAccount de .claude.json
│   ├── vault/               cofre por slot, cifrado · backup e restauração
│   ├── refresh/             renovação: CAS sob trava + fila de persistência
│   ├── quota/               /api/oauth/usage, política AIMD, projeção semanal
│   ├── strategy/            escolha de conta — tabela única, teste de exaustividade
│   ├── coordinator/         época, fencing, guarda de arranque, crachá
│   ├── mesh/                transporte entre nós (Tailscale)
│   ├── sensor/              lê ~/.claude/sessions, ide, hooks recebidos
│   ├── platform/            o que difere entre Linux e Windows
│   └── observability/       slog, otel, redação
│
├── api/
│   └── schema/              contratos JSON versionados — ver Interfaces
│
├── surface/
│   ├── cli/                 comandos e saída
│   ├── tui/                 bubbletea            (USE flag: tui)
│   ├── web/                 servida pelo daemon  (USE flag: daemon)
│   ├── mcp/                 servidor MCP stdio   (USE flag: mcp)
│   └── gui/                 Wails                (USE flag: gui)
│
├── plugin/                  plugin do Claude Code: hooks + MCP + comandos + skills
├── packaging/
│   ├── gentoo/              ebuild
│   ├── systemd/             units --user
│   └── windows/             registro e managed settings
├── docs/
│   ├── overview/            estes documentos
│   └── briefing/            a investigação que os produziu
└── testdata/                credenciais sintéticas para os testes
```

> **Nota sobre `vault/` e `coordinator/`.** O cofre é **local à máquina designada** e não se replica;
> o que sai dela é o backup cifrado, fora de banda ([I-19](05-invariantes.md)). O `coordinator/`
> encolheu ao se descartar a eleição: sem lease e sem transferência de estado, sobra época, fencing e
> a guarda de arranque ([Arquitetura §4](02-arquitetura.md)). **Não existe pacote de consenso neste
> layout, e é de propósito.**

## 2. Fronteiras que não se atravessam

| Regra | Motivo |
|---|---|
| **`internal/credential` não conhece rede.** Só arquivo, lock e merge | é o módulo em que um bug destrói a credencial de alguém. Quanto menor a superfície, melhor se testa |
| **`internal/refresh` é o único que renova.** Ninguém mais chama o endpoint de token | há uma única operação irreversível no sistema; ela tem um único dono no código também |
| **`surface/*` não fala com `internal/*` direto** — passa por uma fachada de aplicação | quatro superfícies vão divergir se cada uma reimplementar a decisão |
| **`internal/platform` é o único com `runtime.GOOS`** | o resto do código não deve saber em que sistema está |
| **Nada em `internal/` escreve em `stdout`** | stdout é dado da CLI; diagnóstico vai para stderr |

## 3. Ordem de construção

Reflete o [Roteiro](07-roteiro.md), e não é negociável nas duas primeiras:

```
1. internal/credential   ← primeiro, com o teste de invariância antes do código
2. internal/vault
3. internal/refresh
4. internal/quota + internal/strategy
5. internal/coordinator + internal/mesh
6. surface/*             ← CLI primeiro, sempre; as outras consomem o que ela expõe
```

**A CLI é a superfície de referência.** TUI, web e GUI são clientes do mesmo contrato JSON; se algo só
existe na TUI, está no lugar errado.

## 4. Convenções

- **Tudo escrito em inglês**: código, comentários, identificadores, mensagens de erro, commits,
  README do repositório. Estes documentos de direção e o briefing são a exceção deliberada, por
  continuidade com os 15 relatórios.
- Um pacote, uma responsabilidade. Se o nome precisa de "e", são dois pacotes.
- Erro de pacote público é tipado, não `errors.New` solto — quem chama precisa poder distinguir
  "conta em quarentena" de "rede caiu".
- `testdata/` nunca contém credencial real. Os tokens sintéticos seguem o formato
  (`sk-ant-oat01-` + 95 caracteres) para que validação de formato veja o que espera.
- **`.epic` no `.gitignore` antes do primeiro commit.**
- **O repositório se chama `kyomei`.** O diretório de trabalho atual (`vibe-proxy`) é anterior à
  decisão de arquitetura, e *proxy* é exatamente o que **não** foi escolhido
  ([Arquitetura §1](02-arquitetura.md)). Renomear na criação do repo, antes que o nome errado entre em
  import path, README e URL.
