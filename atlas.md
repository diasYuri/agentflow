# Atlas Spec

## 1. Resumo Executivo

Atlas sera uma plataforma nova em Go para orquestracao de agentes, workflows dinamicos, skills, memoria, integracoes MCP e extensoes em TypeScript/JavaScript via RPC. A meta nao e criar apenas "um agente", mas um agente de uso geral, flexivel e resiliente, capaz de resolver tarefas variadas como os melhores agentes generalistas, com capacidades especializadas quando necessario.

O Atlas pode reaproveitar ideias e componentes do AgentFlow, mas e um projeto independente com escopo proprio. Ele deve ampliar o escopo para:

- orquestracao de workflows em tempo de execucao e em tempo de planejamento;
- skills versionadas e compativeis com evolucao incremental;
- memoria operacional, episodica e semantica;
- uso de coding agents externos e internos como capacidade auxiliar para implementar melhorias, gerar software e entregar solucoes quando a tarefa exigir;
- suporte nativo a MCP como cliente e servidor;
- extensibilidade segura por plugins e RPC;
- loop de auto-improvement baseado em avaliacao, telemetria e feedback;
- resiliencia operacional como requisito de primeira classe.

## 2. Tese de Produto

Atlas faz sentido se for projetado como um sistema de decisao, execucao e aprendizado, e nao como um prompt grande.

O principio central e:

1. O core deve ser deterministico, auditavel e facilmente testavel.
2. A variacao deve entrar por portas bem definidas.
3. A inteligencia adaptativa deve ser observavel e reversivel.
4. Todo comportamento importante deve ser versionado.
5. O sistema precisa sobreviver a falhas de processo, falhas de provider, falhas de extensao e falhas de rede sem perder estado ou corromper a operacao.

### 2.1 Papel do Atlas

Atlas deve funcionar como um agente generalista que recebe uma intencao, interpreta o contexto, decide um plano e executa a melhor combinacao de habilidades disponiveis. Em alguns casos ele vai agir diretamente; em outros, vai orquestrar providers, MCP tools, skills, extensoes ou workflows internos para chegar ao resultado.

O papel do Atlas nao e ser o melhor executor de engenharia de software possivel. O papel dele e ser o melhor coordenador de resolucao de problemas geral, com a capacidade de chamar coding agents quando a solucao exigir alteracoes no software, automacao de trabalho tecnico ou evolucao do proprio sistema.

### 2.2 Ciclo operacional

O ciclo basico do Atlas deve ser:

1. intake da tarefa;
2. normalizacao do objetivo;
3. avaliacao do contexto disponivel;
4. selecao de estrategia;
5. composicao de plano ou DSL JSON;
6. execucao de acoes e chamadas de ferramentas;
7. observacao de resultados;
8. reflexao e correcao de rota;
9. persistencia de memoria, artefatos e telemetry;
10. encerramento ou nova iteracao.

Esse ciclo precisa ser transparente, audivel e reexecutavel. A escolha da proxima acao deve poder ser explicada por logs, estado do grafo e resultados anteriores.

### 2.3 Aprendizado e adaptacao

Atlas deve melhorar por medio de sinais concretos, nao por uma caixa-preta difusa.

- feedback do usuario;
- sucesso ou falha da tarefa;
- qualidade do resultado entregue;
- custo e latencia;
- uso repetido de uma skill;
- reuso de uma estrategia;
- recuperacao util de memoria;
- estabilidade de providers e tools.

## 3. Nao Objetivos

Atlas nao deve ser especializado apenas em engenharia de software.

- Nao deve ser "RL first". Aprendizado reforcado deve entrar depois de telemetria, avaliacao e replay estarem maduros.
- Nao deve misturar regras de negocio com I/O, filesystem, RPC, UI ou execucao de processos.
- Nao deve depender de um unico provider de agente.
- Nao deve depender de uma unica base de memoria.
- Nao deve expor extensoes sem controle de permissao, versionamento e isolamento.

## 4. Arquitetura Alvo

Atlas deve seguir uma arquitetura hexagonal estrita.

### 4.1 Camadas

**Domino/Core**

- regras de workflow;
- planejamento e validacao;
- modelo de skills;
- modelo de memoria;
- politica e seguranca;
- avaliacao e aprendizado;
- contratos de execucao.

**Portas**

- repositorios;
- motor de prompts e templates;
- executor de agente;
- runner de shell;
- runner de extensao;
- cliente MCP;
- armazenamento de memoria;
- telemetria e eventos;
- workspace/worktree;
- evaluador;
- scheduler;
- policy engine.

**Adaptadores**

- providers de coding agent;
- adapters MCP;
- runtime de extensoes TS/JS;
- filesystem;
- SQLite/Postgres;
- Git/worktree;
- web UI;
- CLI;
- daemon;
- sinks de eventos;
- storage de artefatos;
- vector store;
- embeddings;
- integracoes externas.

**Aplicacao**

- compoe casos de uso;
- orquestra portas;
- nao contem regra de dominio profunda;
- coordena transacoes e checkpoints.

## 5. Estrutura de Pacotes Proposta

Uma estrutura inicial razoavel:

```text
cmd/atlas/
cmd/atlasd/
internal/app/
internal/core/
  workflow/
  skill/
  memory/
  learning/
  policy/
  run/
  ports/
internal/adapters/
  json/
  agent/
  shell/
  worktree/
  events/
  extension/
  mcp/
  runrepo/
  memorystore/
  embeddings/
  vectorstore/
internal/daemon/
internal/runtime/
internal/web/
internal/tui/
samples/
docs/
```

Essa estrutura deve ser tratada como ponto de partida, nao como dogma. O mais importante e o isolamento entre core e infra.

## 6. Reuso Direto do AgentFlow

O AgentFlow ja resolve varios problemas que o Atlas vai precisar. A recomendacao e copiar e adaptar os blocos abaixo, preservando a separacao hexagonal.

### 6.1 Core de Workflow e Execucao

| Componente AgentFlow | Path | Como reaproveitar no Atlas |
| --- | --- | --- |
| Modelo de workflow | `/Users/yuri/git/diasYuri/agentflow/internal/core/workflow/spec.go` | Base para um DSL JSON mais amplo com workflows, skills e policies versionadas. |
| Validacao de workflow | `/Users/yuri/git/diasYuri/agentflow/internal/core/workflow/validation.go` | Reaproveitar o padrao de validacao precoce e arquitetura de erros claros. |
| Expressao e templates | `/Users/yuri/git/diasYuri/agentflow/internal/core/workflow/expr.go` | Base para interpolacao, regras, condicoes e bindings de skills. |
| Grafo e plano | `/Users/yuri/git/diasYuri/agentflow/internal/core/workflow/graph.go`, `/Users/yuri/git/diasYuri/agentflow/internal/core/workflow/plan.go` | Reusar o conceito de compilacao de spec para plano executavel. |
| Transformacoes | `/Users/yuri/git/diasYuri/agentflow/internal/core/workflow/transform.go` | Reutilizar como base para transformadores de payload, memoria e outputs. |
| Expand/fan-out | `/Users/yuri/git/diasYuri/agentflow/internal/core/workflow/expand.go` | Base para fan-out de tasks, eval batches e experiments. |

