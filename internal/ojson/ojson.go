// Package ojson is a small JSON model that keeps object key order and number
// literals, so rewritten files stay close to the original. Parsing accepts raw
// control characters inside strings, which many hand-edited AC files contain.
package ojson

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

type Kind int

const (
	Null Kind = iota
	Bool
	Number
	String
	Array
	Object
)

// Value is any JSON value.
type Value struct {
	Kind Kind
	Bool bool
	Num  string // number literal as written
	Str  string
	Arr  []*Value
	Obj  []Member
}

// Member is one key/value pair of an object.
type Member struct {
	Key string
	Val *Value
}

func Str(s string) *Value       { return &Value{Kind: String, Str: s} }
func Int(i int64) *Value        { return &Value{Kind: Number, Num: strconv.FormatInt(i, 10)} }
func Arr(v ...*Value) *Value    { return &Value{Kind: Array, Arr: v} }
func NewObject() *Value         { return &Value{Kind: Object} }
func (v *Value) IsObject() bool { return v != nil && v.Kind == Object }

// Get returns the first value for key, or nil.
func (v *Value) Get(key string) *Value {
	if !v.IsObject() {
		return nil
	}
	for _, m := range v.Obj {
		if m.Key == key {
			return m.Val
		}
	}
	return nil
}

// Set replaces the first value for key in place, or appends it.
func (v *Value) Set(key string, val *Value) {
	for i := range v.Obj {
		if v.Obj[i].Key == key {
			v.Obj[i].Val = val
			return
		}
	}
	v.Obj = append(v.Obj, Member{key, val})
}

// SyntaxError reports invalid JSON.
type SyntaxError struct{ Offset int }

func (e *SyntaxError) Error() string {
	return fmt.Sprintf("JSON no válido en la posición %d", e.Offset)
}

type parser struct {
	s   string
	pos int
}

// Parse reads a single JSON value.
func Parse(s string) (*Value, error) {
	p := &parser{s: s}
	v, err := p.value()
	if err != nil {
		return nil, err
	}
	p.ws()
	if p.pos != len(p.s) {
		return nil, &SyntaxError{p.pos}
	}
	return v, nil
}

func (p *parser) ws() {
	for p.pos < len(p.s) && strings.IndexByte(" \t\r\n", p.s[p.pos]) >= 0 {
		p.pos++
	}
}

func (p *parser) fail() error { return &SyntaxError{p.pos} }

func (p *parser) value() (*Value, error) {
	p.ws()
	if p.pos >= len(p.s) {
		return nil, p.fail()
	}
	switch c := p.s[p.pos]; {
	case c == '{':
		return p.object()
	case c == '[':
		return p.array()
	case c == '"':
		s, err := p.str()
		return &Value{Kind: String, Str: s}, err
	case strings.HasPrefix(p.s[p.pos:], "true"):
		p.pos += 4
		return &Value{Kind: Bool, Bool: true}, nil
	case strings.HasPrefix(p.s[p.pos:], "false"):
		p.pos += 5
		return &Value{Kind: Bool}, nil
	case strings.HasPrefix(p.s[p.pos:], "null"):
		p.pos += 4
		return &Value{Kind: Null}, nil
	case c == '-' || (c >= '0' && c <= '9'):
		return p.number()
	}
	return nil, p.fail()
}

func (p *parser) object() (*Value, error) {
	p.pos++
	v := NewObject()
	p.ws()
	if p.pos < len(p.s) && p.s[p.pos] == '}' {
		p.pos++
		return v, nil
	}
	for {
		p.ws()
		if p.pos >= len(p.s) || p.s[p.pos] != '"' {
			return nil, p.fail()
		}
		key, err := p.str()
		if err != nil {
			return nil, err
		}
		p.ws()
		if p.pos >= len(p.s) || p.s[p.pos] != ':' {
			return nil, p.fail()
		}
		p.pos++
		val, err := p.value()
		if err != nil {
			return nil, err
		}
		v.Set(key, val) // duplicate keys: last value wins, first position kept
		p.ws()
		if p.pos >= len(p.s) {
			return nil, p.fail()
		}
		if p.s[p.pos] == ',' {
			p.pos++
			continue
		}
		if p.s[p.pos] == '}' {
			p.pos++
			return v, nil
		}
		return nil, p.fail()
	}
}

