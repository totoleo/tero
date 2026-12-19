//go:build (arm64 || amd64) && !race

package codec

import (
	"bytes"
	"fmt"
	"math/rand"
	"runtime"
	"strings"
	"testing"

	freflect "github.com/cloudwego/frugal/internal/reflect"
	"github.com/stretchr/testify/require"
)

type foldBox struct {
	H    int32                         `frugal:"1,default,i32"`
	Rows map[int32][]map[string]string `frugal:"2,default,map<i32:list<map<string:string>>>"`
	T    int16                         `frugal:"5,default,i16"`
}

func TestGroupFold(t *testing.T) {
	r := rand.New(rand.NewSource(81821))
	check := func(row map[int32][]map[string]string, exhaustive bool) {
		t.Helper()
		obj := foldBox{4, row, -9}
		golden, err := freflect.Append(nil, &obj)
		require.NoError(t, err)
		var expected foldBox
		used, err := freflect.Decode(golden, &expected)
		require.NoError(t, err)
		require.Equal(t, len(golden), used)
		require.Equal(t, len(golden), EncodedSize(&obj))
		size, err := EncodeObject(nil, nil, &obj)
		require.NoError(t, err)
		require.Equal(t, len(golden), size)
		buf := make([]byte, size+16)
		for i := 0; i <= size; i++ {
			if !exhaustive && i > 32 && i < size-10 {
				i = size - 10
			}
			for k := i; k < len(buf); k++ {
				buf[k] = 0xd3
			}
			written, err := EncodeObject(buf[:i], nil, &obj)
			require.LessOrEqual(t, written, i)
			require.True(t, bytes.Equal(buf[i:], bytes.Repeat([]byte{0xd3}, len(buf)-i)))
			if i < size {
				require.ErrorIs(t, err, errNoMem)
				continue
			}
			require.NoError(t, err)
			require.Equal(t, size, written)
			var got foldBox
			used, err := freflect.Decode(buf[:size], &got)
			require.NoError(t, err)
			require.Equal(t, size, used)
			require.Equal(t, expected, got)
		}
	}
	check(nil, true)
	check(map[int32][]map[string]string{}, true)
	m := map[string]string{"a": "b", "c": "d"}
	x := map[int32][]map[string]string{-2: nil, -1: {}, 0: {nil, {}, m}, 1: {m}}
	check(x, true)
	m["e"] = "f"
	delete(m, "a")
	check(x, true)
	m["e"] = strings.Repeat("o", 1<<16)
	check(x, false)
	for j := 0; j < 60; j++ {
		y := make(map[int32][]map[string]string)
		for i := 0; i < r.Intn(18); i++ {
			count := r.Intn(5)
			list := make([]map[string]string, count)
			for k := range list {
				n := r.Intn(12)
				table := make(map[string]string, r.Intn(33))
				for h := 0; h < n; h++ {
					table[fmt.Sprint(h)] = strings.Repeat(string([]byte{byte(r.Intn(256))}), r.Intn(80))
				}
				if n > 4 && i%2 == 0 {
					delete(table, "1")
					delete(table, "2")
				}
				list[k] = table
			}
			y[int32(i-7)] = list
		}
		if j%12 == 0 {
			runtime.GC()
		}
		check(y, false)
	}
}
