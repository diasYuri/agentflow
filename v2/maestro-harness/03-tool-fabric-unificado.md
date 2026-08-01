# Maestro Harness 03 — Núcleo de políticas e Tool Fabric

## 1. Resumo

Entregar o núcleo determinístico de políticas e o contrato comum de catálogo, autorização, execução e observação de ferramentas para todos os providers.

## 2. Problema que a fase resolve

`agentchannel` registra tool calls, mas suas ferramentas dependem de DTOs de daemon e cada provider pode ter formato próprio, sem política ou idempotência comum.

## 3. Resultado esperado

Providers recebem ferramentas normalizadas; cada chamada é validada, autorizada, aprovada quando necessário, executada uma vez quando idempotente e registrada de ponta a ponta. O gateway só entrega uma ação ao executor quando a política é aplicável no runner e na credencial concedida.

## 4. Estado atual e lacunas confirmadas

Há `ToolEnvironment`, catálogo local e persistence de calls. Faltam descriptor estável, classificação de risco, resultado por referência, precedência de política e adapter provider-neutral.

## 5. Escopo incluído

PolicyContext mínimo, taxonomia de risco/falha, orçamento, approval gate, tool descriptor, schema, capabilities, autorização, invocation, idempotency key, lifecycle, resultado e artifact reference.

## 6. Fora de escopo

Reimplementar ferramentas de provider, IdP corporativo completo ou permitir execução irrestrita de shell/rede.

## 7. Conceitos e modelo de domínio

Ferramenta declara nome, versão, input/output schema, capability, side effect, escopo e risco. `PolicyDecision` é determinística, versionada e vinculada a ator, ação e orçamento. Invocation é vinculada a task/session e tem chave de idempotência; resultado é payload mascarado ou referência de artefato.

## 8. Arquitetura proposta

`PolicyResolver` resolve escopo, ator, risco, orçamento e aprovação antes de `ToolGateway` criar invocation e chamar um executor port. Runner e secret broker recebem somente o grant necessário para aquela invocation. Provider adapters traduzem descriptors e requests para formatos nativos e devolvem eventos normalizados.

## 9. Módulos, responsabilidades e direção de dependências

Core contém política, descriptors/invocations e invariantes; ports definem resolver, approval, registry/executor e secret grants; app aplica gateway; adapters envolvem workflows, projetos, schedules, Git, SCM/CI e providers.

## 10. Interfaces, APIs, comandos e contratos públicos

Ferramentas publicam schema versionado e capability; APIs permitem listar política efetiva, inspecionar, aprovar e consultar invocations dentro do escopo autorizado. Aprovação referencia uma ação imutável, expira e não pode ser reutilizada.

## 11. Persistência, dados e migrações

Persistir versão de política/descriptor, invocation, status, approval, grant efêmero, idempotency key, correlação e resultado por referência; adaptar tool calls existentes sem quebrar histórico.

## 12. Fluxos principais e casos de falha

Provider solicita → schema valida → política autoriza/aprova → grant é emitido → invocation inicia → executor responde → grant expira → resultado é emitido. Repetição com mesma chave retorna resultado existente; falha de execução é classificada, não repetida cegamente.

## 13. Compatibilidade e estratégia de transição

Encapsular ferramentas atuais como adapters do novo registry; manter nomes públicos e formatos de canal enquanto houver consumidores.

## 14. Plano de implementação em etapas

Taxonomia/PolicyResolver/approval com fakes, descriptor/registry, gateway com fake executor, adapter de ferramentas atuais, grants/idempotência e adapters provider.

## 15. Estratégia de testes

Precedência de política, schema, autorização, expiração de grant, idempotência, approval, máscara de resultado, falha de executor e tradução por provider.

## 16. Critérios de aceitação

Nenhuma ferramenta executa sem ator, escopo e política aplicável; lifecycle completo é auditável; providers usam o mesmo catálogo lógico; revogação impede novas invocations e grants.

## 17. Riscos, decisões pendentes e dependências

Definir papéis mínimos, taxonomia de capabilities, limites de resultado e secret broker; depende das fases 01–02 e Plataforma 01–03.

## 18. Relação com as demais fases

É a ação controlada usada por delegação, política, avaliação e canais.
