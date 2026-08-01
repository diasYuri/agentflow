# Maestro Harness 05 — Recuperação, incidentes e replanejamento guardado

## 1. Resumo

Completar a governança já aplicada pelo núcleo de política com recuperação, incidentes e replanejamento guardado.

## 2. Problema que a fase resolve

Controles atuais de resilience e heal são específicos de workflow/goal; após o núcleo da fase 03, faltam classificação operacional de incidente, recuperação consistente e replanejamento limitado.

## 3. Resultado esperado

Toda recuperação é decidida por política auditável já efetiva, com aprovação humana quando o risco exigir e fallback determinístico sem LLM.

## 4. Estado atual e lacunas confirmadas

Há validação de resilience de processo e heal limitado; a fase 03 entrega `PolicyContext`, aprovação, classificação e orçamento mínimos; faltam incidentes, regras de recuperação e replanejamento consistentes.

## 5. Escopo incluído

Taxonomia de falha operacional, incidente, retry, fallback, pause, cancelamento, recuperação, replanejamento guardado, rollback de change set e revisão de política após incidente.

## 6. Fora de escopo

Garantia de sucesso, eliminação de revisão humana ou política corporativa de identidade completa.

## 7. Conceitos e modelo de domínio

Política resolve Workspace → Projeto → agente/ferramenta → padrão. Ações são baixo, médio ou alto risco; escrita, Git, rede, segredos, custo excessivo e escopo externo exigem regra ou aprovação. Falhas são classificadas antes de LLM, e incidentes preservam tentativa, ambiente, decisão e evidência para replay seguro.

## 8. Arquitetura proposta

`FailureClassifier` consulta a decisão da fase 03 e produz uma ação determinística; `IncidentService` registra o caso e pode pausar/revogar grants; `ApprovalPort` entrega solicitações a canais; replanejador LLM é permitido apenas após as guardrails.

## 9. Módulos, responsabilidades e direção de dependências

Core contém falha, incidente e transições; ports definem approval/audit/rollback; app aplica decisão; adapters integram canais, daemon, SCM/CI e provider.

## 10. Interfaces, APIs, comandos e contratos públicos

Expor política efetiva, aprovação pendente, incidente, decisão e estado de rollback. Aprovação referencia uma ação imutável, expira e só é válida no contexto correto.

## 11. Persistência, dados e migrações

Persistir incidentes, recovery attempts, budgets e decisões com escopo, vinculando a versão de política já registrada na fase 03. Mapear configurações existentes para política padrão sem reescrever histórico.

## 12. Fluxos principais e casos de falha

Evento/falha → classificar → consultar decisão de política → pausar, aprovar, retry, fallback ou rollback → auditar. Provider/LLM indisponível pausa, falha ou faz fallback permitido; retries têm limite, correlação e não reutilizam grants expirados.

## 13. Compatibilidade e estratégia de transição

O comportamento atual é política padrão de compatibilidade; novos guardrails começam opt-in e tornam-se padrão após métricas/adoção.

## 14. Plano de implementação em etapas

Failure classifier, incidentes, recovery/rollback, replanejamento LLM limitado e revisão de política pós-incidente.

## 15. Estratégia de testes

Table-driven de classificação/transição, E2E de approval/timeout/fallback/rollback, indisponibilidade LLM e isolamento de budget.

## 16. Critérios de aceitação

Toda ação com efeito possui decisão da fase 03; sem LLM a recuperação é segura; aprovação não pode ser reutilizada fora da ação; incidentes podem revogar execução futura e preservar evidência suficiente para diagnóstico.

## 17. Riscos, decisões pendentes e dependências

Definir valores padrão de budget, estratégias de rollback e retenção; depende das fases 01–04.

## 18. Relação com as demais fases

Governa sessão, Tool Fabric, delegação e os limites do roteamento automático.
