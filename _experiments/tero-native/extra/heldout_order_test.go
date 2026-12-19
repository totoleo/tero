// The three paired workloads differ only in chronological order.
package tests

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"sort"
	"testing"
)

func orderedInputDigest(tr *simTrace) string {
	items := make([][32]byte, len(tr.frames))
	for i, f := range tr.frames {
		items[i] = sha256.Sum256(f.wire)
	}
	sort.Slice(items, func(i, j int) bool { return bytes.Compare(items[i][:], items[j][:]) < 0 })
	h := sha256.New()
	for _, s := range items {
		h.Write(s[:])
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func TestHeldoutOrder(t *testing.T) {
	cfg, err := simLoad()
	if err != nil {
		t.Fatal(err)
	}
	for _, seed := range []int64{11027, 13043, 15413, 17257} {
		for _, name := range []string{"GroupsWide", "TenWide", "Plus20Wide"} {
			a, err := simGenerate(cfg, name, seed)
			if err != nil {
				t.Fatal(err)
			}
			b, err := simGenerate(cfg, name+"Block", seed)
			if err != nil {
				t.Fatal(err)
			}
			fingerprint := orderedInputDigest(a)
			if len(a.frames) != 1600 || len(b.frames) != len(a.frames) || fingerprint != orderedInputDigest(b) || a.digest == b.digest {
				t.Fatal("expected unchanged frame contents and a new order", seed, name)
			}
			fmt.Printf("ORDER %s %d %s %s %s\n", name, seed, a.digest, b.digest, fingerprint)
		}
	}
}
