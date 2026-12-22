package lixeiras

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/PiluTech/toolkit/internal/diagfmt"
	"github.com/PiluTech/toolkit/internal/exec"
	"github.com/PiluTech/toolkit/internal/exec/exectest"
)

const (
	macInfoRoot = "/usr/sbin/diskutil info -plist /"
	macListExt  = "/usr/sbin/diskutil list -plist external"
	macInfoPart = "/usr/sbin/diskutil info -plist disk5s1"
)

// cancelRunner cancela o contexto exatamente na linha pedida e devolve o erro que o OSRunner daria.
type cancelRunner struct {
	exec.Runner
	line   string
	cancel context.CancelFunc
}

func (r cancelRunner) Run(ctx context.Context, c exec.Cmd) (exec.Result, error) {
	if c.String() == r.line {
		r.cancel()
		return exec.Result{}, context.Canceled
	}
	return r.Runner.Run(ctx, c)
}

func macIdentity(t *testing.T) Volume {
	t.Helper()
	vols, skipped := macVols(t, macRunner(t, sysRoot, macList(leaf("disk5s1", "/Volumes/SSD")), map[string]Dict{"disk5s1": macInfo(nil)}), devOK)
	if len(vols) != 1 || len(skipped) != 0 || !vols[0].Eligible {
		t.Fatalf("vols=%+v skipped=%v", vols, skipped)
	}
	return vols[0]
}

func count(f *exectest.FakeRunner, line string) (n int) {
	for _, c := range f.Calls() {
		if c.String() == line {
			n++
		}
	}
	return n
}

func TestConfirmIdentityCanceladoNaoEDiscoQueSaiu(t *testing.T) {
	v := macIdentity(t)
	for _, line := range []string{macInfoRoot, macListExt, macInfoPart} {
		ctx, cancel := context.WithCancel(context.Background())
		f := macRunner(t, sysRoot, macList(leaf("disk5s1", "/Volumes/SSD")), map[string]Dict{"disk5s1": macInfo(nil)})
		err := Deps{Runner: cancelRunner{f, line, cancel}, DeviceNodeID: devOK}.confirmIdentity(ctx, "darwin", v)
		if !errors.Is(err, context.Canceled) || errors.Is(err, ErrIdentity) || errors.Is(err, ErrQuery) {
			t.Errorf("cancelado em %q: %v", line, err)
		}
		cancel()
	}
}

func TestConfirmIdentityConsultaQueFalhaNaoEDiscoQueSaiu(t *testing.T) {
	v := macIdentity(t)
	ok := exectest.Exit(0, plistXML(macInfo(nil)))
	fail := exectest.Exit(1, "")
	other := exectest.Exit(0, plistXML(macInfo(Dict{"VolumeUUID": "22222222-0000-0000-0000-000000000000"})))
	list := exectest.Exit(0, plistXML(macList(leaf("disk5s1", "/Volumes/SSD"))))
	root := exectest.Exit(0, sysRoot)
	cases := []struct {
		name             string
		root, list, part []exectest.Reply
		want             error
		line             string
		calls            int
	}{
		{"info da partição falha sempre", []exectest.Reply{root}, []exectest.Reply{list}, []exectest.Reply{fail}, ErrQuery, macInfoPart, 2},
		{"info da partição falha uma vez", []exectest.Reply{root}, []exectest.Reply{list}, []exectest.Reply{fail, ok}, nil, macInfoPart, 2},
		{"info ilegível", []exectest.Reply{root}, []exectest.Reply{list}, []exectest.Reply{exectest.Exit(0, "x")}, ErrQuery, macInfoPart, 2},
		{"list falha", []exectest.Reply{root}, []exectest.Reply{fail}, []exectest.Reply{ok}, ErrQuery, macListExt, 2},
		{"info do sistema falha", []exectest.Reply{fail}, []exectest.Reply{list}, []exectest.Reply{ok}, ErrQuery, macInfoRoot, 2},
		{"outro volume: sem nova tentativa", []exectest.Reply{root}, []exectest.Reply{list}, []exectest.Reply{other}, ErrIdentity, macInfoPart, 1},
		{"sumiu: sem nova tentativa", []exectest.Reply{root}, []exectest.Reply{exectest.Exit(0, plistXML(macList()))}, []exectest.Reply{ok}, ErrIdentity, macListExt, 1},
	}
	for _, c := range cases {
		f := exectest.New(t)
		f.On(macInfoRoot, c.root...)
		f.On(macListExt, c.list...)
		f.On(macInfoPart, c.part...)
		err := Deps{Runner: f, DeviceNodeID: devOK}.confirmIdentity(context.Background(), "darwin", v)
		if !errors.Is(err, c.want) || (errors.Is(c.want, ErrQuery) && errors.Is(err, ErrIdentity)) {
			t.Errorf("%s: %v, quer %v", c.name, err, c.want)
		}
		if n := count(f, c.line); n != c.calls {
			t.Errorf("%s: %d consultas, quer %d", c.name, n, c.calls)
		}
	}
}

