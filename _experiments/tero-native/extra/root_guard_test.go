//go:build (amd64 || arm64) && !race

package codec

import (
	"fmt"
	"reflect"
	"runtime"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
)

// A value with cap == len == 1 may keep a much larger backing array
// alive. An individual pointer may keep an entire []T alive as well.
func TestReuseRowsDropHiddenStorage(t *testing.T) {
	input := leafI32Group{Rows: map[int32][]*leafRow{7: {{42, "v", 3}}}}
	wire := rowWire(t, &input)
	var dst leafI32Group
	d := NewReusableDecoder()
	for _, start := range []int{0, 1, 3, 7, 8, 29, 62, 63, 127} {
		for i := 0; i < start; i++ {
			_, err := d.DecodeObject(wire, &dst)
			require.NoError(t, err)
		}
		backing := make([]leafRow, 8192)
		pointers := make([]*leafRow, len(backing))
		pointers[0] = &backing[4096]
		pointers[4097] = &backing[8191]
		backing[8191].Text = "tail"
		dst.Rows = map[int32][]*leafRow{7: pointers[:1:1]}
		for i := 0; i < rowMapRenewalPeriod; i++ {
			n, err := d.DecodeObject(wire, &dst)
			require.NoError(t, err)
			require.Equal(t, len(wire), n)
			require.Equal(t, input, dst)
		}
		require.NotSame(t, &backing[4096], dst.Rows[7][0])
		require.False(t, unsafe.SliceData(pointers) == unsafe.SliceData(dst.Rows[7]))
		require.Same(t, &backing[8191], pointers[4097])
		require.Equal(t, "tail", backing[8191].Text)
	}
	runtime.KeepAlive(dst)
}

func TestReuseRowsInterleave(t *testing.T) {
	src := rowReuseMaps{Tables: map[int32][]map[string]string{2: {{"x": "1", "y": "2"}}}}
	wire := rowWire(t, &src)
	for _, width := range []int{1, 2, 8, 64, 65, 67, 128, 131} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			dst := make([]rowReuseMaps, width)
			old := make([]map[string]string, width)
			buffers := make([][]map[string]string, width)
			d := NewReusableDecoder()
			for i := range dst {
				old[i] = make(map[string]string, 512)
				old[i]["x"] = "old"
				backing := make([]map[string]string, 256)
				backing[0] = old[i]
				backing[255] = map[string]string{"tail": "intact"}
				buffers[i] = backing
				dst[i].Tables = map[int32][]map[string]string{2: backing[:1:1]}
			}
			for k := 0; k < rowMapRenewalPeriod; k++ {
				for i := range dst {
					n, err := d.DecodeObject(wire, &dst[i])
					if err != nil || n != len(wire) || len(dst[i].Tables[2]) != 1 || dst[i].Tables[2][0]["x"] != "1" || dst[i].Tables[2][0]["y"] != "2" {
						t.Fatalf("target %d pass %d failed at %d: %v", i, k, n, err)
					}
				}
			}
			for i := range dst {
				row := dst[i].Tables[2]
				require.False(t, unsafe.SliceData(row) == unsafe.SliceData(buffers[i]))
				require.NotEqual(t, reflect.ValueOf(old[i]).Pointer(), reflect.ValueOf(row[0]).Pointer())
				require.Equal(t, "intact", buffers[i][255]["tail"])
			}
			runtime.KeepAlive(old)
		})
	}
}

func TestReuseRowsRootSlot(t *testing.T) {
	d := NewReusableDecoder()
	dst := new(rowReuseMaps)
	s := &d.stash
	s.nextGen()
	addr := unsafe.Pointer(dst)
	h := (uintptr(addr) >> 4) ^ (uintptr(addr) >> 13)
	slot := &s.seen[h&(seenTableSize-1)]
	slot.ptr, slot.gen, slot.rowPhase = uintptr(addr)^1, 1, 7
	s.nextGen()
	s.markRoot(addr)
	require.True(t, s.renewStorage(addr))
	require.False(t, s.markSeen(addr))
	require.Equal(t, uint8(1), slot.rowPhase)
	s.gen = ^uint32(0)
	s.nextGen()
	s.markRoot(addr)
	require.Equal(t, uint8(1), slot.rowPhase)
	require.False(t, s.renewStorage(addr))
	runtime.KeepAlive(dst)
}