### 6.2 Runtime e Supervisao

| Componente AgentFlow | Path | Como reaproveitar no Atlas |
| --- | --- | --- |
| Orquestracao principal | `/Users/yuri/git/diasYuri/agentflow/internal/core/runtime/run_workflow.go` | Modelo de use case para executar plano, validar entrada e persistir estado. |
| Executor | `/Users/yuri/git/diasYuri/agentflow/internal/core/runtime/handlers/execution.go` | Estrutura para ciclo de vida de execucao, checkpoints e finalizacao. |
| Dispatch de nodes | `/Users/yuri/git/diasYuri/agentflow/internal/core/runtime/handlers/dispatch.go` | Base para dispatch de skills, tools, agentes, memoria e MCP. |
| Supervisor de provider | `/Users/yuri/git/diasYuri/agentflow/internal/core/runtime/handlers/provider_supervisor.go` | Essencial para lidar com processos vivos, restart e falhas de provider. |
| Watchdog | `/Users/yuri/git/diasYuri/agentflow/internal/core/runtime/handlers/agent_watchdog.go` | Base para detectar morte silenciosa e soft timeout. |
| State machine | `/Users/yuri/git/diasYuri/agentflow/internal/core/runtime/handlers/state.go` | Base para estado consolidado do run, metrics e timeline. |
| Artefatos | `/Users/yuri/git/diasYuri/agentflow/internal/core/runtime/handlers/artifacts.go` | Reutilizar o padrao de artefatos como saida auditavel. |
| Hooks | `/Users/yuri/git/diasYuri/agentflow/internal/core/runtime/handlers/hooks.go` | Base para before/after hooks em workflows, skills e policies. |

### 6.3 Ports e Contratos

| Componente AgentFlow | Path | Como reaproveitar no Atlas |
| --- | --- | --- |
| Ports de provider | `/Users/yuri/git/diasYuri/agentflow/internal/core/ports/agent.go` | Base para `AgentProvider`, `ExtensionRunner`, `ShellRunner`, `EventSink` e novos ports de memoria/MCP/skills. |
| Ports de worktree | `/Users/yuri/git/diasYuri/agentflow/internal/core/ports/worktree.go` | Base para isolamento de workspace e operacao segura em repositorios. |
| Ports de health | `/Users/yuri/git/diasYuri/agentflow/internal/core/ports/health.go` | Base para health checks de providers, MCP servers e stores. |
| Ports de registry | `/Users/yuri/git/diasYuri/agentflow/internal/core/ports/registry.go` | Base para registries pluggaveis. |

### 6.4 Adaptadores

| Componente AgentFlow | Path | Como reaproveitar no Atlas |
| --- | --- | --- |
| RPC de extensao | `/Users/yuri/git/diasYuri/agentflow/internal/adapters/extension/rpc/runner.go` | Manter como modelo para extensoes TS/JS com contrato RPC versionado. |
| Providers de agente | `/Users/yuri/git/diasYuri/agentflow/internal/adapters/agent/codex/`, `/Users/yuri/git/diasYuri/agentflow/internal/adapters/agent/claude/`, `/Users/yuri/git/diasYuri/agentflow/internal/adapters/agent/pi/`, `/Users/yuri/git/diasYuri/agentflow/internal/adapters/agent/opencode/` | Base para adapters de coding agents e agentes especializados. |
| Fake provider | `/Users/yuri/git/diasYuri/agentflow/internal/adapters/agent/fake/provider.go` | Reuso direto em testes unitarios e testes de integracao. |
| Git worktree | `/Users/yuri/git/diasYuri/agentflow/internal/adapters/worktree/git/provider.go` | Base para execucao isolada, merge e resiliencia em mutacoes de repo. |
| Run repository | `/Users/yuri/git/diasYuri/agentflow/internal/adapters/runrepo/local/repository.go` | Base para persistencia local de runs, checkpoints, artefatos e plan. |
| Event sink JSONL | `/Users/yuri/git/diasYuri/agentflow/internal/adapters/events/jsonl/sink.go` | Base para trilha de auditoria append-only. |
| Loader de spec | `/Users/yuri/git/diasYuri/agentflow/internal/adapters/yaml/loader.go` | Base estrutural para criar o loader JSON do Atlas para specs, manifests e definicoes de skill. |

### 6.5 Infraestrutura

| Componente AgentFlow | Path | Como reaproveitar no Atlas |
| --- | --- | --- |
| Daemon | `/Users/yuri/git/diasYuri/agentflow/internal/daemon/` | Modelo para supervisionar execucoes, expor RPC local e manter estado duravel. |
| Supervisor raiz | `/Users/yuri/git/diasYuri/agentflow/internal/runtime/supervisor.go` | Padrao de supervisao com `suture` para processos e servicos. |
| Web server | `/Users/yuri/git/diasYuri/agentflow/internal/web/`, `/Users/yuri/git/diasYuri/agentflow/web/` | Base para console operacional, inspeccao de runs, memoria e skills. |
| Agent channel | `/Users/yuri/git/diasYuri/agentflow/internal/agentchannel/` | Se Atlas tiver interface conversacional, esse pacote e um bom ponto de partida para sessions, diagnostics e eventos. |
| Workflow ctl | `/Users/yuri/git/diasYuri/agentflow/internal/workflowctl/` | Base para resolucao de refs, schedules e operacoes de CLI. |

### 6.6 Exemplos e Fixtures

| Recurso AgentFlow | Path | Uso no Atlas |
| --- | --- | --- |
| Workflow de resiliencia | `/Users/yuri/git/diasYuri/agentflow/samples/workflows/resilient-agent.yaml` | Referencia conceitual de gestao de falhas, pausas e recuperacao no AgentFlow. |
| Debug de falha de teste | `/Users/yuri/git/diasYuri/agentflow/samples/workflows/test-failure-debugging.yaml` | Referencia conceitual para loops de diagnostico e reparo. |
| Product spec to implementation | `/Users/yuri/git/diasYuri/agentflow/samples/workflows/product-spec-to-implementation.yaml` | Referencia conceitual para converter spec em plano e execucao. |
| Extension echo | `/Users/yuri/git/diasYuri/agentflow/samples/workflows/extension-echo.yaml` | Referencia conceitual de integracao com extensoes JS/TS. |
| Pause on failure | `/Users/yuri/git/diasYuri/agentflow/samples/workflows/pause-on-failure.yaml` | Referencia conceitual para pause/resume e checkpoint. |
| Review changed files | `/Users/yuri/git/diasYuri/agentflow/samples/workflows/review-changed-files.yaml` | Referencia conceitual para fan-out, consolidacao e review distribuido. |
| Security review | `/Users/yuri/git/diasYuri/agentflow/samples/workflows/security-review.yaml` | Referencia conceitual para analise defensiva e triagem de riscos. |
| Extension sample | `/Users/yuri/git/diasYuri/agentflow/samples/extensions/echo/` | Referencia conceitual para o layout de extensoes. |

