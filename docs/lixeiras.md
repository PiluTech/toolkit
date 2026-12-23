# `toolkit lixeiras`: lixeiras e restos de sistema em SSD externo e pendrive

> **Estado:** PR 3 de 3 (decisão do Paulo, 2026-12-21). O PR 1 acha e lista (`toolkit lixeiras`, só leitura); o PR 2 apaga pela linha de
> comando (`toolkit lixeiras limpar`, seção "Apagar"); o PR 3 traz a aba da TUI (seção "A aba da TUI") e tira os dois comandos do `Hidden`.
> Nada aqui monta, ejeta ou eleva. Com o PR 3 a regra "nada só na CLI" está cumprida; **tag e release são decisão do Paulo**.
> O nome do comando é provisório (uma constante só, `lixeirasCommand` em `internal/cli/lixeiras.go`).

## Para que serve

Quando se apaga um arquivo num disco externo, cada sistema deixa uma pasta oculta na RAIZ do volume (a "lixeira" dele) e alguns
deixam restos (índice do Spotlight, `.DS_Store`...). Um disco usado no Windows e ligado no Mac guarda o `$RECYCLE.BIN`, que o Mac não
mostra e que ocupa espaço. O toolkit acha essas pastas **seja qual for o sistema que as criou**.

## A lista fechada (só na RAIZ do volume)

Nada é achado fora desta tabela e nada é varrido além da raiz. A comparação ignora maiúsculas **só** onde o sistema de arquivos não
distingue (FAT, exFAT, NTFS, ReFS, UDF, HFS+, APFS padrão), e só em ASCII (o `ſ` e o K de Kelvin do Unicode jamais casam). Em
ext4, btrfs, xfs etc. só o nome exato casa. A fonte da verdade é `internal/lixeiras/classify.go` (`TestClassifyListaFechada` fixa a tabela).

| Nome | Categoria | Origem | Vem marcada | Pode apagar |
|---|---|---|---|---|
| `$RECYCLE.BIN` | lixeira | Windows | **só a pasta do SID atual** | sim |
| `RECYCLER` | lixeira | Windows | **só a pasta do SID atual, com prova no conteúdo** | sim |
| `RECYCLED` | lixeira | Windows | **não** (não tem pasta de SID: dono não provado) | só por escolha, com prova no conteúdo |
| `.Trashes` | lixeira | macOS | **só a pasta do uid atual** | sim |
| `.Trash-<uid>` (só dígitos ASCII) | lixeira | Linux | **só a do uid atual, no Linux** | sim |
| `.Trash` | lixeira | Linux | **só a pasta do uid atual, com prova no conteúdo** | sim |
| `.Spotlight-V100`, `.fseventsd`, `.TemporaryItems` | resto de sistema | macOS | **não** | sim |
| `.DS_Store` (arquivo), `._*` (arquivo, só na raiz) | resto de sistema | macOS | **não** | sim |
| `.DocumentRevisions-V100` | só mostrar | macOS | não | **nunca** (guarda versões de documentos) |
| `System Volume Information` | só mostrar | Windows | não | **nunca** |
| `lost+found` | só mostrar | Linux | não | **nunca** |
| `FOUND.nnn` (3 dígitos, do chkdsk) | só mostrar | Windows | não | **nunca** |

"Nunca apagar" é propriedade da **classificação** (`Spec.Deletable=false`), não da tela: o apagar do PR 2 recusa por ela.
**Nomes ambíguos** (`RECYCLER`, `RECYCLED`, `.Trash`): são nomes que uma pessoa também pode dar a uma pasta comum. Só vêm marcadas com
**evidência no conteúdo**: `RECYCLER` com uma pasta `S-1-5-*` (SID), `INFO2` ou um item `$I`/`$R` + **exatamente 6
letras/números** (+ extensão opcional: `$I0AB12Z.txt`; `$Receitas.docx` e `$resumo.txt` NÃO provam nada); `RECYCLED` com `INFO2` ou
esse mesmo item. `desktop.ini` sozinho não prova nada (qualquer pasta tem um); `.Trash` com uma pasta de uid (só dígitos) que tenha `files` ou `info`. Sem prova ficam
**desmarcadas** (`Evidence=false`, `why="sem-prova"`) e a tela diz "nome igual ao de uma lixeira, sem prova no conteúdo".
`$RECYCLE.BIN` e `.Trashes` não pedem prova (nome específico demais para ser pasta de usuário).

### De quem é cada lixeira

O limpador **nunca marca sozinho** lixeira que não é da conta atual, em nenhum sistema.

- **Pastas compartilhadas** (`.Trash`, `.Trashes`, `$RECYCLE.BIN`, `RECYCLER`) são **separadas por dono**: cada subpasta com nome de
  uid (só dígitos) ou de SID vira um item próprio (`sub`, `owner` no JSON), com tamanho e id (`.Trashes/502`). A da conta atual vem
  marcada; as outras vêm desmarcadas (`explicit`, `why="outra-conta"`). A pasta de cima só sai quando fica vazia.
- **Conta atual:** no Linux e no macOS, o uid; no Windows, o SID lido do token do processo. O nome da pasta é a prova (em FAT/exFAT o
  dono do arquivo vem da montagem); o dono real do arquivo só serve para perceber que mudou.
- **Lixeira de outro sistema** (`.Trash-1000` vista no macOS ou no Windows): não há como provar o dono; aparece desmarcada.
- **Como root (ou SYSTEM)** nada compartilhado vem marcado.
- **Pasta compartilhada vazia** (sem nada dentro) vem marcada no próprio sistema, com a conta conhecida: não há nada de ninguém nela.
  Vale para `.Trashes` e `$RECYCLE.BIN`; `.Trash` e `RECYCLER` vazias **não** vêm marcadas (nome ambíguo, sem prova no conteúdo).
- **O número não é uma pessoa:** 501 (macOS) e 1000 (Linux) são o padrão do primeiro usuário e se repetem entre computadores. Por isso o
  texto diz "outras contas ou computadores" e não promete que a parte marcada é de quem está usando.
- **Não dá para provar = não se apaga** (`nao-provado`): arquivo solto, link, nome que não é uid nem SID, erro de leitura da pasta de
  cima. `.DS_Store`, `._*` e `desktop.ini` soltos no primeiro nível não travam a parte de ninguém e **não são apagados junto**.

**`$RECYCLE.BIN` sem pasta de SID:** há relato de que em exFAT/FAT o Windows grava `$I`/`$R` direto nela (**A VERIFICAR** em Windows
real). Se não houver pasta de SID e tudo no primeiro nível for `$I`/`$R` (ou arquivo do sistema), ela vira um item de **dono não
provado**: nunca marcado, só por escolha. O apagar refaz a prova, apaga só os `$I`/`$R` provados e tira a pasta se ficar vazia.

