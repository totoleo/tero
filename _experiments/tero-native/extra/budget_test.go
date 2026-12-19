// Same inputs and decoder as simlab. Isolate two necessary activities
// under favorable conditions. None of the controls is itself a codec.
package tests

import (
	"math/rand"
	"os"
	"reflect"
	"runtime"
	"testing"
	"time"
)

type twoStrings struct {
	m              map[string]string
	k1, v1, k2, v2 string
}

func gatherTables(v reflect.Value, to *[]twoStrings) {
	switch v.Kind() {
	case reflect.Ptr, reflect.Interface:
		if !v.IsNil() {
			gatherTables(v.Elem(), to)
		}
	case reflect.Struct:
		for j := 0; j < v.NumField(); j++ {
			if v.Type().Field(j).Tag.Get("frugal") != "" {
				gatherTables(v.Field(j), to)
			}
		}
	case reflect.Map:
		if v.Type() == reflect.TypeOf(map[string]string{}) {
			if v.Len() == 2 {
				m := v.Interface().(map[string]string)
				var keys [2]string
				i := 0
				for k := range m {
					keys[i] = k
					i++
				}
				if keys[1] < keys[0] {
					keys[0], keys[1] = keys[1], keys[0]
				}
				*to = append(*to, twoStrings{m, keys[0], m[keys[0]], keys[1], m[keys[1]]})
			}
			return
		}
		if entries := v.MapRange(); v.Len() > 0 {
			for entries.Next() {
				gatherTables(entries.Key(), to)
				gatherTables(entries.Value(), to)
			}
		}
	case reflect.Array, reflect.Slice:
		switch v.Type().Elem().Kind() {
		case reflect.Ptr, reflect.Map, reflect.Struct, reflect.Slice, reflect.Array:
			for j := 0; j < v.Len(); j++ {
				gatherTables(v.Index(j), to)
			}
		}
	}
}

// Separate calls prevent elimination of the second read. No key discovery,
// sorting, temporary buffer writes or wire parsing inside the two controls.
//
//go:noinline
func knownLookup(values []twoStrings) int {
	n := 0
	for j := range values {
		p := &values[j]
		n += len(p.m[p.k1]) + len(p.m[p.k2]) + len(p.k1) + len(p.k2)
	}
	return n
}

type budgetTrace struct {
	t        *simTrace
	pairs    [][]twoStrings
	kept     [8][]map[string]string
	out      []byte
	enc, dec *simWorker
	n, chars int
}

func (b *budgetTrace) step(op string) int64 {
	sum := 0
	switch op {
	case "Encode":
		return b.enc.pass(op, b.t)
	case "Decode":
		return b.dec.pass(op, b.t)
	case "Lookup":
		for _, pairs := range b.pairs {
			if len(pairs) > 0 {
				sum += knownLookup(pairs) + knownLookup(pairs)
			}
		}
	case "Group":
		for _, pairs := range b.pairs {
			if len(pairs) > 0 {
				sum += knownGroup(pairs) + knownGroup(pairs)
			}
		}
	case "Build":
		for i, pairs := range b.pairs {
			out := b.kept[i%len(b.kept)]
			for j := range pairs {
				p := &pairs[j]
				m := make(map[string]string)
				m[p.k1] = p.v1
				m[p.k2] = p.v2
				out[j] = m
			}
			sum += len(pairs)
		}
	case "Copy":
		for j := range b.t.frames {
			w := b.t.frames[j].wire
			sum += copy(b.out, w)
		}
	default:
		panic(op)
	}
	return int64(sum)
}

func TestMapBudget(t *testing.T) {
	cfg, err := simLoad()
	if err != nil {
		t.Fatal(err)
	}
	profile := os.Getenv("TERO_MIX_PROFILES")
	seed := simInt("TERO_MIX_SEED", 7301)
	tr, err := simGenerate(cfg, profile, int64(seed))
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.validate(); err != nil {
		t.Fatal(err)
	}
	b := &budgetTrace{t: tr, enc: simNewWorker(tr, "Encode"), dec: simNewWorker(tr, "Decode"), out: make([]byte, tr.max)}
	max := 0
	for _, f := range tr.frames {
		var rows []twoStrings
		gatherTables(reflect.ValueOf(f.value), &rows)
		if len(rows) > max {
			max = len(rows)
		}
		b.n += len(rows)
		for j := range rows {
			p := &rows[j]
			b.chars += len(p.k1) + len(p.k2) + len(p.v1) + len(p.v2)
		}
		b.pairs = append(b.pairs, rows)
	}
	for j := range b.kept {
		b.kept[j] = make([]map[string]string, max)
	}
	meta := labFacts([]*simTrace{tr})
	labPrint("budget", map[string]any{"batch": meta, "pairs": b.n, "chars": b.chars})
	want := map[string]int64{"Encode": meta.Encoded, "Decode": meta.Input, "Copy": meta.Input, "Build": int64(b.n), "Lookup": int64(2 * b.chars), "Group": int64(2 * b.chars)}
	ops := []string{"Encode", "Decode", "Build", "Lookup", "Copy"}
	if hasGroup {
		ops = append(ops, "Group")
	}
	rounds := simInt("TERO_BUDGET_ROUNDS", 6)
	r := rand.New(rand.NewSource(int64(seed)))
	for _, op := range ops {
		if b.step(op) != want[op] {
			t.Fatal("warmup", op)
		}
	}
	for round := 0; round < rounds; round++ {
		r.Shuffle(len(ops), func(i, j int) { ops[i], ops[j] = ops[j], ops[i] })
		for _, op := range ops {
			reps := map[string]int{"Encode": 27, "Decode": 11, "Lookup": 180, "Group": 250, "Build": 46, "Copy": 480}[op]
			if profile == "Long" {
				reps = (reps + 6) / 7
			}
			if profile == "Plus20" {
				reps = (reps + 1) / 2
			}
			runtime.GC()
			var a, z runtime.MemStats
			runtime.ReadMemStats(&a)
			start := time.Now()
			cpu := labCPU()
			var units int64
			for k := 0; k < reps; k++ {
				units += b.step(op)
			}
			took := labCPU() - cpu
			wall := time.Since(start).Nanoseconds()
			runtime.ReadMemStats(&z)
			if units != int64(reps)*want[op] {
				t.Fatal("incomplete", op)
			}
			labPrint("trial", map[string]any{"round": round, "op": op, "units": units, "n": reps * meta.Count, "cpu": took, "wall": wall, "B": z.TotalAlloc - a.TotalAlloc, "allocs": z.Mallocs - a.Mallocs})
		}
	}
	runtime.KeepAlive(b)
}
