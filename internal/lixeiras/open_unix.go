//go:build !windows

package lixeiras

import "os"

func samePath(a, b string) bool { return a == b }

// checkIdentity compara o st_dev da raiz ABERTA com o dispositivo anunciado. Dev desconhecido (0) = recusa.
func checkIdentity(root *os.Root, v Volume) error {
	fi, err := root.Stat(".")
	if err != nil {
		return err
	}
	dev, ok := sysDevice(fi)
	if !ok || v.Dev == 0 || dev != v.Dev {
		return ErrIdentity
	}
	return nil
}
