# Pass 4 confirming hunt: area LIBREST (radlib-go v2 b960936b)

Reviewer: engineer-reviewer and security auditor, Claude Opus 5.5 (medium effort). Read-only: nothing was pushed and no issues were filed. Worktree /root/work/p4-librest (removed at the end). Linux amd64 only.

**Verdict: Changes required.** One confirmed medium finding. No high findings. No crash or hang on untrusted input was found in this scope.

| ID | Severity | Labels | Evidence | Title |
|---|---|---|---|---|
| LIBREST-1 | medium | bug | failing test | media/ogg: Seek after a stream has reached its EOS page returns no packets (ReadPacket gives io.EOF) |

## LIBREST-1 (radlib-go, medium, bug) media/ogg: Seek after a stream has reached its EOS page returns no packets

**Where:** `media/ogg/reader.go:256-260` (`readPage`: `delete(rd.st, pg.Serial)` at the EOS page) together with `media/ogg/seek.go:136-149` (`Seek` resets the streams in `rd.order` but never puts them back into `rd.st`) and `reader.go:213-218` (a page whose serial is not in `rd.st` and has no BOS flag is dropped as a "stray page").

**What is wrong.** When a stream's EOS page is read, its entry is deleted from `rd.st` (so a chained file can reuse the serial). `Seek` then repositions the page reader and resets the `stream` structs in `rd.order`, but the map is not rebuilt, so every later page of that stream is not found in `rd.st`, is not BOS, and is thrown away. `ReadPacket` reads to the end of the file and returns `io.EOF`. `Seek` itself returns nil.

**Trigger:** read an Ogg file (any codec) to the end, then `Seek` to any time (also 0). The same happens for one track of a multi-stream file once that track's EOS page has been read (for example an audio stream that ends before the video), and for the first group of a chained file.

**Impact:** looping or replaying, or seeking back after the end in a player, silently gives no packets. This breaks the media.Seeker contract. matroska and mp4 handle the same sequence correctly (checked with the same test).

**Suggested fix:** in `Seek`, rebuild `rd.st` from `rd.order` for the streams of the group being sought (`x.id != 0`), and clear `ended`. Or keep ended streams in the map with `ended` set, and replace them only when a new BOS page uses the serial.

**Repro test, `media/ogg/zz_p4_librest_test.go`:**
```go
func TestFableP4SeekAfterEOS(t *testing.T) {
	r, err := NewReader(bytes.NewReader(p4OpusFile(t))) // 60 s Opus file from Writer, 0.1 s pages
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for {
		if _, err := r.ReadPacket(); err != nil {
			break
		}
		n++
	}
	if n != 3000 {
		t.Fatalf("first pass read %d packets", n)
	}
	for _, target := range []time.Duration{30 * time.Second, 0} {
		if err := r.Seek(1, target); err != nil {
			t.Fatal(err)
		}
		if _, err := r.ReadPacket(); err != nil {
			t.Errorf("after reading to EOF, Seek(1, %v) then ReadPacket: %v (want a packet)", target, err)
		}
	}
}
```
`go test -count=1 -run TestFableP4SeekAfterEOS ./media/ogg` at b960936b:
```
--- FAIL: TestFableP4SeekAfterEOS (0.03s)
    zz_p4_librest_test.go:51: after reading to EOF, Seek(1, 30s) then ReadPacket: EOF (want a packet)
    zz_p4_librest_test.go:51: after reading to EOF, Seek(1, 0s) then ReadPacket: EOF (want a packet)
FAIL
```

## Suspected or minor (not in the JSON)

- `media/ogg/seek.go:178-190` `restart()` builds the new reader with `NewReader`, so a `MaxPacket` set by `NewReaderOptions` or by hand goes back to 16 MiB after a Seek that lands before the first granule. I could not reach this path with Writer output, because header pages carry granule 0. If this path were taken, the result would be a spurious ErrTooLarge, or a lower limit that is lost.
- An intl/message fuzz run (new target, Parse plus FormatMessage, 60 s) showed 0 execs/s for about 30 s once. When the 98 cached corpus inputs were replayed, each ran in 0.09 s or less, and a second 90 s run kept about 30k execs/s. This is most likely minimisation or the shared CPUs, not a hang. No crash.
- `intl/message/style.go` `decimalPattern(".##")` sets MinimumIntegerDigits 1 where ICU prints ".5". This is cosmetic and not verified against ICU.

## Coverage (what this pass read, and how deeply)

| Package | Depth | Result |
|---|---|---|
| media/ogg | page.go, reader.go, seek.go, writer.go read fully; seek-after-EOF test | LIBREST-1 |
| media/matroska | reader.go step/block/unlace/Seek/alignKey/scanClusters read; ebml.go header; seek-after-EOF test passes | clean |
| media/mp4 | entries.go parseStsd/esds/aacInfo read; Seek read; seek-after-EOF test passes | clean |
| intl/message | parse.go, format.go, style.go, number_arg.go read fully; new fuzz target 150 s (no target existed) | clean |
| intl/locale | Parse, parseU/T, String, Canonical read (Node diff already in repo) | clean |
| intl/datetime | zone.go resolveZone/localZone/parseOffsetZone/isDaylight read; format.go, range.go, skeleton.go not read | clean |
| intl/duration | duration.go New/toRec/decimal read; FormatToParts not read | clean |
| intl/displaynames | tests only | - |
| web/fetch | fetch.go types, headers.go read fully (the loader is not written yet) | clean |
| web/css | anb.go read fully; math.go depth limits checked; selector, media, color, parse/token not read line by line (fuzzed in earlier passes) | clean |
| text/textenc | reader.go, textenc.go Decoder/encodeWith read; handlers.go not read | clean |
| text/regex | doc and limits read only (diffed with V8 in pass 1) | - |
| text/spell | word-length bounds checked only | - |
| text/hyphen | package tests only | - |
| app/update | update.go read fully (install.go read in pass 3) | clean |
| app/build | gosteps.go, ui.go runStep/tailBuffer/lineWriter read; app.go not read | clean |
| app/pack | not re-read (read fully in pass 3) | - |
| storage | only kv exists (out of scope) | - |

Pass-3 fixes in scope hold: `go test -count=1` of media/..., intl/message, duration, displaynames, locale, datetime, web/fetch, text/textenc, text/hyphen and app/update passes at b960936b (issue102/104/107/356 tests included), apart from the LIBREST-1 repro.

Not done: no 386, -race, Windows or macOS runs; no new differential runs; the parts marked "not read" above.
