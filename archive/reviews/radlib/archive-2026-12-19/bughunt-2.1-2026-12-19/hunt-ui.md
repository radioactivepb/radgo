# Bug hunt Dec 19 2026: hunt-ui (Opus 5.5, medium), radui-go v2.1 + main

Base: origin/v2.1 f59ad23 and origin/main e3efe6f, in detached worktrees (since removed). About 35 substantive checks.

## Issues filed
- radui #294 (bug, size S, milestone v2.1.0): a bound TextField/TextArea (or `widget.Bind` with any setter that fires its On... callback) that normalizes in OnChange with SetText ends up with the field showing "DEF" while the Value keeps "def". This happens when the change comes from the Value (BindText or v.Set), because `binding.edited` drops every report while `applying` (binding.go:283-291). User edits are fine. Repro test failed as filed.

## Covered (binding layer, deep)
- binding.go read in full. Checked the Set/set pass loop, `from`/skip crediting, `again` restarts, the 1000-pass panic and its reset, Subscribe/cancel during notify (copy-on-write subs plus `dead`), newBinding's swap of `running` (Bind from inside a subscriber, apply panics), and edited's crediting while busy (view and non-view running). Also PostSet: coalescing, and the lock not being held across Post. Root.Post on a retired (closed-window) Root still runs, so a Value shared across windows does not get stuck with `posted` set when one window closes. All consistent with the docs, apart from #294.
- Every Bind... slot (26) checked for where edited is called and what apply does. Program setters that fire On... are TextField/TextArea SetText (the only bindSlot users; this is the #294 path) and Action.Run (reports through edited by design). The others use setters that do not call On....
- Action.BindChecked with menu/tray: no `*Checked` flips anywhere, so a click does not flip twice. The tray click path runs a.Run on the UI goroutine through Post.
- ListOf.BindItems: reorder (moveHook/movedHook), SetItems keeping the selection. DnD inserts are left to the app's OnDrop, so the app must set v itself (documented scope).
- Ran the existing TestBinding* with -race: pass.

## Covered (integration, lighter)
- radui #289 (main and v2.1): List PointerDown returns false for right presses. Walked every parent that can receive the bubbled press (Table header handler, Tree, Split, Expander, Tabs, ScrollView, CommandPalette). All of them gate on ButtonLeft or on position, so the press does not reach them. The rename slow-click and the drag state are not armed by a right press, and no capture is left behind. No regression found. Rightclick and List tests pass on main.
- radui #288 (test-only): the isolatedEnv WAYLAND_DISPLAY absolutising and the wltest SO_PEERCRED compositor probe. Logic is fine; testutil tests pass.
- DocumentController ConfirmClose/MayClose/Save/SaveAs state machine. App Quit/closeRefused/quitAsked. Action shortcuts across Roots (actionShortcut, keys slice reuse). Tray glue tick/posted.

## Unconfirmed suspicions (not filed)
- Tabs/SegmentedControl/NavView.BindSelected bound before pages or segments are added: Select(v) is ignored ("values outside are ignored"), and the view stays on 0 while v keeps, say, 2. This is documented, but the natural build order hits it.
- DocumentController: a second close request while the SaveAs file dialog from the first "Save changes?" is open shows a second "Save changes?" dialog, because `confirm` is cleared before Save. This is UX, not data loss. Not tested on a real portal.
- tray: if the app never calls Tray.Close, the wake goroutine outlives the loop (`posted` stays true after the loop ends). It is a small leak per tray.
- Value docs say a subscriber added during notification is "first called from the next change". A restart pass inside the same Set already calls it. Harmless.

## Not covered
- Per-feature packages line by line (other reviewers have those). Platform code (Win32/Cocoa). Multi-window e2e on a real display. GridView/TreeTable DnD across views. settings.go and keymap restore parsing beyond a skim.
