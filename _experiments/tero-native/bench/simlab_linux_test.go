/*
 * Copyright 2026 CloudWeGo Authors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package tests

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sort"
	"sync"
	"syscall"
	"testing"
	"time"
)

type labInfo struct {
	Count                        int
	Input, Encoded, Edited       int64
	Evolved                      int
	ByType                       map[string][2]int
	ByService                    map[string][2]int
	Keys                         map[string]int
	InputP50, InputP95, InputP99 int
	Digests                      []string
}

func labFacts(traces []*simTrace) labInfo {
	m := labInfo{ByType: map[string][2]int{}, ByService: map[string][2]int{}, Keys: map[string]int{}}
	var sizes []int
	for _, t := range traces {
		m.Digests = append(m.Digests, t.digest)
		for _, f := range t.frames {
			m.Count++
			if f.evolved {
				m.Evolved++
			}
			sizes = append(sizes, len(f.wire))
			m.Input += int64(len(f.wire))
			m.Encoded += int64(f.size)
			m.Edited += int64(f.edited)
			tp, svc := m.ByType[f.kind], m.ByService[f.service]
			m.ByType[f.kind] = [2]int{tp[0] + 1, tp[1] + len(f.wire)}
			m.ByService[f.service] = [2]int{svc[0] + 1, svc[1] + len(f.wire)}
			if f.kind == "TenLists" || f.kind == "GroupedMaps" {
				m.Keys[f.variant]++
			}
		}
	}
	sort.Ints(sizes)
	m.InputP50 = sizes[(len(sizes)*50-1)/100]
	m.InputP95 = sizes[(len(sizes)*95-1)/100]
	m.InputP99 = sizes[(len(sizes)*99-1)/100]
	return m
}

func labCPU() int64 {
	var r syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &r); err != nil {
		panic(err)
	}
	return r.Utime.Nano() + r.Stime.Nano()
}
func labPrint(label string, x any) {
	buf, err := json.Marshal(x)
	if err != nil {
		panic(err)
	}
	fmt.Printf("SIM %s %s\n", label, buf)
}
func labMeasure(traces []*simTrace, op string, reps int) {
	workers := make([]*simWorker, len(traces))
	var want int64
	totals := make([]int64, len(workers))
	for i, tr := range traces {
		workers[i] = simNewWorker(tr, op)
		want += workers[i].pass(op, tr) * int64(reps)
	}
	run := func(i int) {
		var sum int64
		for j := 0; j < reps; j++ {
			sum += workers[i].pass(op, traces[i])
		}
		totals[i] = sum
	}
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	if len(workers) > 1 {
		done.Add(len(workers))
		ready.Add(len(workers))
		for i := range workers {
			go func(idx int) { ready.Done(); <-start; run(idx); done.Done() }(i)
		}
		ready.Wait()
	}
	runtime.GC()
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	begin := time.Now()
	c := labCPU()
	if len(workers) == 1 {
		run(0)
	} else {
		close(start)
		done.Wait()
	}
	cpu := labCPU() - c
	wall := time.Since(begin).Nanoseconds()
	runtime.ReadMemStats(&b)
	runtime.GC()
	full := labCPU() - c
	runtime.KeepAlive(workers)
	runtime.KeepAlive(traces)
	var total int64
	for _, n := range totals {
		total += n
	}
	if total != want {
		panic("byte count changed")
	}
	labPrint("time", map[string]any{
		"n": len(traces) * len(traces[0].frames) * reps, "wall": wall, "cpu": cpu, "full": full,
		"alloc": b.Mallocs - a.Mallocs, "bytes": b.TotalAlloc - a.TotalAlloc, "gc": b.NumGC - a.NumGC, "wire": total,
	})
}

// Separate latency pass. These samples do not contribute to throughput.
func labTail(t *simTrace, op string, reps int) {
	w := simNewWorker(t, op)
	want := w.pass(op, t) * int64(reps)
	sample := make([]int64, len(t.frames)*reps)
	runtime.GC()
	var total int64
	for j := 0; j < reps; j++ {
		for i := range t.frames {
			start := time.Now()
			n := w.do(op, &t.frames[i], i)
			sample[j*len(t.frames)+i] = time.Since(start).Nanoseconds()
			total += int64(n)
		}
	}
	runtime.KeepAlive(w)
	if total != want {
		panic("byte count")
	}
	types := map[string]int64{}
	svc := map[string]int64{}
	for i, v := range sample {
		f := &t.frames[i%len(t.frames)]
		types[f.kind] += v
		svc[f.service] += v
	}
	sort.Slice(sample, func(i, j int) bool { return sample[i] < sample[j] })
	q := func(p int) int64 { return sample[(p*len(sample)-1)/1000] }
	labPrint("tail", map[string]any{"n": len(sample), "p50": q(500), "p95": q(950), "p99": q(990), "p999": q(999), "byType": types, "byService": svc})
}

// One real Go test binary per revision and profile. The driver advances
// workers in turn so at most one binary measures at a time.
func TestSyntheticLab(t *testing.T) {
	if os.Getenv("TERO_SIMLAB") != "1" {
		t.Skip("controlled by run.py")
	}
	c, err := simLoad()
	if err != nil {
		t.Fatal(err)
	}
	name := os.Getenv("TERO_MIX_PROFILES")
	seed := simInt("TERO_MIX_SEED", 7301)
	var traces []*simTrace
	for k := 0; k < simInt("TERO_SIM_WORKERS", 1); k++ {
		tr, e := simGenerate(c, name, int64(seed+104729*k))
		if e != nil {
			t.Fatal(e)
		}
		if e = tr.validate(); e != nil {
			t.Fatal(e)
		}
		traces = append(traces, tr)
	}
	labPrint("ready", labFacts(traces))
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var action, op string
		var reps int
		if _, e := fmt.Sscan(scanner.Text(), &action, &op, &reps); e != nil || reps < 1 {
			t.Fatal("invalid command")
		}
		switch action {
		case "time":
			labMeasure(traces, op, reps)
		case "tail":
			if len(traces) != 1 {
				t.Fatal("latency requires one worker")
			}
			labTail(traces[0], op, reps)
		default:
			t.Fatal(action)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
}
