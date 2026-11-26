package acd

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

const fixture = "../../tests/fixtures/testcar/data.acd"

// realArchive is an optional local copy of a game file (never committed).
const realArchive = "../../tests/fixtures/real/abarth500/data.acd"

func TestDecryptsRealArchive(t *testing.T) {
	files, header, err := Read(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if len(header) != 0 {
		t.Fatalf("unexpected header %v", header)
	}
	eng, ok := files.Get("engine.ini")
	if !ok || !bytes.HasPrefix(eng, []byte("[HEADER]")) {
		t.Fatal("engine.ini missing or not decrypted")
	}
	lut, _ := files.Get("power.lut")
	if !strings.HasSuffix(strings.TrimSpace(string(lut)), "7750|0") {
		t.Fatal("power.lut not decrypted")
	}
	if files.Names[0] != "aero.ini" || len(files.Names) != 7 {
		t.Fatalf("unexpected order/count: %v", files.Names[:3])
	}
}

func TestRepackIsByteIdentical(t *testing.T) {
	raw, _ := os.ReadFile(fixture)
	files, header, err := Unpack(raw, "testcar")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(Pack(files, "testcar", header), raw) {
		t.Fatal("repacked archive differs")
	}
}

func TestRealArchiveRoundtrip(t *testing.T) {
	raw, err := os.ReadFile(realArchive)
	if err != nil {
		t.Skip("no local game archive in tests/fixtures/real")
	}
	files, header, err := Unpack(raw, "abarth500")
	if err != nil {
		t.Fatal(err)
	}
	eng, _ := files.Get("engine.ini")
	if !bytes.HasPrefix(eng, []byte("[HEADER]")) || !bytes.Equal(Pack(files, "abarth500", header), raw) {
		t.Fatal("real archive did not round-trip")
	}
}

func TestRoundtripWithV2Header(t *testing.T) {
	header := []byte{0xA9, 0xFB, 0xFF, 0xFF, 1, 0, 0, 0} // -1111, 1
	files := NewFiles()
	files.Set("a.ini", []byte("[X]\nA=1\n"))
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	files.Set("b.lut", all)
	got, gotHeader, err := Unpack(Pack(files, "Some_Car", header), "some_car")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(files) || !bytes.Equal(gotHeader, header) {
		t.Fatal("roundtrip mismatch")
	}
}

func TestCorruptArchive(t *testing.T) {
	if _, _, err := Unpack([]byte("\xff\xff\x00\x00abc"), "car"); err == nil {
		t.Fatal("expected error")
	}
}

func TestKeyMatchesPythonImplementation(t *testing.T) {
	// Reference values from actuner/acd.py create_key, which decrypts real archives.
	cases := map[string]string{
		"abarth500":                         "7-248-6-221-246-250-21-49",
		"acra_citroen_saxo_vts_fase2_s1600": "137-116-224-91-70-39-24-49",
		"ks_ferrari_488_gt3":                "152-97-206-86-220-92-8-52",
		"A":                                 "97-0-0-131-66-101-171-171",
		"ab":                                "195-158-0-33-66-101-171-99",
		"zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz": "200-202-238-53-138-123-49-123",
		"ñandú_car": "179-166-92-193-22-169-61-115",
	}
	for name, want := range cases {
		if got := CreateKey(name); got != want {
			t.Errorf("CreateKey(%q) = %s, want %s", name, got, want)
		}
	}
}
