package lixeiras

import (
	"context"
	"errors"
	"sort"
)

// Códigos de nota (texto em report.go).
const (
	NoteNTFSMac       = "ntfs-mac-somente-leitura"
	NoteReadOnly      = "somente-leitura"
	NoteNoPermMac     = "sem-permissao-mac"
	NoteNoPerm        = "sem-permissao"
	NoteTruncated     = "truncado"
	NoteNone          = "nada"
	NoteOpenFailed    = "nao-abriu"
	NoteIdentityLost  = "identidade"
	NoteHasOtherDev   = "outro-ponto"
	NoteHasNotFollows = "links"
)

// Collect lista os volumes e, dos candidatos, lê a raiz. SÓ LEITURA: nada é montado, apagado, ejetado nem elevado.
// onlyMount, quando não vazio, restringe a leitura ao volume montado nesse caminho (nunca lê um caminho que não seja um
// volume candidato da listagem).
func Collect(ctx context.Context, goos string, d Deps, onlyMount string, lim Limits) *Report {
	r := &Report{OS: goos, Generated: d.now()}
	vols, skipped := ListVolumes(ctx, goos, d)
	r.Skipped = skipped
	for _, v := range vols {
		if onlyMount != "" && v.Mount != onlyMount {
			continue
		}
		vr := VolumeReport{Volume: v, Entries: []Entry{}}
		if v.Eligible {
			scanVolume(ctx, goos, &vr, lim)
		} else if !v.Mounted {
			vr.Notes = append(vr.Notes, Note{Code: "nao-montado"})
		}
		r.Volumes = append(r.Volumes, vr)
	}
	sort.SliceStable(r.Volumes, func(i, j int) bool { return r.Volumes[i].Volume.Mount < r.Volumes[j].Volume.Mount })
	return r
}

func scanVolume(ctx context.Context, goos string, vr *VolumeReport, lim Limits) {
	v := &vr.Volume
	root, err := OpenVolume(*v)
	if err != nil {
		code, refusal := NoteOpenFailed, RefOpen
		if errors.Is(err, ErrIdentity) {
			code, refusal = NoteIdentityLost, RefIdentity
		} else if errors.Is(err, ErrMountLink) {
			refusal = RefLink
		}
		v.refuse(refusal, "")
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
	es, err := ScanRoot(ctx, NewRootTree(root), Options{Fold: v.CaseFold, ReadOnly: ro, Limits: lim})
	if err != nil {
		vr.Err = errText(err)
	}
	vr.Entries = append(vr.Entries, es...)
	if len(vr.Entries) == 0 && err == nil {
		vr.Notes = append(vr.Notes, Note{Code: NoteNone})
	}
	var noPerm, trunc, links, other bool
	for _, e := range vr.Entries {
		noPerm = noPerm || e.State == StateNoPerm
		trunc = trunc || e.Truncated
		links = links || e.NotFollowed > 0
		other = other || e.OtherDevice > 0
	}
	if noPerm {
		code := NoteNoPerm
		if goos == "darwin" {
			code = NoteNoPermMac
		}
		vr.Notes = append(vr.Notes, Note{Code: code})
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
