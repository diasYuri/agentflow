# Maestro Harness 01 — Control plane e modelo de domínio

## 1. Resumo

Definir o núcleo persistente e os contratos de controle que permitem ao Maestro coordenar providers sem executar seus loops nativos.

## 2. Problema que a fase resolve

`agentflow goal`, `agentv2` e `agentchannel` possuem modelos próprios de objetivo, sessão, evento e ferramenta, sem um recurso de domínio único para decisões e roteamento.

## 3. Resultado esperado

O Harness cria e acompanha objetivos e planos com decisões auditáveis, assignments, avaliações e eventos normalizados por Workspace, ator e entrega de engenharia.

## 4. Estado atual e lacunas confirmadas

`internal/app/goal` refina e lança workflows; `agentv2` expõe sessão/streaming; `agentchannel` grava tool calls. Não há modelo comum de plano, avaliação, política ou seleção de provider.

## 5. Escopo incluído

`Objective`, `Plan`, `Task`, `AgentAssignment`, `Decision`, `PolicyContext`, `Evaluation`, `EngineeringChange`, correlação e envelope normalizado de evento.

## 6. Fora de escopo

Loop de ferramentas próprio, implementação de memória, execução de subagente e roteamento automático ativo.

## 7. Conceitos e modelo de domínio

Objetivo e plano são versionados; tarefas possuem dependências; assignment registra provider/modelo/capacidade escolhidos; decisão armazena motivo resumido e regra, nunca cadeia de pensamento; avaliação referencia saída e evidência. `EngineeringChange` liga a intenção a repositório, base Git, worktree/ambiente, diff, verificações e entrega de SCM sem tornar um provider a fonte de verdade.

## 8. Arquitetura proposta

Core contém estados e invariantes; app/Harness coordena ports de planner, repository, policy, evaluator e event sink; provider e canal entram por adapters.

## 9. Módulos, responsabilidades e direção de dependências

`core/maestro` define valores; `core/ports` declara repositories e serviços; `app/maestro` é control plane; `agentv2`, goal e canais tornam-se adapters/consumidores.

## 10. Interfaces, APIs, comandos e contratos públicos

Operações aditivas criam, consultam, aprovam, pausam e cancelam objetivos; eventos incluem `objective_id`, `plan_id`, `task_id`, `decision_id`, ator, provider/modelo, custo, duração, versão e correlação. O envelope define ordenação por agregado, cursor de consumo e compatibilidade aditiva.

## 11. Persistência, dados e migrações

Persistir recursos com Workspace/Projeto, ator, versão e timestamps. Eventos possuem ID imutável, causação/correlação e schema versionado; publicação usa o outbox do substrato de execução. Goals legados podem ser projetados na leitura; não requer migração em lote de runs dinâmicos.

## 12. Fluxos principais e casos de falha

Criar objetivo resolve escopo, persiste intenção e emite evento. Falha no planner/evaluator deixa estado terminal explícito sem iniciar execução.

## 13. Compatibilidade e estratégia de transição

`agentflow goal` continua público e chama uma facade compatível; eventos existentes recebem campos aditivos.

## 14. Plano de implementação em etapas

Definir modelo/fakes, repositories, contrato de evento, use case de objetivo, projeções consultáveis, eventos normalizados e adapter do goal.

## 15. Estratégia de testes

Table-driven de transições e compatibilidade de schema; fakes de ports; integração de persistência/outbox e E2E do fluxo legado de goal.

## 16. Critérios de aceitação

Todo objetivo, decisão e avaliação tem escopo e ator; plano é consultável; eventos são reproduzíveis por cursor; telemetria mínima é emitida desde o primeiro assignment.

## 17. Riscos, decisões pendentes e dependências

Definir limites de retenção de decisões e formato público de avaliação; depende da Plataforma 01–02.

## 18. Relação com as demais fases

É a base obrigatória para sessão, Tool Fabric, delegação, política e roteamento.
