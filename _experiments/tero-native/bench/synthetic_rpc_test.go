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
	"runtime"
	"testing"
)

// An RPC here counts both codec operations on one side of a call, excluding
// network, method dispatch and business logic. The response distribution is
// identical to the named mix. Requests have independent synthetic values.
type simRPCBatch struct {
	requests, responses *simTrace
}

func simRPCInput(c simConfig, profile string, seed int64) (*simRPCBatch, error) {
	replies, err := simGenerate(c, profile, seed)
	if err != nil {
		return nil, err
	}
	if err = replies.validate(); err != nil {
		return nil, err
	}
	reqCfg := simConfig{
		Batch:    c.Batch,
		Services: map[string]simWeights{"Caller": {"SmallRPCEnvelope": 1}},
		Profiles: map[string]simProfile{"Requests": {Weights: simWeights{"Caller": 1}}},
	}
	requests, err := simGenerate(reqCfg, "Requests", simSeed(seed, "Caller", "request"))
	if err != nil {
		return nil, err
	}
	if err = requests.validate(); err != nil {
		return nil, err
	}
	return &simRPCBatch{requests, replies}, nil
}

type simRPCWorker struct {
	read, write *simWorker
	in, out     *simTrace
	server      bool
}

func (p *simRPCBatch) worker(op string) *simRPCWorker {
	in, out := p.requests, p.responses
	switch op {
	case "Server":
	case "Client":
		in, out = out, in
	default:
		panic("unknown RPC side")
	}
	return &simRPCWorker{simNewWorker(in, "Decode"), simNewWorker(out, "Encode"), in, out, op == "Server"}
}

func (w *simRPCWorker) pass() int64 {
	var bytes int64
	if w.server {
		for i := range w.in.frames {
			bytes += int64(w.read.do("Decode", &w.in.frames[i], i))
			bytes += int64(w.write.do("Encode", &w.out.frames[i], i))
		}
	} else {
		for i := range w.in.frames {
			bytes += int64(w.write.do("Encode", &w.out.frames[i], i))
			bytes += int64(w.read.do("Decode", &w.in.frames[i], i))
		}
	}
	return bytes
}

func TestSyntheticRPC(t *testing.T) {
	cfg, err := simConfigFrom(simDefault)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Batch = 50
	p, err := simRPCInput(cfg, "Evolved", 7301)
	if err != nil {
		t.Fatal(err)
	}
	var server, client int64
	for i, in := range p.requests.frames {
		if in.kind != "SmallRPCEnvelope" {
			t.Fatal("expected one small request per response")
		}
		out := p.responses.frames[i]
		server += int64(len(in.wire) + out.size)
		client += int64(in.size + len(out.wire))
	}
	if client-server != 7*10 || p.worker("Server").pass() != server || p.worker("Client").pass() != client {
		t.Fatal("incomplete RPC")
	}
}

func BenchmarkSyntheticRPC(b *testing.B) {
	c, err := simLoad()
	if err != nil {
		b.Fatal(err)
	}
	for _, profile := range simProfiles(c) {
		b.Run(profile, func(b *testing.B) {
			p, err := simRPCInput(c, profile, int64(simInt("TERO_MIX_SEED", 7301)))
			if err != nil {
				b.Fatal(err)
			}
			for _, op := range []string{"Server", "Client"} {
				b.Run(op, func(b *testing.B) {
					w := p.worker(op)
					total := w.pass()
					b.SetBytes(total)
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						if w.pass() != total {
							b.Fatal("byte count changed")
						}
					}
					b.StopTimer()
					calls := float64(b.N) * float64(c.Batch)
					b.ReportMetric(float64(b.Elapsed().Nanoseconds())/calls, "ns/rpc")
					b.ReportMetric(calls/b.Elapsed().Seconds(), "rpc/s")
					runtime.KeepAlive(w)
				})
			}
		})
	}
}
