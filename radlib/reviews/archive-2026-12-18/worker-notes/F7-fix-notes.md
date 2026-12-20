# F7 fix notes
worktree /root/work/wt-f7 branch fix/f7-radlib off d1eb9e4f. Issues #426-#438 = P7FMT-1..10, P7TXT-1..3. One commit per issue.
#426 yaml committed
encoding/ini: group a section's keys by name once in Unmarshal (#427) -> bdb32e0
encoding/toml, encoding/yaml: refuse an integer a float32 cannot hold (#428) -> 650d205
encoding/vcard: write a lone CR in a 4.0 parameter value as ^n (#429) -> b329798
encoding/desktopentry: leave out names that would not read back (#430) -> bb1efa4
compress/lzma: compare match distances in int64 (#431) -> d7f28a6
compress/lzma, compress/xz: limit the dictionary a reader accepts (#432) -> 93cbed6
#432: lzma+xz MaxDictSize done; sevenzip/zipx-known-size pass -1 (flag to lead). TODO #433-#438, DECISIONS commit, gates, push
compress/brotli: a block count that runs out with one block type (#433) -> 0ed5e39
compress/xz: return from Read with an empty buffer (#434) -> 0b75857
doc/pdf: return an error from Writer.Image for an image too large (#435) -> 5c75731
#433 #434 #435 committed; TODO regex #436-438, DECISIONS commit, gates, push
text/regex: fold a back reference by code point in u/v mode (#436) -> 592b2c6
text/regex: Oniguruma '.' leaves only 
 out of its first set (#437) -> 84b18d0
text/regex: Oniguruma  and \B read whole code points (#438) -> 45a3cda
all 13 committed + DECISIONS. TODO gates (fmt, build, vet, test -short ./..., 386 + race touched, apicompat x2), push, remove worktree
pushed 81ad0b6; gates: fmt/build/vet ok, short suite ok (216 pkgs), 386 + race touched ok, apicompat v1.3.0 0 failing, vs origin/v2 10 additions only; worktree removed. DONE
