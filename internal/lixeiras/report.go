package lixeiras

import (
	"fmt"
	"strings"

	"github.com/PiluTech/toolkit/internal/diagfmt"
	"github.com/PiluTech/toolkit/internal/textsafe"
)

// Text monta a listagem legível (pt-BR, en ou es). Todo texto que veio do disco ou do sistema (nome do volume, ponto de
// montagem, mensagens de erro) passa por textsafe.
func Text(r *Report, l diagfmt.Lang) string {
	var b strings.Builder
	T := func(pt, en, es string) string { return diagfmt.T(l, pt, en, es) }
	fmt.Fprintf(&b, "%s (%s)\n", T("Lixeiras e restos de sistema em volumes externos", "Trash folders and system leftovers on external volumes", "Papeleras y restos del sistema en volúmenes externos"), textsafe.Line(r.OS))
	for _, s := range r.Skipped {
		fmt.Fprintf(&b, "! %s: %s\n", T("não deu para ler", "could not read", "no se pudo leer"), textsafe.Line(s))
	}
	var cand, refused []VolumeReport
	for _, v := range r.Volumes {
		if v.Volume.Eligible {
			cand = append(cand, v)
		} else {
			refused = append(refused, v)
		}
	}
	if len(cand) == 0 && len(refused) == 0 && len(r.Skipped) > 0 {
		// a listagem falhou: dizer "nenhum SSD" seria mentira, o disco pode estar lá
		fmt.Fprintf(&b, "\n%s\n", T("Não deu para listar os volumes (motivo acima): nada foi lido, e isso NÃO quer dizer que não há SSD ou pendrive.",
			"Could not list the volumes (reason above): nothing was read, and that does NOT mean there is no SSD or USB stick.",
			"No se pudieron listar los volúmenes (motivo arriba): no se leyó nada, y eso NO significa que no haya SSD ni memoria USB."))
	} else if len(cand) == 0 && len(refused) == 0 {
		fmt.Fprintf(&b, "\n%s\n", T("Nenhum SSD externo, pendrive ou cartão encontrado.", "No external SSD, USB stick or card found.", "No se encontró ningún SSD externo, memoria USB ni tarjeta."))
	}
	for _, v := range cand {
		writeVolume(&b, v, l)
	}
	if len(refused) > 0 {
		fmt.Fprintf(&b, "\n%s\n", T("Volumes que o toolkit não lê:", "Volumes the toolkit does not read:", "Volúmenes que el toolkit no lee:"))
		for _, v := range refused {
			fmt.Fprintf(&b, "  - %s: %s\n", volumeName(v.Volume), refusalText(v.Volume.Refusal, l))
			if v.Err != "" {
				fmt.Fprintf(&b, "      %s\n", textsafe.Line(v.Err))
			}
		}
	}
	if len(cand) > 0 {
		fmt.Fprintf(&b, "\n%s\n", T("Só leitura: nada foi apagado, montado ou alterado.", "Read-only: nothing was deleted, mounted or changed.", "Solo lectura: no se borró, montó ni cambió nada."))
	}
	return b.String()
}

func volumeName(v Volume) string {
	name := textsafe.Line(v.Label)
	if name == "" {
		name = textsafe.Line(v.Device)
	}
	if name == "" {
		name = "?"
	}
	if v.Mount != "" {
		return fmt.Sprintf("%s (%s)", name, textsafe.Line(v.Mount))
	}
	return name
}

func writeVolume(b *strings.Builder, vr VolumeReport, l diagfmt.Lang) {
	T := func(pt, en, es string) string { return diagfmt.T(l, pt, en, es) }
	v := vr.Volume
	parts := []string{}
	for _, p := range []string{strings.ToUpper(textsafe.Line(v.FS)), textsafe.Line(v.Bus), textsafe.Line(v.Disk)} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if v.ReadOnly {
		parts = append(parts, T("somente leitura", "read-only", "solo lectura"))
	}
	fmt.Fprintf(b, "\n%s: %s\n", T("Volume", "Volume", "Volumen"), volumeName(v))
	if len(parts) > 0 {
		fmt.Fprintf(b, "  %s\n", strings.Join(parts, " · "))
	}
	for _, e := range vr.Entries {
		fmt.Fprintf(b, "  %s %s\n", mark(e), entryLine(e, l))
	}
	for _, n := range vr.Notes {
		fmt.Fprintf(b, "  » %s\n", noteText(n.Code, l))
	}
	if vr.Err != "" {
		fmt.Fprintf(b, "  ! %s\n", textsafe.Line(vr.Err))
	}
}