## 7. Portas Que Atlas Deve Ter

Atlas deve ampliar a lista de portas do AgentFlow. As principais seriam:

- `WorkflowRepository`
- `WorkflowCompiler`
- `RunRepository`
- `EventSink`
- `ArtifactStore`
- `AgentProviderRegistry`
- `ShellRunner`
- `ExtensionRunner`
- `MCPClientRegistry`
- `MCPServerRegistry`
- `SkillRepository`
- `SkillExecutor`
- `SkillRegistry`
- `MemoryRepository`
- `MemoryIndex`
- `EmbeddingProvider`
- `VectorStore`
- `PolicyEngine`
- `Evaluator`
- `RewardCollector`
- `TelemetrySink`
- `WorkspaceProvider`
- `Scheduler`
- `Clock`

Regra de ouro: todo sistema externo ou persistencia entra por porta, nunca direto no core.

## 8. Modelo de Workflow do Atlas

O Atlas pode reaproveitar a ideia de workflows do AgentFlow, mas o DSL deve ser JSON nativo, mais facil de gerar dinamicamente e mais simples de manipular por agentes e ferramentas.

### 8.1 Tipos de unidades executaveis

- `agent`
- `skill`
- `tool`
- `bash`
- `extension`
- `mcp`
- `transform`
- `map`
- `approval`
- `noop`
- `evaluate`
- `remember`
- `retrieve`
- `checkpoint`

### 8.2 Propriedades de um node

Cada node precisa carregar:

- `id`
- `kind`
- `depends_on`
- `when`
- `timeout`
- `retries`
- `continue_on_error`
- `policy`
- `sandbox`
- `inputs`
- `outputs`
- `artifacts`
- `permission`
- `provider`
- `model`
- `skill`
- `extension`
- `operation`
- `mcp_server`
- `tool`
- `memory_scope`
- `learning_hint`

### 8.3 Regras de compilacao

- workflow spec deve ser validada antes da execucao;
- expressao deve ser resolvida em um contexto tipado;
- dependencias devem virar DAG ou grafo composto;
- loops e fan-out devem ser explicitados;
- qualquer uso de side effect deve ser declarativo;
- nodos de leitura e escrita devem ser distinguidos quando possivel.

### 8.4 Recomendaçao de DSL

O Atlas deve manter JSON como formato principal desde o inicio, porque isso facilita a geracao dinamica de DSL por agentes, a composicao programatica de workflows e a interoperabilidade com ferramentas e APIs. Com o tempo, o sistema pode aceitar:

- JSON para declaracao humana, API e fixtures;
- manifests JSON para skills;
- schemas JSON para validacao;
- templates para prompts;
- exportacao visual ou textual quando necessario, sem mudar o formato canonico do dominio.

### 8.5 Contrato JSON Canonico

O JSON do Atlas deve ser deliberadamente simples de gerar e editar por agentes. O formato canonico deve preferir objetos pequenos, arrays bem definidos e enums claros.

Estrutura sugerida:

```json
{
  "version": "1",
  "kind": "task",
  "id": "task_01",
  "objective": "resolver uma atividade",
  "context": {
    "inputs": {},
    "memory": {},
    "capabilities": ["agent", "skill", "mcp", "extension"]
  },
  "policy": {
    "mode": "general",
    "risk": "medium",
    "requires_approval": false
  },
  "nodes": [
    {
      "id": "plan",
      "kind": "skill",
      "skill": "planner",
      "outputs": ["strategy"]
    },
    {
      "id": "act",
      "kind": "agent",
      "provider": "codex",
      "depends_on": ["plan"]
    }
  ],
  "memory": {
    "write_back": true,
    "scope": "task"
  }
}
```

Regras do contrato:

- `version` define a compatibilidade do formato;
- `kind` define o tipo de tarefa ou atividade;
- `objective` e o alvo principal a ser atingido;
- `context` carrega informacoes recuperadas e capacidades disponiveis;
- `policy` governa risco, aprovacao e limites;
- `nodes` descreve o grafo executavel ou o plano de acao;
- `memory` define o que pode ser persistido ou reutilizado;
- o schema JSON deve validar o formato antes da execucao;
- o runtime deve aceitar que um agente gere ou modifique esse JSON dinamicamente durante a operacao, desde que passe pela validacao.

### 8.6 Schemas JSON Core

Atlas deve versionar os schemas centrais como parte da API publica do sistema. Esses schemas nao precisam nascer gigantes, mas precisam existir desde o inicio para que agentes possam gerar planos validos sem depender de parsing fragil.

Schemas obrigatorios:

- `atlas.task.v1.json`: envelope de tarefa, objetivo, contexto, politica e grafo;
- `atlas.workflow.v1.json`: plano executavel com nodes, dependencias, inputs e outputs;
- `atlas.skill.v1.json`: manifesto de skill, contrato, permissao, exemplos e avaliadores;
- `atlas.memory_item.v1.json`: item de memoria com origem, escopo, conteudo, tags e validade;
- `atlas.event.v1.json`: evento append-only emitido pelo runtime;
- `atlas.artifact.v1.json`: metadados de artefato produzido por runs, tools ou skills;
- `atlas.policy.v1.json`: limites, permissoes, aprovacao e risco;
- `atlas.tool_call.v1.json`: chamada de tool interna, MCP ou extensao;
- `atlas.provider_response.v1.json`: resposta normalizada de LLM, coding agent ou tool agent.

Cada schema deve ter `version`, `kind`, `id`, `created_at` quando persistido, e `metadata` opcional. Campos desconhecidos devem ser rejeitados em objetos de contrato publico, exceto dentro de `metadata`, `input`, `output` e `provider_metadata`.

### 8.7 Contrato de Tools

Tools sao capacidades acionaveis pelo Atlas. Elas podem ser internas, MCP, extensoes TS/JS, comandos locais controlados ou adapters especializados.

Contrato minimo de uma tool:

```json
{
  "name": "memory.search",
  "version": "1",
  "description": "Busca memoria relevante para a tarefa atual",
  "input_schema": {},
  "output_schema": {},
  "permissions": ["memory.read"],
  "side_effects": "none",
  "timeout_ms": 10000,
  "retries": 1
}
```

Regras:

- `side_effects` deve ser `none`, `read`, `write`, `execute`, `network` ou `repo_mutation`;
- tools com side effect diferente de `none` precisam de politica explicita;
- toda chamada deve gerar `tool_call.started` e `tool_call.finished`;
- toda chamada deve carregar `trace_id`, `run_id`, `node_id` e `attempt`;
- output deve passar por schema antes de entrar no contexto;
- erro de tool deve ser dado do runtime, nao panic ou falha irreparavel.

