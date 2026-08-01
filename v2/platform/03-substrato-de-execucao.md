# Plataforma 03 — Substrato de execução confiável

## 1. Resumo

Padronizar execução, tentativa, capacidade, checkpoint, artefatos e runner confiável para workflows e trabalho delegado pelo Harness.

## 2. Problema que a fase resolve

O runtime representa runs de workflow, mas não oferece uma unidade comum de tentativa, fila durável, lease, isolamento de ambiente e recuperação para tarefas de agentes.

## 3. Resultado esperado

Workflows e agentes usam lifecycle, eventos, artefatos, controles e ambientes verificáveis compatíveis sem alterar YAML existente.

## 4. Estado atual e lacunas confirmadas

Há daemon, providers, worktree e checkpoints; falta entidade canônica de execução/tentativa e handlers ainda realizam I/O.

## 5. Escopo incluído

Execução, tentativa, outcome, capacidade por Workspace/Projeto, checkpoint, cancelamento, pause, resume, reconciliação, fila/outbox duráveis, lease/fencing, runner e ambiente de execução.

## 6. Fora de escopo

Scheduler global multi-host obrigatório e política LLM de recuperação. O port de runner permite implementações remotas posteriores sem tornar a primeira entrega dependente delas.

## 7. Conceitos e modelo de domínio

`Execution` vincula um objetivo/tarefa ou workflow; `Attempt` é imutável ao terminar e registra provider, runner, ambiente, sandbox, worktree e referências de resultado. `Lease` possui dono, expiração e fencing token; `ExecutionEnvironment` declara diretório, imagem/digest quando aplicável, mounts, egress, limites e identidade de credencial por referência.

## 8. Arquitetura proposta

App reserva capacidade e coordena ports de dispatcher, executor, checkpoint, artefato e runner; adapters traduzem runtime, provider, worktree, daemon e ambientes locais/isolados. Mudanças de estado e eventos de domínio usam outbox para publicação recuperável.

## 9. Módulos, responsabilidades e direção de dependências

Core define estados, leases e invariantes; ports definem dispatcher, executor, runner e stores; app controla lifecycle; adapters integram runtime, providers, worktrees e ambientes de execução.

## 10. Interfaces, APIs, comandos e contratos públicos

Listar, observar, pausar, resumir e cancelar usa IDs escopados; consultas de trace oferecem cursor, ordem e versão de evento; workflows atuais preservam flags e IDs públicos.

## 11. Persistência, dados e migrações

Persistir execution/attempt/lease com contexto, `task_id`, `run_id`, status, fencing token e referências de artefato; persistir outbox e cursor de consumidor; segredos nunca entram em checkpoint/evento e leases de credencial não preservam material secreto.

## 12. Fluxos principais e casos de falha

Enfileirar → reservar lease → criar tentativa → executar em ambiente aprovado → persistir outcome/outbox; queda de processo expira a lease e deixa tentativa reconciliável. Fencing impede que um worker atrasado publique resultado ou execute ação após perder a lease; o padrão seguro pausa quando não há política.

## 13. Compatibilidade e estratégia de transição

O workflow runtime torna-se o primeiro adapter; agente é um target novo e não altera o DSL.

## 14. Plano de implementação em etapas

Criar modelo/repository/dispatcher, adaptar workflow, adicionar runner local explícito, ambientes isolados opcionais, executor de agente e integrar daemon/reconciliação/outbox.

## 15. Estratégia de testes

Unitários de transição/lease; integração com fake provider/worktree/runner/restart; E2E de cancelamento, entrega ao menos uma vez sem efeito duplicado e isolamento concorrente.

## 16. Critérios de aceitação

Execuções são auditáveis, retomáveis e isoladas; uma tentativa perdida não produz efeito após expiração da lease; workflows atuais mantêm comportamento.

## 17. Riscos, decisões pendentes e dependências

Definir capacidade padrão, ambiente local versus isolado, limites de egress e limpeza de worktree; depende das fases 1–2.

## 18. Relação com as demais fases

É o destino de delegações do Harness e emite os sinais para políticas e avaliações.
