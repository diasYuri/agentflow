# Plataforma 01 — Fundação, identidade e isolamento por Workspace

## 1. Resumo

Consolidar Workspace e identidade de ator como fronteiras canônicas de estado, autorização e dependência arquitetural.

## 2. Problema que a fase resolve

Definitions continuam globais, partes de goal/heal e runtime acessam infraestrutura diretamente e canais não têm uma identidade de ator uniforme para autorização.

## 3. Resultado esperado

Todo estado operacional é resolvido por `workspace.Context` e `AuthorizationContext`, inclusive recuperação, artefatos, aprovação e acesso a segredos.

## 4. Estado atual e lacunas confirmadas

Runs, sessões e parte das APIs já carregam escopo; faltam definitions escopadas, repositories de goal/heal e ports para I/O do runtime.

## 5. Escopo incluído

- Propagação e validação de contexto.
- `Actor`, identidade de serviço, papéis/capabilities e contexto de autorização mínimo.
- Definitions, artefatos e recuperação escopados.
- Extração de filesystem, ambiente, secrets e extensões do runtime.

## 6. Fora de escopo

Maestro, IdP corporativo completo, memória, Tool Fabric e novos canais.

## 7. Conceitos e modelo de domínio

`WorkspaceID` é obrigatório; `ProjectID` é obrigatório apenas para recursos vinculados a um Projeto; o contexto é imutável durante execução. `Actor` representa usuário, canal ou serviço e gera um `AuthorizationContext` imutável com permissões efetivas; IDs externos nunca são permissões por si só.

## 8. Arquitetura proposta

Core declara valores e ports; app resolve casos de uso e autorização; adapters realizam I/O e autenticam origens; bootstrap compõe dependências.

## 9. Módulos, responsabilidades e direção de dependências

`core/workspace` e identidade guardam invariantes; `core/ports` define repositories, authenticator e authorizer; app coordena; adapters implementam SQLite, JSON, filesystem, processos e autenticação de canal.

## 10. Interfaces, APIs, comandos e contratos públicos

Comandos/API canônicos aceitam Workspace e ator; omissão seleciona `default` apenas nas superfícies locais compatíveis; ports recebem contexto e autorização, não IDs soltos.

## 11. Persistência, dados e migrações

Adicionar `workspace_id`/`project_id`, `actor_id` quando aplicável e índices aos estados restantes; backfill legados para `default` e um ator local compatível de modo idempotente.

## 12. Fluxos principais e casos de falha

Contexto inválido ou não autorizado falha antes de I/O; recurso de outro Workspace parece inexistente; recuperação restaura o escopo e exige revalidação de permissões efêmeras antes de retomar ações.

## 13. Compatibilidade e estratégia de transição

Ler formatos antigos em `default`, escrever o novo formato e manter caminhos legados até migração validada.

## 14. Plano de implementação em etapas

Inventariar estado, migrar definitions/goal-heal, extrair I/O e fechar testes de arquitetura.

## 15. Estratégia de testes

Unitários de contexto/autorização, integração SQLite/JSON e E2E em dois Workspaces com retomada, ator sem privilégio e identidade de serviço.

## 16. Critérios de aceitação

Definitions homônimas coexistem; recuperação preserva escopo; ações sem ator/permissão são negadas; imports proibidos são bloqueados.

## 17. Riscos, decisões pendentes e dependências

Definir papéis mínimos, expiração de identidade de serviço, retenção e remoção de Workspace; pré-requisito das demais fases.

## 18. Relação com as demais fases

Fornece a fronteira obrigatória a recursos, Harness, memória e canais.
