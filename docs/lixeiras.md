# `toolkit lixeiras`: lixeiras e restos de sistema em SSD externo e pendrive

> **Estado:** PR 1 de 3 (decisão do Paulo, 2026-12-21). **Só ACHA e LISTA** (texto e `--json`). Nada aqui apaga, monta, ejeta ou eleva.
> O apagar vem no PR 2 (CLI) e a aba da TUI no PR 3. Como a regra do projeto é "nada só na CLI", **nenhuma release sai antes do PR 3**.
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
| `$RECYCLE.BIN` | lixeira | Windows | sim | sim |
| `RECYCLER`, `RECYCLED` | lixeira | Windows | **só com prova no conteúdo** | sim |
| `.Trashes` | lixeira | macOS | sim | sim |
| `.Trash-<uid>` (só dígitos ASCII) | lixeira | Linux | sim | sim |
| `.Trash` | lixeira | Linux | **só com prova no conteúdo** | sim |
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
`$RECYCLE.BIN` e `.Trashes` seguem marcadas (nome específico demais para ser pasta de usuário).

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
- **Não apagável por inteiro** (`deletable=false`, com `why`): outro ponto de montagem dentro (`outro-ponto`), link/ponto de reanálise/
  especial dentro (`links`), pasta não lida por inteiro (`nao-lida`), volume somente leitura. **Decisão (PR 1):** nada de exceção para links
  nesta etapa; o PR 2 apaga a pasta inteira. Se o PR 2 vier a apagar item a item pelo `os.Root`, removendo o próprio link sem segui-lo,
  essa regra é reaberta lá e documentada aqui. `default_marked` é sempre `false` quando não é apagável.
- Nome cru lido do diretório fica em `Entry.Raw` (o PR 2 reabre por ele); tela e JSON mostram só `Entry.Name` (escapado por
  `textsafe`); rótulo do volume, ponto de montagem e mensagens de erro também passam por `textsafe`/`jsonSafe` na saída.

> **Observação medida no teste real:** o macOS cria arquivos `._*` (AppleDouble) ao lado do que se grava em FAT/exFAT. Por isso a pasta
> `$RECYCLE.BIN` de um volume FAT usado no Mac costuma ter mais itens e bytes do que o Windows deixou. Os números são o que
> há de fato no disco.

## Limites honestos (aparecem como nota no resultado)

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

O comando está **oculto da ajuda** (`Hidden`) até o PR 3: continua executável por nome, mas não aparece em `toolkit --help`.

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
escreve, apaga, renomeia ou muda permissão, nem importa `os/exec` ou `net`**. O PR 2 acrescenta o apagar num arquivo próprio e esse
teste passa a conhecer a única exceção.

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

## Próximos PRs

- **PR 2:** `toolkit lixeiras apagar` (e `--dry-run`): apagar relativo ao diretório aberto (`os.Root`), identidade reconferida entre o
  plano e a execução, tela com pasta/origem/tamanho/itens, confirmação com foco em Cancelar, `--yes` sem terminal, falha em um item não
  derruba os outros e o resultado diz o que sobrou e por quê.
- **PR 3:** aba na TUI com a mesma capacidade. Só então sai release.
