<#
 run-smoke.ps1 - v1.2.0 smoke tests as a factory acceptance test (Windows 11 ARM, PowerShell 5.1+).
 Source of truth: v1.2.0-smoke-tests.md. Commands are copied from it unchanged.

 Run:  powershell -ExecutionPolicy Bypass -File .\run-smoke.ps1 [-AutoOnly | -ManualOnly] [-Only W3,W5]
   -AutoOnly    run only the automatic items (no prompts, no windows)
   -ManualOnly  run only the visual (manual) items, skip the automatic ones

 Dev options (testing the script itself): $env:RADTEST_SRC (clone from <dir>\<repo>),
 $env:RADTEST_DIR (work dir instead of $HOME\radtest-1.2), $env:RADTEST_GOTOOLCHAIN.
#>
param(
    [switch]$AutoOnly,
    [switch]$ManualOnly,
    [string]$Only = ""
)

if ($AutoOnly -and $ManualOnly) { Write-Host "-AutoOnly and -ManualOnly cannot be used together."; exit 2 }

$RadlibCommit = "8829a367"
$RaduiCommit  = "09ba441"
$Base   = if ($env:RADTEST_DIR) { $env:RADTEST_DIR } else { Join-Path $HOME "radtest-1.2" }
$LogDir = Join-Path $Base "logs"
$Lib    = Join-Path $Base "radlib-go"
$UI     = Join-Path $Base "radui-go"
$OnlyList = @()
if ($Only) { $OnlyList = @($Only.ToUpper().Replace(" ", "").Split(",") | Where-Object { $_ }) }

$AutoIds   = @("W1","W2","W3","W4","W5","W6","W7","W8")
$ManualIds = @("WG1","WG2","WG3","WG4","WG5")

$script:Results = New-Object System.Collections.ArrayList
$script:CurLog = ""
$script:LastRc = 0
$script:LastLines = @()
$script:AppProc = $null
$script:AppKey = ""
$script:AppLog = ""
$script:DisplayScale = ""
$StartTs = Get-Date -Format "yyyy-MM-dd HH:mm:ss"
$DateStamp = Get-Date -Format "yyyy-MM-dd"
$Report = Join-Path $Base "smoke-report-windows-$DateStamp.md"
$script:GoVersion = ""
$script:LibRev = "unknown"
$script:UiRev = "unknown"
$Interactive = (-not $AutoOnly) -and [Environment]::UserInteractive
$script:AutoOnlyEff = (-not $Interactive)
if ($ManualOnly -and $script:AutoOnlyEff) { Write-Host "-ManualOnly needs an interactive PowerShell window to ask you questions, and none is available."; exit 2 }

function Selected([string]$id) {
    if ($OnlyList.Count -eq 0) { return $true }
    return ($OnlyList -contains $id)
}

function Record([string]$id, [string]$title, [string]$res, [string]$note, [string]$log, [string]$kind) {
    [void]$script:Results.Add([pscustomobject]@{ Id = $id; Title = $title; Result = $res; Note = $note; Log = $log; Kind = $kind })
    $resColor = switch ($res) { "PASS" { "Green" } "FAIL" { "Red" } default { $null } }
    Write-Host ("  -> {0}: " -f $id) -NoNewline
    if ($resColor) { Write-Host $res -ForegroundColor $resColor -NoNewline } else { Write-Host $res -NoNewline }
    Write-Host (" {0}" -f $(if ($note) { "($note)" } else { "" }))
}

# RunLog DIR EXE ARGS... : output to screen and CurLog (UTF-8); sets LastRc and LastLines.
function RunLog([string]$dir, [string]$exe, [string[]]$cmdArgs) {
    $header = '$ (cd ' + $dir + '; ' + $exe + ' ' + ($cmdArgs -join ' ') + ')'
    Write-Host $header
    Add-Content -LiteralPath $script:CurLog -Value $header -Encoding UTF8
    Push-Location $dir
    $log = $script:CurLog
    try {
        $lines = & $exe @cmdArgs 2>&1 | ForEach-Object {
            $l = "$_"
            Add-Content -LiteralPath $log -Value $l -Encoding UTF8
            Write-Host $l
            $l
        }
        $script:LastRc = $LASTEXITCODE
    } finally { Pop-Location }
    $script:LastLines = @($lines)
    Add-Content -LiteralPath $log -Value ("[exit " + $script:LastRc + "]") -Encoding UTF8
}

function BeginItem([string]$id, [string]$title) {
    Write-Host ""
    Write-Host "[$id] $title   (AUTOMATIC)"
    $script:CurLog = Join-Path $LogDir "$id.log"
    Set-Content -LiteralPath $script:CurLog -Value "" -Encoding UTF8
}

function CountMatch([string]$pattern) {
    return @($script:LastLines | Where-Object { $_ -match $pattern }).Count
}

