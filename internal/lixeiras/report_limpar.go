package lixeiras

import (
	"fmt"
	"strings"

	"github.com/PiluTech/toolkit/internal/diagfmt"
	"github.com/PiluTech/toolkit/internal/textsafe"
)

// ConfirmToken é o texto que a pessoa digita para confirmar o apagar de um volume: o nome do volume COMO EXIBIDO. Rótulo vazio,
// com caractere não imprimível ou repetido em outro candidato ("NO NAME" é comum) não identifica o volume: então vale o ponto
// de montagem. ok=false: nem o ponto de montagem é imprimível, e o apagar por confirmação digitada não pode ser feito.
func ConfirmToken(v Volume, others []Volume) (token string, ok bool) {
	label := v.Label
	if strings.TrimSpace(label) != "" && textsafe.Printable(label) == label && !strings.ContainsAny(label, "\t\r\n") {
		dup := false
		for _, o := range others {
			if o.Mount != v.Mount && o.Label == label {
				dup = true
			}
		}
		if !dup {
			return label, true
		}
	}
	if v.Mount != "" && textsafe.Printable(v.Mount) == v.Mount {
		return v.Mount, true
	}
	return "", false
}

// UndoWarning é a frase que a confirmação e o resumo repetem: apagar é definitivo.
func UndoWarning(l diagfmt.Lang) string {
	return diagfmt.T(l, "Não há como desfazer.", "There is no undo.", "No hay forma de deshacer.")
}

// PlanText mostra o que SERÁ apagado num volume: pasta, sistema de origem, itens e tamanho.
func PlanText(v Volume, items []Entry, l diagfmt.Lang) string {
	T := func(pt, en, es string) string { return diagfmt.T(l, pt, en, es) }
	var b strings.Builder
	fmt.Fprintf(&b, "\n%s: %s\n", T("Volume", "Volume", "Volumen"), volumeName(v))
	var parts []string
	for _, p := range []string{strings.ToUpper(textsafe.Line(v.FS)), textsafe.Line(v.Bus), textsafe.Line(v.Disk)} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) > 0 {
		fmt.Fprintf(&b, "  %s\n", strings.Join(parts, " · "))
	}
	fmt.Fprintf(&b, "  %s\n", T("Será apagado de vez (não vai para outra lixeira):", "Will be deleted for good (it does not go to another trash):", "Se borrará definitivamente (no va a otra papelera):"))
	var n int
	var bytes int64
	other := false
	for _, e := range items {
		name := ItemName(e)
		extra := ""
		if e.OtherSubs {
			extra = " · " + T("só o conteúdo", "contents only", "solo el contenido")
			other = true
		}
		if e.Explicit {
			extra += " · " + T("outra conta ou computador", "other account or computer", "otra cuenta u ordenador")
		}
		size := ""
		if e.Items > 0 {
			size = fmt.Sprintf(" · %d %s · %s", e.Items, T("itens", "items", "elementos"), diagfmt.Bytes(uint64(max64(e.Bytes, 0)), false, l))
		}
		links := ""
		if e.NotFollowed > 0 {
			links = " · " + fmt.Sprintf(T("%d link(s)/itens especiais: só o próprio link sai", "%d link(s)/special item(s): only the link itself goes", "%d enlace(s)/elementos especiales: solo sale el propio enlace"), e.NotFollowed)
		}
		fmt.Fprintf(&b, "   - %s  [%s · %s]%s%s%s\n", name, categoryText(e.Category, l), originText(e.Origin), extra, size, links)
		n += e.Items
		bytes += e.Bytes
	}
	fmt.Fprintf(&b, "  %s: %d %s · %s\n", T("Total", "Total", "Total"), n, T("itens", "items", "elementos"), diagfmt.Bytes(uint64(max64(bytes, 0)), false, l))
	if other {
		fmt.Fprintf(&b, "  » %s\n", noteText(NoteTrashesOwn, l))
	}
	if s := OthersText(items, l); s != "" {
		fmt.Fprintf(&b, "  ! %s\n", s)
	}
	fmt.Fprintf(&b, "  ! %s\n", UndoWarning(l))
	return b.String()
}

