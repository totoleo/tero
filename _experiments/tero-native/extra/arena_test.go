//go:build (arm64 || amd64) && !race

package codec

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"runtime"
	"testing"
	"time"
)

type benchLargeFrame struct {
	Payload []byte `frugal:"1,default,binary"`
}

func TestArenaSpikes(t *testing.T) {
	wire := func(n int, token byte) []byte {
		b := make([]byte, 8+n)
		b[0], b[2] = 11, 1
		binary.BigEndian.PutUint32(b[3:], uint32(n))
		for i := 0; i < n; i++ {
			b[7+i] = token
		}
		return b
	}
	huge := wire(128<<10, 'z')
	cases := [][2]int{{0, 96}, {16, 96}, {64, 96}, {65, 96}, {96, 96}, {128, 96}, {256, 96}, {257, 96}, {512, 96}, {1024, 96},
		{0, 6000}, {65, 6000}, {256, 6000}, {512, 6000}, {0, 24576}}
	for _, tc := range cases {
		every, size := tc[0], tc[1]
		normal := wire(size, 's')
		d := NewReusableDecoder()
		var out benchLargeFrame
		read := func(buf []byte) {
			n, e := d.DecodeObject(buf, &out)
			if n != len(buf) || e != nil || len(out.Payload) != len(buf)-8 || out.Payload[0] != buf[7] || out.Payload[len(out.Payload)-1] != buf[len(buf)-2] {
				t.Fatal(e, n, len(buf))
			}
		}
		read(huge)
		if len(d.slab.buf) < len(huge)-8 {
			t.Fatal("large sample did not grow the reusable buffer")
		}
		before := len(d.slab.buf)
		const cycles = 8192
		grew, shrank := 0, 0
		var a, b runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&a)
		start := time.Now()
		for i := 1; i <= cycles; i++ {
			if every > 0 && i%every == 0 {
				read(huge)
			} else {
				read(normal)
			}
			n := len(d.slab.buf)
			if n > before {
				grew++
			}
			if n < before {
				shrank++
			}
			before = n
		}
		took := time.Since(start)
		runtime.ReadMemStats(&b)
		fmt.Printf("SPIKE,%d,%d,%d,%d,%d,%d,%d,%d\n", every, size, cycles, grew, shrank, before, b.TotalAlloc-a.TotalAlloc, took.Nanoseconds())
		read(normal)
		if !bytes.Equal(out.Payload, normal[7:len(normal)-1]) {
			t.Fatal("short payload")
		}
		read(huge)
		if !bytes.Equal(out.Payload, huge[7:len(huge)-1]) {
			t.Fatal("large payload")
		}
		d.Reset()
		if d.slab.buf != nil {
			t.Fatal("Reset retained storage")
		}
	}
}
