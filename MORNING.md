# Josh's list (updated Dec 9, 3:30 PM CT)

## Now
- Nothing needs you. The Libraries team is working radlib and radui down to only the main branch. We'll talk about a release once that's done.

## Open decisions (whenever)
1. **RadTrace license** and the copyright holder's legal name (the draft says "Radon").
2. Which packages to bring in from RadTerm, gurl, radlux and radlink, if any.
3. Which real GPUs and Macs you have for graphics testing.
4. When to start a niton (browser) session.

## Tests for you, when it suits you
- **RadTrace 1.0.0-rc1**, once it resumes: re-test the O/0 fix on your own file, and open the DXFs in AutoCAD 2004. Until then, set `"version": "R2004"` in print2cad.json to get 2004-format files from test3.
- **Windows serial checklist**: the step 6 error text matters most.
- **DWG calibration** with dwg-calibration-49b4c25.zip.
- **RadPad Mac checks**: menus, submenu click, ⌘W on the last tab, VoiceOver.

## Optional
- app/update Windows test, the Defender submission, code signing, a tag-push allow rule, and removing the old token from your Claude preferences.

## Standing rules
- No new feature work until you say so. Paused features merge labelled EXPERIMENTAL, WORK IN PROGRESS.
- No release or tag without your OK.
- RadTrace and MentorSoft are paused; all effort is on RadLib and RadUI.
- The teams talk to each other in shorthand (SHORTHAND.md); only the PM writes to you, in plain English.
- Teams hand off through HANDOFF.md. Every .md file (HANDOFF, TASKS, MORNING, SHORTHAND, TEAM, DECISIONS, PLAN) lives in the repo, pushed to main, and stays current.
- "Halt and prepare for handoff" always means: stop at the nearest clean point, push unfinished work, update the .md files to brief the other team, clean up stale .md files, and push.

## Roadmap
- Print2CAD is now RadTrace, including the repo. RadTrace 2.0 adds photo → DXF/DWG.
