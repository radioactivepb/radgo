# Morning summary for Josh (PM draft, kept current overnight)

PM: session_0128EypZrNUQEEkJrpZq8BFe. Leads: RadTrace session_0128EypaL8agEjHsFTe99tm4, MentorSoft session_0128EypaaY1SL8tJPqBftfqz. Old leads idle (archive when you like): RadTrace session_0128EypaYM3ihxavqjJUtnFx, MentorSoft session_0128EypbF618MzVxTKkQXELH.

## Done overnight (PM verified against the repos)
- Both teams follow Josh's 7 tracking rules: labels bug/security/feature/needs-josh/blocked; TASKS.md gone; HANDOFF slimmed; library bugs tracked as blocked issues (radtrace #53-#55, #29; mentorsoft #6/#7).
- RadTrace 0.3.0: all security fixes merged on release/0.3; #51 (3 crashing PDFs) fixed and verified; QA passed on Linux; build reproducible from a clean clone. Every gate passed at release/0.3 44d121c (PM verified head; #51/#57/#59 closed). Reproducible: zip ca88fe5b…, exe 43e91ec3…. Accepted risks: #56 (~6 GB near-limit page), #60 (slow on many tiny text runs).

## Needs Josh
0. **RadTrace 0.3.0-rc1: yes to publish a draft prerelease?** On yes: release engineer builds from a fresh clone at 44d121c, checks hashes, publishes draft (zip + SHA256SUMS), deletes old v0.2.3-test3 draft (id 80); then Josh's Windows checklist (#40). Also OK to delete merged branches fix/hostile-pdf-r1-r3 and fix/hostile-pdf-r4-r5 (PM verified both contained in 44d121c)?
1. RadTrace sheet-size photo flow (design approved by reviewer, branch design/photo-sheet-size): adopt it? Questions: (3) per photo give sheet size, how printed, drawing scale if any, one ruler measurement; (15) starting thresholds: shape >10% off fails, 4-10% warns, check length >2% off stops; (16) are half-size sets (22x34 on 11x17) common? Note: D size can be 22x34 or 24x36 (look alike).
2. Blank DWGs: open the V1/V0 test files in the Autodesk viewer (radtrace #9, comment 370) and say which show a drawing.
3. Scorer calls (lead's, can overrule): layers counted by entity; "opens in AutoCAD" stays manual/pending.
4. Photo questions (earlier list of 12) and 25 photos; the two real PDFs (WO-40564, another print) for radtrace #3.
5. MentorSoft needs-josh issues: #13 code-signing cert, #14 no LICENSE / OFL font text in shipped zips, #15 Defender note on v3.2.2. Plus the Windows drive test (#2).
6. Library side: OK to ask the library team for a DWG read-back API (radtrace #30, #36 text/ocr exports)? Is the ODA spec copy in radlib's PROVENANCE the public one?
7. Projects: org owner switches for the new Projects on the work account (Capabilities "Chat and Cowork unified", Projects "Project coordinator").
