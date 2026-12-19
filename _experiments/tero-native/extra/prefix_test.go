//go:build (arm64 || amd64) && !race

package codec

import (
	"bytes"
	"encoding/binary"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Each destination reserves exactly its payload. Unused scratch must be
// zero even when the next element is too large or the input is truncated.
func TestStringPrefixSafety(t *testing.T) {
	for _, width := range []int{0, 1, 31, 32, 33, 62, 63, 64, 65, 129, 2048} {
		for _, where := range []int{0, 7, 16, 17, 33, 80} {
			for _, remaining := range []int{0, 1, 32, 63, 64, 65, 113, 2048, 2247, 4080} {
				prefix := bytes.Repeat([]byte{0x52}, defaultSlabSize-remaining)
				end := bytes.Repeat([]byte{0x69}, 89)
				raw := append(append(bytes.Clone(prefix), make([]byte, remaining)...), end...)
				s := noscanSlab{buf: raw[:defaultSlabSize:defaultSlabSize], pos: len(prefix)}
				names := make([]string, where)
				for i := range names {
					names[i] = "abcd"
					if i%5 == 0 {
						names[i] = strings.Repeat("x", width)
					}
					if i%6 == 4 {
						names[i] = ""
					}
				}
				msg := stringRunWire(names...)
				total := len(msg)
				msg = binary.BigEndian.AppendUint32(msg, 2049)
				msg = append(msg, bytes.Repeat([]byte("z"), 2050)...)
				dst := make([]string, where+20)
				dst[where] = "untouched"
				consumed, done := fillStringPrefix(msg, dst, &s)
				require.Equal(t, total, consumed)
				require.Equal(t, where, done)
				require.Equal(t, "untouched", dst[where])
				require.Equal(t, prefix, raw[:len(prefix)])
				require.Equal(t, end, raw[defaultSlabSize:])
				require.True(t, bytes.Equal(s.buf[s.pos:], make([]byte, len(s.buf)-s.pos)))
				for i := range msg {
					msg[i] = 0xcc
				}
				if where == 80 && remaining == 113 {
					runtime.GC()
				}
				require.Equal(t, names, dst[:where])
			}
		}
	}
	wire := stringRunWire(strings.Repeat("t", 31), strings.Repeat("x", 64), "", "", "z")
	for i := 0; i <= len(wire); i++ {
		s := noscanSlab{buf: make([]byte, defaultSlabSize)}
		dst := make([]string, 25)
		n, count := fillStringPrefix(wire[:i], dst, &s)
		require.LessOrEqual(t, n, i)
		require.Equal(t, []int{0, 35, 103, 107, 111, 116}[count], n)
		require.True(t, bytes.Equal(s.buf[s.pos:], make([]byte, len(s.buf)-s.pos)))
	}
}
