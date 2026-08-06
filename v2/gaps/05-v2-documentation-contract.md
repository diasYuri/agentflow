# 05 — Alinhar documentação, comentários e contrato público V2

## Prioridade e problema

**P2.** `docs/workflow-dsl-v2.md` afirma que V2 está totalmente implementado e executado, enquanto comentários do modelo e loader ainda dizem “modeled, not yet executed”. Além de induzir decisões erradas, a documentação atual não deixa claro que provider V2 é restrito ao fluxo `goal`.

## Resultado esperado

Uma única fonte de verdade deve apresentar, por superfície, o estado suportado, as limitações e os comandos de verificação. A documentação só pode declarar disponibilidade geral após os critérios do `README` deste diretório.

## Implementação

1. Remover ou corrigir comentários obsoletos em `internal/core/workflow/spec.go` e `internal/adapters/yaml/loader.go`, preservando apenas a explicação técnica de `omitempty`.
2. Dividir status em `DSL V2`, `agentv2` e `API/channel V2`; não usar uma frase única para todos.
3. Em `README.md` e `docs/workflow-dsl-v2.md`, documentar claramente a semântica de steps, output/artefatos, hooks, limites de schema e compatibilidade V1.
4. Enquanto o item 02 não estiver concluído, declarar que sessões/streaming V2 são usados pelo goal orchestration, não por nós agent comuns.
5. Adicionar seção operacional do daemon: configuração de embeddings, diagnóstico e `agentflow doctor`.
6. Associar cada afirmação de “pronto” aos testes e roteiros que a comprovam.

## Critérios de aceite

- Não há afirmações contraditórias sobre execução V2 no repositório.
- Um usuário consegue saber, sem ler código, se um recurso funciona em foreground, daemon e goal.
- Todos os exemplos de YAML passam por `agentflow validate` e, quando executáveis sem provider externo, pelo roteiro manual.
- A documentação não recomenda configurar segredos em YAML, logs ou checkpoints.

## Testes e revisão

- Executar `rg -n 'not yet executed|fully implemented and executed' internal docs README.md` e revisar cada ocorrência.
- Validar exemplos de YAML em CI ou em teste de documentação.
- Revisão humana de compatibilidade de nomes de eventos, paths de artifacts e flags CLI.
