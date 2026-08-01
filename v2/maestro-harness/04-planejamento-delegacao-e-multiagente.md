# Maestro Harness 04 — Planejamento, delegação e entrega de engenharia

## 1. Resumo

Transformar objetivos em grafos persistidos de tarefas e delegá-las para workflows, agentes especializados ou subagentes, fechando o ciclo de entrega de engenharia.

## 2. Problema que a fase resolve

O fluxo atual gera um workflow por objetivo; ele não representa trabalho incremental, dependências, assignments, coordenação entre agentes ou a entrega SCM/CI/revisão de uma mudança.

## 3. Resultado esperado

O Harness cria, revisa e executa planos com tarefas observáveis, dependências, capacidade, cancelamento, retomada e evidência de mudança/verificação/entrega.

## 4. Estado atual e lacunas confirmadas

Goal possui refine/generate/heal e runtime executa workflows. Não há task graph persistido ou delegator provider-neutral.

## 5. Escopo incluído

Planejamento, grafo de tarefa, assignment, especialização de agente, delegação workflow/subagente, capacidade, replanejamento controlado, change set, verificação, entrega SCM/CI/PR e tratamento de feedback.

## 6. Fora de escopo

Agentes distribuídos em múltiplas máquinas, substituição do SCM/CI existente e autonomia fora das políticas.

## 7. Conceitos e modelo de domínio

Tarefas têm entradas, saída esperada, dependências, prioridade, status e estratégia. Assignment vincula tarefa a agente/workflow e registra requisitos/capacidade; subagente é uma sessão filha com limites herdados. `EngineeringChange` registra repositório/base, ambiente ou worktree, diff/artefatos, `VerificationReport`, entrega externa e estado de merge/rollback.

## 8. Arquitetura proposta

Planner port cria plano validável; `DelegationService` agenda tarefas prontas via ports de execution/provider. `EngineeringDeliveryService` abre ou atualiza change set/PR somente depois de verificações e decisão de política. O Harness observa eventos, incluindo CI/revisão, e atualiza o grafo sem executar ferramentas diretamente.

## 9. Módulos, responsabilidades e direção de dependências

Core define plano/grafo/estado de entrega; ports expõem planner/delegator/capacity/SCM/CI; app agenda; adapters usam Plataforma 03, providers e integrações de engenharia.

## 10. Interfaces, APIs, comandos e contratos públicos

Operações permitem criar, revisar, aprovar, iniciar, pausar, cancelar e consultar plano/tarefa/assignment/change set por IDs escopados; eventos incluem relações pai-filho, base Git, links de CI/revisão e evidência de verificação.

## 11. Persistência, dados e migrações

Persistir versões de plano, dependências, estados, assignments, change sets, verificações, entregas e links de execution/sessão. Plans históricos de goal não exigem conversão automática.

## 12. Fluxos principais e casos de falha

Objetivo → plano → validação/política → tarefas prontas → assignment → execução isolada → change set → lint/test/build → entrega SCM/CI → feedback → avaliação → próxima tarefa. Falha bloqueia dependentes ou aciona política; cancelamento propaga a descendentes ativos; merge exige regra explícita e aprovação quando configurada.

## 13. Compatibilidade e estratégia de transição

O gerador de workflow é o primeiro planner/delegator adapter; workflows YAML seguem executáveis sem objetivo V2.

## 14. Plano de implementação em etapas

Grafo e repository, planner adapter do goal, delegação para workflow, modelo de change/verification, adapters SCM/CI com fakes, subagente com capacidade e replanejamento guardado.

## 15. Estratégia de testes

Cobrir dependências, transições, cancelamento em árvore, retomada, limite de concorrência, isolamento de planos e a fatia issue → change → verificação → PR → feedback → aprovação.

## 16. Critérios de aceitação

Cada tarefa tem owner, assignment e status; dependências são respeitadas; retomada não duplica delegação idempotente; toda entrega contém diff, base, verificações e decisão de merge/rollback auditáveis.

## 17. Riscos, decisões pendentes e dependências

Definir limites de profundidade de subagente e prioridade; depende das fases 01–03 e Plataforma 03.

## 18. Relação com as demais fases

Usa sessões/Tool Fabric, é governado por política e produz insumos para avaliação/roteamento.
