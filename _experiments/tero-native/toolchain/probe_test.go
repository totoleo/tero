package tests

import (
	"fmt"
	"maps"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestSyntheticPairMapRuntime(t *testing.T) {
	check := func(m, want map[string]string) {
		t.Helper()
		if !reflect.DeepEqual(m, want) || !maps.Equal(maps.Clone(m), want) {
			t.Fatalf("wrong map, %v vs %v", m, want)
		}
		if a, x, b, y, ok := maps.ProbeReadPair(m); ok {
			if a == b || !maps.Equal(map[string]string{a: x, b: y}, want) {
				t.Fatal("incomplete pair")
			}
		}
		for k, v := range want {
			if got, ok := m[k]; !ok || got != v {
				t.Fatal("bad lookup")
			}
		}
	}
	for i := 0; i < 512; i++ {
		a, b := strings.Repeat("k", i%40), fmt.Sprintf("key%d", i)
		if i%9 == 0 {
			b = a
		}
		x, y := "initial", strings.Repeat("Y", i%129)
		m := maps.ProbeMakePair(a, x, b, y)
		alias := m
		want := map[string]string{a: x}
		want[b] = y
		check(alias, want)
		if i%7 == 0 {
			runtime.GC()
		}
		alias[b] = "update"
		want[b] = "update"
		for j := 0; j < 24; j++ {
			k := fmt.Sprint(j)
			m[k] = k
			want[k] = k
			if j == 0 {
				delete(m, a)
				delete(want, a)
			}
			if j == 0 || j == 7 || j == 23 {
				check(alias, want)
			}
		}
		for k := range alias {
			if k != "6" && k != "19" {
				delete(m, k)
				delete(want, k)
			}
		}
		check(m, want)
		maps.ProbeClear(alias)
		check(m, map[string]string{})
		m["reused"] = "yes"
		check(alias, map[string]string{"reused": "yes"})
	}
	check(nil, nil)
	m := map[string]string{"a": "1", "b": "2", "c": "3"}
	delete(m, "a")
	check(m, map[string]string{"b": "2", "c": "3"})
}