# ---------- setup ----------
$env:GOPRIVATE = "git.radon.win"
$env:GOTOOLCHAIN = $(if ($env:RADTEST_GOTOOLCHAIN) { $env:RADTEST_GOTOOLCHAIN } else { "go1.26.12" })
$env:CGO_ENABLED = "0"
if (Test-Path Env:GOARCH) { Remove-Item Env:GOARCH }
if (Test-Path Env:GODEBUG) { Remove-Item Env:GODEBUG }

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    Write-Host "ERROR: 'go' is not installed (or not on PATH)."
    Write-Host "Install it with:  winget install GoLang.Go Git.Git   then open a NEW PowerShell window and re-run."
    exit 1
}
if (-not (Get-Command git -ErrorAction SilentlyContinue)) {
    Write-Host "ERROR: 'git' is not installed. Install it with:  winget install Git.Git   then open a NEW PowerShell window."
    exit 1
}
New-Item -ItemType Directory -Force -Path $LogDir | Out-Null

Write-Host "== v1.2.0 smoke test (windows) =="
Write-Host "Work dir: $Base"
Write-Host "Toolchain: GOTOOLCHAIN=$($env:GOTOOLCHAIN) (Go may download it on first use; this can take a minute)"
$script:GoVersion = (& go version 2>&1 | ForEach-Object { "$_" }) -join " "
if ($LASTEXITCODE -ne 0) { Write-Host "ERROR: 'go version' failed: $($script:GoVersion)"; exit 1 }
Write-Host $script:GoVersion

function SyncRepo([string]$name, [string]$commit) {
    $dir = Join-Path $Base $name
    if ($env:RADTEST_SRC) { $url = Join-Path $env:RADTEST_SRC $name } else { $url = "https://git.radon.win/radon/$name.git" }
    if (Test-Path (Join-Path $dir ".git")) {
        Write-Host "Updating $name ..."
        & git -C $dir fetch -q origin
        if ($LASTEXITCODE -ne 0) { Write-Host "ERROR: git fetch failed for $name"; return $false }
    } else {
        Write-Host "Cloning $name from $url ..."
        & git clone -q $url $dir
        if ($LASTEXITCODE -ne 0) { Write-Host "ERROR: git clone failed for $name (if it asks for a login, use your usual git credentials)"; return $false }
    }
    & git -C $dir checkout -q --detach $commit
    if ($LASTEXITCODE -ne 0) { Write-Host "ERROR: cannot check out $commit in $name (local changes?)"; return $false }
    $full = (& git -C $dir rev-parse HEAD) | Select-Object -First 1
    if (-not $full.StartsWith($commit)) { Write-Host "ERROR: $name is at $full, expected $commit"; return $false }
    Write-Host ("  {0} at {1} (expected {2})" -f $name, ((& git -C $dir rev-parse --short=8 HEAD) | Select-Object -First 1), $commit)
    return $true
}
if (-not (SyncRepo "radlib-go" $RadlibCommit)) { exit 1 }
if (-not (SyncRepo "radui-go" $RaduiCommit)) { exit 1 }
$script:LibRev = (& git -C $Lib rev-parse --short=8 HEAD) | Select-Object -First 1
$script:UiRev = (& git -C $UI rev-parse --short=8 HEAD) | Select-Object -First 1
$script:GoVersion = (& go version 2>&1 | ForEach-Object { "$_" }) -join " "

# ---------- automatic items ----------
function Item-W1 {
    $id = "W1"; $title = "Short tests, both repos"; $res = "PASS"; $notes = ""
    BeginItem $id $title
    foreach ($repo in @($Lib, $UI)) {
        RunLog $repo "go" @("test","-short","-count=1","./...")
        $bad = CountMatch 'FAIL|panic'
        if ($script:LastRc -ne 0 -or $bad -ne 0) { $res = "FAIL"; $notes += " $(Split-Path $repo -Leaf): exit $($script:LastRc), $bad FAIL/panic line(s)." }
    }
    if ($res -eq "PASS") { $notes = "no FAIL/panic lines in either repo" }
    Record $id $title $res $notes.Trim() $script:CurLog "auto"
}

function Item-W2 {
    $id = "W2"; $title = "[was v1.1.1] #185 the Josh-found list"; $res = "PASS"; $notes = ""
    BeginItem $id $title
    RunLog $Lib "git" @("status","--short")
    $dirty = @($script:LastLines | Where-Object { $_.Trim() }).Count
    if ($dirty -ne 0) { $res = "FAIL"; $notes += " git status not clean ($dirty line(s))." }
    RunLog $Lib "go" @("test","-short","-count=1","./sys/fswatch","./net/httpcache","./app/...","./archive/...","./sys/dirs","./image/svg","./text/spell","./font/sysfont")
    $nok = CountMatch '^ok'
    $nbad = CountMatch '^(FAIL|---\s*FAIL|panic)'
    if ($script:LastRc -ne 0 -or $nbad -ne 0 -or $nok -eq 0) { $res = "FAIL"; $notes += " go test exit $($script:LastRc), $nok ok line(s), $nbad failure line(s)." }
    if ($res -eq "PASS") { $notes = "clean tree; $nok ok line(s), no failures" }
    Record $id $title $res $notes.Trim() $script:CurLog "auto"
}

