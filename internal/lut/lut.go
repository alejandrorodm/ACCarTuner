// Package lut reads and writes Assetto Corsa .lut/.rto tables: one x|y pair per line.
package lut

import (
	"math"
	"strconv"
	"strings"

	"accartuner/internal/ini"
)

// Point is one x|y pair.
type Point [2]float64

// Parse reads x|y pairs, ignoring comments and malformed lines.
func Parse(text string) []Point {
	var pts []Point
	for _, line := range ini.SplitLines(text) {
		line = strings.TrimSpace(strings.SplitN(line, ";", 2)[0])
		x, y, ok := strings.Cut(line, "|")
		if !ok {
			continue
		}
		xv, okx := ini.ParseNumber(x)
		yv, oky := ini.ParseNumber(y)
		if okx && oky {
			pts = append(pts, Point{xv, yv})
		}
	}
	return pts
}

func num(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return strconv.FormatInt(int64(v), 10)
	}
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(v, 'f', 4, 64), "0"), ".")
}

// Format writes points as x|y lines.
func Format(pts []Point) string {
	var b strings.Builder
	for _, p := range pts {
		b.WriteString(num(p[0]) + "|" + num(p[1]) + "\n")
	}
	return b.String()
}
