<#
.SYNOPSIS
  Installs swarmtamer for the current user. No administrator rights needed.

.DESCRIPTION
  Downloads the release for this PC, checks it against the published SHA-256
  checksum, puts the program in a folder of yours, adds that folder to your
  user PATH and runs "swarmtamer setup" (which shows every change and asks
  before it makes one).

    irm https://raw.githubusercontent.com/Abdullahzg/swarmtamer/main/install.ps1 | iex

  From a folder of release files instead of the internet:

    .\install.ps1 -FromDir .\dist

.PARAMETER FromDir     Folder holding the release archive and checksums.txt.
.PARAMETER InstallDir  Where the program goes. Default: %USERPROFILE%\.swarmtamer\bin
                       (an install from before 0.1.2 is updated where it is).
.PARAMETER NoPath      Do not change PATH.
.PARAMETER NoSetup     Do not run "swarmtamer setup" afterwards.
.PARAMETER Yes         Let setup apply its changes without asking.
.PARAMETER EveryChat   Also tell every chat that swarmtamer is here, so your agent
                       asks before a swarm whether to use it.
#>
param(
    [string]$FromDir = "",
    [string]$InstallDir = "",
    [switch]$NoPath,
    [switch]$NoSetup,
    [switch]$Yes,
    [switch]$EveryChat,
    # Where the PATH change is written: User (your account) or Process (this
    # run only; used by the tests so they never touch a real PATH).
    [ValidateSet("User", "Process")][string]$PathScope = "User"
)

$ErrorActionPreference = "Stop"
$Name = "swarmtamer"
$Alias = "swt"
$Repo = "Abdullahzg/swarmtamer"

function Get-Arch {
    $a = $env:PROCESSOR_ARCHITEW6432
    if (-not $a) { $a = $env:PROCESSOR_ARCHITECTURE }
    switch ($a) {
        "AMD64" { return "amd64" }
        "ARM64" { return "arm64" }
    }
    throw "$Name has no build for this processor ($a)."
}

