<#
 run-smoke-2.0.1.ps1 - v2.0.1 smoke tests as a factory acceptance test (Windows 11 x86_64 or arm64, PowerShell 5.1+).
 Source of truth: ..\v2.0.1-smoke-tests.md. The instructions for you are read from that file.

 Run:  powershell -NoProfile -ExecutionPolicy Bypass -File .\run-smoke-2.0.1.ps1 [-AutoOnly | -ManualOnly] [-Only W2,W7] [-WithOptional]
   -AutoOnly      run only the automatic items (no questions; you can walk away)
   -ManualOnly    run only the items that need your eyes or hands
   -Only IDS      comma list of item IDs (W1..W10, W7B, W7C, WP1..WP3, WD1, WD2, WN1,
                  WR1, WG1, WC1..WC3, WZ)
   -WithOptional  also run the items marked optional (they are skipped by default)
   -StartAt ID    start at item ID and skip every item before it in the run order
                  (a hands item such as W7 also skips all of part 1, the automatic tests)

 What is tested: radlib-go at the commit of the checkout this script lives in (the
 start block checks out origin/main), radui-go at origin/main after a fetch. Both
 full commits are printed at the start and written into the report.

 Dev options (testing the script itself): $env:RADTEST_SRC (clone from <dir>\<repo>),
 $env:RADTEST_DIR (work dir instead of $HOME\Downloads\radtest-2.0.1), $env:RADTEST_GOTOOLCHAIN.
 This file is ASCII only (PowerShell 5.1 reads it in the ANSI code page).
#>
param(
    [switch]$AutoOnly,
    [switch]$ManualOnly,
    [string]$Only = "",
    [switch]$WithOptional,
    [string]$StartAt = ""
)

# A profile may set this to Stop, which turns any line a program writes to
# stderr (go test does) into an error that ends the item.
$ErrorActionPreference = "Continue"

if ($AutoOnly -and $ManualOnly) { Write-Host "-AutoOnly and -ManualOnly cannot be used together."; exit 2 }

# The commits under test: no pins. radlib-go is tested at the commit of the
# checkout this script lives in (the start block puts it at origin/main),
# radui-go at origin/main as fetched at the start. Read here, before anything
# moves: the script may live in the radlib-go checkout it then checks out.
$RadlibCommit = ""
try { $RadlibCommit = ((& git -C $PSScriptRoot rev-parse HEAD 2>$null) | Select-Object -First 1) } catch { }
if ($RadlibCommit) { $RadlibCommit = "$RadlibCommit".Trim() }
$RaduiCommit = "origin/main"

$Base   = if ($env:RADTEST_DIR) { $env:RADTEST_DIR } else { Join-Path $HOME "Downloads\radtest-2.0.1" }
$LogDir = Join-Path $Base "logs"
$Bin    = Join-Path $Base "bin"
$Lib    = Join-Path $Base "radlib-go"
$UI     = Join-Path $Base "radui-go"
$TmpDir = Join-Path $Base "tmp"
$Kit    = Join-Path $TmpDir "kit"
$KitMd  = Join-Path $Kit "v2.0.1-smoke-tests.md"
$HelperDir = "zz_radtest201"
$TestDirs = @("t", "notes", "home", "x.png")
$OnlyList = @()
if ($Only) { $OnlyList = @($Only.ToUpper().Replace(" ", "").Split(",") | Where-Object { $_ }) }

$AutoIds     = @("W1","W2","W5","W6","W9","W10","WP1","WP2","WP3","WD1")
$ManualIds   = @("W3","W4","W7","W7B","W7C","W8","WD2","WN1","WR1","WG1","WC1","WC2","WC3")
$GutIds      = @("WG1")
$OptionalIds = @("W3","W10","WC1","WC2","WC3")
$LastId = "WZ"

$Titles = @{
    W1 = "Short tests, both repos"
    W2 = "sys/trash and the Recycle Bin"
    W3 = "sys/trash on a USB stick (optional)"
    W4 = "folder picker and COM"
    W5 = "sys/win32 and sys/serial tests, also 32-bit"
    W6 = "notify, tray and keyring say not available, no hang"
    W7 = "#118 CommandPalette"
    W7B = "#117 TabBar drag reorder"
    W7C = "#123 SpinBox locale"
    W8 = "#121 dialog buttons and focus"
    W9 = "#85 32-bit window tests; #185 archives keep the exec bit"
    W10 = "32-bit compress tests (optional)"
    WP1 = "32-bit (386) tests of the Windows-only packages, both repos"
    WP2 = "window e2e test on Win32 (RADUI_E2E)"
    WP3 = "system fonts: sysfont scan and pdfcanvas with RADUI_REQUIRE_FONTS"
    WD1 = "bug-dive: full sys/fswatch and app/build tests (radlib)"
    WD2 = "#260 Notes refuses a backslash picture path outside the folder; a note renamed to CON"
    WN1 = "#256 Notes conflict toast"
    WR1 = "#289 right click on List and Table rows"
    WG1 = "radui #20 HiDPI at 125% and 150% (gut check)"
    WC1 = "#28 copy and paste with Notepad (optional)"
    WC2 = "#28 Japanese input in the code editor (optional)"
    WC3 = "#29 #108 superscripts and inline pictures at 150% (optional)"
    WZ = "Nothing left behind"
}
function Kind([string]$id) {
    if ($AutoIds -contains $id -or $id -eq $LastId) { return "AUTO" }
    if ($GutIds -contains $id) { return "GUT" }
    return "HANDS"
}

$script:Results = New-Object System.Collections.ArrayList
$script:CurLog = ""
$script:LastRc = 0
$script:LastLines = @()
$script:TimedOut = $false
$script:AppProc = $null
$script:AppKey = ""
$script:AppLog = ""
$script:AppMark = 0
$script:DisplayScale = ""
# What is running now, kept in the report until the run finishes, so that a
# run that ends without the final report still says where it stopped.
$script:Running = ""
$script:Finished = $false
$script:OsInfo = $null
$StartTs = Get-Date -Format "yyyy-MM-dd HH:mm:ss"
$StartTime = Get-Date
$DateStamp = Get-Date -Format "yyyy-MM-dd"
# The machine's architecture (the OS, not this process): amd64 (x86_64) or arm64.
function Get-WinArch {
    $a = ""
    try { $a = "$([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture)" } catch { $a = "" }
    if (-not $a) { $a = $env:PROCESSOR_ARCHITEW6432 }
    if (-not $a) { $a = $env:PROCESSOR_ARCHITECTURE }
    switch -Regex ($a.ToUpper()) {
        '^(X64|AMD64)$' { return "amd64" }
        '^ARM64$' { return "arm64" }
        '^(X86)$' { return "x86" }
        default { return $(if ($a) { $a.ToLower() } else { "unknown" }) }
    }
}
$WinArch = Get-WinArch
$Report = Join-Path $Base "smoke-report-windows-$WinArch-$DateStamp.md"
$script:GoVersion = ""
$script:LibRev = "unknown"
$script:UiRev = "unknown"
$script:UiRequire = ""
$Interactive = (-not $AutoOnly) -and [Environment]::UserInteractive
$script:AutoOnlyEff = (-not $Interactive)
if ($ManualOnly -and $script:AutoOnlyEff) { Write-Host "-ManualOnly needs an interactive PowerShell window to ask you questions, and none is available."; exit 2 }
$Sid = ""
try { $Sid = [System.Security.Principal.WindowsIdentity]::GetCurrent().User.Value } catch { }
# Your real Notes folders (settings in %AppData%, anything else Notes keeps in
# %LocalAppData%). The tests never write there: Notes runs with APPDATA,
# LOCALAPPDATA, TMP and TEMP pointed into the work folder (see Launch-App).
$NotesReal = @()
foreach ($v in @($env:APPDATA, $env:LOCALAPPDATA)) { if ($v) { $NotesReal += (Join-Path $v "radui-notes") } }
$NotesRealBefore = @{}
foreach ($d in $NotesReal) { $NotesRealBefore[$d] = (Test-Path -LiteralPath $d) }

$StartAt = $StartAt.ToUpper().Trim()
$OrderIds = @($AutoIds) + @($ManualIds) + @($LastId)
if ($StartAt) {
    if ($OrderIds -notcontains $StartAt) { Write-Host ("-StartAt " + $StartAt + ": not an item here. Items: " + ($OrderIds -join " ")); exit 2 }
    if ($ManualIds -contains $StartAt) { $ManualOnly = [switch]$true }
}
function Selected([string]$id) {
    if ($StartAt -and ([array]::IndexOf($OrderIds, $id) -lt [array]::IndexOf($OrderIds, $StartAt))) { return $false }
    if ($OnlyList.Count -eq 0) { return $true }
    return ($OnlyList -contains $id)
}
# Wanted: selected, and not an optional item left out.
function Wanted([string]$id) {
    if (-not (Selected $id)) { return $false }
    if ($OptionalIds -notcontains $id) { return $true }
    if ($WithOptional) { return $true }
    return ($OnlyList -contains $id)
}

