# F8 fix notes
worktree /root/work/wt-f8 branch fix/f8-encoding off 7e8dc556. Issues #440-#451 = P8ENC-1..12. One commit per issue. env: /root/work/f8env.sh, commit: /root/work/f8commit.sh <msgfile>. repro copies in /root/work/f8repro
encoding/yaml: keep the decode key path as a linked list (#440) -> 82518f4 (amended with DECISIONS)
encoding/plist: build the decode path only for an error (#441) -> 21195f7 (amended gofmt)
encoding/yaml: null into an interface holding a pointer sets it to nil (#442) -> f7f62a0
encoding/cbor: refuse a field behind a nil unexported embedded pointer (#443) -> eb11bbf
encoding/cbor: key a bignum map key by its bytes, not decimal text (#444) -> d560040
encoding/cbor: skip a typed nil pointer in a non-empty interface (#445) -> 162eec3
encoding/cbor, yaml, toml: refuse invalid UTF-8 in Marshal (#446) -> 64cc6f4
encoding/yaml, toml, plist: float32 range checks at the edges (#447) -> 98eb85e
encoding/yaml: refuse in Marshal what Unmarshal cannot read back (#448) -> 76f461c
encoding/toml: refuse out-of-range local dates and times in Marshal (#449) -> 7601bfe
encoding/plist: resolve embedded field name conflicts like encoding/json (#450) -> 46b3541
encoding/cbor, toml, yaml: keep the instant of a time on a round trip (#451) -> 04c03d9
all 12 committed (440-451) + DECISIONS + release notes. TODO: repro check, gates, apicompat, push, remove worktree
rebased (autosquash 386 test fix into #449): head e721548; gates fmt/build/vet/short(216 ok)/386/race ok. TODO apicompat, push
pushed e721548; apicompat vs origin/v2: 0 changes; vs v1.3.0: 0 failing (7 allowed, 34 compatible). worktree removed. DONE
