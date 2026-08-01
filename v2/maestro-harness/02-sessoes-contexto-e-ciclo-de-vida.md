# Maestro Harness 02 — Sessões, contexto e ciclo de vida

## 1. Resumo

Normalizar sessões, turnos, histórico, contexto e lifecycle de interação entre Harness e providers.

## 2. Problema que a fase resolve

Sessions de `agentv2`, conversas de `agentchannel` e refine de goal preservam contexto de formas diferentes, sem orçamento ou proveniência uniforme.

## 3. Resultado esperado

O Harness monta um contexto autorizado e orçado, mantém continuidade de sessão e traduz o protocolo comum para sessões nativas de cada provider.

## 4. Estado atual e lacunas confirmadas

`agentv2.Session` armazena token/metadados e `agentchannel` persiste mensagens; não há contexto canônico de objetivo, budget de tokens ou proveniência de prompt.

## 5. Escopo incluído

Session, turn, mensagem, contexto, contexto recuperado, orçamento, prompt assembly, lifecycle e continuidade provider-native.

## 6. Fora de escopo

Implementar armazenamento semântico ou alterar prompts específicos de provider além da camada de adaptação.

## 7. Conceitos e modelo de domínio

`HarnessSession` pertence a um objetivo/contexto; `ContextBundle` contém itens, prioridade, tamanho, origem, classificação de confiança e regra de inclusão; provider session é apenas um vínculo renovável. Dados não confiáveis permanecem dados, e não podem alterar políticas, limites ou instruções de sistema.

## 8. Arquitetura proposta

`SessionService` constrói bundle com ports de histórico e conhecimento, aplica orçamento e chama adapter provider; eventos de turno são normalizados no retorno.

## 9. Módulos, responsabilidades e direção de dependências

Core define sessão/bundle; ports expõem history/context provider; app monta e resume; adapters traduzem `agentv2` e canais.

## 10. Interfaces, APIs, comandos e contratos públicos

Criar/retomar/encerrar sessão retorna IDs internos e status; cada turno expõe contexto usado por referências e classificação, sem expor segredos ou prompts privados.

## 11. Persistência, dados e migrações

Persistir referências de sessão, turnos, budgets e proveniência. Tokens nativos são armazenados somente quando necessários para retomada e protegidos pelo store apropriado.

## 12. Fluxos principais e casos de falha

Resolver sessão → montar contexto → aplicar budget → chamar provider → normalizar eventos → persistir referência. Token inválido cria uma nova sessão compatível, sem perder objetivo/histórico.

## 13. Compatibilidade e estratégia de transição

Manter `agentv2.Session` como detalhe do adapter e mapear sessões/conversas legadas ao Workspace `default`.

## 14. Plano de implementação em etapas

Modelo de sessão, assembler com budget, adapter `agentv2`, persistência de proveniência e facade de canais.

## 15. Estratégia de testes

Testar montagem determinística, budget, retomada, rotação de sessão, mascaramento, conteúdo não confiável e isolamento entre Workspaces.

## 16. Critérios de aceitação

Todo turno lista suas fontes de contexto; troca de provider preserva sessão lógica; não há vazamento de histórico.

## 17. Riscos, decisões pendentes e dependências

Definir orçamento padrão por modelo e retenção de histórico; depende da fase 01 e consome Plataforma 04 quando disponível.

## 18. Relação com as demais fases

Fornece a unidade de contexto para Tool Fabric, planejamento e avaliações.