# Get-PathWith returns the PATH text with dir in it, unchanged if it is
# already there (whatever the case or a trailing backslash).
function Get-PathWith([string]$current, [string]$dir) {
    $want = $dir.TrimEnd("\")
    $parts = @()
    if ($current) { $parts = @($current.Split(";") | Where-Object { $_ -ne "" }) }
    foreach ($p in $parts) {
        if ($p.TrimEnd("\") -ieq $want) { return $current }
    }
    return (($parts + $want) -join ";")
}

# Find-Archive reads checksums.txt and returns the archive name and checksum
# for this platform.
function Find-Archive([string]$checksums, [string]$arch) {
    foreach ($line in ($checksums -split "`r?`n")) {
        if ($line -match "^([0-9a-fA-F]{64})\s+\*?(${Name}_[^\s]+_windows_${arch}\.zip)\s*$") {
            return @{ Sum = $Matches[1].ToLower(); File = $Matches[2] }
        }
    }
    throw "The release has no Windows $arch build listed in checksums.txt."
}

# Get-Sha256 is the SHA-256 of a file, in lower-case hex. It uses .NET and
# not Get-FileHash: Windows PowerShell loses that command when it is started
# by a program that runs under PowerShell 7 (an agent tool opened from a
# PowerShell 7 terminal, for one), because it inherits the newer module
# folders and they hide its own. The unpacking below uses .NET for the same
# reason.
function Get-Sha256([string]$path) {
    $sha = [System.Security.Cryptography.SHA256]::Create()
    $stream = [System.IO.File]::OpenRead($path)
    try {
        return ([BitConverter]::ToString($sha.ComputeHash($stream)) -replace "-", "").ToLower()
    }
    finally {
        $stream.Dispose()
        $sha.Dispose()
    }
}

function Install-Main {
    $arch = Get-Arch
    if (-not $InstallDir) {
        # In your home folder and not under AppData. Windows gives an app from
        # the Microsoft Store (or any packaged app) a private copy of an
        # AppData folder it creates, which no other program sees, and an agent
        # inside such an app may be what runs this script.
        $InstallDir = Join-Path $env:USERPROFILE ".$Name\bin"
        # An install from before 0.1.2 is updated where it is, so the hooks
        # that point at it keep working.
        $older = Join-Path $env:LOCALAPPDATA "Programs\$Name"
        if (Test-Path (Join-Path $older "$Name.exe")) { $InstallDir = $older }
    }
    $work = Join-Path ([IO.Path]::GetTempPath()) ("$Name-install-" + [Guid]::NewGuid().ToString("N").Substring(0, 8))
    New-Item -ItemType Directory -Force $work | Out-Null
    try {
        # 1. The checksums, then the archive they name.
        if ($FromDir) {
            $src = (Resolve-Path $FromDir).Path
            $sumsPath = Join-Path $src "checksums.txt"
            if (-not (Test-Path $sumsPath)) { throw "No checksums.txt in $src." }
            $found = Find-Archive (Get-Content $sumsPath -Raw) $arch
            $zip = Join-Path $src $found.File
            if (-not (Test-Path $zip)) { throw "$($found.File) is listed in checksums.txt but is not in $src." }
        }
        else {
            [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
            $base = "https://github.com/$Repo/releases/latest/download"
            Write-Host "Downloading $Name from github.com/$Repo ..."
            $sums = (Invoke-WebRequest -UseBasicParsing "$base/checksums.txt").Content
            if ($sums -is [byte[]]) { $sums = [Text.Encoding]::UTF8.GetString($sums) }
            $found = Find-Archive $sums $arch
            $zip = Join-Path $work $found.File
            Invoke-WebRequest -UseBasicParsing "$base/$($found.File)" -OutFile $zip
        }

        # 2. Nothing is unpacked or run before the checksum matches.
        $got = Get-Sha256 $zip
        if ($got -ne $found.Sum) {
            throw "$($found.File) does not match its published checksum. Nothing was installed.`n  expected $($found.Sum)`n  got      $got"
        }
        Write-Host "Checksum OK: $($found.File)"

        # 3. Unpack and put the program in place. A copy that is running (the
        #    governor, a hook) cannot be overwritten on Windows but can be
        #    renamed, so the old one is moved aside first.
        $unpacked = Join-Path $work "x"
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        [System.IO.Compression.ZipFile]::ExtractToDirectory($zip, $unpacked)
        $new = Join-Path $unpacked "$Name.exe"
        if (-not (Test-Path $new)) { throw "The archive does not contain $Name.exe." }
        New-Item -ItemType Directory -Force $InstallDir | Out-Null
        $exe = Join-Path $InstallDir "$Name.exe"
        if (Test-Path $exe) {
            try { & $exe down 2>$null | Out-Null } catch { }
        }
        Get-ChildItem $InstallDir -Filter "*.old-*" -ErrorAction SilentlyContinue | Remove-Item -Force -ErrorAction SilentlyContinue
        foreach ($target in @("$Name.exe", "$Alias.exe")) {
            $dst = Join-Path $InstallDir $target
            if (Test-Path $dst) {
                $aside = "$dst.old-" + [Guid]::NewGuid().ToString("N").Substring(0, 6)
                Rename-Item $dst $aside
                Remove-Item $aside -Force -ErrorAction SilentlyContinue
            }
            Copy-Item $new $dst
        }
        $version = (& $exe version) -join " "
        Write-Host "Installed $version in $InstallDir"

        # 4. PATH, for your account only.
        if ($NoPath) {
            Write-Host "PATH was not changed. The program is $exe"
        }
        else {
            $current = [Environment]::GetEnvironmentVariable("Path", $PathScope)
            $updated = Get-PathWith $current $InstallDir
            if ($updated -ne $current) {
                [Environment]::SetEnvironmentVariable("Path", $updated, $PathScope)
                Write-Host "Added $InstallDir to your PATH. Open a new terminal to use '$Name' by name."
            }
            else {
                Write-Host "$InstallDir is already on your PATH."
            }
            $env:Path = Get-PathWith $env:Path $InstallDir
        }

        # 5. Connect it to your agent tools. Setup shows every change first.
        if ($NoSetup) {
            Write-Host "Next: $Name setup"
        }
        else {
            Write-Host ""
            $setupArgs = @("setup")
            if ($Yes) { $setupArgs += "--yes" }
            if ($EveryChat) { $setupArgs += "--every-chat" }
            & $exe @setupArgs
            if ($LASTEXITCODE -ne 0) { Write-Host "Setup did not finish. Run it again any time: $Name setup" }
        }
        Write-Host ""
        Write-Host "Watch your agents:  $Name top"
        Write-Host "See it work:        $Name demo"
        Write-Host "Remove it again:    $Name uninstall, then delete $InstallDir"
    }
    finally {
        Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
    }
}

# The tests load the functions above without installing anything.
if (-not $env:SWARMTAMER_INSTALL_LIB) { Install-Main }
