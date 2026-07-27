# Roadmap V2

## Visão

AgentFlow V2 transforma o produto de um workflow engine para uma plataforma de engenharia de software conduzida por agentes. O **Workspace** é o limite de isolamento: contém projetos, execuções, memória, conhecimento, skills, políticas e configurações. Um projeto representa um repositório Git dentro desse Workspace.

O Maestro é o Agent Core. Ele recebe objetivos por canais, reúne contexto, produz um plano, decide a forma de execução e coordena workflows e agentes efêmeros. Workflows continuam sendo uma capacidade importante, mas deixam de ser a única porta de entrada para automação.

## Estado de partida

O repositório já possui base relevante para a V2: identidade e contexto de Workspace, compatibilidade com o namespace `default`, escopo de runs e sessões, `agentflow goal`, providers v1/v2, daemon, CLI, Web, Slack e testes de integração/E2E em `tests/`. A arquitetura e os riscos conhecidos estão registrados em [docs/workspace-architecture.md](../docs/workspace-architecture.md) e [docs/workspace-implementation-inventory.md](../docs/workspace-implementation-inventory.md).

Ainda faltam isolamento canônico de todas as definições de workflow, repositórios para estado de goal/heal, retirada de operações de infraestrutura do runtime, um Maestro com modelo de plano explícito, memória/knowledge base e políticas de resiliência orientadas por decisão.

## Ordem de entrega

1. [Fundação e isolamento por Workspace](01-fundacao-e-isolamento-workspace.md)
2. [Modelo de recursos e Projetos](02-modelo-de-recursos-e-projetos.md)
3. [Agent Core / Maestro](03-agent-core-maestro.md)
4. [Execução e agentes efêmeros](04-execucao-e-agentes-efemeros.md)
5. [Memória, conhecimento e skills](05-memoria-conhecimento-e-skills.md)
6. [Resiliência, governança e observabilidade](06-resiliencia-governanca-e-observabilidade.md)
7. [Canais e experiência multiprojeto](07-canais-e-experiencia-multiprojeto.md)

Cada fase depende das anteriores. As fases 3 e 4 podem ter implementação parcialmente paralela depois que os contratos da fase 2 forem estabilizados; as fases 5 e 6 integram-se ao Maestro somente após os respectivos contratos estarem prontos.

## Regra de compatibilidade

Cada fase deve manter comandos, rotas e dados legados funcionais no Workspace `default`, salvo quando houver migração versionada e documentada. Toda persistência nova é escopada por `workspace_id` e, quando aplicável, `project_id`. A documentação descreve decisões de produto e implementação; não autoriza a criação antecipada de abstrações sem consumidor real.
