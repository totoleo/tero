// Vary only the suffix of the preceding buffer, after its Thrift STOP.
// Run as an independent test binary against each published revision.
package tests

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	"github.com/cloudwego/frugal"
	other "github.com/cloudwego/frugal/internal/reflect"
)

func guardCases[T any](t *testing.T, shape int, warm T) {
	t.Helper()
	header, err := frugal.AppendObject(nil, &warm)
	if err != nil {
		t.Fatal(err)
	}
	lead := make([]byte, 1<<16+len(header))
	copy(lead, header)
	const iterations = 1024
	rng := rand.New(rand.NewSource(2579 + int64(shape)))
	h := sha256.New()
	success, failed := 0, 0
	decoders := [4]*frugal.ReusableDecoder{}
	for i := range decoders {
		decoders[i] = frugal.NewReusableDecoder()
	}
	var slots [4]T
	for trial, j := 0, 1; trial < iterations; j++ {
		if j > iterations*50 {
			t.Fatal("insufficient frames")
		}
		body := stateInput(rng, shape, j)
		// Include duplicates, reordered, sparse and unknown fields. Both
		// the truncated and complete probes must straddle the threshold.
		start := (len(header) + 1) / 2
		if len(body) <= start || len(body) > 16000 {
			continue
		}
		trial++
		stop := start + rng.Intn(len(body)-start)
		stream := append(bytes.Clone(body), header...)
		for which, probe := range [][]byte{body, body[:stop:stop], stream} {
			var expected T
			if which != 1 {
				n, e := other.Decode(body, &expected)
				if e != nil || n != len(body) {
					t.Fatalf("reference %d %d %d %v", shape, j, n, e)
				}
			}
			first := ""
			for i, amount := range []int{len(header), 2 * len(probe), 2*len(probe) + 1, len(lead)} {
				d, dst := decoders[i], &slots[i]
				n, e := d.DecodeObject(lead[:amount:amount], dst)
				if e != nil || n != len(header) || !reflect.DeepEqual(dst, &warm) {
					t.Fatalf("prior frame shape=%d j=%d mode=%d offset=%d err=%v", shape, j, i, n, e)
				}
				data := bytes.Clone(probe)
				n, e = d.DecodeObject(data, dst)
				for k := range data {
					data[k] = 0xad
				}
				if which == 1 {
					if e == nil {
						t.Fatalf("accepted incomplete input %d %d %d", shape, j, i)
					}
					failed++
				} else {
					if e != nil || n != len(body) || !reflect.DeepEqual(&expected, dst) {
						t.Fatalf("result %d %d %d %d %d/%d %v", shape, j, which, i, n, len(body), e)
					}
					success++
				}
				encoded, failure := json.Marshal(dst)
				if failure != nil {
					t.Fatal(failure)
				}
				line := fmt.Sprintf("%d %d %d %d %v %s", shape, j, which, n, e, encoded)
				if i == 0 {
					first = line
				} else if line != first {
					t.Fatalf("suffix changed result for %d %d %d mode %d\n%s\n%s", shape, j, which, i, first, line)
				}
				fmt.Fprintln(h, line)
			}
		}
	}
	fmt.Printf("BOUNDARY shape=%d success=%d failures=%d sha256=%x\n", shape, success, failed, h.Sum(nil))
}

func TestGuardBoundary(t *testing.T) {
	table := map[string]string{"prior": "value"}
	guardCases(t, 0, rowState{Grouped: map[int32][]map[string]string{2: {table}}, Tables: [][][]map[string]string{{{table}}}, End: 1})
	row := []*stateLeaf{{1, "before", 2}, {3, "after", 4}}
	guardCases(t, 1, row32{Rows: map[int32][]*stateLeaf{2: row}, End: 1})
	guardCases(t, 2, row64{Rows: map[int64][]*stateLeaf{2: row}, End: 1})
	guardCases(t, 3, rowText{Rows: map[string][]*stateLeaf{"x": row}, End: 1})
}
