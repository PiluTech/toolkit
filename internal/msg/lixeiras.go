package msg

// `toolkit lixeiras` (docs/lixeiras.md).
const (
	LixeirasShort      = "Acha lixeiras e restos de sistema em SSD externo e pendrive (só leitura)"
	LixeirasLong       = "Procura, na RAIZ de cada SSD externo, pendrive e cartão montado, as pastas ocultas que ficam depois de excluir arquivos ($RECYCLE.BIN, RECYCLER, RECYCLED, .Trashes, .Trash-<uid>, .Trash) e os restos de sistema (.Spotlight-V100, .fseventsd, .TemporaryItems, .DS_Store, ._*), seja qual for o sistema que criou a pasta. Mostra a pasta, o sistema de origem, o tamanho e o número de itens. System Volume Information, lost+found, FOUND.nnn e .DocumentRevisions-V100 só são mostrados e NUNCA apagados. Só lê: nada é apagado, montado, ejetado nem elevado, e o disco do sistema, outro volume do mesmo disco físico, rede e imagens do sistema são recusados na dúvida. Links e pontos de montagem dentro das pastas nunca são seguidos. O NTFS no macOS é só leitura: aparece, mas não dá para apagar aqui."
	LixeirasTab        = "Para apagar, use `toolkit lixeiras limpar` ou a aba \"Lixeiras de discos externos\" da tela (`toolkit tui`)."
	FlagLixeirasJSON   = "saída em JSON (volumes, entradas, recusas e notas)"
	FlagLixeirasVolume = "lê só o volume montado neste caminho (tem de ser um volume externo da listagem)"
	LixeirasReading    = "Lendo os volumes externos (só leitura)..."
	LixeirasNoVolume   = "nenhum volume externo da listagem está montado em %s"
)