// mark: [x] marcada por padrão, [ ] desmarcada, [-] só mostrar ou que não pode ser apagada agora.
func mark(e Entry) string {
	switch {
	case e.Category == CatShowOnly || !e.Deletable:
		return "[-]"
	case e.DefaultMarked:
		return "[x]"
	}
	return "[ ]"
}

func entryLine(e Entry, l diagfmt.Lang) string {
	T := func(pt, en, es string) string { return diagfmt.T(l, pt, en, es) }
	size := ""
	if e.Items > 0 {
		pre := ""
		if e.Truncated {
			pre = T("pelo menos ", "at least ", "al menos ")
		}
		n := fmt.Sprintf(T("%s%d itens", "%s%d items", "%s%d elementos"), pre, e.Items)
		if e.Items == 1 {
			n = fmt.Sprintf(T("%s1 item", "%s1 item", "%s1 elemento"), pre)
		}
		size = fmt.Sprintf(" · %s · %s", n, diagfmt.Bytes(uint64(max64(e.Bytes, 0)), false, l))
	}
	what := fmt.Sprintf("%s · %s", categoryText(e.Category, l), originText(e.Origin))
	state := entryState(e, l)
	return fmt.Sprintf("%s  [%s]%s%s", ItemName(e), what, size, state)
}

// entryState é o porquê (com " · " na frente) de uma entrada não vir marcada ou não ser apagável; "" = sem ressalva.
func entryState(e Entry, l diagfmt.Lang) string {
	T := func(pt, en, es string) string { return diagfmt.T(l, pt, en, es) }
	state := ""
	switch {
	case e.State == StateIgnored:
		k := kindText(e.Kind, l)
		state = " · " + fmt.Sprintf(T("é %s e não o esperado: não é lido nem apagado", "is a %s, not what is expected: not read, not deleted", "es %s y no lo esperado: no se lee ni se borra"), k)
	case e.Explicit:
		state = " · " + foreignText(e, l)
	case e.State == StateNoPerm && e.NoRead:
		state = " · " + T("a pasta não tem leitura (modo 1333, assim o Finder cria): não dá para ler o tamanho",
			"the folder has no read bit (mode 1333, how Finder creates it): its size cannot be read",
			"la carpeta no tiene lectura (modo 1333, así la crea el Finder): no se puede leer el tamaño")
	case e.State == StateNoPerm && e.PermKind == PermPrivacy:
		state = " · " + T("o sistema recusou a operação (EPERM)", "the system refused the operation (EPERM)", "el sistema rechazó la operación (EPERM)")
	case e.State == StateNoPerm:
		state = " · " + T("sem permissão para ler (dono ou modo da pasta)", "no permission to read (folder owner or mode)", "sin permiso para leer (dueño o modo de la carpeta)")
	case e.State == StateError:
		state = " · " + T("erro ao ler", "read error", "error al leer") + ": " + textsafe.Line(e.Err)
	case e.Category == CatShowOnly:
		state = " · " + T("só mostrar: nunca é apagada", "show only: never deleted", "solo mostrar: nunca se borra")
	case !e.Deletable:
		state = " · " + whyText(e.Why, l)
	case e.Why == WhyNoEvidence:
		state = " · " + whyText(e.Why, l)
	case !e.DefaultMarked:
		state = " · " + T("desmarcada por padrão", "unchecked by default", "desmarcada por defecto")
	}
	if e.Stays {
		state += " · " + T("o que está solto em "+e.Name+" e não é de uma conta fica", "what is loose in "+e.Name+" and belongs to no account stays", "lo que está suelto en "+e.Name+" y no es de ninguna cuenta se queda")
	}
	return state
}

// foreignText explica um item que só entra por escolha explícita.
func foreignText(e Entry, l diagfmt.Lang) string {
	T := func(pt, en, es string) string { return diagfmt.T(l, pt, en, es) }
	if e.Owner == "" {
		return T("não dá para provar de quem é: só por escolha explícita", "no way to prove whose it is: only by explicit choice", "no se puede probar de quién es: solo por elección explícita")
	}
	id := textsafe.Line(e.Owner)
	return fmt.Sprintf(T("id %s, de outra conta ou computador: só por escolha explícita", "id %s, from another account or computer: only by explicit choice", "id %s, de otra cuenta u ordenador: solo por elección explícita"), id)
}

// EntryNote é entryState sem o " · " da frente, para as telas: o motivo de a entrada não vir marcada ou não ser apagável.
func EntryNote(e Entry, l diagfmt.Lang) string {
	return strings.TrimPrefix(entryState(e, l), " · ")
}

