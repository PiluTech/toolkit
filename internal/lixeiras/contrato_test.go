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

// Contrato (docs/lixeiras.md): a leitura do pacote só LÊ. Todo comando é de leitura, sem Elevate e de uma lista fechada; nenhum
// arquivo do pacote chama função que escreve, apaga, renomeia ou muda permissão; nada de rede nem de os/exec. As exceções do
// apagar: o Remove do *os.Root, só em apagar.go, e a remoção só de pasta, em rmdir_unix.go e rmdir_windows.go (sysByFile).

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

// bannedMethods escreve, apaga, renomeia, muda permissão/atributo/dono, cria, escreve em arquivo ou abre processo. Vale para
// QUALQUER receptor (os, *os.Root, *os.File, sub, parent...): `sub.RemoveAll`, `parent.Chmod` ou `f.Write` não passam só porque
// a variável tem outro nome.
var bannedMethods = map[string]bool{
	"RemoveAll": true, "Rename": true, "WriteFile": true, "Create": true, "CreateTemp": true, "Mkdir": true, "MkdirAll": true,
	"MkdirTemp": true, "Chmod": true, "Chown": true, "Lchown": true, "Fchmod": true, "Fchown": true, "Chtimes": true, "Truncate": true,
	"Ftruncate": true, "Symlink": true, "Link": true, "OpenFile": true, "Unlink": true, "Unlinkat": true, "Rmdir": true, "Renameat": true,
	"Chflags": true, "Setxattr": true, "Removexattr": true, "Mkfifo": true, "Mknod": true, "DeleteFile": true, "RemoveDirectory": true,
	"MoveFile": true, "MoveFileEx": true, "SetFileAttributes": true, "SetFileTime": true, "SetEndOfFile": true,
	"Unmount": true, "Mount": true, "Eject": true, "Remove": true,
	// escrita em arquivo e processo (o pacote só lê; quem escreve em buffer usa append)
	"Write": true, "WriteAt": true, "WriteString": true, "Pwrite": true, "Pwritev": true, "Writev": true, "ReadFrom": true,
	"CopyFS": true, "Copy": true, "CopyN": true, "CopyBuffer": true, "WriteTo": true, "Fallocate": true,
	"FindProcess": true, "Kill": true, "Signal": true,
	"StartProcess": true, "Exec": true, "ForkExec": true, "Syscall": true, "Syscall6": true, "RawSyscall": true, "RawSyscall6": true,
}

// allowedImports é a lista PERMITIDA de imports do pacote (fora dos testes): o que não está aqui é violação, seja um pacote de
// exec de fora (golang.org/x/sys/execabs), rede, reflect ou unsafe. Import com ponto e `import "C"` são sempre recusados.
var allowedImports = map[string]bool{
	"bytes": true, "context": true, "encoding/json": true, "encoding/xml": true, "errors": true, "fmt": true, "io": true, "io/fs": true,
	"os": true, "path": true, "path/filepath": true, "sort": true, "strconv": true, "strings": true, "syscall": true, "time": true,
	"golang.org/x/sys/unix": true, "golang.org/x/sys/windows": true,
	"github.com/PiluTech/toolkit/internal/diagfmt":  true,
	"github.com/PiluTech/toolkit/internal/exec":     true,
	"github.com/PiluTech/toolkit/internal/platform": true,
	"github.com/PiluTech/toolkit/internal/recipes":  true,
	"github.com/PiluTech/toolkit/internal/textsafe": true,
}

const execPath = "github.com/PiluTech/toolkit/internal/exec"

// Os únicos comandos que o pacote pode pedir ao runner: o diskutil do macOS (caminho absoluto), o lsblk do Linux (achado por
// LookPath("lsblk")) e o PowerShell do Windows (montado por recipes.BuildCmd, sem Name literal).
var (
	allowedCmdLits   = map[string]bool{"/usr/sbin/diskutil": true}
	allowedCmdIdents = map[string]bool{"diskutil": true, "lsblk": true}
)

func isStringLit(e ast.Expr) (string, bool) {
	bl, ok := e.(*ast.BasicLit)
	if !ok || bl.Kind != token.STRING {
		return "", false
	}
	return strings.Trim(bl.Value, "`\""), true
}

var errnoName = regexp.MustCompile(`^E[A-Z0-9]+$`)

