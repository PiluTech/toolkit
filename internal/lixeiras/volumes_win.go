package lixeiras

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/PiluTech/toolkit/internal/exec"
	"github.com/PiluTech/toolkit/internal/platform"
	"github.com/PiluTech/toolkit/internal/recipes"
	"github.com/PiluTech/toolkit/internal/textsafe"
)

// winScript lista as partições com a ligação disco -> volume. SÓ Get-*, texto fixo, ASCII, sem aspas duplas (contrato em
// contrato_test.go). A saída é um JSON único.
const winScript = `[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$ErrorActionPreference = 'Stop'
$sys = @(Get-Partition | Where-Object { $_.IsSystem -or $_.IsBoot } | ForEach-Object { $_.DiskNumber })
$ser = @{}
Get-CimInstance -ClassName Win32_Volume | ForEach-Object { if ($_.DeviceID) { $ser[[string]$_.DeviceID] = ('{0:X8}' -f [uint32]$_.SerialNumber) } }
$parts = @(Get-Disk | ForEach-Object {
  $d = $_
  Get-Partition -DiskNumber $d.Number -ErrorAction SilentlyContinue | ForEach-Object {
    $p = $_
    $v = $null
    $err = $false
    try { $v = $p | Get-Volume -ErrorAction Stop } catch { $v = $null; $err = $true }
    $path = ''
    if ($v) { $path = [string]$v.Path }
    $serial = ''
    if ($path -and $ser.ContainsKey($path)) { $serial = $ser[$path] }
    [pscustomobject]@{
      Disk = [int]$d.Number; Bus = [string]$d.BusType; DiskRO = [bool]$d.IsReadOnly; PartRO = [bool]$p.IsReadOnly
      PartSystem = [bool]($p.IsSystem -or $p.IsBoot); PartType = [string]$p.Type; GptType = [string]$p.GptType; Letter = [string]$p.DriveLetter; Paths = @($p.AccessPaths | ForEach-Object { [string]$_ })
      FS = $(if ($v) { [string]$v.FileSystem } else { '' }); Label = $(if ($v) { [string]$v.FileSystemLabel } else { '' })
      DriveType = $(if ($v) { [string]$v.DriveType } else { '' }); VolumePath = $path; Serial = $serial; VolErr = $err
    }
  }
})
[pscustomobject]@{ Sys = @($sys); SystemDrive = [string]$env:SystemDrive; Parts = $parts } | ConvertTo-Json -Depth 5 -Compress`

type winPart struct {
	Disk       int      `json:"Disk"`
	Bus        string   `json:"Bus"`
	DiskRO     bool     `json:"DiskRO"`
	PartRO     bool     `json:"PartRO"`
	PartSystem bool     `json:"PartSystem"`
	PartType   string   `json:"PartType"`
	GptType    string   `json:"GptType"`
	Letter     string   `json:"Letter"`
	Paths      []string `json:"Paths"`
	FS         string   `json:"FS"`
	Label      string   `json:"Label"`
	DriveType  string   `json:"DriveType"`
	VolumePath string   `json:"VolumePath"`
	Serial     string   `json:"Serial"`
	VolErr     bool     `json:"VolErr"` // o Get-Volume falhou nesta partição
}

// winList tolera o ConvertTo-Json do PowerShell 5.1, que devolve um objeto onde há um elemento só.
type winList[T any] []T

func (l *winList[T]) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == "" {
		return nil
	}
	if strings.HasPrefix(s, "[") {
		var a []T
		if err := json.Unmarshal(b, &a); err != nil {
			return err
		}
		*l = a
		return nil
	}
	var one T
	if err := json.Unmarshal(b, &one); err != nil {
		return err
	}
	*l = []T{one}
	return nil
}

func winCmd() exec.Cmd {
	c, _ := recipes.BuildCmd(&recipes.Action{PowerShell: winScript}, platform.Windows, cmdTimeout*2, false, true)
	return c
}