function Item-W3 {
    $id = "W3"; $title = "[was v1.1.1] #185 app/build"; $res = "PASS"; $notes = ""
    BeginItem $id $title
    RunLog $Lib "go" @("test","-count=1","-run","TestGoSteps|TestAppPreset","-v","./app/build")
    $p1 = CountMatch '^--- PASS: TestGoSteps'
    $p2 = CountMatch '^--- PASS: TestAppPreset'
    $sk = CountMatch 'SKIP'
    if ($script:LastRc -eq 0 -and $p1 -ge 1 -and $p2 -ge 1 -and $sk -eq 0) {
        $notes = "TestGoSteps and TestAppPreset PASS"
    } elseif ($script:LastRc -eq 0 -and $sk -gt 0) {
        Write-Host "Skipped on this arch; re-running with GOARCH=amd64 as the smoke list says."
        $env:GOARCH = "amd64"
        try { RunLog $Lib "go" @("test","-count=1","-run","TestGoSteps|TestAppPreset","-v","./app/build") } finally { Remove-Item Env:GOARCH }
        $p1 = CountMatch '^--- PASS: TestGoSteps'; $p2 = CountMatch '^--- PASS: TestAppPreset'
        if ($script:LastRc -eq 0 -and $p1 -ge 1 -and $p2 -ge 1) { $notes = "skipped on arm64; PASS with GOARCH=amd64" }
        else { $res = "FAIL"; $notes = "skipped on arm64; GOARCH=amd64 rerun failed (exit $($script:LastRc))." }
    } else {
        $res = "FAIL"; $notes = "exit $($script:LastRc); output shows the nested build error text (see log)."
    }
    Record $id $title $res $notes $script:CurLog "auto"
}

function Item-W4 {
    $id = "W4"; $title = "app/update over a running executable"; $res = "PASS"; $notes = ""
    BeginItem $id $title
    $exe = Join-Path $Base "update.test.exe"
    RunLog $Lib "go" @("test","-c","-o",$exe,".\app\update")
    if ($script:LastRc -ne 0 -or -not (Test-Path $exe)) {
        Record $id $title "FAIL" "go test -c failed (exit $($script:LastRc))" $script:CurLog "auto"; return
    }
    $len1 = (Get-Item $exe).Length
    Add-Content -LiteralPath $script:CurLog -Value "length before: $len1" -Encoding UTF8
    RunLog $Base $exe @("-test.run","TestApplyRunningExecutable","-test.v")
    $pass1 = CountMatch '^--- PASS: TestApplyRunningExecutable'
    $len2 = (Get-Item $exe).Length
    Add-Content -LiteralPath $script:CurLog -Value "length after: $len2" -Encoding UTF8
    Write-Host "length before $len1, after $len2"
    if ($script:LastRc -ne 0 -or $pass1 -lt 1) { $res = "FAIL"; $notes += " first run: exit $($script:LastRc), PASS lines $pass1." }
    if ($len2 -ne ($len1 + 7)) { $res = "FAIL"; $notes += " length changed by $($len2 - $len1), expected +7." }
    $old1 = @(Get-ChildItem -Force -Path $Base -Filter ".update.test.exe.old-*" -ErrorAction SilentlyContinue).Count
    Add-Content -LiteralPath $script:CurLog -Value "leftover .old files after first run: $old1" -Encoding UTF8
    RunLog $Base $exe @("-test.run","TestApplyRunningExecutable","-test.v")
    $pass2 = CountMatch '^--- PASS: TestApplyRunningExecutable'
    if ($script:LastRc -ne 0 -or $pass2 -lt 1) { $res = "FAIL"; $notes += " second run: exit $($script:LastRc), PASS lines $pass2." }
    $old2 = @(Get-ChildItem -Force -Path $Base -Filter ".update.test.exe.old-*" -ErrorAction SilentlyContinue).Count
    Add-Content -LiteralPath $script:CurLog -Value "leftover .old files after second run: $old2" -Encoding UTF8
    if ($res -eq "PASS") { $notes = "PASS twice; length +7; leftovers old files: after run 1 = $old1, after run 2 = $old2 (expected leftover then cleaned up)" }
    Record $id $title $res $notes.Trim() $script:CurLog "auto"
}

