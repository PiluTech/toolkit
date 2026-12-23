# toolkit — instruções

Ferramenta em Go para preparar máquinas Windows, Linux e macOS com um comando (catálogo YAML, providers, receitas que sobrevivem a reboot, TUI Bubble Tea, bootstraps). Nome provisório, centralizado em `internal/buildinfo`. Repositório `PiluTech/toolkit`, **público**, licença MIT.

Este arquivo só muda quando muda um comando, uma regra ou uma armadilha. O que cada entrega fez fica no PR e em `docs/`.

## Comandos

```sh
./scripts/check.sh          # conferência rápida: mod, gofmt, workflows, vet (3 SOs), golangci-lint, go test -race, bootstraps
./scripts/check_test.sh     # autoteste: o check.sh falha quando uma etapa falha
./scripts/ci.sh             # gate completo (o do CI e da release): check.sh + release, ícone, govulncheck, compilação cruzada
./scripts/instalar-ferramentas.sh   # golangci-lint e shellcheck nas versões de tools.sha256
go test ./internal/<pacote>/ -run <Teste>
UPDATE_GOLDEN=1 go test ./internal/tui/   # regera os goldens; revise o diff
go run ./cmd/toolkit <comando> --dry-run
```

`check.sh` e `ci.sh` são comandos pesados: passam pela vaga de build da máquina (instrução local do agente). Enquanto trabalha, `check.sh`; antes de entregar qualquer PR de código, o `ci.sh` completo uma vez no Mac; o GitHub Actions o repete nos três sistemas.

- Release, build de distribuição, assinatura/notarização e testes demorados rodam no GitHub Actions (grátis em repo público); no Mac fica a conferência antes de entregar (acima) e o que exige a máquina (ícone, permissão, olho humano).

O CI (`.github/workflows/ci.yml`) roda o `ci.sh` em todo PR e push na main, em ubuntu, macOS e Windows, os três obrigatórios. Mudança só em `docs/**` ou `LICENSE` não dispara.

## Como trabalhar

- Teste o que mudou uma vez enquanto trabalha e a suíte inteira uma vez no fim. Não repita teste que já passou. Bug difícil, login, pagamento, dados e migração: confira o quanto precisar.
- Faça só o que foi pedido; o resto que notar vai listado no fim.
- Comentário de outro agente é opinião: confira no código antes de aceitar ou de parar.
- Diga o tempo previsto antes de tarefa longa.
- Revisão segue o `REVIEW.md`.

## Travas

O porquê de quase todas: o toolkit mexe na máquina de quem usa, às vezes como administrador, e apaga e instala coisas.

**Máquina de desenvolvimento e testes**
- Nunca executar instaladores, winget, dism, apt ou reboot de verdade na máquina de desenvolvimento: usar o `exec.Runner` mockado (`internal/exec/exectest`) ou `--dry-run`.
- O limpador de lixeiras nunca apaga nada em disco real nos testes: só em pasta temporária ou volume virtual criados pelo próprio teste; nunca um disco real da máquina (volume virtual: `TOOLKIT_REAL_VOLUME_TEST=1`, macOS, fora do sandbox).
- Teste nunca usa rede real: release e download falsos (`downloadtest`, cliente falso).
- Brecha de teste nunca entra no que é distribuído: nada de modo "permitir local" no download. Os bootstraps não têm gancho de ambiente que mude de onde baixam ou o que conferem: os testes trocam funções numa CÓPIA do script. O `win.ps1` tem só o `TOOLKIT_NO_PATH=1` (não grava o PATH). Não crie outro, porque quem usa poderia ser induzido a ligar.

