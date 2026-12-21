//go:build windows

package lixeiras

import "errors"

func statRdev(string) (uint64, error) { return 0, errors.New("sem st_rdev no Windows") }
