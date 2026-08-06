# 92 — Roteiro manual via agente: canais e APIs `/v2`

## Objetivo

Validar objectives, plans e identity mappings no daemon e, quando aplicável, na API web. Todos os testes usam identidades sintéticas e um home/SQLite temporário.

## Pré-requisitos

- Item 01 concluído; daemon ativo e socket isolado.
- Cliente CLI atual e, para a etapa web, serviço web apontado para o mesmo daemon.
- Dois workspaces/identidades sintéticos para testar escopo e isolamento.

## Casos obrigatórios

| ID | Ação via agente | Aprovação |
| --- | --- | --- |
| CH-01 | criar objective local | ID, intent, status inicial e actor corretos |
| CH-02 | listar objectives com cursor/limit | paginação estável, sem duplicata ou vazamento entre escopos |
| CH-03 | obter objective e executar ações válidas | transições permitidas, plano associado e eventos auditáveis |
| CH-04 | solicitar plan inexistente | 404/erro sem criar estado |
| CH-05 | criar mapping de identidade externa | mapping contém channel/workspace/user e é resolvido corretamente |
| CH-06 | resolver sem mapping | falha de autorização/identidade explícita |
| CH-07 | revogar mapping e tentar resolver | resolve deixa de funcionar imediatamente |
| CH-08 | repetir CH-01–CH-07 pelo endpoint web `/api/v2` | sem divergência de payload/status da API daemon |
| CH-09 | trocar workspace/actor | dados de A nunca aparecem em B |
| CH-10 | reiniciar daemon | objectives/mappings/plan persistem e continuam autorizados |

## Procedimento de registro

Para cada caso, registrar método, rota/comando, status HTTP/CLI, IDs sintéticos e campos de escopo. Redigir identificadores que não sejam sintéticos. Para APIs web, salvar somente respostas JSON mínimas necessárias à verificação.

## Critérios de reprovação

- Endpoint `/v2` aceita identidade externa sem mapping válido.
- Ação inválida altera estado.
- Paginação perde/duplica dados.
- Escopo Workspace/Projeto vaza dados.
- CLI e web retornam contratos distintos para a mesma operação.

## Fechamento

Ao final, parar o daemon temporário e anexar ao relatório a confirmação de que nenhum socket, banco ou run de teste foi criado no diretório real do usuário.
