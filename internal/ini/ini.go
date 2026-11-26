// Package ini is a minimal, format-preserving editor for Assetto Corsa INI
// files. Edits touch only the value part of a line, so comments, ordering and
// whitespace of untouched lines survive byte for byte. Text is handled as raw
// bytes, so any encoding round-trips.
package ini

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

var (
	sectionRe = regexp.MustCompile(`^\s*\[([^\]]+)\]`)
	keyRe     = regexp.MustCompile(`^(\s*)([^=;\[\s][^=;]*?)(\s*=\s*)([^;\r\n]*?)(\s*(?:;.*)?)(\r?\n?)$`)
)

// Doc is an editable INI document.
type Doc struct{ Lines []string }

// Parse splits text into lines, keeping line endings.
func Parse(text string) *Doc { return &Doc{Lines: SplitLines(text)} }

// SplitLines splits on \n, \r\n and lone \r, keeping the endings.
func SplitLines(text string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\n':
			lines = append(lines, text[start:i+1])
			start = i + 1
		case '\r':
			if i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
			lines = append(lines, text[start:i+1])
			start = i + 1
		}
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines
}

func (d *Doc) String() string { return strings.Join(d.Lines, "") }

type entry struct {
	idx     int
	section string
	key     string // "" for a section header line
	m       []string
}

func (d *Doc) entries() []entry {
	var out []entry
	section, inSection := "", false
	for idx, line := range d.Lines {
		if m := sectionRe.FindStringSubmatch(line); m != nil {
			section, inSection = strings.ToUpper(strings.TrimSpace(m[1])), true
			out = append(out, entry{idx: idx, section: section})
			continue
		}
		if !inSection {
			continue
		}
		if m := keyRe.FindStringSubmatch(line); m != nil {
			out = append(out, entry{idx, section, strings.ToUpper(strings.TrimSpace(m[2])), m})
		}
	}
	return out
}

// Sections lists section names (upper case) in file order.
func (d *Doc) Sections() []string {
	var out []string
	for _, e := range d.entries() {
		if e.key == "" {
			out = append(out, e.section)
		}
	}
	return out
}

// Get returns the trimmed value of section/key.
func (d *Doc) Get(section, key string) (string, bool) {
	section, key = strings.ToUpper(section), strings.ToUpper(key)
	for _, e := range d.entries() {
		if e.key != "" && e.section == section && e.key == key {
			return strings.TrimSpace(e.m[4]), true
		}
	}
	return "", false
}

// GetFloat parses the first comma-separated part of a value as a number.
func (d *Doc) GetFloat(section, key string) (float64, bool) {
	raw, ok := d.Get(section, key)
	if !ok {
		return 0, false
	}
	return ParseNumber(strings.Split(raw, ",")[0])
}

// ParseNumber parses a decimal number like Python's float(): surrounding
// whitespace allowed; NaN, infinity and hex forms are accepted as Python does.
func ParseNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(s, "xX_") {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// Set writes a value. A new key goes after `after` when given and present,
// otherwise at the end of its section; a new section is appended.
func (d *Doc) Set(section, key, value, after string) {
	section, key, after = strings.ToUpper(section), strings.ToUpper(key), strings.ToUpper(after)
	last, anchor := -1, -1
	for _, e := range d.entries() {
		if e.section != section {
			continue
		}
		last = e.idx
		if e.key == "" {
			continue
		}
		if after != "" && e.key == after {
			anchor = e.idx
		}
		if e.key == key {
			m := e.m
			d.Lines[e.idx] = m[1] + m[2] + m[3] + value + m[5] + m[6]
			return
		}
	}
	nl := d.newline()
	if last < 0 {
		if n := len(d.Lines); n > 0 && !hasEOL(d.Lines[n-1]) {
			d.Lines[n-1] += nl
		}
		d.Lines = append(d.Lines, nl, "["+section+"]"+nl, key+"="+value+nl)
		return
	}
	target := last
	if anchor >= 0 {
		target = anchor
	}
	if !hasEOL(d.Lines[target]) {
		d.Lines[target] += nl
	}
	d.Lines = append(d.Lines[:target+1], append([]string{key + "=" + value + nl}, d.Lines[target+1:]...)...)
}

// Remove deletes the first section/key line.
func (d *Doc) Remove(section, key string) {
	section, key = strings.ToUpper(section), strings.ToUpper(key)
	for _, e := range d.entries() {
		if e.key != "" && e.section == section && e.key == key {
			d.Lines = append(d.Lines[:e.idx], d.Lines[e.idx+1:]...)
			return
		}
	}
}

func (d *Doc) newline() string {
	for _, l := range d.Lines {
		if strings.HasSuffix(l, "\r\n") {
			return "\r\n"
		}
	}
	return "\n"
}

func hasEOL(s string) bool { return strings.HasSuffix(s, "\n") || strings.HasSuffix(s, "\r") }

// FormatNumber writes integers without decimals and other values with up to
// six decimals, trailing zeros removed.
func FormatNumber(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return strconv.FormatInt(int64(v), 10)
	}
	s := strings.TrimRight(strings.TrimRight(strconv.FormatFloat(v, 'f', 6, 64), "0"), ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}
