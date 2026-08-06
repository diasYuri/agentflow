# 04 — Cobertura de aceitação, integração e contratos V2

## Prioridade e problema

**P1.** A suíte unitária e race está verde, mas a E2E atual só valida/dry-run do sample V2 e possui uma falha reproduzível de daemon. Ela não prova a execução completa de imports, steps, hooks, outputs, schemas, provider V2, goal ou APIs `/v2`.

## Resultado esperado

Uma matriz de testes determinística deve provar cada contrato V2 sem rede e uma camada opcional deve validar os CLIs reais instalados. Nenhuma entrega V2 pode ser dada como pronta só por validação estática.

## Matriz mínima

| Área | Determinístico obrigatório | Integração opcional |
| --- | --- | --- |
| DSL | imports, ciclo, merge, schemas, outputs, hooks, steps e migração | execução de shell real isolado |
| Runtime | checkpoint, pause/resume, cancelamento e artifacts | daemon real |
| Providers | sessão, stream, retry, schema e fallback V1 | Codex/Claude/Pi/OpenCode instalados |
| Goal | refino, geração, healing e persistência dinâmica | conversa com provider escolhido |
| Canais/API | objectives, plans, mappings, escopo e erros | Slack/web quando configurados |

## Implementação

1. Criar fixtures V2 pequenas e combináveis em `tests/fixtures/` e `samples/workflows/` para imports/steps/hooks/outputs/schema.
2. Adicionar E2E CLI que realmente executa o sample V2 por foreground e daemon usando somente bash/fake provider.
3. Criar uma suite de contrato única para `agentv2.Provider`; todos os adapters devem passar os mesmos casos.
4. Testar handlers daemon e web `/v2` em pares cliente-servidor, incluindo autorização/escopo e paginação.
5. Tornar o E2E do daemon estável antes de expandir a matriz; nenhum skip silencioso.
6. Registrar no CI os comandos determinísticos e separar claramente integrações que exigem binário/credencial.

## Critérios de aceite

- `go test -tags=e2e -v -count=1 -timeout=10m ./tests/e2e/...` fica verde repetidamente.
- Cada recurso listado na matriz possui ao menos um teste que observa seu efeito final (artefato, evento, estado ou resposta), não apenas parsing.
- Falhas esperadas cobrem schema inválido, output incompatível, hook que falha, import cíclico, step inválido, sessão retryable e identidade externa sem mapping.
- Testes não dependem de estado em `~/.agentflow`, rede ou credencial.

## Arquivos prováveis

- `tests/e2e/*`
- `tests/fixtures/*`
- `samples/workflows/*`
- `internal/{core,app,daemon,web,adapters}/**/*_test.go`
- `.github/workflows/*` ou configuração CI equivalente

## Saída requerida

Ao concluir, adicionar um pequeno relatório de comandos verdes à PR e manter os roteiros `90`–`92` atualizados se um flag, evento ou artefato público mudar.
