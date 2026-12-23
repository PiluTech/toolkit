package lixeiras

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PiluTech/toolkit/internal/diagfmt"
	"github.com/PiluTech/toolkit/internal/exec"
	"github.com/PiluTech/toolkit/internal/exec/exectest"
)

// As respostas do `diskutil list external` na reconsulta.
func listPresent() exectest.Reply {
	return exectest.Exit(0, plistXML(macList(leaf("disk5s1", "/Volumes/SSD"))))
}
func listEmpty() exectest.Reply     { return exectest.Exit(0, plistXML(macList())) }
func listUnmounted() exectest.Reply { return exectest.Exit(0, plistXML(macList(leaf("disk5s1", "")))) }

// seqRunner: o sistema responde ao list na ordem dada (a última se repete).
func seqRunner(t *testing.T, info Dict, lists ...exectest.Reply) *exectest.FakeRunner {
	t.Helper()
	f := exectest.New(t)
	f.On(macInfoRoot, exectest.Exit(0, sysRoot))
	f.On(macListExt, lists...)
	f.On(macInfoPart, exectest.Exit(0, plistXML(info)))
	f.On("/usr/sbin/diskutil info -plist disk7s1", exectest.Exit(0, plistXML(macInfo(Dict{"DeviceIdentifier": "disk7s1", "DeviceNode": "/dev/disk7s1", "ParentWholeDisk": "disk7"}))))
	return f
}

func TestConfirmIdentityVolumeAusente(t *testing.T) {
	v := macIdentity(t)
	other := macInfo(Dict{"VolumeUUID": "22222222-0000-0000-0000-000000000000"})
	cases := []struct {
		name  string
		info  Dict
		lists []exectest.Reply
		want  error // nil = aceito
		gone  bool
		calls int
	}{
		{"some uma vez e volta igual", macInfo(nil), []exectest.Reply{listEmpty(), listPresent()}, nil, false, 2},
		{"sem ponto de montagem uma vez e volta", macInfo(nil), []exectest.Reply{listUnmounted(), listPresent()}, nil, false, 2},
		{"some e volta outro volume no mesmo ponto", other, []exectest.Reply{listEmpty(), listPresent()}, ErrIdentity, false, 2},
		{"some duas vezes", macInfo(nil), []exectest.Reply{listEmpty(), listEmpty(), listPresent()}, ErrIdentity, true, 2},
		{"outro volume: recusa na hora", other, []exectest.Reply{listPresent()}, ErrIdentity, false, 1},
		{"outro dispositivo no mesmo ponto: recusa na hora", macInfo(nil), []exectest.Reply{exectest.Exit(0, plistXML(macList(leaf("disk7s1", "/Volumes/SSD"))))}, ErrIdentity, false, 1},
	}
	for _, c := range cases {
		f := seqRunner(t, c.info, c.lists...)
		err := Deps{Runner: f, DeviceNodeID: devOK}.confirmIdentity(context.Background(), "darwin", v)
		if !errors.Is(err, c.want) || errors.Is(err, ErrGone) != c.gone {
			t.Errorf("%s: %v", c.name, err)
		}
		if n := count(f, macListExt); n != c.calls {
			t.Errorf("%s: %d consultas, quer %d", c.name, n, c.calls)
		}
	}
}

// Mesmo nó montado em OUTRO ponto: mudou, não é ausência.
func TestConfirmIdentityMontadoEmOutroPontoRecusaNaHora(t *testing.T) {
	v := macIdentity(t)
	f := seqRunner(t, macInfo(Dict{"MountPoint": "/Volumes/SSD 1"}), exectest.Exit(0, plistXML(macList(leaf("disk5s1", "/Volumes/SSD 1")))))
	err := Deps{Runner: f, DeviceNodeID: devOK}.confirmIdentity(context.Background(), "darwin", v)
	if !errors.Is(err, ErrIdentity) || errors.Is(err, ErrGone) || count(f, macListExt) != 1 {
		t.Errorf("%v, %d consultas", err, count(f, macListExt))
	}
}

// pauseCanceler cancela o ctx logo DEPOIS que a primeira listagem respondeu: o cancelamento cai na pausa.
type pauseCanceler struct {
	exec.Runner
	cancel context.CancelFunc
}

func (p pauseCanceler) Run(ctx context.Context, c exec.Cmd) (exec.Result, error) {
	res, err := p.Runner.Run(ctx, c)
	if c.String() == macListExt {
		time.AfterFunc(50*time.Millisecond, p.cancel)
	}
	return res, err
}

func TestConfirmIdentityCancelarNaPausa(t *testing.T) {
	v := macIdentity(t)
	f := seqRunner(t, macInfo(nil), listEmpty(), listPresent())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := Deps{Runner: pauseCanceler{f, cancel}, DeviceNodeID: devOK}.confirmIdentity(ctx, "darwin", v)
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrIdentity) {
		t.Errorf("err = %v", err)
	}
	if n := count(f, macListExt); n != 1 {
		t.Errorf("%d consultas, quer 1", n)
	}
}

