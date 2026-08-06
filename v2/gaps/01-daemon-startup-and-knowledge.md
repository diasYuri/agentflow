# 01 — Corrigir inicialização do daemon sem embeddings

## Prioridade e bloqueio

**P0.** O modo padrão de `agentflow run` usa `agentflowd`; portanto nenhum fluxo V2 pode ser considerado pronto enquanto o daemon não sobe em uma instalação local padrão.

## Evidência atual

`openKnowledgeService` sempre passa o SQLite store como `KnowledgeVectorStore`, mesmo quando `embeddingProvider` retorna `nil`. `NewHybridService` proíbe essa configuração parcial e encerra o processo com `knowledge embeddings and vector store must be configured together`.

- Origem: `internal/daemon/knowledge.go`, `openKnowledgeService`.
- Invariante: `internal/app/knowledge/service.go`, `NewHybridService`.
- Reproduzido por `go test -tags=e2e -run '^TestCLI_RunDryRunDoesNotPersistDaemonState$' ./tests/e2e`.

## Resultado esperado

Sem `AGENTFLOW_EMBEDDINGS_PROVIDER` configurado, o daemon inicia, atende `/v1/daemon/status`, executa workflows e mantém as funções textuais de knowledge. Busca vetorial só fica habilitada quando provider e vector store estiverem ambos configurados.

## Decisão de design

`openKnowledgeService` deve escolher explicitamente um dos modos:

| Configuração | embeddings | vectors | Serviço esperado |
| --- | --- | --- | --- |
| provider vazio ou `disabled` | `nil` | `nil` | serviço textual normal |
| provider suportado | provider concreto | store concreto | serviço híbrido |
| provider inválido | — | — | falha explícita antes de abrir o serviço |

Não mascarar a falha retornando sucesso de `daemon start`. Se o processo morrer durante a janela de espera, o comando deve retornar erro e mostrar o caminho do log.

## Implementação

1. Em `internal/daemon/knowledge.go`, só passar `store` como vector store quando o provider de embeddings não for nulo; caso contrário, usar `NewContextService`/`NewService` ou `NewHybridService(..., nil, nil, ...)`.
2. Preservar o fechamento do store em qualquer falha intermediária.
3. Em `internal/cli/root_commands_daemon.go`, depois de expirar a espera, verificar se `proc.Process` terminou. Se terminou, retornar erro contextual em vez de imprimir `agentflowd starting` com código zero.
4. Não exigir chave OpenAI quando embeddings estão desabilitados. Quando provider for OpenAI-compatible, validar provider/model/base URL conforme o contrato já aceito pelo adapter.
5. Documentar as variáveis `AGENTFLOW_EMBEDDINGS_*` e os dois modos de operação no README/doctor, sem expor valores de chave.

## Arquivos prováveis

- `internal/daemon/knowledge.go`
- `internal/daemon/knowledge_test.go` (novo)
- `internal/cli/root_commands_daemon.go`
- `internal/cli/root_commands_daemon_test.go` ou arquivo adicional existente
- `tests/e2e/cli_test.go`
- documentação de configuração do daemon

## Critérios de aceite

- `agentflow daemon start` retorna sucesso somente após responder `status`.
- Sem configuração de embeddings, `daemon status` mostra `running: true`.
- Com `AGENTFLOW_EMBEDDINGS_PROVIDER=disabled`, o comportamento é idêntico.
- Uma configuração híbrida válida preserva ingestão e busca vetorial.
- Um provider inválido falha com erro explícito, processo encerrado e log disponível.
- O E2E que hoje falha passa sem depender de rede, credenciais ou binários de provider.

## Testes automatizados obrigatórios

- Tabela unitária para provider vazio, `disabled`, OpenAI-compatible, Ollama e provider inválido.
- Teste de `openKnowledgeService` garantindo o par `(nil, nil)` no modo textual.
- Teste do comando `daemon start` quando o filho encerra antes de expor o socket.
- E2E: start → status → `run --dry-run` → `workflow runs` → stop, com `HOME` isolado.

## Risco e compatibilidade

O ajuste não muda o esquema SQLite nem o DSL V1/V2. O risco é habilitar vetores parcialmente; por isso a decisão deve permanecer atômica e testada.
