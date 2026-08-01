# Maestro Harness

## Papel no roadmap unificado

Construir o control plane multi-provider do AgentFlow. O Harness não implementa o loop nativo de tool calling de um provider: ele fornece o protocolo comum de contexto, ferramentas, tarefas, políticas, eventos, avaliações e roteamento ao redor desses loops. A ordem canônica está no [Roadmap V2](../README.md).

## Etapas desta área

1. [Control plane e modelo de domínio](01-control-plane-e-modelo-de-dominio.md) — fase 4.
2. [Sessões, contexto e ciclo de vida](02-sessoes-contexto-e-ciclo-de-vida.md) — fase 5.
3. [Núcleo de políticas e Tool Fabric](03-tool-fabric-unificado.md) — fase 6.
4. [Planejamento, delegação e entrega de engenharia](04-planejamento-delegacao-e-multiagente.md) — fase 7.
5. [Recuperação, incidentes e replanejamento guardado](05-politicas-aprovacoes-e-recuperacao.md) — fase 9.
6. [Observabilidade, avaliação e roteamento](06-observabilidade-avaliacao-e-roteamento.md) — fase 10.

Os contratos de telemetria, avaliação e roteamento nascem na fase 4. O núcleo de política e aprovação é entregue na fase 6, antes de qualquer ferramenta controlada ou delegação. A seleção automática de provider/modelo só é habilitada na fase 10, depois de política, orçamento, histórico, datasets de avaliação e métricas estarem disponíveis.
