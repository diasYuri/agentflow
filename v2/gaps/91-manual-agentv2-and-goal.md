# 91 — Roteiro manual via agente: providers V2 e goal orchestration

## Objetivo

Validar o protocolo `agentv2` com segurança, primeiro usando fake provider determinístico e depois, opcionalmente, um provider real explicitamente autorizado. Não usar repositório de trabalho do usuário; usar cópia ou diretório temporário.

## Fase A — determinística e obrigatória

1. Configurar um fake provider com respostas para: início de sessão, pergunta de refinamento, bloco `<refined>`, spec válida, spec inválida seguida de correção e erro retryable.
2. Executar `agentflow goal` com uma meta curta, respondendo às perguntas como o agente instruir.
3. Confirmar que a execução cria conteúdo em `runs/dynamic/<id>/`, persiste a meta/refined summary/spec e lança o workflow gerado.
4. Observar na timeline: session start/resume, turn start, deltas, retry quando aplicável e terminal único.
5. Simular erro de spec e confirmar healing limitado, erro contextual se esgotar e ausência de loop infinito.
6. Pausar/reiniciar o daemon no ponto previsto pelo fixture e confirmar o comportamento de sessão definido pelo item 02.

## Fase B — provider real, opcional e com autorização explícita

Executar somente se o proprietário autorizar custo/uso externo e o provider estiver autenticado.

- Rodar uma meta inofensiva em diretório vazio: gerar workflow que imprime uma mensagem e valida o resultado.
- Fazer uma conversa que exija uma pergunta de clarificação e responder uma vez.
- Confirmar que o modelo/provider escolhido aparece nos eventos, que não há segredo em artifact/log e que o run final é recuperável.
- Repetir para cada provider oficialmente suportado que esteja instalado (Codex, Claude, Pi, OpenCode); marcar claramente providers não disponíveis, sem tratar como aprovação.

## Critérios de aprovação

- Fake provider cobre sessão, continue prompt, retry, output schema, erro e cancelamento sem rede.
- Cada evento V2 persistido mantém run/node/attempt/session e metadados necessários, com redação de segredo.
- Após o item 02, um workflow normal com `kind: agent` produz os mesmos eventos V2 essenciais; antes disso, registrar como bloqueio conhecido, não como sucesso.
- Nenhum provider real executa ação de escrita, rede ou Git fora da política/escopo explicitamente autorizado.

## Registro obrigatório

O agente deve anexar IDs de execução, sequência de kinds de evento, decisão de fallback/resume e testes realizados. Não anexar transcript completo, tokens de sessão, prompts privados ou conteúdo bruto de provider.
