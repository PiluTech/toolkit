package lixeiras

import (
	"context"
	"os"
	"testing"
)

// Há relato de exFAT/FAT em que o Windows grava $I/$R direto em $RECYCLE.BIN, sem pasta de SID. O dono não é provável, então
// ela nunca vem marcada, mas com a prova no conteúdo dá para escolher.
func TestLixeiraSemPastaDeContaSaiSoPorEscolha(t *testing.T) {
	for _, goos := range []string{"windows", "darwin"} {
		m := mapFS("$RECYCLE.BIN/$IAB12CD.txt", "$RECYCLE.BIN/$RAB12CD.txt", "$RECYCLE.BIN/$RZZ99ZZ/dentro", "$RECYCLE.BIN/desktop.ini")
		e := byName(scan(t, m, Options{GOOS: goos, SID: "S-1-5-21-1", Fold: true}), "$RECYCLE.BIN")
		if e == nil || !e.Deletable || e.DefaultMarked || !e.Explicit || e.Owner != "" || !Markable(*e) {
			t.Errorf("%s: %+v", goos, e)
		}
	}
	for name, extra := range map[string]string{"arquivo solto qualquer": "$RECYCLE.BIN/foto.jpg", "pasta qualquer": "$RECYCLE.BIN/minhas/a"} {
		m := mapFS("$RECYCLE.BIN/$IAB12CD.txt", extra)
		if e := byName(scan(t, m, Options{GOOS: "windows", SID: "S-1-5-21-1", Fold: true}), "$RECYCLE.BIN"); e == nil || e.Deletable {
			t.Errorf("%s: sem prova de que é tudo da lixeira: %+v", name, e)
		}
	}
	m := mapFS("$RECYCLE.BIN/desktop.ini")
	if e := byName(scan(t, m, Options{GOOS: "windows", SID: "S-1-5-21-1", Fold: true}), "$RECYCLE.BIN"); e == nil || e.Deletable {
		t.Errorf("só desktop.ini não prova nada: %+v", e)
	}
}

func TestApagarLixeiraSemPastaDeConta(t *testing.T) {
	f := newVolFixture(t)
	check := f.sentinels(t)
	f.put(t, "$RECYCLE.BIN/$IAB12CD.txt", "i")
	f.put(t, "$RECYCLE.BIN/$RAB12CD.txt", "rr")

	p := f.prepareChosen(t, nil)
	p.Execute(context.Background())
	if !exists(f.path("$RECYCLE.BIN/$RAB12CD.txt")) || f.spy.calls.Load() != 0 {
		t.Fatal("saiu sem escolha")
	}

	chosen := f.allChosen()
	// surge uma pasta de conta depois do plano: nada sai
	p = f.prepareChosen(t, chosen)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-9/a", "a")
	if res := p.Execute(context.Background()); res.OK() || f.spy.calls.Load() != 0 {
		t.Fatalf("com pasta de conta nova: %+v", res)
	}
	if err := os.RemoveAll(f.path("$RECYCLE.BIN/S-1-5-21-9")); err != nil {
		t.Fatal(err)
	}

	p = f.prepareChosen(t, chosen)
	res := p.Execute(context.Background())
	check()
	if !res.OK() || exists(f.path("$RECYCLE.BIN")) {
		t.Fatalf("escolhida: %+v", res)
	}
}

func TestPastaQueSurgeNaLixeiraSemContaDepoisDaProvaFica(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/$IAB12CD.txt", "i")
	chosen := f.allChosen()
	f.deps.afterProof = func() { f.put(t, "$RECYCLE.BIN/S-1-5-21-9/a", "a") }
	p := f.prepareChosen(t, chosen)
	p.Execute(context.Background())
	if !exists(f.path("$RECYCLE.BIN/S-1-5-21-9/a")) || exists(f.path("$RECYCLE.BIN/$IAB12CD.txt")) {
		t.Fatal("o que surgiu depois da prova tinha de ficar, e só o provado sair")
	}
}
