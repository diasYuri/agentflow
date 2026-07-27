# Fase 5 — Memória, conhecimento e skills

## 1. Resumo

Criar uma camada de contexto extensível e isolada que forneça memória, documentos, wiki e skills ao Maestro e aos agentes.

## 2. Problema que a fase resolve

Hoje o contexto é efêmero ou distribuído entre runs, sessões e repositórios. Agentes não têm um mecanismo seguro e rastreável para recuperar conhecimento relevante de um Workspace ou Projeto.

## 3. Resultado esperado

O produto armazena e recupera itens de conhecimento com ownership, retenção, proveniência e autorização explícitos, sem acoplar core a uma tecnologia de busca específica.

## 4. Estado atual e lacunas confirmadas

Há sessões, artefatos, logs e instruções de projeto, mas não há modelo de memória/knowledge base, pipeline de ingestão ou port de retrieval canônico.

## 5. Escopo incluído

- Memória de sessão/tarefa, memória durável, documentos/wiki, decisões e skills.
- Ingestão, atualização, remoção, busca e montagem de contexto.
- Proveniência, retenção, escopo e autorização.

## 6. Fora de escopo

- Escolha mandatória de vector database.
- Treinamento de modelos, compartilhamento entre Workspaces ou acesso externo automático a repositórios.

## 7. Conceitos e modelo de domínio

`KnowledgeItem` possui tipo, texto/metadados, origem, hash de versão, classificação, `workspace_id` e `project_id` opcional. `MemoryRecord` inclui TTL e motivo de retenção. `Skill` é um item versionado com instruções, entradas/saídas esperadas e permissões declaradas.

## 8. Arquitetura proposta

`ContextService` recebe uma intenção e limites de orçamento, filtra por autorização e chama `KnowledgeStore` e `Retriever` via ports. A decisão de embedding, índice lexical ou híbrido fica em adapters configuráveis; o Maestro recebe apenas itens citáveis e suas proveniências.

## 9. Módulos, responsabilidades e direção de dependências

- `core/knowledge`: valores, escopo, política de retenção e ranking de contrato.
- `core/ports`: store, indexer, retriever e content source.
- `app/knowledge`: ingestão, consulta, remoção e composição de contexto.
- `adapters`: filesystem/Git, SQLite, índice e futuro vector store.

## 10. Interfaces, APIs, comandos e contratos públicos

APIs e CLI permitem ingerir, listar, buscar e remover por Workspace/Projeto. Resultados incluem `item_id`, origem, versão e motivo de seleção. Skills só podem ser executadas após o Maestro validar escopo e política.

## 11. Persistência, dados e migrações

Persistir metadados e conteúdo/ponteiro de conteúdo com chaves de escopo, timestamps, TTL e estado de indexação. Começar com store local transacional e portável; índices são reconstruíveis a partir da fonte de verdade. Exclusão deve remover índice e conteúdo conforme política de retenção.

## 12. Fluxos principais e casos de falha

Ingestão valida escopo e deduplica por origem/hash. Busca filtra autorização antes do ranking e devolve vazio, não dados de outro Workspace. Se o índice falhar, a consulta degrada para busca lexical/fonte configurada ou informa contexto indisponível, sem inventar conteúdo.

## 13. Compatibilidade e estratégia de transição

Não migrar automaticamente todos os runs históricos como memória. Importadores explícitos podem indexar documentos e artefatos selecionados; dados existentes permanecem intactos.

## 14. Plano de implementação em etapas

1. Definir modelo, store local e operações de CRUD.
2. Ingerir documentos/artefatos selecionados com proveniência.
3. Adicionar retrieval lexical e orçamento de contexto.
4. Introduzir índice semântico/híbrido somente após métricas de qualidade.
5. Publicar skills versionadas e integração ao Maestro.

## 15. Estratégia de testes

Unitários de escopo/TTL/deduplicação; integração de ingestão e exclusão; testes de relevância com corpus fixo; E2E garantindo que um Workspace nunca recupere item de outro.

## 16. Critérios de aceitação

- Todo item recuperado informa proveniência e escopo.
- Remoção respeita retenção e atualiza índices.
- Falha de retrieval não produz contexto fictício.
- A tecnologia de índice pode ser trocada por adapter.

## 17. Riscos, decisões pendentes e dependências

Definir classificação de conteúdo, quotas, TTL padrão e modelo de autorização por usuário quando existir identidade de usuário. Depende de fases 1–3; integra execução da fase 4.

## 18. Relação com as demais fases

Alimenta planejamento e execução; políticas da fase 6 governam uso/custo; fase 7 fornece gestão e visibilidade do conhecimento.
