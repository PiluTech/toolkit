package lixeiras

import "testing"

// Sem o SID da própria conta, a lixeira dela nunca vem marcada e nada acusaria.
func TestSystemSIDNoWindows(t *testing.T) {
	if s := systemSID(); !sidName(s) {
		t.Fatalf("systemSID = %q", s)
	}
}