func TestConfirmIdentityLinuxSemMountinfoEConsultaQueFalhou(t *testing.T) {
	vols, _ := linVols(linRunner(t, lsblkSys), mountinfoSys, nil)
	f := linRunner(t, lsblkSys)
	err := Deps{Runner: f, ReadFile: func(string) ([]byte, error) { return nil, errors.New("negado") }}.confirmIdentity(context.Background(), "linux", vols[0])
	if !errors.Is(err, ErrQuery) || errors.Is(err, ErrIdentity) {
		t.Errorf("err = %v", err)
	}
}

func TestConfirmIdentityWindowsGetVolumeQueFalhaEConsultaQueFalhou(t *testing.T) {
	vols, _, _ := winVols(t, winJSON)
	js := `{"Sys":[0],"SystemDrive":"C:","Parts":[
 {"Disk":1,"Bus":"USB","Letter":"E","Paths":["E:\\"],"FS":"","Label":"","DriveType":"","VolumePath":"","Serial":"","VolErr":true},
 {"Disk":1,"Bus":"USB","Letter":"","Paths":[],"FS":"","VolumePath":"","VolErr":true}]}`
	now, _, f := winVols(t, js)
	if len(now) != 1 || now[0].Eligible || !now[0].QueryFailed() {
		t.Fatalf("só a partição montada aparece, recusada: %+v", now)
	}
	err := Deps{Runner: f}.confirmIdentity(context.Background(), "windows", vols[0])
	if !errors.Is(err, ErrQuery) || errors.Is(err, ErrIdentity) {
		t.Errorf("err = %v", err)
	}
	if !strings.Contains(winScript, "VolErr") {
		t.Error("o script tem de marcar o Get-Volume que falhou")
	}
}

// deadRunner: o sistema parou de responder depois do plano.
type deadRunner struct{ exec.Runner }

func (deadRunner) Run(context.Context, exec.Cmd) (exec.Result, error) {
	return exec.Result{}, errors.New("travou")
}

func TestExecuteConsultaQueFalhaNaoApagaENaoFalaEmIdentidade(t *testing.T) {
	f := newVolFixture(t)
	f.put(t, "$RECYCLE.BIN/S-1-5-21-1/$I0001", "i")
	f.put(t, ".Trash-1000/files/b", "bb")
	p := f.prepare(t)
	p.deps.Runner = deadRunner{p.deps.Runner}
	res := p.Execute(context.Background())
	if !res.QueryFailed || res.Aborted == "" || res.RemovedItems != 0 || res.Items[0].Reason != LeftQuery || res.Items[1].Status != StatusSkipped {
		t.Fatalf("res = %+v", res)
	}
	if !exists(f.path("$RECYCLE.BIN/S-1-5-21-1/$I0001")) || !exists(f.path(".Trash-1000/files/b")) {
		t.Fatal("apagou sem conferir")
	}
	for lang, want := range map[diagfmt.Lang]string{diagfmt.PT: "não consegui conferir o disco", diagfmt.EN: "could not check the disk", diagfmt.ES: "no pude comprobar el disco"} {
		if s := ResultText(res, lang); !strings.Contains(s, want) || strings.Contains(s, "identidade do volume") || strings.Contains(s, "volume identity") || strings.Contains(s, "identidad del volumen") {
			t.Errorf("%v: %s", lang, s)
		}
	}
}
