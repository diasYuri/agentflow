# Plataforma 05 — Canais, API e experiência multiprojeto

## 1. Resumo

Adaptar CLI, Web, Slack e extensões aos contratos do Maestro Harness, com navegação coerente por Workspace e Projeto.

## 2. Problema que a fase resolve

As superfícies possuem modelos próprios de sessão, execução e contexto, duplicando decisões de orquestração.

## 3. Resultado esperado

Todos os canais e a API/SDK selecionam escopo, autenticam ator, enviam comandos ao Harness e exibem eventos e projeções consistentes.

## 4. Estado atual e lacunas confirmadas

CLI, Web, Slack e `agentchannel` existem; falta um contrato de gateway para objetivos, plano, aprovação e avaliações V2.

## 5. Escopo incluído

Gateway de canal, API/SDK versionada, mapeamento de identidade externa, navegação, sessões, dashboards, aprovações, diagnósticos e entrega de change sets/PRs.

## 6. Fora de escopo

Reescrita completa das superfícies ou provedor corporativo de identidade.

## 7. Conceitos e modelo de domínio

`ChannelMessage` carrega origem, ator e escopo; `ChannelSession` vincula um canal a um contexto autorizado, sem ser fonte de identidade canônica. A API publica comandos e eventos versionados para automações e integrações de engenharia, sem permitir bypass da política.

## 8. Arquitetura proposta

Adapters de canal chamam gateway de app; gateway invoca query services/Harness e transforma eventos em respostas transportáveis.

## 9. Módulos, responsabilidades e direção de dependências

App contém gateway, autorização e API; CLI/Web/Slack/SDK são adapters; `agentchannel` torna-se persistência e entrega neutras.

## 10. Interfaces, APIs, comandos e contratos públicos

Novas rotas/comandos de objetivo, plano, tarefa, knowledge, política, change set e avaliação são aditivos, versionados e retornam IDs/cursors escopados.

## 11. Persistência, dados e migrações

Sessões persistem ator, contexto e timestamps; projeções de dashboard são reconstruíveis; IDs externos mapeiam para Workspace interno por configuração autorizada.

## 12. Fluxos principais e casos de falha

Mensagem → autenticar/mapear → resolver escopo → autorizar → comando/query → evento/resposta; canal indisponível não interrompe execução.

## 13. Compatibilidade e estratégia de transição

Preservar comandos e rotas existentes; disponibilizar superfícies V2 em paralelo e migrar por feature.

## 14. Plano de implementação em etapas

Contrato do gateway, CLI, APIs/telas Web, Slack e dashboards.

## 15. Estratégia de testes

Unitários de autorização, integração de gateway e E2E de seleção, aprovação, reconexão e acesso cruzado.

## 16. Critérios de aceitação

Todos os canais usam os mesmos casos de uso; nenhum ID externo é aceito sem mapeamento.

## 17. Riscos, decisões pendentes e dependências

Definir identidade de ator, retenção de mensagens e prioridades de canais; depende dos contratos do Harness.

## 18. Relação com as demais fases

Entrega capacidade de Plataforma e Harness sem duplicar regras de domínio.
