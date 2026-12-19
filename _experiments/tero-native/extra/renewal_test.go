package tests

import (
	"fmt"
	"math/rand"
	"os"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/cloudwego/frugal"
	freflect "github.com/cloudwego/frugal/internal/reflect"
)

// Separate the call that periodically replaces the inner tables from
// its neighbours. Measure every call including GC. Convert to
// quantiles only after finishing the sequence.
func TestRenewalLatency(t *testing.T) {
	seed, err := strconv.ParseInt(os.Getenv("TERO_RENEW_SEED"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	const samples = 512
	for _, kind := range []string{"GroupedMaps", "TenLists", "WideMaps"} {
		r := rand.New(rand.NewSource(seed))
		var wires [127][]byte
		var values [127]any
		for i := range wires {
			k := kind
			if k == "WideMaps" {
				k = "GroupedMaps"
			}
			obj := simObject(k, simKeys("", i), r)
			if kind == "WideMaps" {
				objMap := obj.(*simGroups).Rows
				for j := 32; j < 160; j++ {
					objMap[int32(j)] = []map[string]string{simAttrs(simKeys("", i), j+32, simText(r, 16))}
				}
			}
			values[i] = obj
			wires[i], err = freflect.Append(nil, obj)
			if err != nil {
				t.Fatal(err)
			}
		}
		d := frugal.NewReusableDecoder()
		dst := reflect.New(reflect.TypeOf(values[0]).Elem()).Interface()
		for i := 0; i < 256; i++ {
			j := i % len(wires)
			n, err := d.DecodeObject(wires[j], dst)
			if err != nil || n != len(wires[j]) || !reflect.DeepEqual(dst, values[j]) {
				t.Fatalf("%s warmup %d %d %v", kind, i, n, err)
			}
		}
		var elapsed [4][]int64
		for i := range elapsed {
			elapsed[i] = make([]int64, 0, samples)
		}
		elapsed[0] = make([]int64, 0, samples*61)
		runtime.GC()
		for i := 0; i < 64*samples; i++ {
			w := wires[i%len(wires)]
			start := time.Now()
			n, err := d.DecodeObject(w, dst)
			ns := time.Since(start).Nanoseconds()
			if err != nil || n != len(w) {
				t.Fatalf("%s decode %d %d %v", kind, i, n, err)
			}
			phase := 0
			switch i % 64 {
			case 62:
				phase = 1
			case 63:
				phase = 2
			case 0:
				phase = 3
			}
			elapsed[phase] = append(elapsed[phase], ns)
		}
		if !reflect.DeepEqual(dst, values[(samples*64-1)%len(wires)]) {
			t.Fatal("last value")
		}
		for i, data := range elapsed {
			sort.Slice(data, func(a, b int) bool { return data[a] < data[b] })
			n := len(data)
			fmt.Printf("RENEW,%s,%d,%s,%d,%d,%d,%d\n", kind, seed, []string{"normal", "before", "renew", "after"}[i], n, data[(n*50-1)/100], data[(n*95-1)/100], data[(n*99-1)/100])
		}
	}
}