# Write-Out: command output to the screen; a line that reports a failure
# (FAIL, panic:, ERROR) is printed whole in red so it stands out.
function Write-Out([string]$l) {
    if ($l -cmatch 'FAIL|panic:|ERROR') { Write-Host $l -ForegroundColor Red } else { Write-Host $l }
}
function Record([string]$id, [string]$res, [string]$note, [string]$log) {
    $title = $Titles[$id]
    [void]$script:Results.Add([pscustomobject]@{ Id = $id; Title = $title; Result = $res; Note = $note; Log = $log })
    $resColor = switch ($res) { "PASS" { "Green" } "FAIL" { "Red" } default { $null } }
    if ($res -eq "FAIL") {
        Write-Host ("  -> {0}: FAIL {1}" -f $id, $(if ($note) { "($note)" } else { "" })) -ForegroundColor Red
        $script:Running = ""; Save-Report; return
    }
    Write-Host ("  -> {0}: " -f $id) -NoNewline
    if ($resColor) { Write-Host $res -ForegroundColor $resColor -NoNewline } else { Write-Host $res -NoNewline }
    Write-Host (" {0}" -f $(if ($note) { "($note)" } else { "" }))
    $script:Running = ""
    Save-Report
}

function Log([string]$text) { Add-Content -LiteralPath $script:CurLog -Value $text -Encoding UTF8 }

# RunLog DIR EXE ARGS... : output to screen and CurLog (UTF-8); sets LastRc and LastLines.
# An error in the runner itself (not the program's exit code) is logged and
# gives LastRc -1, so the item records FAIL and the run goes on.
function RunLog([string]$dir, [string]$exe, [string[]]$cmdArgs) {
    $header = '$ (cd ' + $dir + '; ' + $exe + ' ' + ($cmdArgs -join ' ') + ')'
    Write-Host $header
    Log $header
    Set-Running $header
    $log = $script:CurLog
    $lines = @()
    $script:LastRc = -1
    Push-Location $dir
    try {
        $global:LASTEXITCODE = $null
        $lines = & $exe @cmdArgs 2>&1 | ForEach-Object {
            $l = "$_"
            Add-Content -LiteralPath $log -Value $l -Encoding UTF8
            Write-Out $l
            $l
        }
        $script:LastRc = $(if ($LASTEXITCODE -ne $null) { $LASTEXITCODE } else { -1 })
    } catch {
        $msg = "[runner error: $($_.Exception.Message)]"
        Write-Host $msg -ForegroundColor Red
        Log $msg
        $lines = @($lines) + $msg
        $script:LastRc = -1
    } finally { Pop-Location }
    $script:LastLines = @($lines)
    Log ("[exit " + $script:LastRc + "]")
}

function Quote-Arg([string]$a) {
    if ($a -eq "") { return '""' }
    if ($a -match '[\s"]') { return '"' + ($a -replace '"', '\"') + '"' }
    return $a
}

# RunLimit SECS DIR EXE ARGS...: like RunLog, but stops the program after SECS
# seconds ($script:TimedOut). The output is shown when the program ends.
function RunLimit([int]$secs, [string]$dir, [string]$exe, [string[]]$cmdArgs) {
    $header = '$ (cd ' + $dir + '; ' + $exe + ' ' + ($cmdArgs -join ' ') + ')   [limit ' + $secs + 's]'
    Write-Host $header
    Log $header
    Set-Running $header
    $out = Join-Path $TmpDir "step-out.txt"
    $err = Join-Path $TmpDir "step-err.txt"
    Remove-Item -LiteralPath $out, $err -Force -ErrorAction SilentlyContinue
    $argLine = (@($cmdArgs) | ForEach-Object { Quote-Arg $_ }) -join ' '
    $script:TimedOut = $false
    $p = Start-Process -FilePath $exe -ArgumentList $argLine -WorkingDirectory $dir -NoNewWindow -PassThru -RedirectStandardOutput $out -RedirectStandardError $err
    $null = $p.Handle   # PowerShell 5.1 forgets ExitCode without this
    if (-not $p.WaitForExit($secs * 1000)) {
        & taskkill /PID $p.Id /T /F 2>&1 | Out-Null
        $script:TimedOut = $true
        $p.WaitForExit(5000) | Out-Null
    }
    $script:LastRc = $p.ExitCode
    $lines = @()
    foreach ($f in @($out, $err)) {
        if (Test-Path -LiteralPath $f) { $lines += @(Get-Content -LiteralPath $f -Encoding UTF8) }
    }
    if ($script:TimedOut) { $lines += "[stopped after $secs s: no answer in time]" }
    foreach ($l in $lines) { Write-Out $l; Log $l }
    $script:LastLines = @($lines)
    Log ("[exit " + $script:LastRc + "]")
    Remove-Item -LiteralPath $out, $err -Force -ErrorAction SilentlyContinue
}

function CountMatch([string]$pattern) {
    return @($script:LastLines | Where-Object { $_ -match $pattern }).Count
}
function Has([string]$pattern) { return ((CountMatch $pattern) -gt 0) }

function BeginItem([string]$id) {
    Write-Host ""
    Write-Host "[$id] $($Titles[$id])   ($(Kind $id))"
    Write-Host "----------------------------------------------------------------------"
    $script:CurLog = Join-Path $LogDir "$id.log"
    Set-Content -LiteralPath $script:CurLog -Value "" -Encoding UTF8
    Set-Running "item $id"
}

# Set-Running TEXT: notes what is running and saves the report, so that a
# run killed from outside (the console closed, Ctrl+C, a crash of
# PowerShell itself) still leaves a report that says where it stopped.
function Set-Running([string]$text) {
    $script:Running = $text
    Save-Report
}

# Run-Item ID: runs Item-ID; an error in the runner records FAIL for ID
# (unless the item already recorded a result) and the run goes on.
function Run-Item([string]$id) {
    $before = $script:Results.Count
    try {
        & "Item-$id"
    } catch {
        $msg = "runner error: $($_.Exception.Message) (line $($_.InvocationInfo.ScriptLineNumber))"
        Write-Host "  $msg" -ForegroundColor Red
        try { if ($script:CurLog) { Log $msg } } catch { }
        $done = @($script:Results | Select-Object -Skip $before | Where-Object { $_.Id -eq $id }).Count -gt 0
        if (-not $done) { Record $id "FAIL" $msg $script:CurLog }
    }
}

# Item text from v2.0.1-smoke-tests.md: "- **ID.**" up to the next item or heading.
function Item-Text([string]$id) {
    $all = [System.IO.File]::ReadAllLines($KitMd, [System.Text.Encoding]::UTF8)
    $out = New-Object System.Collections.ArrayList
    $on = $false
    foreach ($l in $all) {
        if ($on) {
            if ($l.StartsWith("- **") -or $l.StartsWith("#")) { break }
            if ($l.StartsWith("  ")) { $l = $l.Substring(2) }
            [void]$out.Add($l)
        } elseif ($l -eq ("- **" + $id + ".**")) { $on = $true }
    }
    while ($out.Count -gt 0 -and -not $out[$out.Count - 1].Trim()) { $out.RemoveAt($out.Count - 1) }
    return $out
}
# Say: extra hints from the script itself. Plain text, never cyan (cyan is only for the .md text).
function Say([string]$text) { Write-Host $text }
function Show-Text([string]$id) {
    foreach ($l in (Item-Text $id)) { Write-Host $l -ForegroundColor Cyan }
    Write-Host "----------------------------------------------------------------------"
}
function Manual-Head([string]$id) { BeginItem $id; Show-Text $id }

# ---------- setup ----------
$env:GOPRIVATE = "git.radon.win"
$env:GOTOOLCHAIN = $(if ($env:RADTEST_GOTOOLCHAIN) { $env:RADTEST_GOTOOLCHAIN } else { "go1.26.12" })
$env:CGO_ENABLED = "0"
# Everything Go writes goes into the work folder too.
$env:GOPATH = Join-Path $Base "go"
$env:GOMODCACHE = Join-Path (Join-Path (Join-Path $Base "go") "pkg") "mod"
$env:GOCACHE = Join-Path (Join-Path $Base "go") "cache"
$env:GOTMPDIR = $TmpDir
$env:GOFLAGS = "-modcacherw"
if (Test-Path Env:GOARCH) { Remove-Item Env:GOARCH }
if (Test-Path Env:GOOS) { Remove-Item Env:GOOS }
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

# Copy the kit (this script's ..\: the item texts and the helpers) before the
# checkouts move: this script may live in the radlib-go checkout itself.
$KitSrc = Split-Path -Parent $PSScriptRoot
if (-not (Test-Path (Join-Path $KitSrc "v2.0.1-smoke-tests.md")) -or -not (Test-Path (Join-Path (Join-Path $KitSrc "helpers") "qa2sys"))) {
    Write-Host "ERROR: cannot find v2.0.1-smoke-tests.md and helpers\ in $KitSrc."
    Write-Host "Run the script from its place in a radlib-go checkout: radlib-go\testing\runners\run-smoke-2.0.1.ps1"
    exit 1
}
foreach ($d in @($LogDir, $Bin, $TmpDir)) { New-Item -ItemType Directory -Force -Path $d | Out-Null }
Remove-Item -Recurse -Force -LiteralPath $Kit -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force -Path $Kit | Out-Null
Copy-Item -LiteralPath (Join-Path $KitSrc "v2.0.1-smoke-tests.md") -Destination $Kit
Copy-Item -LiteralPath (Join-Path $KitSrc "helpers") -Destination $Kit -Recurse

