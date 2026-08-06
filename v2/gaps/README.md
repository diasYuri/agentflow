# Gaps de prontidão V2

Este diretório transforma a auditoria de prontidão de 2026-08-05 em entregas implementáveis. A ordem é obrigatória: os itens `01` a `04` bloqueiam a declaração de V2 pronto para uso; `05` fecha a coerência do contrato público. Os roteiros `90` a `92` são a validação manual final e devem ser executados depois de todos os itens anteriores.

## Escopo da auditoria

V2 tem três superfícies no repositório:

- DSL de workflow (`version: "2"`, imports, steps, hooks, outputs e schema);
- protocolo de providers `internal/agentv2` (sessões, eventos streaming e retomada);
- APIs/canais `/v2` (objectives, plans e identity mappings).

Os arquivos descrevem lacunas confirmadas no código e na suíte atual. Não substituem o roadmap amplo em `v2/README.md`; uma entrega adicional daquele roadmap deve criar um gap próprio antes de implementação.

## Ordem de execução

1. [Daemon e knowledge sem embeddings](01-daemon-startup-and-knowledge.md) — P0, desbloqueia o caminho padrão de execução.
2. [Adoção do protocolo agentv2 no runtime](02-agentv2-runtime-adoption.md) — P1, torna V2 efetivo para nós `agent` normais.
3. [Semântica de dependências dos steps](03-workflow-step-dependencies.md) — P1, evita ordenação incorreta de workflows V2.
4. [Cobertura de aceitação e contratos V2](04-v2-acceptance-coverage.md) — P1, prova os fluxos executáveis, incluindo daemon e APIs.
5. [Documentação e contrato de status](05-v2-documentation-contract.md) — P2, evita anunciar comportamento diferente do executado.
6. [Roteiro manual do DSL](90-manual-dsl-v2.md).
7. [Roteiro manual dos providers e goal](91-manual-agentv2-and-goal.md).
8. [Roteiro manual de canais e APIs](92-manual-channel-v2.md).

## Regra de encerramento

Um item só pode ser marcado como concluído quando seus testes automatizados estiverem verdes, seu roteiro manual correspondente passar e não houver alteração não documentada de compatibilidade V1. A conclusão do diretório exige `go test -race`, `go vet`, build dos dois binários, E2E verde e os três roteiros manuais aprovados.