// ResultText é o relatório do apagar de um volume: o que saiu, o que ficou e por quê, e o espaço livre MEDIDO.
func ResultText(r *Result, l diagfmt.Lang) string {
	T := func(pt, en, es string) string { return diagfmt.T(l, pt, en, es) }
	var b strings.Builder
	fmt.Fprintf(&b, "\n%s: %s\n", T("Volume", "Volume", "Volumen"), volumeName(r.Volume))
	for _, it := range r.Items {
		name := it.Name
		if it.Sub != "" {
			name = it.Sub
		}
		fmt.Fprintf(&b, "  %s %s: %s", statusMark(it.Status), name, statusText(it, l))
		fmt.Fprintf(&b, " (%d %s, %s)\n", it.RemovedItems, T("itens saíram", "items removed", "elementos borrados"), diagfmt.Bytes(uint64(max64(it.RemovedBytes, 0)), false, l))
		for _, lf := range it.Left {
			fmt.Fprintf(&b, "      %s: %s %s\n", T("ficou", "left", "quedó"), textsafe.Line(lf.Path), leftText(lf, l))
		}
		if it.LeftMore > 0 {
			fmt.Fprintf(&b, "      … %d %s\n", it.LeftMore, T("outros também ficaram", "more were also left", "más también quedaron"))
		}
	}
	if r.Aborted != "" {
		head := T("a identidade do volume falhou no meio; o resto não foi tocado", "the volume identity failed midway; the rest was not touched", "la identidad del volumen falló a mitad; el resto no se tocó")
		if r.Untouched {
			head = T("não deu para confirmar o volume; nada foi apagado", "could not confirm the volume; nothing was deleted", "no se pudo confirmar el volumen; no se borró nada")
		}
		if r.Gone {
			head = T("o disco saiu; nada foi apagado", "the disk is gone; nothing was deleted", "el disco salió; no se borró nada")
		}
		if r.QueryFailed {
			head = T("não consegui conferir o disco; o resto não foi tocado", "could not check the disk; the rest was not touched", "no pude comprobar el disco; el resto no se tocó")
			if r.Untouched {
				head = T("não consegui conferir o disco; nada foi apagado", "could not check the disk; nothing was deleted", "no pude comprobar el disco; no se borró nada")
			}
		}
		fmt.Fprintf(&b, "  ! %s: %s\n", head, textsafe.Line(r.Aborted))
	}
	switch {
	case r.Interrupted && r.Complete():
		fmt.Fprintf(&b, "  ! %s\n", T("a interrupção chegou quando o apagar já tinha terminado: nada ficou", "the interruption came after the deletion had finished: nothing was left", "la interrupción llegó cuando el borrado ya había terminado: no quedó nada"))
	case r.Interrupted && r.Untouched:
		fmt.Fprintf(&b, "  ! %s\n", T("interrompido antes de apagar: nada foi apagado", "interrupted before deleting: nothing was deleted", "interrumpido antes de borrar: no se borró nada"))
	case r.Interrupted && r.BySystem:
		fmt.Fprintf(&b, "  ! %s\n", T("interrompido pelo sistema: o que consta acima é o parcial", "interrupted by the system: what is listed above is the partial result", "interrumpido por el sistema: lo anterior es el resultado parcial"))
	case r.Interrupted:
		fmt.Fprintf(&b, "  ! %s\n", T("interrompido (Ctrl+C): o que consta acima é o parcial", "interrupted (Ctrl+C): what is listed above is the partial result", "interrumpido (Ctrl+C): lo anterior es el resultado parcial"))
	}
	fmt.Fprintf(&b, "  %s: %d %s · %s (%s)\n", T("Saíram", "Removed", "Borrados"), r.RemovedItems, T("itens", "items", "elementos"),
		diagfmt.Bytes(uint64(max64(r.RemovedBytes, 0)), false, l), T("soma dos tamanhos dos arquivos", "sum of the file sizes", "suma de los tamaños de los archivos"))
	if r.Measured {
		fmt.Fprintf(&b, "  %s: %s → %s (%s)\n", T("Espaço livre no volume", "Free space on the volume", "Espacio libre en el volumen"),
			diagfmt.Bytes(r.FreeBefore, false, l), diagfmt.Bytes(r.FreeAfter, false, l), T("medido antes e depois; em APFS (snapshots) o livre pode subir menos ou depois", "measured before and after; on APFS (snapshots) free space may rise less or later", "medido antes y después; en APFS (instantáneas) el libre puede subir menos o después"))
	} else {
		fmt.Fprintf(&b, "  %s\n", T("Não deu para medir o espaço livre: nada se afirma sobre o espaço liberado.", "Could not measure free space: nothing is claimed about the space freed.", "No se pudo medir el espacio libre: no se afirma nada sobre el espacio liberado."))
	}
	return b.String()
}

func statusMark(s string) string {
	switch s {
	case StatusDone:
		return "[ok]"
	case StatusPartial:
		return "[!!]"
	}
	return "[--]"
}

func statusText(it ItemResult, l diagfmt.Lang) string {
	T := func(pt, en, es string) string { return diagfmt.T(l, pt, en, es) }
	switch it.Status {
	case StatusDone:
		return T("apagado por inteiro", "deleted in full", "borrado por completo")
	case StatusPartial:
		return T("apagado em parte", "partly deleted", "borrado en parte")
	case StatusInterrupted:
		return T("interrompido", "interrupted", "interrumpido")
	}
	switch it.Reason {
	case LeftGate:
		return T("recusado pelo portão de segurança", "refused by the safety gate", "rechazado por el control de seguridad") + detail(it.Detail)
	case LeftQuery:
		return T("não consegui conferir o disco: nada apagado", "could not check the disk: nothing deleted", "no pude comprobar el disco: no se borró nada") + detail(it.Detail)
	case LeftGone:
		return T("o disco saiu: nada apagado", "the disk is gone: nothing deleted", "el disco salió: no se borró nada") + detail(it.Detail)
	case LeftIdentity:
		return T("a identidade do volume não confere: nada apagado", "the volume identity does not match: nothing deleted", "la identidad del volumen no coincide: no se borró nada") + detail(it.Detail)
	case LeftChanged:
		return T("a pasta mudou desde o plano (trocada ou recriada): nada apagado", "the folder changed since the plan (swapped or recreated): nothing deleted", "la carpeta cambió desde el plan (cambiada o recreada): no se borró nada") + detail(it.Detail)
	}
	return T("nada foi apagado", "nothing was deleted", "no se borró nada") + detail(it.Detail)
}

