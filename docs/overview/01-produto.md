# 1 · Produto

## 1. O problema, em três fatos

**Fato 1 — o refresh token é de uso único.** A Anthropic rotaciona o *refresh token* a cada uso:
renovar consome o atual e emite outro. Verificado por três fontes independentes e por incidente próprio
([R7 §1.1](../briefing/07-catalogo-de-recursos-e-cronograma.md)).

**Fato 2 — logo, duas cópias da mesma credencial se matam.**

```
Ana e Bruno, mesma conta, máquinas diferentes.
t0   ambos com o refresh token R1
t1   Ana renova   → Ana fica com R2 (vivo), Bruno com R1 (morto)
t2   Bruno renova → R1 já foi consumido → invalid_grant, a conta cai
```

Não é corrida rara: é o protocolo funcionando como projetado. A frequência é a da renovação, a cada
5–8 h por máquina. **O pool se autodestrói em dias**, sem que ninguém erre nada.

**Fato 3 — o lock de arquivo não atravessa máquinas.** É a defesa que funciona para dois processos no
mesmo sistema de arquivos, e exatamente nada entre computadores diferentes.

> **Portanto:** compartilhar assinaturas entre pessoas exige um serviço de coordenação. Não é
> preferência de arquitetura — é a única saída para o fato 1.

## 2. A solução, e a assimetria que a torna possível

Só o *refresh token* é de uso único. O *access token* **não rotaciona** e vale 5–8 h.

Isso permite dividir o segredo em dois pedaços com destinos diferentes:

```
coordenador  guarda o refresh token        ← o que rotaciona, nunca sai daqui
cliente      recebe só o access token      ← o que não rotaciona, vida curta
```

**As máquinas ficam estruturalmente incapazes de se destruir**, porque nunca recebem o objeto
destrutível. É isso que chamamos de **chaveiro** — em oposição ao **porteiro** (relay), em que ninguém
tem credencial e todo o tráfego passa pelo servidor.

Três medições sustentam o chaveiro:

| Pergunta | Resposta | Onde |
|---|---|---|
| O Claude Code aceita credencial **sem** `refreshToken`? | ✅ sim, e não tenta renovar | [R9](../briefing/09-experimento-da-credencial-sem-refresh-token.md) |
| A Anthropic **de verdade** aceita esse crachá? | ✅ sim, contra `api.anthropic.com` | [R15 §2.4](../briefing/15-as-tres-portas-medidas.md) |
| Uma credencial serve **duas origens simultâneas**? | ✅ sim, 22/22 disparos, sobreposição medida | [R15 §4](../briefing/15-as-tres-portas-medidas.md) |

## 3. Para quem

**3 pessoas hoje, menos de 10 adiante.** Esse número não muda *o que* precisa existir — muda o
tamanho. Identidade para dez pessoas conhecidas cabe num arquivo versionado; não justifica LDAP nem
banco de usuários ([R7 §7](../briefing/07-catalogo-de-recursos-e-cronograma.md)).

Cada pessoa na sua máquina. **Linux e Windows 11 nativo** — não WSL2. macOS está fora de escopo, porque
lá a credencial vive no Keychain e o formato de arquivo não se aplica
([R14 §3](../briefing/14-superficies-nativas-do-claude-code.md)).

## 4. O que o produto faz

Em ordem de valor, não de implementação:

1. **Não perde contas.** Renova as ociosas antes que o refresh token apodreça; põe em quarentena a que
   deu `invalid_grant` em vez de falhar em silêncio.
2. **Decide com informação.** Lê quota das N contas, projeta o consumo semanal, e **sugere** a troca —
   sem executá-la sozinha.
3. **Troca sem interromper.** A troca pega em sessão viva do VSCode, sem reload
   ([R4](../briefing/04-viabilidade-vscode.md)).
4. **Coordena a equipe.** Uma máquina designada detém os refresh tokens; os clientes recebem crachás —
   e os recebem **de novo antes de vencerem**, porque o Claude Code não tem timer e não renova sozinho
   ([R11](../briefing/11-sessao-longa-e-a-margem-de-renovacao.md), [I-18](05-invariantes.md)).
5. **Revoga uma pessoa** sem derrubar as demais.
6. **Se expõe à sessão.** Servidor MCP com `delegate`: usar a quota de outra conta de dentro da
   sessão, sem trocar nada — o recurso mais valioso de todo o levantamento
   ([R7 §2 G](../briefing/07-catalogo-de-recursos-e-cronograma.md), R-63).

