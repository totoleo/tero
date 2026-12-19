package tests

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func activeListTarget() string {
	switch filepath.Base(os.Args[0]) {
	case "oneList.test":
		return "one"
	case "countList.test":
		return "count"
	}
	panic("unknown placement policy")
}

// This reordering exists only in the generator. Moving whole frames
// preserves unknown fields and the exact input bytes for each object.
// Keep all other messages in place, and preserve the original order inside
// both the short and the long queues.
func simListOrder(name string, frames []simFrame) error {
	run := 0
	switch {
	case strings.HasSuffix(name, "Cycle1"):
		run = 1
	case strings.HasSuffix(name, "Cycle8"):
		run = 8
	case strings.HasSuffix(name, "Cycle64"):
		run = 64
	default:
		return nil
	}
	var short, long []simFrame
	var slots []int
	for i, f := range frames {
		obj, ok := f.value.(*ArchListOfPtrStructs)
		if !ok {
			continue
		}
		slots = append(slots, i)
		if f.kind == "ListOfPtrStructs_8" && len(obj.Items) >= 6 && len(obj.Items) <= 10 {
			short = append(short, f)
		} else if f.kind == "ListOfPtrStructs_64" && len(obj.Items) >= 48 && len(obj.Items) <= 80 {
			long = append(long, f)
		} else {
			return fmt.Errorf("other list length")
		}
	}
	if len(short) < len(long) || len(long) == 0 {
		return fmt.Errorf("unsuitable ratio")
	}
	rounds := (len(long) + run - 1) / run
	pos := 0
	for i := 0; i < rounds; i++ {
		for _, source := range [][]simFrame{short, long} {
			for _, f := range source[len(source)*i/rounds : len(source)*(i+1)/rounds] {
				frames[slots[pos]] = f
				pos++
			}
		}
	}
	return nil
}

func TestListOrder(t *testing.T) {
	cfg, err := simLoad()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range simProfiles(cfg) {
		for _, seed := range []int64{ORDER_SEEDS} {
			tr, err := simGenerate(cfg, name, seed)
			if err != nil {
				t.Fatal(err)
			}
			// Separate digests of both ordered queues, and of all other
			// positions. The latter includes each vacant index for a list.
			other, short, long := sha256.New(), sha256.New(), sha256.New()
			nshort, nlong, transitions := 0, 0, 0
			var first, previous bool
			for i, f := range tr.frames {
				dst := other
				fmt.Fprintf(other, "%d/", i)
				if x, ok := f.value.(*ArchListOfPtrStructs); ok {
					big := len(x.Items) >= 32
					if big != (f.kind == "ListOfPtrStructs_64") {
						t.Fatal("unexpected width", f.kind, len(x.Items))
					}
					if longListHint(f.wire, true) != big {
						t.Fatal("missed list", name, seed, i)
					}
					if nshort+nlong == 0 {
						first = big
					} else if previous != big {
						transitions++
					}
					previous = big
					if big {
						dst = long
						nlong++
					} else {
						dst = short
						nshort++
					}
					fmt.Fprint(other, "L;")
				}
				fmt.Fprintf(dst, "%q/%q/%q/%v/%d/", f.service, f.kind, f.variant, f.evolved, f.size)
				var buf [8]byte
				binary.BigEndian.PutUint64(buf[:], uint64(len(f.wire)))
				dst.Write(buf[:])
				dst.Write(f.wire)
			}
			if first != previous {
				transitions++
			}
			fmt.Printf("ORDER %s %d %d %d %d %s %x %x %x\n", name, seed, nshort, nlong, transitions, tr.digest, short.Sum(nil), long.Sum(nil), other.Sum(nil))
		}
	}
}