func detail(d string) string {
	if d == "" {
		return ""
	}
	return " (" + textsafe.Line(d) + ")"
}

func leftText(lf Left, l diagfmt.Lang) string {
	T := func(pt, en, es string) string { return diagfmt.T(l, pt, en, es) }
	switch lf.Code {
	case LeftOtherDevice:
		return T("(outro ponto de montagem: não desci nem apaguei)", "(another mount point: not entered, not deleted)", "(otro punto de montaje: no entré ni borré)")
	case LeftDepth:
		return T("(fundo demais)", "(too deep)", "(demasiado profundo)")
	case LeftChanged:
		return T("(trocado durante o apagar: não segui)", "(swapped during the delete: not followed)", "(cambiado durante el borrado: no lo seguí)")
	case LeftNotEmpty:
		return T("(a pasta não esvaziou)", "(the folder did not empty)", "(la carpeta no se vació)")
	case LeftPerm:
		return T("(sem permissão: o toolkit nunca eleva nem muda permissão)", "(no permission: the toolkit never elevates or changes permissions)", "(sin permiso: el toolkit nunca eleva ni cambia permisos)") + detail(lf.Err)
	case LeftInterrupted:
		return T("(interrompido)", "(interrupted)", "(interrumpido)")
	}
	return T("(erro)", "(error)", "(error)") + detail(lf.Err)
}

// Blocked explica, em linhas de texto, por que um volume lido NÃO pode ser apagado (ou não por inteiro): recusa do volume, leitura
// incompleta, lixeira/resto bloqueado e as notas que dizem o limite (NTFS no macOS, somente leitura, permissão, tempo). blocking é
// true quando algo que o usuário pediria para apagar ficou de fora: a CLI sai com código ≠ 0 se foi pedido por --volume.
func Blocked(vr VolumeReport, l diagfmt.Lang) (lines []string, blocking bool) {
	if !vr.Volume.Eligible {
		lines = append(lines, refusalText(vr.Volume.Refusal, l))
		blocking = true
	}
	if vr.Err != "" {
		lines = append(lines, textsafe.Line(vr.Err))
		blocking = true
	}
	if vr.Incomplete {
		blocking = true
	}
	for _, e := range vr.Entries {
		if e.Category == CatShowOnly || e.Deletable {
			continue
		}
		reason := whyText(e.Why, l)
		if e.State == StateNoPerm || e.State == StateError {
			reason = diagfmt.T(l, "não foi lida por inteiro", "was not read in full", "no se leyó por completo")
		}
		lines = append(lines, fmt.Sprintf("%s: %s", ItemName(e), reason))
		// a pasta de outra conta que não se lê não é algo que se pediu para apagar
		blocking = blocking || !(e.foreign && e.Owner != "")
	}
	for _, n := range vr.Notes {
		switch n.Code {
		case NoteNTFSMac, NoteReadOnly, NoteNoPermMac, NoteNoPerm, NoteNoPermOp, NoteTrashesNoRead, NoteIncomplete, NoteTimeout, NoteIdentityLost, NoteOpenFailed:
			lines = append(lines, noteText(n.Code, l))
			if n.Code == NoteNTFSMac || n.Code == NoteReadOnly || n.Code == NoteIncomplete || n.Code == NoteTimeout || n.Code == NoteIdentityLost || n.Code == NoteOpenFailed {
				blocking = true
			}
		}
	}
	return lines, blocking
}

// OthersText diz quantos dos itens são de outra conta ou computador e de que id ("" = nenhum). Vai no plano e na confirmação.
func OthersText(items []Entry, l diagfmt.Lang) string {
	T := func(pt, en, es string) string { return diagfmt.T(l, pt, en, es) }
	n, ids, seen := 0, []string{}, map[string]bool{}
	for _, e := range items {
		if !e.Explicit {
			continue
		}
		n++
		if e.Owner != "" && !seen[e.Owner] {
			seen[e.Owner] = true
			ids = append(ids, textsafe.Line(e.Owner))
		}
	}
	if n == 0 {
		return ""
	}
	who := T("sem id", "no id", "sin id")
	if len(ids) > 0 {
		who = "id " + strings.Join(ids, ", ")
	}
	return fmt.Sprintf(T("Atenção: %d de outras contas ou computadores (%s), por escolha sua.", "Warning: %d from other accounts or computers (%s), chosen by you.", "Atención: %d de otras cuentas u ordenadores (%s), elegidos por usted."), n, who)
}
