<#
 run-smoke.ps1 - v1.3.0 smoke tests as a factory acceptance test (Windows 11 ARM, PowerShell 5.1+).
 Source of truth: v1.3.0-smoke-tests.md (the instructions below are the same text).

 Run:  powershell -ExecutionPolicy Bypass -File .\run-smoke.ps1 [-AutoOnly | -ManualOnly] [-Only W3,W13]
   -AutoOnly    run only the automatic items (no questions; you can walk away)
   -ManualOnly  run only the items that need your eyes or hands

 Dev options (testing the script itself): $env:RADTEST_SRC (clone from <dir>\<repo>),
 $env:RADTEST_DIR (work dir instead of $HOME\radtest-1.3.0), $env:RADTEST_GOTOOLCHAIN.
 This file is ASCII only (PowerShell 5.1 reads it in the ANSI code page).
#>
param(
    [switch]$AutoOnly,
    [switch]$ManualOnly,
    [string]$Only = ""
)

if ($AutoOnly -and $ManualOnly) { Write-Host "-AutoOnly and -ManualOnly cannot be used together."; exit 2 }

# The commits under test. Change them here only.
$RadlibCommit = "99260141"  # TODO-REPIN: re-pin after the remaining fixes merge
$RaduiCommit  = "812973c"  # TODO-REPIN: re-pin after the remaining fixes merge

$Base   = if ($env:RADTEST_DIR) { $env:RADTEST_DIR } else { Join-Path $HOME "radtest-1.3.0" }
$LogDir = Join-Path $Base "logs"
$Bin    = Join-Path $Base "bin"
$Lib    = Join-Path $Base "radlib-go"
$UI     = Join-Path $Base "radui-go"
$OnlyList = @()
if ($Only) { $OnlyList = @($Only.ToUpper().Replace(" ", "").Split(",") | Where-Object { $_ }) }

$AutoIds   = @("W1","W2","W3","W4","W5","W6","W7","W8","W9","W10","W11","W12","W17")
$ManualIds = @("W13","W14","W15","W16","WG1","WG2","WG3","WG4","WG5")

$Titles = @{
    W1 = "Short tests, both repos (#185)"
    W2 = "#185 clean checkout and the packages that failed on Dec 13"
    W3 = "#185 app/build (step 3, also as amd64)"
    W4 = "app/update over a running program"
    W5 = "#203 urilist LocalOnly and #161 ffi on 32-bit"
    W6 = "sys/fileop on NTFS, case-insensitive"
    W7 = "#49 Windows part without serial hardware"
    W8 = "#85 radui window tests on 32-bit"
    W9 = "#159 password box keeps the input method out (test)"
    W10 = "#166 Notes rename that changes only upper/lower case (tests)"
    W11 = "#115 code editor speed: 10 MB file and 5 MB line"
    W17 = "#178 one window per app creates its own window (test)"
    W12 = "#18 #20 desktop-smoke automatic checks at this display scale"
    W13 = "#159 Japanese input and the password box"
    W14 = "#166 Notes rename Shopping in the app"
    W15 = "#115 typing in a 10 MB file and a 5 MB line"
    W16 = "#20 display scale 125% and 150%"
    WG1 = "G1 right to left (#18)"
    WG2 = "G2 right-to-left controls (#18, #228 wording)"
    WG3 = "G3 wrapping next to Arabic and Hebrew (#18, #228 wording)"
    WG4 = "G4 code editor (#18)"
    WG5 = "G5 superscript notes and pictures in text (#18)"
}
function Kind([string]$id) { if ($AutoIds -contains $id) { return "AUTO" } else { return "HANDS" } }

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
    Write-Host "[$id] $title   ($(Kind $id))"
    Write-Host "----------------------------------------------------------------------"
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
New-Item -ItemType Directory -Force -Path $Bin | Out-Null

Write-Host "== v1.3.0 smoke test (windows) =="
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

# Need-Bin NAME: builds a demo app into $Bin once per run; returns $true when it is there.
$script:Built = @{}
function Need-Bin([string]$name) {
    if ($script:Built[$name]) { return $true }
    $pkg = switch ($name) { "widgets" { ".\examples\widgets" } "desktop-smoke" { ".\examples\desktop-smoke" } "notes" { ".\apps\notes" } }
    $exe = Join-Path $Bin "$name.exe"
    Write-Host "Building $name ..."
    Push-Location $UI
    try { & go build -o $exe $pkg 2>&1 | ForEach-Object { Write-Host "$_" } } finally { Pop-Location }
    if ($LASTEXITCODE -ne 0 -or -not (Test-Path $exe)) { Write-Host "ERROR: building $name failed"; return $false }
    $script:Built[$name] = $true
    return $true
}