Write-Host "== v2.0.1 smoke test (windows $WinArch) =="
Write-Host "Windows architecture: $WinArch  (PowerShell process: $env:PROCESSOR_ARCHITECTURE)"
if ($WinArch -ne "amd64" -and $WinArch -ne "arm64") { Write-Host "Note: this list is for Windows 11 x86_64 or arm64; this machine says $WinArch." }
Write-Host "Work dir: $Base"
Write-Host "Toolchain: GOTOOLCHAIN=$($env:GOTOOLCHAIN) (Go may download it on first use; this can take a minute)"
$script:GoVersion = (& go version 2>&1 | ForEach-Object { "$_" }) -join " "
if ($LASTEXITCODE -ne 0) { Write-Host "ERROR: 'go version' failed: $($script:GoVersion)"; exit 1 }
Write-Host $script:GoVersion
$script:GoHostArch = ""
try { $script:GoHostArch = ((& go env GOHOSTARCH 2>&1 | ForEach-Object { "$_" }) -join "").Trim() } catch { }
if ($script:GoHostArch) {
    Write-Host "Go runs as: $($script:GoHostArch)"
    if ($WinArch -eq "arm64" -and $script:GoHostArch -ne "arm64") { Write-Host "Note: this Go is the x64 build running under emulation. For a native test install the arm64 Go (winget install GoLang.Go picks it on arm64)." }
}

# SyncRepo NAME COMMIT: clone or fetch, then check out COMMIT (a full commit,
# or origin/main) detached. Returns $true when the checkout is at COMMIT.
function SyncRepo([string]$name, [string]$commit) {
    $dir = Join-Path $Base $name
    if ($env:RADTEST_SRC) { $url = Join-Path $env:RADTEST_SRC $name } else { $url = "https://git.radon.win/radon/$name.git" }
    if (Test-Path (Join-Path $dir ".git")) {
        Write-Host "Updating $name ..."
        & git -C $dir fetch -q origin
        if ($LASTEXITCODE -ne 0) { Write-Host "ERROR: git fetch failed for $name"; return $false }
    } else {
        Write-Host "Cloning $name ..."
        & git clone -q $url $dir
        if ($LASTEXITCODE -ne 0) { Write-Host "ERROR: git clone failed for $name (if it asks for a login, use your usual git credentials)"; return $false }
    }
    Remove-Item -Recurse -Force -LiteralPath (Join-Path $dir $HelperDir) -ErrorAction SilentlyContinue
    $rp = @(& git -C $dir rev-parse -q --verify ($commit + "^{commit}") 2>$null)
    $rc = $LASTEXITCODE
    $want = $(if ($rp.Count) { "$($rp[0])".Trim() } else { "" })
    if ($rc -ne 0 -or -not $want) { Write-Host "ERROR: $name has no commit $commit (fetch failed, or that commit is not on the server?)"; return $false }
    & git -C $dir checkout -q --detach $want
    if ($LASTEXITCODE -ne 0) { Write-Host "ERROR: cannot check out $commit in $name (local changes?)"; return $false }
    $full = "$((& git -C $dir rev-parse HEAD) | Select-Object -First 1)".Trim()
    if ($full -ne $want) { Write-Host "ERROR: $name is at $full, expected $want ($commit)"; return $false }
    Write-Host ("  {0} at {1} ({2})" -f $name, $full, $commit)
    return $true
}
if (-not $RadlibCommit) {
    Write-Host "Note: cannot read the commit of this script's own checkout ($PSScriptRoot); testing radlib-go at origin/main instead."
    $RadlibCommit = "origin/main"
}
if (-not (SyncRepo "radlib-go" $RadlibCommit)) { exit 1 }
if (-not (SyncRepo "radui-go" $RaduiCommit)) { exit 1 }
$script:LibRev = "$((& git -C $Lib rev-parse HEAD) | Select-Object -First 1)".Trim()
$script:UiRev = "$((& git -C $UI rev-parse HEAD) | Select-Object -First 1)".Trim()
# radui's go.mod line for radlib-go/v2: the radlib version radui itself asks for.
$script:UiRequire = "(not found)"
try {
    $rq = @(Get-Content -LiteralPath (Join-Path $UI "go.mod") -ErrorAction Stop | Where-Object { $_ -match 'git\.radon\.win/radon/radlib-go/v2\s' } | Select-Object -First 1)
    if ($rq.Count) { $script:UiRequire = $rq[0].Trim() }
} catch { }
Write-Host "radlib-go: $($script:LibRev)"
Write-Host "radui-go:  $($script:UiRev)"
Write-Host "radui-go go.mod: $($script:UiRequire)"
$script:GoVersion = (& go version 2>&1 | ForEach-Object { "$_" }) -join " "

# Need-Bin NAME: builds a program into $Bin once per run. The helpers' source is
# copied into the checkout under test, built, and deleted again at once.
$script:Built = @{}
function Need-Bin([string]$name) {
    if ($script:Built[$name]) { return $true }
    $exe = Join-Path $Bin "$name.exe"
    Write-Host "Building $name ..."
    $repo = $UI; $pkg = ""; $copy = ""
    switch ($name) {
        "widgets" { $pkg = "./examples/widgets" }
        "notes"   { $pkg = "./apps/notes" }
        "qa2ui"   { $copy = "qa2ui" }
        "qa2sys"  { $repo = $Lib; $copy = "qa2sys" }
    }
    $tmp = Join-Path $repo $HelperDir
    if ($copy) {
        Remove-Item -Recurse -Force -LiteralPath $tmp -ErrorAction SilentlyContinue
        New-Item -ItemType Directory -Force -Path (Join-Path $tmp $copy) | Out-Null
        Copy-Item -Path (Join-Path (Join-Path (Join-Path $Kit "helpers") $copy) "*.go") -Destination (Join-Path $tmp $copy)
        $pkg = "./$HelperDir/$copy"
    }
    Push-Location $repo
    try { & go build -o $exe $pkg 2>&1 | ForEach-Object { Write-Host "$_" } } finally {
        Pop-Location
        if ($copy) { Remove-Item -Recurse -Force -LiteralPath $tmp -ErrorAction SilentlyContinue }
    }
    if ($LASTEXITCODE -ne 0 -or -not (Test-Path $exe)) { Write-Host "ERROR: building $name failed"; return $false }
    $script:Built[$name] = $true
    return $true
}

# Helper SECS ARGS...: runs qa2sys; returns @(result, note) from its RESULT line.
function Helper([int]$secs, [string[]]$hArgs) {
    RunLimit $secs $Base (Join-Path $Bin "qa2sys.exe") $hArgs
    $r = @($script:LastLines | Where-Object { $_ -match '^RESULT ' } | Select-Object -Last 1)
    $what = $hArgs[0]
    if ($script:TimedOut) { return @("FAIL", "${what}: hung, stopped after $secs s") }
    if ($r.Count -eq 0) { return @("FAIL", "${what}: no RESULT line (exit $($script:LastRc))") }
    $t = $r[0].Substring(7)
    $v = $t.Split(" ")[0]
    $res = @($v, ("${what}: " + $t.Substring($v.Length).Trim()))
    if (Has 'panic|fatal error') { $res = @("FAIL", $res[1] + "; crash text in the output") }
    return $res
}

