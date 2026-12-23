package msg

// `toolkit lixeiras limpar` (docs/lixeiras.md).
const (
	LimparShort       = "Apaga as lixeiras e restos de sistema marcados de um SSD externo ou pendrive (apaga de vez)"
	LimparLong        = "Mostra o plano (volume, pasta, sistema de origem, itens e tamanho) só do que está marcado e apaga depois de uma confirmação digitada com o nome do volume. Apaga item a item, sem seguir link e sem atravessar outro disco; nunca eleva nem muda permissão. Lixeira de outra conta ou computador nunca vem marcada e --sim não a inclui: nomeie com --outra-conta. --incluir acrescenta restos de sistema da lista (.Spotlight-V100, .fseventsd, .TemporaryItems, .DS_Store, ._*). --dry-run só mostra. Sem terminal, só com --sim e --volume."
	FlagLimparIncluir = "resto de sistema a apagar também, pelo nome da lista (repetível): .Spotlight-V100, .fseventsd, .TemporaryItems, .DS_Store, ._*"
	FlagLimparOutra   = "lixeira de outra conta ou computador a apagar também, pelo nome exato que o plano mostra (repetível; exige --volume)"
	FlagLimparDry     = "mostra o plano e não apaga nada"
	LimparUndo        = "Tudo sai de vez: não vai para outra lixeira. Não há como desfazer."
	FlagLimparSim     = "confirma sem digitar (exige --volume; é a confirmação de quem não tem terminal)"
)
