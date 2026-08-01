# Plataforma 02 — Modelo de recursos e Projetos

## 1. Resumo

Definir ownership e ciclo de vida canônicos para recursos de Workspace e Projeto.

## 2. Problema que a fase resolve

Recursos similares usam registros e caminhos diferentes, impedindo resolução e autorização uniformes.

## 3. Resultado esperado

Cada recurso tem identidade estável, owner, escopo, persistência e remoção segura.

## 4. Estado atual e lacunas confirmadas

Workspace/Projeto, runs e sessões já têm IDs; definitions e algumas configurações não têm catálogo de ownership único.

## 5. Escopo incluído

Workspace, Projeto, repositório, definition, run, sessão, artefato, configuração, política, conexão de SCM/CI e referência de segredo.

## 6. Fora de escopo

Conteúdo semântico de memória e lógica de planejamento do Maestro.

## 7. Conceitos e modelo de domínio

Recursos são `workspace-scoped` ou `project-scoped`, nunca globais implícitos; nomes são seletores humanos e IDs são identidade. Conexões guardam somente metadados e escopo; o material secreto permanece no secret store e é concedido por referência/lease.

## 8. Arquitetura proposta

`ResourceResolver` de app valida contexto e repositories retornam apenas recursos já filtrados pelo owner.

## 9. Módulos, responsabilidades e direção de dependências

Core contém identidade/ownership; ports definem repositories; app faz CRUD; adapters tratam armazenamento e Git.

## 10. Interfaces, APIs, comandos e contratos públicos

Rotas e CLI retornam IDs de modo aditivo e resolvem nomes somente no Workspace selecionado.

## 11. Persistência, dados e migrações

Usar chaves e índices compostos por escopo/nome; definitions globais passam para `default` e para unicidade escopada.

## 12. Fluxos principais e casos de falha

Criação valida owner, ator e nome; remoção falha para recursos ativos, conectados ou com retenção obrigatória. Revogar uma conexão ou segredo impede novas leases e registra o motivo.

## 13. Compatibilidade e estratégia de transição

Registros legados são lidos no `default`; endpoints antigos permanecem superfícies de compatibilidade.

## 14. Plano de implementação em etapas

Publicar catálogo, migrar definitions, ajustar consumidores e depreciar resolução global interna.

## 15. Estratégia de testes

Testar ownership, unicidade, migração, remoção/revogação protegida e nomes repetidos entre Workspaces.

## 16. Critérios de aceitação

Não há consulta canônica global; todo recurso lista owner; acesso cruzado falha.

## 17. Riscos, decisões pendentes e dependências

Definir arquivamento versus exclusão definitiva; depende da fase 1.

## 18. Relação com as demais fases

Estabelece as chaves usadas por execução, memória, políticas e Harness.
