package lixeiras

import (
	"io/fs"
	"strconv"
)

// A `.Trash` da raiz de um volume é DIVIDIDA entre usuários do Linux (.Trash/<uid>/{files,info}, especificação freedesktop):
// apagá-la por inteiro leva junto a lixeira dos outros, e em FAT/exFAT nada no sistema impede. Ela só é apagável quando tudo no
// primeiro nível é uma pasta comum com o nome exato do uid de quem roda. A prova é pelo NOME: o dono do arquivo, em FAT/exFAT,
// vem da montagem e não prova nada. Vale na leitura (decide) e de novo no portão do apagar (removeDirEntry), no disco.

func sharedTrash(goos, pattern string) bool { return goos == "linux" && pattern == ".Trash" }

// sharedTrashRefusal lista o primeiro nível de dir e devolve "" quando ele é todo do próprio usuário, WhyOtherUser quando há
// pasta de outro uid e WhyUnproven na dúvida (nome que não é número, link, arquivo, erro de leitura, uid desconhecido).
func sharedTrashRefusal(fsys Tree, dir string, uid int, uidKnown bool) string {
	if !uidKnown {
		return WhyUnproven
	}
	own, why := strconv.Itoa(uid), ""
	err := fsys.ReadDir(dir, func(d fs.DirEntry) bool {
		info, err := d.Info()
		switch {
		case err != nil || kindOf(info) != "pasta" || !digits(d.Name()):
			why = WhyUnproven
		case d.Name() != own:
			why = WhyOtherUser
		}
		return why == "" // no máximo um nome passa (o próprio): a primeira recusa encerra
	})
	if err != nil {
		return WhyUnproven
	}
	return why
}
