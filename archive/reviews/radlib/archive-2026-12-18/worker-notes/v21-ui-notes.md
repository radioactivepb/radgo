# radui 2.1 window features (#187, #186) - engineer-senior notes
Env: source /root/work/v21-ui-env.sh
## #187 branch v2-187-window-size-icon-monitors, worktree /root/work/wt-187
Design: Window.SetSize/SetMinSize/SetMaxSize/SetIcon return error; App.Monitors() ([]Monitor, error); Window.Monitor() (Monitor,bool); MonitorEvent.
Unsupported -> errors matching errors.ErrUnsupported.
Status: DONE head 34b0c4f (fake split into shared wlfake_linux_test.go, copied identical to #186) (worktree removed). gates all green (vet 5 plats, short ./..., 386, race, apicompat 0 failing 14 compatible, X11 Xvfb e2e, fake wayland). Earlier: 7224544 pushed: API + 4 backends + tests (fake, wl logic, wire, X11 Xvfb e2e). TODO: fake wayland compositor test?, example, docs (DECISIONS, window doc, staging note), gates (race, 386, apicompat)
## #186 branch v2-186-rich-clipboard, worktree /root/work/wt-186
Status: DONE head 26233f5, worktree removed. Gates green: vet 5 plats, short ./..., 386, race window/widget/x11/examples, Xvfb e2e, apicompat 0 failing 15 compatible. Issue comments posted on #186 #187.
