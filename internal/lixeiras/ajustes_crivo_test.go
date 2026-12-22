package lixeiras

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/PiluTech/toolkit/internal/diagfmt"
)

// Rótulo só de espaços (ou de espaços Unicode) não identifica o volume: vale o ponto de montagem.
func TestConfirmTokenRotuloEmBrancoUsaOMount(t *testing.T) {
	for _, label := range []string{"   ", "\u00a0", " \u2003 ", ""} {
		v := Volume{Label: label, Mount: "/Volumes/SSD"}
		tok, ok := ConfirmToken(v, nil)
		if !ok || tok != "/Volumes/SSD" {
			t.Errorf("rótulo %q: token %q ok=%v", label, tok, ok)
		}
	}
	if tok, ok := ConfirmToken(Volume{Label: "Fotos", Mount: "/Volumes/Fotos"}, nil); !ok || tok != "Fotos" {
		t.Errorf("rótulo bom: %q %v", tok, ok)
	}
}

// O portão do volume recusa "/" e a unidade do sistema por si, sem depender de Refusal, Eligible ou do que a leitura disse.
func TestVolumeGateRecusaRaizEUnidadeDoSistema(t *testing.T) {
	base := Volume{UUID: "AAAA-BBBB", Dev: 5, Mounted: true, Eligible: true, FS: "apfs", Serial: "S"}
	for _, goos := range []string{"darwin", "linux"} {
		for _, m := range []string{"/", "//", "/.", "/../"} {
			v := base
			v.Mount = m
			if err := volumeGate(goos, v); !errors.Is(err, ErrGate) {
				t.Errorf("%s %q passou no portão: %v", goos, m, err)
			}
		}
	}
	t.Setenv("SystemDrive", "D:")
	for _, m := range []string{`D:\`, `d:\`, `D:`, `D:/`} {
		v := base
		v.Mount = m
		if err := volumeGate("windows", v); !errors.Is(err, ErrGate) {
			t.Errorf("windows %q passou no portão: %v", m, err)
		}
	}
	v := base
	v.Mount = `E:\`
	if err := volumeGate("windows", v); err != nil {
		t.Errorf("E:\\ devia passar: %v", err)
	}
	t.Setenv("SystemDrive", "")
	v.Mount = `C:\` // sem a variável, o padrão do Windows é C:
	if err := volumeGate("windows", v); !errors.Is(err, ErrGate) {
		t.Errorf("C:\\ sem SystemDrive passou: %v", err)
	}
}

func TestPlanoDizQueNaoHaComoDesfazerNosTresIdiomas(t *testing.T) {
	v := Volume{Label: "SSD", Mount: "/Volumes/SSD", FS: "exfat"}
	items := []Entry{{Name: ".Trashes", Pattern: ".Trashes", Category: CatTrash, Origin: OriginMac, Items: 3, Bytes: 10}}
	for lang, want := range map[diagfmt.Lang]string{diagfmt.PT: "Não há como desfazer.", diagfmt.EN: "There is no undo.", diagfmt.ES: "No hay forma de deshacer."} {
		if got := PlanText(v, items, lang); !strings.Contains(got, want) {
			t.Errorf("%v: plano sem %q:\n%s", lang, want, got)
		}
		if !strings.Contains(UndoWarning(lang), want) {
			t.Errorf("%v: UndoWarning sem %q", lang, want)
		}
	}
}

// .Trashes legível (exFAT/FAT) é apagado por inteiro e inclui as pastas de outros usuários do Mac: o plano diz isso.
func TestPlanoTrashesLegivelAvisaDeOutrosUsuarios(t *testing.T) {
	v := Volume{Label: "SSD", Mount: "/Volumes/SSD", FS: "exfat"}
	whole := []Entry{{Name: ".Trashes", Pattern: ".Trashes", Category: CatTrash, Origin: OriginMac, Items: 3, Bytes: 10}}
	own := []Entry{{Name: ".Trashes", Pattern: ".Trashes", Sub: ".Trashes/501", Category: CatTrash, Origin: OriginMac, Items: 3, Bytes: 10}}
	other := []Entry{{Name: "$RECYCLE.BIN", Pattern: "$RECYCLE.BIN", Category: CatTrash, Origin: OriginWindows, Items: 1}}
	for lang, want := range map[diagfmt.Lang]string{diagfmt.PT: "outros usuários", diagfmt.EN: "other Mac users", diagfmt.ES: "otros usuarios"} {
		if got := PlanText(v, whole, lang); !strings.Contains(got, want) {
			t.Errorf("%v: .Trashes inteiro sem aviso de outros usuários:\n%s", lang, got)
		}
		if got := PlanText(v, other, lang); strings.Contains(got, want) {
			t.Errorf("%v: aviso fora do lugar:\n%s", lang, got)
		}
		if got := PlanText(v, own, lang); strings.Contains(got, trashesWholeNote(lang)) {
			t.Errorf("%v: aviso do .Trashes inteiro numa subpasta própria:\n%s", lang, got)
		}
	}
}

// Ctrl+C é conferido a cada item: cancelado no 3º Remove, não sai mais do que um item de folga (antes eram até 64).
func TestApagarCtrlCConferidoACadaItem(t *testing.T) {
	f := newVolFixture(t)
	for i := 0; i < 200; i++ {
		f.put(t, "$RECYCLE.BIN/S-1/f"+strconv.Itoa(i), "x")
	}
	p := f.prepare(t)
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	f.deps.remove = func(r *os.Root, name string) error {
		if n++; n == 3 {
			cancel()
		}
		return r.Remove(name)
	}
	p.deps = f.deps
	res := p.Execute(ctx)
	if !res.Interrupted || res.Items[0].RemovedItems > 3 {
		t.Fatalf("saíram %d itens depois do cancelamento: %+v", res.Items[0].RemovedItems, res.Items[0])
	}
}

// O motivo da interrupção sai no relatório: tecla (Ctrl+C) ou sinal do sistema.
func TestResultTextMotivoDaInterrupcao(t *testing.T) {
	for _, c := range []struct {
		by         bool
		lang       diagfmt.Lang
		want, nope string
	}{
		{false, diagfmt.PT, "interrompido (Ctrl+C)", "pelo sistema"},
		{true, diagfmt.PT, "interrompido pelo sistema", "Ctrl+C"},
		{true, diagfmt.EN, "interrupted by the system", "Ctrl+C"},
		{true, diagfmt.ES, "interrumpido por el sistema", "Ctrl+C"},
	} {
		txt := ResultText(&Result{Interrupted: true, BySystem: c.by}, c.lang)
		if !strings.Contains(txt, c.want) || strings.Contains(txt, c.nope) {
			t.Errorf("by=%v %v: quer %q sem %q:\n%s", c.by, c.lang, c.want, c.nope, txt)
		}
	}
}
