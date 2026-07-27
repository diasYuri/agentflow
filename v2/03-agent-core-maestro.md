# Fase 3 — Agent Core / Maestro

## 1. Resumo

Introduzir um Agent Core explícito que converte objetivos em planos executáveis no contexto de um Workspace.

## 2. Problema que a fase resolve

`agentflow goal` já refina objetivos e produz workflows, mas sua orquestração é um caso de uso específico. Não existe uma representação persistente de plano, tarefa e decisão que possa coordenar agentes, memória e canais de forma uniforme.

## 3. Resultado esperado

Um Maestro recebe um objetivo, reúne contexto autorizado, produz e acompanha um plano, delega trabalho e emite eventos auditáveis sem absorver responsabilidades de runtime ou provider.

## 4. Estado atual e lacunas confirmadas

`internal/app/goal` já possui refine, geração de `WorkflowSpec`, launch e heal; providers v2 suportam streaming/sessão. O estado de plano e as decisões do orquestrador não são recursos de domínio de primeira classe.

## 5. Escopo incluído

- Modelo de objetivo, plano, tarefa, decisão e sessão de orquestração.
- Caso de uso Maestro para criar, revisar, aprovar e acompanhar planos.
- Adaptação do fluxo `goal` como uma estratégia inicial do Maestro.
- Port de contexto, planejador e delegação.

## 6. Fora de escopo

- Implementar memória de longo prazo, vector store ou um scheduler genérico de workers.
- Substituir workflows YAML existentes.

## 7. Conceitos e modelo de domínio

`Objective` pertence a um Workspace e pode referenciar um Projeto. `Plan` é versionado e contém `Task`s com dependências, status e estratégia de delegação. `Decision` registra entrada, justificativa resumida, política aplicada e resultado; não registra cadeia de pensamento do modelo.

## 8. Arquitetura proposta

```mermaid
flowchart LR
  Channel --> Maestro[Maestro use case]
  Maestro --> Context[Context port]
  Maestro --> Planner[Planner port]
  Maestro --> TaskRepo[Plan/task repository]
  Maestro --> Delegator[Workflow or agent-task port]
  Maestro --> Events[Event port]
```

O Maestro está em `app/maestro`; valores e contratos residem em core/ports. Providers LLM e canais são adapters.

## 9. Módulos, responsabilidades e direção de dependências

- `core/maestro`: valores de objetivo/plano/tarefa e transições válidas.
- `core/ports`: planner, context provider, repositório, delegator e event sink.
- `app/maestro`: coordena o caso de uso e políticas recebidas.
- `adapters/agent` e `agentchannel`: implementação de modelo e entrega.

## 10. Interfaces, APIs, comandos e contratos públicos

Criar comandos/API aditivos para criar, consultar, aprovar, pausar e cancelar objetivos, sempre escopados por Workspace. Eventos devem expor IDs de objective/plan/task; o formato atual de `goal` é mantido como adaptador de compatibilidade.

## 11. Persistência, dados e migrações

Persistir objetivo, versões do plano, tarefas, decisões resumidas e ponteiros para runs/sessões com `workspace_id`, `project_id` e timestamps. O primeiro release pode mapear goals legados para `Objective` somente na leitura; migração em lote não é obrigatória.

## 12. Fluxos principais e casos de falha

Criação: resolver contexto → coletar contexto permitido → planejar → validar regras → persistir plano → aguardar aprovação ou delegar. Se o planejador falhar, objetivo fica `planning_failed`; se o plano for inválido, é rejeitado sem iniciar execução; cancelamento interrompe delegações ativas via port.

## 13. Compatibilidade e estratégia de transição

`agentflow goal` mantém CLI, saída e execução atuais enquanto passa a chamar o caso de uso Maestro. O novo modelo é aditivo e não exige conversão dos runs dinâmicos históricos.

## 14. Plano de implementação em etapas

1. Definir modelo e repository com fake.
2. Criar Maestro síncrono com um delegator de workflow.
3. Adaptar goal e observer/eventos.
4. Expor consulta/aprovação e integrar canais.

## 15. Estratégia de testes

Table-driven para transições e validação; fakes para planner/context/delegator; integração de persistência e retomada; E2E de goal compatível, aprovação, falha de planejamento e cancelamento.

## 16. Critérios de aceitação

- Cada objetivo, plano e tarefa é isolado por Workspace.
- Um plano persistido pode ser consultado e retomado.
- Uma decisão de delegação é auditável sem expor raciocínio privado.
- `agentflow goal` continua funcionando.

## 17. Riscos, decisões pendentes e dependências

Definir UX de aprovação padrão e limites de tamanho/retenção de decisões. Depende de fases 1 e 2; usa memória da fase 5 e resiliência da fase 6 por ports quando disponíveis.

## 18. Relação com as demais fases

Fase 4 implementa delegação a agentes; fase 5 fornece contexto; fase 6 governa decisões; fase 7 conecta canais ao Maestro.