**Escolher um item de outra conta:** na TUI, um a um com o espaço (`t` e `b` não o marcam, e a escolha não passa de uma leitura para a
outra); na CLI, `--outra-conta <nome como o plano mostra>` junto de `--volume`. `--sim` sozinho nunca o inclui. O plano e a confirmação
dizem quantos são e de que id, e o plano é mostrado de novo se os donos mudarem. O apagar **refaz a prova no disco** antes do primeiro
`Remove` e desce **só** na pasta provada: o que surgir depois fica.

Se um nome da lista aparece como o tipo errado (um link no lugar da pasta, um arquivo onde se espera pasta) a entrada vira
`ignorado`: não é lida, não é seguida e nunca é apagável.

## Que volume é candidato (e por que "na dúvida, recusa")

Só volume **externo/removível**, provado pelo sistema. Entre os volumes que o sistema lista como externos, são recusados, com o motivo na saída: o volume do sistema; qualquer volume **no mesmo
disco físico** do sistema (inclusive o macOS iniciado de um SSD externo: o disco do sistema vem de onde `/` está, nunca da etiqueta
"interno/externo"); rede e dispositivo que não é local; disco interno; imagem do sistema; não montado; e tudo que não deu para provar.
Se o disco do sistema não puder ser identificado, **nenhum** volume é candidato.

**Disco descartado em silêncio não existe**: o que o filtro joga fora entra em "não lido" com o motivo (Linux: disco que não é USB
nem removível e não é o do sistema, como NVMe/SATA num gabinete USB4/Thunderbolt; macOS: partição com `DeviceIdentifier`
inválido). Assim o texto "nenhum SSD externo" nunca é falso.

**Entrada que nunca vem marcada nem apagável por inteiro**: link ou tipo errado no lugar da pasta, outro ponto de montagem, falha
no `Lstat` e leitura cortada por `MaxItems`/`MaxDepth` (`why="leitura-cortada"`). `DefaultMarked` nasce `false` e só a decisão
final o liga.

| SO | Como lista (só leitura) | Prova de "externo" |
|---|---|---|
| macOS | `diskutil info -plist /` (disco do sistema) e `diskutil list -plist external`; para cada volume montado `diskutil info -plist <id>` | `Internal=false` E `RemovableMediaOrExternalDevice=true`, disco físico (lojas do APFS) diferente do do sistema |
| Linux | `lsblk -J -b -o ...` e `/proc/self/mountinfo` | disco com `TRAN=usb` ou `RM`, **e** só se o `lsblk` achou a montagem `/` em algum disco; o disco do sistema é o que tem `/` ou qualquer montagem **dentro** de `/boot`, `/usr`, `/var`, `/home`, `/opt`, `/etc`, `/srv`, `/snap` (por prefixo de caminho inteiro); bind de subpasta (campo raiz do `mountinfo` diferente de `/`) é recusado; sem `mountinfo` não prova |
| Windows | UM script PowerShell só com `Get-*` (`Get-Disk`, `Get-Partition`, `Get-Volume`, `Get-CimInstance Win32_Volume`) | disco com barramento `USB`, fora do disco da partição de sistema/boot e de `%SystemDrive%` |

**Imagem de disco montada é recusada** (`RefImage`): `BusProtocol = "Disk Image"` ou `VirtualOrPhysical = Virtual`. O `diskutil`
as lista como "externas", e o que apareceu na prática foi até o runtime do simulador do iOS: não são disco que alguém ligou. O teste
real em volume virtual liga uma exceção que só existe em teste: o campo **não exportado** `Deps.allowImages`, que só o código do pacote
(os `_test.go`) consegue escrever; **não existe flag nem variável de ambiente** no binário que faça isso, e o teste real confere que, sem
o campo, a imagem é recusada. Imagem do sistema (`SystemImage`, `OSInternalMedia`) segue recusada.

**Partição de serviço** (`RefPartition`): EFI, Apple_Boot, Recovery, reservada da Microsoft e BIOS boot, mesmo montada num disco
externo, são recusadas pelo tipo (`Content` no macOS; `PARTTYPE` do `lsblk` no Linux, GUID ou `0xef`; `Type`/`GptType` do
`Get-Partition` no Windows, onde a mensagem diz "partição EFI, de recuperação ou reservada do Windows"). Cartão SD de leitor interno
(`mmcblk`, sem `TRAN=usb` nem `RM`) nem aparece na lista do Linux (limite documentado). Disco interno que o sistema não lista como externo também não aparece.

### Identidade presa ao descritor aberto e reconsultada

A raiz é aberta com `os.OpenRoot` e a **identidade é conferida no descritor**, não no caminho: `st_dev` da raiz montada tem de ser o
`st_rdev` do nó de dispositivo que o `diskutil` anunciou (macOS) ou o `MAJ:MIN` do `lsblk` (Linux); no Windows, o número de série do
volume e o **GUID do volume** (`GetFinalPathNameByHandle`, VOLUME_NAME_GUID) lidos no handle. O caminho do ponto de montagem **não pode
passar por link**.

