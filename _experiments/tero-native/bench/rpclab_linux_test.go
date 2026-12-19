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
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
)

func labRPCMeasure(p *simRPCBatch, op string, reps int) {
	worker := p.worker(op)
	want := int64(reps) * worker.pass()
	runtime.GC()
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	var total int64
	start := time.Now()
	c := labCPU()
	for i := 0; i < reps; i++ {
		total += worker.pass()
	}
	cpu := labCPU() - c
	wall := time.Since(start).Nanoseconds()
	runtime.ReadMemStats(&b)
	runtime.GC()
	full := labCPU() - c
	runtime.KeepAlive(worker)
	if total != want {
		panic("RPC byte count changed")
	}
	labPrint("time", map[string]any{
		"n": reps * len(p.requests.frames), "wire": total, "cpu": cpu, "wall": wall, "full": full,
		"alloc": b.Mallocs - a.Mallocs, "bytes": b.TotalAlloc - a.TotalAlloc, "gc": b.NumGC - a.NumGC,
	})
}

func TestSyntheticRPCLab(t *testing.T) {
	if os.Getenv("TERO_SIMLAB") != "1" {
		t.Skip("controlled by run.py")
	}
	c, err := simLoad()
	if err != nil {
		t.Fatal(err)
	}
	p, err := simRPCInput(c, os.Getenv("TERO_MIX_PROFILES"), int64(simInt("TERO_MIX_SEED", 7301)))
	if err != nil {
		t.Fatal(err)
	}
	req := labFacts([]*simTrace{p.requests})
	if req.Input != req.Encoded {
		t.Fatal("request bytes")
	}
	meta := struct {
		labInfo
		Request     int64
		RequestHash string
	}{labFacts([]*simTrace{p.responses}), req.Input, req.Digests[0]}
	labPrint("ready", meta)
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var action, op string
		var reps int
		if _, e := fmt.Sscan(scanner.Text(), &action, &op, &reps); e != nil || reps < 1 || action != "time" {
			t.Fatal("invalid RPC command")
		}
		labRPCMeasure(p, op, reps)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
}
