//go:build (arm64 || amd64) && !race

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

package codec

import (
	"errors"
	"reflect"
	"testing"
)

func TestEncoderBuildAcrossTableGrowth(t *testing.T) {
	c := newEncProgCache()
	first := new(encProg)
	_, err := c.getOrCompute(1, func() (*encProg, error) {
		// One initializer may have installed new entries and even replaced
		// the table before the original program can be published.
		for i := uintptr(1); i <= 520; i++ {
			if _, e := c.getOrCompute(i<<4, func() (*encProg, error) { return new(encProg), nil }); e != nil {
				return nil, e
			}
		}
		return first, nil
	})
	if p, ok := c.get(1); err != nil || !ok || p != first {
		t.Fatalf("original program was lost, err %v", err)
	}
	for i := uintptr(1); i <= 520; i++ {
		if p, ok := c.get(i << 4); !ok || p == nil {
			t.Fatalf("lost program %d", i)
		}
	}
}

func TestDecoderBuildRetry(t *testing.T) {
	c := newDecProgCache()
	want := errors.New("first attempt")
	if _, err := c.getOrCompute(1, func() (*decProg, error) { return nil, want }); err != want {
		t.Fatal(err)
	}
	if _, ok := c.get(1); ok {
		t.Fatal("failed compilation entered the cache")
	}
	func() {
		defer func() {
			if recover() != want {
				t.Fatal("initializer panic lost")
			}
		}()
		_, _ = c.getOrCompute(1, func() (*decProg, error) { panic(want) })
	}()
	first := new(decProg)
	_, err := c.getOrCompute(1, func() (*decProg, error) {
		for i := uintptr(1); i <= 520; i++ {
			if _, e := c.getOrCompute(i<<4, func() (*decProg, error) { return new(decProg), nil }); e != nil {
				return nil, e
			}
		}
		return first, nil
	})
	if p, ok := c.get(1); err != nil || !ok || p != first {
		t.Fatalf("retry failed, err %v", err)
	}
	for i := uintptr(1); i <= 520; i++ {
		if p, ok := c.get(i << 4); !ok || p == nil {
			t.Fatalf("lost program %d", i)
		}
	}
}

type interruptedProbe struct{ Code int32 }

var probeAttempts int

func (p *interruptedProbe) InitDefault() {
	probeAttempts++
	if probeAttempts == 1 {
		panic("initialization failed")
	}
	p.Code = 79
}

func TestInterruptedProbe(t *testing.T) {
	probeAttempts = 0
	var info initDefaultInfo
	typ := reflect.TypeOf(interruptedProbe{})
	func() {
		defer func() {
			if recover() != "initialization failed" {
				t.Fatal("probe did not propagate the first failure")
			}
		}()
		info.isNonZero(typ)
	}()
	if !info.isNonZero(typ) || probeAttempts != 2 {
		t.Fatalf("expected a successful retry, attempts=%d", probeAttempts)
	}
	if !info.isNonZero(typ) || probeAttempts != 2 {
		t.Fatalf("expected the cached result without another probe, attempts=%d", probeAttempts)
	}
}
