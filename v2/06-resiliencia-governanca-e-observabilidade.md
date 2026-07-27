# Fase 6 — Resiliência, governança e observabilidade

## 1. Resumo

Adicionar decisões explícitas, seguras e auditáveis para falhas, autonomia, custo e qualidade de operações conduzidas por agentes.

## 2. Problema que a fase resolve

O runtime já possui controles de processo e o goal possui heal limitado, mas recuperação, fallback, aprovação e métricas não formam uma política unificada por Workspace, Projeto, agente e ferramenta.

## 3. Resultado esperado

O sistema classifica falhas, aplica uma política determinística antes de consultar um LLM, registra decisões e oferece sinais operacionais suficientes para diagnosticar qualidade, custo e segurança.

## 4. Estado atual e lacunas confirmadas

Workflow resilience valida alguns comportamentos de processo; daemon preserva dados de run/heal; eventos e logs existem. Não há modelo de política de autonomia, classificação unificada de incidentes, tracing de decisão ou métricas de qualidade/custo por Workspace.

## 5. Escopo incluído

- Taxonomia de falhas e estados de recuperação.
- Políticas de retry, fallback, restart, pause, escalonamento e aprovação.
- Replanejamento LLM protegido por regras determinísticas.
- Auditoria, métricas, logs estruturados e tracing.
- Proteção de segredos e limites de custo/autonomia.

## 6. Fora de escopo

- Central de observabilidade SaaS específica.
- Garantia de sucesso automático de tarefas ou substituição de revisão humana.

## 7. Conceitos e modelo de domínio

`Failure` é classificada como validação, provider, processo, ferramenta, credencial, política, capacidade ou infraestrutura. `RecoveryPolicy` é resolvida em ordem Workspace → Projeto → tipo de agente/ferramenta → padrão seguro. `Approval` registra quem/quando/qual ação, e `DecisionRecord` registra entradas não sensíveis, regra e resultado.

## 8. Arquitetura proposta

```mermaid
flowchart LR
  Event[Execution event] --> Classifier[Failure classifier]
  Classifier --> Policy[Policy resolver]
  Policy -->|deterministic| Action[Recover / pause / fail]
  Policy -->|allowed escalation| Maestro[Maestro replanning]
  Action --> Audit[Audit and telemetry]
```

O classificador e a resolução de política são core/app; LLM, telemetria, secrets e canais de aprovação são ports/adapters.

## 9. Módulos, responsabilidades e direção de dependências

- `core/governance`: classificações, políticas e transições permitidas.
- `core/ports`: approval, telemetry, audit e secret redaction.
- `app/resilience`: aplica política e coordena recuperação.
- `adapters`: LLM, daemon, OpenTelemetry/logging, Web/Slack/CLI.

## 10. Interfaces, APIs, comandos e contratos públicos

Expor consulta de política efetiva, incidentes, aprovações pendentes e trilha de auditoria por Workspace. Ações de aprovação/cancelamento exigem IDs escopados e identidade de ator quando disponível. Eventos preservam compatibilidade e acrescentam `failure_class`, `policy_id`, `decision_id` e correlação.

## 11. Persistência, dados e migrações

Persistir versões de política, incidentes, aprovações, decisões resumidas e métricas agregáveis com Workspace/Projeto. Logs brutos e traces devem usar retenção configurável; campos sensíveis são mascarados antes da persistência. Dados de run existentes não precisam ser reescritos.

## 12. Fluxos principais e casos de falha

Em falha: classificar → resolver política → executar ação segura → registrar evento/auditoria. Se o LLM estiver indisponível, aplicar a ação determinística (normalmente pause ou fail conforme risco) e pedir intervenção; nunca repetir indefinidamente. Falha na telemetria não bloqueia execução, mas gera sinal local de degradação.

## 13. Compatibilidade e estratégia de transição

Mapear configurações atuais de resilience para a política padrão. Manter o comportamento existente quando nenhuma política V2 estiver definida; disponibilizar novos controles de modo aditivo e inicialmente opt-in para Workspaces não legados.

## 14. Plano de implementação em etapas

1. Consolidar taxonomia e política padrão.
2. Integrar eventos de workflow, goal e execução de agente.
3. Adicionar aprovações e auditoria.
4. Adicionar métricas/tracing e limites de custo.
5. Habilitar replanejamento LLM somente com guardrails e avaliação.

## 15. Estratégia de testes

Table-driven para precedência de política e classificação; integração de restart/timeout/credencial; E2E de pausa, aprovação, fallback e indisponibilidade de LLM; testes de mascaramento e ausência de vazamento entre Workspaces.

## 16. Critérios de aceitação

- Toda recuperação possui uma política e um registro auditável.
- Sem LLM, o comportamento é determinístico e seguro.
- Aprovação humana bloqueia apenas a ação correspondente.
- Métricas de duração, custo e sucesso são filtráveis por Workspace/Projeto.

## 17. Riscos, decisões pendentes e dependências

Definir identidade/autorização de ator, orçamento padrão e retenção de telemetria. Depende das fases 1–4; usa o Maestro da fase 3 e governa memória da fase 5.

## 18. Relação com as demais fases

A fase 7 exibe incidentes, aprovações e métricas nos canais. Esta fase é a política central para qualquer capacidade autônoma futura.
