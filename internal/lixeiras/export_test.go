package lixeiras

import (
	"os"
	"strconv"
	"sync/atomic"
	"time"
)

// AllowImages só existe nos testes (arquivo _test): deixa a listagem aceitar a imagem de disco que o PRÓPRIO teste criou. Não há
// flag, variável de ambiente nem campo exportado para isso no código de produção.
func AllowImages(d Deps) Deps { d.allowImages = true; return d }

// SlowRemove só existe nos testes: cada Remove espera delay antes de apagar e o sexto grava o pid do processo em marker, para o
// teste de SIGTERM saber que o apagar já está no meio (e ter tempo de mandar o sinal).
func SlowRemove(d Deps, delay time.Duration, marker string) Deps {
	var n atomic.Int32
	d.remove = func(r *os.Root, name string, dir bool) error {
		if n.Add(1) == 6 {
			_ = os.WriteFile(marker, []byte(strconv.Itoa(os.Getpid())), 0o600)
		}
		time.Sleep(delay)
		return removeReal(r, name, dir)
	}
	return d
}
