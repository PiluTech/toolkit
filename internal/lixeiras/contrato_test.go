package lixeiras

import (
	"context"
	"encoding/base64"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/PiluTech/toolkit/internal/exec"
)

// Contrato do PR 1 (docs/lixeiras.md): o pacote só LÊ. Todo comando é de leitura, sem Elevate e de uma lista fechada; nenhum
// arquivo do pacote chama função que escreve, apaga, renomeia ou muda permissão; nada de rede nem de os/exec. O PR 2 acrescenta
// o apagar num arquivo próprio (apagar.go): a única exceção é o Remove do *os.Root, chamado só lá.

func decodePS(t *testing.T, args []string) string {
	t.Helper()
	for i, a := range args {
		if a == "-EncodedCommand" && i+1 < len(args) {
			raw, err := base64.StdEncoding.DecodeString(args[i+1])
			if err != nil || len(raw)%2 != 0 {
				t.Fatalf("EncodedCommand inválido: %v", err)
			}
			u := make([]uint16, len(raw)/2)
			for j := range u {
				u[j] = uint16(raw[2*j]) | uint16(raw[2*j+1])<<8
			}
			return string(utf16.Decode(u))
		}
	}
	t.Fatalf("comando do PowerShell sem -EncodedCommand: %v", args)
	return ""
}

func checkCalls(t *testing.T, label string, calls []exec.Cmd, allowed []*regexp.Regexp) {
	t.Helper()
	if len(calls) == 0 {
		t.Fatalf("%s: nenhum comando", label)
	}
	for _, c := range calls {
		if !c.ReadOnly || c.Elevate {
			t.Errorf("%s: comando fora do contrato (ReadOnly=%v Elevate=%v): %s", label, c.ReadOnly, c.Elevate, c)
		}
		ok := false
		for _, re := range allowed {
			if re.MatchString(c.String()) {
				ok = true
			}
		}
		if !ok && !strings.Contains(c.Name, "powershell.exe") {
			t.Errorf("%s: comando fora da lista fechada: %s", label, c)
		}
	}
}

func TestContratoComandosMac(t *testing.T) {
	f, deps := macWith(t, "/Volumes/SSD", nil, 1)
	_, _ = ListVolumes(context.Background(), "darwin", deps)
	checkCalls(t, "mac", f.Calls(), []*regexp.Regexp{
		regexp.MustCompile(`^/usr/sbin/diskutil info -plist (/|disk[0-9s]+)$`),
		regexp.MustCompile(`^/usr/sbin/diskutil list -plist external$`),
	})
}

func TestContratoComandosLinux(t *testing.T) {
	f := linRunner(t, lsblkSys)
	_, _ = linVols(f, mountinfoSys, nil)
	checkCalls(t, "linux", f.Calls(), []*regexp.Regexp{regexp.MustCompile(`^/usr/bin/lsblk -J -b -o [A-Z:,]+$`)})
}

var psAllowed = map[string]bool{
	"Get-Disk": true, "Get-Partition": true, "Get-Volume": true, "Get-CimInstance": true,
	"ForEach-Object": true, "Where-Object": true, "ConvertTo-Json": true,
}

var psBanned = []string{"Set-", "New-", "Remove-", "Enable-", "Disable-", "Add-", "Start-", "Stop-", "Restart-", "Invoke-", "Register-", "Clear-", "Export-",
	"Out-File", "Send-", "Format-", "Mount-", "Dismount-", "Initialize-", "Repair-", "Optimize-", "Update-", "Write-", "Test-", "Resolve-", "del ", "rd ", "rmdir", "diskpart", "mountvol", "fsutil"}

func TestContratoScriptWindows(t *testing.T) {
	_, _, f := winVols(t, winJSON)
	checkCalls(t, "windows", f.Calls(), nil)
	for _, c := range f.Calls() {
		ps := decodePS(t, c.Args)
		for _, cm := range regexp.MustCompile(`\b[A-Z][a-z]+-[A-Z][A-Za-z0-9]+`).FindAllString(ps, -1) {
			if !psAllowed[cm] {
				t.Errorf("cmdlet fora da lista fechada: %s", cm)
			}
		}
		for _, b := range psBanned {
			if strings.Contains(ps, b) {
				t.Errorf("termo proibido no script: %q", b)
			}
		}
		if strings.Contains(ps, `"`) {
			t.Error("o script não usa aspas duplas")
		}
		for _, r := range ps {
			if r > 0x7e || (r < 0x20 && r != '\n' && r != '\t' && r != '\r') {
				t.Errorf("o script é ASCII: caractere %U", r)
				break
			}
		}
	}
}

// removeFile é o ÚNICO arquivo do pacote que pode chamar Remove (do *os.Root, nunca os.Remove nem RemoveAll).
const removeFile = "apagar.go"

