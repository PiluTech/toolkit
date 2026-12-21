package lixeiras

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Dict é um dicionário de plist XML (a saída de `diskutil ... -plist`).
type Dict map[string]any

// maxPlist limita o que o parser aceita (a saída do diskutil de uma máquina cheia tem poucas centenas de KiB).
const maxPlist = 8 << 20

// ParsePlist lê um plist XML (dict, array, string, integer, real, true, false, date, data) sem executar nada: é só
// texto. Qualquer outra coisa, profundidade absurda ou tamanho acima do limite é erro.
func ParsePlist(b []byte) (Dict, error) {
	if len(b) > maxPlist {
		return nil, errors.New("plist grande demais")
	}
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = true
	dec.Entity = nil // sem entidades externas
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("plist sem dict: %w", err)
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "dict" {
			v, err := readValue(dec, se, 0)
			if err != nil {
				return nil, err
			}
			return v.(Dict), nil
		}
	}
}

func readValue(dec *xml.Decoder, se xml.StartElement, depth int) (any, error) {
	if depth > 32 {
		return nil, errors.New("plist profundo demais")
	}
	switch se.Name.Local {
	case "dict":
		d := Dict{}
		var key string
		haveKey := false
		for {
			tok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "key" {
					s, err := text(dec)
					if err != nil {
						return nil, err
					}
					key, haveKey = s, true
					continue
				}
				v, err := readValue(dec, t, depth+1)
				if err != nil {
					return nil, err
				}
				if !haveKey {
					return nil, errors.New("plist: valor sem chave")
				}
				d[key] = v
				haveKey = false
			case xml.EndElement:
				if haveKey {
					return nil, errors.New("plist: chave sem valor")
				}
				return d, nil
			}
		}
	case "array":
		var a []any
		for {
			tok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				v, err := readValue(dec, t, depth+1)
				if err != nil {
					return nil, err
				}
				a = append(a, v)
			case xml.EndElement:
				return a, nil
			}
		}
	case "string", "date", "data":
		return text(dec)
	case "integer":
		s, err := text(dec)
		if err != nil {
			return nil, err
		}
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("plist: inteiro inválido: %w", err)
		}
		return n, nil
	case "real":
		s, err := text(dec)
		if err != nil {
			return nil, err
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return nil, fmt.Errorf("plist: real inválido: %w", err)
		}
		return f, nil
	case "true", "false":
		if err := dec.Skip(); err != nil {
			return nil, err
		}
		return se.Name.Local == "true", nil
	}
	return nil, fmt.Errorf("plist: elemento %q não suportado", se.Name.Local)
}

// text lê o texto até o fim do elemento corrente.
func text(dec *xml.Decoder) (string, error) {
	var b strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return "", io.ErrUnexpectedEOF
			}
			return "", err
		}
		switch t := tok.(type) {
		case xml.CharData:
			b.Write(t)
		case xml.EndElement:
			return b.String(), nil
		case xml.StartElement:
			return "", errors.New("plist: elemento dentro de texto")
		}
	}
}

// Helpers de leitura tolerante: o que falta vira o valor zero (quem decide é o chamador, e na dúvida recusa).

func (d Dict) str(k string) string { s, _ := d[k].(string); return s }

func (d Dict) boolean(k string) (v, present bool) {
	v, present = d[k].(bool)
	return
}

func (d Dict) list(k string) []Dict {
	a, _ := d[k].([]any)
	out := make([]Dict, 0, len(a))
	for _, x := range a {
		if m, ok := x.(Dict); ok {
			out = append(out, m)
		}
	}
	return out
}