func whyText(why string, l diagfmt.Lang) string {
	T := func(pt, en, es string) string { return diagfmt.T(l, pt, en, es) }
	switch why {
	case WhyOtherDevice:
		return T("há outro ponto de montagem dentro: não dá para apagar a pasta por inteiro", "there is another mount point inside: the folder cannot be deleted as a whole", "hay otro punto de montaje dentro: no se puede borrar la carpeta entera")
	case WhyForeign:
		return T("de outra conta ou computador: só por escolha explícita", "from another account or computer: only by explicit choice", "de otra cuenta u ordenador: solo por elección explícita")
	case WhyUnproven:
		return T("não dá para provar de quem é o que há dentro: não é apagada", "cannot prove whose the contents are: not deleted", "no se puede probar de quién es lo que hay dentro: no se borra")
	case WhyIncomplete:
		return T("a leitura da raiz não terminou: nada é apagável", "reading the root did not finish: nothing can be deleted", "la lectura de la raíz no terminó: no se puede borrar nada")
	case WhyTruncated:
		return T("a leitura foi cortada pelo limite: o que há dentro não foi visto por inteiro, não dá para apagar", "reading hit the limit: what is inside was not seen in full, cannot be deleted", "la lectura llegó al límite: lo que hay dentro no se vio por completo, no se puede borrar")
	case WhyReadOnly:
		return T("volume somente leitura: não dá para apagar", "read-only volume: cannot be deleted", "volumen de solo lectura: no se puede borrar")
	case WhyNoEvidence:
		return T("nome igual ao de uma lixeira, sem prova no conteúdo: desmarcada", "same name as a trash folder, no proof in the contents: unchecked", "mismo nombre que una papelera, sin prueba en el contenido: desmarcada")
	case WhyState:
		return T("não foi lida por inteiro: não dá para apagar", "was not read in full: cannot be deleted", "no se leyó por completo: no se puede borrar")
	}
	return T("não dá para apagar aqui", "cannot be deleted here", "no se puede borrar aquí")
}

