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
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/apache/thrift/lib/go/thrift"
	"github.com/cloudwego/frugal"
	"github.com/cloudwego/frugal/debug"
	"github.com/cloudwego/frugal/tests/kitex_gen/baseline"
	"github.com/stretchr/testify/require"
)

type contractRecord struct {
	ID      int64   `frugal:"1,required,i64"`
	Label   *string `frugal:"2,optional,string"`
	Payload []byte  `frugal:"3,optional,binary"`
}

// Write each frame using Apache Thrift, with fields out of declaration order
// and an unknown container before the required field.
func apacheContractFrame(t *testing.T, record contractRecord) []byte {
	t.Helper()
	buffer := thrift.NewTMemoryBuffer()
	wire := thrift.NewTBinaryProtocolTransport(buffer)
	require.NoError(t, wire.WriteStructBegin("contractRecord"))
	if record.Label != nil {
		require.NoError(t, wire.WriteFieldBegin("Label", thrift.STRING, 2))
		require.NoError(t, wire.WriteString(*record.Label))
		require.NoError(t, wire.WriteFieldEnd())
	}
	require.NoError(t, wire.WriteFieldBegin("Added", thrift.LIST, 73))
	require.NoError(t, wire.WriteListBegin(thrift.I16, 2))
	require.NoError(t, wire.WriteI16(-3))
	require.NoError(t, wire.WriteI16(17))
	require.NoError(t, wire.WriteListEnd())
	require.NoError(t, wire.WriteFieldEnd())
	if record.Payload != nil {
		require.NoError(t, wire.WriteFieldBegin("Payload", thrift.STRING, 3))
		require.NoError(t, wire.WriteBinary(record.Payload))
		require.NoError(t, wire.WriteFieldEnd())
	}
	require.NoError(t, wire.WriteFieldBegin("ID", thrift.I64, 1))
	require.NoError(t, wire.WriteI64(record.ID))
	require.NoError(t, wire.WriteFieldEnd())
	require.NoError(t, wire.WriteFieldStop())
	require.NoError(t, wire.WriteStructEnd())
	return buffer.Bytes()
}

func TestAPIContract_Backend(t *testing.T) {
	expected := os.Getenv("FRUGAL_CONTRACT_BACKEND")
	if expected == "" {
		t.Skip("explicit backend check is enabled by the API contract CI job")
	}
	// Use a type unique to this test to observe a compile on the JIT path.
	type backendProbe struct {
		ID int64 `frugal:"1,required,i64"`
	}
	wire := apacheContractFrame(t, contractRecord{ID: 19})
	before := debug.GetStats().Decoder.Size
	var out backendProbe
	n, err := frugal.DecodeObject(wire, &out)
	require.NoError(t, err)
	require.Equal(t, len(wire), n)
	require.EqualValues(t, 19, out.ID)
	after := debug.GetStats().Decoder.Size
	switch expected {
	case "jit":
		require.Greater(t, after, before, "the requested JIT backend did not compile the probe")
	case "reflect":
		require.Equal(t, before, after, "the requested reflection backend compiled a JIT decoder")
	default:
		t.Fatalf("unexpected contract backend %q", expected)
	}
}

func TestAPIContract_AppendObjectApacheRead(t *testing.T) {
	want := &baseline.Simple{
		ByteField: -31, I64Field: -12345678, DoubleField: 1.25, I32Field: 31,
		StringField: "trace-equality", BinaryField: bytes.Repeat([]byte{0, 255}, 1200),
		EnumField: baseline.Enums_ValueC,
	}
	reference := thrift.NewTMemoryBuffer()
	require.NoError(t, want.Write(thrift.NewTBinaryProtocolTransport(reference)))
	require.Equal(t, reference.Len(), frugal.EncodedSize(want))
	prefix := []byte("prefix")
	for _, capacity := range []int{len(prefix), len(prefix) + 2*reference.Len()} {
		dst := make([]byte, len(prefix), capacity)
		copy(dst, prefix)
		frameStart := len(dst)
		dst, err := frugal.AppendObject(dst, want)
		require.NoError(t, err)
		require.Equal(t, prefix, dst[:frameStart])
		require.Len(t, dst[frameStart:], reference.Len())

		buffer := thrift.NewTMemoryBuffer()
		_, err = buffer.Write(dst[frameStart:])
		require.NoError(t, err)
		var got baseline.Simple
		require.NoError(t, got.Read(thrift.NewTBinaryProtocolTransport(buffer)))
		require.Equal(t, want, &got)
		require.Zero(t, buffer.Len(), "Apache Thrift should consume the whole appended frame")
	}
}

func TestAPIContract_ApacheFramesAndCopyLifetime(t *testing.T) {
	label := strings.Repeat("ID", 1025)
	first := contractRecord{ID: -8, Label: &label, Payload: []byte{0, 255, 7}}
	second := contractRecord{ID: 17}
	firstWire := apacheContractFrame(t, first)
	secondWire := apacheContractFrame(t, second)
	stream := make([]byte, 0, len(firstWire)+len(secondWire))
	stream = append(stream, firstWire...)
	stream = append(stream, secondWire...)

	var got, tail contractRecord
	n, err := frugal.DecodeObject(stream, &got)
	require.NoError(t, err)
	require.Equal(t, len(firstWire), n)
	m, err := frugal.DecodeObject(stream[n:], &tail)
	require.NoError(t, err)
	require.Equal(t, len(secondWire), m)
	require.Equal(t, second, tail)

	mask := frugal.NewFieldMask([]uint16{1, 2, 3}, frugal.WithFullFrameScan(), frugal.WithMaskCopy())
	var projected contractRecord
	consumed, err := frugal.DecodeProjected(stream, &projected, mask)
	require.NoError(t, err)
	require.Equal(t, len(firstWire), consumed)

	for i := range stream {
		stream[i] = 0xff
	}
	require.Equal(t, first, got, "standard decoding owns its untagged string and binary data")
	require.Equal(t, first, projected, "copy-enabled projection survives input buffer reuse")
}

func TestAPIContract_ReusableRecoveryAfterTruncation(t *testing.T) {
	label := "discard this value"
	dense := contractRecord{ID: 11, Label: &label, Payload: []byte{1, 2, 3}}
	sparse := contractRecord{ID: 22}
	denseWire := apacheContractFrame(t, dense)
	sparseWire := apacheContractFrame(t, sparse)

	decoder := frugal.NewReusableDecoder()
	var got contractRecord
	for cut := 0; cut < len(denseWire); cut++ {
		n, err := decoder.DecodeObject(denseWire, &got)
		require.NoError(t, err)
		require.Equal(t, len(denseWire), n)
		require.Equal(t, dense, got)

		frame := denseWire[:cut:cut]
		var ordinary contractRecord
		_, err = frugal.DecodeObject(frame, &ordinary)
		require.Error(t, err, "ordinary decode accepted prefix length %d", cut)
		_, err = decoder.DecodeObject(frame, &got)
		require.Error(t, err, "reusable decode accepted prefix length %d", cut)

		n, err = decoder.DecodeObject(sparseWire, &got)
		require.NoError(t, err)
		require.Equal(t, len(sparseWire), n)
		require.Equal(t, sparse, got, "stale fields after prefix length %d", cut)
	}
}