**Lixeiras (`internal/lixeiras`)**
- Só volumes externos provados; na dúvida, recusa. Nunca o disco do sistema nem outro volume do mesmo disco físico.
- A lista de nomes é fechada (`classify.go`). `System Volume Information`, `lost+found` e `FOUND.nnn` só aparecem, nunca são apagados.
- Nunca seguir link nem reparse point. Só `apagar.go` decide o que sai, item a item, reconferindo a identidade: arquivo e link pelo `os.Root`; pasta por `rmdir_unix.go`/`rmdir_windows.go`, que só tiram pasta vazia (no Windows, por caminho).
- Lista incompleta (erro, corte ou prazo) não tem nada apagável, e pasta cortada ou não lida também não: não se apaga o que não foi visto.
- Outro ponto de montagem ou dispositivo dentro da pasta nunca é atravessado nem apagado.
- Só se marca lixeira com prova no conteúdo quando o nome é ambíguo (`RECYCLER`, `RECYCLED`, `.Trash`). 
- Nunca marcar sozinho lixeira que não é da conta atual: `.Trash`, `.Trashes`, `$RECYCLE.BIN` e `RECYCLER` se separam por uid/SID; a de outra conta, de outro sistema ou vista como root só sai por escolha (`--outra-conta` ou espaço, um a um). O uid se repete entre computadores, então o texto não promete "é sua". Sem prova do dono, recusa; o apagar refaz a prova.
- Recusa imagem de disco, partição EFI/Recovery/reservada e volume sem UUID.
- Só apaga depois da confirmação digitada com o nome do volume; `--sim` só junto de `--volume`, e sem terminal nem `--sim` recusa. Plano que mudou é mostrado de novo (com `--sim`, recusa).

**Privilégio e mudanças no sistema**
- O toolkit nunca se eleva sozinho e nunca pede senha: confere antes e recusa. Elevação só no comando que precisa.
- Leitura vai com `ReadOnly: true` e sem `Elevate`. O `--dry-run` falha fechado.
- Toda mudança mostra o plano antes e pede confirmação; o que tem backup grava antes de escrever; se o estado mudou depois do plano, recusa.
- Gerenciadores: nunca `pacman -Sy` (atualização parcial quebra o sistema); nunca `--ignore-security-hash` (o hash é a garantia do pacote); o brew nunca roda como root (ele próprio não suporta).
- Receitas: sem registrar a retomada não reinicia; só reinicia com `--yes` ou confirmação; no mesmo boot nada avança; etapa interrompida só repete se tiver `check`, uma vez.
- `toolkit update` e o aviso de versão nunca usam sudo; hosts em lista fechada, para um redirecionamento não trocar o binário; a consulta passiva não envia token (não precisa dele).
- Retomada no Linux roda como root: um binário ou caminho que o usuário consiga trocar vira escalada de privilégio, então valide caminhos e donos antes de qualquer mudança (`ErrUnsafeRootPath`, `ErrBinaryMismatch`).
- Privacidade, apps nativos, animações e USB só mudam o que está no catálogo fechado (lista no código); animações só em `HKCU`, para não mexer na máquina inteira.
- USB só aplica se a prova pela árvore PnP mostrar teclado, mouse, disco e demais essenciais ainda permitidos; sem prova, ou com teclado/mouse/HID desmarcado, recusa (a máquina ficaria inutilizável).
- USB: a tarefa de reversão é criada e CONFERIDA antes de gravar qualquer chave; antes dela, o backup é gravado e relido. Falha no meio restaura na hora; se a restauração falhar, tarefa e backup ficam.
- USB: recusa edição Home e política que já exista em `Restrictions`; nunca escreve `DenyUnspecified`, `DenyDeviceIDs` nem regra retroativa.
- Desfazer do USB restaura exatamente o snapshot; sem snapshot íntegro, ou com valor alterado por fora, não escreve nada, e nunca apaga `Restrictions` às cegas (pode deixar a máquina sem teclado).
- `toolkit usb` é experimental e nunca rodou em máquina real; nada se aplica por padrão.

**Rede e download**
- Nada de download sem SHA-256 e nenhum `curl | bash` de terceiros. Nada que contorne licenciamento.
- Valor de catálogo e receita é validado antes de virar comando: nome e versão nunca começam com `-`, `args` vêm sempre depois do arquivo (senão viram opção do instalador).
- Bootstraps: sem hash ou com hash divergente não instalam nada; só no PATH do usuário, nunca `sudo` nem administrador; nunca abrem a TUI em CI.
- `release.sh` só compila com árvore limpa e tag em HEAD (o binário leva esse commit), e só apaga `--out` se for subpasta do repositório.
- Todo texto de fora passa pela limpeza antes de ir à tela, na TUI e na CLI (`textsafe` e `printable`): escape de terminal pode forjar o plano mostrado.
- Análise de rede é só leitura: sem varredura (`nmcli --rescan no`), sem ler senha. IP público e portal cativo só sob pedido, com URL informada pela pessoa: nunca embutir serviço padrão.

