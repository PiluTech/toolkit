package lixeiras

import (
	"context"
	"os"
	"strconv"
	"testing"
)

func TestMarkable(t *testing.T) {
	cases := map[string]struct {
		e    Entry
		want bool
	}{
		"lixeira marcada":           {Entry{Deletable: true, DefaultMarked: true, Category: CatTrash}, true},
		"resto de sistema":          {Entry{Deletable: true, Category: CatLeftover}, true},
		"lixeira ambígua sem prova": {Entry{Deletable: true, Category: CatTrash}, false}, // não vem marcada
		"nao apagavel":              {Entry{DefaultMarked: true, Category: CatTrash}, false},
		"so mostrar":                {Entry{Deletable: true, Category: CatShowOnly}, false},
		"subpasta propria vazia":    {Entry{Deletable: true, DefaultMarked: true, Sub: ".Trashes/501", OtherSubs: true}, false},
		"subpasta propria cheia":    {Entry{Deletable: true, DefaultMarked: true, Sub: ".Trashes/501", OtherSubs: true, Items: 2}, true},
		"de outra conta":            {Entry{Deletable: true, Explicit: true, Category: CatTrash}, true},
	}
	for name, c := range cases {
		if got := Markable(c.e); got != c.want {
			t.Errorf("%s: Markable = %v, quer %v", name, got, c.want)
		}
	}
}

// PrepareBy só restringe: a tela escolhe uma a uma, mas nunca leva o que não é marcável (nem o que o portão recusa).
func TestPrepareByRestringeSemAfrouxar(t *testing.T) {
	f := newVolFixture(t)
	own := strconv.Itoa(os.Getuid())
	f.put(t, ".Trashes/"+own+"/a", "a")
	f.put(t, ".Trash-1000/files/b", "bb")
	f.put(t, ".DS_Store", "ds")
	f.put(t, "RECYCLER/Fotos/x", "x") // nome ambíguo sem prova: nunca marcável
	f.put(t, "System Volume Information/x", "n")
	all := func(Entry) bool { return true }
	other := map[string]bool{EntryKey(Entry{Raw: ".Trash-1000"}): true}
	p, err := PrepareBy(context.Background(), "darwin", f.deps, f.v, Limits{}, all, other)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := map[string]bool{}
	for _, e := range p.Items() {
		got[e.Raw] = true
	}
	if len(got) != 3 || !got[".Trashes"] || !got[".Trash-1000"] || !got[".DS_Store"] {
		t.Fatalf("querer tudo leva só o marcável: %v", got)
	}
	only := func(e Entry) bool { return e.Raw == ".Trash-1000" }
	p2, err := PrepareBy(context.Background(), "darwin", f.deps, f.v, Limits{}, only, other)
	if err != nil {
		t.Fatal(err)
	}
	defer p2.Close()
	if it := p2.Items(); len(it) != 1 || it[0].Raw != ".Trash-1000" {
		t.Fatalf("plano = %+v", it)
	}
	res := p2.Execute(context.Background())
	if !res.OK() || exists(f.path(".Trash-1000")) || !exists(f.path(".Trashes")) || !exists(f.path("RECYCLER")) || !exists(f.path("System Volume Information")) {
		t.Errorf("res=%+v", res)
	}
	// a leitura nova (Rescan) respeita a mesma escolha
	f.put(t, ".Trash-1000/files/novo", "n")
	p3, _ := PrepareBy(context.Background(), "darwin", f.deps, f.v, Limits{}, only, other)
	defer p3.Close()
	if _, err := p3.Rescan(context.Background()); err != nil || len(p3.Items()) != 1 {
		t.Errorf("Rescan: %v %+v", err, p3.Items())
	}
}
