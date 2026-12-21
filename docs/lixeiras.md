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
| `$RECYCLE.BIN`, `RECYCLER`, `RECYCLED` | lixeira | Windows | sim | sim |
| `.Trashes` | lixeira | macOS | sim | sim |
| `.Trash-<uid>` (só dígitos ASCII), `.Trash` | lixeira | Linux | sim | sim |
| `.Spotlight-V100`, `.fseventsd`, `.TemporaryItems` | resto de sistema | macOS | **não** | sim |
| `.DS_Store` (arquivo), `._*` (arquivo, só na raiz) | resto de sistema | macOS | **não** | sim |
| `.DocumentRevisions-V100` | só mostrar | macOS | não | **nunca** (guarda versões de documentos) |
| `System Volume Information` | só mostrar | Windows | não | **nunca** |
| `lost+found` | só mostrar | Linux | não | **nunca** |
| `FOUND.nnn` (3 dígitos, do chkdsk) | só mostrar | Windows | não | **nunca** |

"Nunca apagar" é propriedade da **classificação** (`Spec.Deletable=false`), não da tela: o apagar do PR 2 recusa por ela.
Se um nome da lista aparece como o tipo errado (um link no lugar da pasta, um arquivo onde se espera pasta) a entrada vira
`ignorado`: não é lida, não é seguida e nunca é apagável.

## Que volume é candidato (e por que "na dúvida, recusa")

Só volume **externo/removível**, provado pelo sistema. Entre os volumes que o sistema lista como externos, são recusados, com o motivo na saída: o volume do sistema; qualquer volume **no mesmo
disco físico** do sistema (inclusive o macOS iniciado de um SSD externo: o disco do sistema vem de onde `/` está, nunca da etiqueta
"interno/externo"); rede e dispositivo que não é local; disco interno; imagem do sistema; não montado; e tudo que não deu para provar.
Se o disco do sistema não puder ser identificado, **nenhum** volume é candidato.

| SO | Como lista (só leitura) | Prova de "externo" |
|---|---|---|
| macOS | `diskutil info -plist /` (disco do sistema) e `diskutil list -plist external`; para cada volume montado `diskutil info -plist <id>` | `Internal=false` E `RemovableMediaOrExternalDevice=true`, disco físico (lojas do APFS) diferente do do sistema |
| Linux | `lsblk -J -b -o ...` e `/proc/self/mountinfo` | disco com `TRAN=usb` ou `RM`, que não guarda `/`, `/boot`, `/home`, `/usr`, `/var`, `/opt`, `/etc`; sem `mountinfo` não prova |
| Windows | UM script PowerShell só com `Get-*` (`Get-Disk`, `Get-Partition`, `Get-Volume`, `Get-CimInstance Win32_Volume`) | disco com barramento `USB`, fora do disco da partição de sistema/boot e de `%SystemDrive%` |

**Imagem de disco anexada pelo usuário** (um `.dmg` aberto) conta como externa se estiver num disco inteiro diferente do sistema:
é assim que o teste real é possível. Imagem do sistema (`SystemImage`, `OSInternalMedia`) é recusada. Cartão SD de leitor interno
(`mmcblk`, sem `TRAN=usb` nem `RM`) nem aparece na lista do Linux (limite documentado). Disco interno que o sistema não lista como externo também não aparece.

### Identidade presa ao descritor aberto

A raiz é aberta com `os.OpenRoot` e a **identidade é conferida no descritor**, não no caminho: `st_dev` da raiz montada tem de ser o
`st_rdev` do nó de dispositivo que o `diskutil` anunciou (macOS) ou o `MAJ:MIN` do `lsblk` (Linux); no Windows, o número de série do
volume lido no handle. Isso recusa uma pasta comum criada em `/Volumes/AlgumaCoisa` e um ponto de montagem trocado depois da
listagem. O caminho do ponto de montagem **não pode passar por link** (`EvalSymlinks` tem de devolver o mesmo caminho).
A identidade (UUID, dispositivo, `dev`, tipo de sistema de arquivos, ponto de montagem) vai no modelo e no `--json`: o PR 2
reconfere os mesmos campos entre o plano e a execução.

## Como lê cada entrada

- `os.Root.FS()` + `Lstat` em TODA entrada; só **pasta comum** é percorrida; arquivo comum soma bytes.
- Link simbólico, ponto de reanálise (junção, ponto de montagem, OneDrive no Windows), pipe, socket e dispositivo **contam como 1 item e
  nunca são seguidos**. (`os.Root` impede escapar da raiz, mas segue link que fica dentro dela: por isso o `Lstat` de tudo.)
- Pasta em **outro dispositivo** (outro ponto de montagem) não é atravessada nem contada.
- Tamanhos em unidades de 1000 (KB, MB, GB como o fabricante do disco anuncia).
- "Itens" = tudo que some junto (arquivos e pastas dentro da entrada). Bytes = soma dos tamanhos dos arquivos comuns.
- Limites: 500 000 itens por entrada, profundidade 64, 200 000 entradas na raiz, 5 minutos no total. Passou, o resultado diz
  "pelo menos N" (`truncated`).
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
- **Permissão:** no macOS, `.Trashes` (e volumes removíveis) pode exigir permissão: Ajustes do Sistema › Privacidade e Segurança ›
  "Volumes removíveis" e, se continuar, "Acesso Total ao Disco" para o Terminal. Nas demais plataformas, a pasta de outro usuário ou
  do administrador. O toolkit **nunca eleva sozinho** (sem `sudo`, sem UAC).

## Uso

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
  FORA do sandbox do agente (o `hdiutil` precisa). Cria uma imagem exFAT, FAT32, APFS e HFS+ em pasta temporária, anexa com `-nobrowse`, planta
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