## 9. Skills Como Primeiro Classe

Skills precisam ser uma unidade propria, nao apenas um prompt em arquivo.

### 9.1 Definicao

Uma skill e um pacote versionado que pode conter:

- manifesto;
- descricao;
- contrato de entrada e saida;
- templates;
- prompts;
- exemplos;
- testes;
- avaliadores;
- dependencias;
- permissao requerida;
- politica de execucao;
- referencias a workflows ou MCP tools.

### 9.2 Ciclo de Vida

1. draft
2. validated
3. tested
4. evaluated
5. promoted
6. deprecated
7. archived

### 9.3 Regras

- skills devem ser versionadas semanticamente;
- skill quebrada nao pode substituir skill em producao sem promocao explicita;
- skill pode chamar workflow, MCP, extensao, agente ou memoria;
- skill deve ter contrato observavel de entrada/saida;
- skill precisa ter um evaluator associado, quando possivel.

### 9.4 Estrutura de arquivo sugerida

```text
.atlas/skills/<skill-name>/
  skill.json
  skill.md
  prompts/
  examples/
  tests/
  policies/
```

## 10. Memoria

Memoria e um sistema, nao um campo solto.

### 10.1 Camadas de memoria

**Memoria operacional**

- estado do run;
- nodes executados;
- checkpoints;
- variaveis do contexto;
- artefatos imediatos.

**Memoria episodica**

- runs concluidos;
- conversas;
- resultados de skills;
- historico de execucoes.

**Memoria semantica**

- fatos consolidados;
- resumos;
- regras de heuristica;
- conhecimento sobre repositorio, workspace e dominios.

**Memoria de politica**

- estrategias vencedoras;
- pesos de decisao;
- escolhas de routing;
- configuracoes aprendidas por contexto.

### 10.2 Requisitos de implementacao

- toda memoria precisa ter origem e timestamp;
- leitura de memoria deve ser recuperavel e auditavel;
- escrita de memoria deve poder ser compactada;
- memoria de longo prazo precisa de mecanismo de relevancia;
- memorizacao precisa ser separada do raciocinio;
- qualquer item sensivel precisa ser redigido antes de persistir ou expor.

### 10.3 Storage recomendado

Comece com:

- SQLite para memoria operacional e episodica;
- FTS para busca textual;
- um indice vetorial atras de porta;
- store de artefatos no filesystem ou object store.

Evolua para:

- Postgres + pgvector quando precisar de multi-node ou maiores volumes;
- um vector store dedicado se a escala justificar.

### 10.4 Strutura de memoria sugerida

- fatos estruturados;
- resumos por run;
- embeddings de trechos relevantes;
- traces de tool calls;
- scores de utilidade;
- pesos de recorrencia;
- vinculos a skills e workflows.

### 10.5 Registro de Memoria

Todo item de memoria deve ser armazenado em formato estruturado, com origem clara e escopo explicito.

Formato minimo:

```json
{
  "version": "1",
  "kind": "memory_item",
  "id": "mem_01",
  "scope": "session",
  "source": {
    "type": "run",
    "id": "run_01"
  },
  "content": {
    "summary": "preferencia ou fato aprendido",
    "data": {}
  },
  "tags": ["preference", "strategy"],
  "confidence": 0.8,
  "expires_at": null,
  "created_at": "2026-01-01T00:00:00Z"
}
```

Escopos suportados:

- `task`: vale apenas durante uma tarefa;
- `session`: vale para uma conversa ou interacao continuada;
- `project`: vale para um workspace, repositorio ou dominio;
- `global`: vale para o usuario ou instalacao;
- `policy`: influencia roteamento, estrategias e escolhas futuras.

### 10.6 Politica de Leitura e Escrita

- leitura de memoria deve declarar escopo e motivo;
- escrita de memoria deve ocorrer no fim de uma etapa ou run, nunca no meio de uma resposta instavel;
- itens sensiveis devem ser redigidos antes de indexacao;
- memoria recuperada deve entrar no contexto com fonte e score;
- compactacao deve preservar origem, data e evidencias;
- contradicoes devem gerar novo item com relacao explicita, nao sobrescrever silenciosamente.

## 11. Auto-Improvement e RL

Reinforcement learning deve ser tratado como uma camada de otimizacao, nao como o mecanismo primario do sistema.

### 11.1 Sequencia correta

1. telemetria completa;
2. replay de execucoes;
3. avaliacao offline;
4. heuristicas e ranking;
5. bandits / policy selection;
6. otimizacao de politicas;
7. RL mais amplo, se houver dados e maturidade suficientes.

### 11.2 Sinais de recompensa

O Atlas deve construir reward signals a partir de:

- testes passando ou falhando;
- lint e formato;
- qualidade de diff;
- cobertura de validacao;
- reducao de retrabalho;
- tempo ate conclusao;
- aprovacao humana;
- taxa de rollback;
- taxa de falha de provider;
- estabilidade de workflow;
- sucesso de merge;
- acuracia de recuperacao de memoria.

### 11.3 Regras de seguranca do loop de aprendizado

- nenhuma politica deve ser promovida sem avaliacao;
- nenhuma habilidade deve auto-publicar sem gate;
- nenhum modelo de decisao deve ser alterado no caminho quente sem rollback;
- o sistema deve guardar trace da decisao anterior e da decisao nova;
- experimento sempre com identificador e escopo.

### 11.4 Modelo de implementacao

O melhor caminho e usar:

- evaluators deterministas;
- ranking heuristico;
- experiment framework;
- logs de replay;
- armazenamento de features;
- aprendizado fora da trajetoria principal.

### 11.5 Avaliacao, Replay e Promocao

O loop de melhoria deve operar fora do caminho quente por padrao.

- cada run deve produzir `evaluation_record` com objetivo, plano, resultado, custo, latencia, erros e feedback;
- replay deve reexecutar o mesmo input contra uma nova politica ou skill em ambiente controlado;
- uma estrategia so pode ser promovida se melhorar metricas definidas sem aumentar risco acima do limite;
- regressao em seguranca, custo extremo ou falha de schema bloqueia promocao;
- toda promocao deve gerar artifact com versao anterior, versao nova, criterio e rollback;
- politicas experimentais devem ter escopo limitado por usuario, projeto, skill ou tipo de tarefa.

Metricas iniciais:

- `task_success`;
- `user_acceptance`;
- `tool_error_rate`;
- `provider_error_rate`;
- `cost_usd`;
- `duration_ms`;
- `memory_hit_quality`;
- `schema_validity`;
- `approval_rejections`;
- `rollback_rate`.

## 12. MCP

MCP deve ser parte central do Atlas.

### 12.1 Atlas como MCP server

Atlas pode expor capacidades como:

