# Fase 1 — Fundação e isolamento por Workspace

## 1. Resumo

Concluir a fundação arquitetural para que todo estado operacional tenha um escopo de Workspace explícito e as regras de domínio continuem independentes de infraestrutura.

## 2. Problema que a fase resolve

O contexto de Workspace já percorre runs, sessões e parte das APIs, mas definições de workflow permanecem globais, o estado de goal/heal ainda depende de filesystem direto e handlers do runtime ainda executam operações de infraestrutura.

## 3. Resultado esperado

Todo recurso operacional resolve um `workspace.Context`; o namespace legado `default` continua funcional; core e app respeitam a direção de dependências declarada em `docs/workspace-architecture.md`.

## 4. Estado atual e lacunas confirmadas

`internal/core/workspace` possui IDs, entidades e contexto; `internal/app/workspace` resolve Workspaces e Projetos; o daemon e a Web persistem escopo de run/sessão. Restam tornar workflow definitions canônicas por Workspace, portar goal/heal para repositórios e retirar filesystem/processos dos handlers de runtime.

## 5. Escopo incluído

- Completar a propagação de `workspace.Context` em caminhos de execução, controle e recuperação.
- Isolar definições, artefatos e estado de recuperação por Workspace/Projeto.
- Mover dependências de filesystem, ambiente, segredos e extensões do runtime para ports e adapters.
- Fortalecer o teste estático de direção de dependências.

## 6. Fora de escopo

- Maestro, memória, busca semântica, novos canais e políticas LLM.
- Alterar a semântica de workflows YAML existentes.

## 7. Conceitos e modelo de domínio

`WorkspaceID` é obrigatório para recursos persistidos; `ProjectID` é opcional somente para recursos realmente compartilhados. `workspace.Context` é resolvido na borda da aplicação e é imutável durante uma execução.

## 8. Arquitetura proposta

```mermaid
flowchart LR
  Surface[CLI / Web / Slack / daemon] --> App[Application use cases]
  App --> Core[Core + ports]
  Adapter[Adapters] --> Core
  Bootstrap[Bootstrap] --> App
  Bootstrap --> Adapter
```

`bootstrap` faz composição; adapters implementam ports; core não importa adapters, delivery surfaces ou APIs de SO.

## 9. Módulos, responsabilidades e direção de dependências

- `core/workspace`: valores, identidade e invariantes.
- `app/workspace` e casos de uso: resolução e autorização de escopo.
- `core/ports`: contratos de workflow definitions, artefatos, goals/heal e ambiente de execução.
- `adapters/*`: SQLite, JSON, filesystem, processo, secrets e extensão.

## 10. Interfaces, APIs, comandos e contratos públicos

Todos os comandos e APIs canônicos recebem ou resolvem `--workspace`; ausência significa `default`. Rotas antigas de projeto permanecem como compatibilidade do `default`; rotas canônicas exigem Workspace. Ports recebem `workspace.Context`, não strings soltas.

## 11. Persistência, dados e migrações

Adicionar `workspace_id` e `project_id` às definitions e demais tabelas/arquivos que ainda forem globais, com índices compostos pelos padrões de consulta. Dados legados recebem `workspace_id = default`; executar backfill idempotente antes de exigir colunas. Não mover diretórios legados automaticamente.

## 12. Fluxos principais e casos de falha

Resolução falha antes de qualquer I/O quando Workspace/Projeto não existir ou não pertencer ao contexto. Um recurso sem coluna de escopo é lido como legado apenas no `default`; acesso cruzado retorna erro de não encontrado, sem vazar existência.

## 13. Compatibilidade e estratégia de transição

Introduzir campos e rotas de forma aditiva, ler formatos antigos e escrever formato novo. Remover caminhos globais somente após migração validada e uma janela de compatibilidade documentada.

## 14. Plano de implementação em etapas

1. Inventariar recursos persistidos e validar todas as bordas de contexto.
2. Migrar definitions e estado de goal/heal para ports/repositórios escopados.
3. Extrair I/O de handlers do runtime.
4. Fechar testes arquiteturais e atualizar documentação operacional.

## 15. Estratégia de testes

Testes unitários de validação de contexto; integração de migração e isolamento SQLite/JSON; E2E de CLI, daemon, Web e retomada em dois Workspaces. Executar `go test ./...`, `go vet`, builds e suites em `tests/`.

## 16. Critérios de aceitação

- Nenhum recurso operacional novo persiste sem `workspace_id`.
- Definitions com mesmo nome coexistem em Workspaces distintos.
- O `default` preserva fluxos antigos.
- Teste arquitetural bloqueia imports proibidos.
- Recuperação de run/goal mantém o contexto original.

## 17. Riscos, decisões pendentes e dependências

Definir política de remoção de Workspaces com dados e retenção de artefatos. Depende da API de identidade existente; é pré-requisito para todas as fases seguintes.

## 18. Relação com as demais fases

Fase 2 usa o escopo consolidado para todos os recursos. Maestro, memória, resiliência e canais das fases 3–7 não podem introduzir armazenamento fora desse limite.
