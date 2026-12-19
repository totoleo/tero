# Go compiler proposal draft · Faster read-only iteration over small maps

**Status**  Local design note and measurements for discussion. The Tero patch builds against the public Go API. No toolchain changes are required to run it.

## Problem

The Thrift Binary Protocol needs the length and bytes of every string key and value. For a small map, iteration setup can cost more than copying its contents. A codec often performs this work twice, first to compute a buffer size and then to write the message. The map can change between calls. Both passes must see current values.

A common case in our synthetic workloads is a repeated field of type `map[string]string`. Keys can remain stable, alternate, change in bursts, or be unique for every row. Predicting two short keys helps the first case but requires lookups, a cardinality check and a fallback. It also adds work when a key prediction fails.

## Proposed experiment

Optimize a restricted form of ordinary Go range inside the compiler and runtime. Start with loops that only accumulate lengths from string keys and values. Consider bounded copies into disjoint byte buffers separately. Preserve the public language and library surface.

```go
func wireBytes(m map[string]string) int {
    n := 6 + 8*len(m)
    for k, v := range m {
        n += len(k) + len(v)
    }
    return n
}
```

1. Have the compiler prove that the loop has no path that mutates the map through an alias or invokes arbitrary user code. Start with a narrow whitelist. Use ordinary iteration if the proof fails.
2. Let the runtime select eligible representations. For a map stored in one group, enumerate occupied slots with its own control-word, key and element accessors. Take key and value copies with the ordinary Go semantics. Keep the input live and respect randomized iteration policy.
3. Handle a nil or empty map normally. Use the ordinary iterator for unsupported representations, including a formerly large map that shrank to two entries. Small length alone does not describe storage.
4. Preserve race, sanitizer and instrumentation behavior. Restrict the initial experiment to normal builds until instrumented builds have equivalent behavior. Keep all layout-dependent code within Go. The compiler must preserve standard behavior if a map can be modified during the loop.

The first implementation could optimize just the length accumulator above. That would establish whether a very small compiler change pays for itself before extending the recognized forms. This does not change caller-owned maps, require an immutable map type, or place work on the consumer.

## Evidence and limits

A process-local Go build overlay lets the benchmark read the current entries by value through the runtime's own group accessors. It accelerates both size calculation and writing. It cannot establish the gain of a compiler pass that only handles one loop. The overlay's helper is a measuring instrument. Its view has no public lifetime, aliasing or mutation contract and must stay out of production code.

| Synthetic workload | Go 1.26.12 | Go 1.27.5 |
|---|---:|---:|
| 60% small RPC service, 30% feed, 10% batch | 1.311× | 1.323× |
| 20% extra nested containers | 1.304× | 1.301× |
| Long list of pointer-valued structs | 1.521× | 1.479× |

These are paired wall-clock throughput ratios for complete size calculation plus writing into a reusable buffer. Both builds in each comparison used the same Tero code before adding the isolated read helper. See [Go 1.26 records](raw/encoding/gains.csv) and [Go 1.27 records](raw/release/gains.csv). The workloads are synthetic. No service traces are required.

A separate experiment also specializes traversal of `map[int32][]map[string]string`. With 64 outer keys, one table per list and two entries per table, the combined prototype measured 11.072× against Tero PR #6 on Go 1.26.12. On Go 1.27.5 the analogous result was 10.515× against PR #6 and 2.020× against PR #8. The latter already includes faster ordinary traversal. The older baseline cannot handle one of our other required shapes. These results describe one input shape and several changes together. [Traversal breakdown](raw/group127/gains.csv) · [Key-pattern controls](raw/grouped/gains.csv)

## What changes when the application already appends directly?

We also compared the read helper plus the grouped loop against the same Tero revision with the stock Go compiler. The process on each side used the same public writer. All writers had sufficient output capacity. In the size-and-write path, the helper can affect both traversals. In the append path, only one traversal is normally needed.

| Synthetic workload | Size and write | Append | Decode with reuse, edit and append |
|---|---:|---:|---:|
| Fleet | 1.322× | 1.197× | 1.062× |
| Plus5 | 1.337× | 1.206× | 1.059× |
| Plus20 | 1.296× | 1.174× | 1.052× |

[Paired measurements](raw/joined/gains.csv) used four seeds and six rounds per seed, Go 1.26.12 on Linux amd64. For Plus20 the order-statistic interval for the append-only comparison was 1.106–1.256×. Application work can dilute the gain further. The separate length-only compiler experiment proposed here would affect an even narrower part of the pipeline. The full read-helper measurements cannot establish the size of that effect.

## Acceptance criteria

- Run ordinary range, the compiler experiment, the existing two-key predictor and a generic fallback on the same input corpus. Report size-only, write-only, two-pass encoding, direct append and complete read–edit–write.
- Exercise sizes from zero through two groups, deletions leaving holes, growth followed by shrinkage, iteration after updates, concurrent readers, mutation through aliases, unknown calls in the loop, strings containing zero bytes and long values. Include randomized map order and correct behavior on return or break.
- Validate under GC pressure, with checkptr and supported instrumentation. Compare the emitted instructions and binary size. Reject any change that perturbs ordinary mutating loops or exposes private layout, retains user memory beyond the operation, or requires an application-side promise outside existing Go semantics.
- Measure on physical amd64 and arm64 hosts with several independent seeds and report allocations. Keep a general-size regression suite and quantify compile-time cost. The current measurements cover amd64. Emulated arm64 checks establish functional behavior only.

## Reproduce the exploratory results

Use the exact Go toolchain required by the experiment, in the root of this lab package. The runner builds in temporary directories. The [overlay instructions](opt-in/README.md) document source checks and limitations.

```sh
OUT=$(mktemp -d)
python3 -B rerun.py encoding "$OUT/read" --allow-probe
python3 -B rerun.py grouped "$OUT/read-and-fold" --allow-probe
python3 -B rerun.py joined "$OUT/read-and-append" --allow-probe
```