## 5. O que o produto **não** faz

Decidido aqui para não virar discussão a cada fase
([R7 §5](../briefing/07-catalogo-de-recursos-e-cronograma.md)).

| Não fazer | Por quê |
|---|---|
| Rotação de IP de saída, proxy residencial | O propósito é parecer outra pessoa. Não reduz risco — muda a violação de *compartilhar* para *ocultar* |
| Falsificar Device ID, fingerprint TLS ou versão de cliente | Mesmo motivo. E o inverso é o correto: **manter a telemetria ligada** deixa o tráfego menos anômalo |
| MITM sobre o Claude Desktop | Superfície grande, benefício pequeno |
| **Troca de conta** autônoma, sem humano na decisão | É o único padrão presente em **todos** os desfechos ruins documentados. Note o recorte: **renovar** é automático e 24/7 (é o item 1 do §4) — o que exige humano é **decidir trocar de conta**. Ver [Glossário: rotação](08-glossario.md) |
| Revenda, cobrança, ou pool fora da equipe | Consumer Terms §3.2, explícito |
| Histórico de conteúdo de prompt | O antimodelo é o ccflare: transcrições completas em SQLite sem autenticação. Auditoria propaga **metadado**, nunca conteúdo |

## 6. Postura de risco

Registrado uma vez, com honestidade, e não repetido adiante.

- **Consumer Terms §2:** *"You may not share your Account login information, Anthropic API key, or
  Account credentials with anyone else."* Compartilhar assinatura entre pessoas está fora dos termos.
- **19 casos de banimento** levantados no campo. O eixo que separa quem caiu de quem sobreviveu **não é
  infraestrutura nem fingerprint — é quantas pessoas por conta.** Um caso tinha as quatro defesas
  ligadas, conta própria, banda residencial, menos de US$ 10 de consumo, e caiu no dia em que a segunda
  pessoa entrou. Recuperação documentada: uma apelação, negada.
  [R13 §1](../briefing/13-achados-da-comunidade.md)
- **A configuração de menor risco para três pessoas é três assinaturas, uma por pessoa.** Nesse mundo o
  kyōmei continua valendo: vira a ferramenta com que cada pessoa rotaciona entre as **próprias** contas
  — sem coordenador, sem nenhuma das lacunas de equipe (F-1 a F-5), risco baixo.

**A decisão é do dono das assinaturas, e foi tomada com esse dado à vista.** O que este projeto faz é
construir o pedido e ser explícito sobre o que não constrói (§5).

**O que reduz risco de verdade, e está no roteiro:** uniformizar a versão de cliente entre as máquinas
(managed settings), detectar ban cedo e pausar, avisar sobre sessão concorrente, e manter a decisão de
troca com um humano.

## 7. Critério de sucesso

O produto está pronto para uso interno quando:

1. **Fase 0** — 100 trocas em laço, com sessão do Claude Code aberta, e o invariante do `mcpOAuth`
   intacto: mesmas chaves **e** nenhum valor vazio.
2. **Fase 2** — supera o `claude-swap` para uso individual. Se a equipe não for adiante, é aqui que se
   para, e o projeto ainda valeu.
3. **Fase 3** — três máquinas, uma semana, **zero `invalid_grant`**. É a prova de que o fato 2 foi
   neutralizado.
4. Uma pessoa perde o acesso em menos de 8 h **sem que as demais sejam afetadas** — o limite é a vida
   de um crachá já entregue; a emissão de novos para de valer na hora.

### 7.1 O que ainda não é critério

Honestidade sobre o que este documento **não** fixa. Nenhum destes bloqueia a fase 0, mas todos
precisam de número antes de "pronto para a equipe":

| Em aberto | Por que importa |
|---|---|
| Orçamento de latência da troca | "pega em sessão viva" é qualitativo. Sem teto, a troca pode ficar lenta sem reprovar em nada |
| Migração do formato do cofre | o formato vai mudar entre fases; sem política, uma atualização vira perda de credencial |
| Frequência e retenção do backup do cofre | o *prazo* já está fixado em 8 h ([I-19](05-invariantes.md)); falta dizer de quanto em quanto tempo se copia e por quanto tempo se guarda |
