//go:build (amd64 || arm64) && !race

package codec

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	freflect "github.com/cloudwego/frugal/internal/reflect"
	"github.com/stretchr/testify/require"
)

type stockTableList struct {
	Rows []map[string]string `frugal:"1,required,list<map<string:string>>"`
}

// Verify every error boundary and compare against the ordinary Go reader.
// Use independent key storage, holes, different lengths and repeated keys
// in different rows, including mutations between sizing and writing.
func TestStockRows(t *testing.T) {
	grown := make(map[string]string, 64)
	grown["a"] = "one"
	grown["b"] = "two"
	rows := []map[string]string{
		{"": "", "x": "z"}, {"": "changed", "x": "x"},
		{"ab": "", "1234": "xyz"}, {"1234": "q", "ab": "longer"},
		{}, {"one": "only"}, {"a": "", "b": "", "c": ""}, grown,
		{"four": "a", "seven!!": "abc"}, {"abc": "b", "field": "\x00"},
		{strings.Repeat("y", 65): "odd", "odd": "very"},
	}
	for i := 0; i < 25; i++ {
		rows = append(rows, map[string]string{fmt.Sprintf("%04d", i): "unchanged", "cat": fmt.Sprint(i)})
	}
	rows = append(rows, map[string]string{"\xff": "\xfe", "\x00\x01": "z"})
	item := stockTableList{Rows: rows}
	check := func() {
		t.Helper()
		size := EncodedSize(&item)
		count, err := EncodeObject(nil, nil, &item)
		require.NoError(t, err)
		require.Equal(t, size, count)
		bounds := []int{8}
		n := 8
		for _, m := range rows {
			n += 6
			for k, v := range m {
				n += 8 + len(k) + len(v)
			}
			bounds = append(bounds, n)
		}
		require.Equal(t, n+1, size)
		for cut := 0; cut < size; cut++ {
			buf := bytes.Repeat([]byte{0x8c}, size+19)
			at, e := EncodeObject(buf[:cut], nil, &item)
			require.ErrorIs(t, e, errNoMem)
			if cut >= 8 {
				want := 8
				for _, b := range bounds {
					if b <= cut {
						want = b
					}
				}
				require.Equal(t, want, at, cut)
			}
			require.Equal(t, bytes.Repeat([]byte{0x8c}, len(buf)-cut), buf[cut:], cut)
		}
		for _, capacity := range []int{0, 1, 7, 23, size / 3, size - 1, size, size + 9} {
			dst := make([]byte, 4, 4+capacity)
			copy(dst, "head")
			b, e := AppendObject(dst, &item)
			require.NoError(t, e)
			require.Equal(t, "head", string(b[:4]))
			require.Equal(t, size+4, len(b))
			var decoded stockTableList
			used, e := freflect.Decode(b[4:], &decoded)
			require.NoError(t, e)
			require.Equal(t, size, used)
			require.Equal(t, item, decoded)
		}
	}
	check()
	prior := EncodedSize(&item)
	delete(rows[2], "ab")
	rows[2]["xy"] = "updated"
	delete(grown, "a")
	grown["new"] = "much longer value"
	require.NotEqual(t, prior, EncodedSize(&item))
	check()
}