- listar skills;
- consultar workflows;
- iniciar run;
- ler status de run;
- ler logs;
- ler artefatos;
- buscar memoria;
- gravar memoria;
- propor plano;
- executar skill;
- consultar policies;
- registrar feedback;
- inspecionar extensoes;
- listar ferramentas disponiveis.

### 12.2 Atlas como MCP client

Atlas tambem deve ser cliente de servidores MCP externos, por exemplo:

- repositórios;
- issue trackers;
- CI/CD;
- docs;
- chat systems;
- bancos de dados;
- sistemas de observabilidade.

### 12.3 Modelo de integracao

O ideal e um pacote dedicado como:

```text
internal/adapters/mcp/
  server/
  client/
  transport/
  registry/
  permissions/
  resources/
```

### 12.4 Regras de MCP

- toda tool deve ter nome versionado e escopo claro;
- toda resource deve ter ownership;
- toda chamada externa deve ter timeout e tracing;
- permissao deve ser declarativa;
- secrets nao podem vazar em respostas, logs ou resources;
- o servidor MCP deve ser capaz de rodar em stdio e HTTP streamable, se necessario.

### 12.5 Ponto de partida de lib

Recomenda-se escolher um SDK Go de MCP que suporte ao menos:

- tools;
- resources;
- prompts;
- stdio transport;
- streamable HTTP ou SSE;
- schemas JSON tipados.

Se o SDK escolhido nao cobrir tudo, mantenha o protocolo encapsulado atras de portas, nunca espalhado no core.

### 12.6 Contrato Operacional MCP

Atlas deve expor MCP como uma superficie de integracao, mas o core nao deve depender do SDK MCP.

Capabilities expostas pelo Atlas:

- `atlas.tasks.create`;
- `atlas.tasks.status`;
- `atlas.tasks.cancel`;
- `atlas.skills.list`;
- `atlas.skills.run`;
- `atlas.memory.search`;
- `atlas.memory.write`;
- `atlas.artifacts.read`;
- `atlas.policies.inspect`;
- `atlas.feedback.record`.

Regras operacionais:

- tools MCP registradas devem virar `ToolDescriptor` interno;
- resources MCP devem ser lidos com timeout e redaction;
- prompts MCP podem alimentar skills, mas nao devem virar regra de dominio;
- nomes devem usar namespace versionado, como `atlas.memory.search.v1`;
- autorizacao deve ser avaliada antes de cada chamada;
- erro de transporte MCP deve ser separado de erro funcional da tool;
- servidor MCP deve suportar stdio no MVP e deixar HTTP streamable como adaptador posterior.

## 13. Extensoes TS/JS

Atlas deve manter o conceito de extensoes externas para nao encher o core de casos de uso pontuais.

### 13.1 Contrato

As extensoes devem rodar com:

- manifest versionado;
- schema de entrada;
- schema de saida;
- contexto do run;
- contexto do node;
- working dir;
- permissao declarada;
- logging estruturado;
- limite de output;
- timeout;
- modo one-shot ou server.

### 13.2 Reuso do AgentFlow

O melhor ponto de partida e `internal/adapters/extension/rpc/runner.go`. Ele ja oferece um modelo claro:

- one-shot;
- server persistente;
- request/response JSON-RPC;
- isolamento de stdout/stderr;
- controle de modo por node.

### 13.3 Regras de seguranca

- extensao nao pode escapar do diretorio autorizado;
- extensao nao pode receber segredo sem necessidade;
- extensao deve ser abortada em timeout;
- extensao deve publicar logs em stderr;
- extensao deve ser versionada e reproduzivel.

### 13.4 Ciclo de Vida de Extensoes

Extensoes devem seguir um ciclo operacional previsivel:

1. `discover`: localizar extensoes em `.atlas/extensions` e no diretorio do usuario;
2. `install`: instalar dependencias fora do core, com manifesto travado;
3. `validate`: validar `extension.json`, schemas e permissoes;
4. `run`: executar em modo one-shot ou server;
5. `reload`: reiniciar processo server quando manifesto ou codigo mudarem;
6. `deprecate`: marcar versoes antigas sem quebrar runs existentes;
7. `remove`: remover apenas quando nao houver dependencias ativas.

Manifesto minimo:

```json
{
  "version": "1",
  "name": "calendar",
  "runtime": "bun",
  "entrypoint": "src/main.ts",
  "operations": ["create_event", "list_events"],
  "permissions": ["network", "external_api"],
  "input_schema": {},
  "output_schema": {}
}
```

## 14. Coding Agents

Atlas deve conectar coding agents como providers ou como tools de alto nivel, mas sem transformar a plataforma em um framework de engenharia de software. O foco principal continua sendo um agente geral; coding agents entram quando a tarefa exigir geracao, modificacao ou validacao de software.

### 14.1 Categorias

- agentes de raciocinio e planejamento;
- agentes de edicao e implementacao;
- agentes de review;
- agentes de debugging;
- agentes de segurança;
- agentes de documentacao;
- agentes especializados por provider.

### 14.2 Padrão de adaptador

Reaproveitar o padrao de:

- `internal/adapters/agent/codex/`
- `internal/adapters/agent/claude/`
- `internal/adapters/agent/pi/`
- `internal/adapters/agent/opencode/`

Esses adapters mostram como manter o protocolo do provider fora do core.

### 14.3 Interface minima

Um provider precisa oferecer:

- run;
- liveness/health;
- timeout;
- reporting de usage;
- liveness de subprocesso quando aplicavel;
- metadados de resposta;
- capacidade de operar com sandbox e working dir.

### 14.4 Modelo de Provider LLM

Atlas deve criar contratos internos proprios e usar SDKs apenas nos adapters.

Tipos de provider:

- `GeneralAgentProvider`: raciocinio geral, planejamento, resposta e sintese;
- `CodingAgentProvider`: implementacao, edicao, refatoracao, testes e revisao de software;
- `ToolAgentProvider`: provider especializado em tool calling ou execucao de tarefas estreitas;
- `EmbeddingProvider`: embeddings para memoria e recuperacao;
- `EvaluatorProvider`: julgamento automatizado e scoring quando evaluators deterministicos nao bastarem.

Roteamento deve considerar:

- tipo de tarefa;
- risco e permissao;
- custo estimado;
- latencia esperada;
- contexto maximo;
- suporte a structured output;
- suporte a tool calling;
- historico de falhas;
- qualidade observada em tarefas semelhantes.

Regra arquitetural: SDKs oficiais de OpenAI, Anthropic ou outros providers podem ser usados, mas somente em `internal/adapters/agent/...` ou pacote equivalente. O core deve falar apenas com portas internas.

## 15. Resiliencia Operacional

Resiliencia nao e feature secundaria. E requisito central.

### 15.1 Mecanismos

