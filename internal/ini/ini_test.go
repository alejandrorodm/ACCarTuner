package ini

import "testing"

const text = "[A]\nX=1\t\t; comment\nY=2\n\n[B]\nZ=3\n"

func TestSetKeepsCommentAndUntouchedLines(t *testing.T) {
	d := Parse(text)
	d.Set("a", "x", "5", "")
	if got, want := d.String(), "[A]\nX=5\t\t; comment\nY=2\n\n[B]\nZ=3\n"; got != want {
		t.Fatalf("got %q", got)
	}
}

func TestSetAddsMissingKeyAndSection(t *testing.T) {
	d := Parse(text)
	d.Set("A", "W", "1.5", "")
	d.Set("C", "Q", "RWD", "")
	if v, _ := d.Get("A", "W"); v != "1.5" {
		t.Fatalf("W=%q", v)
	}
	if v, _ := d.Get("C", "Q"); v != "RWD" {
		t.Fatalf("Q=%q", v)
	}
	if got := d.String(); got != "[A]\nX=1\t\t; comment\nY=2\nW=1.5\n\n[B]\nZ=3\n\n[C]\nQ=RWD\n" {
		t.Fatalf("got %q", got)
	}
}

func TestSetAfterAnchor(t *testing.T) {
	d := Parse(text)
	d.Set("A", "N", "7", "X")
	if got := d.String(); got != "[A]\nX=1\t\t; comment\nN=7\nY=2\n\n[B]\nZ=3\n" {
		t.Fatalf("got %q", got)
	}
}

func TestRemoveAndCRLF(t *testing.T) {
	d := Parse("[A]\r\nX=1\r\nY=2\r\n")
	d.Remove("A", "Y")
	d.Set("A", "Z", "3", "")
	if got := d.String(); got != "[A]\r\nX=1\r\nZ=3\r\n" {
		t.Fatalf("got %q", got)
	}
}

func TestGetFloatAndFormat(t *testing.T) {
	d := Parse("[B]\nINERTIA=1.6,1.50,4.0 ; c\nBAD=abc\n")
	if v, ok := d.GetFloat("B", "INERTIA"); !ok || v != 1.6 {
		t.Fatalf("got %v %v", v, ok)
	}
	if _, ok := d.GetFloat("B", "BAD"); ok {
		t.Fatal("BAD should not parse")
	}
	for in, want := range map[float64]string{7000: "7000", 1.5: "1.5", 0.0000015: "0.000002", -0.0: "0", 3.353: "3.353"} {
		if got := FormatNumber(in); got != want {
			t.Errorf("FormatNumber(%v)=%q want %q", in, got, want)
		}
	}
}
