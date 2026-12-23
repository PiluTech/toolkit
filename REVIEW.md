# Revisão

Primeira revisão: olha o diff inteiro uma vez. A segunda olha só o diff da correção.
Todo achado traz prova: `arquivo:linha` e o cenário (entrada ou estado) que dá errado. Sem prova, não é achado.

## Falha grave (bloqueia)

- Apagar fora da lista fechada, em disco do sistema ou em volume não provado externo; seguir link ou reparse point.
- Teste que possa apagar, instalar ou reiniciar algo real.
- Elevar sozinho, pedir senha, ou escrever por um caminho marcado como leitura (`--dry-run` incluído).
- Mudar o sistema sem plano e confirmação, sem backup onde há desfazer, ou com plano diferente do mostrado.
- Download ou execução sem SHA-256 conferido; comando montado com texto de catálogo, receita ou rede sem validação.
- Segredo, token, dado pessoal ou detalhe interno em arquivo, log ou mensagem de commit (o repositório é público).
- Retomada como root com caminho ou binário que o usuário comum consegue trocar.
- Funcionalidade nova na CLI sem a TUI; texto de fora na tela sem `textsafe`.
- Gate que passa com etapa falhando.

Não é falha: o `toolkit diagnostico` mostrar dados da máquina sem máscara (decisão do Paulo).

## Também apontar

- Comportamento novo sem teste, ou bug corrigido sem teste que falhava antes.
- Texto de usuário sem pt-BR, en e es onde o resto do fluxo tem; estado indicado só por cor.

## Não revisar

- `go.sum`, `package-lock.json`, goldens e fixtures em `testdata/`, PNGs e `docs/referencia/` (texto movido).

## Estilo

No máximo 5 comentários de estilo por revisão, e nenhum sobre o que gofmt ou golangci-lint já garantem.
