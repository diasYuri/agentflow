# Roadmaps V2

## Visão

AgentFlow V2 é uma plataforma de harness para engenharia de software baseada em agentes. O **Workspace** isola Projetos, repositórios Git, execuções, memória, conhecimento, skills, políticas, identidades e configuração. O Maestro Harness é o control plane que fornece contexto, autorização, coordenação e observabilidade aos agents/providers; ele não substitui os loops nativos de ferramentas de Codex, Claude, Pi ou outros providers.

O produto não é um agente pessoal genérico. Seu ciclo de valor é engenharia: receber uma demanda, produzir um plano auditável, trabalhar em um ambiente isolado, verificar a mudança, abrir ou atualizar uma entrega de SCM e reagir ao feedback de CI/revisão dentro das políticas aprovadas.

## Roadmap unificado

Esta é a única ordem canônica de entrega. “Plataforma” é o substrato de execução e dados; “Maestro Harness” é o control plane que o consome. Os READMEs dessas áreas são índices por responsabilidade, não roadmaps independentes.

1. [Fundação, identidade e isolamento por Workspace](platform/01-fundacao-e-isolamento-workspace.md) — contexto, ator, autorização mínima e fronteiras arquiteturais.
2. [Modelo de recursos e Projetos](platform/02-modelo-de-recursos-e-projetos.md) — ownership, conexões SCM/CI e referências a segredos.
3. [Substrato de execução confiável](platform/03-substrato-de-execucao.md) — dispatcher, runner, attempts, leases, outbox, ambientes e artefatos.
4. [Control plane e modelo de domínio](maestro-harness/01-control-plane-e-modelo-de-dominio.md) — objetivo, plano, tarefa, change, decisão e eventos versionados.
5. [Sessões, contexto e ciclo de vida](maestro-harness/02-sessoes-contexto-e-ciclo-de-vida.md) — continuidade lógica de provider, orçamento e contexto autorizado.
6. [Núcleo de políticas e Tool Fabric](maestro-harness/03-tool-fabric-unificado.md) — risco, aprovação, grants efêmeros, catálogo e invocations controladas.
7. [Planejamento, delegação e entrega de engenharia](maestro-harness/04-planejamento-delegacao-e-multiagente.md) — grafo de trabalho, agentes, verificações, SCM/CI/PR e feedback.
8. [Memória, conhecimento e skills confiáveis](platform/04-memoria-conhecimento-e-skills.md) — ingestão, retrieval, proveniência, confiança e promoção/revogação de skills.
9. [Recuperação, incidentes e replanejamento guardado](maestro-harness/05-politicas-aprovacoes-e-recuperacao.md) — incidentes, fallback, rollback e replanejamento sob política.
10. [Observabilidade, avaliação e roteamento](maestro-harness/06-observabilidade-avaliacao-e-roteamento.md) — corpus, replay, scorecards, shadow mode e automação limitada.
11. [Canais, API e experiência multiprojeto](platform/05-canais-e-experiencia-multiprojeto.md) — CLI, Web, Slack, API/SDK e dashboards sobre contratos estabilizados.

Após a fase 3, a implementação da fase 8 pode ser adiantada em paralelo, desde que não promova skills nem altere contexto autorizado antes da fase 6. O caminho principal continua a sequência acima; a paralelização não muda suas dependências.

## Estado de partida

O repositório já possui identidade e contexto de Workspace, compatibilidade `default`, providers v1/v2, `agentflow goal`, daemon, canais e suites em `tests/`. Lacunas confirmadas incluem definitions globais, estado goal/heal fora de repositories, I/O dentro de handlers de runtime e ausência de recursos canônicos para plano, ferramenta, política, avaliação e roteamento.

## Regras transversais

- Persistência nova sempre contém `workspace_id` e, quando aplicável, `project_id`.
- Toda ação também possui um `Actor` ou identidade de serviço, escopo autorizado e decisão de política correlacionada.
- Fluxos legados continuam operando no Workspace `default` durante migrações aditivas.
- Providers são adapters do protocolo interno do Harness.
- Política só é efetiva quando o runner e o gateway de ferramentas conseguem aplicá-la: escrita, Git, rede, segredos, custo acima do orçamento ou escopo externo exigem regra explícita ou aprovação.
- Sem LLM/provider, o sistema pausa, falha ou usa fallback permitido; nunca repete ações sem limite.
- Conteúdo de issues, PRs, documentos, resultados de ferramentas e skills é dado não confiável até ter origem, classificação e permissão de uso verificadas.

## Fatia de aceitação de engenharia

Uma entrega V2 só é considerada completa quando esta fatia funciona com rastreabilidade ponta a ponta:

```text
demanda → plano aprovado → worktree/runner isolado → mudança
→ lint/test/build com evidência → PR ou change set → feedback de CI/revisão
→ correção → aprovação humana → merge, pausa ou rollback
```

Cada transição deve apontar para ator, Workspace/Projeto, tentativa, decisão de política, custo, artefatos e evidência de verificação, sem persistir segredos. Essa fatia é um E2E canônico com providers, runners e ferramentas falsos, e depois com integrações reais selecionadas.