func kindText(k string, l diagfmt.Lang) string {
	switch k {
	case "pasta":
		return diagfmt.T(l, "uma pasta", "a folder", "una carpeta")
	case "arquivo":
		return diagfmt.T(l, "um arquivo", "a file", "un archivo")
	case "link":
		return diagfmt.T(l, "um link", "a link", "un enlace")
	}
	return diagfmt.T(l, "um item especial", "a special item", "un elemento especial")
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func categoryText(c Category, l diagfmt.Lang) string {
	switch c {
	case CatTrash:
		return diagfmt.T(l, "lixeira", "trash", "papelera")
	case CatLeftover:
		return diagfmt.T(l, "resto de sistema", "system leftover", "resto del sistema")
	}
	return diagfmt.T(l, "só mostrar", "show only", "solo mostrar")
}

func originText(o Origin) string {
	switch o {
	case OriginWindows:
		return "Windows"
	case OriginMac:
		return "macOS"
	case OriginLinux:
		return "Linux"
	}
	return "?"
}

func refusalText(r Refusal, l diagfmt.Lang) string {
	T := func(pt, en, es string) string { return diagfmt.T(l, pt, en, es) }
	switch r {
	case RefSystem:
		return T("faz parte do sistema", "part of the system", "parte del sistema")
	case RefSameDisk:
		return T("está no mesmo disco físico que o sistema", "on the same physical disk as the system", "en el mismo disco físico que el sistema")
	case RefInternal:
		return T("disco interno", "internal disk", "disco interno")
	case RefNetwork:
		return T("não é um dispositivo local", "not a local device", "no es un dispositivo local")
	case RefImage:
		return T("imagem de disco montada (.dmg, disco do simulador...): não é um disco externo de verdade, recusada", "mounted disk image (.dmg, simulator disk...): not a real external disk, refused", "imagen de disco montada (.dmg, disco del simulador...): no es un disco externo real, rechazada")
	case RefPartition:
		return T("partição de serviço (EFI, Recovery ou reservada), não de dados: recusada", "service partition (EFI, Recovery or reserved), not a data one: refused", "partición de servicio (EFI, Recovery o reservada), no de datos: rechazada")
	case RefNotMounted:
		return T("não está montado (o toolkit nunca monta; monte pelo sistema para ver)", "not mounted (the toolkit never mounts; mount it with the system to see it)", "no está montado (el toolkit nunca monta; móntelo con el sistema para verlo)")
	case RefIdentity:
		return T("não deu para provar a identidade do volume (sem UUID, outro dispositivo ou volume trocado): recusado", "could not prove the volume identity (no UUID, another device or a swapped volume): refused", "no se pudo probar la identidad del volumen (sin UUID, otro dispositivo o volumen cambiado): rechazado")
	case RefLink:
		return T("o ponto de montagem passa por um link: recusado", "the mount point goes through a link: refused", "el punto de montaje pasa por un enlace: rechazado")
	case RefOpen:
		return T("não foi possível abrir a raiz", "could not open the root", "no se pudo abrir la raíz")
	}
	return T("não deu para provar que é um disco externo: na dúvida, recusado", "could not prove it is an external disk: refused when in doubt", "no se pudo probar que es un disco externo: rechazado ante la duda")
}

func noteText(code string, l diagfmt.Lang) string {
	T := func(pt, en, es string) string { return diagfmt.T(l, pt, en, es) }
	switch code {
	case NoteNTFSMac:
		return T("NTFS no macOS é só leitura: aqui dá para ver, não para apagar (o toolkit não instala driver nem contorna). Apague pelo Windows ou pelo Linux.",
			"NTFS on macOS is read-only: you can see it here, not delete it (the toolkit installs no driver and works around nothing). Delete from Windows or Linux.",
			"NTFS en macOS es de solo lectura: aquí se puede ver, no borrar (el toolkit no instala controladores ni lo evita). Borre desde Windows o Linux.")
	case NoteReadOnly:
		return T("O volume está montado somente leitura: nada será apagado aqui.", "The volume is mounted read-only: nothing will be deleted here.", "El volumen está montado en solo lectura: aquí no se borrará nada.")
	case NoteNoPermMac:
		return T("O macOS recusou a operação em alguma pasta (EPERM: proteção de privacidade). Em Ajustes do Sistema › Privacidade e Segurança, libere o Terminal (ou o app que roda o toolkit) em \"Volumes removíveis\" e, se continuar, em \"Acesso Total ao Disco\"; rode de novo. O toolkit nunca usa sudo sozinho.",
			"macOS refused the operation on some folder (EPERM: privacy protection). In System Settings › Privacy & Security, allow Terminal (or the app running the toolkit) under \"Removable Volumes\" and, if it persists, \"Full Disk Access\"; run again. The toolkit never uses sudo on its own.",
			"macOS rechazó la operación en alguna carpeta (EPERM: protección de privacidad). En Ajustes del Sistema › Privacidad y seguridad, permita Terminal (o la app que ejecuta el toolkit) en \"Volúmenes extraíbles\" y, si persiste, en \"Acceso total al disco\"; ejecute de nuevo. El toolkit nunca usa sudo por su cuenta.")
	case NoteNoPermOp:
		return T("O sistema recusou a operação em alguma pasta (EPERM): atributo imutável, ACL ou proteção do sistema de arquivos. Não é a permissão de dono ou modo.",
			"The system refused the operation on some folder (EPERM): immutable attribute, ACL or file-system protection. It is not owner or mode permission.",
			"El sistema rechazó la operación en alguna carpeta (EPERM): atributo inmutable, ACL o protección del sistema de archivos. No es el permiso de dueño o modo.")
	case NoteNoPerm:
		return T("O sistema negou a leitura de alguma pasta por dono ou modo (EACCES: talvez de outro usuário ou do administrador). O toolkit nunca eleva sozinho: abra um terminal como administrador/root se quiser lê-la. Não é a proteção de privacidade do macOS.",
			"The system denied reading some folder by owner or mode (EACCES: maybe another user's or the administrator's). The toolkit never elevates on its own: open an administrator/root terminal to read it. It is not macOS privacy protection.",
			"El sistema negó la lectura de alguna carpeta por dueño o modo (EACCES: quizá de otro usuario o del administrador). El toolkit nunca eleva por su cuenta: abra un terminal de administrador/root para leerla. No es la protección de privacidad de macOS.")
	case NoteTrashesNoRead:
		return T("O Finder cria o .Trashes com modo 1333: ninguém tem leitura (só o root lê), e por isso o toolkit não consegue ler o tamanho. É o caso comum. Cada usuário tem uma subpasta (.Trashes/<uid>); a com o id da conta atual não pôde ser aberta com segurança, então nada será apagado aqui.",
			"Finder creates .Trashes with mode 1333: nobody has read access (only root can read it), so the toolkit cannot read its size. That is the common case. Each user has a subfolder (.Trashes/<uid>); the one with the id of the current account could not be opened safely, so nothing will be deleted here.",
			"Finder crea .Trashes con modo 1333: nadie tiene lectura (solo root lee), y por eso el toolkit no puede leer el tamaño. Es el caso común. Cada usuario tiene una subcarpeta (.Trashes/<uid>); la que tiene el id de la cuenta actual no se pudo abrir con seguridad, así que aquí no se borrará nada.")
	case NoteIncomplete:
		return T("A leitura da raiz NÃO terminou (erro ou limite): esta lista está incompleta e nada nela é apagável. Não quer dizer que não há outras lixeiras.",
			"Reading the root did NOT finish (error or limit): this list is incomplete and nothing in it can be deleted. It does not mean there are no other trash folders.",
			"La lectura de la raíz NO terminó (error o límite): esta lista está incompleta y nada en ella se puede borrar. No significa que no haya otras papeleras.")
	case NoteTimeout:
		return T("O volume demorou demais para responder (travado?): a leitura foi interrompida, a lista está incompleta e nada é apagável.",
			"The volume took too long to answer (hung?): reading was stopped, the list is incomplete and nothing can be deleted.",
			"El volumen tardó demasiado en responder (¿bloqueado?): se interrumpió la lectura, la lista está incompleta y no se puede borrar nada.")
	case NoteTruncated:
		return T("Leitura limitada: os números são \"pelo menos\".", "Read limit reached: numbers are \"at least\".", "Lectura limitada: los números son \"al menos\".")
	case NoteNone:
		return T("Nenhuma lixeira nem resto da lista fechada na raiz deste volume.", "No trash folder or leftover from the closed list at the root of this volume.", "Ninguna papelera ni resto de la lista cerrada en la raíz de este volumen.")
	case NoteHasNotFollows:
		return T("Há links ou pontos de reanálise dentro: são contados e nunca seguidos; ao apagar, só o próprio link sai.", "There are links or reparse points inside: counted and never followed; when deleting, only the link itself goes.", "Hay enlaces o puntos de reanálisis dentro: se cuentan y nunca se siguen; al borrar, solo sale el propio enlace.")
	case NoteTrashesOwn:
		return T("O .Trashes (modo 1333) não deixa listar, mas a subpasta com o id da conta atual (.Trashes/<uid>) deixa: o item é o CONTEÚDO dela, e é só isso que se apaga. Existem outras subpastas, de outras contas ou computadores, que o toolkit não vê nem apaga.",
			"The .Trashes folder (mode 1333) cannot be listed, but the subfolder with the id of the current account (.Trashes/<uid>) can: the item is its CONTENTS, and that is all that gets deleted. Other subfolders, from other accounts or computers, exist that the toolkit neither sees nor deletes.",
			"La carpeta .Trashes (modo 1333) no se puede listar, pero la subcarpeta con el id de la cuenta actual (.Trashes/<uid>) sí: el elemento es su CONTENIDO, y solo eso se borra. Existen otras subcarpetas, de otras cuentas u ordenadores, que el toolkit ni ve ni borra.")
	case NoteOwners:
		return T("Há lixeiras separadas por conta. Só vem marcada a pasta com o id da conta que roda o toolkit, e o mesmo id se repete entre computadores (501 no macOS e 1000 no Linux são o primeiro usuário): confira antes de apagar. As de outras contas ou computadores só saem por escolha explícita.",
			"There are trash folders split by account. Only the folder with the id of the account running the toolkit comes marked, and the same id repeats across computers (501 on macOS and 1000 on Linux are the first user): check before deleting. Those from other accounts or computers only go by explicit choice.",
			"Hay papeleras separadas por cuenta. Solo viene marcada la carpeta con el id de la cuenta que ejecuta el toolkit, y el mismo id se repite entre ordenadores (501 en macOS y 1000 en Linux son el primer usuario): compruebe antes de borrar. Las de otras cuentas u ordenadores solo se borran por elección explícita.")
	case NoteHasOtherDev:
		return T("Há outro ponto de montagem dentro: ignorado, e a pasta não é apagável por inteiro.", "There is another mount point inside: ignored, and the folder cannot be deleted as a whole.", "Hay otro punto de montaje dentro: ignorado y la carpeta no se puede borrar entera.")
	case NoteIdentityLost:
		return T("Recusado: o que está no ponto de montagem não é o dispositivo anunciado.", "Refused: what is at the mount point is not the advertised device.", "Rechazado: lo que hay en el punto de montaje no es el dispositivo anunciado.")
	case NoteOpenFailed:
		return T("Não foi possível abrir a raiz do volume.", "Could not open the volume root.", "No se pudo abrir la raíz del volumen.")
	case "nao-montado":
		return T("Não está montado: o toolkit nunca monta; monte pelo sistema para ver.", "Not mounted: the toolkit never mounts; mount it with the system to see it.", "No está montado: el toolkit nunca monta; móntelo con el sistema para verlo.")
	}
	return textsafe.Line(code)
}
