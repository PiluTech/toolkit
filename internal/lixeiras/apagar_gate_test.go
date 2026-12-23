package lixeiras

import (
	"context"
	"errors"
	"os"
	"testing"
)

// Cada volume que nunca pode ser apagado é testado até a chamada de apagar: Prepare recusa, e um Prepared montado à mão (que
// pula o Prepare) também chega a ZERO chamadas de Remove, porque Execute refaz o portão.
func TestVolumeRecusadoChegaAZeroRemocoes(t *testing.T) {
	base := func() Volume {
		return Volume{Mount: "/x", UUID: "AAAA-BBBB", Dev: 5, Mounted: true, Eligible: true, FS: "exfat", Serial: "S"}
	}
	cases := map[string]func(v *Volume){
		"sistema":         func(v *Volume) { v.Refusal, v.Eligible = RefSystem, false },
		"mesmo-disco":     func(v *Volume) { v.Refusal, v.Eligible = RefSameDisk, false },
		"interno":         func(v *Volume) { v.Refusal, v.Eligible = RefInternal, false },
		"rede":            func(v *Volume) { v.Refusal, v.Eligible = RefNetwork, false },
		"imagem":          func(v *Volume) { v.Refusal, v.Eligible = RefImage, false },
		"EFI":             func(v *Volume) { v.Refusal, v.Eligible = RefPartition, false },
		"nao-montado":     func(v *Volume) { v.Mounted = false },
		"sem-UUID":        func(v *Volume) { v.UUID = "" },
		"UUID-zerado":     func(v *Volume) { v.UUID = "00000000-0000-0000-0000-000000000000" },
		"nao-elegivel":    func(v *Volume) { v.Eligible = false },
		"recusa-e-eleg.":  func(v *Volume) { v.Refusal = RefUnknown }, // contraditório: a recusa manda
		"somente-leitura": func(v *Volume) { v.ReadOnly = true },
		"ntfs-no-mac":     func(v *Volume) { v.FS = "ntfs" },
		"sem-dev":         func(v *Volume) { v.Dev = 0 },
		"sem-mount":       func(v *Volume) { v.Mount = "" },
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			v := base()
			mut(&v)
			if err := volumeGate("darwin", v); !errors.Is(err, ErrGate) {
				t.Fatalf("o volume passou no portão: %v", err)
			}
			if _, err := Prepare(context.Background(), "darwin", Deps{}, v, Limits{}, nil, nil); !errors.Is(err, ErrGate) {
				t.Errorf("Prepare: %v", err)
			}
			sp := &spy{}
			dir := t.TempDir()
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = root.Close() }()
			_ = os.WriteFile(dir+"/.DS_Store", []byte("x"), 0o644)
			fi, _ := root.Lstat(".DS_Store")
			p := &Prepared{Volume: v, goos: "darwin", root: root, deps: Deps{remove: sp.remove, free: func(*os.Root) (uint64, error) { return 1, nil }},
				items: []Entry{{Raw: ".DS_Store", Name: ".DS_Store", Pattern: ".DS_Store", Category: CatLeftover, Origin: OriginMac, Kind: "arquivo", State: StateOK, Deletable: true, Items: 1, ident: fi}}}
			res := p.Execute(context.Background())
			if n := sp.calls.Load(); n != 0 || res.OK() || res.Items[0].Reason != LeftGate {
				t.Errorf("Remove chamado %d vez(es); res=%+v", n, res.Items)
			}
			if _, err := os.Stat(dir + "/.DS_Store"); err != nil {
				t.Error("o arquivo sumiu")
			}
		})
	}
}

