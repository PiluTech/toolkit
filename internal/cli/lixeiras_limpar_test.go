package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/PiluTech/toolkit/internal/lixeiras"
)

// fakePrep é um volume preparado de mentira: a CLI do apagar só roda de verdade sobre volumes que o teste do pacote cria.
type fakePrep struct {
	items    []lixeiras.Entry
	after    []lixeiras.Entry // plano depois do Rescan (nil = igual)
	executed int
	result   *lixeiras.Result
	closed   bool
}

func (f *fakePrep) Items() []lixeiras.Entry { return f.items }
func (f *fakePrep) Rescan(context.Context) (bool, error) {
	if f.after != nil {
		f.items, f.after = f.after, nil
	}
	return false, nil
}
func (f *fakePrep) Execute(context.Context) *lixeiras.Result { f.executed++; return f.result }
func (f *fakePrep) Close()                                   { f.closed = true }

func limparSetup(t *testing.T, lang string, interactive bool, stdin string) (Deps, *fakePrep, *int) {
	t.Helper()
	deps, _ := lixDeps(t, lixReport(), lang)
	fp := &fakePrep{items: []lixeiras.Entry{lixReport().Volumes[0].Entries[0]}}
	fp.result = &lixeiras.Result{Volume: lixReport().Volumes[0].Volume, Items: []lixeiras.ItemResult{{Name: "$RECYCLE.BIN", Status: lixeiras.StatusDone, RemovedItems: 3, RemovedBytes: 1010}}, RemovedItems: 3, RemovedBytes: 1010, FreeBefore: 1000, FreeAfter: 3000, Measured: true}
	prepares := 0
	deps.Lixeiras.Prepare = func(context.Context, string, lixeiras.Deps, lixeiras.Volume, lixeiras.Limits, map[string]bool) (LixPrepared, error) {
		prepares++
		return fp, nil
	}
	deps.Interactive = func() bool { return interactive }
	deps.Stdin = strings.NewReader(stdin)
	return deps, fp, &prepares
}

func runLimparCmd(t *testing.T, deps Deps, args ...string) (string, string, error) {
	t.Helper()
	var out, errb bytes.Buffer
	root := NewRootCmdWith(&out, &errb, deps)
	root.SetArgs(append([]string{"lixeiras", "limpar", "--no-update-check"}, args...))
	err := root.Execute()
	return out.String(), errb.String(), err
}

func TestLimparSemTerminalSemSimRecusa(t *testing.T) {
	deps, fp, prep := limparSetup(t, "", false, "")
	_, _, err := runLimparCmd(t, deps)
	if err == nil || *prep != 0 || fp.executed != 0 {
		t.Fatalf("sem terminal e sem --sim tem de recusar antes de tudo: err=%v prepares=%d", err, *prep)
	}
}

func TestLimparSimExigeVolume(t *testing.T) {
	deps, fp, prep := limparSetup(t, "", false, "")
	_, _, err := runLimparCmd(t, deps, "--sim")
	if err == nil || *prep != 0 || fp.executed != 0 {
		t.Fatalf("--sim sem --volume: err=%v", err)
	}
}

func TestLimparIncluirInvalidoAntesDeTudo(t *testing.T) {
	for _, n := range []string{"System Volume Information", "$RECYCLE.BIN", "Fotos"} {
		deps, _, prep := limparSetup(t, "", true, "")
		_, mounts := lixDeps(t, lixReport(), "")
		_ = mounts
		_, errOut, err := runLimparCmd(t, deps, "--incluir", n)
		if err == nil || *prep != 0 || strings.Contains(errOut, "Lendo") {
			t.Errorf("%q: err=%v errOut=%q", n, err, errOut)
		}
	}
}

