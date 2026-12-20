# v2-189 / v2-192 notes (engineer-senior Opus 5.5)
- worktree /root/work/wt-v2-189-variable-fonts off origin/v2 811d39c
- radlib sfnt Instance already does gvar/HVAR/MVAR. Named instances NOT exposed by radlib -> radlib branch v2-189-radlib-support (NamedInstances).
- Test font: radlib testdata jetbrainsmono-vf-subset.ttf / notosansmono-vf-subset.ttf (OFL) - copy into radui text/testdata.
- #189 DONE: radui v2-189-variable-fonts 8bd326d pushed (pins radlib 71d5478 = v2-189-radlib-support, NamedInstances). Issue comment posted with real-machine checks.
- #192 plan: coverage LUT in radui text (Skia-style, dst assumed opposite luminance), gamma 1.8 contrast 0.2, lum bucket in glyphKey; stem darkening by outline emboldening (FreeType curve) with stem measured from 'l'; Renderer.NoGamma / NoStemDarkening; off on darwin.
- #192 committed+pushed 6fab9df; gates pending
- #192 gates passed (vet 4 targets, 386, race text+widget, apicompat 0 failing); worktrees removed
- review2 fixes: 192 S1 pushed 50fc393; 189 LRU pushed fb96946; next 188 B1/S1/S2 then radlib re-pin
- 189: LRU fb96946, repin radlib b572b80 at 8ec1d3c; worktree removed