# ---------- Recycle Bin ----------
# Bin-Records PREFIX: the Recycle Bin's own record ($I file) of every item whose
# original path starts with PREFIX, on PREFIX's drive. Explorer's Restore uses
# the same records.
function Bin-Records([string]$prefix) {
    $out = @()
    $root = [System.IO.Path]::GetPathRoot($prefix)
    if (-not $root -or -not $Sid) { return $out }
    $dir = Join-Path $root ('$Recycle.Bin\' + $Sid)
    if (-not (Test-Path -LiteralPath $dir)) { return $out }
    foreach ($f in @(Get-ChildItem -LiteralPath $dir -Force -Filter '$I*' -ErrorAction SilentlyContinue)) {
        try { $b = [System.IO.File]::ReadAllBytes($f.FullName) } catch { continue }
        if ($b.Length -lt 28) { continue }
        $ver = [BitConverter]::ToInt64($b, 0)
        if ($ver -eq 2) {
            $n = [BitConverter]::ToInt32($b, 24)
            $len = [Math]::Min([Math]::Max(0, ($n - 1) * 2), $b.Length - 28)
            $path = [System.Text.Encoding]::Unicode.GetString($b, 28, $len)
        } else {
            $path = [System.Text.Encoding]::Unicode.GetString($b, 24, [Math]::Min(520, $b.Length - 24))
        }
        $path = $path.TrimEnd([char]0)
        if ($path.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) {
            $out += [pscustomobject]@{ Orig = $path; I = $f.FullName; R = (Join-Path $dir ('$R' + $f.Name.Substring(2))) }
        }
    }
    return $out
}
function Bin-Remove($rec) {
    Remove-Item -LiteralPath $rec.R -Recurse -Force -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $rec.I -Force -ErrorAction SilentlyContinue
}
function Bin-Restore($rec) {
    Move-Item -LiteralPath $rec.R -Destination $rec.Orig
    Remove-Item -LiteralPath $rec.I -Force -ErrorAction SilentlyContinue
}

function Remove-TestDirs {
    foreach ($d in $TestDirs) { Remove-Item -Recurse -Force -LiteralPath (Join-Path $Base $d) -ErrorAction SilentlyContinue }
    foreach ($repo in @($Lib, $UI)) { Remove-Item -Recurse -Force -LiteralPath (Join-Path $repo $HelperDir) -ErrorAction SilentlyContinue }
}

# ======================================================================
# Automatic items
# ======================================================================
function Item-W1 {
    $id = "W1"; $res = "PASS"; $notes = ""
    BeginItem $id
    foreach ($repo in @($Lib, $UI)) {
        RunLog $repo "go" @("test","-short","-count=1","./...")
        $bad = CountMatch 'FAIL|panic'
        if ($script:LastRc -ne 0 -or $bad -ne 0) { $res = "FAIL"; $notes += " $(Split-Path $repo -Leaf): exit $($script:LastRc), $bad FAIL/panic line(s)." }
    }
    if ($res -eq "PASS") { $notes = "no FAIL/panic lines in either repo" }
    Record $id $res $notes.Trim() $script:CurLog
}

function Item-W2 {
    $id = "W2"; $res = "PASS"; $notes = @()
    BeginItem $id
    if (-not (Need-Bin "qa2sys")) { Record $id "FAIL" "could not build the helper" $script:CurLog; return }
    $t = Join-Path $Base "t"
    Remove-Item -Recurse -Force -LiteralPath $t -ErrorAction SilentlyContinue
    New-Item -ItemType Directory -Force -Path (Join-Path $t "radtest-folder") | Out-Null
    $cafe = "radtest-caf" + [char]0x00E9 + " 1.txt"
    $items = @((Join-Path $t "radtest-file.txt"), (Join-Path $t "radtest-folder"), (Join-Path $t $cafe))
    [System.IO.File]::WriteAllText($items[0], "hi`n")
    [System.IO.File]::WriteAllText((Join-Path (Join-Path $t "radtest-folder") "in.txt"), "hi`n")
    [System.IO.File]::WriteAllText($items[2], "hi`n")
    $start = Get-Date
    RunLimit 120 $Base (Join-Path $Bin "qa2sys.exe") (@("trash") + $items)
    if ($script:TimedOut) { $res = "FAIL"; $notes += "the helper hung (a dialog may have been waiting)" }
    $n = CountMatch '^trashed:'
    if ($n -ne 3) { $res = "FAIL"; $notes += "$n of 3 trashed: lines" }
    $secs = [int]((Get-Date) - $start).TotalSeconds
    foreach ($p in $items) { if (Test-Path -LiteralPath $p) { $res = "FAIL"; $notes += "$(Split-Path $p -Leaf) is still in t" } }
    RunLimit 60 $Base (Join-Path $Bin "qa2sys.exe") @("trash", (Join-Path $t "radtest-missing"))
    if (-not (Has '^ERROR:')) { $res = "FAIL"; $notes += "trashing a missing file did not say ERROR" }
    $recs = @(Bin-Records ($t + "\"))
    Log "Recycle Bin records from t:"
    foreach ($r in $recs) { Log ("  " + $r.Orig + "  <- " + $r.R) }
    foreach ($p in $items) {
        $hit = @($recs | Where-Object { $_.Orig -eq $p })
        if ($hit.Count -ne 1) { $res = "FAIL"; $notes += "$($hit.Count) bin records for $(Split-Path $p -Leaf), want 1" }
    }
    $f = @($recs | Where-Object { $_.Orig -eq $items[0] })
    if ($f.Count -eq 1) {
        try { Bin-Restore $f[0] } catch { $res = "FAIL"; $notes += "restore failed: $_" }
        $txt = ""
        if (Test-Path -LiteralPath $items[0]) { $txt = [System.IO.File]::ReadAllText($items[0]) }
        if ($txt -ne "hi`n") { $res = "FAIL"; $notes += "restored radtest-file.txt has the wrong text" } else { $notes += "radtest-file.txt restored" }
    }
    $d = @($recs | Where-Object { $_.Orig -eq $items[1] })
    if ($d.Count -eq 1 -and -not (Test-Path -LiteralPath (Join-Path $d[0].R "in.txt"))) { $res = "FAIL"; $notes += "in.txt is not inside the folder in the bin" }
    foreach ($r in @(Bin-Records ($t + "\"))) { Bin-Remove $r }
    if (@(Bin-Records ($t + "\")).Count -ne 0) { $res = "FAIL"; $notes += "test items are still in the Recycle Bin" }
    Remove-Item -Recurse -Force -LiteralPath $t -ErrorAction SilentlyContinue
    if ($res -eq "PASS") { $notes = @("3 items in the bin with their original paths, in $secs s, no dialog; restored and cleaned") + $notes }
    Record $id $res ($notes -join "; ") $script:CurLog
}

function Item-W5 {
    $id = "W5"; $res = "PASS"; $notes = ""
    BeginItem $id
    RunLog $Lib "go" @("test","-count=1","-timeout","10m","-v","./sys/win32")
    if ($script:LastRc -ne 0 -or (CountMatch '^ok') -lt 1) { $res = "FAIL"; $notes += " sys/win32: exit $($script:LastRc)." }
    if ((CountMatch '^--- PASS: TestCallPointerSurvivesStackGrowth') -lt 1) { $res = "FAIL"; $notes += " TestCallPointerSurvivesStackGrowth did not PASS." }
    $env:GOARCH = "386"
    try { RunLog $Lib "go" @("test","-count=1","-timeout","10m","./sys/win32","./sys/serial") } finally { Remove-Item Env:GOARCH }
    if ($script:LastRc -ne 0 -or (CountMatch '^ok') -lt 2) { $res = "FAIL"; $notes += " 386: exit $($script:LastRc), $(CountMatch '^ok') ok line(s), want 2." }
    if ($res -eq "PASS") { $notes = "sys/win32 ok (TestCallPointerSurvivesStackGrowth PASS); 386 sys/win32 and sys/serial ok" }
    Record $id $res $notes.Trim() $script:CurLog
}

function Item-W6 {
    $id = "W6"; $res = "PASS"; $notes = @()
    BeginItem $id
    if (-not (Need-Bin "qa2sys")) { Record $id "FAIL" "could not build the helper" $script:CurLog; return }
    $cases = @(
        @(@("notify","-wait","0"), 'no notification service'),
        @(@("tray","-wait","5s"), 'no system tray'),
        @(@("keyring"), 'no Secret Service')
    )
    foreach ($c in $cases) {
        $r = Helper 60 $c[0]
        if ($r[0] -ne "NOTRUN") { $res = "FAIL"; $notes += "$($r[1]) (want a clean not-available)" }
        elseif (-not (Has $c[1])) { $res = "FAIL"; $notes += "$($c[0][0]): message lacks '$($c[1])'" }
        else { $notes += "$($c[0][0]): not available, cleanly" }
    }
    Record $id $res ($notes -join "; ") $script:CurLog
}

function Item-W9 {
    $id = "W9"; $res = "PASS"; $notes = @()
    BeginItem $id
    $t0 = Get-Date
    $env:GOARCH = "386"
    try { RunLog $UI "go" @("test","-v","-short","-count=1","-timeout","15m","./window") } finally { Remove-Item Env:GOARCH }
    $crash = CountMatch '0xc0000409'
    if ($script:LastRc -ne 0 -or $crash -gt 0) {
        $res = "FAIL"; $notes += "386 window tests: exit $($script:LastRc), $crash 0xc0000409 line(s)"
        Write-Host "Running again with GODEBUG=asyncpreemptoff=1 (#85) ..."
        $env:GOARCH = "386"; $env:GODEBUG = "asyncpreemptoff=1"
        try { RunLog $UI "go" @("test","-v","-short","-count=1","-timeout","15m","./window") } finally { Remove-Item Env:GOARCH; Remove-Item Env:GODEBUG }
        $notes += "with asyncpreemptoff=1: exit $($script:LastRc), $(CountMatch '0xc0000409') 0xc0000409 line(s)"
        try {
            $ev = @(Get-WinEvent -FilterHashtable @{ LogName = 'Application'; ProviderName = 'Application Error'; StartTime = $t0 } -MaxEvents 5 -ErrorAction Stop)
            Log "Application Error events since the test started:"
            foreach ($e in $ev) { Log ($e.TimeCreated.ToString("s") + " " + ($e.Message -replace "[\r\n]+", " | ")) }
            $notes += "$($ev.Count) Application Error event(s) saved in the log"
        } catch { $notes += "no Application Error events found" }
    } else { $notes += "386 window tests ok, no 0xc0000409" }

    RunLog $UI "go" @("run","build.go","-Dversion=0.0.1","archives")
    $tgz = Join-Path (Join-Path $UI "dist") "notes-0.0.1-linux-amd64.tar.gz"
    if ($script:LastRc -ne 0 -or -not (Test-Path -LiteralPath $tgz)) { $res = "FAIL"; $notes += "build.go archives failed (exit $($script:LastRc))" }
    else {
        $tar = Join-Path $env:SystemRoot "System32\tar.exe"
        if (-not (Test-Path $tar)) { $tar = "tar" }
        RunLog $Base $tar @("-tvzf", $tgz)
        $line = @($script:LastLines | Where-Object { $_ -match 'notes-0\.0\.1-linux-amd64/notes$' } | Select-Object -First 1)
        if ($line.Count -eq 0) { $res = "FAIL"; $notes += "no notes-0.0.1-linux-amd64/notes in the archive" }
        elseif ($line[0] -notmatch '^-rwxr-xr-x') { $res = "FAIL"; $notes += "notes has mode $($line[0].Substring(0,10)), want -rwxr-xr-x" }
        else { $notes += "archive keeps -rwxr-xr-x on notes" }
        Copy-Item -LiteralPath $tgz -Destination $Base -Force
        $notes += "copy $(Join-Path $Base 'notes-0.0.1-linux-amd64.tar.gz') to the Fedora machine for F13"
    }
    Remove-Item -Recurse -Force -LiteralPath (Join-Path $UI "dist"), (Join-Path $UI ".build-cache") -ErrorAction SilentlyContinue
    Record $id $res ($notes -join "; ") $script:CurLog
}

function Item-W10 {
    $id = "W10"; $res = "PASS"; $notes = ""
    BeginItem $id
    $env:GOARCH = "386"
    try { RunLog $Lib "go" @("test","-short","-count=1","./compress/...") } finally { Remove-Item Env:GOARCH }
    $bad = CountMatch 'FAIL|panic'
    if ($script:LastRc -ne 0 -or $bad -ne 0) { $res = "FAIL"; $notes = "exit $($script:LastRc), $bad FAIL/panic line(s)" } else { $notes = "no FAIL/panic lines" }
    Record $id $res $notes $script:CurLog
}

# ---------- platform items (WP): tests CI has no runner for ----------
# CI runs linux/amd64 only. These run the Windows code as 386, a window
# test on Win32, and the tests that need the machine's own fonts.

# Plat-Pkgs DIR GOARCH: the packages in DIR whose files for windows/GOARCH
# differ from linux/amd64's (what CI tests). The template uses backquotes:
# PowerShell 5.1 drops double quotes inside native arguments.
function Plat-Pkgs([string]$dir, [string]$goarch) {
    $f = '{{.ImportPath}} {{join .GoFiles `,`}} {{join .TestGoFiles `,`}} {{join .XTestGoFiles `,`}} {{join .SFiles `,`}}'
    $here = @(); $ci = @()
    Push-Location $dir
    try {
        if ($goarch) { $env:GOARCH = $goarch }
        $here = @(& go list -e -f $f ./... 2>$null | ForEach-Object { "$_" })
        $env:GOOS = "linux"; $env:GOARCH = "amd64"
        $ci = @(& go list -e -f $f ./... 2>$null | ForEach-Object { "$_" })
    } finally {
        Remove-Item Env:GOOS -ErrorAction SilentlyContinue
        Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
        Pop-Location
    }
    $seen = @{}
    foreach ($l in $ci) { $seen[$l] = $true }
    return @($here | Where-Object { -not $seen.ContainsKey($_) } | ForEach-Object { ($_ -split ' ')[0] })
}

# Expect-Pass NAMES: problems with the last go test -v run: a named test
# that did not PASS, any SKIP, FAIL or panic lines, a non-zero exit.
function Expect-Pass([string[]]$names) {
    $p = @()
    foreach ($n in $names) { if (-not (Has ('^\s*--- PASS: ' + $n + ' '))) { $p += "$n did not PASS" } }
    $sk = @($script:LastLines | Where-Object { $_ -match '--- SKIP: (\S+)' } | ForEach-Object { $Matches[1] })
    if ($sk.Count) { $p += "SKIP counts as FAIL here: $($sk -join ' ')" }
    if (Has '^(--- FAIL|FAIL|panic)') { $p += "FAIL or panic lines" }
    if ($script:LastRc -ne 0) { $p += "go test exit $($script:LastRc)" }
    return $p
}

function Item-WP1 {
    $id = "WP1"; $res = "PASS"; $notes = @()
    BeginItem $id
    foreach ($repo in @($Lib, $UI)) {
        $name = Split-Path $repo -Leaf
        # radui's window package is W9's (with its #85 retry), so it is left out here.
        $pk = @(Plat-Pkgs $repo "386" | Where-Object { $_ -notmatch '/window$' })
        $line = "${name}: $($pk.Count) package(s) with Windows files CI never tests: $($pk -join ' ')"
        Write-Host $line; Log $line
        if ($pk.Count -eq 0) { $res = "FAIL"; $notes += "${name}: no Windows-only packages found (go list failed?)"; continue }
        $env:GOARCH = "386"
        try { RunLog $repo "go" (@("test","-short","-count=1","-timeout","20m") + $pk) } finally { Remove-Item Env:GOARCH }
        $bad = CountMatch '^(--- FAIL|FAIL|panic)'
        if ($script:LastRc -ne 0 -or $bad -ne 0) { $res = "FAIL"; $notes += "${name}: exit $($script:LastRc), $bad FAIL/panic line(s)" }
        else { $notes += "${name}: $($pk.Count) package(s) ok as 386" }
    }
    Record $id $res ($notes -join "; ") $script:CurLog
}

function Item-WP2 {
    $id = "WP2"; $res = "PASS"; $notes = @()
    BeginItem $id
    Write-Host "Small windows open and close by themselves. Please do not click or type until this item prints PASS or FAIL."
    $env:RADUI_E2E = "1"
    try { RunLog $UI "go" @("test","-count=1","-timeout","5m","-v","-run","^TestIssue261ClosedRootE2E$","./widget") } finally { Remove-Item Env:RADUI_E2E }
    $notes += @(Expect-Pass @("TestIssue261ClosedRootE2E"))
    if ($notes.Count) { $res = "FAIL" } else { $notes = @("TestIssue261ClosedRootE2E PASS on Win32, no SKIP") }
    Record $id $res ($notes -join "; ") $script:CurLog
}

function Item-WP3 {
    $id = "WP3"; $res = "PASS"; $notes = @()
    BeginItem $id
    RunLog $Lib "go" @("test","-count=1","-v","-run","^TestSystem$","./font/sysfont")
    $p = @(Expect-Pass @("TestSystem"))
    $m = @($script:LastLines | Where-Object { $_ -match 'default sans: ' } | Select-Object -First 1)
    $env:RADUI_REQUIRE_FONTS = "1"
    try { RunLog $UI "go" @("test","-count=1","-v","./gfx/pdfcanvas") } finally { Remove-Item Env:RADUI_REQUIRE_FONTS }
    if ($script:LastRc -ne 0 -or (Has '^(--- FAIL|FAIL|panic)')) { $p += "gfx/pdfcanvas: exit $($script:LastRc), FAIL or panic lines" }
    $mf = @($script:LastLines | Where-Object { $_ -match 'missing font: ' } | Select-Object -First 1)
    if ($mf.Count) { $p += $mf[0].Trim() }
    if ($p.Count) { $res = "FAIL"; $notes = $p }
    else { $notes = @("system fonts found; pdfcanvas font tests PASS with RADUI_REQUIRE_FONTS=1"); if ($m.Count) { $notes += $m[0].Trim() } }
    Record $id $res ($notes -join "; ") $script:CurLog
}

# ---------- bug-dive (WD1) ----------
function Item-WD1 {
    $id = "WD1"; $res = "PASS"; $notes = ""
    BeginItem $id
    # No -short: the tests that run the go command (app/build) and the
    # ReadDirectoryChangesW tests (sys/fswatch) run too.
    RunLog $Lib "go" @("test","-count=1","-timeout","20m","./sys/fswatch","./app/build")
    $bad = CountMatch 'FAIL|panic'
    if ($script:LastRc -ne 0 -or $bad -ne 0) { $res = "FAIL"; $notes = "exit $($script:LastRc), $bad FAIL/panic line(s)" }
    else { $notes = "sys/fswatch and app/build ok (not -short), no FAIL/panic lines" }
    Record $id $res $notes $script:CurLog
}

function Item-WZ {
    $id = "WZ"; $res = "PASS"; $notes = @()
    BeginItem $id
    foreach ($repo in @($Lib, $UI)) {
        $s = @(& git -C $repo status --porcelain --ignored 2>&1 | ForEach-Object { "$_" } | Where-Object { $_.Trim() })
        Log ("git status in " + $repo + ": " + $(if ($s.Count) { $s -join " " } else { "clean" }))
        if ($s.Count -ne 0) { $res = "FAIL"; $notes += "$(Split-Path $repo -Leaf) is not clean: $(($s | Select-Object -First 5) -join ' ')" }
    }
    foreach ($d in $TestDirs) { if (Test-Path -LiteralPath (Join-Path $Base $d)) { $res = "FAIL"; $notes += "$d is still in the work folder" } }
    $recs = @(Bin-Records ($Base + "\"))
    if ($recs.Count -ne 0) { $res = "FAIL"; $notes += "Recycle Bin items from the work folder: $(($recs | ForEach-Object { $_.Orig }) -join ', ')" }
    foreach ($d in $NotesReal) {
        if (-not (Test-Path -LiteralPath $d)) { continue }
        if (-not $NotesRealBefore[$d]) { $res = "FAIL"; $notes += "$d was created"; continue }
        $new = @(Get-ChildItem -LiteralPath $d -Recurse -Force -ErrorAction SilentlyContinue | Where-Object { $_.LastWriteTime -ge $StartTime } | Select-Object -First 3)
        if ($new.Count) { $res = "FAIL"; $notes += "changed during the run in ${d}: $(($new | ForEach-Object { $_.Name }) -join ', ') (was your own Notes running?)" }
    }
    if ($res -eq "PASS") { $notes = @("checkouts clean, test folders gone, Recycle Bin clean, real Notes folders untouched") + $notes }
    Record $id $res ($notes -join "; ") $script:CurLog
}

function Run-Auto {
    Write-Host ""; Write-Host "######## PART 1: AUTOMATIC ITEMS (you can walk away) ########"
    # Build every program once at the start, so that a build error shows early.
    $script:CurLog = Join-Path $LogDir "build.log"
    Set-Content -LiteralPath $script:CurLog -Value "" -Encoding UTF8
    foreach ($b in @("qa2sys", "qa2ui", "widgets", "notes")) {
        try { [void](Need-Bin $b) } catch { Write-Host "ERROR: building $b failed: $($_.Exception.Message)" -ForegroundColor Red }
    }
    foreach ($id in $AutoIds) {
        if (Wanted $id) { Run-Item $id }
    }
}

# ======================================================================
# Items that need your eyes or hands
# ======================================================================
function Stop-App {
    if ($script:AppProc -ne $null) {
        try { & taskkill /PID $script:AppProc.Id /T /F 2>&1 | Out-Null } catch { }
        # Wait for it to end, so that its files can be removed next.
        try { [void]$script:AppProc.WaitForExit(5000) } catch { }
    }
    $script:AppProc = $null; $script:AppKey = ""
}

# Notes keeps its settings in %AppData%\radui-notes (radlib sys/dirs reads the
# APPDATA variable), other files in %LocalAppData%, and its single-instance
# lock in %TMP%. Notes is started with all four pointed into the work folder
# ($Base\home), so your real Notes settings are never read or written, and a
# Notes of your own that is running does not swallow the test window.
$NotesHome = Join-Path $Base "home"
$NotesAppData = Join-Path (Join-Path $NotesHome "AppData") "Roaming"
$NotesLocal = Join-Path (Join-Path $NotesHome "AppData") "Local"
$NotesTemp = Join-Path $NotesLocal "Temp"
$NotesSettings = Join-Path (Join-Path $NotesAppData "radui-notes") "settings.toml"
$NotesDir = Join-Path $Base "notes"

function Launch-App([string]$key) {
    if (-not (Need-Bin $key)) { return }
    $script:AppLog = Join-Path $LogDir "app-$key.log"
    $errLog = Join-Path $LogDir "app-$key.err.log"
    Write-Host "Starting: $key   (the window appears in a few seconds)"
    $exe = Join-Path $Bin "$key.exe"
    if ($key -eq "notes") {
        foreach ($d in @($NotesAppData, $NotesTemp, $NotesDir)) { New-Item -ItemType Directory -Force -Path $d | Out-Null }
        $saved = @{}
        foreach ($v in @("APPDATA", "LOCALAPPDATA", "TMP", "TEMP")) { $saved[$v] = [Environment]::GetEnvironmentVariable($v, "Process") }
        try {
            # Start-Process passes this process's environment on to Notes.
            [Environment]::SetEnvironmentVariable("APPDATA", $NotesAppData, "Process")
            [Environment]::SetEnvironmentVariable("LOCALAPPDATA", $NotesLocal, "Process")
            [Environment]::SetEnvironmentVariable("TMP", $NotesTemp, "Process")
            [Environment]::SetEnvironmentVariable("TEMP", $NotesTemp, "Process")
            $script:AppProc = Start-Process -FilePath $exe -ArgumentList ("-dir " + (Quote-Arg $NotesDir)) -WorkingDirectory $Base -PassThru -RedirectStandardOutput $script:AppLog -RedirectStandardError $errLog
        } finally {
            foreach ($v in $saved.Keys) { [Environment]::SetEnvironmentVariable($v, $saved[$v], "Process") }
        }
    } else {
        $script:AppProc = Start-Process -FilePath $exe -WorkingDirectory $Base -PassThru -RedirectStandardOutput $script:AppLog -RedirectStandardError $errLog
    }
    $script:AppKey = $key
    $script:AppMark = 0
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
function App-Lines {
    if (-not (Test-Path -LiteralPath $script:AppLog)) { return @() }
    $all = @(Get-Content -LiteralPath $script:AppLog -Encoding UTF8 -ErrorAction SilentlyContinue)
    return @($all | Select-Object -Skip $script:AppMark)
}
function App-Mark { $script:AppMark = @(Get-Content -LiteralPath $script:AppLog -ErrorAction SilentlyContinue).Count }

function Ask-Result {
    $res = ""
    while ($true) {
        $a = (Read-Host 'Did every step match its "You should see"? [y]es / [n]o / [s]kip').Trim().ToLower()
        if ($a -in @("y","yes","p")) { $res = "PASS"; break }
        if ($a -in @("n","no","f")) { $res = "FAIL"; break }
        if ($a -in @("s","skip")) { $res = "SKIP"; break }
    }
    if ($res -eq "FAIL") { $note = Read-Host "What did you see instead?" }
    else { $note = Read-Host "Anything to add? (Enter for nothing)" }
    return @($res, $note)
}
# Fold-Answer RES NOTES ANSWER: the person's answer combined with the automatic checks.
function Fold-Answer([string]$res, [string[]]$notes, $ans) {
    if ($ans[0] -eq "FAIL") { $res = "FAIL" } elseif ($ans[0] -eq "SKIP" -and $res -eq "PASS") { $res = "SKIP" }
    $n = "you: " + $ans[0] + $(if ($ans[1]) { " (" + $ans[1] + ")" } else { "" })
    if (@($notes).Count -gt 0) { $n += "; auto: " + ($notes -join "; ") }
    return @($res, $n)
}

function Item-W3 {
    $id = "W3"; $res = "PASS"; $notes = @()
    Manual-Head $id
    if (-not (Need-Bin "qa2sys")) { Record $id "FAIL" "could not build the helper" $script:CurLog; return }
    Write-Host "Drives:"
    Get-PSDrive -PSProvider FileSystem | ForEach-Object { Write-Host ("  {0}:  {1}" -f $_.Name, $_.Description) }
    $l = (Read-Host "Letter of the stick, or s to skip").Trim().TrimEnd(":")
    if (-not $l -or $l -eq "s") { Record $id "SKIP" "skipped (no stick)" $script:CurLog; return }
    $f = "${l}:\radtest-2.0.1-trash-test.txt"
    try { [System.IO.File]::WriteAllText($f, "radtest`n") } catch { Record $id "FAIL" "cannot write $f" $script:CurLog; return }
    RunLimit 120 $Base (Join-Path $Bin "qa2sys.exe") @("trash", $f)
    if (Has '^trashed:') {
        $recs = @(Bin-Records $f)
        if ($recs.Count -gt 0) { foreach ($r in $recs) { Bin-Remove $r }; $notes += "trashed: found in that drive's Recycle Bin and removed" }
        else { $res = "FAIL"; $notes += "trashed: but in no Recycle Bin (deleted for good?)" }
    } elseif (Has '^NO TRASH') {
        if (Test-Path -LiteralPath $f) { $notes += "NO TRASH and the file stayed in place" } else { $res = "FAIL"; $notes += "NO TRASH but the file is gone" }
    } else { $res = "FAIL"; $notes += ($script:LastLines | Select-Object -First 1) }
    Remove-Item -LiteralPath $f -Force -ErrorAction SilentlyContinue
    $r2 = Fold-Answer $res $notes (Ask-Result)
    Record $id $r2[0] $r2[1] $script:CurLog
}

function Item-W4 {
    $id = "W4"; $res = "PASS"; $notes = @()
    Manual-Head $id
    if (-not (Need-Bin "qa2sys")) { Record $id "FAIL" "could not build the helper" $script:CurLog; return }
    $steps = @(
        @("First window: click Downloads (or any folder), then OK.", 'folder: "(.+)" err: <nil>', "pick"),
        @("Second window: click Cancel.", 'folder: "" err: .*cancel', "cancel"),
        @("Third window: click any folder, then OK.", 'folder: "(.+)" err: <nil>', "pick again")
    )
    foreach ($s in $steps) {
        Say $s[0]
        RunLimit 300 $Base (Join-Path $Bin "qa2sys.exe") @("folder")
        if ($script:TimedOut) { $res = "FAIL"; $notes += "$($s[2]): no answer within 5 minutes" }
        elseif (Has $s[1]) { $notes += "$($s[2]): ok" }
        else { $res = "FAIL"; $notes += "$($s[2]): $(($script:LastLines | Select-Object -First 1))" }
    }
    $r2 = Fold-Answer $res $notes (Ask-Result)
    Record $id $r2[0] $r2[1] $script:CurLog
}

function Item-W7 {
    $id = "W7"; $res = "PASS"; $notes = @()
    Manual-Head $id
    Ensure-App "qa2ui"
    if ($script:AppProc -eq $null) { Record $id "FAIL" "the qa2 window did not start" $script:AppLog; return }
    App-Mark
    $a = Ask-Result
    $out = App-Lines
    if (-not ($out -match 'status: ran View: Zoom In')) { $res = "FAIL"; $notes += "the window never ran View: Zoom In" }
    if (-not ($out -match 'status: ran File: Save')) { $res = "FAIL"; $notes += "the window never ran File: Save" }
    if ($out -match 'BUG') { $res = "FAIL"; $notes += "a disabled command ran" }
    $r2 = Fold-Answer $res $notes $a
    Record $id $r2[0] $r2[1] $script:AppLog
}
function Item-W7B {
    $id = "W7B"; $res = "PASS"; $notes = @()
    Manual-Head $id
    Ensure-App "qa2ui"
    if ($script:AppProc -eq $null) { Record $id "FAIL" "the qa2 window did not start" $script:AppLog; return }
    App-Mark
    $a = Ask-Result
    $out = App-Lines
    if (-not ($out -match 'moved three\.txt')) { $res = "FAIL"; $notes += "no reorder of three.txt seen" }
    if ($out -match 'moved two\.txt') { $res = "FAIL"; $notes += "two.txt moved although Escape was pressed" }
    if (-not ($out -match 'moved four\.txt')) { $res = "FAIL"; $notes += "no keyboard move of four.txt seen" }
    $r2 = Fold-Answer $res $notes $a
    Record $id $r2[0] $r2[1] $script:AppLog
}
function Item-W7C {
    $id = "W7C"; $res = "PASS"; $notes = @()
    Manual-Head $id
    Stop-App
    [void](Read-Host "Press Enter to open the window, and watch the number boxes as it appears")
    Launch-App "qa2ui"
    if ($script:AppProc -eq $null) { Record $id "FAIL" "the qa2 window did not start" $script:AppLog; return }
    App-Mark
    $a = Ask-Result
    $out = App-Lines
    if (-not ($out -match 'spin de-DE changed to 3\.14')) { $res = "FAIL"; $notes += "de-DE did not read 3.14" }
    if (-not ($out -match 'spin de-DE changed to 1234\.50')) { $res = "FAIL"; $notes += "de-DE did not read 1234.50" }
    if (-not ($out -match 'spin de-DE changed to 1235\.50')) { $res = "FAIL"; $notes += "Up arrow did not give 1235.50" }
    if ($out -match 'changed to 314\.00') { $res = "FAIL"; $notes += "3.14 was read as 314" }
    Stop-App
    $r2 = Fold-Answer $res $notes $a
    Record $id $r2[0] $r2[1] $script:AppLog
}

function Manual-Simple([string]$id, [string]$key) {
    Manual-Head $id
    Ensure-App $key
    $r2 = Fold-Answer "PASS" @() (Ask-Result)
    Record $id $r2[0] $r2[1] $script:AppLog
}
function Item-WC1 {
    $id = "WC1"
    Manual-Head $id
    $np = Start-Process -FilePath "notepad.exe" -PassThru
    Ensure-App "widgets"
    $r2 = Fold-Answer "PASS" @() (Ask-Result)
    if ($np -and -not $np.HasExited) { Stop-Process -Id $np.Id -Force -ErrorAction SilentlyContinue }
    Record $id $r2[0] $r2[1] $script:AppLog
}

# ---------- Notes items (WD2, WN1) ----------
# Two small valid PNG pictures (16x16, green and red), so that no picture
# file has to ship with the kit.
$PngOk = "iVBORw0KGgoAAAANSUhEUgAAABAAAAAQCAIAAACQkWg2AAAAFUlEQVR42mNgWMBAGhrVMKph+GoAABFroAG/N8BwAAAAAElFTkSuQmCC"
$PngX  = "iVBORw0KGgoAAAANSUhEUgAAABAAAAAQCAIAAACQkWg2AAAAFklEQVR42mM4wcBAEmIY1TCqYfhqAAAdDcgBASPbeAAAAABJRU5ErkJggg=="

# Reset-Notes: removes the test notes folder, Notes' redirected settings and
# the picture one folder above the notes folder (WD2).
function Reset-Notes {
    foreach ($p in @($NotesDir, $NotesHome, (Join-Path $Base "x.png"))) {
        Remove-Item -Recurse -Force -LiteralPath $p -ErrorAction SilentlyContinue
    }
}
# Write-Utf8 PATH TEXT: UTF-8 without a byte order mark, LF line ends.
function Write-Utf8([string]$path, [string]$text) {
    [System.IO.File]::WriteAllText($path, $text, (New-Object System.Text.UTF8Encoding($false)))
}
# Notes-Logs: copies what Notes printed into the item's log.
function Notes-Logs {
    foreach ($f in @($script:AppLog, (Join-Path $LogDir "app-notes.err.log"))) {
        if ($f -and (Test-Path -LiteralPath $f)) {
            Log "---- $(Split-Path $f -Leaf) ----"
            Get-Content -LiteralPath $f -Encoding UTF8 -ErrorAction SilentlyContinue | ForEach-Object { Log "$_" }
        }
    }
}
function Md-Names { return @(Get-ChildItem -LiteralPath $NotesDir -Filter "*.md" -Force -ErrorAction SilentlyContinue | ForEach-Object { $_.Name } | Sort-Object) }
# Sync TEXT: a short prompt to keep the script in step with you; waits for Enter.
function Sync([string]$text) {
    Write-Host $text -ForegroundColor Cyan
    [void](Read-Host)
}

function Item-WD2 {
    $id = "WD2"; $res = "PASS"; $notes = @()
    Manual-Head $id
    Stop-App
    Reset-Notes
    New-Item -ItemType Directory -Force -Path $NotesDir | Out-Null
    Write-Utf8 (Join-Path $NotesDir "radtest image.md") ("![ok](ok.png)`n`n" + '![x](..\x.png)' + "`n")
    Write-Utf8 (Join-Path $NotesDir "radtest one.md") "# radtest one`n`nAn ordinary note.`n"
    Write-Utf8 (Join-Path $NotesDir "radtest two.md") "# radtest two`n`nAnother ordinary note.`n"
    [System.IO.File]::WriteAllBytes((Join-Path $NotesDir "ok.png"), [Convert]::FromBase64String($PngOk))
    [System.IO.File]::WriteAllBytes((Join-Path $Base "x.png"), [Convert]::FromBase64String($PngX))
    $before = Md-Names
    Log ("notes before: " + ($before -join ", "))
    Launch-App "notes"
    if ($script:AppProc -eq $null) { Notes-Logs; Reset-Notes; Record $id "FAIL" "Notes did not start" $script:CurLog; return }
    $a = Ask-Result
    Stop-App
    $after = Md-Names
    Log ("notes after: " + ($after -join ", "))
    # Windows 11 reserves only the bare device name, so CON.md is a normal
    # file there: a rename to CON is fine as long as the file reads back.
    $con = @($after | Where-Object { [System.IO.Path]::GetFileNameWithoutExtension($_) -ieq "con" })
    if ($con.Count) {
        try { [void][System.IO.File]::ReadAllText((Join-Path (Join-Path $Base "notes") $con[0])); $notes += "renamed to $($con[0]), which reads back as a normal file" }
        catch { $res = "FAIL"; $notes += "a note file named $($con[0]) was made and cannot be read: $($_.Exception.Message)" }
    }
    if ($after.Count -lt $before.Count) { $res = "FAIL"; $notes += "a note disappeared: before $($before -join ', '); after $($after -join ', ')" }
    elseif ($res -eq "PASS") { $notes += "no note lost (notes: $($after -join ', '))" }
    if (-not (Test-Path -LiteralPath (Join-Path $Base "x.png"))) { $res = "FAIL"; $notes += "x.png above the notes folder is gone" }
    Notes-Logs
    Reset-Notes
    $r2 = Fold-Answer $res $notes $a
    Record $id $r2[0] $r2[1] $script:CurLog
}

# Add-Line PATH LINE: appends LINE to the note's file as another program would.
function Add-Line([string]$path, [string]$line) {
    $t = ""
    if (Test-Path -LiteralPath $path) { $t = [System.IO.File]::ReadAllText($path) }
    $add = $(if ($t -and -not $t.EndsWith("`n")) { "`n" } else { "" }) + $line + "`n"
    [System.IO.File]::AppendAllText($path, $add, (New-Object System.Text.UTF8Encoding($false)))
    Log "appended '$line' to $path"
}

function Item-WN1 {
    $id = "WN1"; $res = "PASS"; $notes = @()
    Manual-Head $id
    Stop-App
    Reset-Notes
    New-Item -ItemType Directory -Force -Path $NotesDir | Out-Null
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $NotesSettings) | Out-Null
    $note = Join-Path $NotesDir "radtest conflict.md"
    Write-Utf8 $note "# radtest conflict`n`nA note for the conflict test.`n"
    # Notes waits 10 minutes before it saves, so the typing stays unsaved.
    $dirToml = $NotesDir.Replace('\', '\\').Replace('"', '\"')
    Write-Utf8 $NotesSettings ("notes_dir = `"" + $dirToml + "`"`nautosave_ms = 600000`n")
    Log ("settings.toml (" + $NotesSettings + "):")
    Get-Content -LiteralPath $NotesSettings | ForEach-Object { Log "  $_" }
    Launch-App "notes"
    if ($script:AppProc -eq $null) { Notes-Logs; Reset-Notes; Record $id "FAIL" "Notes did not start" $script:CurLog; return }
    try {
        Sync "Press Enter when you reach step 2 (after you typed: mine)"
        Add-Line $note "theirs"
        Say "Added the line theirs to the note's file. Go on with step 2."
        Sync "Press Enter when you reach step 4 (after you typed: mine again)"
        Add-Line $note "theirs 2"
        Say "Added the line theirs 2. When the message comes back, click Keep mine, then answer below."
    } catch { $res = "FAIL"; $notes += "could not add a line to the note's file: $($_.Exception.Message)" }
    $a = Ask-Result
    Start-Sleep -Seconds 2
    $txt = ""
    try { $txt = [System.IO.File]::ReadAllText($note) } catch { $res = "FAIL"; $notes += "cannot read the note's file: $($_.Exception.Message)" }
    Log "note file after Keep mine:"
    foreach ($l in ($txt -split "`r?`n")) { Log "  $l" }
    if (-not $txt.Contains("mine again")) { $res = "FAIL"; $notes += "the file lacks 'mine again' after Keep mine" }
    if ($txt.Contains("theirs 2")) { $res = "FAIL"; $notes += "the file still has 'theirs 2' after Keep mine" }
    if ($res -eq "PASS") { $notes += "the file holds 'mine again' and not 'theirs 2'" }
    Stop-App
    Notes-Logs
    Reset-Notes
    $r2 = Fold-Answer $res $notes $a
    Record $id $r2[0] $r2[1] $script:CurLog
}

function Item-WR1 {
    $id = "WR1"; $res = "PASS"; $notes = @()
    Manual-Head $id
    Ensure-App "qa2ui"
    if ($script:AppProc -eq $null) { Record $id "FAIL" "the qa2 window did not start" $script:AppLog; return }
    App-Mark
    $a = Ask-Result
    $out = App-Lines
    if (-not ($out -match 'status: context: list beta')) { $res = "FAIL"; $notes += "no 'status: context: list beta' line (Row action on the list)" }
    if (-not ($out -match 'status: context: table 2')) { $res = "FAIL"; $notes += "no 'status: context: table 2' line (Row action on the table)" }
    if ($res -eq "PASS") { $notes += "both context status lines seen" }
    $r2 = Fold-Answer $res $notes $a
    Record $id $r2[0] $r2[1] $script:AppLog
}

function Ask-Gut {
    $res = ""
    while ($true) {
        $a = (Read-Host "Gut check: [y] looks good / [n] something's off / [s]kip").Trim().ToLower()
        if ($a -in @("y","yes","p")) { $res = "PASS"; break }
        if ($a -in @("n","no","f")) { $res = "FAIL"; break }
        if ($a -in @("s","skip")) { $res = "SKIP"; break }
    }
    if ($res -eq "FAIL") { $note = Read-Host "What is off? (a few words are enough)" }
    else { $note = Read-Host "Anything to add? (Enter for nothing)" }
    return @($res, $note)
}
function Item-WG1 {
    $id = "WG1"
    Manual-Head $id
    Ensure-App "widgets"
    if ($script:AppProc -eq $null) { Record $id "FAIL" "the widgets demo did not start" $script:AppLog; return }
    try { Start-Process "ms-settings:display" } catch { Say "Could not open Settings by itself: open Settings, System, Display." }
    $r2 = Fold-Answer "PASS" @() (Ask-Gut)
    Record $id $r2[0] $r2[1] $script:AppLog
}

function Run-Manual {
    $n = @($ManualIds | Where-Object { Wanted $_ }).Count
    if ($n -eq 0) { return }
    Write-Host ""; Write-Host "######## PART 2: $n ITEMS THAT NEED YOU ########"
    Say "For each item: read the cyan text, do the numbered steps, then answer y (it matched), n (it did not) or s (skip). These items need a few clicks or keys because Windows does not let a script do them. The gut check (WG1) asks instead: y (looks good), n (something's off) or s (skip)."
    $script:DisplayScale = Read-Host "Display scale of this machine (e.g. 100%, 150%; optional)"
    foreach ($id in $ManualIds) {
        if (-not (Wanted $id)) { continue }
        switch -Regex ($id) {
            '^(W3|W4|W7|W7B|W7C|WC1|WD2|WN1|WR1|WG1)$' { Run-Item $id }
            '^(W8|WC2|WC3)$' {
                try { Manual-Simple $id "widgets" } catch { Record $id "FAIL" "runner error: $($_.Exception.Message)" $script:CurLog }
            }
        }
    }
    Stop-App
}

# ---------- report ----------
function Write-Report {
    # Read once: the report is saved after every step.
    if ($script:OsInfo -eq $null) {
        $script:OsInfo = ""
        if (Get-Command Get-CimInstance -ErrorAction SilentlyContinue) {
            try { $script:OsInfo = Get-CimInstance Win32_OperatingSystem -ErrorAction SilentlyContinue } catch { }
        }
    }
    $os = $script:OsInfo
    $arch = "$WinArch (OS); PowerShell process $env:PROCESSOR_ARCHITECTURE; Go host $($script:GoHostArch)"
    $mode = $(if ($script:AutoOnlyEff) { 'auto-only' } elseif ($ManualOnly) { 'manual-only' } else { 'full' })
    if ($WithOptional) { $mode += ", with optional items" }
    $out = New-Object System.Collections.ArrayList
    [void]$out.Add("# v2.0.1 smoke test report (windows $WinArch)")
    [void]$out.Add("")
    [void]$out.Add("- Run started: $StartTs (finished $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss'))")
    [void]$out.Add("- Mode: $mode$(if ($Only) { ', only ' + $Only })")
    if (-not $script:Finished) {
        [void]$out.Add("- **Run not finished.** Running when this report was saved: $(if ($script:Running) { $script:Running } else { 'between items' }). If the run ended here, it stopped at that step; send this file and logs\ anyway.")
    }
    [void]$out.Add("- Go: $($script:GoVersion) (GOTOOLCHAIN=$($env:GOTOOLCHAIN))")
    [void]$out.Add("- radlib-go commit: $($script:LibRev) (this script's own checkout: $RadlibCommit)")
    [void]$out.Add("- radui-go commit: $($script:UiRev) ($RaduiCommit when the run started)")
    [void]$out.Add("- radui-go go.mod: $($script:UiRequire)")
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
    [void]$out.Add("Automatic items: $($AutoIds -join ' ') $LastId. Hands items: $($ManualIds -join ' ') (gut checks: $($GutIds -join ' ')). Optional: $($OptionalIds -join ' ').")
    if ($script:AutoOnlyEff) { [void]$out.Add("Hands items were NOT run (auto-only).") }
    if ($ManualOnly) { [void]$out.Add("Automatic items were NOT run (-ManualOnly).") }
    foreach ($r in $script:Results) {
        if ($r.Result -eq "FAIL") {
            [void]$out.Add("")
            [void]$out.Add("## FAIL: $($r.Id) $($r.Title)")
            [void]$out.Add("")
            [void]$out.Add("Notes: $($r.Note)")
            [void]$out.Add("")
            [void]$out.Add("Last 40 lines of $(if ($r.Log) { $r.Log.Replace($Base + '\', '') }):")
            [void]$out.Add('```')
            if ($r.Log -and (Test-Path $r.Log)) { Get-Content -LiteralPath $r.Log -Tail 40 -Encoding UTF8 | ForEach-Object { [void]$out.Add("$_") } }
            [void]$out.Add('```')
        }
    }
    Set-Content -LiteralPath $Report -Value $out -Encoding UTF8
}

# Save-Report: Write-Report that never stops the run.
function Save-Report {
    try { Write-Report } catch { Write-Host "WARNING: could not write the report: $($_.Exception.Message)" }
}

try {
    if (-not $ManualOnly) {
        try { Run-Auto } catch { Write-Host "ERROR in the automatic part: $($_.Exception.Message)" -ForegroundColor Red }
    }
    if (-not $script:AutoOnlyEff) {
        try { Run-Manual } catch { Write-Host "ERROR in the hands part: $($_.Exception.Message)" -ForegroundColor Red }
    } else {
        foreach ($id in $ManualIds) {
            if (Wanted $id) { Record $id "NOT RUN" "needs your hands; auto-only" "" }
        }
    }
    foreach ($id in ($AutoIds + $ManualIds)) {
        if ((Selected $id) -and -not (Wanted $id)) { Record $id "NOT RUN" "optional; -WithOptional runs it" "" }
    }
    try { Stop-App } catch { }
    try { Remove-TestDirs } catch { }
    if (-not $ManualOnly -and (Selected $LastId)) { Run-Item $LastId }
} catch {
    Write-Host "ERROR: $($_.Exception.Message)" -ForegroundColor Red
} finally {
    # Each step on its own, so that one failing does not skip the report.
    try { Stop-App } catch { }
    try { Remove-TestDirs } catch { }
    try { Remove-Item -Recurse -Force -LiteralPath $Kit -ErrorAction SilentlyContinue } catch { }
    $script:Finished = $true
    $script:Running = ""
    Save-Report
    $np = @($script:Results | Where-Object { $_.Result -eq "PASS" }).Count
    $nf = @($script:Results | Where-Object { $_.Result -eq "FAIL" }).Count
    Write-Host ""
    Write-Host "=================================================="
    Write-Host "Done: $np pass, $nf fail, $($script:Results.Count - $np - $nf) other."
    Write-Host "Report: $Report"
    Write-Host "Please send this file back."
}
