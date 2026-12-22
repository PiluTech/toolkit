package lixeiras

import "github.com/PiluTech/toolkit/internal/diagfmt"

// Textos para as telas (a TUI): as mesmas frases da CLI, exportadas para não haver duas versões. Tudo que sai daqui é do toolkit;
// o que veio do disco (nome, rótulo, mensagem de erro) a tela ainda passa por textsafe.

// RefusalText é o motivo, em frase, de um volume não ser candidato.
func RefusalText(r Refusal, l diagfmt.Lang) string { return refusalText(r, l) }

// NoteText é a nota (limite honesto) de código code.
func NoteText(code string, l diagfmt.Lang) string { return noteText(code, l) }

// CategoryText é "lixeira", "resto de sistema" ou "só mostrar".
func CategoryText(c Category, l diagfmt.Lang) string { return categoryText(c, l) }

// OriginText é o sistema que criou a pasta ("Windows", "macOS", "Linux").
func OriginText(o Origin) string { return originText(o) }

// WhyText é a frase de um código de Entry.Why.
func WhyText(why string, l diagfmt.Lang) string { return whyText(why, l) }

// VolumeName é "rótulo (ponto de montagem)" já limpo.
func VolumeName(v Volume) string { return volumeName(v) }
