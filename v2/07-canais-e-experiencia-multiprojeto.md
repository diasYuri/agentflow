# Fase 7 — Canais e experiência multiprojeto

## 1. Resumo

Unificar CLI, Web, Slack e futuras integrações em contratos de canal que conversam com o Maestro e apresentam uma experiência consistente por Workspace e Projeto.

## 2. Problema que a fase resolve

As superfícies atuais possuem fluxos e modelos próprios de sessão, execução e seleção de contexto. A V2 precisa de uma entrada comum para objetivos e uma visualização coerente de planos, tarefas, conhecimento, políticas e resultados.

## 3. Resultado esperado

Usuários podem selecionar um Workspace/Projeto, iniciar e acompanhar objetivos, aprovar ações e navegar por recursos sem que um canal atravesse o isolamento ou replique regras de domínio.

## 4. Estado atual e lacunas confirmadas

CLI, Web, Slack e `agentchannel` já existem; Web seleciona Workspace/Projeto e Slack mantém identificador externo separado. Não há contrato único de Channel Gateway para objetivos V2 nem UX consolidada para planos, memória e políticas.

## 5. Escopo incluído

- Contrato de entrada/saída de canais e mapeamento de identidade externa.
- Fluxos de objetivo, plano, tarefa, execução, aprovação e diagnóstico.
- Navegação multiprojeto, dashboards e visibilidade de recursos V2.
- Regras de autorização e compatibilidade de superfícies atuais.

## 6. Fora de escopo

- Novo provedor de identidade corporativa completo.
- Reescrever a Web ou remover CLI/Slack existentes.

## 7. Conceitos e modelo de domínio

`ChannelMessage` descreve origem externa, ator, escopo solicitado e conteúdo; `ChannelSession` é um vínculo de canal a um Workspace/Projeto permitido, nunca a fonte canônica de identidade. `ChannelGateway` converte mensagens em comandos de aplicação e eventos em respostas renderizáveis.

## 8. Arquitetura proposta

```mermaid
flowchart LR
  CLI --> Gateway[Channel Gateway]
  Web --> Gateway
  Slack --> Gateway
  Gateway --> Maestro
  Gateway --> Queries[Workspace-scoped query services]
  Maestro --> Events[Event stream]
  Events --> Gateway
```

O Gateway é application/delivery; contratos de Maestro, recursos e eventos permanecem independentes de transportes.

## 9. Módulos, responsabilidades e direção de dependências

- `core/ports`: contrato de evento e identidade de ator quando aplicável.
- `app/channel`: comandos, autorização, seleção de contexto e projeções.
- `internal/cli`, `internal/web`, `internal/slack`: adapters de canal.
- `agentchannel`: persistência de sessão, adaptada ao contrato canônico.

## 10. Interfaces, APIs, comandos e contratos públicos

Publicar comandos/rotas aditivos para objetivos, planos, tarefas, aprovações, knowledge e políticas. As APIs devem carregar IDs estáveis, Workspace/Projeto e cursores para eventos. `external_workspace_id` do Slack segue separado do `workspace_id` interno e é mapeado por configuração autorizada.

## 11. Persistência, dados e migrações

Persistir vínculo de sessão/canal com contexto, ator e timestamps; não copiar conteúdo de memória para dados de sessão. Migrar sessões legadas para `default` conforme a fundação; projeções de dashboard são reconstruíveis a partir de recursos e eventos.

## 12. Fluxos principais e casos de falha

Mensagem entra → autentica/mapeia ator → resolve Workspace/Projeto → autoriza → envia comando ao Maestro ou query service → entrega evento/resposta. Escopo ausente solicita seleção; mapeamento inválido não cria Workspace; canal indisponível não interrompe execução e permite retomada por outro canal.

## 13. Compatibilidade e estratégia de transição

Preservar comandos CLI e rotas Web/Slack existentes. Introduzir views e endpoints V2 em paralelo; clientes legados continuam vendo `default` e recursos compatíveis. Migrar telas por feature, não por reescrita integral.

## 14. Plano de implementação em etapas

1. Definir contrato de Gateway e projeções de consulta.
2. Integrar CLI ao Maestro e às aprovações.
3. Expor APIs Web e telas de objetivo/plano/execution.
4. Adaptar Slack e outros canais.
5. Adicionar dashboards de knowledge, política e diagnóstico.

## 15. Estratégia de testes

Unitários de mapeamento/autorização; integração de Gateway com fakes; E2E por CLI/Web/Slack para seleção, objetivo, aprovação e tentativa de acesso cruzado. Frontend valida navegação, cache escopado e tratamento de reconexão.

## 16. Critérios de aceitação

- Todos os canais usam o mesmo caso de uso de objetivo.
- Workspace/Projeto selecionados são visíveis e obrigatórios quando necessário.
- Eventos de plano/tarefa/execução são observáveis e retomáveis.
- Nenhuma identidade externa é aceita como ID interno sem mapeamento.

## 17. Riscos, decisões pendentes e dependências

Definir estratégia de autenticação/autorização de usuários, retenção de mensagens e prioridades de canal. Depende das fases 1–6 e não deve avançar antes de os contratos de Maestro/eventos estarem estáveis.

## 18. Relação com as demais fases

É a camada de entrega das fases anteriores: inicia Maestro, controla execução, apresenta conhecimento e aplica governança sem duplicar regras de domínio.
