# Maestro Harness 06 — Observabilidade, avaliação e roteamento

## 1. Resumo

Concluir o loop de controle medindo trajetórias e resultados e selecionando provider, modelo e agente conforme política e evidência.

## 2. Problema que a fase resolve

Providers e runs expõem eventos/uso parciais, mas o produto não mede qualidade comparável nem justifica a escolha de provider/modelo.

## 3. Resultado esperado

O Harness correlaciona custo, duração, sucesso, qualidade, incidentes e contexto, avalia tarefas e aplica roteamento automático limitado por política.

## 4. Estado atual e lacunas confirmadas

`agentv2` retorna `Usage` e eventos; run/daemon possuem dados operacionais. Faltam trace comum, avaliação versionada, agregados de qualidade e router policy-aware.

## 5. Escopo incluído

Tracing, métricas, avaliação de trajetória/resultado, datasets e fixtures de engenharia, replay, scorecards, router, fallback de seleção e explicação resumida de decisão.

## 6. Fora de escopo

Otimização autônoma sem limites, treinamento de modelos ou manipulação de avaliações pelo próprio agente sem controles.

## 7. Conceitos e modelo de domínio

`Evaluation` tem rubrica, evidência, score, versão e confiança. `RoutingDecision` guarda candidatos, restrições de política/capacidade, escolha e motivo resumido. `HarnessChangeProposal` propõe alteração de prompt, skill ou política, mas exige avaliação reproduzível e promoção humana/por regra. Métricas são agregadas por Workspace/Projeto, provider/modelo e tipo de tarefa.

## 8. Arquitetura proposta

Eventos normalizados alimentam telemetry/evaluation/replay ports; router consulta políticas, capacidade, custo, histórico e avaliação antes de emitir assignment. O modo shadow compara recomendações sem alterar a execução; propostas de evolução do harness são experimentos isolados, nunca mudança implícita em produção.

## 9. Módulos, responsabilidades e direção de dependências

Core define métricas/decisões; ports expõem telemetry, evaluator e router; app coordena; adapters enviam logs/traces e usam providers.

## 10. Interfaces, APIs, comandos e contratos públicos

Consultas retornam trace, métricas, scorecard e decisão de roteamento filtrados por escopo. Configuração permite `manual`, `shadow` e `automatic`; automático só habilita escolhas permitidas pela política.

## 11. Persistência, dados e migrações

Persistir eventos correlacionados, agregados, avaliações e routing decisions com retenção configurável. Dados históricos podem ser importados como observações sem produzir avaliações retroativas implícitas.

## 12. Fluxos principais e casos de falha

Assignment solicita router → validar política/capacidade → escolher ou fallback → executar → avaliar → publicar métricas. Falha de telemetry não bloqueia execução; ausência de dados suficientes retorna escolha manual/padrão, não inferência confiante.

## 13. Compatibilidade e estratégia de transição

Iniciar em modo manual, depois shadow; ativar automático apenas por Workspace e para classes de tarefa aprovadas. Seleção de provider atual segue como fallback.

## 14. Plano de implementação em etapas

Trace comum, corpus de repositórios e fixtures, rubricas/datasets/replay, avaliações pós-execução, router manual/shadow, propostas de melhoria com promoção/revogação e rollout automático com guardrails.

## 15. Estratégia de testes

Testar correlação, agregação, rubrica, replay determinístico com fakes, ausência de dados, modo shadow, restrições de política, promoção/revogação de mudança e fallback de provider.

## 16. Critérios de aceitação

Toda escolha automática é explicável e auditável; router nunca viola política/orçamento; métricas permitem comparar providers com mesma rubrica; uma mudança de harness só é promovida com dataset, evidência e regra de aprovação explícitos.

## 17. Riscos, decisões pendentes e dependências

Definir rubricas iniciais, limiares de confiança e retenção; depende de todas as fases do Harness e Plataforma 03–04.

## 18. Relação com as demais fases

Fecha o Harness completo e fornece os dashboards consumidos pela Plataforma 05.
