package lixeiras

import (
	"strings"
	"testing"

	"github.com/PiluTech/toolkit/internal/diagfmt"
)

// Em Windows e Linux o APAGAR ainda não foi provado em disco de verdade (só no macOS): o aviso vem antes da confirmação, nos três idiomas.
func TestUntestedNoteSoForaDoMac(t *testing.T) {
	if got := UntestedNote("darwin", diagfmt.PT); got != "" {
		t.Errorf("no macOS não há aviso: %q", got)
	}
	want := map[diagfmt.Lang]string{
		diagfmt.PT: "ainda não testado neste sistema em disco de verdade",
		diagfmt.EN: "not yet tested on this system on a real disk",
		diagfmt.ES: "aún no probado en este sistema en un disco real",
	}
	for _, goos := range []string{"linux", "windows"} {
		for l, w := range want {
			if got := UntestedNote(goos, l); !strings.Contains(got, w) {
				t.Errorf("%s/%v: %q não traz %q", goos, l, got, w)
			}
		}
	}
}