**Logs e relatórios**
- O log em arquivo leva só eventos e status, nunca a saída dos comandos, token ou segredo: ele fica no disco e é colado em relatos de erro.
- `toolkit diagnostico` mostra série, UUID, MAC e hostname sem máscara, por decisão do Paulo (é ferramenta de análise). Não "corrija" isso.

**Produto**
- **Toda funcionalidade nova entra TAMBÉM na TUI, nunca só na CLI** (regra do Paulo, 2026-11-14): comando novo ou mudança de fluxo vem com a aba/visão correspondente na TUI (estado, plano, confirmação [s/N] dentro da TUI, avisos de administrador, desfazer), com teste da TUI (View/Update com backend falso) e, fora do SO suportado, a aba dizendo que só existe no outro SO. PR que traga comando sem TUI não está pronto. Antes de entregar, abra a TUI de verdade e confira que a função aparece como o usuário vai usar.
- Padrões de produto: skill `padroes-produto-pilutech` (acessibilidade, localização pt-BR/en/es). Todo PR informa a linha "A11y/l10n".
- Dependências com versão exata no `go.mod` e `go.sum` commitado. Fora da lista do briefing, só com justificativa.

**Publicação**
- Escrever como repositório público, o repositório é público: nada de dado de cliente, segredo, IP, e-mail ou referência a projetos privados em código, docs, testes ou mensagens de commit.
- Release, tag e publicação só com o Paulo (`docs/release.md`). Credenciais de assinatura e notarização nunca no repositório.
- `PRODUTO.md` é o texto público da página do catálogo do site: nada interno, sem preço, sem promessa, só o que o produto já faz. Proponha o texto antes de editar.
- Não editar `docs/briefing.md` nem `docs/proposta.md`.
- Trabalhar por fases do briefing e parar ao fim de cada uma para revisão.

## Armadilhas

- No Windows o `TERM` não existe: não use para decidir se abre a TUI.
- `win.ps1` é só ASCII (o PowerShell 5.1 lê sem BOM como ANSI), usa `throw` e nunca `exit`, e grava o PATH pelo registro, nunca por `SetEnvironmentVariable('Path')`. O `win_test.ps1` não roda no `check.sh` (o Mac não tem PowerShell): roda no job `windows-latest` do CI.
- `unix.sh` executa tudo em `main()` na última linha (download cortado não roda nada).
- Todo comando de apt, dnf, pacman e brew leva `LC_ALL=C`: a classificação de erro lê o texto.
- `sudo -n` sem credencial é `ErrNotElevated`, não travamento esperando senha.
- `os.SameFile` sozinho não prova identidade (ext4 reaproveita inode): use `openVerified`.
- `os.Root` segue link que fica dentro dele: abra cada pasta como raiz própria.
- TUI: letra nova entra primeiro em `keys.go`; um só relógio de quadros (`Theme.Tick()`), nunca tick por seção.
- Arquivos em LF (`.gitattributes`); o shellcheck tem de ser o de `tools.sha256`, senão o CI reprova.
- Toolchain do `go.mod`; subir de versão costuma ser exigência do `govulncheck`.

## Antes de mexer, leia

| Assunto | Leia |
|---|---|
| exec, catálogo, plataforma, download | `docs/referencia/nucleo.md`, `docs/catalogo.md` |
| providers, `list`, `install`, detecção de apps | `docs/referencia/providers-e-install.md` |
| receitas, state, retomada após reboot | `docs/referencia/receitas-e-retomada.md`, `docs/receitas.md` |
| TUI (qualquer aba) | `docs/tui.md`, `docs/referencia/tui-codigo.md` |
| lixeiras | `docs/lixeiras.md` e `docs/referencia/funcoes.md` |
| usb | `docs/usb.md` e `docs/referencia/funcoes.md` |
| privacidade, apps-nativos, rede, otimização | o doc de mesmo nome em `docs/` e `docs/referencia/funcoes.md` |
| diagnóstico | `docs/diagnostico.md` |
| bootstraps, release, update, ícone | `docs/release.md`, `docs/referencia/distribuicao.md`, `SECURITY.md` |
| CI, gate, ferramentas | `docs/referencia/ci-e-toolchain.md` |
| arquitetura e decisões | `docs/arquitetura.md`, `docs/decisoes.md` |

Demais documentos (roadmap, smoke, auditorias, plano de segurança): `docs/referencia/documentos.md`. Estado das fases: `docs/referencia/estado.md`.
