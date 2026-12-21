package lixeiras

import (
	"context"
	"encoding/base64"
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
// o apagar num arquivo próprio e este teste passa a conhecer essa única exceção.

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

// Nenhum arquivo do pacote (fora dos testes) escreve, apaga, renomeia, muda permissão, abre processo ou fala com a rede.
func TestContratoPacoteSoLe(t *testing.T) {
	banned := map[string]bool{
		"Remove": true, "RemoveAll": true, "Rename": true, "WriteFile": true, "Create": true, "CreateTemp": true, "Mkdir": true, "MkdirAll": true,
		"MkdirTemp": true, "Chmod": true, "Chown": true, "Chtimes": true, "Truncate": true, "Symlink": true, "Link": true, "OpenFile": true,
		"Unlink": true, "Unmount": true, "Mount": true,
	}
	bannedImports := map[string]bool{"os/exec": true, "net/http": true, "net": true, "os/signal": true}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range f.Imports {
			if p := strings.Trim(im.Path.Value, `"`); bannedImports[p] {
				t.Errorf("%s importa %s", name, p)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if se, ok := n.(*ast.SelectorExpr); ok && banned[se.Sel.Name] {
				if id, ok := se.X.(*ast.Ident); ok && (id.Name == "os" || id.Name == "syscall" || id.Name == "unix" || id.Name == "root" || id.Name == "r") {
					t.Errorf("%s: %s.%s escreve no disco", name, id.Name, se.Sel.Name)
				}
			}
			return true
		})
	}
	if _, err := os.Stat("scan.go"); err != nil {
		t.Fatal(err)
	}
}