// sysAllowed é a lista PERMITIDA dos pacotes de sistema (syscall e golang.org/x/sys): qualquer outro nome desses pacotes é
// violação, não importa o que ele faça (a lista por nome proibido deixava passar syscall.Write, Mkdirat, Utimes...). Só tipos,
// constantes de erro e as chamadas de leitura que o pacote já usa.
var sysAllowed = map[string]map[string]bool{
	"syscall": {"Stat_t": true, "Statfs_t": true, "Statfs": true, "Fstatfs": true, "Errno": true, "Win32FileAttributeData": true,
		"ByHandleFileInformation": true, "GetFileInformationByHandle": true, "OpenCurrentProcessToken": true, // SID da própria conta
		"Handle": true, "FILE_ATTRIBUTE_REPARSE_POINT": true},
	"golang.org/x/sys/unix": {"Stat_t": true, "Statfs_t": true, "Statfs": true, "Fstatfs": true, "Stat": true, "Lstat": true, "Fstat": true, "Errno": true},
	"golang.org/x/sys/windows": {"Handle": true, "Errno": true, "GetFinalPathNameByHandle": true, "UTF16ToString": true,
		"UTF16PtrFromString": true, "GetDiskFreeSpaceEx": true, "VOLUME_NAME_GUID": true, "FILE_ATTRIBUTE_REPARSE_POINT": true},
}

// sysByFile é a exceção da remoção só de pasta: estes nomes valem SÓ no arquivo citado.
var sysByFile = map[string]map[string]map[string]bool{
	"rmdir_unix.go": {"golang.org/x/sys/unix": {"Unlinkat": true, "AT_REMOVEDIR": true}},
	"rmdir_windows.go": {"golang.org/x/sys/windows": {"CreateFile": true, "CloseHandle": true, "DELETE": true, "FILE_READ_ATTRIBUTES": true,
		"FILE_SHARE_READ": true, "FILE_SHARE_WRITE": true, "FILE_SHARE_DELETE": true, "OPEN_EXISTING": true, "FILE_FLAG_BACKUP_SEMANTICS": true,
		"FILE_FLAG_OPEN_REPARSE_POINT": true, "GetFileInformationByHandle": true, "ByHandleFileInformation": true,
		"FILE_ATTRIBUTE_DIRECTORY": true, "FILE_ATTRIBUTE_READONLY": true, "SetFileInformationByHandle": true, "FileDispositionInfo": true,
		"FileDispositionInfoEx":   true,
		"ERROR_INVALID_PARAMETER": true, "ERROR_INVALID_FUNCTION": true, "ERROR_NOT_SUPPORTED": true, "ERROR_ACCESS_DENIED": true}},
}

func sysNameOK(file, path, name string) bool {
	return sysAllowed[path][name] || sysByFile[file][path][name] || errnoName.MatchString(name)
}

// folderUnlinkat diz se a chamada é <unix>.Unlinkat(fd, nome, <unix>.AT_REMOVEDIR), com o mesmo pacote nos dois.
func folderUnlinkat(c *ast.CallExpr, se *ast.SelectorExpr, sysNames map[string]string) bool {
	id, ok := se.X.(*ast.Ident)
	if !ok || se.Sel.Name != "Unlinkat" || sysNames[id.Name] != "golang.org/x/sys/unix" || len(c.Args) != 3 {
		return false
	}
	flag, ok := c.Args[2].(*ast.SelectorExpr)
	if !ok || flag.Sel.Name != "AT_REMOVEDIR" {
		return false
	}
	pkg, ok := flag.X.(*ast.Ident)
	return ok && pkg.Name == id.Name
}

