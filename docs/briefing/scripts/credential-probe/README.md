# credential-probe — o Claude Code aceita crachá sem documento?

Responde a pergunta que a [seção 6 do relatório 8](../../08-anatomia-da-credencial-e-arquiteturas.md)
deixou em aberto: um `.credentials.json` pode conter **apenas access token**, sem **refresh token**, e
ainda funcionar?

A pergunta decide a arquitetura de equipe. O desenho do **chaveiro** só existe se a resposta for sim: o
servidor guarda todos os refresh tokens e entrega apenas access tokens de vida curta, de modo que
nenhuma máquina consiga queimar um refresh token de uso único que outra máquina também tenha.

**Resposta, medida em 2026-08-06, Claude Code 2.1.223: sim — e o campo precisa estar ausente, não falso.**

## Resultados

| # | `refreshToken` | access token | API respondeu | requisições | credencial depois | desfecho |
|---|---|---|---|---|---|---|
| 01 | ausente | válido, +30 d | 400 | 2 | intacta | ✅ prossegue |
| 02a–d | ausente | +60/+15/+5/+1 min | 400 | 2 | intacta | ✅ prossegue, sem efeito de margem |
| 03 | ausente | vencido | 400 | 2 | intacta | ✅ prossegue mesmo assim |
| 04 | ausente | válido | **401** | 2 | intacta | ✅ reporta falha de auth, sem dano |
| 05 | **sentinela (inválido)** | vencido | 400 | **0** | **apagada** | ❌ ver abaixo |
| 06 | presente | válido, +30 d | 400 | 2 | intacta | controle |
| 07 | presente | válido, +30 d | 400 | 2 | intacta | controle, proxy offline |

Toda requisição de todo caso sobrevivente levou **o access token semeado** — verificado por igualdade,
não por sinalizador de presença. Nada foi renovado às escondidas.

### As três hipóteses que o relatório 8 levantou

* **Falhar em silêncio e seguir com o crachá válido** — ✅ é o que acontece. Sem pedido de login, sem
  corrupção, sem nenhuma tentativa proativa de renovação.
* **Pedir login** — não ocorreu. O modo `-p` não renderiza prompt, mas nem o caminho de saída nem a
  mensagem se pareceram com um.
* **Corromper o arquivo** — só no caso 05, e só com refresh token **falso**. Ver abaixo.

### Caso 05 — documento quebrado é pior que documento ausente

Com `refreshToken` inválido presente e access token vencido, o Claude Code recusa-se a enviar a
requisição e reescreve a credencial, zerando três campos:

```
accessToken        33 caracteres  ->  0
expiresAt        <timestamp>      ->  0
refreshToken       34 caracteres  ->  0
scopes, subscriptionType, refreshTokenExpiresAt   inalterados
```

Saída: `Failed to authenticate: OAuth session expired and could not be refreshed`.

**Regra de desenho que decorre disto: o agente local do chaveiro deve omitir `refreshToken` por
completo. Nunca escrever um valor de fachada.** Um valor de fachada faz o Claude Code apagar justamente
o crachá que acabou de ser entregue.

### Achados incidentais

* A tentativa de renovação disca **`platform.claude.com:443`**, observada como alvo de `CONNECT`. Isso
  confirma por observação o que o [relatório 1](../../01-comparativo-inicial.md) trazia apenas da
  documentação.
* Toda execução — inclusive os dois controles — abre exatamente uma conexão para `api.anthropic.com:443`,
  independentemente do estado da credencial. O caso 07 repete o controle com o proxy recusando todo
  CONNECT e chega a desfecho idêntico, o que é o que autoriza subtrair essa conexão como tráfego de
  fundo inerte em vez de lê-la como tentativa de renovação.
* Os erros vão para **stdout**, não stderr. O `stderr` ficou vazio nas dez execuções.

## Por que é seguro

* A credencial é **falsa**, num `CLAUDE_CONFIG_DIR` descartável. A real nunca é lida.
* `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` e `CLAUDE_CODE_OAUTH_TOKEN` são explicitamente removidas a
  cada execução. Qualquer uma delas definida faria o Claude Code pular o OAuth inteiro e transformaria a
  execução num falso positivo silencioso.
* `probe_api.py` compara o header de autorização com o falso semeado e registra só o booleano. Valores de
  header nunca são gravados nem impressos.
* `probe_connect.py` registra apenas o host alvo do `CONNECT`. Nunca termina TLS, e drena os headers da
  requisição sem lê-los.
* A credencial é comparada por **lista de chaves e comprimento dos valores**, nunca por hash do conteúdo
  — token renovado é saúde, chave ausente é dano.
* Só o caso 05 alcança a rede, por desenho: ele precisa de um `invalid_grant` real. Uma requisição, com
  um token que nunca foi válido.

## Como rodar

```bash
./run_probe.sh [diretorio_de_saida]        # os dez casos, ~3 min
PROBE_ONLY=05-sentinel ./run_probe.sh      # um caso só, para iterar
```

Cada caso escreve `<nome>.api.ndjson`, `<nome>.connect.ndjson`, `<nome>.stdout`, `<nome>.stderr`, e uma
linha em `summary.ndjson`.

## Sessão longa — `long_session_probe.sh`

O `run_probe.sh` dirige `claude -p`, que vive segundos. O `long_session_probe.sh` mantém sessões
interativas vivas por horas sob pty e observa o que o cliente faz sozinho. Resultado completo no
[R11](../../11-sessao-longa-e-a-margem-de-renovacao.md); em uma linha:

**Não existe timer de renovação de fundo.** O gatilho é por evento — arranque e requisição — e a margem
são **5 minutos** de vida restante do crachá.

```bash
DURATION=7200 EXPIRES_IN=3600 ./long_session_probe.sh          # sessão ociosa de 2 h
DURATION=1200 EXPIRES_IN=900 PROMPT_AT=1020 ./long_session_probe.sh  # digitar após o vencimento
PROBE_ONLY=margin ./run_probe.sh                               # varredura da margem
```

## O que isto não cobre

* **O prompt interativo de login.** Modo headless não renderiza um; a ausência aqui é evidência, não
  prova.
* **Sessões de dias.** Foram medidas 2 h 15 min. Nada indica um timer de período maior, mas nada o
  exclui.
* **Aceitação do lado do servidor.** A sonda nunca valida token real contra a Anthropic. Ela mostra que o
  cliente aceita enviar um crachá vencido — o servidor continua recusando, então o agente do chaveiro
  precisa manter o crachá fresco por razão funcional, não por imposição do cliente.

## Relação com o aparato irmão

O [`../tool-search-test/`](../tool-search-test/) está congelado: o `capture_proxy.py` dele sempre
responde 400, porque é o artefato por trás do Teste 10 e o resultado precisa continuar reproduzível.
Este diretório tem servidor de captura próprio justamente para não perturbar aquela restrição — 400 não
é gatilho de renovação, 401 é, e o caso 04 não poderia existir de outro modo.