func TestLimparDryRunMostraENaoApaga(t *testing.T) {
	deps, fp, prep := limparSetup(t, "", false, "")
	out, _, err := runLimparCmd(t, deps, "--dry-run")
	if err != nil || *prep != 0 || fp.executed != 0 {
		t.Fatalf("err=%v prepares=%d", err, *prep)
	}
	for _, want := range []string{"Será apagado de vez", "$RECYCLE.BIN", "lixeira · Windows", "3 itens", "nada foi apagado"} {
		if !strings.Contains(out, want) {
			t.Errorf("saída sem %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, ".DS_Store") {
		t.Error("resto de sistema sem --incluir não entra no plano")
	}
	if strings.ContainsAny(out, "\x1b\x07") || strings.Contains(out, "\u202e") {
		t.Errorf("controle vazou: %q", out)
	}
}

func TestLimparIncluirEntraNoPlano(t *testing.T) {
	deps, _, _ := limparSetup(t, "", false, "")
	out, _, err := runLimparCmd(t, deps, "--dry-run", "--incluir", ".DS_Store")
	if err != nil || !strings.Contains(out, ".DS_Store") {
		t.Fatalf("err=%v\n%s", err, out)
	}
}

func TestLimparConfirmacaoErradaCancela(t *testing.T) {
	deps, fp, prep := limparSetup(t, "", true, "outro nome\n")
	_, errOut, err := runLimparCmd(t, deps)
	if err != nil || *prep != 0 || fp.executed != 0 || !strings.Contains(errOut, "Cancelado") {
		t.Fatalf("err=%v prepares=%d errOut=%s", err, *prep, errOut)
	}
}

func TestLimparConfirmacaoDigitadaApaga(t *testing.T) {
	// o rótulo do volume do relatório tem caractere de controle: vale o ponto de montagem
	deps, fp, _ := limparSetup(t, "", true, "/Volumes/SSD\n")
	out, errOut, err := runLimparCmd(t, deps)
	if err != nil || fp.executed != 1 || !fp.closed {
		t.Fatalf("err=%v executed=%d\nout=%s\nerr=%s", err, fp.executed, out, errOut)
	}
	for _, want := range []string{"[ok] $RECYCLE.BIN", "apagado por inteiro", "3 itens saíram", "Espaço livre no volume", "medido antes e depois"} {
		if !strings.Contains(out, want) {
			t.Errorf("relatório sem %q:\n%s", want, out)
		}
	}
	if !strings.Contains(errOut, "/Volumes/SSD") {
		t.Errorf("o pedido de confirmação tem de dizer o que digitar: %s", errOut)
	}
}

func TestLimparSimComVolume(t *testing.T) {
	deps, fp, _ := limparSetup(t, "", false, "")
	_, _, err := runLimparCmd(t, deps, "--sim", "--volume", "/Volumes/SSD")
	if err != nil || fp.executed != 1 {
		t.Fatalf("err=%v executed=%d", err, fp.executed)
	}
}

func TestLimparFalhaParcialDaSaidaDiferenteDeZero(t *testing.T) {
	deps, fp, _ := limparSetup(t, "", false, "")
	fp.result.Items[0].Status = lixeiras.StatusPartial
	fp.result.Items[0].Left = []lixeiras.Left{{Path: "S-1/a", Code: lixeiras.LeftPerm}}
	out, _, err := runLimparCmd(t, deps, "--sim", "--volume", "/Volumes/SSD")
	if err == nil || !strings.Contains(out, "ficou: S-1/a") || !strings.Contains(out, "sem permissão") {
		t.Fatalf("err=%v\n%s", err, out)
	}
}

func TestLimparPlanoMudouMostraDeNovo(t *testing.T) {
	deps, fp, _ := limparSetup(t, "", true, "/Volumes/SSD\n/Volumes/SSD\n")
	fp.items[0].Items = 5000 // cresceu muito entre mostrar (3 itens) e confirmar
	fp.items[0].Bytes = 50_000_000
	out, _, err := runLimparCmd(t, deps)
	if err != nil || fp.executed != 1 || !strings.Contains(out, "O plano mudou") || !strings.Contains(out, "5000 itens") {
		t.Fatalf("err=%v executed=%d\n%s", err, fp.executed, out)
	}
}

func TestLimparPlanoMudouComSimRecusa(t *testing.T) {
	deps, fp, _ := limparSetup(t, "", false, "")
	fp.items[0].Items = 5000
	_, _, err := runLimparCmd(t, deps, "--sim", "--volume", "/Volumes/SSD")
	if err == nil || fp.executed != 0 {
		t.Fatalf("plano que mudou com --sim não pode apagar: err=%v executed=%d", err, fp.executed)
	}
}

func TestLimparJSONStdoutSoJSON(t *testing.T) {
	deps, _, _ := limparSetup(t, "", false, "")
	out, errOut, err := runLimparCmd(t, deps, "--json", "--sim", "--volume", "/Volumes/SSD")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		DryRun  bool `json:"dry_run"`
		Volumes []struct {
			Plan   []map[string]any `json:"plan"`
			Result struct {
				RemovedItems int  `json:"removed_items"`
				Measured     bool `json:"measured"`
			} `json:"result"`
		} `json:"volumes"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("stdout não é só JSON: %v\n%s", err, out)
	}
	if len(doc.Volumes) != 1 || doc.Volumes[0].Result.RemovedItems != 3 || !doc.Volumes[0].Result.Measured {
		t.Errorf("doc = %+v", doc)
	}
	if !strings.Contains(errOut, "Será apagado") {
		t.Errorf("o plano vai para stderr com --json: %s", errOut)
	}
}

func TestLimparIngles(t *testing.T) {
	deps, _, _ := limparSetup(t, "en", false, "")
	out, _, err := runLimparCmd(t, deps, "--dry-run")
	if err != nil || !strings.Contains(out, "Will be deleted for good") || !strings.Contains(out, "3 items") {
		t.Fatalf("err=%v\n%s", err, out)
	}
	deps, _, _ = limparSetup(t, "es", false, "")
	out, _, _ = runLimparCmd(t, deps, "--dry-run")
	if !strings.Contains(out, "Se borrará definitivamente") {
		t.Errorf("ES:\n%s", out)
	}
}

func setReport(t *testing.T, deps *Deps, rep *lixeiras.Report) {
	t.Helper()
	d, _ := lixDeps(t, rep, "")
	deps.Lixeiras.Collect = d.Lixeiras.Collect
}

// Recusa nunca vira "nada a apagar" com código 0: o motivo aparece e a saída é ≠ 0 quando o volume foi pedido.
func TestLimparRecusasTemMotivoESaidaDiferenteDeZero(t *testing.T) {
	trash := lixeiras.Entry{Raw: "$RECYCLE.BIN", Name: "$RECYCLE.BIN", Pattern: "$RECYCLE.BIN", Category: lixeiras.CatTrash, Origin: lixeiras.OriginWindows, Kind: "pasta", State: lixeiras.StateOK, Items: 3, Bytes: 10}
	mk := func(mut func(vr *lixeiras.VolumeReport)) *lixeiras.Report {
		vr := lixeiras.VolumeReport{Volume: lixeiras.Volume{Mount: "/Volumes/X", Label: "X", FS: "exfat", Mounted: true, Eligible: true}, Entries: []lixeiras.Entry{trash}}
		mut(&vr)
		return &lixeiras.Report{OS: "darwin", Volumes: []lixeiras.VolumeReport{vr}}
	}
	cases := map[string]struct {
		rep  *lixeiras.Report
		want string
	}{
		"ntfs no mac": {mk(func(vr *lixeiras.VolumeReport) {
			vr.Volume.FS = "ntfs"
			vr.Entries[0].Why = lixeiras.WhyReadOnly
			vr.Notes = []lixeiras.Note{{Code: lixeiras.NoteNTFSMac}}
		}), "NTFS no macOS é só leitura"},
		"somente leitura": {mk(func(vr *lixeiras.VolumeReport) {
			vr.Entries[0].Why = lixeiras.WhyReadOnly
			vr.Notes = []lixeiras.Note{{Code: lixeiras.NoteReadOnly}}
		}), "somente leitura"},
		"imagem": {mk(func(vr *lixeiras.VolumeReport) {
			vr.Volume.Eligible, vr.Volume.Refusal, vr.Entries = false, lixeiras.RefImage, nil
		}), "imagem de disco montada"},
		"partição EFI": {mk(func(vr *lixeiras.VolumeReport) {
			vr.Volume.Eligible, vr.Volume.Refusal, vr.Entries = false, lixeiras.RefPartition, nil
		}), "partição de serviço"},
		"lista incompleta": {mk(func(vr *lixeiras.VolumeReport) {
			vr.Incomplete, vr.Err = true, "limite de entradas"
			vr.Entries[0].Why = lixeiras.WhyIncomplete
			vr.Notes = []lixeiras.Note{{Code: lixeiras.NoteIncomplete}}
		}), "NÃO terminou"},
		"leitura cortada": {mk(func(vr *lixeiras.VolumeReport) {
			vr.Entries[0].Why, vr.Entries[0].Truncated = lixeiras.WhyTruncated, true
		}), "foi cortada pelo limite"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			deps, fp, prep := limparSetup(t, "", false, "")
			setReport(t, &deps, c.rep)
			out, errOut, err := runLimparCmd(t, deps, "--volume", "/Volumes/X", "--sim")
			if err == nil || *prep != 0 || fp.executed != 0 {
				t.Fatalf("err=%v prepares=%d executed=%d\n%s", err, *prep, fp.executed, out)
			}
			if !strings.Contains(out+errOut, c.want) {
				t.Errorf("sem o motivo %q:\n%s%s", c.want, out, errOut)
			}
		})
	}
}

func TestLimparFalhaDaListagemNaoEhNadaAApagar(t *testing.T) {
	deps, _, _ := limparSetup(t, "", false, "")
	setReport(t, &deps, &lixeiras.Report{OS: "darwin", Skipped: []string{"diskutil: saiu com 1"}})
	out, _, err := runLimparCmd(t, deps, "--dry-run")
	if err == nil || !strings.Contains(out, "não deu para ler") || strings.Contains(out, "Nada marcado") {
		t.Fatalf("err=%v\n%s", err, out)
	}
}

func TestLimparNadaMarcadoComLeituraCompletaSaiZero(t *testing.T) {
	deps, _, _ := limparSetup(t, "", false, "")
	setReport(t, &deps, &lixeiras.Report{OS: "darwin", Volumes: []lixeiras.VolumeReport{{Volume: lixeiras.Volume{Mount: "/", Label: "Macintosh HD", Mounted: true, Refusal: lixeiras.RefSystem}}}})
	out, _, err := runLimparCmd(t, deps, "--dry-run")
	if err != nil || !strings.Contains(out, "Nada marcado para apagar (a leitura foi completa)") {
		t.Fatalf("err=%v\n%s", err, out)
	}
}

func TestLimparJSONTrazOMotivoDaRecusa(t *testing.T) {
	deps, _, _ := limparSetup(t, "", false, "")
	setReport(t, &deps, &lixeiras.Report{OS: "darwin", Volumes: []lixeiras.VolumeReport{{Volume: lixeiras.Volume{Mount: "/Volumes/X", Label: "X", Mounted: true, Refusal: lixeiras.RefImage}}}})
	out, _, err := runLimparCmd(t, deps, "--json", "--dry-run", "--volume", "/Volumes/X")
	var doc struct {
		Volumes []struct {
			Blocked []string `json:"blocked"`
		} `json:"volumes"`
	}
	if err == nil || json.Unmarshal([]byte(out), &doc) != nil || len(doc.Volumes) != 1 || len(doc.Volumes[0].Blocked) == 0 {
		t.Fatalf("err=%v out=%s", err, out)
	}
}

// Ctrl+C num volume: o parcial é mostrado e o volume seguinte NÃO é nem perguntado; uma única leitura de stdin serve o comando.
func TestLimparInterrompidoNaoPerguntaPeloProximoVolume(t *testing.T) {
	two := lixReport()
	second := two.Volumes[0]
	second.Volume.Mount, second.Volume.Label = "/Volumes/OUTRO", "OUTRO"
	two.Volumes = []lixeiras.VolumeReport{two.Volumes[0], second}
	two.Volumes[0].Volume.Label = "UM"
	deps, fp, prep := limparSetup(t, "", true, "UM\nOUTRO\n")
	setReport(t, &deps, two)
	fp.result.Interrupted = true
	fp.result.Items[0].Status = lixeiras.StatusInterrupted
	out, errOut, err := runLimparCmd(t, deps)
	if err == nil || fp.executed != 1 || *prep != 1 {
		t.Fatalf("err=%v executed=%d prepares=%d\n%s", err, fp.executed, *prep, out)
	}
	if !strings.Contains(errOut, "Interrompido: os outros volumes não foram tocados") || strings.Contains(errOut, "OUTRO") && strings.Contains(errOut, "Digite o nome do volume (OUTRO)") {
		t.Errorf("errOut = %s", errOut)
	}
}

func TestLimparDoisVolumesUmaSoLeituraDeStdin(t *testing.T) {
	two := lixReport()
	second := two.Volumes[0]
	second.Volume.Mount, second.Volume.Label = "/Volumes/OUTRO", "OUTRO"
	two.Volumes = []lixeiras.VolumeReport{two.Volumes[0], second}
	two.Volumes[0].Volume.Label = "UM"
	deps, fp, _ := limparSetup(t, "", true, "UM\nOUTRO\n")
	setReport(t, &deps, two)
	_, _, err := runLimparCmd(t, deps)
	if err != nil || fp.executed != 2 {
		t.Fatalf("o buffer do primeiro prompt engoliu o segundo: err=%v executed=%d", err, fp.executed)
	}
}

// A confirmação e o resumo dizem que não há como desfazer, nos três idiomas.
func TestLimparConfirmacaoDizQueNaoHaComoDesfazer(t *testing.T) {
	for lang, want := range map[string]string{"pt": "Não há como desfazer.", "en": "There is no undo.", "es": "No hay forma de deshacer."} {
		deps, _, _ := limparSetup(t, lang, true, "outro\n")
		out, errOut, _ := runLimparCmd(t, deps)
		if !strings.Contains(out, want) || !strings.Contains(errOut, want) {
			t.Errorf("%s: resumo e pedido de confirmação têm de dizer %q\nout=%s\nerr=%s", lang, want, out, errOut)
		}
	}
}

// Os comandos aparecem na ajuda (deixaram de ser Hidden) e a ajuda sai nos três idiomas.
func TestLixeirasAjudaNosTresIdiomasEVisivel(t *testing.T) {
	for lang, want := range map[string][]string{
		"pt": {"Não há como desfazer.", "lixeiras", "Lixeiras de discos externos"},
		"en": {"There is no undo.", "External-disk trash folders"},
		"es": {"No hay forma de deshacer.", "Papeleras de discos externos"},
	} {
		deps, _, _ := limparSetup(t, lang, false, "")
		var out, errb bytes.Buffer
		root := NewRootCmdWith(&out, &errb, deps)
		root.SetArgs([]string{"lixeiras", "limpar", "--help", "--no-update-check"})
		_ = root.Execute()
		out2 := out.String()
		out.Reset()
		root = NewRootCmdWith(&out, &errb, deps)
		root.SetArgs([]string{"lixeiras", "--help", "--no-update-check"})
		_ = root.Execute()
		all := out2 + out.String()
		for _, w := range want[:1] {
			if !strings.Contains(all, w) {
				t.Errorf("%s: ajuda sem %q:\n%s", lang, w, all)
			}
		}
		if lang != "pt" && strings.Contains(out2, "Mostra o plano") {
			t.Errorf("%s: ajuda em português:\n%s", lang, out2)
		}
		if !strings.Contains(all, want[len(want)-1]) {
			t.Errorf("%s: ajuda sem %q:\n%s", lang, want[len(want)-1], all)
		}
	}
	deps, _, _ := limparSetup(t, "", false, "")
	var out, errb bytes.Buffer
	root := NewRootCmdWith(&out, &errb, deps)
	root.SetArgs([]string{"--help"})
	_ = root.Execute()
	if !strings.Contains(out.String(), "lixeiras") {
		t.Errorf("`toolkit --help` não lista lixeiras:\n%s", out.String())
	}
}

// Em Windows e Linux o apagar ainda não foi provado em disco de verdade: o aviso vem ANTES da confirmação (e do plano), em qualquer
// idioma. No macOS não há aviso. Listar nunca avisa.
func TestLimparAvisaQueNaoFoiTestadoForaDoMac(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		deps, fp, _ := limparSetup(t, "", true, "outro nome\n")
		deps.GOOS = goos
		out, errOut, err := runLimparCmd(t, deps)
		all := out + errOut
		if err != nil || fp.executed != 0 || !strings.Contains(all, "ainda não testado neste sistema em disco de verdade") {
			t.Errorf("%s: err=%v executed=%d\n%s", goos, err, fp.executed, all)
		}
	}
	deps, _, _ := limparSetup(t, "", false, "")
	out, errOut, err := runLimparCmd(t, deps, "--dry-run")
	if err != nil || strings.Contains(out+errOut, "ainda não testado") {
		t.Errorf("darwin não avisa: err=%v\n%s%s", err, out, errOut)
	}
	deps, _, _ = limparSetup(t, "en", false, "")
	deps.GOOS = "linux"
	out, errOut, _ = runLimparCmd(t, deps, "--dry-run")
	if !strings.Contains(out+errOut, "not yet tested on this system on a real disk") {
		t.Errorf("em inglês:\n%s%s", out, errOut)
	}
}

func TestLixBackendPlanAvisaQueNaoFoiTestadoForaDoMac(t *testing.T) {
	for goos, want := range map[string]bool{"darwin": false, "linux": true, "windows": true} {
		deps, _, _ := lixTUIDeps(t, "")
		deps.GOOS = goos
		be := &lixBackend{deps: deps, lang: deps.diagLang()}
		p := lixPlanFor(t, be, lixeiras.EntryKey(lixReport().Volumes[0].Entries[0]))
		if got := strings.Contains(p.Warn, "ainda não testado neste sistema em disco de verdade"); got != want {
			t.Errorf("%s: aviso=%v (%q), esperado %v", goos, got, p.Warn, want)
		}
	}
}