// sourceViolations devolve o que um arquivo do pacote faz fora do contrato. Os campos `v.Mount` (não é chamada) são livres;
// Mount() chamado é o mount(2) e fica proibido. `Remove` só em apagar.go e nunca com o receptor os/syscall/unix.
func sourceViolations(name, src string) []string {
	var out []string
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		return []string{name + ": não compila: " + err.Error()}
	}
	sysNames := map[string]string{} // nome local do import -> caminho (syscall, x/sys)
	osNames := map[string]bool{"os": true}
	execNames := map[string]bool{}
	for _, im := range f.Imports {
		p := strings.Trim(im.Path.Value, `"`)
		local := p[strings.LastIndex(p, "/")+1:]
		if im.Name != nil {
			local = im.Name.Name
		}
		switch {
		case local == ".":
			out = append(out, name+": import com ponto de "+p+" esconde o que é chamado")
			continue
		case p == "C":
			out = append(out, name+": import \"C\" é proibido")
			continue
		case !allowedImports[p]:
			out = append(out, name+" importa "+p+", fora da lista permitida")
			continue
		}
		if _, sys := sysAllowed[p]; sys {
			sysNames[local] = p
		}
		if p == "os" {
			osNames[local] = true
		}
		if p == execPath {
			execNames[local] = true
		}
	}
	calls := map[*ast.SelectorExpr]bool{}
	// Unlinkat só na chamada direta unix.Unlinkat(fd, nome, unix.AT_REMOVEDIR): qualquer outro uso do nome (guardado em
	// variável, passado adiante, entre parênteses, outro flag) é violação.
	folderOnly := map[*ast.SelectorExpr]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if se, ok := c.Fun.(*ast.SelectorExpr); ok {
				calls[se] = true
				if folderUnlinkat(c, se, sysNames) {
					folderOnly[se] = true
				}
			}
		}
		return true
	})
	ast.Inspect(f, func(n ast.Node) bool {
		out = append(out, commandViolations(name, n, execNames)...)
		se, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := se.X.(*ast.Ident); ok {
			if path, sys := sysNames[id.Name]; sys {
				if !sysNameOK(name, path, se.Sel.Name) {
					out = append(out, fmt.Sprintf("%s: %s.%s fora da lista permitida de %s", name, id.Name, se.Sel.Name, path))
				} else if se.Sel.Name == "Unlinkat" && !folderOnly[se] {
					out = append(out, name+": Unlinkat só na chamada direta com unix.AT_REMOVEDIR (remove só pasta)")
				}
				return true
			}
		}
		if !bannedMethods[se.Sel.Name] {
			return true
		}
		if se.Sel.Name == "Mount" && !calls[se] {
			return true // campo Volume.Mount
		}
		if se.Sel.Name == "Remove" {
			if name != removeFile {
				out = append(out, fmt.Sprintf("%s: Remove só é permitido em %s", name, removeFile))
			} else if id, ok := se.X.(*ast.Ident); ok && (osNames[id.Name] || id.Name == "syscall" || id.Name == "unix") {
				out = append(out, fmt.Sprintf("%s: %s.Remove é proibido: só o Remove do *os.Root", name, id.Name))
			}
			return true
		}
		out = append(out, fmt.Sprintf("%s: %s escreve no disco ou abre processo", name, se.Sel.Name))
		return true
	})
	return out
}