`st_dev` e nó sozinhos não percebem uma troca de volume no mesmo ponto de montagem. Por isso, **com a raiz já aberta, o toolkit
reconsulta o sistema** (a mesma listagem) e exige que o volume daquele ponto de montagem tenha o mesmo nó, o mesmo `dev`, o mesmo
número de série e o **mesmo UUID, não vazio** (e não só zeros). Se a reconsulta falha, o volume some ou o UUID mudou: recusado (`identidade`).
**Sem UUID = recusado** no macOS, no Linux e no Windows (onde o UUID é o GUID do volume em `\\?\Volume{GUID}\`; o serial de 32 bits
sozinho não basta). FAT/exFAT usam o que o sistema dá como UUID (o `diskutil` dá um, o `lsblk` dá o serial `XXXX-XXXX`); sem nenhum, o
volume só aparece na lista de recusados. O PR 2 repete essa conferência entre o plano e a execução.

**Recusas diferentes, mensagens diferentes** (a conferência de identidade é a mesma):
- **Cancelado** (Ctrl+C ou sinal durante a preparação): "Interrompido antes de apagar: nada foi apagado".
- **A consulta ao sistema falhou** (`diskutil`, `lsblk`, `mountinfo`, PowerShell ou `Get-Volume` sem resposta; prazo estourado):
  "Não consegui conferir o disco agora. Nada foi apagado; tente de novo". A consulta ganha **uma** nova tentativa curta.
  Se falhar no meio do apagar, o volume inteiro para (`consulta`). Falha seguida de ausência na nova tentativa continua sendo falha de
  consulta: são uma ausência só, não se afirma que o disco saiu.
- **O volume não é o mesmo** (`identidade`): outro volume ou outro nó no mesmo ponto de montagem, o mesmo volume em outro ponto, ou
  UUID, `dev` ou série diferentes. Recusa na hora, sem nova tentativa, e a mensagem diz que o disco naquele ponto não é o que foi lido,
  ou que não deu para confirmar (não que sumiu).
- **O volume não veio na reconsulta** (ausente ou sem ponto de montagem, sem erro): o `diskutil` já omitiu por um instante um volume
  montado. **Antes do primeiro `Remove`** há **uma** nova consulta depois de 800 ms (cancelável); se ele voltar, toda a conferência roda
  de novo sobre o resultado novo, inclusive a do descritor aberto; se continuar ausente, "O disco saiu" (`saiu`). Depois do primeiro
  `Remove` não há nova tentativa: o volume inteiro para (`identidade`). A nova tentativa é uma só, somando a da consulta que falhou.

**A listagem vazia no macOS** (`diskutil list external` válido e sem nenhum disco) ganha **uma** nova consulta, 800 ms depois e
cancelável, antes de afirmar "nenhum SSD externo" ou "o disco saiu da lista" (CLI e TUI; vale a resposta da segunda). Se ela falhar ou for
cancelada, o resultado é "não deu para listar", e `--volume` não diz que o volume não existe.

**O que o resultado afirma** sai do que aconteceu, não da contagem de itens: "nada foi apagado" só quando nenhum `Remove` deu certo (pasta
vazia removida conta 0 itens, mas saiu); "no meio", "o resto" e "parcial" só quando algum `Remove` foi chamado e algo ficou.

Limite conhecido (Linux): com um segundo disco interno que o filtro descarta (nem USB nem removível), a reconsulta recusa sempre.
Como a leitura também abre o volume pela mesma conferência, nessa máquina os discos externos aparecem recusados: nada é listado
para apagar, na CLI nem na TUI. Falha para o lado seguro; fica para correção própria.
No Windows, se o `Get-Partition` de um disco falhar, as partições dele somem da lista e a mensagem ainda é a de disco que saiu.

## Como lê cada entrada

- `os.Root.FS()` + `Lstat` em TODA entrada; só **pasta comum** é percorrida; arquivo comum soma bytes.
- Link simbólico, ponto de reanálise (junção, ponto de montagem, OneDrive no Windows), pipe, socket e dispositivo **contam como 1 item e
  nunca são seguidos**. (`os.Root` impede escapar da raiz, mas segue link que fica dentro dela: por isso o `Lstat` de tudo.)
- Pasta em **outro dispositivo** (outro ponto de montagem) não é atravessada nem contada.
- Tamanhos em unidades de 1000 (KB, MB, GB como o fabricante do disco anuncia).
- "Itens" = tudo que some junto (arquivos e pastas dentro da entrada). Bytes = soma dos tamanhos dos arquivos comuns.
- Limites: 500 000 itens por entrada, profundidade 64, 200 000 entradas na raiz, 5 minutos no total e **90 segundos por volume**
  (volume travado não prende a ferramenta: a leitura roda à parte, estourou o prazo a lista é marcada incompleta com a nota de tempo).
  Passou do limite de itens, o resultado diz "pelo menos N" (`truncated`).
- **Lista incompleta** (`incomplete`): erro no meio da leitura da raiz, corte em 200 000 entradas ou tempo esgotado. Volta com nota, **nunca**
  como "nenhuma lixeira", e **nada nela é apagável** (`why="lista-incompleta"`).
- **Não apagável por inteiro** (`deletable=false`, com `why`): outro ponto de montagem dentro (`outro-ponto`), pasta não lida por inteiro
  (`nao-lida`), leitura cortada (`leitura-cortada`), volume somente leitura, ou pasta compartilhada com algo de que não se prova o dono
  (`nao-provado`). Lixeira de outra conta é apagável, mas só por escolha explícita (`outra-conta`). **Link, ponto de reanálise e item especial dentro NÃO impedem mais (PR 2)**: o apagar é item a item e remove o
  próprio link, sem seguir (`not_followed` continua só contando). `default_marked` é sempre `false` quando não é apagável.
- Nome cru lido do diretório fica em `Entry.Raw` (o apagar reabre por ele); tela e JSON mostram só `Entry.Name` (escapado por
  `textsafe`); rótulo do volume, ponto de montagem e mensagens de erro também passam por `textsafe`/`jsonSafe` na saída.

> **Observação medida no teste real:** o macOS cria arquivos `._*` (AppleDouble) ao lado do que se grava em FAT/exFAT. Por isso a pasta
> `$RECYCLE.BIN` de um volume FAT usado no Mac costuma ter mais itens e bytes do que o Windows deixou. Os números são o que
> há de fato no disco.

## Limites honestos (aparecem como nota no resultado)

- **Apagar foi testado em disco virtual no macOS (imagens criadas e desanexadas pelo teste) e AINDA NÃO em disco real no Windows e no Linux.**
  Esta ressalva vive SÓ na documentação (aqui e no README): a função aparece normal nos três sistemas, e o plano, a confirmação digitada e todas as
  travas são exatamente os mesmos (testado: o plano e a confirmação saem iguais em macOS, Linux e Windows, nos três idiomas). A lista A VERIFICAR em VM
  continua valendo.

- **NTFS no macOS é só leitura** (sem driver de terceiros): as pastas aparecem, mas não são apagáveis ali. O toolkit não instala driver nem
  contorna. Apague pelo Windows ou pelo Linux.
- **Volume montado somente leitura:** mostra, nunca marca como apagável.
- **Não montado / ilegível:** é dito. O toolkit **nunca monta** nada.
- **Permissão, duas causas diferentes e duas notas diferentes:** `EPERM` (operação não permitida) é a proteção de privacidade do
  macOS: Ajustes do Sistema › Privacidade e Segurança › "Volumes removíveis" e, se continuar, "Acesso Total ao Disco" para o Terminal (fora
  do macOS, a nota fala de atributo imutável/ACL). `EACCES` é dono ou modo da pasta (outro usuário, administrador) e a nota **não**
  fala de privacidade. O **`.Trashes` do Finder** (modo 1333, sem leitura) é caso comum: o tamanho não dá para ler, e a nota diz por quê
  (ninguém tem leitura; só o root lê, e o toolkit nunca eleva sozinho). O toolkit **nunca eleva sozinho** (sem `sudo`, sem UAC). Notas em pt/en/es.

## Uso

`toolkit lixeiras` e `toolkit lixeiras limpar` aparecem em `toolkit --help` (ajuda em pt/en/es).

```
toolkit lixeiras                       lista (texto, pt-BR/en/es por TOOLKIT_LANG/LANG)
toolkit lixeiras --json                JSON: os, generated, volumes[{volume, entries, notes, err}], skipped
toolkit lixeiras --volume /Volumes/X   só esse volume (tem de ser um candidato da listagem; nunca um caminho qualquer)
```

Marcadores do texto: `[x]` vem marcada (lixeira), `[ ]` desmarcada (resto de sistema), `[-]` só mostrar ou que não dá para apagar agora.
No `--json` o stdout é só o JSON (o aviso de "lendo" só sai no texto, em stderr) e passa por `jsonSafe`.

## Contrato de segurança deste PR (testado)

`internal/lixeiras/contrato_test.go`: todo comando é `ReadOnly` e sem `Elevate`, de uma lista fechada; o script do Windows só usa
`Get-*`/`ForEach-Object`/`Where-Object`/`ConvertTo-Json`, ASCII e sem aspas duplas; **nenhum arquivo do pacote chama função que
escreve, apaga, renomeia ou muda permissão, nem importa `os/exec` ou `net`**. Sem resolver tipos, o contrato também recusa tipo próprio que contenha `exec.Cmd` e atribuição de `Name`/`Elevate`; escrita por ponteiro para o campo passa (limite escrito no teste). O PR 2 acrescenta o apagar num arquivo próprio (`apagar.go`) e esse
teste passa a conhecer as exceções: o `Remove` do `*os.Root` em `apagar.go` e a remoção só de pasta em `rmdir_unix.go`/`rmdir_windows.go`
(ver "Apagar").

## Testes

- Unitários com sistema de arquivos falso (`fstest.MapFS`, com `Sys()` simulando dispositivo e ponto de reanálise) e disco real em
  diretório temporário (link simbólico de verdade apontando para fora, permissão negada).
- Nome com UTF-8 inválido (normal em ext4): a leitura usa o `*os.Root` direto (o `os.Root.FS()` o recusaria via `fs.ValidPath`), então a pasta é contada e não vira "erro"; o teste cria o nome de verdade e pula onde o sistema de arquivos recusa (APFS), rodando no Linux.
- Fixtures: macOS **reais** (`testdata/mac`, ver o README de lá; exFAT e APFS); Linux e Windows **sintéticos**.
- **Teste real em volume virtual** (macOS): `TOOLKIT_REAL_VOLUME_TEST=1 ~/.maestri-local/build-slot.sh go test ./internal/lixeiras -run VolumeVirtual -v`,
  FORA do sandbox do agente (o `hdiutil` precisa). Cria uma imagem exFAT, FAT32, APFS e HFS+ em pasta temporária, anexa com `-nobrowse` (o desanexar é registrado **antes** de ler a saída do attach), planta
  as pastas, lista de verdade, confere contra uma caminhada independente e desanexa **só** o disco da imagem (`hdiutil detach -force <disco>`
  no `t.Cleanup`). Confere também que `/` nunca é candidato. Nunca toca em disco real.

## A VERIFICAR em máquina real (fica para o smoke)

1. **Windows** (VM com um USB de verdade): o JSON real do script de `volumes_win.go` (campos, `Bus`, `DriveType` do SSD USB, `Path` do volume),
   o número de série lido pelo handle (`open_windows.go`), a detecção de ponto de reanálise (`dev_windows.go`) e se o Go 1.27 devolve
   junção como `ModeIrregular`/`ModeSymlink` (hoje o código olha também o atributo `FILE_ATTRIBUTE_REPARSE_POINT`).
2. **Linux** (pendrive real): a saída real do `lsblk -J` (campos `rm`/`ro` como booleano ou texto, `MOUNTPOINTS`), a conta do `st_dev` com
   `makedev` em btrfs/LVM (onde o `st_dev` da raiz pode não ser o do nó: nesse caso o volume é recusado por identidade, o lado seguro).
3. **macOS** com um SSD/pendrive de verdade e NTFS: `Writable`/`WritableVolume` do NTFS montado, e o aviso de permissão do `.Trashes`.
4. Trocar os fixtures sintéticos pelas saídas reais.

## Apagar: `toolkit lixeiras limpar` (PR 2)

Apaga **de vez** (não move para outra lixeira).

```
toolkit lixeiras limpar [--volume <ponto>] [--incluir <nome>]... [--outra-conta <item>]... [--dry-run] [--sim] [--json]
```

- **Plano:** por volume, só o que está **marcado** (`[x]`): volume, pasta, sistema de origem, itens e tamanho. `--incluir` acrescenta
  restos de sistema pelo nome da lista (`.Spotlight-V100`, `.fseventsd`, `.TemporaryItems`, `.DS_Store`, `._*`; repetível). Nome
  desconhecido, "só mostrar" (`System Volume Information`...) ou lixeira dá erro **antes de ler qualquer coisa**. `RECYCLER`, `RECYCLED` e
  `.Trash` sem prova no conteúdo nunca entram. `--dry-run` mostra e não apaga.
- **Outra conta ou computador:** o que ficou de fora é listado em "Ficam fora", com o comando para incluir. `--outra-conta` (repetível,
  exige `--volume`) aceita só o nome exato de um item que existe; nome que não bate é erro, sem apagar nada.
- **Confirmação:** digitada, com o **nome do volume como exibido**. Rótulo vazio, com caractere não imprimível ou repetido em outro
  candidato (`NO NAME`) não identifica o volume: vale o ponto de montagem. `--sim` substitui a digitação e **só junto de `--volume`**.
  Sem terminal e sem `--sim` (e sem `--dry-run`) = recusa antes de qualquer leitura. Rótulo só de espaços (inclusive espaços Unicode)
  também não identifica o volume. A confirmação e o resumo do plano dizem **"Não há como desfazer."** (pt/en/es).
- **O plano vale por pouco tempo:** depois da confirmação o volume é aberto, a identidade provada e a raiz lida de novo. Se uma pasta foi
  trocada (identidade e `ModTime`: `SameFile` sozinho não percebe pasta recriada que herdou o inode) ou o conteúdo cresceu mais de 10% (+100 itens ou +1 MB), o plano é mostrado de novo e a confirmação pedida de
  novo (até 3 vezes). Com `--sim` não há a quem mostrar: **recusa com código ≠ 0**.
- **`--json`:** o stdout é só o JSON (`dry_run`, `volumes[{volume, plan, left_out, result}]`); plano, pergunta e avisos vão para o stderr.
- **Recusas nunca somem:** volume recusado (imagem, EFI, sistema), NTFS no macOS, somente leitura, lista incompleta, leitura cortada e lixeira
  bloqueada aparecem com o motivo (texto e `blocked` no `--json`). "Nada marcado para apagar" com código 0 só vale quando a leitura foi
  completa. Falha da listagem (`skipped`), lista incompleta ou qualquer recusa de um volume pedido por `--volume` saem com código ≠ 0.
- **Saída:** código ≠ 0 se algo ficou, falhou, foi interrompido ou o plano mudou com `--sim`. Ctrl+C num volume mostra o parcial e **não
  pergunta pelo volume seguinte**. Ctrl+C só vale durante o apagar: o primeiro (ou SIGTERM, ou SIGHUP: os três iguais) para **a cada
  item** e mostra o parcial; o **segundo encerra o processo na hora** (código 130).
- **Relatório:** por pasta o que saiu, o que ficou e por quê (`permissao`, `outro-ponto`, `mudou`, `nao-vazia`, `profundidade`, `erro`,
  `interrompido`), os itens e bytes removidos (`removed_items` conta o que havia **dentro** da pasta, como o plano; `removed_bytes` é a
  soma dos tamanhos dos arquivos) e o espaço livre **medido** antes e depois (`free_before`/`free_after`, `measured`), lido pelo DESCRITOR da raiz aberta (`fstatfs`; no Windows pelo volume do handle), nunca pelo caminho do ponto de montagem: se o disco for arrancado a medida falha em vez de vir de outro disco. Sem medida, nada se
  afirma sobre o espaço liberado. No APFS (snapshots, liberação adiada) o livre pode subir menos ou depois: os dois números são mostrados
  separados de propósito.

### Como apaga (`internal/lixeiras/apagar.go`, o único arquivo que decide o que remover)

1. **Item a item pelo `os.Root` já aberto.** Nunca `RemoveAll`, nunca `Remove` com caminho composto, nunca por caminho. O `os.Root` impede
   sair do volume, mas **segue link que fica dentro dele**: por isso cada pasta é aberta como uma raiz própria (`OpenRoot`), o descritor aberto
   é comparado com o que o `Lstat` viu (`os.SameFile`) e só então se apagam nomes de **um** componente, cada um depois do seu `Lstat`.
   Pasta trocada por link entre o `Lstat` e o `OpenRoot` = "mudou": nada dentro é tocado (teste com gancho nessa janela).
   **`SameFile` sozinho não basta (achado no CI do Linux):** o ext4 entrega o inode de uma pasta recém-apagada à pasta criada logo depois,
   então "apagar a pasta e criar `alvo/` + um link `a -> alvo`" dá `SameFile` verdadeiro entre o `Lstat` de antes e o descritor aberto. Por isso
   há UMA função (`openVerified`, usada pela pasta de topo, por cada subpasta e pelo `.Trashes/<uid>`) que, **com o descritor ainda
   aberto** (aberto, o inode não pode ser reaproveitado), refaz o `Lstat` do NOME (tem de ser pasta de verdade: nem link, nem
   junção/ponto de reanálise), exige `SameFile` do nome e do `Lstat` de antes com o `Stat(".")` do descritor, o mesmo dispositivo e o
   **mesmo `ModTime`** (pega a pasta recriada com o mesmo inode). Na pasta de topo o `ModTime` também é comparado com o do plano
   (arquivo da lista: `SameFile` + tamanho + `ModTime`). O programa só lê entre as duas leituras (apaga só DENTRO da pasta, depois de
   conferir), então não muda o `ModTime` que confere; qualquer mudança de verdade na pasta (alguém pôs ou tirou um arquivo) vira "mudou" e o
   plano é mostrado de novo. Testes: o teste real do Linux (`TestApagarSubpastaTrocadaPorLinkInternoNaoSegue`) e `apagar_inode_test.go`, que
   força o reaproveitamento com um dublê de `SameFile` que sempre diz "igual" (falha no Mac sem a correção), nos três lugares.
   **O que ainda sobra da janela:** (a) FAT/exFAT guardam o tempo com resolução de 2 s e inode sintético: uma pasta apagada e recriada na
   MESMA janela de 2 s, com o mesmo inode, não é percebida (o nome ainda tem de ser pasta de verdade, e link ou junção são pegos); (b) a
   conferência vem depois do `OpenRoot`, então um alvo de link que fica DENTRO da mesma raiz chega a ser aberto e é fechado sem ler nem
   apagar nada; (c) entre a conferência e o `Remove` de um NOME (um componente) o `Remove` nunca segue link nem apaga pasta cheia.
   **Pasta só sai por remoção que só aceita pasta** (`unlinkat` com `AT_REMOVEDIR`; no Windows, o handle do item conferido como pasta):
   um arquivo posto no lugar dela depois da prova fica, e o relatório diz "mudou" (menos na pasta de cima da conta: o erro da
   remoção dela é ignorado, o arquivo fica e o item sai como `apagado`). A remoção só de pasta vale para a pasta de topo, a de cima e a da conta, a
   `$RECYCLE.BIN` sem pasta de SID e cada subpasta. No Windows em FAT/exFAT, pasta somente leitura cai no `Remove` do `os.Root` depois de
   provada como pasta (A VERIFICAR em VM). **Exceção ao "nunca por caminho":** no Windows, a remoção de pasta usa o caminho obtido do
   handle da raiz aberta (GUID do volume). **Pior caso:** se uma pasta do meio virar junção nessa janela, sai uma pasta **vazia** de
   mesmo nome, que pode estar **fora do disco**.
2. **Identidade antes de CADA pasta de topo:** `st_dev`/serial do descritor da raiz (`checkIdentity`) **e** a reconsulta ao sistema com o
   mesmo UUID não vazio (`reconfirm`), mais `os.SameFile` com a identidade lida no plano. Falha de identidade interrompe o volume
   inteiro (o resto não é tocado). O portão (`volumeGate`/`entryGate`) é **refeito** ali, sem confiar em `Entry.Deletable`: o ponto de montagem `/` e a unidade do
   sistema (`%SystemDrive%`, padrão `C:`) são recusados pelo próprio caminho; volume do
   sistema, interno, rede, imagem, EFI/Recovery, não montado, sem UUID, truncado, incompleto, somente leitura ou NTFS no macOS chegam a
   **zero** chamadas de `Remove` (`TestVolumeRecusadoChegaAZeroRemocoes`, cada um por vez).
3. **Link simbólico, junção e ponto de reanálise:** remove-se o próprio link, sem seguir. **Outro dispositivo dentro:** a leitura já marca a
   pasta como não apagável (`outro-ponto`); se um ponto de montagem aparecer entre o plano e o apagar, a subpasta não é descida nem apagada e
   o relatório diz.
4. **Caso comum no macOS: `.Trashes` com modo 1333.** Ninguém lista a pasta e o `os.Root` recusa atravessá-la (`permission denied`, medido),
   mas a subpasta do próprio usuário (`.Trashes/<uid>`) deixa. Ela é aberta como raiz própria pelo caminho do ponto de montagem (já provado
   sem link), com a identidade amarrada: `.Trashes` e `<uid>` são pastas comuns no mesmo dispositivo, `<uid>` é do uid de quem roda, o
   descritor aberto é o arquivo que o `Lstat` viu, e depois de aberto os dois continuam os mesmos. O **item** passa a ser o conteúdo dela
   (`sub` e `owner` no JSON); apaga-se **só o conteúdo**: nem `.Trashes` nem `<uid>` saem. O texto diz que existem outras subpastas, de
   outras contas ou computadores, que o toolkit não vê nem apaga. O `.Trashes` **legível** (exFAT/FAT, sem o modo 1333 do Finder) é
   separado por dono (acima). Como root esse caminho não é usado. Sem uid conhecido, ou se qualquer conferência falhar, o `.Trashes`
   segue "não lido".
5. **Nunca eleva, nunca muda permissão ou atributo** (sem `sudo`, UAC, `chmod`, `chflags`). O que o sistema recusar (`EACCES`, `EPERM`)
   fica no relatório. NTFS no macOS e volume somente leitura: recusa com motivo. **Somente leitura do Windows:** decidido **não** abrir
   exceção neste PR; o arquivo que o Windows recusar fica e entra no relatório. A VERIFICAR abaixo.
   **Limite conhecido (Windows em FAT/exFAT; lido no código do Go 1.27.5, não testado):** o `Remove` do `os.Root` tira o atributo
   somente leitura antes de apagar. Se o apagar falha depois (pasta que não está vazia, como a de cima com a de outra conta dentro),
   o item fica **sem** o atributo. Vale para arquivo e para a pasta somente leitura que cai nesse `Remove` (item 1); nesse caminho,
   um arquivo posto no lugar da pasta depois da prova também sairia.
6. **Falha no meio:** segue nos outros itens; relatório do que saiu e do que ficou; código de saída ≠ 0. Arquivo que sumiu antes do
   `Remove` (FAT/exFAT apagam o `._x` junto com o `x`) não é falha.

### Contrato (testado em `contrato_test.go`)

Proibição **por nome de método, com qualquer receptor** (`sub.RemoveAll`, `parent.Chmod`, `os.Rename`, `Mount()`, `os.StartProcess`,
`f.Write`/`WriteAt`/`WriteString`/`Pwrite`, `Exec`/`ForkExec`/`Syscall`, `os.FindProcess`/`Kill`/`Signal`...). Os **imports** também são por lista
PERMITIDA (`allowedImports`): qualquer pacote fora dela (um exec de fora como `golang.org/x/sys/execabs`, rede, `reflect`, `unsafe`) é
violação; import com ponto e `import "C"` são sempre recusados; apelido de `os` é resolvido como o de `syscall`. O que vai ao runner é
conferido no pacote inteiro: `run(ctx, cmd, ...)` só com `diskutil`/`lsblk`, `.Run` só pelo `exec.ReadOnlyRunner`, `LookPath` só de
`lsblk`, e literal `exec.Cmd` sem comando de fora nem `Elevate`. **`syscall` e `golang.org/x/sys` (unix, windows) funcionam por lista PERMITIDA**, não por lista de nomes
proibidos: qualquer nome desses pacotes fora da lista (tipos `Stat_t`/`Statfs_t`/`Errno`, constantes de erro `E*`, e só as chamadas de
leitura que o pacote já usa: `Statfs`, `GetFileInformationByHandle`, `GetFinalPathNameByHandle`, `GetDiskFreeSpaceEx`...) é violação, com
apelido de import ou não (import com ponto também é recusado). A **única** abertura: `Remove` do `*os.Root`, só em `apagar.go`, nunca
`os.Remove`. `TestContratoAutoteste` roda o verificador sobre trechos violadores (`syscall.Write`, `Syscall`, `RawSyscall`,
`unix.Mkdirat`/`Symlinkat`/`Utimes`/`Fchmodat`, `syscall.Exec`/`ForkExec`, `os.StartProcess`, `f.Write`...) e confere que ele pega cada
um. O Ctrl+C (`os/signal`) fica na CLI.

### Testes do apagar

- `apagar_test.go` e `apagar_gate_test.go`: pasta temporária que o **próprio teste** cria e remove (`t.TempDir`) no papel de volume
  montado (identidade pelo `st_dev` real dela), com sentinelas fora da lixeira, links para fora e para dentro, pasta trocada por link
  (topo e subpasta, com gancho entre o `Lstat` e o `OpenRoot`), pasta recriada, falha no meio, Ctrl+C entre itens e dentro da pasta, `.Trashes`
  1333 com `<uid>` próprio e de outro, e um `Remove` espião que prova **zero** chamadas em cada recusa. Rodam em qualquer SO. A separação por dono está em `dono_test.go`
  (pacote, CLI e TUI).
- `real_apagar_darwin_test.go` (macOS, **só imagens virtuais criadas e desanexadas pelo teste**): exFAT, FAT32, APFS e HFS+; sentinelas
  fora da lixeira conferidas byte a byte, alvo de link fora do volume, `.Trashes` 1333 (APFS/HFS+) e um **segundo volume no mesmo ponto**
  (a imagem A é desanexada e a B anexada no mesmo caminho entre o plano e o apagar: zero remoções). Rodar assim, FORA do sandbox:
  `TOOLKIT_REAL_VOLUME_TEST=1 ~/.maestri-local/build-slot.sh go test ./internal/lixeiras -run 'VolumeVirtual' -v`. Nunca roda `limpar` em
  disco real, nem com `--dry-run`.
- `internal/cli/lixeiras_limpar_test.go`: o fluxo da CLI com um volume preparado falso (recusa sem terminal, `--sim` só com `--volume`,
  `--incluir` inválido antes de tudo, confirmação errada/certa, plano que mudou, saída ≠ 0, JSON limpo, pt/en/es).

## A VERIFICAR em máquina real (apagar)

1. **Windows** (VM com USB): se `Root.Remove` remove arquivo somente-leitura (`Deleteat`); junção/ponto de reanálise saindo como o próprio
   ponto; `os.SameFile` entre o `Lstat` do `Root` e o `Stat(".")` do descritor (identidade por arquivo); `GetDiskFreeSpaceEx`.
2. **Linux** (pendrive/SSD USB): `statfs`, a identidade por `st_dev`, `.Trash-<uid>` do próprio uid e de outro.
3. **macOS** com SSD/pendrive **de verdade**: a permissão de "Volumes removíveis" para `.Trashes/<uid>`, o `.Trashes` 1333 criado pelo
   Finder (aqui foi criado com `chmod 1333` num volume virtual), o dono real de `.Trashes/<uid>` em volume exFAT/HFS+ com "ignorar
   propriedade", e o quanto o livre sobe em APFS com snapshots.
4. NTFS no macOS (só leitura): recusa com motivo, não testado com disco NTFS real.

## A aba da TUI: "Lixeiras de discos externos" (PR 3)

Área **Máquina**, depois de Otimização; o Início tem o objetivo "Limpar lixeiras de SSD e pendrive". É a mesma capacidade da CLI, com os
mesmos componentes e teclas das outras abas de limpeza (`keys.go` é a legenda única), sem visual novo. Só o corpo da aba é pt/en/es
(`TOOLKIT_LANG`/`LANG`); o título da seção e a barra de teclas seguem em pt como em todas as abas (o `Title()` fixo é o que o Início usa para achar a seção).

**Passos:** 1. discos (os recusados aparecem esmaecidos, com o motivo) → 2. pastas achadas (nome, qual sistema, itens, tamanho; o que é só
mostrar não marca) → 3. marcar/desmarcar (`espaço`; `b` = só as lixeiras; `t` = tudo que dá) → 4. `p` mostra o plano (só leitura) →
5. `r` abre a confirmação: resumo, "Não há como desfazer." e **digitar o nome do disco** (o mesmo `ConfirmToken` da CLI) → 6. progresso →
7. resultado com o espaço livre medido e o que ficou, com o motivo.

**Nenhuma tecla única apaga.** Na confirmação toda tecla vira texto do campo (inclusive `s`, `y`, `q`, números); `Enter` só apaga com o nome
exatamente igual; `Esc` cancela e o campo volta vazio; `Ctrl+U` limpa. A tela não apaga nada por conta própria e não afrouxa nenhum portão: ela usa
`PrepareBy`/`Rescan`/`Execute` do pacote (a tela escolhe entrada por entrada com `EntryKey`, e `SelectBy` nunca marca o que `Markable` recusa).
Depois do nome, o backend reabre o volume (portões e identidade refeitos), compara com o plano que a pessoa viu (`SameSelection`) e, se mudou,
**mostra o plano de novo** e pede o nome outra vez (até 3 rodadas; depois recusa). O plano é de uso único (ID opaco). Nenhum descritor de volume
fica aberto enquanto a pessoa digita.

**Ctrl+C:** durante o apagar o primeiro cancela o contexto (checado a cada item; o item atual termina e o relatório mostra o que ficou); o segundo
sai na hora. **Sinais na TUI (SIGINT, SIGTERM, SIGHUP; SIGINT como sinal, `kill -INT`, e não como tecla)** valem como o primeiro Ctrl+C: o
`tui.Run` desliga o tratador de sinais do Bubble Tea (que trata SIGTERM como `Quit`) e NÃO morre com o cancelamento do ctx que o `main` faz em SIGINT
(`signal.NotifyContext`): esse cancelamento vira um SIGINT tratado como os outros (`signalMsg`, `SignalHandler`). Com o apagar em andamento o sinal
cancela **entre os itens**, o `Run` **espera o Execute terminar (até 10 s)**, restaura a tela, imprime o **relatório parcial** no terminal e sai com
**código ≠ 0** (`tui.SignalError`; `cli.ReportSignalExit`); se o Execute não termina em 10 s sai pelo prazo (`TimedOut`). A mensagem de saída só diz o
que aconteceu: cita o relatório apenas quando ele foi impresso, e sem terminar o apagar manda ler os discos de novo (`Unfinished`: "saiu antes de o
apagar terminar"). Sinal **durante a preparação** (antes de apagar) não tem relatório: a saída diz "interrompido antes de apagar: nada foi apagado". "Parou entre os itens" e o relatório só aparecem quando o apagar rodou. A mensagem de saída segue o idioma (pt/en/es). SIGHUP (o terminal se foi): cancela entre os itens, **espera o mesmo prazo** e sai, **sem imprimir nem citar relatório**. Sem apagar
em andamento (outras abas, ou a leitura dos discos) o sinal sai como sempre; SIGINT na CLI continua como estava.
**Depois do primeiro sinal, outro sinal (INT, TERM ou HUP, em qualquer mistura) e o Ctrl+C digitado são engolidos**: a tela mostra "Encerrando:
termina o item atual e fecha a tela." e nunca há `os.Exit` com a TUI aberta (o terminal ficaria em alt-screen/raw). O prazo de 10 s é a saída
garantida e passa pelo `Run`, que restaura o terminal. O "Ctrl+C de novo encerra na hora" vale só sem sinal. Só na **CLI sem TUI** o segundo sinal
encerra na hora (código 130, `lixSignals`); a TUI não usa esse tratador.
**Motivo da interrupção:** "Interrompido (Ctrl+C)" só para a tecla; sinal diz "Interrompido pelo sistema" (pt/en/es), na faixa e no relatório
impresso (`tui.ErrLixSignal` como causa do cancelamento, `Result.BySystem`; na CLI SIGTERM/SIGHUP são "pelo sistema" e SIGINT segue "(Ctrl+C)").
Provado em pty de verdade (`tui_sinais_darwin_test.go`: imagem exFAT criada e removida pelo teste; INT, TERM+TERM, INT+TERM e TERM seguido de Ctrl+C digitado; terminal
restaurado e relatório parcial impresso em todos).

**Estados cobertos (testados):** vazio e sem disco externo (a listagem que falhou nunca diz "nenhum disco"), disco tirado no meio (antes do apagar, `ErrLixGone`:
"o disco não está mais lá", nada foi apagado; DURANTE o apagar, o relatório parcial (o que saiu e o que ficou) continua na tela e a lista relida só aparece ao fechá-lo), sem a permissão "Volumes removíveis" do macOS (a nota diz onde ligar: Ajustes do Sistema ›
Privacidade e Segurança › Volumes removíveis), leitura longa cancelável (`Esc`), 80x24, 60x16 (testado pelo Model inteiro) e sem cor (`NO_COLOR`).

```
 [0 Máquina › Lixeiras de discos externos]                               v0.5.0
────────────────────────────────────────────────────────────────────────────────
 LIXEIRAS DE DISCOS EXTERNOS · 2 disco(s)
 > ✓ SSD (/Volumes/SSD) · EXFAT · USB · disk5 · 3 pasta(s) apagável(is)
   - Macintosh HD (/) · recusado: é o volume do sistema
────────────────────────────────────────────────────────────────────────────────
 ↑↓ mover  Enter abrir  c ler de novo  ? ajuda  q sair
```

```
 SSD (/VOLUMES/SSD) · EXFAT · USB · disk5
 marcados: 1 · 5 KB
 » Nota do volume.
 > [ ] $RECYCLE.BIN/S-1-5-21-7-1001 · outra conta  [lixeira · Windows] · 12 i…
   [x] .Trashes/501  [lixeira · macOS] · 3 itens · 5 KB
   [ ] .DS_Store  [resto de sistema · macOS] · 1 item · 6,1 KB
   [-] System Volume Information  [só mostrar · Windows] · 2 itens · 100 B · só…
────────────────────────────────────────────────────────────────────────────────
 ↑↓ mover  espaço marcar  p ver plano  r remover…  b básico  ? ajuda  q sair
```

```
 APAGAR DE VEZ AS PASTAS MARCADAS?
 SSD (/Volumes/SSD): 1 pasta(s), 3 itens, 5 KB. Não há como desfazer.

 Volume: SSD (/Volumes/SSD)
   Será apagado de vez:
    - .Trashes/501
   ! Não há como desfazer.

 >[ Cancelar ]<   ( Apagar de vez: digite o nome )

 Digite o nome do disco para apagar de vez, ou Esc para cancelar:
 > ssd▏
   nome do disco: SSD (maiúsculas e minúsculas contam)
 ! O texto não confere com o nome do disco: nada foi apagado.
────────────────────────────────────────────────────────────────────────────────
 O texto não confere com o nome do disco: nada foi apagado.
 digite o nome do disco  Enter apaga (só se igual)  Esc cancela  Ctrl+C sair
```

```
 ✓ Apagado: 3 itens · 1,0 KB                                         [x] fechar
 RESULTADO DO APAGAR
 Volume: SSD
   [ok] .Trashes/501: apagado por inteiro
────────────────────────────────────────────────────────────────────────────────
 ↑↓ rolar  Esc voltar  ? ajuda  q sair
```

Mais telas (80x16, sem cor; o cabeçalho sem cor põe o nome do disco em MAIÚSCULAS, mas a comparação é a do nome real, com caixa):

```
 LIXEIRAS DE DISCOS EXTERNOS · 0 disco(s)
 Nenhum SSD externo, pendrive ou cartão encontrado. Ligue o disco e tecle c para
   ler de novo.
```

```
 SSD (/VOLUMES/SSD) · EXFAT · USB · disk5
 marcados: 0 · 0 B
 » O macOS recusou a operação em alguma pasta (EPERM). Em Ajustes do Sistema ›
   Privacidade e Segurança, libere o Terminal em "Volumes removíveis".
 Nenhuma lixeira nem resto da lista fechada na raiz deste disco.
```

```
 ~ Apagando… Ctrl+C para parar.
 Ctrl+C para (2x sai)
```

Confirmação em 60x16 (o corpo rola; o campo e o nome esperado nunca somem):

```
 APAGAR DE VEZ AS PASTAS MARCADAS?
 SSD (/Volumes/SSD): 2 pasta(s), 15 itens, 340 MB. Não há
   como desfazer.
 ↓ mais 4 linhas
 >[ Cancelar ]<   ( Apagar de vez: digite o nome )
 Digite o nome do disco para apagar de vez, ou Esc para
   cancelar:
 > ssd▏
   nome do disco: SSD (maiúsculas e minúsculas contam)
```

Enquanto o campo está aberto a barra de teclas não oferece `?` nem `q` (são letras do nome): só "digite o nome do disco, Enter, Esc, Ctrl+C sair"
(`tui.KeyTailer`). Durante o apagar a aba mostra o estado "Apagando…"; o resultado (o que saiu e o que ficou, com o motivo) vem de uma vez no fim,
sem barra de progresso por item.

**Testes da aba:** `internal/tui/lixeiras_tab_test.go` e `lixeiras_model_test.go` (backend falso; o Model inteiro, inclusive que `q` e números não
saem com o campo aberto e o Ctrl+C em duas etapas), `internal/cli/tui_lixeiras_test.go` (backend sobre `PrepareBy` falso, plano que mudou, disco
que saiu, Model de ponta a ponta), `internal/lixeiras/selectby_test.go` e, **numa imagem de disco criada e desanexada pelo próprio teste**,
`internal/lixeiras/tui_real_darwin_test.go` (`TOOLKIT_REAL_VOLUME_TEST=1`, pelo build-slot e FORA do sandbox): lê, abre o disco, tenta sem o
nome (nada sai) e com o nome (as pastas saem; as sentinelas ficam iguais). Só nos testes (`export_test.go`) a listagem aceita a imagem; não há flag nem variável para isso.

## Teste num pendrive que dá para perder (macOS)

O apagar ainda não foi provado num disco físico (os testes usam imagem de disco, que o binário normal recusa). Use um pendrive **que você possa
perder**, em exFAT ou FAT32 (NTFS no macOS é só leitura). Troque `NOME` pelo nome do pendrive no Finder. O binário fica fora do git, em
`~/toolkit-teste/toolkit` (na raiz do repo, na `main`: `go build -o ~/toolkit-teste/toolkit ./cmd/toolkit`).

1. Ligue o pendrive e confira o nome e o que já há nele: `ls -A /Volumes/NOME`.
2. Crie as pastas de exemplo (uma da lixeira do Windows, uma do Linux) e um arquivo que tem de sobreviver, com as aspas como estão:

   ```sh
   P="/Volumes/NOME" && test -d "$P" &&
     mkdir -p "$P/"'$RECYCLE.BIN/S-1-5-21-1' "$P/.Trash-1000/files" &&
     echo x > "$P/"'$RECYCLE.BIN/S-1-5-21-1/$I0001' &&
     echo x > "$P/.Trash-1000/files/foto.txt" &&
     echo "nao apagar" > "$P/leia-me.txt" && ls -A "$P"
   ```

3. Abra o app com `~/toolkit-teste/toolkit` e tecle `6` ("Limpar as lixeiras de SSD e pendrive"). Se o macOS pedir acesso ao volume removível,
   permita (depois: Ajustes do Sistema › Privacidade e Segurança).
4. Confira que o pendrive aparece na lista. O disco do Mac não aparece; uma imagem montada (a de um simulador, por exemplo) aparece recusada.
   Vá até o pendrive com `↑↓` e tecle `Enter`.
5. Confira as marcas: no Mac, `$RECYCLE.BIN/S-1-5-21-1` e `.Trash-1000` vêm **desmarcadas** ("outra conta": não são da sua conta do
   Mac); os restos do próprio macOS (`._*`, `.Spotlight-V100`, `.fseventsd`), se
   aparecerem, desmarcados. Se o pendrive já foi usado num Mac, pode aparecer `.Trashes/<seu uid>` **marcada** (o que você já jogou na
   lixeira desse pendrive, se o número for o seu) e outras `.Trashes/<uid>` desmarcadas, de outras contas ou computadores. Marque com **espaço**, uma a uma, `$RECYCLE.BIN/S-1-5-21-1` e `.Trash-1000` (`t`
   não as marca). `p` mostra o plano sem apagar nada e diz quantas são de outra conta; tecle `Esc` para voltar à lista.
6. Tecle `r`, leia a confirmação, digite o nome do pendrive (maiúsculas e minúsculas contam) e `Enter`. Não há como desfazer. Se a tela disser
   que o disco saiu com o pendrive ainda ligado, nada foi apagado: tecle `c`, abra o pendrive de novo, repita e anote o que aconteceu.
7. Leia o resultado (o que saiu, o que ficou, o espaço livre), tecle `Esc` e depois `q` para sair.
8. Confira de novo: `ls -A /Volumes/NOME` sem `$RECYCLE.BIN` nem `.Trash-1000`, e `cat /Volumes/NOME/leia-me.txt` ainda diz `nao apagar`.
   Arquivos `._*` podem continuar ali: são do macOS e não são falha.

## A VERIFICAR em máquina real (aba)

Windows com pendrive real, Linux com pendrive real, macOS com SSD real e com NTFS, a permissão "Volumes removíveis" de verdade e snapshots APFS.
Nada disso foi exercitado fora de imagem virtual (macOS) e dados sintéticos.
