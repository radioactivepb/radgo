<#
 run-smoke-0.3.ps1 - the v0.3 smoke kit for Windows 11 (arm64; Windows PowerShell 5.1 or newer).

 Run:  powershell -NoProfile -ExecutionPolicy Bypass -File .\run-smoke-0.3.ps1 [options]
   -Only IDS      only these items, by name: -Only emoji,dock
   -StartAt ID    go on from this item
   -AutoOnly      only the automatic items (no questions)
   -HandsOnly     only the items for you
   -Optional      only the optional items
   -DryRun        print every item, start nothing

 The items, their texts and their order are read from ..\v0.3-smoke-tests.md:
 "### name: Title (kind, time)" under "## Windows". Item "name" is run by the
 function Do-name below.

 Environment (for work on the runner itself, except the first):
   RADTEST_REF   branch, tag or commit to test instead of main
   RADTEST_SRC   clone from this local repo instead of git.radon.win
   RADTEST_DIR   work folder instead of $HOME\Downloads\radtest-0.3

 This file is ASCII only: PowerShell 5.1 reads it in the ANSI code page.
#>
param(
    [string[]]$Only = @(),
    [string]$StartAt = "",
    [switch]$AutoOnly,
    [switch]$HandsOnly,
    [switch]$Optional,
    [switch]$DryRun
)

# go test writes to stderr; that must not end an item.
$ErrorActionPreference = "Continue"

$KitName = "v0.3-smoke-tests.md"
$Section = "## Windows"
$Ref = if ($env:RADTEST_REF) { $env:RADTEST_REF } else { "main" }
$Url = if ($env:RADTEST_SRC) { $env:RADTEST_SRC } else { "https://git.radon.win/radon/radgo.git" }
$Base = if ($env:RADTEST_DIR) { $env:RADTEST_DIR } else { Join-Path $HOME "Downloads\radtest-0.3" }
$Repo = Join-Path $Base "radgo"
$Lib = Join-Path $Repo "radlib"
$UI = Join-Path $Repo "radui"
$Bin = Join-Path $Base "bin"
$Logs = Join-Path $Base "logs"
$Tmp = Join-Path $Base "tmp"
$Work = Join-Path $Base "files"
$RunningFile = Join-Path $Base "running"
$State = Join-Path $Base "login-state"                     # the login item is waiting for a sign-in
$Shots = Join-Path $HOME "Downloads\radtest-0.3\screenshot" # where qa2sys writes
$Mode = if ($AutoOnly) { "auto" } elseif ($HandsOnly) { "hands" } elseif ($Optional) { "optional" } else { "full" }
$OnlyIds = @(($Only -join ",").ToLower().Replace(" ", "").Split(",") | Where-Object { $_ })
$StartAt = $StartAt.ToLower().Trim()

