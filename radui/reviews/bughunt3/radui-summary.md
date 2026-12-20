# Bug hunt 3: radui-go summary (main 6da7588, 2026-12-14 CT)

Gates on main: `CGO_ENABLED=0 go build ./...` clean, `go vet ./...` clean, `CGO_ENABLED=1 go test -race -short ./...` all packages pass.

34 confirmed bugs filed as radui-go issues #137-#170 (titles start "B3 <ID>"). 14 Medium, 20 Low; 11 carry the security label. One suspected item (WIN-9, Windows `creating` global shared across Apps) was not filed.

Medium: #137 WCORE-1, #138 WCORE-2, #139 WCORE-3 (sec), #142 WTEXT-1, #143 WTEXT-2 (sec), #144 WTEXT-3 (sec), #145 WTEXT-4, #153 PROTO-1, #154 PROTO-2 (sec), #155 PROTO-3 (sec), #158 WIN-1, #159 WIN-2 (sec), #160 WIN-3, #166 TGA-1, #167 TGA-2.
Low: #140 #141 #146-#152 #156 #157 #161-#165 #168-#170.

Area reports: radui-wcore.md, radui-wtext.md, radui-proto.md, radui-win.md, radui-tga.md. Repro tests: radui-repro-tests/ (drop into the matching package dir; they fail or log the bug on main).
