package lixeiras

import "io/fs"

// deviceOf devolve o dispositivo (st_dev) de uma entrada e se ele é conhecido. Os falsos dos testes implementam Device().
func deviceOf(fi fs.FileInfo) (uint64, bool) {
	if fi == nil {
		return 0, false
	}
	if d, ok := fi.Sys().(interface{ Device() uint64 }); ok {
		return d.Device(), true
	}
	return sysDevice(fi)
}

// isReparse diz se a entrada é um ponto de reanálise do Windows (junção, ponto de montagem, link, OneDrive...). Os falsos
// dos testes implementam IsReparsePoint().
func isReparse(fi fs.FileInfo) bool {
	if r, ok := fi.Sys().(interface{ IsReparsePoint() bool }); ok {
		return r.IsReparsePoint()
	}
	return sysReparse(fi)
}