func TestVolumeWindowsExigeSerial(t *testing.T) {
	v := Volume{Mount: `E:\`, UUID: "{GUID}", Mounted: true, Eligible: true}
	if volumeGate("windows", v) == nil {
		t.Error("sem serial passou")
	}
	v.Serial = "ABCD"
	if err := volumeGate("windows", v); err != nil {
		t.Errorf("windows ok: %v", err)
	}
}

// Entradas que nunca chegam ao Remove, mesmo com Deletable=true forjado: nome fora da lista, só mostrar, ambíguo sem prova,
// lida pela metade, sem identidade, tipo errado.
func TestEntradaRecusadaChegaAZeroRemocoes(t *testing.T) {
	v := Volume{CaseFold: true}
	ok := Entry{Raw: "$RECYCLE.BIN", Pattern: "$RECYCLE.BIN", Category: CatTrash, Kind: "pasta", State: StateOK, Deletable: true, ident: fakeInfo{}}
	if err := entryGate(v, ok); err != nil {
		t.Fatalf("a entrada boa foi recusada: %v", err)
	}
	cases := map[string]func(e *Entry){
		"fora da lista":       func(e *Entry) { e.Raw, e.Pattern = "Fotos", "Fotos" },
		"padrão trocado":      func(e *Entry) { e.Pattern = ".Trashes" },
		"so mostrar":          func(e *Entry) { e.Raw, e.Pattern = "System Volume Information", "System Volume Information" },
		"lost+found":          func(e *Entry) { e.Raw, e.Pattern = "lost+found", "lost+found" },
		"ambígua sem prova":   func(e *Entry) { e.Raw, e.Pattern, e.Evidence = "RECYCLER", "RECYCLER", false },
		"nao deletavel":       func(e *Entry) { e.Deletable = false },
		"nao lida":            func(e *Entry) { e.State = StateNoPerm },
		"ilegivel dentro":     func(e *Entry) { e.Unreadable = 1 },
		"truncada":            func(e *Entry) { e.Truncated = true },
		"outro ponto":         func(e *Entry) { e.OtherDevice = 1 },
		"sem identidade":      func(e *Entry) { e.ident = nil },
		"arquivo no lugar":    func(e *Entry) { e.Kind = "arquivo" },
		"sub fora do trashes": func(e *Entry) { e.Sub = "$RECYCLE.BIN/501" },
	}
	for name, mut := range cases {
		e := ok
		mut(&e)
		if err := entryGate(v, e); !errors.Is(err, ErrGate) {
			t.Errorf("%s: passou no portão", name)
		}
	}
}

// Lista incompleta ou truncada: Prepare recusa (nada é apagável).
func TestPrepareRecusaListaIncompleta(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/a", "a")
	f.deps.scanRoot = func(context.Context, Tree, Options) (RootScan, error) {
		return RootScan{Incomplete: true, Err: "limite"}, nil
	}
	if _, err := Prepare(context.Background(), "darwin", f.deps, f.v, Limits{}, nil, nil); !errors.Is(err, ErrGate) {
		t.Fatalf("err = %v", err)
	}
	if f.spy.calls.Load() != 0 {
		t.Error("removeu")
	}
}

func TestPrepareRecusaVolumeTrocadoNoMesmoPonto(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/a", "a")
	v := f.v
	v.Dev++ // outro dispositivo no mesmo ponto
	if _, err := Prepare(context.Background(), "darwin", f.deps, v, Limits{}, nil, nil); !errors.Is(err, ErrIdentity) {
		t.Fatalf("err = %v", err)
	}
	if exists(f.path("$RECYCLE.BIN/a")) == false {
		t.Error("apagou")
	}
}

// Truncado (MaxItems): a leitura marca não apagável, o plano fica vazio.
func TestTruncadoNaoEntraNoPlano(t *testing.T) {
	f := newVolFixture(t)
	for i := 0; i < 5; i++ {
		f.put(t, "$RECYCLE.BIN/n"+string(rune('a'+i)), "x")
	}
	p, err := Prepare(context.Background(), "darwin", f.deps, f.v, Limits{MaxItems: 3}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if len(p.Items()) != 0 {
		t.Errorf("truncado entrou no plano: %+v", p.Items())
	}
}

type fakeInfo struct{ os.FileInfo }