// goneFixture: volume real de teste com duas lixeiras, pronto para Execute, e o sistema respondendo o list na ordem dada.
func goneFixture(t *testing.T, firstTop string, lists ...string) (*volFix, *Prepared, *exectest.FakeRunner) {
	t.Helper()
	f := newVolFixture(t)
	if firstTop == "" {
		if err := mkdir(f.path("$RECYCLE.BIN")); err != nil {
			t.Fatal(err)
		}
	} else {
		f.put(t, "$RECYCLE.BIN/S-1-5-21-1/"+firstTop, "i")
	}
	f.put(t, ".Trash-1000/files/b", "bb")
	p := f.prepare(t)
	if len(lists) > 0 {
		replies := make([]exectest.Reply, len(lists))
		for i, l := range lists {
			switch l {
			case "ok":
				replies[i] = exectest.Exit(0, plistXML(macList(leaf("disk5s1", f.dir))))
			case "vazia":
				replies[i] = listEmpty()
			case "erro":
				replies[i] = exectest.Exit(1, "")
			}
		}
		info := macInfo(Dict{"MountPoint": f.dir, "VolumeUUID": f.v.UUID})
		fr := exectest.New(t)
		fr.On(macInfoRoot, exectest.Exit(0, sysRoot))
		fr.On(macListExt, replies...)
		fr.On(macInfoPart, exectest.Exit(0, plistXML(info)))
		p.deps.Runner = fr
		return f, p, fr
	}
	return f, p, nil
}

func TestExecuteVolumeSomeUmaVezAntesDoPrimeiroApagar(t *testing.T) {
	f, p, fr := goneFixture(t, "S-1-5-21-1/$I1", "vazia", "ok")
	res := p.Execute(context.Background())
	if !res.OK() || exists(f.path("$RECYCLE.BIN")) || exists(f.path(".Trash-1000")) {
		t.Fatalf("res = %+v", res)
	}
	if n := count(fr, macListExt); n != 3 {
		t.Errorf("%d consultas, quer 3 (duas na primeira pasta, uma na segunda)", n)
	}
}

func TestExecuteVolumeSomeDuasVezes(t *testing.T) {
	f, p, fr := goneFixture(t, "S-1-5-21-1/$I1", "vazia", "vazia", "ok")
	res := p.Execute(context.Background())
	if !res.Gone || res.Aborted == "" || f.spy.calls.Load() != 0 || res.Items[0].Reason != LeftGone {
		t.Fatalf("res = %+v", res)
	}
	if n := count(fr, macListExt); n != 2 {
		t.Errorf("%d consultas, quer 2", n)
	}
}

// No meio do apagar vale a regra de antes: aborta sem nova tentativa. Com a primeira lixeira VAZIA o contador de itens fica
// em 0, mas o apagar já começou.
func TestExecuteVolumeSomeNoMeioNaoRepete(t *testing.T) {
	for name, first := range map[string]string{"com conteúdo": "S-1-5-21-1/$I1", "primeira vazia": ""} {
		f, p, fr := goneFixture(t, first, "ok", "vazia", "ok")
		res := p.Execute(context.Background())
		if res.Gone || res.Items[1].Reason != LeftIdentity || res.Aborted == "" || !exists(f.path(".Trash-1000/files/b")) || exists(f.path("$RECYCLE.BIN")) {
			t.Fatalf("%s: res = %+v", name, res)
		}
		if n := count(fr, macListExt); n != 2 {
			t.Errorf("%s: %d consultas, quer 2", name, n)
		}
	}
}

func mkdir(p string) error { return os.Mkdir(p, 0o755) }

func TestExecuteTextoDoDiscoQueSaiu(t *testing.T) {
	_, p, _ := goneFixture(t, "S-1-5-21-1/$I1", "vazia")
	res := p.Execute(context.Background())
	for lang, want := range map[diagfmt.Lang]string{diagfmt.PT: "o disco saiu; nada foi apagado", diagfmt.EN: "the disk is gone; nothing was deleted", diagfmt.ES: "el disco salió; no se borró nada"} {
		if s := ResultText(res, lang); !strings.Contains(s, want) || strings.Contains(s, "identidade do volume") {
			t.Errorf("%v: %s", lang, s)
		}
	}
}

func TestExecuteCancelarNaPausaEInterrompidoAntesDeApagar(t *testing.T) {
	f, p, fr := goneFixture(t, "S-1-5-21-1/$I1", "vazia", "ok")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.deps.Runner = pauseCanceler{fr, cancel}
	res := p.Execute(ctx)
	if !res.Interrupted || !res.Untouched || res.Aborted != "" || f.spy.calls.Load() != 0 {
		t.Fatalf("res = %+v", res)
	}
	for lang, want := range map[diagfmt.Lang]string{diagfmt.PT: "interrompido antes de apagar", diagfmt.EN: "interrupted before deleting", diagfmt.ES: "interrumpido antes de borrar"} {
		if s := ResultText(res, lang); !strings.Contains(s, want) || strings.Contains(s, "(Ctrl+C)") {
			t.Errorf("%v: %s", lang, s)
		}
	}
}

func TestExecuteConsultaFalhaDepoisDeRemoverPastaVazia(t *testing.T) {
	f, p, _ := goneFixture(t, "", "ok", "erro", "erro")
	res := p.Execute(context.Background())
	if !res.QueryFailed || res.Untouched || res.RemovedItems != 0 || res.Items[0].Status != StatusDone || exists(f.path("$RECYCLE.BIN")) {
		t.Fatalf("res = %+v", res)
	}
	if !res.Removed() || res.Complete() {
		t.Errorf("Removed=%v Complete=%v: a pasta vazia saiu e a outra ficou", res.Removed(), res.Complete())
	}
}

// Erro e depois ausência não são duas ausências: o disco não "saiu".
func TestExecuteConsultaFalhaEDepoisVazioNaoDizQueSaiu(t *testing.T) {
	_, p, _ := goneFixture(t, "S-1-5-21-1/$I1", "erro", "vazia")
	res := p.Execute(context.Background())
	if res.Gone || !res.QueryFailed || !res.Untouched {
		t.Fatalf("res = %+v", res)
	}
}
