# 90 — Roteiro manual via agente: DSL de workflow V2

## Objetivo

Executar manualmente, em ambiente descartável e sem provider externo, todos os fluxos do DSL V2. O agente executor deve registrar comando, saída resumida, run ID, artifacts e eventos observados para cada caso.

## Pré-requisitos

- Binários atuais de `agentflow` e `agentflowd` no `PATH` ou caminhos explícitos.
- Diretório temporário novo para `HOME`, `AGENTFLOW_HOME` e workspace; nunca usar o estado real do usuário.
- Shell disponível para nós `bash`.
- Daemon funcional após o item 01.

## Preparação

1. Criar workspace e home temporários curtos para respeitar o limite de socket Unix no macOS.
2. Exportar `HOME` e `AGENTFLOW_HOME` para esse home apenas no processo de teste.
3. Copiar os YAMLs para o workspace temporário; não executar samples diretamente no repositório.
4. Iniciar o daemon e confirmar `agentflow daemon status` antes dos casos de daemon.

## Casos obrigatórios

| ID | Fluxo | Ação | Evidência de aprovação |
| --- | --- | --- | --- |
| DSL-01 | validação V2 | `agentflow validate v2-intro.yaml` | workflow válido |
| DSL-02 | dry-run e inputs | `agentflow dry-run ... --input name=Ana` | input resolvido e plano V2 |
| DSL-03 | hook + output | executar `v2-intro` em foreground | hook events; `artifacts/workflow/outputs.json` com mensagem correta |
| DSL-04 | step simples | executar `v2-steps.yaml` | nó expandido `hello`, saída `Hello World` |
| DSL-05 | step com dependência | fixture do item 03 | evento/ordem prova `prepare` antes das raízes expandidas |
| DSL-06 | imports e merge | fixture com duas importações | inputs/steps/hooks/nodes conforme regra documentada |
| DSL-07 | ciclo de imports | fixture cíclica | erro legível com a cadeia do ciclo |
| DSL-08 | schema de input | valor válido e inválido | válido executa; inválido falha antes de criar execução útil |
| DSL-09 | schema/output | output compatível e incompatível | artefato no caso válido; falha localizada no inválido |
| DSL-10 | hooks de falha | nó/hook que falha | `after_failure` e `after_run`; stdout/stderr/result artifacts mascarados |
| DSL-11 | migration | migrar fixture V1 e validar resultado | `version: "2"`, mesmo grafo e comportamento V1 preservado |
| DSL-12 | daemon | executar DSL-03 pelo daemon | mesmo status, eventos e artifacts do foreground |

## Registro do agente

Para cada caso, gravar em relatório: versão/binário, OS, comando, código de saída, run ID, status, paths de artifact, eventos relevantes e resultado. Anexar somente conteúdo sem segredos; se houver dado sensível na fixture, confirmar `[REDACTED]`.

## Condição de reprovação

Qualquer diferença semântica entre foreground e daemon, hook duplicado em resume, output não persistido, execução fora da ordem ou vazamento de segredo reprova V2.
