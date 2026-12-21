package lixeiras

import (
	"os"
	"testing"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParsePlistReal(t *testing.T) {
	d, err := ParsePlist(fixture(t, "mac/info_img_exfat.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if d.str("DeviceNode") != "/dev/disk4s1" || d.str("FilesystemType") != "exfat" || d.str("BusProtocol") != "Disk Image" {
		t.Errorf("d = %v", d)
	}
	if v, ok := d.boolean("Internal"); !ok || v {
		t.Error("Internal tem de existir e ser false")
	}
	l, err := ParsePlist(fixture(t, "mac/list_external_img.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if got := l.list("AllDisksAndPartitions"); len(got) != 1 || len(got[0].list("Partitions")) != 1 {
		t.Errorf("list = %v", l)
	}
	r, err := ParsePlist(fixture(t, "mac/info_root.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if ps := r.list("APFSPhysicalStores"); len(ps) == 0 {
		t.Errorf("root sem APFSPhysicalStores: %v", r)
	}
}

func TestParsePlistRecusa(t *testing.T) {
	for _, in := range []string{"", "<plist>", "<plist><dict><key>a</key></dict></plist>", "<plist><dict><string>x</string></dict></plist>",
		"<plist><dict><key>a</key><weird/></dict></plist>", "<plist><dict><key>a</key><integer>x</integer></dict></plist>",
		`<!DOCTYPE x [<!ENTITY e SYSTEM "file:///etc/passwd">]><plist><dict><key>a</key><string>&e;</string></dict></plist>`} {
		if _, err := ParsePlist([]byte(in)); err == nil {
			t.Errorf("deveria recusar %q", in)
		}
	}
}
