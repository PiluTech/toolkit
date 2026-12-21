package lixeiras

import "testing"

// Contrato da lista fechada (docs/lixeiras.md): cada nome da raiz do volume, o que ele é, de que sistema vem, se vem
// marcado e se PODE ser apagado. "Nunca apagar" é propriedade da classificação (Deletable=false), não da tela: o núcleo
// que apaga (PR 2) recusa por ela.
func TestClassifyListaFechada(t *testing.T) {
	cases := []struct {
		name     string
		cat      Category
		origin   Origin
		marked   bool
		deletes  bool
		wantDir  bool
		fold     bool
		matchLow bool // o nome em minúsculas também casa quando fold
	}{
		{"$RECYCLE.BIN", CatTrash, OriginWindows, true, true, true, true, true},
		{"RECYCLER", CatTrash, OriginWindows, true, true, true, true, true},
		{"RECYCLED", CatTrash, OriginWindows, true, true, true, true, true},
		{".Trashes", CatTrash, OriginMac, true, true, true, true, true},
		{".Trash-1000", CatTrash, OriginLinux, true, true, true, false, false},
		{".Trash-0", CatTrash, OriginLinux, true, true, true, false, false},
		{".Trash", CatTrash, OriginLinux, true, true, true, false, false},
		{".Spotlight-V100", CatLeftover, OriginMac, false, true, true, true, true},
		{".fseventsd", CatLeftover, OriginMac, false, true, true, true, true},
		{".TemporaryItems", CatLeftover, OriginMac, false, true, true, true, true},
		{".DS_Store", CatLeftover, OriginMac, false, true, false, true, true},
		{"._foto.jpg", CatLeftover, OriginMac, false, true, false, true, false},
		{".DocumentRevisions-V100", CatShowOnly, OriginMac, false, false, true, true, true},
		{"System Volume Information", CatShowOnly, OriginWindows, false, false, true, true, true},
		{"lost+found", CatShowOnly, OriginLinux, false, false, true, false, false},
		{"FOUND.000", CatShowOnly, OriginWindows, false, false, true, true, true},
		{"FOUND.123", CatShowOnly, OriginWindows, false, false, true, true, true},
	}
	for _, c := range cases {
		s, ok := Classify(c.name, c.fold)
		if !ok {
			t.Errorf("%q deveria estar na lista fechada", c.name)
			continue
		}
		if s.Category != c.cat || s.Origin != c.origin || s.DefaultMarked != c.marked || s.Deletable != c.deletes || s.WantDir != c.wantDir {
			t.Errorf("%q = %+v", c.name, s)
		}
		if s.Category != CatTrash && s.DefaultMarked {
			t.Errorf("%q: só lixeira vem marcada", c.name)
		}
		if s.Category == CatShowOnly && (s.Deletable || s.DefaultMarked) {
			t.Errorf("%q: só mostrar nunca apaga nem marca", c.name)
		}
	}
}

func TestClassifyRecusaForaDaLista(t *testing.T) {
	for _, n := range []string{
		"", ".", "..", "Documentos", "trash", ".Trash-", ".Trash-abc", ".Trash-1000x", ".Trash-1 000", ".Trash-١٢٣", // dígito não ASCII
		"FOUND.", "FOUND.00", "FOUND.0000", "FOUND.00a", "FOUND.-01", "._", ".trashes ", " .Trashes", "$RECYCLE.BIN/", "$RECYCLE.BIN\x00",
		"System Volume Information ", "lost+found/", "x/.Trashes", `..\$RECYCLE.BIN`, ".DS_Store/x",
	} {
		if s, ok := Classify(n, true); ok {
			t.Errorf("%q não pode casar (casou %+v)", n, s)
		}
		if s, ok := Classify(n, false); ok {
			t.Errorf("%q não pode casar sem fold (casou %+v)", n, s)
		}
	}
}

// Onde o sistema de arquivos distingue maiúsculas (ext4...), só o nome exato casa; onde não distingue (FAT, NTFS, APFS),
// casa sem diferença de maiúsculas, mas SÓ ASCII: o ſ (U+017F) e o K de Kelvin (U+212A) dobram para 's' e 'k' no Unicode
// e jamais podem casar.
func TestClassifyMaiusculas(t *testing.T) {
	if _, ok := Classify("$recycle.bin", true); !ok {
		t.Error("FAT/NTFS: $recycle.bin é a mesma pasta")
	}
	if _, ok := Classify("$recycle.bin", false); ok {
		t.Error("ext4: $recycle.bin é OUTRA pasta, não casa")
	}
	if _, ok := Classify("$RECYCLE.BIN", false); !ok {
		t.Error("ext4: o nome exato casa")
	}
	if _, ok := Classify(".Trash-1000", true); !ok {
		t.Error(".Trash-1000 com fold casa")
	}
	if _, ok := Classify(".TRASH-1000", true); !ok {
		t.Error(".TRASH-1000 com fold casa")
	}
	if _, ok := Classify(".TRASH-1000", false); ok {
		t.Error(".TRASH-1000 sem fold não casa")
	}
	for _, n := range []string{".Tra\u017fhes", "$RECYCLE.BIN\u212a", "lo\u017ft+found", "FOUND.\u0660\u0660\u0660", ".DS_\u017ftore"} {
		if s, ok := Classify(n, true); ok {
			t.Errorf("%q casou %+v: o fold tem de ser só ASCII", n, s)
		}
	}
}

// `._*` só vale na raiz (o chamador só olha a raiz) e é arquivo. Nome com bytes inválidos casa (o resto é livre), mas a
// exibição é escapada: o nome cru fica em Entry.Raw.
func TestClassifyAppleDouble(t *testing.T) {
	for _, n := range []string{"._a", "._.Trashes", "._\xff\xfe", "._ nome com espaço", "._\x1b[31m"} {
		s, ok := Classify(n, true)
		if !ok || s.Category != CatLeftover || s.WantDir || s.DefaultMarked {
			t.Errorf("%q = %+v %v", n, s, ok)
		}
	}
	// "._" sozinho não é AppleDouble
	if _, ok := Classify("._", true); ok {
		t.Error(`"._" sozinho não casa`)
	}
}

func TestFoldFS(t *testing.T) {
	for fs, want := range map[string]bool{
		"ntfs": true, "NTFS": true, "exfat": true, "vfat": true, "msdos": true, "fat32": true, "FAT": true, "hfs": true, "hfsplus": true,
		"apfs": true, "refs": true, "udf": true, "ext4": false, "btrfs": false, "xfs": false, "f2fs": false, "": false, "zfs": false,
		"apfs-case-sensitive": false, "hfsx": false,
	} {
		if got := FoldFS(fs); got != want {
			t.Errorf("FoldFS(%q) = %v, quer %v", fs, got, want)
		}
	}
}