if ($env:RADTEST_DIR -and (-not [System.IO.Path]::IsPathRooted($Base) -or $Base.TrimEnd('\', '/') -eq $HOME -or (Split-Path -Parent $Base) -in @("", $null))) {
    Write-Host "ERROR: RADTEST_DIR must be a folder of its own, with its full path."; exit 2
}

# ---------- the item list ----------
$Md = Join-Path (Split-Path -Parent $PSScriptRoot) $KitName
if (-not (Test-Path -LiteralPath $Md)) {
    Write-Host "ERROR: $KitName is not next to the runners folder. Run this script from its place in a radgo checkout."
    exit 1
}
$Items = New-Object System.Collections.ArrayList
$on = $false; $item = $null
foreach ($l in [System.IO.File]::ReadAllLines($Md, [System.Text.Encoding]::UTF8)) {
    if ($l.StartsWith("## ")) { $on = $l.StartsWith($Section); $item = $null; continue }
    if (-not $on) { continue }
    if ($l -match '^### ([a-z0-9]+): (.*)$') {
        $id = $Matches[1]; $title = $Matches[2]
        $class = "hands"
        if ($title -match '\(automatic, ') { $class = "auto" }
        if ($title -match '\(optional, ') { $class = "optional" }
        $item = [pscustomobject]@{ Id = $id; Class = $class; Title = $title; Body = (New-Object System.Collections.ArrayList) }
        [void]$Items.Add($item)
        continue
    }
    if ($l.StartsWith("**")) { $item = $null; continue }
    if ($item) { [void]$item.Body.Add($l) }
}
if ($Items.Count -eq 0) { Write-Host "ERROR: no items for Windows in $Md"; exit 1 }
foreach ($id in (@($OnlyIds) + @($StartAt | Where-Object { $_ }))) {
    if (@($Items | Where-Object { $_.Id -eq $id }).Count -eq 0) {
        Write-Host "No item '$id' on this machine. Items: $(($Items | ForEach-Object { $_.Id }) -join ' ')"
        exit 2
    }
}
$RunItems = @()
$started = -not $StartAt
foreach ($i in $Items) {
    if ($OnlyIds.Count) { if ($OnlyIds -contains $i.Id) { $RunItems += $i }; continue }
    if (-not $started) {
        if ($i.Id -ne $StartAt) { continue }
        $started = $true
        # Starting at an optional item means the optional part.
        if ($Mode -eq "full" -and $i.Class -eq "optional") { $Mode = "optional" }
    }
    if (($Mode -eq "full" -and $i.Class -ne "optional") -or $i.Class -eq $Mode) { $RunItems += $i }
}

# ---------- results ----------
$script:Results = New-Object System.Collections.ArrayList
$script:Res = "PASS"; $script:Notes = @()
$script:Cur = ""; $script:LogFile = ""
$script:Out = @(); $script:Rc = 0; $script:TimedOut = $false
$script:Apps = @(); $script:AppLog = ""; $script:App = $null
$script:Built = @{}
$script:Installed = $false; $script:AdminCopy = $false; $script:ToastUsed = $false
$script:AutostartOn = $false; $script:ShotsMade = $false; $script:HandsStarted = $false
$script:Finished = $false; $script:Ready = $false
$script:GoRev = "unknown"; $script:GoVersion = ""; $script:OsText = ""
$StartTime = Get-Date
$Report = Join-Path $Base "smoke-report-windows-$(Get-Date -Format 'yyyy-MM-dd').md"

function Note([string]$t) { $script:Notes += $t }
function Bad([string]$t) { $script:Res = "FAIL"; $script:Notes += $t }
function Skip([string]$t) { if ($script:Res -ne "FAIL") { $script:Res = "SKIP" }; $script:Notes += $t }
function Log([string]$t) { if ($script:LogFile) { Add-Content -LiteralPath $script:LogFile -Value $t -Encoding UTF8 } }
function Last-Line { return "$(@($script:Out | Where-Object { "$_".Trim() }) | Select-Object -Last 1)" }

function Save-Report {
    $o = New-Object System.Collections.ArrayList
    [void]$o.Add("# v0.3 smoke test report (windows)")
    [void]$o.Add("")
    $more = ""
    if ($OnlyIds.Count) { $more = ", only $($OnlyIds -join ',')" }
    if ($StartAt) { $more += ", from $StartAt" }
    [void]$o.Add("- Started $($StartTime.ToString('yyyy-MM-dd HH:mm')), saved $(Get-Date -Format 'yyyy-MM-dd HH:mm'); mode $Mode$more")
    if ($script:Cur) { [void]$o.Add("- **Not finished.** Running when this was saved: $($script:Cur)") }
    [void]$o.Add("- radgo $($script:GoRev) ($Ref)")
    [void]$o.Add("- $($script:GoVersion)")
    [void]$o.Add("- $($script:OsText); PowerShell $($PSVersionTable.PSVersion)")
    [void]$o.Add("")
    [void]$o.Add("| Item | Result | Notes |")
    [void]$o.Add("|---|---|---|")
    foreach ($r in $script:Results) {
        [void]$o.Add("| $($r.Id): $($r.Title) | $($r.Result) | $(($r.Note -replace '[\r\n]+', ' ') -replace '\|', '/') |")
    }
    foreach ($r in $script:Results) {
        if ($r.Result -ne "FAIL" -or -not (Test-Path -LiteralPath $r.Log)) { continue }
        [void]$o.Add(""); [void]$o.Add("## FAIL: $($r.Id)"); [void]$o.Add(""); [void]$o.Add("Last 40 log lines:"); [void]$o.Add('```')
        foreach ($l in @(Get-Content -LiteralPath $r.Log -Tail 40 -Encoding UTF8)) { [void]$o.Add($(if ($l.Length -gt 400) { $l.Substring(0, 400) } else { $l })) }
        [void]$o.Add('```')
    }
    try { Set-Content -LiteralPath $Report -Value $o -Encoding UTF8 } catch { Write-Host "WARNING: could not write the report: $($_.Exception.Message)" }
}

# ---------- running programs ----------
function Quote-Arg([string]$a) {
    if ($a -eq "" -or $a -match '[\s"]') { return '"' + ($a -replace '"', '\"') + '"' }
    return $a
}
function Arg-Line([string[]]$a) { return ((@($a) | ForEach-Object { Quote-Arg $_ }) -join ' ') }

# Run DIR EXE ARGS: a console program to its end; sets Out and Rc.
function Run([string]$dir, [string]$exe, [string[]]$a) {
    Log ('$ (cd ' + $dir + '; ' + $exe + ' ' + ($a -join ' ') + ')')
    $script:Out = @(); $script:Rc = -1
    Push-Location $dir
    try {
        $global:LASTEXITCODE = -1
        $script:Out = @(& $exe @a 2>&1 | ForEach-Object { "$_" })
        $script:Rc = $LASTEXITCODE
    } catch { $script:Out += "runner error: $($_.Exception.Message)" } finally { Pop-Location }
    foreach ($l in $script:Out) { Log $l }
    Log "[exit $($script:Rc)]"
}
# Limit SECS EXE ARGS: like Run, with no input, stopped after SECS seconds.
function Limit([int]$secs, [string]$exe, [string[]]$a) {
    Log ('$ ' + $exe + ' ' + ($a -join ' ') + "   [limit ${secs}s]")
    $o = Join-Path $Tmp "out.txt"; $e = Join-Path $Tmp "err.txt"; $n = Join-Path $Tmp "empty.txt"
    Set-Content -LiteralPath $n -Value $null
    $script:Out = @(); $script:Rc = -1; $script:TimedOut = $false
    $sp = @{ FilePath = $exe; WorkingDirectory = $Base; NoNewWindow = $true; PassThru = $true
        RedirectStandardInput = $n; RedirectStandardOutput = $o; RedirectStandardError = $e }
    if (@($a).Count) { $sp.ArgumentList = Arg-Line $a }
    try { $p = Start-Process @sp } catch { $script:Out = @("could not start ${exe}: $($_.Exception.Message)"); Log $script:Out[0]; return }
    $null = $p.Handle   # PowerShell 5.1 forgets ExitCode without this
    if (-not $p.WaitForExit($secs * 1000)) { $script:TimedOut = $true; Stop-Tree $p; [void]$p.WaitForExit(5000) }
    if ($p.HasExited) { $script:Rc = $p.ExitCode }
    foreach ($f in @($o, $e)) { if (Test-Path -LiteralPath $f) { $script:Out += @(Get-Content -LiteralPath $f -Encoding UTF8) } }
    foreach ($l in $script:Out) { Log $l }
    Log "[exit $($script:Rc)$(if ($script:TimedOut) { ', stopped: no answer in time' })]"
}
function Has([string]$re) { return (@($script:Out | Where-Object { $_ -match $re }).Count -gt 0) }
# Helper SECS ARGS: qa2sys, judged by its RESULT line; true for PASS.
function Helper([int]$secs, [string[]]$a) {
    Limit $secs (Join-Path $Bin "qa2sys.exe") $a
    $r = "$(@($script:Out | Where-Object { $_ -match '^RESULT ' }) | Select-Object -Last 1)"
    if ($script:TimedOut) { Bad "qa2sys $($a[0]): no answer in $secs s"; return $false }
    if ($r.StartsWith("RESULT PASS")) { return $true }
    if ($r.StartsWith("RESULT NOTRUN")) { Skip $r.Substring(7); return $false }
    if ($r) { Bad $r.Substring(7) } else { Bad "qa2sys $($a[0]): no RESULT line (exit $($script:Rc)): $(Last-Line)" }
    return $false
}
function Stop-Tree($p) { if ($p -and -not $p.HasExited) { & taskkill.exe /PID $p.Id /T /F 2>&1 | Out-Null } }

$Packages = @{
    clidemo = "./radlib/internal/clidemo"; mailsmoke = "./radlib/net/mailsubmit/internal/mailsmoke"
    davcheck = "./radlib/net/webdav/internal/davcheck"; qa2sys = "."; qasvc = "."
}
function Build([string]$name) {
    if ($script:Built[$name]) { return $true }
    $dir = $Repo; $pkg = "./radui/examples/$name"
    if ($Packages[$name]) { $pkg = $Packages[$name] }
    if ($pkg -eq ".") { $dir = Join-Path $Repo "testing\helpers\$name" }
    $exe = Join-Path $Bin "$name.exe"
    Push-Location $dir
    try { $o = @(& go build -o $exe $pkg 2>&1 | ForEach-Object { "$_" }); $ok = ($LASTEXITCODE -eq 0) } finally { Pop-Location }
    Add-Content -LiteralPath (Join-Path $Logs "build.log") -Value (@("build ${name}: ok $ok") + $o) -Encoding UTF8
    if (-not $ok) { Write-Host "building $name failed: $($o | Select-Object -Last 3)" -ForegroundColor Red; return $false }
    $script:Built[$name] = $true
    return $true
}
# Start-App NAME ARGS TAG: a program from the bin folder in the background; its
# temporary files (charts PDFs, drag files) stay in the work folder.
function Start-App([string]$name, [string[]]$a = @(), [string]$tag = "") {
    $script:App = $null
    if (-not (Build $name)) { Bad "building $name failed"; return $false }
    $script:AppLog = Join-Path $Logs "$($script:Cur)-$name$tag.out.log"
    $err = Join-Path $Logs "$($script:Cur)-$name$tag.err.log"
    $sp = @{ FilePath = (Join-Path $Bin "$name.exe"); WorkingDirectory = $Work; NoNewWindow = $true; PassThru = $true
        RedirectStandardOutput = $script:AppLog; RedirectStandardError = $err }
    if (@($a).Count) { $sp.ArgumentList = Arg-Line $a }
    $t1 = $env:TMP; $t2 = $env:TEMP
    try { $env:TMP = $Tmp; $env:TEMP = $Tmp; $p = Start-Process @sp } catch { Bad "could not start ${name}: $($_.Exception.Message)"; return $false } finally { $env:TMP = $t1; $env:TEMP = $t2 }
    $null = $p.Handle
    $script:Apps += $p; $script:App = $p
    Start-Sleep -Seconds 2
    if ($p.HasExited) {
        $l = @(@($script:AppLog, $err) | ForEach-Object { Get-Content -LiteralPath $_ -Encoding UTF8 -ErrorAction SilentlyContinue })
        foreach ($x in $l) { Log $x }
        Bad "$name ended right after its start: $($l | Select-Object -Last 1)"
        return $false
    }
    return $true
}
function App-Lines { return @(Get-Content -LiteralPath $script:AppLog -Encoding UTF8 -ErrorAction SilentlyContinue) }
function Stop-Apps { foreach ($p in $script:Apps) { try { Stop-Tree $p } catch { } }; $script:Apps = @(); $script:App = $null }
function Open-It([string]$what) { try { Start-Process $what } catch { Note "could not open $what" } }
# Console EXE ARGS: runs in this console, with its keyboard; returns the exit code.
function Console([string]$name, [string[]]$a) {
    $p = Start-Process -FilePath (Join-Path $Bin "$name.exe") -ArgumentList (Arg-Line $a) -WorkingDirectory $Work -NoNewWindow -PassThru
    $null = $p.Handle
    $p.WaitForExit()
    return $p.ExitCode
}

# ---------- questions ----------
function Question([string]$t) { Write-Host "$t " -ForegroundColor Cyan -NoNewline; return "$(Read-Host)".Trim() }
# Ask: one answer for the item.
function Ask {
    while ($true) {
        $a = Question "All good? y, or what was off (step numbers or a few words), or s to skip:"
        if ($a -match '^(y|yes)$') { return }
        if ($a -match '^(s|skip)$') { Skip "skipped"; return }
        if ($a -match '^\D?$') { continue }
        if ($a -match '^[0-9 ,]+$') { Bad "step ${a}: $(Question "What did you see at ${a}?")"; return }
        Bad $a; return
    }
}

# ---------- setup and cleanup ----------
function Remove-Quiet([string]$path) {
    if ($path -and (Test-Path -LiteralPath $path)) { Remove-Item -LiteralPath $path -Recurse -Force -ErrorAction SilentlyContinue }
}
$DockLayout = if ($env:APPDATA) { Join-Path $env:APPDATA "radgo-dock-example" } else { "" }
$CliHistory = if ($env:LOCALAPPDATA) { Join-Path $env:LOCALAPPDATA "clidemo_history" } else { "" }
$InstallDir = if ($env:LOCALAPPDATA) { Join-Path $env:LOCALAPPDATA "Programs\qa2sys" } else { "" }
$AdminDir = if ($env:ProgramFiles) { Join-Path $env:ProgramFiles "qa2sys" } else { "" }
$OpenDir = if ($env:SystemDrive) { "$env:SystemDrive\radtest-qa2sys" } else { "" }   # every user may change what is in it

# Admin COMMANDS: runs them in an elevated PowerShell (one UAC prompt). The
# text is passed on the command line, never as a file a program could change.
function Admin([string]$commands) {
    $enc = [Convert]::ToBase64String([System.Text.Encoding]::Unicode.GetBytes($commands))
    try {
        $p = Start-Process powershell.exe -Verb RunAs -Wait -PassThru -WindowStyle Hidden -ArgumentList "-NoProfile -EncodedCommand $enc"
        return ($p.ExitCode -eq 0)
    } catch { return $false }
}
# Copy-Helper: the helper in Program Files and in a folder directly under C:\.
# The Administrators group gets the first one, as an installer does it: a copy
# that belongs to your own account is refused.
function Copy-Helper {
    $src = (Join-Path $Bin "qa2sys.exe").Replace("'", "''")
    $exe = Join-Path $AdminDir "qa2sys.exe"
    foreach ($d in @($AdminDir, $OpenDir)) { if (Test-Path -LiteralPath $d) { Skip "$d is there already"; return $false } }
    $script:AdminCopy = $true
    $ok = Admin ("foreach (`$d in @('$AdminDir', '$OpenDir')) { New-Item -ItemType Directory -Path `$d | Out-Null; Copy-Item -LiteralPath '$src' -Destination `$d }; " +
        "icacls '$AdminDir' /setowner '*S-1-5-32-544' /T; exit `$LASTEXITCODE")
    if ($ok -and (Test-Path -LiteralPath $exe) -and (Test-Path -LiteralPath (Join-Path $OpenDir "qa2sys.exe"))) { return $true }
    Skip "the helper could not be set up in $AdminDir and $OpenDir (prompt answered No, or copying or icacls failed)"
    if (-not (Test-Path -LiteralPath $AdminDir) -and -not (Test-Path -LiteralPath $OpenDir)) { $script:AdminCopy = $false; return $false }
    [void](Question "The helper was not set up. Press Enter, then Yes to a prompt that removes what was copied:")
    Remove-AdminCopy
    if ($script:AdminCopy) { Bad "$AdminDir or $OpenDir is still there: delete it" }
    return $false
}
function Remove-AdminCopy {
    if (-not $script:AdminCopy) { return }
    # Only the names this runner made; a folder with anything else in it stays.
    [void](Admin "foreach (`$d in @('$AdminDir', '$OpenDir')) { Remove-Item -LiteralPath (Join-Path `$d 'qa2sys.exe') -Force; try { [IO.Directory]::Delete(`$d) } catch { } }; exit 0")
    if (-not (Test-Path -LiteralPath $AdminDir) -and -not (Test-Path -LiteralPath $OpenDir)) { $script:AdminCopy = $false }
}
function Cleanup {
    Stop-Apps
    $q = Join-Path $Bin "qa2sys.exe"
    if ($script:Installed) { Limit 60 $q @("uninstall") }
    if ($script:AutostartOn) { Limit 60 $q @("autostart", "off") }
    if ($script:ToastUsed) { Limit 60 $q @("notify", "-unregister") }
    Remove-AdminCopy
    if ($script:HandsStarted) { Remove-Quiet $DockLayout; Remove-Quiet $CliHistory }
    if ($script:ShotsMade) { Remove-Quiet $Shots }
    Remove-Quiet $Work
    Remove-Quiet $Tmp
}
function Setup {
    $me = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
    if ($me.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        Write-Host "Run this in a normal terminal, not as administrator: several items check what a normal user gets."; exit 2
    }
    foreach ($c in @("go", "git")) {
        if (-not (Get-Command $c -ErrorAction SilentlyContinue)) { Write-Host "ERROR: $c is not installed (winget install GoLang.Go Git.Git, then a new terminal)."; exit 1 }
    }
    # Two runs at once would delete each other's files.
    $other = "$(Get-Content -LiteralPath $RunningFile -ErrorAction SilentlyContinue)"
    if ($other -match '^[0-9]+$' -and (Get-Process -Id $other -ErrorAction SilentlyContinue | Where-Object { $_.ProcessName -match '^(powershell|pwsh)' })) {
        Write-Host "The runner is already running (process $other)."; exit 2
    }
    foreach ($d in @($Logs, $Bin, $Tmp, $Work)) { New-Item -ItemType Directory -Force -Path $d | Out-Null }
    Set-Content -LiteralPath $RunningFile -Value $PID
    Get-ChildItem -LiteralPath $Logs -Filter "*.log" | Remove-Item -Force -ErrorAction SilentlyContinue
    $env:GOPRIVATE = "git.radon.win"; $env:CGO_ENABLED = "0"; $env:GOFLAGS = "-modcacherw"; $env:GOTOOLCHAIN = "auto"
    $env:GOPATH = Join-Path $Base "go"; $env:GOMODCACHE = Join-Path $Base "go\pkg\mod"
    $env:GOCACHE = Join-Path $Base "go\cache"; $env:GOTMPDIR = $Tmp
    foreach ($v in @("GOARCH", "GOOS", "GODEBUG")) { if (Test-Path "Env:$v") { Remove-Item "Env:$v" } }
    try { $os = Get-CimInstance Win32_OperatingSystem; $script:OsText = "$($os.Caption) build $($os.BuildNumber), $($os.OSArchitecture)" } catch { $script:OsText = "Windows" }

    if (Test-Path -LiteralPath (Join-Path $Repo ".git")) { & git -C $Repo fetch -q --tags origin } else { & git clone -q $Url $Repo }
    if ($LASTEXITCODE -ne 0) { Write-Host "ERROR: git could not get radgo"; exit 1 }
    $want = "$(& git -C $Repo rev-parse -q --verify "origin/$Ref^{commit}" 2>$null)"
    if (-not $want) { $want = "$(& git -C $Repo rev-parse -q --verify "$Ref^{commit}" 2>$null)" }
    if (-not $want) { Write-Host "ERROR: no branch, tag or commit $Ref"; exit 1 }
    & git -C $Repo checkout -q --detach $want
    if ($LASTEXITCODE -ne 0) { Write-Host "ERROR: cannot check out $Ref (local changes in $Repo?)"; exit 1 }
    $script:GoRev = $want
    Push-Location $Repo; try { $script:GoVersion = "$(& go version)" } finally { Pop-Location }
    Write-Host "Testing radgo $want ($Ref) with $($script:GoVersion)"
    Write-Host "Work folder: $Base"
}
function Prebuild {
    $need = @{
        gallery = "widgets"; emoji = "widgets"; dialogs = "widgets"; popups = "widgets"; dragdrop = "widgets"; monitor2 = "widgets"; nvda = "widgets"
        charts = "charts"; composer = "composer"; dock = "dock"; terminal = "terminal"; cli = "clidemo"; shells = "clidemo"
        nowplaying = "qa2sys"; screenshot = "qa2sys"; tray = "qa2sys"; install = "qa2sys"; elevate = "qa2sys"; elevatestd = "qa2sys"; watchers = "qa2sys"
        sysfiles = "qa2sys,qasvc"; explorer = "qa2sys"; login = "qa2sys"; screenreader = "widgets,charts"; ime = "composer,terminal"
        lsp = "lspedit"; mail = "mailsmoke"; dav = "davcheck"
    }
    Write-Host "Building the programs (5 to 10 minutes the first time) ..."
    foreach ($i in $RunItems) { if ($need[$i.Id]) { foreach ($b in $need[$i.Id].Split(",")) { [void](Build $b) } } }
    $ids = @($RunItems | ForEach-Object { $_.Id })
    if ($ids -contains "pictures") { Make-Pictures }
    if ($ids -contains "msoffice") { Make-Office }
}

# ---------- items for you ----------
function Do-gallery { if (Start-App "widgets") { Ask } }
function Do-emoji { if (Start-App "widgets") { Ask } }
function Do-dialogs { if (Start-App "widgets") { Ask } }
function Do-popups { if (Start-App "widgets") { Ask } }
function Do-dragdrop {
    $d = Join-Path $Work "drag"
    New-Item -ItemType Directory -Force -Path $d | Out-Null
    Set-Content -LiteralPath (Join-Path $d "drop-me.txt") -Value "drop me"
    if (-not (Start-App "widgets")) { return }
    if (-not (Start-App "widgets" @() "2")) { return }
    Open-It $d
    Ask
    if ($script:Res -eq "SKIP") { return }
    if (Test-Path -LiteralPath (Join-Path $d "radui-drag.txt")) { Note "radui-drag.txt arrived" } else { Bad "radui-drag.txt is not in the folder" }
}
function Do-charts {
    if (-not (Start-App "charts")) { return }
    Ask
    if ($script:Res -eq "SKIP") { return }
    $t = "$(Get-Clipboard -Raw)"; Log $t
    if ($t -match "Builds\tFailures" -and $t -match "(?m)^Mon\t12\t2") { Note "copied data is right" } else { Bad "the clipboard does not hold the bar chart's data" }
}
function Do-composer {
    $page = Join-Path $Work "paste.html"
    Set-Content -LiteralPath $page -Encoding UTF8 -Value @'
<!doctype html><meta charset="utf-8"><title>Copy this page</title>
<p>Some <b>bold</b> text, <a href="https://example.com/">a link</a> and <span style="color:red;font-family:cursive">red words in an odd font</span>.</p>
<ul><li>first</li><li>second</li></ul>
<script>document.title="Copy this page"</script>
'@
    Open-It $page
    if (-not (Start-App "composer")) { return }
    Ask
    if ($script:Res -eq "SKIP") { return }
    $h = ""
    try { Add-Type -AssemblyName System.Windows.Forms; $h = [System.Windows.Forms.Clipboard]::GetText([System.Windows.Forms.TextDataFormat]::Html) } catch { Log "clipboard: $($_.Exception.Message)" }
    Log $h
    if ($h -match '<(b|strong)[ >]|font-weight' -and $h -match 'example\.com') { Note "copied HTML has the bold text and the link" }
    else { Bad "after copying all, the clipboard's HTML has no bold text or no link (or something else was copied since)" }
}
function Do-dock {
    Remove-Quiet $DockLayout
    if (-not (Start-App "dock")) { return }
    $first = $script:App
    Write-Host "(Close the window at the last step before you type here.)"
    # Wait for the window to close, or for a key: the key becomes the answer.
    while (-not $first.HasExited -and -not [Console]::KeyAvailable) { Start-Sleep -Milliseconds 300 }
    if ($first.HasExited) { [void](Start-App "dock" @() "2") }
    Ask
    if ($script:Res -ne "SKIP" -and -not (Test-Path -LiteralPath (Join-Path $DockLayout "layout.toml"))) { Bad "no saved layout file (was the window closed?)" }
}
function Do-terminal { if (Start-App "terminal") { Ask } }
function Do-cli {
    if (-not (Build "clidemo")) { Bad "building clidemo failed"; return }
    # hello with e-acute, Japanese, thumbs up with a skin tone, US flag
    $u = { param($c) [char]::ConvertFromUtf32($c) }
    $t = "h" + (& $u 0xE9) + "llo " + (& $u 0x65E5) + (& $u 0x672C) + " " + (& $u 0x1F44D) + (& $u 0x1F3FD) + " " + (& $u 0x1F1FA) + (& $u 0x1F1F8)
    try { Set-Clipboard -Value $t } catch { Note "could not fill the clipboard" }
    $c = Console "clidemo" @("repl"); if ($c -ne 0) { Note "clidemo repl: exit $c" }
    $c = Console "clidemo" @("fetch", "--fake", "3"); if ($c -ne 0) { Bad "clidemo fetch: exit $c" }
    Ask
}
function Do-nowplaying {
    if (-not (Start-App "qa2sys" @("nowplaying", "-window", "-wait", "75s"))) { return }
    $p = $script:App
    Ask
    if ($script:Res -eq "SKIP") { return }
    if (-not $p.HasExited) { Write-Host "Waiting for the player to stop by itself ..."; [void]$p.WaitForExit(90000) }
    $l = App-Lines; foreach ($x in $l) { Log $x }
    foreach ($w in @("pause", "play", "next", "previous")) { if (-not ($l -match "^[0-9:.]+ $w")) { Bad "no '$w' command arrived" } }
    if (-not ($l -match '^closed: <nil>')) { Bad "the player did not close cleanly" }
    if ((Question "Is its entry gone from the media controls? y or n:") -match '^n') { Bad "the entry stayed after the player ended" }
}
function Shot([string[]]$a) { # opens the picture
    $script:ShotsMade = $true
    if (-not (Helper 60 (@("screenshot") + $a))) { return }
    foreach ($l in $script:Out) {
        if ($l -match '^image ') { Write-Host $l; Note $l }
        if ($l -match '^RESULT PASS .*?: wrote (.*)$') { Open-It $Matches[1] }
    }
}
function Do-screenshot {
    if (-not (Build "qa2sys")) { Bad "building qa2sys failed"; return }
    if (Helper 30 @("screenshot", "monitors")) { foreach ($l in @($script:Out | Where-Object { $_ -match '^monitor ' })) { Write-Host $l; Note $l } }
    Shot @("screen"); Start-Sleep -Seconds 2
    Shot @("window")
    Ask
}
function Make-Pictures {
    $d = Join-Path $Work "pictures"
    New-Item -ItemType Directory -Force -Path $d | Out-Null
    $env:RADLIB_SVG_SMOKE = $d
    try { Run $Repo "go" @("test", "./radlib/image/svg", "-run", "TestSmoke|TestSystemFonts", "-count=1", "-v") } finally { Remove-Item Env:RADLIB_SVG_SMOKE }
    Set-Content -LiteralPath (Join-Path $Logs "make-pictures.txt") -Value (@($script:Out) + "exit $($script:Rc)") -Encoding UTF8
    Copy-Item -Path (Join-Path $Lib "image\svg\testdata\smoke\*.svg") -Destination $d
    $h = @('<!doctype html><meta charset="utf-8"><title>radgo pictures</title><style>body{font:16px sans-serif;margin:16px}img{border:1px solid #ccc;margin:4px;vertical-align:top}</style>', '<h1>Left: radgo. Right: this browser.</h1>')
    foreach ($n in $PictureNames) { $h += "<h2>$n</h2><img src=`"$n.png`" width=`"46%`" alt=`"no picture`"><img src=`"$n.svg`" width=`"46%`" alt=`"`">" }
    Set-Content -LiteralPath (Join-Path $d "index.html") -Value $h -Encoding UTF8
}
$PictureNames = @("labels", "scripts", "shadow", "lighting", "turbulence")
function Do-pictures {
    $d = Join-Path $Work "pictures"
    if (-not (Test-Path -LiteralPath (Join-Path $d "index.html"))) { Make-Pictures }
    $l = @(Get-Content -LiteralPath (Join-Path $Logs "make-pictures.txt") -Encoding UTF8); foreach ($x in $l) { Log $x }
    if ($l[-1] -ne "exit 0") { Bad "the SVG test failed" }
    foreach ($n in $PictureNames) { if (-not (Test-Path -LiteralPath (Join-Path $d "$n.png"))) { Bad "no $n.png" } }
    foreach ($x in $l) { if ($x -match 'SystemFonts: .*') { Note $Matches[0]; break } }
    Open-It (Join-Path $d "index.html")
    Ask
}
function Wait-Tray { # until Quit in the tray menu
    $p = $script:App
    Write-Host "Waiting until you choose Quit in the tray menu ..."
    [void]$p.WaitForExit(310000)
    $l = App-Lines; foreach ($x in $l) { Log $x }
    if (-not ($l -match 'Quit chosen')) { Bad "Quit was not chosen in the tray menu" }
    return $l
}
function Do-tray {
    if (-not (Start-App "qa2sys" @("tray"))) { return }
    $l = Wait-Tray
    if (-not ($l -match '^activate')) { Bad "no left click arrived" }
    if (-not ($l -match '^checked: true')) { Bad "no 'Check me' click arrived" }
    Write-Host "Now the toast: click Open on it."
    $script:ToastUsed = $true
    if (Helper 110 @("notify", "-backend", "winrt", "-image")) {
        if (Has 'Action:open') { Note "Open arrived" } else { Bad "no click on Open arrived: $(Last-Line)" }
    }
    Limit 60 (Join-Path $Bin "qa2sys.exe") @("notify", "-unregister")
    if (Has '^RESULT PASS') { $script:ToastUsed = $false }
    Ask
}
function Install-Leftovers {
    $l = @()
    foreach ($p in @($InstallDir,
            (Join-Path $env:APPDATA "Microsoft\Windows\Start Menu\Programs\qa2sys.lnk"),
            (Join-Path ([Environment]::GetFolderPath("Desktop")) "qa2sys.lnk"),
            "HKCU:\Software\Classes\.qa2")) { if (Test-Path -LiteralPath $p) { $l += $p } }
    $l += @(Get-ChildItem "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall" -ErrorAction SilentlyContinue | Where-Object { $_.PSChildName -match 'qa2sys' } | ForEach-Object { $_.Name })
    return $l
}
function Do-install {
    if (-not (Build "qa2sys")) { Bad "building qa2sys failed"; return }
    $old = @(Install-Leftovers)
    if ($old.Count) { Skip "there already: $($old -join ', ')"; return }
    $d = Join-Path $Work "qa2"
    New-Item -ItemType Directory -Force -Path $d | Out-Null
    Set-Content -LiteralPath (Join-Path $d "test.qa2") -Value "test"
    $script:Installed = $true
    if (-not (Helper 120 @("install", "-desktop"))) { return }
    Limit 60 (Join-Path $InstallDir "qa2sys.exe") @("install", "status")
    if (-not (Has '^running installed copy: yes')) { Bad "install status does not say it runs from the installed copy" }
    Open-It $d
    Open-It "ms-settings:appsfeatures"
    Ask
    for ($i = 0; $i -lt 20 -and @(Install-Leftovers).Count; $i++) { Start-Sleep -Milliseconds 500 }
    $left = @(Install-Leftovers)
    if ($left.Count) {
        if ($script:Res -ne "SKIP") { Bad "left after uninstall: $($left -join ', ')" }
        Limit 60 (Join-Path $Bin "qa2sys.exe") @("uninstall")
        if (@(Install-Leftovers).Count -eq 0) { $script:Installed = $false }
    } else { $script:Installed = $false; Note "nothing left after uninstall" }
    # The uninstaller runs from a copy in TEMP, which cannot delete itself.
    Get-ChildItem -LiteralPath $env:TEMP -Filter "radlib-uninstall-*.exe" -ErrorAction SilentlyContinue | Where-Object { $_.CreationTime -ge $StartTime } | Remove-Item -Force -ErrorAction SilentlyContinue
}
function Other-Helpers([int]$notId) { return @(Get-Process -Name "qa2sys" -ErrorAction SilentlyContinue | Where-Object { $_.Id -ne $notId }) }
# Wait-Line PROCESS FILE REGEX SECS: waits for a line of a program in the background.
function Wait-Line($p, [string]$file, [string]$re, [int]$secs) {
    for ($i = 0; $i -lt $secs * 2; $i++) {
        $done = $p.HasExited   # before the file is read, so that no last line is missed
        if (@(Get-Content -LiteralPath $file -ErrorAction SilentlyContinue) -match $re) { return $true }
        if ($done) { break }
        Start-Sleep -Milliseconds 500
    }
    return $false
}
function Last-Of([string]$file) { return "$(Get-Content -LiteralPath $file -ErrorAction SilentlyContinue | Select-Object -Last 1)" }
function Do-elevate {
    if (-not (Build "qa2sys")) { Bad "building qa2sys failed"; return }
    $refused = '^refused: helper is in a location the user can change'
    $exe = Join-Path $AdminDir "qa2sys.exe"
    Limit 30 (Join-Path $Bin "qa2sys.exe") @("elevate", "whoami")
    if (Has $refused) { Note "refused from the work folder" } else { Bad "from the work folder: $(Last-Line)" }
    Write-Host "Prompt 1 (copy the helper): Yes."
    if (-not (Copy-Helper)) { return }
    Limit 30 (Join-Path $OpenDir "qa2sys.exe") @("elevate", "whoami")
    if (Has $refused) { Note "refused from $OpenDir" } else { Bad "from ${OpenDir}: $(Last-Line)" }

    Write-Host "Prompt 2 (whoami): look at it, then Yes."
    $slog = Join-Path $Logs "elevate-stay.log"
    $stay = Start-Process -FilePath $exe -ArgumentList "elevate whoami -stay -window" -NoNewWindow -PassThru -RedirectStandardOutput $slog
    $null = $stay.Handle
    $script:Apps += $stay
    if ((Wait-Line $stay $slog '^waiting ' 120) -and (@(Get-Content -LiteralPath $slog) -match '^elevated: yes')) {
        Note "whoami: elevated, $(@(Get-Content -LiteralPath $slog) -match '^asked by: ')"
    } else { Bad "prompt 2: $(Last-Of $slog)" }

    Write-Host "Prompt 3 (whoami again): No."
    Limit 120 $exe @("elevate", "whoami")
    if (Has '^canceled') { Note "No is reported" } else { Bad "prompt 3: $(Last-Line)" }

    Write-Host "Prompt 4 (sleep): Yes."
    $log = Join-Path $Logs "elevate-sleep.log"
    $p = Start-Process -FilePath $exe -ArgumentList "elevate sleep 60" -NoNewWindow -PassThru -RedirectStandardOutput $log
    $null = $p.Handle
    $script:Apps += $p
    $id = 0
    if ((Wait-Line $p $log '^waiting: ' 120) -and "$(@(Get-Content -LiteralPath $log) -match '^waiting: ')" -match 'process ([0-9]+)') { $id = [int]$Matches[1] }
    if ($id -eq 0 -or -not (Get-Process -Id $id -ErrorAction SilentlyContinue)) { Bad "prompt 4: no admin helper is running: $(Last-Of $log)" }
    else {
        # Not taskkill /T: only the caller, as when its window is closed.
        Stop-Process -Id $p.Id -Force
        for ($i = 0; $i -lt 20 -and (Get-Process -Id $id -ErrorAction SilentlyContinue); $i++) { Start-Sleep -Milliseconds 500 }
        if (Get-Process -Id $id -ErrorAction SilentlyContinue) { Bad "the admin helper still runs 10 s after its caller ended" } else { Note "the admin helper ended with its caller" }
    }
    Ask

    if ($script:Res -ne "SKIP" -and (@(Get-Content -LiteralPath $slog) -match '^waiting ')) {
        if (-not $stay.HasExited) { Write-Host "Waiting until the first helper ends by itself (2 minutes after prompt 2) ..." }
        if ((Wait-Line $stay $slog '^RESULT ' 150) -and (@(Get-Content -LiteralPath $slog) -match '^the helper has ended') -and (Last-Of $slog) -match '^RESULT PASS') { Note "an idle helper ends by itself" }
        else { Bad "idle helper: $(Last-Of $slog)" }
    }
    foreach ($f in @($slog, $log)) { Get-Content -LiteralPath $f -ErrorAction SilentlyContinue | ForEach-Object { Log $_ } }
    if (-not $stay.HasExited) { Stop-Process -Id $stay.Id -Force }
    for ($i = 0; $i -lt 20 -and @(Other-Helpers 0).Count; $i++) { Start-Sleep -Milliseconds 500 }
    [void](Question "Press Enter, then Yes to prompt 5 (remove the helper):")
    Remove-AdminCopy
    # Start holds the program and its folders open until the helper answers; after that nothing may.
    if ($script:AdminCopy) { Bad "$AdminDir or $OpenDir is still there: delete it" }
}
function Do-watchers {
    $t = Join-Path $Work "type-here.txt"
    Set-Content -LiteralPath $t -Value ""
    $log = @{}
    foreach ($w in @(@("hotkey", "-wait", "10m", "Ctrl+Alt+T"), @("power", "-wait", "10m"), @("netmon", "-wait", "10m"), @("idle", "-wait", "10m", "10s"))) {
        if (-not (Start-App "qa2sys" $w ("-" + $w[0]))) { return }
        $log[$w[0]] = $script:AppLog
    }
    try { Start-Process notepad.exe -ArgumentList (Quote-Arg $t) } catch { Note "could not open Notepad" }
    Ask
    if ($script:Res -eq "SKIP") { return }
    $x = @{}
    foreach ($k in $log.Keys) { $x[$k] = @(Get-Content -LiteralPath $log[$k] -Encoding UTF8); Log "--- $k"; foreach ($l in $x[$k]) { Log $l } }
    $down = @($x.hotkey -match 'pressed test').Count; $up = @($x.hotkey -match 'released test').Count
    if ($down -eq 0 -or $down -ne $up) { Bad "hotkey: $down pressed, $up released" } elseif ($down -gt 3) { Bad "hotkey: $down presses, it seems to repeat" } else { Note "hotkey ok" }
    if (@($x.power -match 'on battery: true').Count -and @($x.power -match 'on battery: false').Count) { Note "power ok" } else { Bad "power: no change between battery and charger was seen" }
    $n = @($x.netmon -match 'online: ')
    if (@($n -match 'online: false').Count -and $n[-1] -match 'online: true') { Note "network ok" } else { Bad "network: last line: $($n | Select-Object -Last 1)" }
    $ev = @($x.idle -match '\bidle: \w+ locked: ')
    if (@($ev -match 'locked: true').Count -and $ev[-1] -match 'locked: false') { Note "lock ok" } else { Bad "lock and unlock were not both seen" }
    if (@($ev -match 'idle: true').Count -and $ev[-1] -match 'idle: false') { Note "idle ok" } else { Bad "idle and active again were not both seen" }
}
function Do-screenreader { if ((Start-App "widgets") -and (Start-App "charts")) { Ask } }

# ---------- automatic items ----------
# GoTest DIR ARGS: go test; failed tests are listed in the notes.
function GoTest([string]$dir, [string[]]$a) {
    Run $dir "go" $a
    $f = @($script:Out | ForEach-Object { if ($_ -match '^\s*--- FAIL: (\S+)') { $Matches[1] } } | Sort-Object -Unique)
    if ($f.Count) { Bad "failed: $($f -join ' ')" } elseif ($script:Rc -ne 0) { Bad "go test exit $($script:Rc): $(Last-Line)" }
}
function Count-Tests {
    $s = @($script:Out | ForEach-Object { if ($_ -match '^--- SKIP: (\S+)') { $Matches[1] } })
    Note "$(@($script:Out -match '^--- PASS').Count) passed, $($s.Count) skipped$(if ($s.Count -and $s.Count -le 8) { ': ' + ($s -join ' ') })"
}
function Do-fswatch {
    GoTest $Lib @("test", "-count=1", "-v", "-run", "Issue523|Issue563", "./sys/fswatch")
    if ($script:Res -eq "PASS") { Note "#26: the rename tests pass" }
    GoTest $Lib @("test", "-count=1", "-v", "-timeout", "15m", "./sys/fswatch")
    Count-Tests
}
function Do-fonts {
    GoTest $Lib @("test", "-count=1", "-v", "-run", "^TestSystem$", "./font/sysfont")
    $env:RADUI_REQUIRE_FONTS = "1"
    try { GoTest $UI @("test", "-count=1", "-v", "./gfx/pdfcanvas") } finally { Remove-Item Env:RADUI_REQUIRE_FONTS }
    foreach ($l in $script:Out) { if ($l -match 'missing font: .*') { Bad $Matches[0]; break } }
    if (-not (Has '^--- PASS: TestDrawGlyphsMixedFontText ')) { Bad "TestDrawGlyphsMixedFontText did not pass (#46)" }
    if ($script:Res -eq "PASS") { Note "#46: a font for Chinese and Japanese is found" }
}
function Do-win386 {
    $exe = Join-Path $Bin "win386.test.exe"; $dir = Join-Path $UI "window"
    $env:GOARCH = "386"
    try { Run $UI "go" @("test", "-c", "-o", $exe, "./window") } finally { Remove-Item Env:GOARCH }
    if ($script:Rc -ne 0) { Bad "could not build the 386 tests: $(Last-Line)"; return }
    Run $dir $exe @("-test.v", "-test.short", "-test.count=1", "-test.timeout=15m")
    if ($script:Rc -eq 0) { Note "#47: exit 0 after $(@($script:Out -match '^--- PASS').Count) passed tests"; return }
    Bad "#47: exit $($script:Rc) ($('0x{0:X8}' -f $script:Rc)): $(Last-Line)"
    # The narrower runs the issue asks for.
    foreach ($s in @("-test.skip=^TestWindows", "-test.run=^TestWindowsPasswordDetachesIME$", "-test.run=^TestWindowsTwoAppsCreate$")) {
        Run $dir $exe @("-test.v", "-test.short", "-test.count=1", "-test.timeout=10m", $s)
        Note "$($s.Substring(6)): exit $($script:Rc)"
    }
}
function Do-e2e {
    Write-Host "Small windows open and close by themselves. Leave the keyboard and mouse alone."
    $env:RADUI_E2E = "1"
    try {
        GoTest $UI @("test", "-p", "1", "-count=1", "-timeout", "10m", "-v", "-run", "^Test(UIAGateA0|UIAAdapterE2E|UIADialog.*|Win[A-Za-z0-9]*E2E|WindowsOwnedModal.*|WindowsToolWindow|WindowsDragEndKind|WindowsDropFormats|WindowsDragOutFormats|WindowsPopupHook.*)$", "./window", "./a11y", "./widget")
    } finally { Remove-Item Env:RADUI_E2E }
    Count-Tests
}
function Do-shells {
    if (Get-Command pwsh -ErrorAction SilentlyContinue) {
        $env:RADGO_SHELL_TESTS = "1"
        try { GoTest $Lib @("test", "-count=1", "-v", "-run", "^TestShellPowerShell$", "./app/cli") } finally { Remove-Item Env:RADGO_SHELL_TESTS }
        if (Has '^--- PASS: TestShellPowerShell') { Note "PowerShell completion passes" }
    } else { Note "completion not tested: pwsh (PowerShell 7) is not installed" }
    if (-not (Build "clidemo")) { Bad "building clidemo failed"; return }
    Limit 60 (Join-Path $Bin "clidemo.exe") @("fetch", "--fake", "3")
    if ($script:Rc -eq 0 -and -not (Has "$([char]27)") -and $script:Out.Count -lt 60) { Note "progress in a file is plain text" }
    else { Bad "progress in a file has control codes, too many lines or exit $($script:Rc)" }
}
function Do-sysfiles {
    if (-not (Build "qa2sys") -or -not (Build "qasvc")) { Bad "building a helper failed"; return }
    if (Helper 60 @("keyring")) { Note "keyring ok" }
    if (Test-Path -LiteralPath $State) { Note "autostart not touched: the login item is waiting for its second half" }
    else {
        $script:AutostartOn = $true
        if ((Helper 60 @("autostart", "on")) -and (Helper 60 @("autostart", "status"))) { Note "autostart on ok" }
        if (Helper 60 @("autostart", "off")) { $script:AutostartOn = $false; Note "autostart off ok" }
    }
    $svc = Join-Path $Bin "qasvc.exe"
    Limit 60 $svc @("install", "-system")
    if ($script:Rc -ne 0 -and (Has 'root or administrator')) { Note "service install without admin rights refused" } else { Bad "service install without admin rights: $(Last-Line)" }
    Limit 60 $svc @("install")
    if ($script:Rc -ne 0 -and (Has 'autostart')) { Note "a per-user service points to autostart" } else { Bad "per-user service install: $(Last-Line)" }
}
function Do-clean {
    Stop-Apps
    Remove-Quiet $DockLayout; Remove-Quiet $CliHistory
    $s = @(& git -C $Repo status --porcelain --ignored 2>&1 | ForEach-Object { "$_" } | Where-Object { $_.Trim() })
    if ($s.Count) { Bad "the checkout is not clean: $(($s | Select-Object -First 5) -join ' ')" }
    $l = @(Install-Leftovers)
    foreach ($d in @($AdminDir, $OpenDir)) { if (Test-Path -LiteralPath $d) { $l += $d } }
    if (Get-Service -Name "org.radgo.qasvc" -ErrorAction SilentlyContinue) { $l += "service org.radgo.qasvc" }
    if (Test-Path -LiteralPath $State) { Note "the login item is waiting for its second half" }
    else {
        $run = Get-Item "HKCU:\Software\Microsoft\Windows\CurrentVersion\Run" -ErrorAction SilentlyContinue
        if ($run) { $l += @($run.GetValueNames() | Where-Object { $_ -match 'qa2sys' } | ForEach-Object { "login entry $_" }) }
    }
    if (@(Other-Helpers 0).Count) { $l += "a running qa2sys" }
    if ($l.Count) { Bad "still there: $($l -join ', ')" }
    if ($script:Res -eq "PASS") { Note "nothing found outside $Base" }
}

# ---------- optional items ----------
function Do-lsp {
    $d = Join-Path $Work "lsp"
    New-Item -ItemType Directory -Force -Path $d | Out-Null
    [System.IO.File]::WriteAllText((Join-Path $d "go.mod"), "module example.com/hello`n`ngo 1.24`n")
    [System.IO.File]::WriteAllText((Join-Path $d "main.go"), "package main`n`nimport `"fmt`"`n`nfunc greet(name string) {`n`tfmt.Println(`"Hello,`", name)`n}`n`nfunc main() {`n`tgreet(`"Ada`")`n`tvar unused int`n}`n")
    Write-Host "Building gopls ..."
    $env:GOBIN = $Bin
    try { Run $d "go" @("install", "golang.org/x/tools/gopls@v0.25.0") } finally { Remove-Item Env:GOBIN }
    if ($script:Rc -ne 0) { Bad "could not build gopls: $(Last-Line)"; return }
    $path = $env:PATH
    try { $env:PATH = "$Bin;$path"; $ok = Start-App "lspedit" @((Join-Path $d "main.go")) } finally { $env:PATH = $path }
    if (-not $ok) { return }
    Ask
    [void](Question "Close the editor window, then press Enter:")
    Start-Sleep -Seconds 3
    $g = @(Get-Process -Name "gopls" -ErrorAction SilentlyContinue | Where-Object { "$($_.Path)" -like "$Bin\*" })
    if ($g.Count) { Bad "gopls still runs after the editor closed"; $g | Stop-Process -Force } else { Note "gopls ended with the editor" }
}
function Do-mail {
    if (-not (Build "mailsmoke")) { Bad "building mailsmoke failed"; return }
    $server = Question "Mail server (such as smtp.gmail.com; Enter to skip):"
    if (-not $server) { Skip "no mail account given"; return }
    $user = Question "Your mail address:"
    foreach ($port in @(587, 465)) {
        Write-Host "Port ${port}:"
        # Not logged: the output names your account.
        $c = Console "mailsmoke" @("-server", "${server}:$port", "-user", $user); if ($c -ne 0) { Bad "port ${port}: exit $c" }
    }
    Ask
}
function Do-dav {
    if (-not (Build "davcheck")) { Bad "building davcheck failed"; return }
    $url = Question "Files URL (Enter to skip files):"
    if ($url) {
        $u = Question "User name for it:"
        $c = Console "davcheck" @("-user", $u, "webdav", $url); if ($c -ne 0) { Bad "files: davcheck exit $c" }
    }
    $who = Question "Mail address of the calendar and contacts account (Enter to skip them):"
    if ($who) {
        $c = Console "davcheck" @("caldav", $who); if ($c -ne 0) { Bad "calendar: davcheck exit $c" }
        $c = Console "davcheck" @("carddav", $who); if ($c -ne 0) { Bad "contacts: davcheck exit $c" }
    }
    if (-not $url -and -not $who) { Skip "no account given"; return }
    Ask
}
function Make-Office {
    $d = Join-Path $Work "office"
    New-Item -ItemType Directory -Force -Path $d | Out-Null
    Run $Repo "go" @("test", "-count=1", "-run", "TestSmokeFiles", "./radlib/doc/docx", "./radlib/doc/xlsx", "./radlib/doc/odf", "-args", "-smokedir=$d")
    Set-Content -LiteralPath (Join-Path $Logs "make-office.txt") -Value $script:Out -Encoding UTF8
}
function Do-msoffice {
    $d = Join-Path $Work "office"
    if (-not (Test-Path "Registry::HKEY_CLASSES_ROOT\Word.Application") -and -not (Test-Path "Registry::HKEY_CLASSES_ROOT\Excel.Application")) { Skip "Word and Excel are not installed"; return }
    if (-not (Test-Path -LiteralPath $d)) { Make-Office }
    foreach ($f in @("headers.docx", "sections.docx", "comments.docx", "features.xlsx")) {
        $p = Join-Path $d $f
        if (Test-Path -LiteralPath $p) { Open-It $p } else { Bad "$f was not written" }
    }
    [void](Start-App "widgets")
    Ask
}
function Do-nvda { if (Start-App "widgets") { Ask } }
function Do-monitor2 { if (Start-App "widgets") { Ask } }
function Do-ime { if ((Start-App "composer") -and (Start-App "terminal")) { Ask } }
function Do-elevatestd {
    if (-not (Build "qa2sys")) { Bad "building qa2sys failed"; return }
    if ((Question "Do you have a second account that is not an administrator? y or n:") -notmatch '^y') { Skip "no standard account"; return }
    Write-Host "Prompt 1 (copy the helper): Yes."
    if (-not (Copy-Helper)) { return }
    Write-Host "Now switch to the other account and do the steps there."
    Ask
    if ($script:Res -ne "SKIP") { Note "asked by: $(Question 'What did the asked by line say?')" }
    [void](Question "Press Enter, then Yes to prompt 2 (remove the helper):")
    Remove-AdminCopy
    if ($script:AdminCopy) { Bad "$AdminDir or $OpenDir is still there: delete it" }
}
function Do-explorer {
    if (-not (Start-App "qa2sys" @("tray"))) { return }
    Start-Sleep -Seconds 3
    Get-Process -Name "explorer" -ErrorAction SilentlyContinue | Stop-Process -Force
    Start-Sleep -Seconds 4   # Windows usually starts it again by itself
    if (-not (Get-Process -Name "explorer" -ErrorAction SilentlyContinue)) { Start-Process explorer.exe }
    [void](Wait-Tray)
    Ask
}
function Do-login {
    if (-not (Build "qa2sys")) { Bad "building qa2sys failed"; return }
    $again = "powershell -NoProfile -ExecutionPolicy Bypass -File $Repo\testing\runners\run-smoke-0.3.ps1 -Only login"
    if (-not (Test-Path -LiteralPath $State)) {
        if (-not (Helper 60 @("autostart", "on"))) { return }
        Set-Content -LiteralPath $State -Value "waiting"
        Skip "set up. Sign out and in, then run: $again"
        return
    }
    if (Helper 60 @("autostart", "check")) { Note "started by itself after the sign-in" }
    $script:AutostartOn = $true
    if (Helper 60 @("autostart", "off")) { $script:AutostartOn = $false }
    Remove-Quiet $State
}

# ---------- main ----------
function Show-Item($i) {
    Write-Host ""
    Write-Host "----------------------------------------------------------------------"
    Write-Host "$($i.Id): $($i.Title)"
    foreach ($l in $i.Body) { Write-Host $l -ForegroundColor Cyan }
}
function Run-One($i) {
    $script:Cur = $i.Id; $script:LogFile = Join-Path $Logs "$($i.Id).log"
    Set-Content -LiteralPath $script:LogFile -Value $null
    $script:Res = "PASS"; $script:Notes = @()
    if ($i.Class -ne "auto") { $script:HandsStarted = $true }
    Save-Report
    Show-Item $i
    try { & "Do-$($i.Id)" } catch { Bad "runner error: $($_.Exception.Message) (line $($_.InvocationInfo.ScriptLineNumber))" }
    Stop-Apps
    # A panic in an app's log is a failure, whatever the answer was.
    foreach ($f in @(Get-ChildItem -LiteralPath $Logs -Filter "$($i.Id)-*.log")) {
        $c = @(Get-Content -LiteralPath $f.FullName -Encoding UTF8 -ErrorAction SilentlyContinue)
        if ($c -match '^(panic:|fatal error:)') { foreach ($l in $c) { Log $l }; Bad "crash text in $($f.Name)" }
    }
    $note = $script:Notes -join "; "
    [void]$script:Results.Add([pscustomobject]@{ Id = $i.Id; Title = $i.Title; Result = $script:Res; Note = $note; Log = $script:LogFile })
    $color = switch ($script:Res) { "PASS" { "Green" } "FAIL" { "Red" } default { "Yellow" } }
    Write-Host "  -> $($i.Id): $($script:Res)$(if ($note) { " ($note)" })" -ForegroundColor $color
    $script:Cur = ""; $script:LogFile = ""
    Save-Report
}

foreach ($i in $Items) {
    if (-not (Get-Command "Do-$($i.Id)" -CommandType Function -ErrorAction SilentlyContinue)) { Write-Host "ERROR: item $($i.Id) has no function in this runner"; exit 1 }
}
if ($DryRun) {
    foreach ($i in $RunItems) { Show-Item $i }
    Write-Host ""; Write-Host "Dry run (windows): $($RunItems.Count) items, nothing started."
    exit 0
}
if ($env:OS -ne "Windows_NT") { Write-Host "This runner is for Windows. Use run-smoke-0.3.sh on the Mac and Fedora."; exit 2 }

$EnvWas = @{}
foreach ($v in @("GOPRIVATE", "CGO_ENABLED", "GOFLAGS", "GOTOOLCHAIN", "GOPATH", "GOMODCACHE", "GOCACHE", "GOTMPDIR", "GOARCH", "GOOS", "GODEBUG")) { $EnvWas[$v] = [Environment]::GetEnvironmentVariable($v) }
$encWas = [Console]::OutputEncoding
try {
    Setup
    $script:Ready = $true
    [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false   # what go and the helpers print
    Prebuild
    Write-Host "$($RunItems.Count) items. The report is saved after every item: $Report"
    $last = ""
    foreach ($i in $RunItems) {
        if ($i.Class -eq "auto" -and $last -ne "auto") { Write-Host ""; Write-Host "The rest runs by itself. You can walk away." }
        $last = $i.Class
        Run-One $i
    }
    $script:Finished = $true
} finally {
    # Ctrl+C comes here too.
    foreach ($v in $EnvWas.Keys) { [Environment]::SetEnvironmentVariable($v, $EnvWas[$v]) }
    if ($script:Ready) {
        if (-not $script:Finished) { Write-Host ""; Write-Host "Stopped. Cleaning up; the report holds what was done." }
        Save-Report
        try { Cleanup } catch { Write-Host "WARNING: cleaning up: $($_.Exception.Message)" }
        [Console]::OutputEncoding = $encWas
        Remove-Quiet $RunningFile
        $np = @($script:Results | Where-Object { $_.Result -eq "PASS" }).Count
        $nf = @($script:Results | Where-Object { $_.Result -eq "FAIL" }).Count
        Write-Host ""
        Write-Host "Done: $np pass, $nf fail, $($script:Results.Count - $np - $nf) skipped."
        Write-Host "Report to paste back: $Report"
        if (-not (Test-Path -LiteralPath $State)) { Write-Host "To remove everything afterwards, delete the folder $Base" }
    }
}