func listWindows(ctx context.Context, d Deps) ([]Volume, error) {
	c := winCmd()
	c.ReadOnly = true
	res, err := exec.ReadOnlyRunner(d.Runner).Run(ctx, c)
	if err != nil {
		return nil, errors.New("PowerShell: " + textsafe.Line(err.Error()))
	}
	if res.ExitCode != 0 {
		return nil, errors.New("PowerShell saiu com erro: " + textsafe.Line(string(res.Stderr)))
	}
	var doc struct {
		Sys         winList[int]     `json:"Sys"`
		SystemDrive string           `json:"SystemDrive"`
		Parts       winList[winPart] `json:"Parts"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(string(res.Stdout), "\ufeff")), &doc); err != nil {
		return nil, errors.New("PowerShell: saída ilegível: " + textsafe.Line(err.Error()))
	}
	sysDisk := map[int]bool{}
	for _, n := range doc.Sys {
		sysDisk[n] = true
	}
	var out []Volume
	for _, p := range doc.Parts {
		// só discos USB, e só partição que tem volume (nada de reservada); a que tem letra ou pasta mas cujo Get-Volume falhou
		// aparece recusada, para não parecer que o disco saiu
		failed := p.VolErr && winMount(p) != ""
		if !strings.EqualFold(p.Bus, "USB") || p.FS == "" && p.VolumePath == "" && !failed {
			continue
		}
		v := Volume{Label: p.Label, FS: strings.ToLower(p.FS), Device: p.VolumePath, Disk: "PhysicalDrive" + strconv.Itoa(p.Disk), Bus: strings.ToUpper(p.Bus), Serial: strings.ToUpper(p.Serial), CaseFold: FoldFS(p.FS), ReadOnly: p.PartRO || p.DiskRO, UUID: volumeGUID(p.VolumePath)}
		v.Mount = winMount(p)
		v.Mounted = v.Mount != ""
		switch {
		case failed:
			v.refuse(RefUnknown, "o Get-Volume falhou nesta partição")
			v.queryFailed = true
		case isServicePartition(p):
			v.refuse(RefPartition, "partição EFI, de recuperação ou reservada do Windows: não é de dados")
		case !v.Mounted:
			v.refuse(RefNotMounted, "não tem letra nem pasta de montagem: o toolkit nunca monta nem lê um volume que o sistema não montou")
		case sysDisk[p.Disk] || p.PartSystem || (doc.SystemDrive != "" && strings.EqualFold(strings.TrimSuffix(v.Mount, `\`), doc.SystemDrive)):
			v.refuse(RefSameDisk, "está no mesmo disco físico que o sistema")
		case len(doc.Sys) == 0:
			v.refuse(RefUnknown, "não deu para identificar o disco do sistema")
		case strings.EqualFold(p.DriveType, "Network") || strings.EqualFold(p.DriveType, "CD-ROM") || strings.EqualFold(p.DriveType, "RAM Disk"):
			v.refuse(RefNetwork, "não é um disco local removível ou fixo")
		case p.Serial == "" || v.UUID == "":
			v.refuse(RefIdentity, "não deu para ler o GUID e o número de série do volume")
		default:
			v.Eligible = true
		}
		out = append(out, v)
	}
	return out, nil
}

// winMount é a letra ou, sem ela, a primeira pasta de montagem da partição ("" = não montada).
func winMount(p winPart) string {
	if p.Letter != "" {
		return strings.ToUpper(p.Letter) + `:\`
	}
	for _, a := range p.Paths {
		if a != "" && !strings.HasPrefix(a, `\\?\`) {
			return a
		}
	}
	return ""
}

// servicePartTypes: Get-Partition .Type de partição que nunca guarda dados (System = EFI, Reserved = MSR, Recovery) e os
// GUIDs de tipo GPT equivalentes.
var servicePartTypes = map[string]bool{"system": true, "reserved": true, "recovery": true}
var serviceGptTypes = map[string]bool{
	"{c12a7328-f81f-11d2-ba4b-00a0c93ec93b}": true, "{de94bba4-06d1-4d40-a16a-bfd50179d6ac}": true, "{e3c9e316-0b5c-4db8-817d-f92df00215ae}": true,
}

func isServicePartition(p winPart) bool {
	return servicePartTypes[strings.ToLower(strings.TrimSpace(p.PartType))] || serviceGptTypes[strings.ToLower(strings.TrimSpace(p.GptType))]
}

// volumeGUID tira o GUID de `\\?\Volume{GUID}\` (a identidade do volume; o serial de 32 bits sozinho se repete). Fora desse
// formato devolve vazio, e o volume é recusado.
func volumeGUID(p string) string {
	const pre, suf = `\\?\Volume{`, `}\`
	if !strings.HasPrefix(p, pre) || !strings.HasSuffix(p, suf) {
		return ""
	}
	g := strings.ToLower(p[len(pre) : len(p)-len(suf)])
	if len(g) != 36 {
		return ""
	}
	for i, c := range g {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return ""
			}
		case (c < '0' || c > '9') && (c < 'a' || c > 'f'):
			return ""
		}
	}
	return g
}
