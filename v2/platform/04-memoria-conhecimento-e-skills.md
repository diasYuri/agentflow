# Plataforma 04 — Memória, conhecimento e skills confiáveis

## 1. Resumo

Criar contexto recuperável, versionado, isolado e com proveniência verificável para Maestro e agentes.

## 2. Problema que a fase resolve

Contexto hoje é efêmero ou disperso em runs, sessões e arquivos, sem proveniência, classificação de confiança ou controle uniforme contra instruções não confiáveis.

## 3. Resultado esperado

Memória, documentos, wiki e skills são ingeridos, recuperados, promovidos e removidos com escopo, retenção, fonte, classificação e regra explícita de uso.

## 4. Estado atual e lacunas confirmadas

Existem artefatos e sessões, porém não há `KnowledgeItem`, retrieval ou pipeline de ingestão canônico.

## 5. Escopo incluído

Memória de sessão/tarefa, memória durável, wiki, documentos, decisões, skills, ingestão, busca, remoção, proveniência, confiança e promoção/revogação de skill.

## 6. Fora de escopo

Vector store obrigatório, treinamento de modelo, auto-promoção de uma skill pelo agente ou compartilhamento implícito entre Workspaces.

## 7. Conceitos e modelo de domínio

Itens têm tipo, origem, hash, versão, classificação, confiança, owner e TTL; skills são instruções versionadas com permissões declaradas, autor/revisor, artefatos de teste e estado `draft`, `approved`, `revoked` ou `archived`. Conteúdo externo e saída de ferramenta não recebe autoridade instrucional por padrão.

## 8. Arquitetura proposta

`ContextService` filtra autorização e regra de confiança antes de rankear e chama ports de store/indexer/retriever; adapters podem oferecer busca lexical, semântica ou híbrida. O assembler do Harness recebe itens com rótulo de origem e não pode tratar dados como mudança de política.

## 9. Módulos, responsabilidades e direção de dependências

Core guarda valores/retenção; ports expõem storage e retrieval; app coordena ingestão; adapters tratam fontes e índices.

## 10. Interfaces, APIs, comandos e contratos públicos

Operações de ingerir, listar, buscar, promover, revogar e remover sempre recebem escopo e devolvem proveniência, versão, confiança e motivo de seleção.

## 11. Persistência, dados e migrações

Manter fonte de verdade transacional e índices reconstruíveis; exclusão remove conteúdo/índice conforme retenção.

## 12. Fluxos principais e casos de falha

Ingestão deduplica por origem/hash e classifica a fonte; busca autoriza e aplica confiança antes de rankear; promoção de skill exige evidência de teste e regra de aprovação; falha de índice degrada ou informa indisponibilidade, sem conteúdo inventado.

## 13. Compatibilidade e estratégia de transição

Não converter runs históricos automaticamente; importadores explícitos selecionam documentos e artefatos.

## 14. Plano de implementação em etapas

Modelo/store local, ingestão/classificação, retrieval lexical, avaliação de relevância, índice semântico, registry de skills e fluxo de revisão/promoção/revogação.

## 15. Estratégia de testes

Cobrir escopo, TTL, deduplicação, remoção, corpus fixo de relevância, origem não confiável, promoção/revogação e acesso cruzado.

## 16. Critérios de aceitação

Resultados têm proveniência e classificação; skill sem aprovação não é aplicada automaticamente; exclusão/revogação atualiza índices; provider de índice pode ser substituído por adapter.

## 17. Riscos, decisões pendentes e dependências

Definir classificação, quotas, TTL e autorização de usuários; depende das fases 1–2.

## 18. Relação com as demais fases

O Harness consome contexto somente por port e registra a proveniência nas avaliações.
