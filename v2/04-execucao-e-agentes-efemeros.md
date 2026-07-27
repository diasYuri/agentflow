# Fase 4 — Execução e agentes efêmeros

## 1. Resumo

Evoluir o runtime de workflows para uma plataforma de tarefas que também possa executar agentes de coding efêmeros, mantendo YAML e daemon compatíveis.

## 2. Problema que a fase resolve

O runtime modela runs de workflow, mas o Maestro precisa delegar tarefas menores a provedores, acompanhar tentativas e retomar execução sem transformar toda tarefa em um workflow YAML.

## 3. Resultado esperado

Workflows e tarefas de agente compartilham ciclo de vida, eventos, artefatos, cancelamento e recuperação, preservando as semânticas existentes de workflow.

## 4. Estado atual e lacunas confirmadas

O projeto possui runtime, daemon, providers v1/v2, worktree e checkpoints de run. Handlers ainda contêm I/O e não há entidade canônica de tentativa de tarefa de agente.

## 5. Escopo incluído

- Modelo de task execution, attempt, worker e outcome.
- Delegator do Maestro para workflow e agente efêmero.
- Limites de concorrência por Workspace/Projeto.
- Checkpoint, pause, resume, cancelamento e artefatos para tarefas.

## 6. Fora de escopo

- Scheduler distribuído ou execução remota multi-host.
- Políticas LLM de recuperação sofisticada, tratadas na fase 6.

## 7. Conceitos e modelo de domínio

Uma `TaskExecution` referencia uma tarefa do plano e um `ExecutionTarget` (`workflow` ou `agent`). Cada `Attempt` é imutável após terminar e guarda provider, sandbox, worktree, timestamps, resultado mascarado e referência de artefato.

## 8. Arquitetura proposta

O `ExecutionService` em app resolve contexto e política, persiste tentativa e invoca um port de executor. Adapters implementam workflow runtime, processo/provider, worktree e repositório de artefatos. Eventos são normalizados antes de chegar a canais.

## 9. Módulos, responsabilidades e direção de dependências

- `core/execution`: estados e invariantes de task/attempt.
- `core/ports`: executor, capacity, artifact store e checkpoint store.
- `app/execution`: lifecycle, controle e reconciliação.
- `adapters`: runtime atual, providers, worktree, daemon/SQLite.

## 10. Interfaces, APIs, comandos e contratos públicos

Expor operações de listar, observar, pausar, resumir e cancelar por IDs escopados. A interface de provider é adaptada, não quebrada. Workflows existentes permanecem invocáveis pelos comandos atuais e retornam run IDs compatíveis.

## 11. Persistência, dados e migrações

Adicionar tabelas/coleções de execution e attempt com chaves Workspace/Projeto, `task_id`, `run_id` opcional e índices de estado. Referenciar artefatos por URI/ID; nunca gravar segredos em payload de evento ou checkpoint.

## 12. Fluxos principais e casos de falha

Delegação reserva capacidade, cria tentativa e executa. Perda de processo deixa tentativa em estado reconciliável; no restart, daemon consulta checkpoints e aplica política padrão segura: pausar e reportar quando não houver instrução explícita. Falha de provider não cria retry implícito ilimitado.

## 13. Compatibilidade e estratégia de transição

Implementar inicialmente o executor de workflow como adapter da infraestrutura existente. Agentes efêmeros entram como novo target; o formato de YAML, flags e IDs de runs já publicados não muda.

## 14. Plano de implementação em etapas

1. Criar modelo e repository de execução.
2. Adaptar workflow runtime ao novo executor.
3. Adicionar executor de agente v2 com sandbox/worktree.
4. Integrar daemon, capacity e reconciliação.

## 15. Estratégia de testes

Unitários de transição/limite; integração com fake providers, worktree e restart; E2E de workflow compatível, agente cancelado, retomada e isolamento concorrente entre Workspaces.

## 16. Critérios de aceitação

- Maestro delega workflow ou agente pela mesma interface.
- Tentativas são persistidas e auditáveis.
- Cancelamento/retomada não atravessam Workspaces.
- Workflows YAML existentes passam sem alteração semântica.

## 17. Riscos, decisões pendentes e dependências

Definir limites padrão de capacidade e política de limpeza de worktree. Depende das fases 1–3; fornece sinais para fase 6.

## 18. Relação com as demais fases

Fase 5 injeta contexto autorizado nas tarefas; fase 6 determina recuperação; fase 7 exibe e controla execuções.
