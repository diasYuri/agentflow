# Fase 2 — Modelo de recursos e Projetos

## 1. Resumo

Definir o catálogo canônico de recursos do Workspace e os contratos de ownership entre Workspace, Projeto e repositório Git.

## 2. Problema que a fase resolve

Hoje recursos similares usam registros e caminhos distintos. Sem ownership uniforme, o Maestro e a knowledge base não conseguem decidir com segurança o que é compartilhado ou específico de um Projeto.

## 3. Resultado esperado

Cada recurso possui identidade estável, owner, ciclo de vida, persistência e regras de resolução claras.

## 4. Estado atual e lacunas confirmadas

Workspaces e Projetos têm IDs e registros locais; runs e sessões carregam contexto. Definitions ainda são globais, e artefatos/configurações não têm catálogo único de ownership.

## 5. Escopo incluído

- Modelo de `Workspace`, `Project`, `Repository`, `WorkflowDefinition`, `Run`, `Session`, `Artifact`, `Configuration` e `Policy`.
- CRUD, resolução por ID/nome, ownership e remoção segura.
- Migração de definitions para o escopo canônico.

## 6. Fora de escopo

- Conteúdo semântico de memória/skills.
- Planejamento do Maestro e interfaces de canal.

## 7. Conceitos e modelo de domínio

Recursos são `workspace-scoped` ou `project-scoped`; nenhum é implicitamente global. Projeto referencia um root local e metadados Git, mas a operação Git permanece adapter. Definitions podem ser compartilhadas no Workspace ou vinculadas a um Projeto conforme um campo de escopo explícito.

## 8. Arquitetura proposta

Um `ResourceResolver` de aplicação resolve `workspace.Context` e o recurso solicitado; repositories portados listam somente registros já filtrados pelo contexto. Regras de nome, unicidade e remoção vivem no domínio/app, nunca na CLI.

## 9. Módulos, responsabilidades e direção de dependências

- `core/workspace`: identidade e ownership.
- `core/ports`: repositories por tipo de recurso.
- `app`: CRUD, resolução, validação de relação Workspace–Projeto.
- `adapters`: SQLite/JSON/Git/local filesystem.

## 10. Interfaces, APIs, comandos e contratos públicos

Expor APIs e CLI canônicas com `workspace_id`, IDs estáveis e nomes como seletores humanos. `project` continua aceitando forma legada dentro de `default`. Respostas passam a incluir IDs de forma aditiva; nenhum endpoint infere um Projeto fora do Workspace selecionado.

## 11. Persistência, dados e migrações

Criar chaves e índices compostos por `workspace_id`, `project_id`, nome e timestamps conforme consulta. A migração da definition global cria registros `default`, preserva IDs compatíveis quando houver e impede colisões com unicidade escopada.

## 12. Fluxos principais e casos de falha

Criar projeto valida Workspace, root e nome único no escopo. Remover Projeto falha quando possuir runs ativos ou recursos não removíveis; a remoção de Workspace exige vazio ou fluxo explícito futuro de arquivamento.

## 13. Compatibilidade e estratégia de transição

Leitura de registros legados é mapeada para `default`; comandos antigos mantêm resultados equivalentes. Clientes passam a usar IDs e endpoints canônicos gradualmente.

## 14. Plano de implementação em etapas

1. Publicar catálogo e invariantes de recurso.
2. Migrar workflow definitions e seus consumidores.
3. Ajustar API/CLI/Web e adapters.
4. Deprecar resoluções globais internas após cobertura completa.

## 15. Estratégia de testes

Unitários para ownership e unicidade; integração para migrações e remoção protegida; E2E com nomes repetidos em Workspaces distintos e múltiplos Projetos no mesmo Workspace.

## 16. Critérios de aceitação

- Todo recurso listado possui owner explícito.
- Não há consulta global de definition no caminho canônico.
- IDs e nomes resolvem sem atravessar Workspaces.
- Dados legados continuam acessíveis em `default`.

## 17. Riscos, decisões pendentes e dependências

Definir arquivamento versus remoção definitiva e retenção de artefatos. Depende da fase 1; fornece contratos para fases 3–7.

## 18. Relação com as demais fases

O Maestro usa o catálogo para montar contexto; execução associa tarefas a recursos; memória e políticas usam as mesmas chaves de ownership.
