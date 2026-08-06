# 02 — Tornar `agentv2` o caminho do runtime para nós agent

## Prioridade e problema

**P1.** Os adapters Codex, Claude, Pi e OpenCode implementam `agentv2.Provider`, mas o executor normal constrói `ports.AgentProvider` V1 e chama `Run`. Hoje V2 é usado pelo orquestrador de `agentflow goal`, não por um nó `kind: agent` de workflow.

Isso contradiz uma expectativa natural de V2: sessão, eventos tipados, retries estruturados e retomada devem funcionar igualmente no runtime normal, no daemon e no modo foreground.

## Resultado esperado

Todo nó `kind: agent` deve executar através de um adapter V2 quando este estiver disponível, persistindo eventos e sessão com segurança. O caminho V1 deve continuar como fallback temporário e compatível para providers externos que ainda só implementem V1.

## Contrato alvo

1. O core não importa `internal/agentv2` nem adapters. Criar ou evoluir uma porta em `internal/core/ports` para representar execução streaming/sessão, se necessário.
2. `agentv2.Request` deve transportar os dados já presentes no `AgentRequest`: run, node, instância, tentativa, provider, modelo, system, prompt, diretório, env, schema, sandbox e política de retry.
3. Eventos V2 são convertidos para `corerun.Event` sem perder `kind`, `session_id`, `attempt`, `retry`, `provider`, metadados e flag retryable.
4. A sessão persistida é um identificador/token e metadados seguros; nunca prompt completo, env sensível ou segredo.
5. Reexecução após checkpoint deve retomar a sessão somente quando o provider e a política o permitirem; senão inicia uma nova sessão e emite evento explícito.

## Implementação em etapas

1. Definir a porta V2 no core e um registry capaz de resolver V1/V2 sem acoplar o core a adapters.
2. Adaptar `bootstrap.NewRunWorkflowUseCase` e os construtores daemon/CLI para registrar as superfícies V2.
3. No dispatcher de agent, preferir V2; usar V1 apenas quando V2 estiver ausente.
4. Criar um sink de runtime que mascara segredos, persiste a sequência de eventos e a encaminha aos sinks atuais.
5. Persistir sessão por tentativa/checkpoint e integrar retomada à recuperação do daemon.
6. Fazer watchdog, cancelamento, timeout e circuit breaker funcionarem no mesmo lifecycle V2.
7. Manter o contrato de saída, usage e `output_schema` idêntico para V1 e V2.

## Arquivos prováveis

- `internal/core/ports/*`
- `internal/core/runtime/handlers/dispatch.go`
- `internal/core/runtime/handlers/provider_supervisor.go`
- `internal/core/run/*` e repositórios/checkpoints
- `internal/bootstrap/runtime.go`
- `internal/daemon/manager*.go`
- `internal/adapters/agent/{codex,claude,pi,opencode,fake}/v2.go`
- testes de runtime, daemon e adapters

## Critérios de aceite

- Um workflow com fake provider mostra `session.started`, `turn.started`, delta(s) e terminal (`completed` ou `failed`) na timeline.
- Retry recuperável emite `turn.retrying`, respeita limite e não duplica o resultado final.
- Pausar/reiniciar o daemon conserva a sessão quando o provider permite resume; quando não permite, registra uma nova sessão com motivo.
- Cancelamento encerra a chamada V2 e finaliza exatamente uma vez.
- Workflows V1 e providers V1-only continuam funcionando sem mudança de YAML.
- Codex, Claude, Pi e OpenCode têm testes de contrato compartilhados; não apenas testes de construção de argumentos.

## Testes automatizados obrigatórios

- Suite de contrato reutilizável para todos os providers V2 com fake process/stream: validação, sessão nova, resume, delta, tool event, erro retryable, erro final, cancelamento e schema.
- Testes de dispatcher para preferência V2 e fallback V1.
- Integração daemon: checkpoint, stop/restart e resume usando fake V2 determinístico.
- E2E foreground e daemon com fake provider, sem rede.

## Decisões pendentes

- Formato e local de persistência da sessão por `Attempt`.
- Política de compatibilidade para providers que suportam sessão, mas não resume seguro.
- Retenção/redação de eventos raw; o padrão deve ser não persistir payload raw sem classificação explícita.
