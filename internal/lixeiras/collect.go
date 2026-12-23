package lixeiras

import (
	"context"
	"errors"
	"sort"
	"time"
)

// Códigos de nota (texto em report.go).
const (
	NoteNTFSMac       = "ntfs-mac-somente-leitura"
	NoteReadOnly      = "somente-leitura"
	NoteNoPermMac     = "sem-permissao-mac"
	NoteNoPerm        = "sem-permissao"          // EACCES: dono ou modo da pasta
	NoteNoPermOp      = "sem-permissao-operacao" // EPERM fora do macOS: atributo imutável, ACL ou proteção do sistema
	NoteTrashesNoRead = "trashes-sem-leitura"    // pasta sem bit de leitura (.Trashes do Finder, 1333)
	NoteTrashesOwn    = "trashes-proprio"        // .Trashes (1333): só a subpasta do próprio usuário é lida e apagada
	NoteOwners        = "contas"                 // há lixeiras separadas por conta
	NoteTruncated     = "truncado"
	NoteNone          = "nada"
	NoteOpenFailed    = "nao-abriu"
	NoteIdentityLost  = "identidade"
	NoteHasOtherDev   = "outro-ponto"
	NoteHasNotFollows = "links"
	NoteIncomplete    = "lista-incompleta"
	NoteTimeout       = "tempo-esgotado"
)

// Collect lista os volumes e, dos candidatos, lê a raiz. SÓ LEITURA: nada é montado, apagado, ejetado nem elevado.
// onlyMount, quando não vazio, restringe a leitura ao volume montado nesse caminho (nunca lê um caminho que não seja um
// volume candidato da listagem).
func Collect(ctx context.Context, goos string, d Deps, onlyMount string, lim Limits) *Report {
	r := &Report{OS: goos, Generated: d.now()}
	vols, skipped := ListVolumes(ctx, goos, d)
	// `diskutil list external` já respondeu, válido, sem NENHUM disco com o disco ligado: antes de afirmar isso, UMA nova
	// consulta. A releitura de identidade (reconfirm) tem a dela e não passa por aqui.
	if goos == "darwin" && len(vols) == 0 && len(skipped) == 0 {
		select {
		case <-ctx.Done():
			skipped = []string{"tempo esgotado ou cancelado"}
		case <-time.After(gonePause):
			vols, skipped = ListVolumes(ctx, goos, d)
		}
	}
	r.Skipped = skipped
	for _, v := range vols {
		if onlyMount != "" && v.Mount != onlyMount {
			continue
		}
		vr := VolumeReport{Volume: v, Entries: []Entry{}}
		if v.Eligible {
			scanVolume(ctx, goos, d, &vr, lim)
		} else if !v.Mounted {
			vr.Notes = append(vr.Notes, Note{Code: "nao-montado"})
		}
		r.Volumes = append(r.Volumes, vr)
	}
	sort.SliceStable(r.Volumes, func(i, j int) bool { return r.Volumes[i].Volume.Mount < r.Volumes[j].Volume.Mount })
	return r
}

// scanVolume lê UM volume candidato com tempo máximo. A leitura (abrir, conferir identidade, listar a raiz) roda num
// goroutine: uma chamada de sistema presa num volume travado não obedece ao contexto, então o prazo é esperado aqui e o
// goroutine é abandonado (ele fecha a raiz quando o sistema devolver). Estourou o prazo = lista incompleta, nada apagável.
func scanVolume(ctx context.Context, goos string, d Deps, vr *VolumeReport, lim Limits) {
	ctx, cancel := context.WithTimeout(ctx, lim.volumeTimeout())
	defer cancel()
	work := VolumeReport{Volume: vr.Volume, Entries: []Entry{}} // cópia própria: o goroutine abandonado não toca em vr
	done := make(chan VolumeReport, 1)
	go func() {
		w := work
		readVolume(ctx, goos, d, &w, lim)
		done <- w
	}()
	select {
	case w := <-done:
		*vr = w
	case <-ctx.Done():
		vr.Incomplete = true
		vr.Err = errText(ctx.Err())
		vr.Notes = append(vr.Notes, Note{Code: NoteTimeout})
	}
}