function Item-W5 {
    $id = "W5"; $title = "#203 urilist LocalOnly and #161 ffi on 386"; $res = "PASS"; $notes = ""
    BeginItem $id $title
    RunLog $Lib "go" @("test","-count=1","-v","-run","TestFilePathLocalOnly","./encoding/urilist")
    $p = CountMatch '^--- PASS: TestFilePathLocalOnly'
    if ($script:LastRc -ne 0 -or $p -lt 1) { $res = "FAIL"; $notes += " urilist: exit $($script:LastRc), PASS lines $p." }
    $env:GOARCH = "386"
    try { RunLog $Lib "go" @("test","-short","-count=1","./sys/ffi/...") } finally { Remove-Item Env:GOARCH }
    $nok = CountMatch '^ok'
    if ($script:LastRc -ne 0 -or $nok -lt 1) { $res = "FAIL"; $notes += " ffi 386: exit $($script:LastRc), $nok ok line(s)." }
    if ($res -eq "PASS") { $notes = "urilist PASS; ffi 386 ok" }
    Record $id $title $res $notes.Trim() $script:CurLog "auto"
}

function Item-W6 {
    $id = "W6"; $title = "sys/fileop on NTFS, case-insensitive"; $res = "PASS"; $notes = ""
    BeginItem $id $title
    $cf = Join-Path $Base ("casefold-" + [guid]::NewGuid().ToString("N").Substring(0,8))
    New-Item -ItemType Directory -Force -Path $cf | Out-Null
    $env:RADLIB_FILEOP_CASEFOLD_DIR = $cf
    try { RunLog $Lib "go" @("test","-count=1","-v","-run","CaseInsensitive","./sys/fileop") }
    finally { Remove-Item Env:RADLIB_FILEOP_CASEFOLD_DIR; Remove-Item -Recurse -Force -LiteralPath $cf -ErrorAction SilentlyContinue }
    if ($script:LastRc -ne 0) { $res = "FAIL"; $notes += " go test exit $($script:LastRc)." }
    foreach ($t in @("TestCaseInsensitiveDestination","TestCaseInsensitiveMerge","TestCaseInsensitiveExistingFolderIsAsked")) {
        if ((CountMatch ("^--- PASS: " + $t + " ")) -lt 1) { $res = "FAIL"; $notes += " $t did not PASS." }
    }
    if ((CountMatch 'SKIP') -gt 0) { $res = "FAIL"; $notes += " SKIP seen." }
    if ($res -eq "PASS") { $notes = "three PASS lines, no SKIP" }
    Record $id $title $res $notes.Trim() $script:CurLog "auto"
}

function Item-W7 {
    $id = "W7"; $title = "#49 Windows part (win32/serial stack growth)"; $res = "PASS"; $notes = ""
    BeginItem $id $title
    RunLog $Lib "go" @("test","-count=1","-v","-run","TestCallPointerSurvivesStackGrowth","./sys/win32","./sys/serial")
    $p = CountMatch '^--- PASS: TestCallPointerSurvivesStackGrowth'
    $nok = CountMatch '^ok'
    if ($script:LastRc -ne 0 -or $p -lt 1 -or $nok -lt 2) { $res = "FAIL"; $notes += " step 1: exit $($script:LastRc), PASS lines $p, ok lines $nok (expected 2)." }
    $env:GOARCH = "386"
    try { RunLog $Lib "go" @("test","-count=1","-run","TestCallPointerSurvivesStackGrowth","./sys/win32","./sys/serial") } finally { Remove-Item Env:GOARCH }
    if ($script:LastRc -ne 0 -or (CountMatch '^FAIL') -gt 0) { $res = "FAIL"; $notes += " step 2 (386): exit $($script:LastRc)." }
    RunLog $Lib "go" @("test","-count=1","./sys/serial")
    if ($script:LastRc -ne 0 -or (CountMatch '^ok') -lt 1) { $res = "FAIL"; $notes += " step 3: exit $($script:LastRc)." }
    if ($res -eq "PASS") { $notes = "all three steps ok" }
    Record $id $title $res $notes.Trim() $script:CurLog "auto"
}

function Item-W8 {
    $id = "W8"; $title = "[was v1.1.1] #85 radui window on 32-bit"; $res = "PASS"; $notes = ""
    BeginItem $id $title
    $env:GOARCH = "386"
    try { RunLog $UI "go" @("test","-v","-short","-count=1","./window") } finally { Remove-Item Env:GOARCH }
    $crash = CountMatch '0xc0000409'
    $okline = CountMatch '^(ok|PASS)'
    Write-Host "(last 15 lines above are what the smoke list asks for; full output is in the log)"
    if ($script:LastRc -ne 0 -or $crash -gt 0 -or $okline -lt 1) {
        $res = "FAIL"; $notes = "exit $($script:LastRc), exit status 0xc0000409 lines: $crash."
        Write-Host "Retrying with GODEBUG=asyncpreemptoff=1 as the smoke list says."
        $env:GOARCH = "386"; $env:GODEBUG = "asyncpreemptoff=1"
        try { RunLog $UI "go" @("test","-v","-short","-count=1","./window") } finally { Remove-Item Env:GOARCH; Remove-Item Env:GODEBUG }
        if ($script:LastRc -eq 0 -and (CountMatch '0xc0000409') -eq 0) { $notes += " Passes with GODEBUG=asyncpreemptoff=1." }
        else { $notes += " Still fails with GODEBUG=asyncpreemptoff=1 (exit $($script:LastRc))." }
    } else { $notes = "ok/PASS, no 0xc0000409" }
    Record $id $title $res $notes $script:CurLog "auto"
}