// commandViolations confere, no pacote inteiro, o que vai ao runner: `.run(ctx, cmd, ...)` só com os comandos da lista, `.Run`
// só pelo exec.ReadOnlyRunner, `LookPath` só de lsblk e literal exec.Cmd sem comando de fora nem Elevate.
func commandViolations(name string, n ast.Node, execNames map[string]bool) []string {
	switch x := n.(type) {
	// Sem resolver tipos, o que esconderia um exec.Cmd da checagem do literal é proibido: tipo próprio que o contenha (nomeado,
	// alias, slice, struct) e atribuição de Name ou Elevate depois de montado. LIMITE: não se pega escrita por ponteiro para o
	// campo (p := &c.Name; *p = ...) nem struct anônima com campo exec.Cmd inicializado sem o tipo no literal.
	case *ast.TypeSpec:
		found := false
		ast.Inspect(x.Type, func(t ast.Node) bool {
			if se, ok := t.(*ast.SelectorExpr); ok && se.Sel.Name == "Cmd" {
				if id, ok := se.X.(*ast.Ident); ok && execNames[id.Name] {
					found = true
				}
			}
			return true
		})
		if found {
			return []string{name + ": tipo próprio com exec.Cmd esconde o comando: use exec.Cmd direto"}
		}
	case *ast.AssignStmt:
		for _, l := range x.Lhs {
			if se, ok := l.(*ast.SelectorExpr); ok && (se.Sel.Name == "Name" || se.Sel.Name == "Elevate") {
				return []string{name + ": atribuição de " + se.Sel.Name + ": comando e Elevate só no literal do exec.Cmd"}
			}
		}
	case *ast.CallExpr:
		se, ok := x.Fun.(*ast.SelectorExpr)
		if !ok {
			return nil
		}
		switch se.Sel.Name {
		case "run":
			if len(x.Args) < 2 {
				return nil
			}
			if lit, ok := isStringLit(x.Args[1]); ok && allowedCmdLits[lit] {
				return nil
			}
			if id, ok := x.Args[1].(*ast.Ident); ok && allowedCmdIdents[id.Name] {
				return nil
			}
			return []string{name + ": run com comando fora da lista fechada"}
		case "Run":
			if c, ok := se.X.(*ast.CallExpr); ok {
				if f, ok := c.Fun.(*ast.SelectorExpr); ok && f.Sel.Name == "ReadOnlyRunner" {
					if id, ok := f.X.(*ast.Ident); ok && execNames[id.Name] {
						return nil
					}
				}
			}
			return []string{name + ": Run direto no runner: só pelo exec.ReadOnlyRunner"}
		case "LookPath":
			if len(x.Args) == 1 {
				if lit, ok := isStringLit(x.Args[0]); ok && lit == "lsblk" {
					return nil
				}
			}
			return []string{name + ": LookPath de comando fora da lista fechada"}
		}
	case *ast.CompositeLit:
		fillElidedTypes(x)
		se, ok := x.Type.(*ast.SelectorExpr)
		if !ok || se.Sel.Name != "Cmd" {
			return nil
		}
		if id, ok := se.X.(*ast.Ident); !ok || !execNames[id.Name] {
			return nil
		}
		var out []string
		for _, el := range x.Elts {
			kv, ok := el.(*ast.KeyValueExpr)
			if !ok {
				// campo posicional (exec.Cmd{"/bin/rm", ...}) esconde o comando e o Elevate: só por nome de campo
				return []string{name + ": exec.Cmd posicional: use nomes de campo"}
			}
			key, _ := kv.Key.(*ast.Ident)
			if key == nil {
				continue
			}
			switch key.Name {
			case "Name":
				if lit, ok := isStringLit(kv.Value); ok && allowedCmdLits[lit] {
					continue
				}
				if id, ok := kv.Value.(*ast.Ident); ok && id.Name == "name" {
					continue // o parâmetro de Deps.run, cujas chamadas são conferidas acima
				}
				out = append(out, name+": exec.Cmd com comando fora da lista fechada")
			case "Elevate":
				if id, ok := kv.Value.(*ast.Ident); !ok || id.Name != "false" {
					out = append(out, name+": exec.Cmd com Elevate")
				}
			}
		}
		return out
	}
	return nil
}

// fillElidedTypes escreve, nos elementos de um literal de slice, array ou map, o tipo que o Go deixa omitir ([]exec.Cmd{{...}},
// map[string]*exec.Cmd{"a": {...}}): o ast.Inspect visita o pai antes, então o filho já chega com tipo à checagem (e o aninhado
// recebe o dele na visita seguinte).
func fillElidedTypes(lit *ast.CompositeLit) {
	var key, elt ast.Expr
	switch t := lit.Type.(type) {
	case *ast.ArrayType:
		elt = t.Elt
	case *ast.MapType:
		key, elt = t.Key, t.Value
	default:
		return
	}
	fill := func(e, typ ast.Expr) {
		c, ok := e.(*ast.CompositeLit)
		if !ok || c.Type != nil || typ == nil {
			return
		}
		if p, ptr := typ.(*ast.StarExpr); ptr {
			typ = p.X
		}
		c.Type = typ
	}
	for _, e := range lit.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			fill(kv.Key, key)
			fill(kv.Value, elt)
			continue
		}
		fill(e, elt)
	}
}