func readVolume(ctx context.Context, goos string, d Deps, vr *VolumeReport, lim Limits) {
	v := &vr.Volume
	root, err := OpenVolume(ctx, goos, d, *v)
	if err != nil {
		code, refusal := NoteOpenFailed, RefOpen
		if errors.Is(err, ErrIdentity) {
			code, refusal = NoteIdentityLost, RefIdentity
		} else if errors.Is(err, ErrMountLink) {
			refusal = RefLink
		}
		v.refuse(refusal, "")
		v.queryFailed = errors.Is(err, ErrQuery)
		vr.Err = errText(err)
		vr.Notes = append(vr.Notes, Note{Code: code})
		return
	}
	defer func() { _ = root.Close() }()

	ntfsMac := goos == "darwin" && (v.FS == "ntfs" || v.FS == "ntfs3")
	ro := v.ReadOnly || ntfsMac
	switch {
	case ntfsMac:
		vr.Notes = append(vr.Notes, Note{Code: NoteNTFSMac})
	case v.ReadOnly:
		vr.Notes = append(vr.Notes, Note{Code: NoteReadOnly})
	}
	scan := ScanRoot
	if d.scanRoot != nil {
		scan = d.scanRoot
	}
	uid, uidKnown := d.uid()
	rs, err := scan(ctx, NewRootTreeAt(root, v.Mount), Options{Fold: v.CaseFold, ReadOnly: ro, Limits: lim, GOOS: goos, UID: uid, UIDKnown: uidKnown, SID: d.sid()})
	vr.Entries = append(vr.Entries, rs.Entries...)
	if err != nil { // contexto cancelado ou prazo: o que veio é parcial
		rs.Incomplete = true
		rs.Err = errText(err)
		for i := range vr.Entries {
			e := &vr.Entries[i]
			e.Deletable, e.DefaultMarked, e.Explicit, e.Why = false, false, false, WhyIncomplete
		}
	}
	if rs.Incomplete {
		vr.Incomplete = true
		vr.Err = rs.Err
		vr.Notes = append(vr.Notes, Note{Code: NoteIncomplete})
	}
	if len(vr.Entries) == 0 && !vr.Incomplete {
		vr.Notes = append(vr.Notes, Note{Code: NoteNone})
	}
	var trunc, links, other, own bool
	for _, e := range vr.Entries {
		own = own || e.OtherSubs
		trunc = trunc || e.Truncated
		links = links || e.NotFollowed > 0
		other = other || e.OtherDevice > 0
	}
	vr.Notes = append(vr.Notes, permNotes(goos, vr.Entries)...)
	accounts := false
	for _, e := range vr.Entries {
		accounts = accounts || (e.Category == CatTrash && (e.Owner != "" || e.Explicit))
	}
	if accounts {
		vr.Notes = append(vr.Notes, Note{Code: NoteOwners})
	}
	if own {
		vr.Notes = append(vr.Notes, Note{Code: NoteTrashesOwn})
	}
	if trunc {
		vr.Notes = append(vr.Notes, Note{Code: NoteTruncated})
	}
	if links {
		vr.Notes = append(vr.Notes, Note{Code: NoteHasNotFollows})
	}
	if other {
		vr.Notes = append(vr.Notes, Note{Code: NoteHasOtherDev})
	}
}

// permNotes dá uma nota VERDADEIRA para cada tipo de negação de permissão que apareceu: EPERM (privacidade do macOS, ou
// proteção do sistema fora dele), EACCES (dono/modo da pasta) e a pasta sem bit de leitura (o .Trashes do Finder).
func permNotes(goos string, es []Entry) []Note {
	var priv, mode, noRead bool
	for _, e := range es {
		if e.State != StateNoPerm {
			continue
		}
		switch {
		case e.NoRead && e.PermKind == PermMode:
			noRead = true
		case e.PermKind == PermPrivacy:
			priv = true
		default:
			mode = true
		}
	}
	var out []Note
	if priv {
		code := NoteNoPermOp
		if goos == "darwin" {
			code = NoteNoPermMac
		}
		out = append(out, Note{Code: code})
	}
	if mode {
		out = append(out, Note{Code: NoteNoPerm})
	}
	if noRead {
		out = append(out, Note{Code: NoteTrashesNoRead})
	}
	return out
}