function Run-Auto {
    Write-Host ""; Write-Host "######## AUTOMATIC ITEMS ########"
    foreach ($id in $AutoIds) {
        if (-not (Selected $id)) { continue }
        & ("Item-" + $id)
    }
}

# ---------- manual items ----------
$ManualTitle = @{
    WG1 = "G1 #27 right to left"
    WG2 = "G2 #27 controls (same run as G1)"
    WG3 = "G3 #112 wrapping"
    WG4 = "G4 #28/#113/#114 code editor"
    WG5 = "G5 #29/#108 superscript and images"
}
# Instruction text: always printed in Cyan (no other output uses Cyan).
$ManualText = @{
    WG1 = @'
What to do (the "radui-go widgets" window opens in right-to-left mode, which is a mirror image of the normal layout):
1. Look at the row of tabs under the toolbar. Look at the first rows of buttons in the Controls tab.
2. Click the tab "Controls". Press the Left arrow key once, then once more. Press the Right arrow key once.
3. Click the tab "Lists". Look at the three lists: a long list of "Row 1, Row 2, ...", a small tree (src, docs, go.mod) and a short list of five tasks. Move the mouse wheel over the long list once so its thin scroll bar shows.
4. Click the tab "Controls". Right-click on empty page space near the left edge of the window (for example beside the "Buttons" heading, at the far left).
5. Press Escape to close any menu that opened.
6. Click File (the menu bar is inside the window, under the title bar). Look where its list hangs. Click Recent in that list and look where the next list opens. Press Escape twice.
7. Click View in the menu bar under the window's title bar, then click "Right to left" (it has a tick mark). Look at the window. Click View, then "Right to left" again.
You should see:
- Step 1: the tab order runs from the right: Controls is the right-most tab, then Text, Lists, Data, Markdown, Code, More, and Theme at the far left. In the Controls tab the first button row starts at the right (Normal is right-most), and the headings are at the right. The toolbar starts at the right too (new-file icon at the right end, gear at the left end).
- Step 2: after the first Left arrow the Text tab is selected, after the second the Lists tab, then Right goes back to Text: the arrows move the selection the way the tabs look on screen.
- Step 3: the long list is the right-most of the three, the tasks list the left-most; the scroll bar sits on the left edge of the long list.
- Step 4: a small box with one entry, "Context menu item", opens next to the mouse and is completely visible inside the screen.
- Step 6: File is the right-most menu title; its list hangs from the right end of the File title (lined up with the window's right edge), and the Recent list opens to the left of the File list.
- Step 7: the first click turns the window into the normal left-to-right layout (Controls is the left-most tab, the status bar at the bottom says "Left to right"); the second click mirrors it again (status bar: "Right to left: rows, forms, tabs, menus and scroll bars are mirrored").
It's a FAIL if:
- the tabs, button rows, headings or toolbar read left to right instead of from the right;
- Left or Right selects the tab on the opposite side from the arrow you pressed;
- the box in step 4 is cut off by the screen edge or does not open;
- the View > Right to left tick does not switch the layout.
'@
    WG2 = @'
What to do (same window as before, still in right-to-left mode):
1. Click the tab "More". At the top are two things side by side: a month calendar and a colour picker.
2. Calendar: look at the row of day names (Sun Mon Tue ...) above the dates and at the two small arrows beside the month name. Click the arrow at the right end of that row once.
3. Colour picker: under its big coloured square are a round colour dot and two thin bars (the upper one is a rainbow, the lower one is a chequered fade). Click the far right end of the rainbow bar. Then hold the Shift key and press the Left arrow key 6 times.
4. Click the tab "Controls". Find the heading "Values": below it is a slider with a round knob and a number at its other end (it starts at 40). Click the knob once (the number may change by 1 or 2), note the number, then press the Left arrow key once.
5. Find the toolbar under the window's top: hover the mouse over the two curved-arrow icons (the tooltip says Undo, then Redo) and look at which way each arrow head points.
6. Click the tab "Data". On the left of the page (the table of files is at the right) is a form named Options with a box labelled "Copies" (it shows 1). Click in the Copies box, press Ctrl-A to select its text, type: -5 and look at the box, then press Return and look at it again. (The lowest number this box accepts is 1.)
7. Click the tab "Text". Click the small "Your name" box, and type: 12 34 (with the space).
You should see:
- Step 2: the day names run from the right: the first weekday (Sun in the US; Mon in many other regions) is at the right end and the last at the left end. The arrow at the right end points right and goes to the previous month (the month name changes to the earlier month); the left one points left and goes to the next month.
- Step 3: the rainbow bar reads from the right: red at the right end, then yellow, green, blue, and pink or red again at the left end. Clicking the right end makes the dot dark red. Six Shift+Left presses turn the dot from dark red to dark yellow (olive) and move the bar's knob to the left.
- Step 4: the knob is closer to the right end than the left end (40 of 100 counted from the right), the blue fill runs from the right edge to the knob; pressing Left raises the number by 1 and moves the knob a little to the left.
- Step 5: the Undo arrow head points to the right and the Redo arrow head to the left, the opposite of the normal left-to-right layout.
- Step 6: while typing, the box shows -5 with the minus sign at the left of the 5 (not 5-). After you press Return the box changes to 1, because 1 is the lowest allowed number.
- Step 7: the box shows 12 34 in that order, pushed to the right edge of the box (not 34 12).
It's a FAIL if:
- the first weekday is at the left;
- the knob or the numbers move the wrong way (Left lowers the number or moves the knob right);
- the red end of the rainbow is not at the right end;
- the Copies box shows 5- or does not go back to 1 after Return, or shows 34 12 in step 7.
'@
    WG3 = @'
What to do (same window as before, still in right-to-left mode):
Before you start: this script has copied a test line to the clipboard: the same Arabic and Hebrew words repeated eight times, with hyphens and the Latin letters AV in between.
1. Click the tab "Text". Click inside the big white box (it starts with "Type here. This area wraps long lines").
2. Press Ctrl-A to select everything, then press Ctrl-V to paste. The box now holds the test line, written from right to left and wrapped over two or more lines.
3. Slowly drag the right edge of the window to the left until the window will not get any narrower. Then slowly drag it back to the right. Do this twice, and each time stop now and then to look at the end of each line (at the left end of the box).
You should see:
- At every width, every line sits completely inside the box: no letter is cut off or touches the box edge or the scroll bar.
- A word moves to the next line only when it would not fit: the empty space left at the end of a line is always smaller than the first word of the next line.
It's a FAIL if:
- a letter or hyphen is cut off or drawn over the edge of the box;
- a short word jumps to the next line although there was clearly enough empty space for it;
- the text looks garbled or words overlap each other.
'@
    WG4 = @'
What to do (the "radui-go widgets" window opens in normal left-to-right mode):
1. Click the tab "Code". You see a code editor with line numbers and a short Go program. Above it: two ticked boxes (Indent with tabs, Line numbers), a button "Load 20,000 lines" and, at the right, a label "Ln 1, Col 1".
2. Click at the end of line 7 (the line "for i, n := range names {"). Press Return. Look at the label above the editor.
3. On that new empty line type: if x {}  then press the Left arrow once (the cursor is between the braces) and press Return.
4. Drag the mouse over the three lines you made in step 3 (lines 8, 9 and 10) to select them. Press the Tab key. Then press Shift-Tab.
5. Press Ctrl-Z several times, then Ctrl-Shift-Z several times.
6. Click View in the menu bar under the window's title bar, then "Dark mode". Look at the editor. Click View > Dark mode again.
7. Click the button "Load 20,000 lines". Look at the status bar at the bottom of the window. Then press Ctrl-End. Wait 2 seconds.
8. Press Ctrl-Home. Click at the end of the first line and type about 100 letters (hold a key down) so that a thin horizontal scroll bar appears at the bottom of the editor. Then scroll the editor up and down, and diagonally (two fingers on the trackpad, or hold Shift and use the mouse wheel).
9. Click View in the menu bar under the window's title bar, then "Right to left" to switch to the mirrored layout and repeat the scrolling of step 8. Click View > Right to left again to switch back.
10. In the editor hold Shift and press the Right arrow a few times, then press the Left and Down arrow keys. Look at the label above the editor.
11. Long line: this script has copied a 2 MB single line to the clipboard (x=1; repeated 500000 times). Click in the editor, press Ctrl-A, then Ctrl-V.
    Then type some letters, press Backspace, Home, End and the arrow keys at the start, middle and end of the line, and scroll sideways with the horizontal scroll bar.
You should see:
- Step 2: the new line is indented two steps, exactly under the "f" of fmt in the line below, and the label says Ln 8, Col 9.
- Step 3: three lines: "if x {", an indented empty line with the cursor, and "}" under the "if". (The editor never adds a closing brace by itself; it only moves a brace that is already there.)
- Step 4: all three lines move one step right with Tab and back with Shift-Tab.
- Step 5: the changes you made are taken back one by one, and then brought back one by one.
- Step 6: the editor turns dark with light text and coloured words; back to light on the second click.
- Step 7: the status bar says "Loaded a 20,000-line file"; the view jumps to the end at once; the label reads Ln 20001, Col 1; the colours are on the lines at once or within a couple of seconds.
- Steps 8 and 9: no thin odd line, flicker or stray pixels in a strip just above the horizontal scroll bar while scrolling, in both layouts.
- Step 10: the label shows how many characters are selected, and the cursor keeps moving as pressed.
- Step 11: each key press shows its result instantly (no pause you can notice); the text stays what you typed.
It's a FAIL if:
- indentation is wrong in step 2 or 3, or Tab or Shift-Tab does not move all three lines;
- a thin stripe or flicker is above the horizontal scroll bar;
- jumping to the end in step 7 freezes the window for more than a second;
- typing in step 11 lags or the text goes wrong.
'@
    WG5 = @'
What to do (the "radui-go widgets" window opens in normal left-to-right mode):
1. Click the tab "Markdown". The left box is the text you edit, the right side shows the result.
2. Click in the left box, press Ctrl-End to go to its end, press Return twice and type: Text with a note[^1].
3. Press Return twice and type: [^1]: First note.
4. Look at the right side: find the 1 after the word "note" and the end of the right side. Move the mouse over the 1.
5. Look in the first paragraph on the right for two small squares, a red one and a blue one, after the words "inline pictures".
6. Click the tab "Text". At the bottom find the paragraph that begins "Rich text mixes bold". Find the green square after the words "and pictures". Slowly drag the right edge of the window to make the window narrower and wider.
You should see:
- Step 4: the 1 is small and raised above the line; the mouse pointer turns into a pointing hand over it; at the end of the right side there is a numbered note: 1 and First note.
- Step 5: both squares sit inside the line of text like letters, not on their own line.
- Step 6: the green square sits inside the paragraph like a letter and moves with the words when the lines wrap; it is never cut off.
It's a FAIL if:
- the 1 is full size or not raised, or the pointer does not change, or there is no note at the end;
- a square sits on its own line, or is cut off, or covers text.
'@
}

function Stop-App {
    if ($script:AppProc -ne $null) {
        try { & taskkill /PID $script:AppProc.Id /T /F 2>&1 | Out-Null } catch { }
    }
    $script:AppProc = $null; $script:AppKey = ""
}

function Launch-App([string]$key) {
    $args2 = if ($key -eq "widgets_rtl") { ".\examples\widgets -dir rtl" } else { ".\examples\widgets" }
    $script:AppLog = Join-Path $LogDir "app-$key.log"
    $errLog = Join-Path $LogDir "app-$key.err.log"
    Write-Host "Starting: go run $args2   (first build can take a while; the window appears when ready)"
    $goExe = (Get-Command go).Source
    $script:AppProc = Start-Process -FilePath $goExe -ArgumentList ("run " + $args2) -WorkingDirectory $UI -PassThru -WindowStyle Hidden -RedirectStandardOutput $script:AppLog -RedirectStandardError $errLog
    $script:AppKey = $key
    Start-Sleep -Seconds 4
    if ($script:AppProc.HasExited) {
        Write-Host "WARNING: the app exited right away. Log tail:"
        Get-Content $errLog -Tail 15 -ErrorAction SilentlyContinue | ForEach-Object { Write-Host $_ }
        $script:AppProc = $null
    }
}

function Ask-Result {
    $res = ""
    while ($true) {
        $a = (Read-Host "Result [p]ass / [f]ail / [s]kip").Trim().ToLower()
        if ($a -in @("p","pass")) { $res = "PASS"; break }
        if ($a -in @("f","fail")) { $res = "FAIL"; break }
        if ($a -in @("s","skip")) { $res = "SKIP"; break }
    }
    $note = Read-Host "Notes (optional)"
    if ($res -eq "FAIL" -and -not $note) { $note = Read-Host "Please say what you saw against what was expected" }
    return @($res, $note)
}

function Manual-Item([string]$id) {
    $title = $ManualTitle[$id]
    $key = if ($id -in @("WG1","WG2","WG3")) { "widgets_rtl" } else { "widgets" }
    Write-Host ""; Write-Host "[$id] $title   (MANUAL)"
    Write-Host "----------------------------------------------------------------------"
    Write-Host $ManualText[$id] -ForegroundColor Cyan
    Write-Host "----------------------------------------------------------------------"
    if ($id -eq "WG3") {
        # eight copies of the test line (Arabic, Hebrew and Latin with hyphens), long enough to wrap
        $ph = ([string][char]0x0645 + [char]0x0631 + [char]0x062D + [char]0x0628 + [char]0x0627 + '-AV- ' + [char]0x05E9 + [char]0x05DC + [char]0x05D5 + [char]0x05DD + ' ,' + [char]0x05E9 + [char]0x05DC + [char]0x05D5 + [char]0x05DD + ' ' + [char]0x05E9 + [char]0x05DC + [char]0x05D5 + [char]0x05DD)
        $ph8 = (@($ph) * 8) -join ' '
        Set-Clipboard $ph8
        Write-Host "(test line copied to the clipboard)"
    }
    if ($id -eq "WG4") {
        Set-Clipboard ('x=1;' * 500000)
        Write-Host "(2 MB line copied to the clipboard)"
    }
    if ($script:AppKey -ne $key -or $script:AppProc -eq $null) { Stop-App; Launch-App $key }
    $r = Ask-Result
    Record $id $title $r[0] $r[1] $script:AppLog "manual"
}

function Run-Manual {
    $any = $false
    foreach ($id in $ManualIds) { if (Selected $id) { $any = $true } }
    if (-not $any) { return }
    Write-Host ""; Write-Host "######## MANUAL ITEMS ########"
    Write-Host "A window opens for each item. Follow the instructions, then answer here."
    $script:DisplayScale = Read-Host "Display scale of this machine (e.g. 100%, 200%; optional)"
    foreach ($id in $ManualIds) { if (Selected $id) { Manual-Item $id } }
    Stop-App
}

# ---------- report ----------
function Write-Report {
    $os = Get-CimInstance Win32_OperatingSystem -ErrorAction SilentlyContinue
    $arch = $env:PROCESSOR_ARCHITECTURE
    $out = New-Object System.Collections.ArrayList
    [void]$out.Add("# v1.2.0 smoke test report (windows)")
    [void]$out.Add("")
    [void]$out.Add("- Run started: $StartTs (finished $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss'))")
    [void]$out.Add("- Mode: $(if ($script:AutoOnlyEff) { 'auto-only' } elseif ($ManualOnly) { 'manual-only' } else { 'full' })$(if ($Only) { ', only ' + $Only })")
    [void]$out.Add("- Go: $($script:GoVersion) (GOTOOLCHAIN=$($env:GOTOOLCHAIN))")
    [void]$out.Add("- radlib-go commit: $($script:LibRev) (expected $RadlibCommit)")
    [void]$out.Add("- radui-go commit: $($script:UiRev) (expected $RaduiCommit)")
    [void]$out.Add("- Machine:")
    [void]$out.Add('```')
    if ($os) { [void]$out.Add("  $($os.Caption) $($os.Version) build $($os.BuildNumber)") }
    [void]$out.Add("  arch: $arch")
    [void]$out.Add("  PowerShell: $($PSVersionTable.PSVersion)")
    if ($script:DisplayScale) { [void]$out.Add("  display scale: $($script:DisplayScale)") }
    [void]$out.Add('```')
    [void]$out.Add("")
    [void]$out.Add("| ID | Title | Result | Notes | Log file |")
    [void]$out.Add("|---|---|---|---|---|")
    foreach ($r in $script:Results) {
        $note = ($r.Note -replace "[\r\n]+", " ") -replace "\|", "/"
        $logRel = if ($r.Log) { $r.Log.Replace($Base + "\", "") } else { "" }
        [void]$out.Add("| $($r.Id) | $($r.Title) | $($r.Result) | $note | $logRel |")
    }
    [void]$out.Add("")
    [void]$out.Add("Automatic items: $($AutoIds -join ' '). Manual (prompted): $($ManualIds -join ' ').")
    if ($script:AutoOnlyEff) { [void]$out.Add("Manual items were NOT run (auto-only).") }
    if ($ManualOnly) { [void]$out.Add("Automatic items were NOT run (-ManualOnly).") }
    foreach ($r in $script:Results) {
        if ($r.Result -eq "FAIL") {
            [void]$out.Add("")
            [void]$out.Add("## FAIL: $($r.Id) $($r.Title)")
            [void]$out.Add("")
            [void]$out.Add("Notes: $($r.Note)")
            [void]$out.Add("")
            [void]$out.Add("Last 40 lines of $($r.Log.Replace($Base + '\', '')):")
            [void]$out.Add('```')
            if ($r.Log -and (Test-Path $r.Log)) { Get-Content -LiteralPath $r.Log -Tail 40 | ForEach-Object { [void]$out.Add("$_") } }
            [void]$out.Add('```')
        }
    }
    Set-Content -LiteralPath $Report -Value $out -Encoding UTF8
}

try {
    if (-not $ManualOnly) { Run-Auto }
    if (-not $script:AutoOnlyEff) { Run-Manual }
    else {
        foreach ($id in $ManualIds) {
            if (Selected $id) { Record $id $ManualTitle[$id] "NOT RUN" "manual item, auto-only" "" "manual" }
        }
    }
} finally {
    Stop-App
    Write-Report
}

$np = @($script:Results | Where-Object { $_.Result -eq "PASS" }).Count
$nf = @($script:Results | Where-Object { $_.Result -eq "FAIL" }).Count
Write-Host ""
Write-Host "=================================================="
Write-Host "Done: $np pass, $nf fail, $($script:Results.Count - $np - $nf) other."
Write-Host "Report: $Report"
Write-Host "Please send this file back."