// Nenhum arquivo do pacote (fora dos testes) escreve, apaga, renomeia, muda permissão, abre processo ou fala com a rede; só
// apagar.go chama Remove (do *os.Root) e só os rmdir_*.go usam as chamadas de remover pasta.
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
		{"Unlinkat com flag 0", "rmdir_unix.go", `package p; import "golang.org/x/sys/unix"; func f() { unix.Unlinkat(1, "a", 0) }`, 1},
		{"Unlinkat com flag em variável", "rmdir_unix.go", `package p; import "golang.org/x/sys/unix"; func f(n int) { unix.Unlinkat(1, "a", n) }`, 1},
		{"Unlinkat guardado em variável", "rmdir_unix.go", `package p; import "golang.org/x/sys/unix"; func f() { u := unix.Unlinkat; u(1, "a", 0) }`, 1},
		{"Unlinkat como valor de pacote", "rmdir_unix.go", `package p; import "golang.org/x/sys/unix"; var g = unix.Unlinkat`, 1},
		{"Unlinkat como argumento", "rmdir_unix.go", `package p; import "golang.org/x/sys/unix"; func f() { g(unix.Unlinkat) }`, 1},
		{"Unlinkat entre parênteses", "rmdir_unix.go", `package p; import "golang.org/x/sys/unix"; func f() { (unix.Unlinkat)(1, "a", 0) }`, 1},
		{"Unlinkat com AT_REMOVEDIR de outro receptor", "rmdir_unix.go", `package p; import "golang.org/x/sys/unix"; func f(x X) { unix.Unlinkat(1, "a", x.AT_REMOVEDIR) }`, 1},
		{"Unlinkat sem argumentos", "rmdir_unix.go", `package p; import "golang.org/x/sys/unix"; func f() { unix.Unlinkat() }`, 1},
		{"Unlinkat direto, só pasta", "rmdir_unix.go", `package p; import "golang.org/x/sys/unix"; func f() { unix.Unlinkat(1, "a", unix.AT_REMOVEDIR) }`, 0},
		{"Unlinkat direto com apelido", "rmdir_unix.go", `package p; import u "golang.org/x/sys/unix"; func f() { u.Unlinkat(1, "a", u.AT_REMOVEDIR) }`, 0},
		{"Unlinkat fora do rmdir", "x.go", `package p; import "golang.org/x/sys/unix"; func f() { unix.Unlinkat(1, "a", unix.AT_REMOVEDIR) }`, 2},
		{"disposition fora do rmdir", "x.go", `package p; import "golang.org/x/sys/windows"; func f() { windows.SetFileInformationByHandle(0, 4, nil, 0) }`, 1},
		{"syscall.Unlink", "x.go", `package p; import "syscall"; func f() { syscall.Unlink("a") }`, 1},
		{"syscall.Write", "x.go", `package p; import "syscall"; func f() { syscall.Write(1, nil) }`, 1},
		{"syscall.Syscall", "x.go", `package p; import "syscall"; func f() { syscall.Syscall(1, 0, 0, 0) }`, 1},
		{"syscall.RawSyscall", "x.go", `package p; import "syscall"; func f() { syscall.RawSyscall(1, 0, 0, 0) }`, 1},
		{"syscall.Exec", "x.go", `package p; import "syscall"; func f() { syscall.Exec("a", nil, nil) }`, 1},
		{"syscall.ForkExec", "x.go", `package p; import "syscall"; func f() { syscall.ForkExec("a", nil, nil) }`, 1},
		{"unix.Mkdirat", "x.go", `package p; import "golang.org/x/sys/unix"; func f() { unix.Mkdirat(0, "a", 0) }`, 1},
		{"unix.Symlinkat", "x.go", `package p; import "golang.org/x/sys/unix"; func f() { unix.Symlinkat("a", 0, "b") }`, 1},
		{"unix.Utimes", "x.go", `package p; import "golang.org/x/sys/unix"; func f() { unix.Utimes("a", nil) }`, 1},
		{"unix.Fchmodat", "x.go", `package p; import "golang.org/x/sys/unix"; func f() { unix.Fchmodat(0, "a", 0, 0) }`, 1},
		{"unix com apelido", "x.go", `package p; import u "golang.org/x/sys/unix"; func f() { u.Mkdirat(0, "a", 0) }`, 1},
		{"unix com ponto", "x.go", `package p; import . "golang.org/x/sys/unix"`, 1},
		{"windows.CreateFile", "x.go", `package p; import "golang.org/x/sys/windows"; func f() { windows.CreateFile(nil, 0, 0, nil, 0, 0, 0) }`, 1},
		{"os.StartProcess", "x.go", `package p; import "os"; func f() { os.StartProcess("a", nil, nil) }`, 1},
		{"f.Write", "x.go", `package p; func f(h H) { h.Write(nil) }`, 1},
		{"f.WriteAt", "x.go", `package p; func f(h H) { h.WriteAt(nil, 0) }`, 1},
		{"f.WriteString", "x.go", `package p; func f(h H) { h.WriteString("a") }`, 1},
		{"Pwrite", "x.go", `package p; func f(h H) { h.Pwrite(nil, 0) }`, 1},
		{"valor de método", "x.go", `package p; import "os"; var g = (*os.Root).RemoveAll`, 1},
		{"Rename", "x.go", `package p; func f(r R) { r.Rename("a", "b") }`, 1},
		{"WriteFile", "x.go", `package p; import "os"; func f() { os.WriteFile("a", nil, 0) }`, 1},
		{"mount(2)", "x.go", `package p; func f(u U) { u.Mount("a") }`, 1},
		{"import proibido", "x.go", `package p; import "os/exec"`, 1},
		{"dot-import de os", "x.go", `package p; import . "os"; func f() { Remove("a") }`, 1},
		{"apelido de os em apagar.go", removeFile, `package p; import o "os"; func f() { o.Remove("a") }`, 1},
		{"import C", "x.go", `package p; import "C"`, 1},
		{"execabs de fora", "x.go", `package p; import "golang.org/x/sys/execabs"; var _ = execabs.Command`, 1},
		{"FindProcess e Kill", "x.go", `package p; import "os"; func f() { os.FindProcess(1).Kill() }`, 2},
		{"import fora da lista", "x.go", `package p; import "archive/tar"`, 1},
		{"runner com comando fora da lista", "x.go", `package p; func f(d D) { d.run(nil, "/bin/rm", "-rf", "x") }`, 1},
		{"runner com ident fora da lista", "x.go", `package p; func f(d D) { d.run(nil, rm, "x") }`, 1},
		{"Cmd literal com comando fora da lista", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; var _ = exec.Cmd{Name: "/bin/rm"}`, 1},
		{"Cmd literal com Elevate", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; var _ = exec.Cmd{Name: name, Elevate: true}`, 1},
		{"Run direto no runner", "x.go", `package p; func f(d D) { d.Runner.Run(nil, c) }`, 1},
		{"LookPath de outro comando", "x.go", `package p; func f(d D) { d.Runner.LookPath("rm") }`, 1},
		{"runner da lista (literal)", "x.go", `package p; func f(d D) { d.run(nil, "/usr/sbin/diskutil", "info") }`, 0},
		{"runner da lista (ident)", "x.go", `package p; func f(d D) { d.run(nil, diskutil, "info"); d.run(nil, lsblk, "-J") }`, 0},
		{"Run pelo ReadOnlyRunner", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; func f(d D) { exec.ReadOnlyRunner(d.Runner).Run(nil, c) }`, 0},
		{"Remove do root em apagar.go é a exceção", removeFile, `package p; func f(r R) { r.Remove("a") }`, 0},
		{"campo Mount não é chamada", "x.go", `package p; func f(v V) string { return v.Mount }`, 0},
		{"os.CopyFS", "x.go", `package p; import "os"; func f() { os.CopyFS("a", nil) }`, 1},
		{"CopyFS com apelido", "x.go", `package p; import o "os"; func f() { o.CopyFS("a", nil) }`, 1},
		{"io.Copy", "x.go", `package p; import "io"; func f(w io.Writer, r io.Reader) { io.Copy(w, r) }`, 1},
		{"io.CopyN", "x.go", `package p; import "io"; func f(w io.Writer, r io.Reader) { io.CopyN(w, r, 1) }`, 1},
		{"WriteTo", "x.go", `package p; func f(h H, w W) { h.WriteTo(w) }`, 1},
		{"exec.Cmd posicional", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; var _ = exec.Cmd{"/bin/rm", nil}`, 1},
		{"exec.Cmd posicional de ReadOnly", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; var _ = exec.Cmd{name}`, 1},
		{"exec.Cmd com apelido posicional", "x.go", `package p; import e "github.com/PiluTech/toolkit/internal/exec"; var _ = e.Cmd{"/bin/rm"}`, 1},
		{"exec.Cmd por nome de campo", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; var _ = exec.Cmd{Name: "/usr/sbin/diskutil", ReadOnly: true}`, 0},
		{"tipo omitido em slice", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; var _ = []exec.Cmd{{Name: "/bin/rm"}}`, 1},
		{"tipo omitido em array indexado", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; var _ = [...]exec.Cmd{0: {Name: name, Elevate: true}}`, 1},
		{"tipo omitido em slice de ponteiro", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; var _ = []*exec.Cmd{{Name: "/bin/rm"}}`, 1},
		{"tipo omitido em valor de map", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; var _ = map[string]exec.Cmd{"a": {Name: "/bin/rm"}}`, 1},
		{"tipo omitido em chave de map", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; var _ = map[exec.Cmd]int{{Name: "/bin/rm"}: 1}`, 1},
		{"tipo omitido aninhado", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; var _ = map[string][]exec.Cmd{"a": {{Name: "/bin/rm"}}}`, 1},
		{"tipo omitido posicional", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; var _ = [][]exec.Cmd{{{"/bin/rm"}}}`, 1},
		{"tipo omitido com comando da lista", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; var _ = []exec.Cmd{{Name: "/usr/sbin/diskutil", ReadOnly: true}}`, 0},
		{"tipo nomeado", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; type L []exec.Cmd`, 1},
		{"tipo alias", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; type C = exec.Cmd`, 1},
		{"tipo struct com Cmd", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; type S struct{ c *exec.Cmd }`, 1},
		{"tipo alias com apelido local", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; type C = map[string]exec.Cmd`, 1},
		{"atribuição de Name", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; func f(c exec.Cmd) { c.Name = "/bin/rm" }`, 1},
		{"atribuição de Elevate", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; func f(c exec.Cmd) { c.Elevate = true }`, 1},
		{"atribuição de ReadOnly", "x.go", `package p; import "github.com/PiluTech/toolkit/internal/exec"; func f(c exec.Cmd) { c.ReadOnly = true }`, 0},
		{"leitura", "x.go", `package p; import "os"; func f() { os.Lstat("a") }`, 0},
		{"syscall só de leitura", "x.go", `package p; import "syscall"; var _ syscall.Stat_t; var _ = syscall.EPERM; func f() { var st syscall.Statfs_t; syscall.Statfs("a", &st) }`, 0},
		{"x/sys só de leitura", "x.go", `package p; import "golang.org/x/sys/windows"; func f() { windows.GetDiskFreeSpaceEx(nil, nil, nil, nil) }`, 0},
	}
	for _, c := range cases {
		if got := sourceViolations(c.file, c.src); len(got) != c.want {
			t.Errorf("%s: %d violações (%v), esperado %d", c.name, len(got), got, c.want)
		}
	}
}