- supervisao de processos;
- watchdog de liveness;
- soft timeout;
- retries limitados;
- circuit breaker;
- pause/resume;
- checkpoint frequente;
- persistencia append-only;
- idempotencia em operacoes criticas;
- bounded concurrency;
- cancelamento cooperativo;
- fallback de provider.

### 15.2 Reuso direto

Os melhores blocos do AgentFlow para isso sao:

- `internal/core/runtime/handlers/provider_supervisor.go`
- `internal/core/runtime/handlers/agent_watchdog.go`
- `internal/daemon/circuit_breaker.go`
- `internal/runtime/supervisor.go`
- `internal/core/runtime/handlers/execution.go`

### 15.3 Regras

- nenhum provider pode travar o sistema inteiro;
- nenhum workflow pode matar o daemon;
- a perda de um processo nao deve apagar o estado do run;
- falha de extensao nao deve invalidar memoria persistida;
- falha de MCP nao deve corromper o workflow principal.

## 16. Persistencia e Estado

Atlas precisa separar estado mutavel de artefatos auditaveis.

### 16.1 Estado minimo

- run metadata;
- workflow spec compilada;
- checkpoints;
- status de node;
- metrics;
- timeline;
- artifacts;
- memory events;
- skills executadas;
- feedback coletado.

### 16.2 Recomendacao

- event log append-only;
- snapshot de checkpoint por run;
- resumo final consolidado;
- artifact index;
- referencia imutavel para arquivos produzidos.

### 16.3 Reuso do AgentFlow

`internal/adapters/runrepo/local/repository.go` e a melhor base para o modelo local-first.

### 16.4 Maquina de Estados do Run

O runtime deve tratar runs como uma maquina de estados explicita.

Estados:

- `created`: tarefa aceita e persistida;
- `planning`: Atlas esta compondo plano ou DSL JSON;
- `validating`: schema, permissoes e dependencias em validacao;
- `queued`: run pronto para execucao;
- `running`: nodes em execucao;
- `waiting_tool`: aguardando resposta de tool externa;
- `waiting_approval`: aguardando aprovacao humana;
- `paused`: pausado por politica, falha recuperavel ou pedido manual;
- `succeeded`: objetivo concluido;
- `failed`: falha terminal;
- `cancelled`: cancelado pelo usuario ou sistema.

Transicoes invalidas devem ser rejeitadas e registradas como evento. Resume so deve ser permitido a partir de `paused` ou `waiting_approval`, com checkpoint valido.

## 17. Observabilidade

Atlas deve ser explicavel por desenho.

### 17.1 Sinais

- logs estruturados;
- eventos append-only;
- metrics por run, node, skill, provider e MCP server;
- traces distribuiveis;
- bundles de diagnostico;
- timeline de execucao;
- artefatos de depuracao.

### 17.2 Implementacao recomendada

- `slog` para logs;
- OpenTelemetry para traces;
- metrics via `otel` ou Prometheus;
- JSONL para audit trail;
- artifacts versionados por run;
- redaction para tudo que cruza trust boundary.

### 17.3 Contrato de Evento

Todo evento persistido deve seguir um envelope comum:

```json
{
  "version": "1",
  "id": "evt_01",
  "type": "node.started",
  "run_id": "run_01",
  "node_id": "plan",
  "trace_id": "trace_01",
  "ts": "2026-01-01T00:00:00Z",
  "data": {}
}
```

Eventos minimos:

- `task.created`;
- `run.planning`;
- `run.validating`;
- `run.started`;
- `node.started`;
- `tool_call.started`;
- `tool_call.finished`;
- `provider.started`;
- `provider.finished`;
- `memory.read`;
- `memory.write`;
- `approval.requested`;
- `run.paused`;
- `run.finished`;
- `run.failed`.

Campos obrigatorios: `version`, `id`, `type`, `run_id`, `trace_id`, `ts`. Eventos que atravessam trust boundary devem passar por redaction antes de armazenamento ou streaming.

## 18. Qualidade de Codigo

Atlas deve ser rigidamente testavel e previsivel.

### 18.1 Regras de engenharia

- Go no core;
- interfaces pequenas;
- dependencias explicitamente injetadas;
- sem globals mutaveis;
- sem efeitos colaterais no dominio;
- arquivos pequenos e focados;
- erros com contexto e wrapping;
- contexto sempre propagado;
- cancelamento sempre suportado;
- concorrencia bounded e visivel.

### 18.2 Testes

Obrigatorios:

- unit tests para core puro;
- table-driven tests;
- contract tests para ports;
- integration tests para adapters;
- e2e tests para CLI/daemon/workflow;
- regressao para bugs de runtime;
- fuzzing para parser/expressions/JSON quando fizer sentido.

### 18.3 Gates de CI

- `gofmt`
- `go test ./...`
- `go vet ./...`
- `go test -race`
- `go test -tags=e2e ...` quando aplicavel
- checagem de modulos e dependencia limpa

### 18.4 Regras de boundary

O core nao pode importar:

- CLI;
- daemon;
- filesystem direto;
- `os/exec` direto;
- UI;
- implementacao concreta de provider;
- SDK de extensao;
- SDK de MCP.

## 19. Recomendacoes de Bibliotecas

### 19.1 Manter do AgentFlow

Essas escolhas ja estao validadas no repositorio:

- `github.com/spf13/cobra` para CLI;
- `github.com/thejerf/suture/v4` para supervisao;
- `github.com/expr-lang/expr` para expressao e template logic;
- `encoding/json` como formato canonico de specs e contratos;
- `github.com/santhosh-tekuri/jsonschema/v5` ou equivalente para validacao de schemas JSON;
- `github.com/invopop/jsonschema` se a geracao de schema a partir de tipos for util;
- `modernc.org/sqlite` para SQLite puro Go;
- `github.com/google/uuid` para IDs quando necessario;
- `golang.org/x/sync` para controle de concorrencia;
- `log/slog` para logging.

### 19.2 Candidatas para adicionar

Use apenas se a necessidade for real.

- `go.opentelemetry.io/otel` para observabilidade padrao;
- `github.com/pressly/goose` ou `golang-migrate/migrate` para migrations;
- `github.com/oklog/ulid/v2` se voce quiser IDs ordenaveis;
- `github.com/mark3labs/mcp-go` ou um SDK MCP equivalente com suporte a server/client;
- `pgx/v5` se o Atlas precisar de Postgres;
- `github.com/jackc/pgx/stdlib` se quiser sql.DB com Postgres;
- `github.com/stretchr/testify` apenas se o repositorio ja usar esse estilo;
- `github.com/google/go-cmp/cmp` para asserts mais precisos;
- `github.com/secureworks/whosonfirst` ou similares nao fazem sentido aqui, evitar deps nao essenciais;
- `github.com/zeebo/blake3` apenas se hashing rapido virar gargalo real.

### 19.3 O que eu evitaria

- framework de DI pesado;
- ORM grande;
- abstracoes genericas demais no dominio;
- vector DB acoplada sem porta;
- SDK de provider no core;
- dependencia de runtime JS no core;
- camada RPC sem contrato versionado.

