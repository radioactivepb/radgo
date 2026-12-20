# F6 fix notes (radlib #418-#425)
worktree /root/work/wt-f6 branch fix/f6-radlib off cf20455d. One commit per issue. Progress below.
#418 cbor: committed a6cb9b0. release notes do not list fixes -> untouched
#419 yaml: committed 4afd14f
#420 plist: committed e72b610
#421 sqlite: committed f4f4989
#422 markdown: committed a4a0a2a
#423 vectorize: committed 04f4b95
#424 font/shape: committed dc60225
#425 spell: committed 7b5b270. TODO: DECISIONS lines commit, gates, apicompat, push, remove worktree
gates: fmt/build/vet ok, 386+race on touched ok; running go test -short ./... and apicompat; head d1eb9e4
pushed d1eb9e4, apicompat 0 failing, short suite ok, worktree removed. DONE
