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
    try { $v = $p | Get-Volume -ErrorAction Stop } catch { $v = $null }
    $path = ''
    if ($v) { $path = [string]$v.Path }
    $serial = ''
    if ($path -and $ser.ContainsKey($path)) { $serial = $ser[$path] }
    [pscustomobject]@{
      Disk = [int]$d.Number; Bus = [string]$d.BusType; DiskRO = [bool]$d.IsReadOnly; PartRO = [bool]$p.IsReadOnly
      PartSystem = [bool]($p.IsSystem -or $p.IsBoot); Letter = [string]$p.DriveLetter; Paths = @($p.AccessPaths | ForEach-Object { [string]$_ })
      FS = $(if ($v) { [string]$v.FileSystem } else { '' }); Label = $(if ($v) { [string]$v.FileSystemLabel } else { '' })
      DriveType = $(if ($v) { [string]$v.DriveType } else { '' }); VolumePath = $path; Serial = $serial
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
	Letter     string   `json:"Letter"`
	Paths      []string `json:"Paths"`
	FS         string   `json:"FS"`
	Label      string   `json:"Label"`
	DriveType  string   `json:"DriveType"`
	VolumePath string   `json:"VolumePath"`
	Serial     string   `json:"Serial"`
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
		if !strings.EqualFold(p.Bus, "USB") || p.FS == "" && p.VolumePath == "" {
			continue // só discos USB, e só partição que tem volume (nada de reservada)
		}
		v := Volume{Label: p.Label, FS: strings.ToLower(p.FS), Device: p.VolumePath, Disk: "PhysicalDrive" + strconv.Itoa(p.Disk), Bus: strings.ToUpper(p.Bus), Serial: strings.ToUpper(p.Serial), CaseFold: FoldFS(p.FS), ReadOnly: p.PartRO || p.DiskRO, UUID: p.VolumePath}
		switch {
		case p.Letter != "":
			v.Mount = strings.ToUpper(p.Letter) + `:\`
		default:
			for _, a := range p.Paths {
				if a != "" && !strings.HasPrefix(a, `\\?\`) {
					v.Mount = a
					break
				}
			}
		}
		v.Mounted = v.Mount != ""
		switch {
		case !v.Mounted:
			v.refuse(RefNotMounted, "não tem letra nem pasta de montagem: o toolkit nunca monta nem lê um volume que o sistema não montou")
		case sysDisk[p.Disk] || p.PartSystem || (doc.SystemDrive != "" && strings.EqualFold(strings.TrimSuffix(v.Mount, `\`), doc.SystemDrive)):
			v.refuse(RefSameDisk, "está no mesmo disco físico que o sistema")
		case len(doc.Sys) == 0:
			v.refuse(RefUnknown, "não deu para identificar o disco do sistema")
		case strings.EqualFold(p.DriveType, "Network") || strings.EqualFold(p.DriveType, "CD-ROM") || strings.EqualFold(p.DriveType, "RAM Disk"):
			v.refuse(RefNetwork, "não é um disco local removível ou fixo")
		case p.Serial == "" || p.VolumePath == "":
			v.refuse(RefIdentity, "não deu para ler o número de série do volume")
		default:
			v.Eligible = true
		}
		out = append(out, v)
	}
	return out, nil
}