# ======================================================================
# Automatic items (W1-W8 are the v1.2.0 items, never run on this machine)
# ======================================================================
function Item-W1 {
    $id = "W1"; $title = $Titles[$id]; $res = "PASS"; $notes = ""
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
    $id = "W2"; $title = $Titles[$id]; $res = "PASS"; $notes = ""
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
    $id = "W3"; $title = $Titles[$id]; $res = "PASS"; $notes = ""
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
    $id = "W4"; $title = $Titles[$id]; $res = "PASS"; $notes = ""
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
    $id = "W5"; $title = $Titles[$id]; $res = "PASS"; $notes = ""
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
    $id = "W6"; $title = $Titles[$id]; $res = "PASS"; $notes = ""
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
    $id = "W7"; $title = $Titles[$id]; $res = "PASS"; $notes = ""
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
    $id = "W8"; $title = $Titles[$id]; $res = "PASS"; $notes = ""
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

function Item-W9 {
    $id = "W9"; $title = $Titles[$id]; $res = "PASS"; $notes = ""
    BeginItem $id $title
    Write-Host "A small window opens and closes by itself."
    RunLog $UI "go" @("test","-count=1","-v","-run","TestWindowsPasswordDetachesIME","./window")
    if ($script:LastRc -ne 0) { $res = "FAIL"; $notes = "exit $($script:LastRc)." }
    elseif ((CountMatch '^--- PASS: TestWindowsPasswordDetachesIME') -lt 1) {
        $res = "FAIL"; $notes = "the test did not PASS (skipped?): " + (($script:LastLines | Where-Object { $_ -match 'SKIP|_test.go' }) -join ' ')
    } else { $notes = "a password field detaches the input method and leaving it attaches it again" }
    Record $id $title $res $notes $script:CurLog "auto"
}

function Item-W10 {
    $id = "W10"; $title = $Titles[$id]; $res = "PASS"; $notes = ""
    BeginItem $id $title
    RunLog $UI "go" @("test","-count=1","-v","-run","TestRenameCaseOnly","./apps/notes")
    if ($script:LastRc -ne 0) { $res = "FAIL"; $notes = "exit $($script:LastRc)." }
    if ((CountMatch '^--- PASS: TestRenameCaseOnlyOfOwnFile') -lt 1) { $res = "FAIL"; $notes += " TestRenameCaseOnlyOfOwnFile did not PASS." }
    if ((CountMatch '^--- SKIP: TestRenameCaseOnlyDoesNotOverwrite') -ge 1) { $notes += " renaming to a case-only variant works; the overwrite test skipped as expected (NTFS ignores case)" }
    elseif ((CountMatch '^--- PASS: TestRenameCaseOnlyDoesNotOverwrite') -ge 1) { $notes += " both tests PASS (this folder is case-sensitive)" }
    else { $res = "FAIL"; $notes += " TestRenameCaseOnlyDoesNotOverwrite failed." }
    Record $id $title $res $notes.Trim() $script:CurLog "auto"
}

# W11: CodeEditor speed on this machine. FAIL when a key press, delete or
# scroll step takes over 50 ms, or opening takes over 5 s.
function Item-W11 {
    $id = "W11"; $title = $Titles[$id]; $res = "PASS"; $notes = ""
    BeginItem $id $title
    Write-Host "This takes 1 to 3 minutes."
    RunLog $UI "go" @("test","-run","^$","-bench","BenchmarkCodeEditorBig/(file10MB|line5MB)/","-benchtime","5x","./widget")
    if ($script:LastRc -ne 0) { $res = "FAIL"; $notes = "exit $($script:LastRc)." }
    $count = 0; $slow = ""; $open = ""; $worst = 0.0; $worstName = ""
    foreach ($l in $script:LastLines) {
        if ($l -match '^BenchmarkCodeEditorBig/(\S+?)-\d+\s+\d+\s+([0-9.]+) ns/op') {
            $name = $Matches[1]; $ms = [double]$Matches[2] / 1e6; $count++
            if ($name -match '/open$') {
                $open += ("{0} {1:N0} ms, " -f $name, $ms)
                if ($ms -gt 5000) { $slow += ("{0} {1:N0} ms (limit 5000); " -f $name, $ms) }
            } else {
                if ($ms -gt $worst) { $worst = $ms; $worstName = $name }
                if ($ms -gt 50) { $slow += ("{0} {1:N0} ms (limit 50); " -f $name, $ms) }
            }
        }
    }
    if ($count -eq 0) { $res = "FAIL"; $notes += " no benchmark lines." }
    if ($slow) { $res = "FAIL"; $notes += " too slow: $slow" }
    $notes += (" {0} steps; {1}slowest edit/scroll step {2} {3:N1} ms" -f $count, $open, $worstName, $worst)
    Record $id $title $res $notes.Trim() $script:CurLog "auto"
}

# Ds-Auto: desktop-smoke's own automatic checks (-auto), then it closes itself.
# Returns @(result, note, scale).
function Ds-Auto([string]$QuitAfter = "10s") {
    if (-not (Need-Bin "desktop-smoke")) { return @("FAIL", "could not build desktop-smoke", "") }
    RunLog $Base (Join-Path $Bin "desktop-smoke.exe") @("-auto","-quit-after",$QuitAfter)
    $res = "PASS"; $note = ""; $scale = ""
    foreach ($l in $script:LastLines) { if ($l -match 'scale: ([0-9.]+)') { $scale = $Matches[1] } }
    $np = CountMatch 'auto PASS:'
    $fails = @($script:LastLines | Where-Object { $_ -match 'auto FAIL:' })
    if ($script:LastRc -ne 0) { $res = "FAIL"; $note += " exit $($script:LastRc)." }
    if ($fails.Count -gt 0) { $res = "FAIL"; $note += " " + ($fails -join "; ") }
    if ($np -lt 3) { $res = "FAIL"; $note += " only $np automatic checks passed (want 3 or 4)." }
    if ((CountMatch 'desktop-smoke: closed cleanly') -lt 1) { $res = "FAIL"; $note += " did not close cleanly." }
    if ($res -eq "PASS") { $note = "$np automatic checks PASS at scale $scale" }
    return @($res, $note.Trim(), $scale)
}

# W17: radui #178. FAIL if the test fails, says [no tests to run], or is skipped.
function Item-W17 {
    $id = "W17"; $title = $Titles[$id]; $res = "PASS"; $notes = ""
    BeginItem $id $title
    Write-Host "A small window opens and closes by itself."
    RunLog $UI "go" @("test","-count=1","-run","CreatingPerWindow|TwoAppsCreate","./window")
    $txt = ($script:LastLines -join "`n")
    if ($script:LastRc -ne 0) { $res = "FAIL"; $notes = "exit $($script:LastRc)." }
    elseif ($txt -match 'no tests to run') { $res = "FAIL"; $notes = "[no tests to run]: the test names were not found." }
    elseif ($txt -match 'SKIP') { $res = "FAIL"; $notes = "the test was skipped." }
    elseif ($txt -notmatch '(?m)^ok\s') { $res = "FAIL"; $notes = "no ok line in the output." }
    else { $notes = "ok: each window and each app creates its own window" }
    Record $id $title $res $notes $script:CurLog "auto"
}

function Item-W12 {
    $id = "W12"; $title = $Titles[$id]
    BeginItem $id $title
    Write-Host 'A window titled "radui desktop smoke" opens and closes by itself after 10 seconds.'
    $r = Ds-Auto
    Record $id $title $r[0] $r[1] $script:CurLog "auto"
}

function Run-Auto {
    Write-Host ""; Write-Host "######## PART 1: AUTOMATIC ITEMS (you can walk away; about 20 to 40 minutes) ########"
    foreach ($id in $AutoIds) {
        if (-not (Selected $id)) { continue }
        & ("Item-" + $id)
    }
}

# ======================================================================
# Items that need your eyes or hands
# ======================================================================
# $Text: the instructions for each item (same text as v1.3.0-smoke-tests.md). Printed in Cyan.
$Text = @{
    W13 = @'
Needs your hands. This check types Japanese letters. Before you start, the Japanese keyboard must be installed. To check: press Windows key + I to open Settings, click "Time & language", then "Language & region". If Japanese is not listed under "Preferred languages", click "Add a language", type Japanese, click Japanese in the list, click Next, then Install, and wait until it is done. Then close Settings.
What to do (the "widgets" window is open):
1. Look at the right end of the taskbar (next to the clock) and remember the letters shown there (for example ENG). Click the tab "Text" in the "widgets" window, then click the box "Your name".
2. Hold the Windows key and press Space, as often as needed, until that small box at the right end of the taskbar shows JPN (JPN means the Japanese keyboard is active).
3. Next to JPN a small mark shows how the keyboard types: A means plain letters; a Japanese character in place of the A means Japanese letters. If you see A, click that A once; it changes to a Japanese character. (If you see no A and no Japanese character at all, write that in the notes and answer s.)
4. Type: nihon   You see Japanese characters with a line under them. Press Enter. (The same words are checked by the script in W9; this step checks that you really see it.)
5. Click the box "Password" (right of "Your name"). Type: nihon
6. Click the box "Your name" again. Type: nihon   then press Enter.
7. Hold the Windows key and press Space until the taskbar shows again the letters you remembered in step 1 (for example ENG).
You should see:
- Step 4: underlined Japanese characters while you type, plain Japanese text after Enter.
- Step 5: five dots in the Password box, and while you type there are no Japanese characters, nothing underlined and no small list of word choices anywhere on the screen.
- Step 6: Japanese characters again, as in step 4.
It's a FAIL if:
- Japanese characters, underlined text or a list of word choices appear while you type in the Password box;
- typing in "Your name" no longer gives Japanese characters after you have been in the Password box.
'@
    W14 = @'
What to do (the "Notes" window is open. This script made a new notes folder for this check, radtest-1.3.0\notes-rename in your home folder, with one note in it called "shopping" whose text is: milk and eggs):
1. In the list on the left side of the Notes window, click "shopping" once.
2. Click File in the menu bar inside the Notes window (under its title bar), then click Rename... (Rename followed by three dots).
3. A small box titled "Rename" opens, with the word shopping already selected in it. Type: Shopping   (with a capital S), then click the "Rename" button in that box.
4. Look at the list on the left and at the note's text.
5. Close the Notes window: click the X at its top right.
You should see:
- Step 3: the box closes, and no box titled "Cannot rename" appears.
- Step 4: the list shows "Shopping" with a capital S, once (not twice), and the note still says: milk and eggs
- After you answer, the script checks the notes folder by itself: it must hold exactly one note file, named Shopping.md, still holding "milk and eggs".
It's a FAIL if:
- a box titled "Cannot rename" appears;
- the list still shows "shopping" with a small s, shows the note twice, or the note is gone or empty.
'@
    W15 = @'
Part 1, a big file. This script has copied a 10 MB test file (140,000 lines of code) to the clipboard.
What to do (the "widgets" window is open):
1. Click the tab "Code".
2. Click anywhere inside the code editor (the white area with line numbers). Press Ctrl-A, then Ctrl-V. Wait until the new code appears (a few seconds at most).
3. Press Ctrl-End to jump to the last line. Type: hello   then press Backspace five times.
4. Press Ctrl-Home to jump to the first line. Type: hello   then press Backspace five times.
5. Scroll down and up quickly for about 5 seconds (mouse wheel, or two fingers on the touchpad).
You should see:
- Step 2: the code appears within about 5 seconds; the window does not freeze for longer.
- Steps 3 and 4: each letter shows up as soon as you press the key, and each Backspace removes one at once, with no wait of more than about half a second.
- Step 5: the text follows the scrolling smoothly.
It's a FAIL if:
- you wait more than about half a second for a letter or a delete to show, or letters appear in bursts, at the end or the start of the file;
- the window freezes for more than about 5 seconds, or the text gets garbled.
'@
    W15B = @'
Part 2, one very long line. This script has now copied a single 5 MB line (the text var a0=function(b){return b+0}; and so on, all on one line) to the clipboard.
What to do (same window, still on the tab "Code"):
1. Click inside the code editor. Press Ctrl-A, then Ctrl-V. Wait until the line appears (a few seconds at most).
2. Press End to jump to the end of the line. Type: hello   then press Backspace five times.
3. Press Home to jump to the start of the line. Type: hello   then press Backspace five times.
4. Hold the Right arrow key down for about 3 seconds, then let go.
You should see:
- Step 1: the line appears within about 5 seconds.
- Steps 2 and 3: each letter and each Backspace shows at once, with no wait of more than about half a second.
- Step 4: the cursor moves smoothly along the line and stops as soon as you let go.
It's a FAIL if:
- you wait more than about half a second for a letter or a delete to show, or the cursor keeps moving for more than 1 second after you let go of the Right arrow key;
- the window freezes for more than about 5 seconds, or the text gets garbled.
'@
    W16 = @'
Needs your hands: this check changes the display scale twice and then you put it back.
What to do:
1. Right-click an empty spot on the desktop and click "Display settings".
2. Under "Scale & layout", look at "Scale" and remember the value it shows now (for example 150%).
3. Click the Scale box and choose 125%. If Windows offers to sign out, do NOT sign out; just go on. If the Scale box has no 125% (only some values are offered), pick the nearest value and write in the notes which one you used, then answer s at the end.
4. Click this PowerShell window and press Enter. A test window titled "radui desktop smoke" opens for about 25 seconds and closes by itself. Look at the text in it while it is open.
5. When the script asks, set Scale to 150% the same way, click this PowerShell window and press Enter; look at the test window again.
6. When the script asks, set Scale back to the value you remembered in step 2.
You should see:
- Both times: the text and lines in the test window are sharp, not blurry or doubled, and its title bar and borders look like those of other Windows apps.
- The script checks by itself that the window reports scale 1.25 and then 1.5.
It's a FAIL if:
- the text is blurry or doubled at 125% or 150%;
- the window is cut off at its right or bottom edge.
'@
    WG1 = @'
What to do (the "widgets" window opens in right-to-left mode, which is a mirror image of the normal layout):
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
5. Find the toolbar: the row of small picture buttons just under the title bar of the "widgets" window (it also holds the Search box, the trash can and the gear). In it, hover the mouse over each of the two curved-arrow icons for 1 second until a tooltip says Undo, then Redo. Look at which way each arrow head points: [l]eft or [r]ight.
6. Click the tab "Data". On the left of the page (the table of files is at the right) is a form named Options with a box labelled "Copies" (it shows 1). Click in the Copies box, press Ctrl-A to select its text, type: -5 and look at the box, then press Enter and look at it again. (The lowest number this box accepts is 1.)
7. Click the tab "Text". Click the small "Your name" box, and type: 12 34 (with the space).
You should see:
- Step 2: the day names run from the right: the first weekday (Sun in the US; Mon in many other regions) is at the right end and the last at the left end. Clicking the arrow at the right end makes the month name change to the EARLIER month (for example December becomes November). The left arrow goes to the LATER month.
- Step 3: the rainbow bar reads from the right: red at the right end, then yellow, green, blue, and pink or red again at the left end. Clicking the right end makes the dot red. Six Shift+Left presses turn the dot from red to yellow or orange and move the bar's knob to the left.
- Step 4: the blue fill runs from the right edge of the slider to the knob. After you press Left once, the number is one higher than before and the knob moved a little to the left.
- Step 5: in the row of small icons under the window's title bar, the Undo arrow head points [r]ight and the Redo arrow head points [l]eft (the opposite of a normal window, where Undo points left). The whole window is flipped on purpose in this check; that is not a bug.
- Step 6: while typing, the box shows -5 with the minus sign at the left of the 5 (not 5-). After you press Enter the box changes to 1. That is correct, PASS: 1 is the lowest number the box accepts.
- Step 7: the box shows 12 34 in that order, pushed to the right edge of the box (not 34 12).
It's a FAIL if:
- the first weekday is at the left;
- the Undo arrow head points left (same as a normal window);
- the slider knob moves the wrong way (after Left the number is lower or the knob moves right);
- the red end of the rainbow is not at the right end, or the dot is not red after you click it;
- the Copies box shows 5- or does not go back to 1 after Enter, or shows 34 12 in step 7.
'@
    WG3 = @'
What to do (same window as before, still in right-to-left mode):
Before you start: this script has copied a test line to the clipboard: the same Arabic and Hebrew words repeated eight times, with hyphens and the Latin letters AV in between.
You do not need to read Arabic or Hebrew: look only at whether any letter is cut off, not at what the words say.
1. Click the tab "Text". Click inside the big white box (it starts with "Type here. This area wraps long lines").
2. Press Ctrl-A to select everything, then press Ctrl-V to paste. The box now holds the test line, written from right to left and wrapped over two or more lines.
3. Slowly drag the right edge of the window to the left until the window will not get any narrower. Then slowly drag it back to the right. Do this twice, and each time stop now and then to look at the end of each line (at the left end of the box).
You should see:
- At every width, every row of text (one row is one line of text as you see it on screen; the paste makes about 3 to 6 rows) sits completely inside the box: no letter is cut off or touches the box edge or the scroll bar.
It's a FAIL if:
- a letter or hyphen is cut off or drawn over the edge of the box;
- the text looks garbled or words overlap each other.
'@
    WG4 = @'
What to do (the "widgets" window opens in normal left-to-right mode). There are four parts. For each part check "You should see" before you go on. Answer y at the end only if all four parts matched.
Part A, typing and indenting.
1. Click the tab "Code". You see a code editor (white area with line numbers) with a short Go program. Above it: two ticked boxes (Indent with tabs, Line numbers), a button "Load 20,000 lines" and, at the right, a label "Ln 1, Col 1".
2. Click at the end of line 7 (the line "for i, n := range names {"). Press Return. Look at the label above the editor.
3. On that new empty line type: if x {}  then press the Left arrow key once (the cursor is between the braces) and press Return.
4. Drag the mouse over the three lines you made in step 3 (lines 8, 9 and 10) to select them. Press the Tab key once. Then press Shift-Tab once.
5. Press Ctrl-Z 5 times. Then press Ctrl-Shift-Z 5 times.
You should see:
- Step 2: the new line is indented under the "f" of fmt in the line below, and the label says Ln 8, Col 9.
- Step 3: three lines: "if x {", an indented empty line with the cursor, and "}" under the "if". (The editor never adds a closing brace by itself; it only moves a brace that is already there.)
- Step 4: all three lines move one step right with Tab, and back with Shift-Tab.
- Step 5: the text after the 5 presses of Ctrl-Shift-Z looks the same as it did before you pressed Ctrl-Z.
It's a FAIL if:
- the indentation in step 2 or 3 is different from the above;
- Tab or Shift-Tab does not move all three lines;
- the text in step 5 is different from before (lines missing, doubled or in a different place).
Part B, dark mode.
6. Click View in the menu bar under the window's title bar, then "Dark mode". Look at the editor. Click View, then "Dark mode" again.
You should see: the editor turns dark with light text and coloured words; it is light again after the second click.
It's a FAIL if: the editor stays light, or the text becomes unreadable (dark on dark).
Part C, 20,000 lines, scrolling.
7. Click the button "Load 20,000 lines". Look at the status bar at the bottom of the window. Then press Ctrl-End. Wait 2 seconds.
8. Press Ctrl-Home. Click at the end of the first line and hold down a letter key until about 100 letters are typed, so that a thin horizontal scroll bar appears at the bottom edge of the editor. Then scroll the editor up and down, and diagonally for about 10 seconds (two fingers on the trackpad, or hold Shift and use the mouse wheel). While you scroll, look at the strip of about 1 centimetre just above that horizontal scroll bar.
9. Click View in the menu bar, then "Right to left" (the window mirrors). Repeat the scrolling of step 8. Click View, then "Right to left" again to switch back.
You should see:
- Step 7: the status bar says "Loaded a 20,000-line file"; the view jumps to the end within 1 second; the label reads Ln 20001, Col 1; colours are on the lines at once or within a couple of seconds.
- Steps 8 and 9: the strip above the horizontal scroll bar stays plain: no thin odd line, no flicker, no stray dots, in both layouts.
It's a FAIL if:
- jumping to the end in step 7 freezes the window for more than 1 second;
- a thin line, flicker or stray dots show in the strip above the horizontal scroll bar.
Part D, selecting and one very long line.
10. Click in the editor. Hold Shift and press the Right arrow key 5 times. Look at the label above the editor. Then (still holding Shift) press the Left arrow key once and look at the label again.
11. This script has copied a 2 MB single line to the clipboard (x=1; repeated 500000 times, all on one line). Click in the editor, press Ctrl-A, then Ctrl-V. Then type a few letters, press the Backspace key, Home, End and the arrow keys at the start, the middle and the end of the line, and drag the horizontal scroll bar sideways.
You should see:
- Step 10: the label ends with (5 selected), and after the Left arrow with (4 selected).
- Step 11: each key press shows its result without a wait of more than about half a second; the text stays what you typed.
It's a FAIL if:
- the label does not say 5 selected and then 4 selected;
- in step 11 a key press takes more than about half a second to show, or the text goes wrong.
'@
    WG5 = @'
What to do (the "widgets" window opens in normal left-to-right mode):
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

function Show-Text([string]$id) {
    Write-Host $Text[$id] -ForegroundColor Cyan
    Write-Host "----------------------------------------------------------------------"
}

function Stop-App {
    if ($script:AppProc -ne $null) {
        try { & taskkill /PID $script:AppProc.Id /T /F 2>&1 | Out-Null } catch { }
    }
    $script:AppProc = $null; $script:AppKey = ""
}

function Launch-App([string]$key) {
    $name = "widgets"; $appArgs = ""
    switch ($key) {
        "widgets_rtl"  { $appArgs = "-dir rtl" }
        "notes_rename" { $name = "notes"; $appArgs = '-dir "' + (Join-Path $Base "notes-rename") + '"' }
    }
    if (-not (Need-Bin $name)) { return }
    $script:AppLog = Join-Path $LogDir "app-$key.log"
    $errLog = Join-Path $LogDir "app-$key.err.log"
    Write-Host "Starting: $name $appArgs   (the window appears in a few seconds)"
    $exe = Join-Path $Bin "$name.exe"
    if ($appArgs) {
        $script:AppProc = Start-Process -FilePath $exe -ArgumentList $appArgs -WorkingDirectory $Base -PassThru -RedirectStandardOutput $script:AppLog -RedirectStandardError $errLog
    } else {
        $script:AppProc = Start-Process -FilePath $exe -WorkingDirectory $Base -PassThru -RedirectStandardOutput $script:AppLog -RedirectStandardError $errLog
    }
    $script:AppKey = $key
    Start-Sleep -Seconds 3
    if ($script:AppProc.HasExited) {
        Write-Host "WARNING: the app exited right away. Log tail:"
        Get-Content $errLog -Tail 15 -ErrorAction SilentlyContinue | ForEach-Object { Write-Host $_ }
        $script:AppProc = $null
    }
}
function Ensure-App([string]$key) {
    if ($script:AppKey -ne $key -or $script:AppProc -eq $null -or $script:AppProc.HasExited) { Stop-App; Launch-App $key }
}

function Ask-Result {
    $res = ""
    while ($true) {
        $a = (Read-Host 'Did everything match "You should see"? [y]es / [n]o / [s]kip').Trim().ToLower()
        if ($a -in @("y","yes","p")) { $res = "PASS"; break }
        if ($a -in @("n","no","f")) { $res = "FAIL"; break }
        if ($a -in @("s","skip")) { $res = "SKIP"; break }
    }
    if ($res -eq "FAIL") { $note = Read-Host "What did you see instead?" }
    else { $note = Read-Host "Anything to add? (Enter for nothing)" }
    return @($res, $note)
}

# Test data for #115: a 10 MB file of code and a 5 MB single line.
function Big-Text([string]$which) {
    $sb = New-Object System.Text.StringBuilder
    if ($which -eq "file") {
        for ($i = 0; $i -lt 140000; $i++) { [void]$sb.Append(("func f{0}(x int) int {{ return x * {1} }} // line {2} of the big file`n" -f $i, ($i % 1000), ($i + 1))) }
    } else {
        $i = 0
        while ($sb.Length -lt 5242880) { [void]$sb.Append(("var a{0}=function(b){{return b+{1}}};" -f $i, (($i * 7) % 1000))); $i++ }
    }
    return $sb.ToString()
}

function Manual-Simple([string]$id, [string]$key) {
    BeginItem $id $Titles[$id]
    Show-Text $id
    Ensure-App $key
    $r = Ask-Result
    Record $id $Titles[$id] $r[0] $r[1] $script:AppLog "manual"
}

function Item-W14 {
    $id = "W14"; $d = Join-Path $Base "notes-rename"
    Remove-Item -Recurse -Force -LiteralPath $d -ErrorAction SilentlyContinue
    New-Item -ItemType Directory -Force -Path $d | Out-Null
    [System.IO.File]::WriteAllText((Join-Path $d "shopping.md"), "milk and eggs`n")
    BeginItem $id $Titles[$id]
    Show-Text $id
    Stop-App; Launch-App "notes_rename"
    $r = Ask-Result
    Stop-App
    $files = @(Get-ChildItem -LiteralPath $d -Filter "*.md" | ForEach-Object { $_.Name })
    Add-Content -LiteralPath $script:AppLog -Value ("notes folder now holds: " + ($files -join ", ")) -Encoding UTF8
    $res = $r[0]; $note = $r[1]
    if ($files.Count -ne 1 -or -not ($files[0] -ceq "Shopping.md")) {
        $res = "FAIL"; $note += " [auto: the folder holds '" + ($files -join ", ") + "', want exactly 'Shopping.md']"
    } elseif (-not ((Get-Content -Raw -LiteralPath (Join-Path $d "Shopping.md")) -match "milk and eggs")) {
        $res = "FAIL"; $note += " [auto: Shopping.md lost its text]"
    } else { $note += " [auto: folder holds only Shopping.md with its text]" }
    Record $id $Titles[$id] $res $note $script:AppLog "manual"
}

function Item-W15 {
    $id = "W15"
    BeginItem $id $Titles[$id]
    Show-Text $id
    Set-Clipboard -Value (Big-Text "file")
    Write-Host "(10 MB file copied to the clipboard)"
    Stop-App; Launch-App "widgets"
    Write-Host "Answer for part 1:"
    $r1 = Ask-Result
    Write-Host ""
    Show-Text "W15B"
    Set-Clipboard -Value (Big-Text "line")
    Write-Host "(5 MB line copied to the clipboard)"
    Ensure-App "widgets"
    Write-Host "Answer for part 2:"
    $r2 = Ask-Result
    $res = "PASS"
    if ($r1[0] -eq "FAIL" -or $r2[0] -eq "FAIL") { $res = "FAIL" } elseif ($r1[0] -eq "SKIP" -and $r2[0] -eq "SKIP") { $res = "SKIP" }
    Stop-App
    Record $id $Titles[$id] $res ("part1: " + $r1[1] + "; part2: " + $r2[1]) $script:AppLog "manual"
}

function Item-W16 {
    $id = "W16"; $res = "PASS"; $notes = ""
    BeginItem $id $Titles[$id]
    Show-Text $id
    Stop-App
    foreach ($s in @("1.25", "1.5")) {
        $pct = [int]([double]$s * 100)
        [void](Read-Host "Set Scale to $pct% now, then click here and press Enter")
        $r = Ds-Auto "25s"
        if ($r[2] -ne $s) { $res = "FAIL"; $notes += " at $pct% the window reported scale '$($r[2])';" }
        elseif ($r[0] -ne "PASS") { $res = "FAIL"; $notes += " at $($pct)%: $($r[1]);" }
        else { $notes += " $($pct)%: $($r[1]);" }
    }
    [void](Read-Host "Set Scale back to the value you remembered, then press Enter")
    $a = Ask-Result
    if ($a[0] -eq "FAIL") { $res = "FAIL" }
    if ($a[0] -eq "SKIP" -and $res -eq "PASS") { $res = "SKIP" }
    Record $id $Titles[$id] $res ($a[1] + " [auto:" + $notes + "]") $script:CurLog "manual"
}

function Item-Gallery([string]$id) {
    $key = if ($id -in @("WG1","WG2","WG3")) { "widgets_rtl" } else { "widgets" }
    BeginItem $id $Titles[$id]
    Show-Text $id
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
    Ensure-App $key
    $r = Ask-Result
    Record $id $Titles[$id] $r[0] $r[1] $script:AppLog "manual"
}

function Run-Manual {
    $n = @($ManualIds | Where-Object { Selected $_ }).Count
    if ($n -eq 0) { return }
    Write-Host ""; Write-Host "######## PART 2: $n ITEMS THAT NEED YOU ########"
    Write-Host "For each item: read the cyan text, do the numbered steps, then answer y (it matched), n (it did not) or s (skip). These items need a few clicks or keys because Windows does not let a script do them." -ForegroundColor Cyan
    $script:DisplayScale = Read-Host "Display scale of this machine (e.g. 100%, 150%; optional)"
    foreach ($id in $ManualIds) {
        if (-not (Selected $id)) { continue }
        switch -Regex ($id) {
            '^W13$' { Manual-Simple $id "widgets" }
            '^W14$' { Item-W14 }
            '^W15$' { Item-W15 }
            '^W16$' { Item-W16 }
            '^WG\d$' { Item-Gallery $id }
        }
    }
    Stop-App
}

# ---------- report ----------
function Write-Report {
    $os = Get-CimInstance Win32_OperatingSystem -ErrorAction SilentlyContinue
    $arch = $env:PROCESSOR_ARCHITECTURE
    $out = New-Object System.Collections.ArrayList
    [void]$out.Add("# v1.3.0 smoke test report (windows)")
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
    [void]$out.Add("| ID | Title | Kind | Result | Notes | Log file |")
    [void]$out.Add("|---|---|---|---|---|---|")
    foreach ($r in $script:Results) {
        $note = ($r.Note -replace "[\r\n]+", " ") -replace "\|", "/"
        $logRel = if ($r.Log) { $r.Log.Replace($Base + "\", "") } else { "" }
        [void]$out.Add("| $($r.Id) | $($r.Title) | $(Kind $r.Id) | $($r.Result) | $note | $logRel |")
    }
    [void]$out.Add("")
    [void]$out.Add("Automatic items: $($AutoIds -join ' '). Hands items: $($ManualIds -join ' ').")
    if ($script:AutoOnlyEff) { [void]$out.Add("Hands items were NOT run (auto-only).") }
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
            if (Selected $id) { Record $id $Titles[$id] "NOT RUN" "needs your hands; auto-only" "" "manual" }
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
