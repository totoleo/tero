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

package reflect

import (
	"reflect"
	"testing"
	"time"
)

type sharedCycle struct {
	Value int32        `frugal:"1,default,i32"`
	Next  *sharedCycle `frugal:"2,optional,sharedCycle"`
}
type failingInit struct {
	ID int32 `frugal:"1,default,i32"`
}
type failingGraph struct {
	Node  *sharedCycle `frugal:"1,optional,sharedCycle"`
	Other *failingInit `frugal:"2,optional,failingInit"`
}
type validGraph struct {
	Node *sharedCycle `frugal:"1,optional,sharedCycle"`
}

var initEntered, initContinue chan struct{}

func (*failingInit) InitDefault() {
	close(initEntered)
	<-initContinue
	panic("stopped")
}

// The second root can finish a shared recursive subgraph while the first
// root is resolving its next field. Abandoning the first root must not
// clear an edge that the second root has already published.
func TestConcurrentDescriptorRollback(t *testing.T) {
	initEntered, initContinue = make(chan struct{}), make(chan struct{})
	stopped := make(chan any, 1)
	go func() {
		defer func() { stopped <- recover() }()
		_, _ = getOrcreateStructDesc(reflect.ValueOf(&failingGraph{}))
	}()
	select {
	case <-initEntered:
	case <-time.After(10 * time.Second):
		close(initContinue)
		t.Fatal("initializer did not start")
	}
	ready := make(chan error, 1)
	go func() {
		_, err := getOrcreateStructDesc(reflect.ValueOf(&validGraph{}))
		ready <- err
	}()
	select {
	case err := <-ready:
		close(initContinue)
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		close(initContinue)
		t.Fatal("independent root blocked on incomplete graph")
	}
	if r := <-stopped; r != "stopped" {
		t.Fatalf("unexpected failure: %v", r)
	}
	sdsmu.Lock()
	left := len(pendingDescs)
	sdsmu.Unlock()
	if left != 0 {
		t.Fatalf("%d partial descriptors were retained", left)
	}
	if getStructDesc(reflect.ValueOf(&failingGraph{})) != nil {
		t.Fatal("incomplete graph entered public cache")
	}
	wire := []byte{12, 0, 1, 12, 0, 2, 8, 0, 1, 0, 0, 0, 7, 0, 0, 0}
	var out validGraph
	if n, err := Decode(wire, &out); err != nil || n != len(wire) || out.Node == nil || out.Node.Next == nil || out.Node.Next.Value != 7 {
		t.Fatalf("shared graph was invalidated: %d, %v, %+v", n, err, out)
	}
}

func TestPointerAfterValue(t *testing.T) {
	type message struct {
		X int32 `frugal:"1,default,i32"`
	}
	v := message{X: 71}
	if n := EncodedSize(v); n != 8 {
		t.Fatalf("value size %d", n)
	}
	want := getStructDesc(reflect.ValueOf(v))
	if n := EncodedSize(&v); n != 8 {
		t.Fatalf("pointer size %d", n)
	}
	if want == nil || getStructDesc(reflect.ValueOf(&v)) != want {
		t.Fatal("pointer lookup would still require the construction lock")
	}
}
