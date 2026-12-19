package codec

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"testing"
	"unsafe"
)

func TestDecoderResidentSize(t *testing.T) {
	const n = 1024
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	list := make([]*ReusableDecoder, n)
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	for i := range list {
		list[i] = NewReusableDecoder()
	}
	runtime.ReadMemStats(&b)
	fmt.Printf("SIZE decoder=%d stash=%d newBytes=%.2f newAlloc=%.2f\n", unsafe.Sizeof(ReusableDecoder{}), unsafe.Sizeof(reuseStash{}), float64(b.TotalAlloc-a.TotalAlloc)/n, float64(b.Mallocs-a.Mallocs)/n)
	runtime.KeepAlive(list)
}
