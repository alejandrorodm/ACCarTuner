// Package acd reads and writes Assetto Corsa data.acd archives.
//
// The archive is a flat list of entries: int32 name length, name, int32 size,
// then size 32-bit little-endian words, each holding one encrypted byte. The
// key is derived from the car folder name.
package acd

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const v2Marker = -1111

// Error reports a malformed archive.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

// Files is an ordered set of archive entries.
type Files struct {
	Names []string
	Data  map[string][]byte
}

// NewFiles returns an empty file set.
func NewFiles() *Files { return &Files{Data: map[string][]byte{}} }

// Get returns a file's bytes and whether it exists.
func (f *Files) Get(name string) ([]byte, bool) {
	b, ok := f.Data[name]
	return b, ok
}

// Set stores a file, appending new names at the end.
func (f *Files) Set(name string, data []byte) {
	if _, ok := f.Data[name]; !ok {
		f.Names = append(f.Names, name)
	}
	f.Data[name] = data
}

// Clone returns a shallow copy that can be modified independently.
func (f *Files) Clone() *Files {
	c := &Files{Names: append([]string(nil), f.Names...), Data: make(map[string][]byte, len(f.Data))}
	for k, v := range f.Data {
		c.Data[k] = v
	}
	return c
}

// Equal reports whether both sets hold the same names, order and bytes.
func (f *Files) Equal(o *Files) bool {
	if len(f.Names) != len(o.Names) {
		return false
	}
	for i, n := range f.Names {
		if o.Names[i] != n || string(f.Data[n]) != string(o.Data[n]) {
			return false
		}
	}
	return true
}

// CreateKey derives the archive key from the car folder name, emulating the
// 32-bit integer arithmetic of the original C# implementation.
func CreateKey(carFolderName string) string {
	s := []int32{}
	for _, r := range strings.ToLower(carFolderName) {
		s = append(s, int32(r))
	}
	n := len(s)

	var k0 int32
	for _, c := range s {
		k0 += c
	}

	var k1 int32
	for i := 0; i < n-1; i += 2 {
		k1 *= s[i]
		k1 -= s[i+1]
	}

	var k2 int32
	for i := 1; i < n-3; i += 3 {
		k2 *= s[i]
		k2 /= s[i+1] + 27 // Go truncates toward zero, like C#
		k2 += -27 - s[i-1]
	}

	var k3 int32 = 5763
	for i := 1; i < n; i++ {
		k3 -= s[i]
	}

	var k4 int32 = 66
	for i := 1; i < n-4; i += 4 {
		k4 = (s[i]+15)*k4*(s[i-1]+15) + 22
	}

	var k5 int32 = 101
	for i := 0; i < n-2; i += 2 {
		k5 -= s[i]
	}

	var k6 int32 = 171
	for i := 0; i < n-2; i += 2 {
		k6 %= s[i] // sign follows the dividend, like C#
	}

	var k7 int32 = 171
	for i := 0; i < n-1; i++ {
		k7 /= s[i]
		k7 += s[i+1]
	}

	parts := make([]string, 0, 8)
	for _, k := range []int32{k0, k1, k2, k3, k4, k5, k6, k7} {
		parts = append(parts, strconv.Itoa(int(uint32(k)&0xFF)))
	}
	return strings.Join(parts, "-")
}

func crypt(data []byte, key string, sign int) []byte {
	out := make([]byte, len(data))
	for i, b := range data {
		out[i] = byte(int(b) + sign*int(key[i%len(key)]))
	}
	return out
}

// Unpack decodes an archive, returning its files in archive order and the
// optional version header bytes.
func Unpack(raw []byte, carFolderName string) (*Files, []byte, error) {
	key := CreateKey(carFolderName)
	pos := 0
	var header []byte
	if len(raw) >= 8 && int32(binary.LittleEndian.Uint32(raw)) == v2Marker {
		header = append([]byte(nil), raw[:8]...)
		pos = 8
	}
	readI32 := func() (int, error) {
		if pos+4 > len(raw) {
			return 0, &Error{fmt.Sprintf("archivo truncado en la posición %d", pos)}
		}
		v := int(int32(binary.LittleEndian.Uint32(raw[pos:])))
		pos += 4
		return v, nil
	}

	files := NewFiles()
	for pos < len(raw) {
		nameLen, err := readI32()
		if err != nil {
			return nil, nil, err
		}
		if nameLen <= 0 || nameLen >= 1024 || pos+nameLen > len(raw) {
			return nil, nil, &Error{fmt.Sprintf("longitud de nombre no válida (%d) en la posición %d", nameLen, pos-4)}
		}
		name := string(raw[pos : pos+nameLen])
		pos += nameLen
		size, err := readI32()
		if err != nil {
			return nil, nil, err
		}
		if size < 0 || pos+size*4 > len(raw) {
			return nil, nil, &Error{fmt.Sprintf("tamaño no válido (%d) para %q", size, name)}
		}
		enc := make([]byte, size)
		for i := range enc {
			enc[i] = raw[pos+i*4]
		}
		pos += size * 4
		files.Set(name, crypt(enc, key, -1))
	}
	return files, header, nil
}

// Pack encodes files into an archive.
func Pack(files *Files, carFolderName string, header []byte) []byte {
	key := CreateKey(carFolderName)
	out := append([]byte(nil), header...)
	var buf [4]byte
	for _, name := range files.Names {
		data := files.Data[name]
		binary.LittleEndian.PutUint32(buf[:], uint32(len(name)))
		out = append(out, buf[:]...)
		out = append(out, name...)
		binary.LittleEndian.PutUint32(buf[:], uint32(len(data)))
		out = append(out, buf[:]...)
		for _, b := range crypt(data, key, +1) {
			out = append(out, b, 0, 0, 0)
		}
	}
	return out
}

// Read decodes the archive at path; the key comes from its parent folder.
func Read(path string) (*Files, []byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	return Unpack(raw, filepath.Base(filepath.Dir(path)))
}

// Write encodes files to path; the key comes from its parent folder.
func Write(path string, files *Files, header []byte) error {
	return os.WriteFile(path, Pack(files, filepath.Base(filepath.Dir(path)), header), 0o644)
}