## 20. Estrutura de Dados e IDs

### 20.1 IDs

Recomendacao:

- run IDs ordenaveis;
- skill IDs estaveis e legiveis;
- memory item IDs content-addressed quando possivel;
- artifact IDs imutaveis;
- node instance IDs explicitos;
- experiment IDs versionados.

### 20.2 Versionamento

Todo artefato importante precisa ter:

- version;
- schema;
- timestamp;
- origin;
- owner;
- status;
- hash ou assinatura quando apropriado.

## 21. Seguranca

Atlas deve assumir que qualquer execucao pode ser perigosa.

### 21.1 Principios

- read-only por padrao;
- escalacao explicita;
- secrets redigidos;
- comandos shell rastreados;
- extensoes e MCP com permissao;
- network off por padrao quando viavel;
- workspace isolado quando mutando repositorios;
- audit trail para tudo.

### 21.2 Zonas de confianca

- core confiavel;
- adapters nao confiaveis por definicao;
- extensoes semiexternas;
- MCP externo nao confiavel;
- providers de agente nao confiaveis;
- artefatos devem ser tratados como entrada potencialmente maliciosa.

### 21.3 Modelo de Permissoes

Permissoes devem ser explicitas e avaliadas antes de qualquer efeito colateral.

Niveis iniciais:

- `read`: leitura de contexto, artefatos e memoria permitida;
- `write`: escrita em artefatos ou saidas controladas;
- `execute`: execucao local controlada;
- `network`: acesso a rede;
- `filesystem`: leitura ou escrita fora do sandbox padrao;
- `repo_mutation`: alteracao de repositorio ou worktree;
- `external_api`: chamada a API externa;
- `memory_write`: persistencia em memoria de longo prazo;
- `approval_required`: exige aprovacao humana antes de executar.

Politica padrao:

- leitura local e memoria de tarefa podem ser permitidas por padrao;
- rede, execucao local, mutacao de repo e APIs externas exigem declaracao;
- qualquer acao com segredo deve redigir logs e artifacts;
- permissoes podem ser concedidas por task, workflow, skill, tool ou node;
- negacao explicita sempre vence permissao herdada.

## 22. UX e Superficies

Atlas pode ter varias superficies, mas o core nao deve depender delas.

- CLI para operacao e automacao;
- daemon para background;
- web para inspeccao e controle;
- TUI para fluxo rapido local;
- MCP para integracao com outros agentes;
- extensoes para ecossistema aberto.

Se houver UI, ela deve ler do mesmo modelo de dominio, nunca de uma fonte paralela de verdade.

## 23. Gateways do Atlas

Atlas deve suportar gateways como superficies de entrada e saida, semelhantes ao papel que Hermes/OpenClaw exercem em interfaces conversacionais. Gateways nao devem conter regra de decisao do agente; eles traduzem eventos externos para comandos internos e traduzem eventos do Atlas para respostas no canal.

### 23.1 Principios de Gateway

- gateway nao decide estrategia, apenas entrega input ao core;
- gateway deve autenticar usuario/canal antes de abrir tarefa;
- gateway deve persistir correlacao entre mensagem externa, session e run;
- gateway deve streamar status quando o canal suportar;
- gateway deve suportar aprovacao humana quando uma acao exigir permissao;
- gateway deve aplicar redaction antes de enviar logs, traces ou artefatos ao usuario;
- gateway deve ser substituivel sem alterar core, memoria, skills ou runtime.

### 23.2 Gateway Web

Stack recomendada:

- React;
- Bun;
- Vite;
- Tailwind CSS;
- shadcn/ui;
- TanStack Query para server state;
- EventSource/SSE ou WebSocket para eventos em tempo real;
- lucide-react para icones;
- Biome para lint/format se o projeto seguir o padrao atual do AgentFlow web.

Estrutura sugerida:

```text
web/
  src/
    app/
    components/
    features/
      conversation/
      tasks/
      memory/
      skills/
      approvals/
      artifacts/
      settings/
    lib/
    types/
```

Experiencia esperada:

- inbox/conversa para iniciar tarefas gerais;
- painel de runs com estado, timeline e eventos;
- approval queue para acoes sensiveis;
- explorador de memoria com origem e score;
- catalogo de skills e tools;
- visualizacao de artefatos;
- console de gateways e providers;
- modo diagnostico para traces, tool calls e provider failures.

API minima entre Web Gateway e Atlas:

- `POST /v1/tasks`;
- `GET /v1/tasks/{id}`;
- `POST /v1/tasks/{id}/cancel`;
- `POST /v1/tasks/{id}/approve`;
- `POST /v1/tasks/{id}/reject`;
- `GET /v1/tasks/{id}/events`;
- `GET /v1/skills`;
- `GET /v1/memory/search`;
- `GET /v1/artifacts/{id}`;
- `GET /v1/providers/health`.

Reuso do AgentFlow:

- usar `/Users/yuri/git/diasYuri/agentflow/web/` como referencia de app React/Vite/Bun;
- usar `/Users/yuri/git/diasYuri/agentflow/internal/web/` como referencia de servidor local, assets e rotas;
- usar `/Users/yuri/git/diasYuri/agentflow/internal/web/sse/` como referencia de streaming de eventos;
- usar `/Users/yuri/git/diasYuri/agentflow/internal/agentchannel/` como referencia para sessions, messages, approvals e diagnostics.

### 23.3 Gateway Telegram

O gateway Telegram deve permitir uso conversacional do Atlas em chats privados ou grupos autorizados, no estilo Hermes.

Responsabilidades:

- receber mensagens, comandos, anexos e callbacks;
- mapear `chat_id`, `user_id`, `message_id` e `thread_id` para uma session do Atlas;
- criar tasks a partir de mensagens naturais;
- enviar progresso compacto enquanto o run executa;
- pedir aprovacao por inline keyboard quando uma acao exigir permissao;
- entregar resultados, artefatos e resumos;
- suportar cancelamento e status por comando.

Comandos iniciais:

- `/start`: registrar conversa;
- `/new`: iniciar nova tarefa;
- `/status`: consultar run ativo;
- `/cancel`: cancelar run ativo;
- `/approve`: aprovar acao pendente quando callback nao for suficiente;
- `/reject`: rejeitar acao pendente;
- `/memory`: consultar memoria vinculada ao chat;
- `/skills`: listar skills disponiveis.

Estrutura sugerida:

```text
internal/gateways/telegram/
  client.go
  gateway.go
  handlers.go
  callbacks.go
  sessions.go
  rendering.go
  security.go
```

Regras operacionais:

- usar long polling no MVP e webhook como modo de producao;
- armazenar token em secret/env, nunca em config persistida;
- limitar chats autorizados por allowlist;
- rate limit por usuario e chat;
- tratar anexos como artefatos nao confiaveis;
- mensagens longas devem ser resumidas e artefatos devem ser linkados;
- callbacks de aprovacao precisam carregar run id, action id e nonce;
- todo envio ao Telegram deve ser idempotente por correlation id.

