package lut

import (
	"reflect"
	"testing"
)

func TestRoundtrip(t *testing.T) {
	pts := Parse("0|10\n; c\n1000|20.5 ; x\nbad\n")
	if !reflect.DeepEqual(pts, []Point{{0, 10}, {1000, 20.5}}) {
		t.Fatalf("got %v", pts)
	}
	if got := Format(pts); got != "0|10\n1000|20.5\n" {
		t.Fatalf("got %q", got)
	}
}
