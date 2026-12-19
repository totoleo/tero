package tests

import (
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"testing"
	"time"
)

func TestActiveCPUCost(t *testing.T) {
	config, e := simLoad()
	if e != nil {
		t.Fatal(e)
	}
	profile, op := os.Getenv("TERO_MIX_PROFILES"), os.Getenv("TERO_CPU_OP")
	seed := simInt("TERO_MIX_SEED", 7301)
	tr, e := simGenerate(config, profile, int64(seed))
	if e != nil {
		t.Fatal(e)
	}
	if e = tr.validate(); e != nil {
		t.Fatal(e)
	}
	worker := simNewWorker(tr, op)
	size := worker.pass(op, tr)
	for i := 0; i < 3; i++ {
		if worker.pass(op, tr) != size {
			t.Fatal("warmup changed size")
		}
	}
	file, e := os.Create(os.Getenv("TERO_CPU_FILE"))
	if e != nil {
		t.Fatal(e)
	}
	duration := time.Duration(simInt("TERO_CPU_SECONDS", 4)) * time.Second
	runtime.GC()
	if e = pprof.StartCPUProfile(file); e != nil {
		t.Fatal(e)
	}
	start := time.Now()
	n := int64(0)
	valid := true
	for time.Since(start) < duration {
		if worker.pass(op, tr) != size {
			valid = false
			break
		}
		n++
	}
	elapsed := time.Since(start)
	pprof.StopCPUProfile()
	if e = file.Close(); e != nil {
		t.Fatal(e)
	}
	if !valid || n == 0 {
		t.Fatal("profile work incomplete")
	}
	fmt.Printf("CAPTURE,%s,%s,%d,%s,%d,%d,%d,%d\n", profile, op, seed, tr.digest, len(tr.frames), size, n, elapsed.Nanoseconds())
	runtime.KeepAlive(tr)
	runtime.KeepAlive(worker)
}
