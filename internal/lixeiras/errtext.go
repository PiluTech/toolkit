package lixeiras

import "github.com/PiluTech/toolkit/internal/textsafe"

// errText limpa a mensagem de erro do sistema (pode trazer nome vindo do disco) antes de ela ir para a tela ou o JSON.
func errText(err error) string { return textsafe.Line(err.Error()) }
