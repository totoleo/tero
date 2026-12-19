//go:build (amd64 || arm64) && !race

package codec

import (
	"bytes"
	"strings"
	"testing"

	freflect "github.com/cloudwego/frugal/internal/reflect"
	"github.com/stretchr/testify/require"
)

func TestShortKeyRoundTrip(t *testing.T) {
	check := func(x *foldBox) {
		t.Helper()
		n := EncodedSize(x)
		for _, size := range []int{n, n + 65} {
			buf := bytes.Repeat([]byte{0xbc}, size+4)
			count, err := EncodeObject(buf[:size], nil, x)
			require.NoError(t, err)
			require.Equal(t, n, count)
			require.Equal(t, bytes.Repeat([]byte{0xbc}, size+4-n), buf[n:])
			var out foldBox
			count, err = freflect.Decode(buf[:n], &out)
			require.NoError(t, err)
			require.Equal(t, n, count)
			require.Equal(t, x, &out)
		}
	}
	for a := 0; a <= 34; a++ {
		for b := 0; b <= 34; b++ {
			k, l := strings.Repeat("a", a), strings.Repeat("\x00", b)
			v, w := strings.Repeat("\xff", (a*3+b)%32), strings.Repeat("z", (a+b*5)%37)
			m := map[string]string{k: v, l: w}
			other := map[string]string{k: w, l: v}
			obj := foldBox{9, map[int32][]map[string]string{2: {m, other, m, {"other": "1", "": "2"}, other}}, -1}
			check(&obj)
			delete(m, l)
			m["\xff"] = ""
			m[k] = "updated"
			check(&obj)
		}
	}
	for a := 0; a < 19; a++ {
		for b := 0; b < 19; b++ {
			k, v := strings.Repeat("k", a), strings.Repeat("\xff", b)
			buf := bytes.Repeat([]byte{0xaa}, 32+a+b)
			for cut := 0; cut < 8+a+b; cut++ {
				n, err := writeStringEntry(buf[:cut], 0, k, v)
				require.ErrorIs(t, err, errNoMem)
				require.Zero(t, n)
				require.Equal(t, bytes.Repeat([]byte{0xaa}, len(buf)), buf)
			}
		}
	}
}