// bannedMethods escreve, apaga, renomeia, muda permissão/atributo/dono ou cria. Vale para QUALQUER receptor (os, syscall,
// unix, *os.Root, *os.File...): `sub.RemoveAll` ou `parent.Chmod` não passam só porque a variável tem outro nome.
var bannedMethods = map[string]bool{
	"RemoveAll": true, "Rename": true, "WriteFile": true, "Create": true, "CreateTemp": true, "Mkdir": true, "MkdirAll": true,
	"MkdirTemp": true, "Chmod": true, "Chown": true, "Lchown": true, "Fchmod": true, "Fchown": true, "Chtimes": true, "Truncate": true,
	"Ftruncate": true, "Symlink": true, "Link": true, "OpenFile": true, "Unlink": true, "Unlinkat": true, "Rmdir": true, "Renameat": true,
	"Chflags": true, "Setxattr": true, "Removexattr": true, "Mkfifo": true, "Mknod": true, "DeleteFile": true, "RemoveDirectory": true,
	"MoveFile": true, "MoveFileEx": true, "SetFileAttributes": true, "SetFileTime": true, "SetEndOfFile": true,
	"Unmount": true, "Mount": true, "Eject": true, "Remove": true,
}

var bannedImports = map[string]bool{"os/exec": true, "net/http": true, "net": true, "os/signal": true, "reflect": true, "unsafe": true, "plugin": true}

// sourceViolations devolve o que um arquivo do pacote faz fora do contrato. Os campos `v.Mount` (não é chamada) são livres;
// Mount() chamado é o mount(2) e fica proibido. `Remove` só em apagar.go e nunca com o receptor os/syscall/unix.
func sourceViolations(name, src string) []string {
	var out []string
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		return []string{name + ": não compila: " + err.Error()}
	}
	for _, im := range f.Imports {
		if p := strings.Trim(im.Path.Value, `"`); bannedImports[p] {
			out = append(out, name+" importa "+p)
		}
	}
	calls := map[*ast.SelectorExpr]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if se, ok := c.Fun.(*ast.SelectorExpr); ok {
				calls[se] = true
			}
		}
		return true
	})
	ast.Inspect(f, func(n ast.Node) bool {
		se, ok := n.(*ast.SelectorExpr)
		if !ok || !bannedMethods[se.Sel.Name] {
			return true
		}
		if se.Sel.Name == "Mount" && !calls[se] {
			return true // campo Volume.Mount
		}
		if se.Sel.Name == "Remove" {
			if name != removeFile {
				out = append(out, fmt.Sprintf("%s: Remove só é permitido em %s", name, removeFile))
			} else if id, ok := se.X.(*ast.Ident); ok && (id.Name == "os" || id.Name == "syscall" || id.Name == "unix") {
				out = append(out, fmt.Sprintf("%s: %s.Remove é proibido: só o Remove do *os.Root", name, id.Name))
			}
			return true
		}
		out = append(out, fmt.Sprintf("%s: %s escreve no disco", name, se.Sel.Name))
		return true
	})
	return out
}

// Nenhum arquivo do pacote (fora dos testes) escreve, apaga, renomeia, muda permissão, abre processo ou fala com a rede; só
// apagar.go chama Remove (do *os.Root).
func TestContratoPacoteSoLe(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	seenScan := false
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		seenScan = seenScan || name == "scan.go"
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range sourceViolations(name, string(b)) {
			t.Error(v)
		}
	}
	if !seenScan {
		t.Fatal("scan.go não está no pacote")
	}
}

// O próprio verificador tem de pegar o que promete: trechos violadores, em arquivo comum e em apagar.go.
func TestContratoAutoteste(t *testing.T) {
	cases := []struct {
		name, file, src string
		want            int
	}{
		{"RemoveAll no root", "x.go", `package p; func f(sub R) { sub.RemoveAll("a") }`, 1},
		{"Chmod em qualquer receptor", "x.go", `package p; func f(parent R) { parent.Chmod("a", 0) }`, 1},
		{"os.Remove fora de apagar", "x.go", `package p; import "os"; func f() { os.Remove("a") }`, 1},
		{"Remove em outro arquivo", "x.go", `package p; func f(r R) { r.Remove("a") }`, 1},
		{"os.Remove em apagar.go", removeFile, `package p; import "os"; func f() { os.Remove("a") }`, 1},
		{"os.RemoveAll em apagar.go", removeFile, `package p; import "os"; func f() { os.RemoveAll("a") }`, 1},
		{"syscall.Unlink", "x.go", `package p; import "syscall"; func f() { syscall.Unlink("a") }`, 1},
		{"valor de método", "x.go", `package p; import "os"; var g = (*os.Root).RemoveAll`, 1},
		{"Rename", "x.go", `package p; func f(r R) { r.Rename("a", "b") }`, 1},
		{"WriteFile", "x.go", `package p; import "os"; func f() { os.WriteFile("a", nil, 0) }`, 1},
		{"mount(2)", "x.go", `package p; func f(u U) { u.Mount("a") }`, 1},
		{"import proibido", "x.go", `package p; import "os/exec"`, 1},
		{"Remove do root em apagar.go é a exceção", removeFile, `package p; func f(r R) { r.Remove("a") }`, 0},
		{"campo Mount não é chamada", "x.go", `package p; func f(v V) string { return v.Mount }`, 0},
		{"leitura", "x.go", `package p; import "os"; func f() { os.Lstat("a") }`, 0},
	}
	for _, c := range cases {
		if got := sourceViolations(c.file, c.src); len(got) != c.want {
			t.Errorf("%s: %d violações (%v), esperado %d", c.name, len(got), got, c.want)
		}
	}
}
