# 03 — Preservar dependências e opções do chamador ao expandir steps V2

## Prioridade e evidência

**P1.** `ExpandMacros` elimina o nó chamador e clona somente os nós da definição do step. Assim, `depends_on` declarado no nó com `ref` é descartado. Um step chamado após `prepare` pode começar antes de `prepare`; a validação não detecta isso porque a dependência desaparece antes de `BuildPlan`.

Exemplo que hoje perde semântica:

```yaml
nodes:
  - id: prepare
    kind: bash
    command: echo ready
  - id: deploy
    ref: deployment
    params: { target: prod }
    depends_on: [prepare]
```

## Resultado esperado

A expansão deve conservar a semântica do chamador sem criar dependências redundantes ou ciclos. Para um step de vários nós, as dependências externas do chamador entram nos nós-raiz expandidos (nós sem dependência interna). Para um step de um nó, entram nesse único nó.

## Contrato detalhado

- IDs internos e `go_to_if.target` continuam recebendo prefixo como hoje.
- Dependências internas recebem prefixo; dependências externas continuam sem prefixo.
- `caller.depends_on` é acrescentado somente aos nós-raiz, com deduplicação estável.
- Uma dependência externa igual a uma dependência interna prefixada não duplica a aresta.
- `when`, `timeout`, `retries`, `continue_on_error`, `for_each`, `concurrency`, `max_items`, `fail_fast`, permission, resilience e sandbox precisam de uma regra explícita: ou são proibidos no chamador `ref` com erro de validação, ou são aplicados de forma definida. Não podem ser silenciosamente descartados.
- A primeira entrega deve preferir rejeitar campos não suportados no chamador, exceto `id`, `ref`, `params` e `depends_on`; a herança de opções pode ser uma entrega posterior com precedência documentada.

## Implementação

1. Em `internal/core/workflow/expand.go`, classificar dependências de cada clone como internas ou externas antes de prefixar.
2. Anexar as dependências do chamador aos nós-raiz do step expandido.
3. Adicionar validação específica para nó com `ref` e campos que não possuem semântica definida.
4. Garantir que expansão aninhada transfira corretamente dependências externas para o primeiro nível efetivo.
5. Atualizar `docs/workflow-dsl-v2.md` com a regra e com exemplos de step de um e vários nós.

## Critérios de aceite

- O plano do exemplo contém `prepare -> deploy-<root>`.
- Steps lineares preservam ordem interna e aguardam dependências externas.
- Dependências inválidas ainda falham no `Validate`/`BuildPlan` após expansão.
- Steps recursivos, parâmetros ausentes, colisões de ID e ciclos continuam rejeitados.
- Campos sem semântica no chamador nunca são ignorados silenciosamente.

## Testes automatizados obrigatórios

- Unitários de um nó, vários nós, várias raízes, dependência interna, externa e repetida.
- Testes de expansion aninhada e de ciclo introduzido por dependência externa.
- Teste de execução com shell fake que comprova a ordem, não apenas o grafo.
- Regressão de compatibilidade para `samples/workflows/v2-steps.yaml`.