Porta interna recomendada:

```go
type GatewayService interface {
    SubmitMessage(ctx context.Context, input GatewayMessage) (GatewayResult, error)
    Approve(ctx context.Context, input GatewayApproval) error
    Reject(ctx context.Context, input GatewayApproval) error
    Cancel(ctx context.Context, input GatewayRunRef) error
}
```

Reuso do AgentFlow:

- usar `/Users/yuri/git/diasYuri/agentflow/internal/slack/` como referencia de adapter de canal externo;
- usar `/Users/yuri/git/diasYuri/agentflow/internal/agentchannel/` como referencia para servico channel-neutral;
- usar `/Users/yuri/git/diasYuri/agentflow/internal/agentchannel/session/` como referencia para resolucao de session;
- usar `/Users/yuri/git/diasYuri/agentflow/internal/agentchannel/events/` como referencia para broker de eventos;
- usar `/Users/yuri/git/diasYuri/agentflow/internal/agentchannel/persistence/` como referencia para persistencia de mensagens, approvals e tool calls.

### 23.4 Boundary dos Gateways

Gateways devem depender de `internal/app` ou de portas de aplicacao, nunca de adapters concretos de LLM, MCP, memoria ou extensoes. O core nao deve importar gateways. Qualquer comportamento comum entre Web e Telegram deve viver em um pacote channel-neutral, semelhante ao papel de `/Users/yuri/git/diasYuri/agentflow/internal/agentchannel/`.

## 24. Estrategia de Reaproveitamento Tecnico

Atlas nao e uma migracao do AgentFlow. E um projeto novo que pode se beneficiar de estruturas, contratos e tecnicas ja validadas no projeto anterior.

### 24.1 Base tecnica inicial

- `internal/core/ports` como referencia de contratos pequenos e testaveis;
- `internal/core/workflow` como referencia para DSL, validacao e planejamento, mas com formato JSON nativo no Atlas;
- `internal/core/runtime` como referencia para execucao, checkpoints e supervisao;
- `internal/adapters/extension/rpc` como referencia para extensoes em JS/TS;
- `internal/adapters/worktree/git` como referencia para isolamento de workspace;
- `internal/adapters/runrepo/local` como referencia para persistencia local-first;
- `internal/adapters/events/jsonl` como referencia para trilha append-only;
- a camada de supervisao e daemon como referencia de resiliencia operacional.

### 24.2 Composicao do novo projeto

- introduzir `skill`;
- introduzir `memory`;
- introduzir `policy`;
- introduzir `learning`;
- introduzir MCP;
- separar adapters por responsabilidade;
- definir um novo DSL JSON, mesmo que inspirado em conceitos do AgentFlow;
- manter compatibilidade apenas quando ela beneficiar o Atlas, nao por obrigacao.

### 24.3 Evolucao da plataforma

- adicionar evaluators;
- adicionar replay e experimento;
- adicionar ranking de estrategias;
- adicionar UI para memoria e skills;
- consolidar auto-improvement.

### 24.4 Maturacao

- estabilizar ABI de extensoes;
- congelar contratos de ports;
- documentar politicas de compatibilidade;
- criar release process e guias de evolucao.

## 25. Contratos de Compatibilidade

### 25.1 Semver

Atlas deve aplicar semver em:

- core engine;
- skill manifests;
- extension protocol;
- MCP namespace;
- run artifact schema;
- event schema.

### 25.2 Deprecacao

Toda quebra deve ter:

- aviso de deprecacao;
- janela de transicao;
- compat layer quando necessario;
- testes de regressao;
- changelog de migacao.

## 26. Resultado Esperado

Se Atlas for bem construído, ele deve permitir:

- compor workflows e skills sem reescrever o core;
- conectar varios coding agents sem acoplar a linguagem deles ao dominio;
- integrar ferramentas externas via MCP sem perder governanca;
- aprender com execucoes anteriores sem virar uma caixa-preta;
- operar com resiliencia e auditabilidade;
- evoluir com extensoes sem quebrar o sistema principal.

## 27. Definicao Pratica de Sucesso

Atlas esta no caminho certo quando:

- uma nova skill pode ser adicionada sem mudar o core;
- uma nova integracao MCP entra como adapter;
- um provider falha e o sistema continua;
- um run pode ser reproduzido a partir de logs, checkpoints e artefatos;
- o sistema aprende sem comprometer previsibilidade;
- o codigo continua pequeno, testavel e com boundaries claras.

## 28. Exemplos JSON Reais

### 28.1 Tarefa Geral

```json
{
  "version": "1",
  "kind": "task",
  "id": "task_research_trip",
  "objective": "comparar opcoes de viagem para uma familia",
  "policy": {
    "mode": "general",
    "risk": "low",
    "requires_approval": false
  },
  "nodes": [
    {
      "id": "retrieve_preferences",
      "kind": "retrieve",
      "memory_scope": "global"
    },
    {
      "id": "compare_options",
      "kind": "agent",
      "provider": "general",
      "depends_on": ["retrieve_preferences"]
    }
  ],
  "memory": {
    "write_back": true,
    "scope": "session"
  }
}
```

### 28.2 Skill + MCP

```json
{
  "version": "1",
  "kind": "workflow",
  "id": "workflow_schedule_meeting",
  "objective": "encontrar horario e criar evento",
  "nodes": [
    {
      "id": "parse_request",
      "kind": "skill",
      "skill": "calendar.parse_request"
    },
    {
      "id": "list_slots",
      "kind": "mcp",
      "mcp_server": "calendar",
      "tool": "calendar.slots.list.v1",
      "depends_on": ["parse_request"]
    },
    {
      "id": "create_event",
      "kind": "mcp",
      "mcp_server": "calendar",
      "tool": "calendar.events.create.v1",
      "depends_on": ["list_slots"],
      "permission": {
        "requires_approval": true,
        "permissions": ["external_api", "write"]
      }
    }
  ]
}
```

### 28.3 Coding Agent Auxiliar

```json
{
  "version": "1",
  "kind": "task",
  "id": "task_improve_extension",
  "objective": "corrigir uma extensao que falha ao consultar uma API",
  "policy": {
    "mode": "general",
    "risk": "high",
    "requires_approval": true
  },
  "nodes": [
    {
      "id": "diagnose",
      "kind": "agent",
      "provider": "general"
    },
    {
      "id": "patch",
      "kind": "agent",
      "provider": "codex",
      "depends_on": ["diagnose"],
      "permission": {
        "permissions": ["repo_mutation", "execute"]
      }
    },
    {
      "id": "evaluate",
      "kind": "evaluate",
      "depends_on": ["patch"]
    }
  ],
  "memory": {
    "write_back": true,
    "scope": "policy"
  }
}
```