func (p *parser) array() (*Value, error) {
	p.pos++
	v := &Value{Kind: Array, Arr: []*Value{}}
	p.ws()
	if p.pos < len(p.s) && p.s[p.pos] == ']' {
		p.pos++
		return v, nil
	}
	for {
		item, err := p.value()
		if err != nil {
			return nil, err
		}
		v.Arr = append(v.Arr, item)
		p.ws()
		if p.pos >= len(p.s) {
			return nil, p.fail()
		}
		if p.s[p.pos] == ',' {
			p.pos++
			continue
		}
		if p.s[p.pos] == ']' {
			p.pos++
			return v, nil
		}
		return nil, p.fail()
	}
}

func (p *parser) number() (*Value, error) {
	start := p.pos
	if p.s[p.pos] == '-' {
		p.pos++
	}
	digits := func() int {
		n := 0
		for p.pos < len(p.s) && p.s[p.pos] >= '0' && p.s[p.pos] <= '9' {
			p.pos++
			n++
		}
		return n
	}
	if digits() == 0 {
		return nil, p.fail()
	}
	if p.pos < len(p.s) && p.s[p.pos] == '.' {
		p.pos++
		if digits() == 0 {
			return nil, p.fail()
		}
	}
	if p.pos < len(p.s) && (p.s[p.pos] == 'e' || p.s[p.pos] == 'E') {
		p.pos++
		if p.pos < len(p.s) && (p.s[p.pos] == '+' || p.s[p.pos] == '-') {
			p.pos++
		}
		if digits() == 0 {
			return nil, p.fail()
		}
	}
	return &Value{Kind: Number, Num: p.s[start:p.pos]}, nil
}

func (p *parser) str() (string, error) {
	p.pos++ // opening quote
	var b strings.Builder
	for p.pos < len(p.s) {
		c := p.s[p.pos]
		switch {
		case c == '"':
			p.pos++
			return b.String(), nil
		case c == '\\':
			if p.pos+1 >= len(p.s) {
				return "", p.fail()
			}
			esc := p.s[p.pos+1]
			p.pos += 2
			switch esc {
			case '"', '\\', '/':
				b.WriteByte(esc)
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'u':
				r, ok := p.hex4()
				if !ok {
					return "", p.fail()
				}
				if r >= 0xD800 && r < 0xDC00 && strings.HasPrefix(p.s[p.pos:], `\u`) {
					save := p.pos
					p.pos += 2
					if lo, ok := p.hex4(); ok && lo >= 0xDC00 && lo < 0xE000 {
						r = 0x10000 + (r-0xD800)<<10 + (lo - 0xDC00)
					} else {
						p.pos = save
					}
				}
				b.WriteRune(r)
			default:
				return "", p.fail()
			}
		default:
			b.WriteByte(c) // raw control characters are tolerated
			p.pos++
		}
	}
	return "", p.fail()
}

func (p *parser) hex4() (rune, bool) {
	if p.pos+4 > len(p.s) {
		return 0, false
	}
	v, err := strconv.ParseUint(p.s[p.pos:p.pos+4], 16, 32)
	if err != nil {
		return 0, false
	}
	p.pos += 4
	return rune(v), true
}

// Marshal writes v. With indent "", output is compact; otherwise it matches
// Python's json.dumps(indent=..., ensure_ascii=False).
func Marshal(v *Value, indent string) string {
	var b strings.Builder
	write(&b, v, indent, 0)
	return b.String()
}

func write(b *strings.Builder, v *Value, indent string, level int) {
	nl := func(l int) {
		if indent != "" {
			b.WriteByte('\n')
			b.WriteString(strings.Repeat(indent, l))
		}
	}
	switch v.Kind {
	case Null:
		b.WriteString("null")
	case Bool:
		b.WriteString(strconv.FormatBool(v.Bool))
	case Number:
		b.WriteString(v.Num)
	case String:
		quote(b, v.Str)
	case Array:
		if len(v.Arr) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, item := range v.Arr {
			if i > 0 {
				b.WriteByte(',')
				if indent == "" {
					b.WriteByte(' ')
				}
			}
			nl(level + 1)
			write(b, item, indent, level+1)
		}
		nl(level)
		b.WriteByte(']')
	case Object:
		if len(v.Obj) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, m := range v.Obj {
			if i > 0 {
				b.WriteByte(',')
				if indent == "" {
					b.WriteByte(' ')
				}
			}
			nl(level + 1)
			quote(b, m.Key)
			b.WriteString(": ")
			write(b, m.Val, indent, level+1)
		}
		nl(level)
		b.WriteByte('}')
	}
}

func quote(b *strings.Builder, s string) {
	b.WriteByte('"')
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20:
			fmt.Fprintf(b, `\u%04x`, r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	b.WriteByte('"')
}
