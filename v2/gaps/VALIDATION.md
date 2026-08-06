# Validação V2

Executada em 2026-08-06, sem credenciais ou rede de provider.

## Gates automatizados

- `go test ./... -count=1`
- `go test -race ./... -count=1`
- `go vet ./internal/... ./cmd/agentflow/... ./cmd/agentflowd/...`
- `go build ./cmd/agentflow`
- `go build ./cmd/agentflowd`
- `go test -tags=e2e -v -count=1 -timeout=10m ./tests/e2e/...`

## Roteiros isolados

- DSL: validação, dry-run, execução foreground e daemon, outputs e expansão de steps foram executados com `HOME` e `AGENTFLOW_HOME` temporários.
- Providers e goal: o fake provider determinístico refinou uma meta, persistiu a spec em `runs/dynamic/<id>/workflow.yaml` e a spec executou em foreground.
- Canais e API: objectives, paginação, plano ausente, criação/resolução/revogação de mappings e suas respostas 403/404 foram validados contra o daemon e a API web temporários.

Os processos, sockets, bancos e runs usados nesses roteiros ficaram somente em diretórios temporários.
