# Benchmarks

## Critical workloads

Chosen from what the applications built on radgo spend their time in (their
imports of radgo, checked January 2027). The set is `scripts/bench-set.txt`.

| Used by | Workload | Benchmarks |
| --- | --- | --- |
| RadTerm | Terminal output, repaint, prompt drag | `radlib/text/vt`: Write*, RepaintSame, PromptDrag |
| Editors and coding apps (RadEdit, RadAgent) | Typing and scrolling in a code editor | `radui/widget`: CodeEditorType, CodeEditorView; `radlib/text/buffer` |
| Every widget app | Painting, long lists, text areas, text layout | `radui/widget`: RootPaint, VarListPaint100k, TextAreaType; `radui/text` |
| Data and search apps | Writes to the store, search | `radlib/storage/kv`: Put; `radlib/text/fts` |
| Files and transfers | Compression and hashing | `radlib/compress/lz4`, `snappy`, `lzma`, `bzip2`; `radlib/hash/xxhash` |
| Large files | Editing 10 MB files and 5 MB lines | `scripts/bench-set-big.txt`, weekly and manual runs |

## Running

```sh
scripts/bench.sh ab origin/main      # main against this checkout
scripts/bench.sh run /tmp/new.txt    # numbers for this checkout only
```

`ab` builds the test binaries of both trees, then runs each benchmark of one
and of the other in turns, eight times (`BENCH_COUNT`), 100 ms each
(`BENCH_TIME`). A package whose two binaries are equal is not run. Each tree
runs its own benchmark code, so a change to a benchmark changes its numbers.

## Baselines

The baseline is the base commit, measured in the same job. On a push that is
the branch's previous head; on the weekly and manual runs it is the last
release tag. Times are never compared across jobs or machines.

Allocations per operation hardly depend on the machine. For orientation, at
radgo 1.4 development, January 2027:

| Benchmark | allocs/op |
| --- | --- |
| vt WriteASCII, WriteColour, WriteUnicode | 17, 20, 29 |
| vt RepaintSame | 1434 |
| widget RootPaint, 1 and 2 | 5000, 5226 |
| widget CodeEditorType | about 1750 |
| widget TextAreaType | about 1150 |
| text DrawString | 63 |
| kv Put | 5 |
| lz4, snappy, xxhash | 0 |

## Thresholds

`internal/benchcmp` compares the runs pair by pair.

- **Allocations, the strict gate.** Fails when every head run allocates more
  than every base run and the median grew by more than 0.5%. So 3 to 4 fails,
  and a count that jitters between runs does not.
- **Time.** Fails when the median head/base ratio of the pairs is over 1.30
  and the Wilcoxon signed-rank test gives p < 0.01, which with eight pairs
  means head was slower in all eight. Over 1.10 with p < 0.05 is a warning.
- **Bytes per operation** only warn.

For a regression that is meant, add a `Bench-Allow: <regexp>` trailer to the
pushed commit, such as `Bench-Allow: RootPaint|CodeEditorType`.

A push that fails still becomes the base of the next push. The weekly run
against the last release shows what stayed.

## Environment variability

The runners are shared, and one job's speed depends on what else the host is
doing.

- Stored baselines did not work. On main in December 2026, packages that had
  not changed came out 60% to 190% slower than their baseline from days
  before, and RootPaint 129% slower. Run in turns on one machine, the same
  baseline and failing commits gave RootPaint -2% and CodeEditorType -3%,
  with equal allocations.
- The same commit against itself, in turns, on a loaded 4-core machine: no
  failure in 50 benchmarks, 2 warnings (+12% and +25%). Single medians moved
  by up to 30%, and one lzma benchmark by 90% without being significant.
- Allocation counts of a few benchmarks jitter, for example
  CodeEditorView/hints/set and lzma Decode, which use pools or goroutines.
  This is why every head run must be above every base run.
- A benchmark that runs only once in `BENCH_TIME` pays for warming pools and
  caches in that one run. Compare its allocations only with a run made the
  same way.