// foreignSource diz se o arquivo é código de fora do Go (assembly, C, C++, Objective-C, Fortran, SWIG, objeto .syso): o `go build` o
// compila ou liga ao pacote, e o verificador de .go não o enxerga.
func foreignSource(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".s", ".c", ".h", ".cc", ".cpp", ".cxx", ".hh", ".hpp", ".hxx", ".m", ".mm", ".f", ".f90", ".for", ".swig", ".swigcxx", ".syso", ".o", ".a", ".sx":
		return true
	}
	return false
}

func foreignViolations(names []string) []string {
	var out []string
	for _, n := range names {
		if foreignSource(n) {
			out = append(out, n+": código de fora do Go no pacote (o contrato só confere .go)")
		}
	}
	return out
}

// O pacote não tem código de fora do Go (.s, .c, .h, .syso...): o verificador só lê .go, e esses arquivos entram no build.
func TestContratoPacoteSemCodigoForaDoGo(t *testing.T) {
	var names []string
	err := filepath.WalkDir(".", func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			names = append(names, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		t.Fatal("nenhum arquivo no pacote")
	}
	for _, v := range foreignViolations(names) {
		t.Error(v)
	}
}

func TestContratoSemCodigoForaDoGoAutoteste(t *testing.T) {
	for _, c := range []struct {
		name string
		want int
	}{
		{"x_amd64.s", 1}, {"stub.c", 1}, {"stub.h", 1}, {"x.cc", 1}, {"x.cpp", 1}, {"x.m", 1}, {"x.syso", 1}, {"x.S", 1}, {"sub/x.s", 1},
		{"x.go", 0}, {"x_test.go", 0}, {"testdata/README.md", 0}, {"testdata/a.plist", 0}, {"testdata/lsblk.json", 0},
	} {
		if got := foreignViolations([]string{c.name}); len(got) != c.want {
			t.Errorf("%s: %d violações (%v), esperado %d", c.name, len(got), got, c.want)
		}
	}
}
