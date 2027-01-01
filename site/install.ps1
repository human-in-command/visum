param(
    [switch]$Uninstall
)

function Test-VisumStableSemver {
    param([string]$Version)
    return ($Version -match '^\d+\.\d+\.\d+$')
}

function Compare-VisumSemver {
    param([string]$A, [string]$B)
    $pa = $A.Split('.')
    $pb = $B.Split('.')
    for ($i = 0; $i -lt 3; $i++) {
        $va = [int]$pa[$i]
        $vb = [int]$pb[$i]
        if ($va -lt $vb) { return -1 }
        if ($va -gt $vb) { return 1 }
    }
    return 0
}

function Invoke-VisumNative {
    param(
        [string]$Exe,
        [string[]]$ExeArgs
    )
    $prev = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        $out = (& $Exe @ExeArgs 2>$null | Out-String).Trim()
        $code = $LASTEXITCODE
    } catch {
        $out = ''
        $code = 1
    } finally {
        $ErrorActionPreference = $prev
    }
    return @{ Output = $out; ExitCode = $code }
}

function Resolve-VisumDbPath {
    if ($env:ASSISTANT_DB) {
        return $env:ASSISTANT_DB
    }
    $conf = if ($env:ASSISTANT_CONF) { $env:ASSISTANT_CONF } else { Join-Path $env:APPDATA 'assistant\assistant.ini' }
    if (Test-Path -LiteralPath $conf) {
        # [base] chemin too: the file of an installation being upgraded is not converted yet.
        # Same reading as Visum: `=` or `:`, option names in any case, an indented line continues the one above.
        $inBase = $false
        foreach ($line in (Get-Content -LiteralPath $conf -ErrorAction SilentlyContinue)) {
            $trimmed = $line.Trim()
            if ($trimmed -match '^\[(.+)\]$') {
                $inBase = ($Matches[1].Trim() -cin @('database', 'base'))
                continue
            }
            if ($inBase -and $line -notmatch '^\s' -and $trimmed -match '^(?:path|chemin)\s*[=:]\s*(.+)$') {
                $p = $Matches[1].Trim()
                if ($p.StartsWith('~/') -or $p.StartsWith('~\')) {
                    return (Join-Path $env:USERPROFILE $p.Substring(2))
                }
                return $p
            }
        }
    }
    return (Join-Path $env:LOCALAPPDATA 'assistant\assistant.db')
}

# Before 1.6.0, the default database could be written at <DRIVE>:\AppData\Local\assistant.
function Find-VisumDatabases {
    $dbPath = Resolve-VisumDbPath
    $found = @()
    if (Test-Path -LiteralPath $dbPath) {
        $found += $dbPath
    }
    if ($dbPath -ieq (Join-Path $env:LOCALAPPDATA 'assistant\assistant.db')) {
        foreach ($drive in [IO.DriveInfo]::GetDrives()) {
            if ($drive.DriveType -ne [IO.DriveType]::Fixed -or -not $drive.IsReady) {
                continue
            }
            $candidate = $drive.Name + 'AppData\Local\assistant\assistant.db'
            if (($candidate -ine $dbPath) -and (Test-Path -LiteralPath $candidate)) {
                $found += $candidate
            }
        }
    }
    return $found
}

function Send-VisumEnvChanged {
    try {
        if (-not ('VisumWin32.NativeMethods' -as [type])) {
            Add-Type -Namespace VisumWin32 -Name NativeMethods -MemberDefinition @'
[System.Runtime.InteropServices.DllImport("user32.dll", SetLastError = true, CharSet = System.Runtime.InteropServices.CharSet.Auto)]
public static extern System.IntPtr SendMessageTimeout(
    System.IntPtr hWnd, uint Msg, System.UIntPtr wParam, string lParam,
    uint fuFlags, uint uTimeout, out System.UIntPtr lpdwResult);
'@
        }
        $res = [System.UIntPtr]::Zero
        [void][VisumWin32.NativeMethods]::SendMessageTimeout([IntPtr]0xffff, 0x1a, [UIntPtr]::Zero, 'Environment', 2, 5000, [ref]$res)
    } catch {}
}

function Update-VisumUserPath {
    param(
        [string]$InstallDir,
        [switch]$Remove
    )
    $normDir = $InstallDir.TrimEnd('\')
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
    if (-not $key) {
        return
    }
    try {
        $raw = $key.GetValue('Path', $null, [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
        if ($null -ne $raw) {
            try {
                $kind = $key.GetValueKind('Path')
            } catch {}
        }

        $parts = @()
        if ($raw) {
            $parts = @([string]$raw -split ';' | Where-Object { $_ -ne '' })
        }

        $hasDir = $false
        $kept = @()
        foreach ($p in $parts) {
            if ($p.TrimEnd('\') -ieq $normDir) {
                $hasDir = $true
            } else {
                $kept += $p
            }
        }

        if ($Remove) {
            if (-not $hasDir) {
                return
            }
            $newPath = $kept -join ';'
            $key.SetValue('Path', $newPath, $kind)
            Send-VisumEnvChanged
        } else {
            if ($hasDir) {
                return
            }
            $newPath = (@($parts + $InstallDir) -join ';')
            $key.SetValue('Path', $newPath, $kind)
            Send-VisumEnvChanged
        }
    } finally {
        $key.Close()
    }
}

function Remove-VisumOldBinaries {
    param([string]$InstallDir)
    if (-not (Test-Path -LiteralPath $InstallDir)) {
        return
    }
    foreach ($f in (Get-ChildItem -LiteralPath $InstallDir -Filter 'visum.old*.exe' -Force -ErrorAction SilentlyContinue)) {
        Remove-Item -LiteralPath $f.FullName -Force -ErrorAction SilentlyContinue
    }
}

function Uninstall-Visum {
    param([string]$InstallDir, [string]$Target)

    $removed = $false
    if (Test-Path -LiteralPath $Target) {
        $oldName = Join-Path $InstallDir ('visum.old.' + $PID + '.' + [Guid]::NewGuid().ToString('N').Substring(0, 8) + '.exe')
        Move-Item -LiteralPath $Target -Destination $oldName -Force
        Remove-Item -LiteralPath $oldName -Force -ErrorAction SilentlyContinue
        Write-Host "Removed $Target."
        $removed = $true
    }
    Remove-VisumOldBinaries -InstallDir $InstallDir
    if (-not $removed) {
        Write-Host "Visum is not installed at $Target."
    }

    if (Test-Path -LiteralPath $InstallDir) {
        $remaining = Get-ChildItem -LiteralPath $InstallDir -Force -ErrorAction SilentlyContinue
        if (-not $remaining) {
            Remove-Item -LiteralPath $InstallDir -Force -ErrorAction SilentlyContinue
        }
    }

    Update-VisumUserPath -InstallDir $InstallDir -Remove

    Write-Host ''
    Write-Host 'If you enabled scheduled collection, disable those tasks first:'
    Write-Host '  https://github.com/human-in-command/visum/blob/main/docs/guides/INSTALL.md#6-first-collection-then-scheduling'
    Write-Host ''
    Write-Host 'Your data was not touched:'
    Write-Host "  Settings: $env:APPDATA\assistant\"
    Write-Host "  Database and backups: $env:LOCALAPPDATA\assistant\"
    Write-Host 'Open a new terminal for PATH changes to take effect.'
}

function Invoke-VisumInstall {
    param([switch]$UninstallMode)

    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'

    if ($env:VISUM_UNINSTALL -eq '1') {
        $UninstallMode = $true
    }

    $installDir = Join-Path $env:LOCALAPPDATA 'visum'
    $target = Join-Path $installDir 'visum.exe'

    if ($UninstallMode) {
        Uninstall-Visum -InstallDir $installDir -Target $target
        return
    }

    $arch = $env:PROCESSOR_ARCHITECTURE
    if ($env:PROCESSOR_ARCHITEW6432) {
        $arch = $env:PROCESSOR_ARCHITEW6432
    }
    if ($arch -ne 'AMD64' -and $arch -ne 'ARM64') {
        Write-Host "Error: unsupported architecture ($arch). Visum supports Windows x86_64 (AMD64) and ARM64." -ForegroundColor Red
        return
    }

    try {
        [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    } catch {}

    $baseUrl = if ($env:VISUM_BASE_URL) { $env:VISUM_BASE_URL.TrimEnd('/') } else { 'https://github.com/human-in-command/visum/releases/latest/download' }
    $file = 'visum-windows-x86_64.exe'

    $installedVer = ''
    if (Test-Path -LiteralPath $target) {
        $item = Get-Item -LiteralPath $target -Force
        if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) {
            Write-Host "Error: $target is a symbolic link; not replacing it." -ForegroundColor Red
            return
        }
        $verCall = Invoke-VisumNative -Exe $target -ExeArgs @('--version')
        $verOut = $verCall.Output
        if (($verCall.ExitCode -ne 0) -or (-not $verOut.StartsWith('visum '))) {
            Write-Host "Error: could not read version from $target; not replacing it." -ForegroundColor Red
            return
        }
        $installedVer = $verOut.Substring(6).Trim()
        if ($installedVer -like '*-rc*') {
            Write-Host "Error: installed Visum is a test version ($installedVer); not replacing it automatically." -ForegroundColor Red
            return
        }
        if (-not (Test-VisumStableSemver $installedVer)) {
            Write-Host "Error: installed Visum ($installedVer) appears to be built from source; not replacing it." -ForegroundColor Red
            return
        }
    }

    $targetVer = ''
    try {
        $changelog = Invoke-RestMethod -Uri "$baseUrl/changelog.json" -UseBasicParsing
        if ($changelog.version -and (Test-VisumStableSemver ([string]$changelog.version))) {
            $targetVer = [string]$changelog.version
        }
    } catch {
        $targetVer = ''
    }

    if ($installedVer -and $targetVer) {
        $cmp = Compare-VisumSemver $installedVer $targetVer
        if ($cmp -eq 0) {
            Update-VisumUserPath -InstallDir $installDir
            Write-Host "Visum $installedVer is already up to date."
            return
        }
        if ($cmp -gt 0) {
            Write-Host "Error: installed Visum ($installedVer) is newer than $targetVer; not downgrading." -ForegroundColor Red
            return
        }
    }

    $tmpDir = Join-Path ([IO.Path]::GetTempPath()) ('visum-install-' + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Force -Path $tmpDir | Out-Null

    try {
        $tmpSums = Join-Path $tmpDir 'SHA256SUMS.txt'
        $tmpBin = Join-Path $tmpDir $file

        Write-Host "Downloading Visum ($file)..."
        try {
            Invoke-WebRequest -Uri "$baseUrl/SHA256SUMS.txt" -OutFile $tmpSums -UseBasicParsing
        } catch {
            Write-Host "Error: could not download SHA256SUMS.txt from $baseUrl." -ForegroundColor Red
            return
        }
        try {
            Invoke-WebRequest -Uri "$baseUrl/$file" -OutFile $tmpBin -UseBasicParsing
        } catch {
            Write-Host "Error: could not download $file from $baseUrl." -ForegroundColor Red
            return
        }

        $wantHash = ''
        foreach ($line in (Get-Content -LiteralPath $tmpSums)) {
            if ($line -match '^([0-9a-fA-F]{64})\s+(\S+)$') {
                if ($Matches[2] -eq $file) {
                    $wantHash = $Matches[1].ToLowerInvariant()
                    break
                }
            }
        }
        if (-not $wantHash) {
            Write-Host "Error: checksum for $file not found in SHA256SUMS.txt. Nothing was changed." -ForegroundColor Red
            return
        }

        $gotHash = (Get-FileHash -LiteralPath $tmpBin -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($gotHash -ne $wantHash) {
            Write-Host "Error: checksum mismatch for $file. The download may be corrupted. Nothing was changed." -ForegroundColor Red
            return
        }

        if ($installedVer -and (-not $targetVer)) {
            $newCall = Invoke-VisumNative -Exe $tmpBin -ExeArgs @('--version')
            $newOut = $newCall.Output
            if (($newCall.ExitCode -eq 0) -and $newOut.StartsWith('visum ')) {
                $candVer = $newOut.Substring(6).Trim()
                if (Test-VisumStableSemver $candVer) {
                    $targetVer = $candVer
                    $cmp = Compare-VisumSemver $installedVer $targetVer
                    if ($cmp -eq 0) {
                        Update-VisumUserPath -InstallDir $installDir
                        Write-Host "Visum $installedVer is already up to date."
                        return
                    }
                    if ($cmp -gt 0) {
                        Write-Host "Error: installed Visum ($installedVer) is newer than $targetVer; not downgrading." -ForegroundColor Red
                        return
                    }
                }
            }
        }

        if ($installedVer) {
            $databases = @(Find-VisumDatabases)
            foreach ($db in $databases) {
                Write-Host "Backing up existing database before updating: $db"
                $bkp = Invoke-VisumNative -Exe $target -ExeArgs @('--db', $db, 'backup')
                if ($bkp.ExitCode -ne 0) {
                    Write-Host "Error: backup of $db failed. Visum was not replaced." -ForegroundColor Red
                    return
                }
            }
            if ($databases.Count -eq 0) {
                Write-Host "No database found at $(Resolve-VisumDbPath): nothing to back up."
            }
        }

        New-Item -ItemType Directory -Force -Path $installDir | Out-Null
        $staged = Join-Path $installDir ('visum.new.' + $PID + '.exe')

        Copy-Item -LiteralPath $tmpBin -Destination $staged -Force
        if (Test-Path -LiteralPath $target) {
            $oldTarget = Join-Path $installDir ('visum.old.' + $PID + '.' + [Guid]::NewGuid().ToString('N').Substring(0, 8) + '.exe')
            Move-Item -LiteralPath $target -Destination $oldTarget -Force
            try {
                Move-Item -LiteralPath $staged -Destination $target -Force
            } catch {
                Move-Item -LiteralPath $oldTarget -Destination $target -Force -ErrorAction SilentlyContinue
                Remove-Item -LiteralPath $staged -Force -ErrorAction SilentlyContinue
                Write-Host "Error: could not replace $target." -ForegroundColor Red
                return
            }
        } else {
            Move-Item -LiteralPath $staged -Destination $target -Force
        }
        Remove-VisumOldBinaries -InstallDir $InstallDir

        Update-VisumUserPath -InstallDir $installDir

        $finalCall = Invoke-VisumNative -Exe $target -ExeArgs @('--version')
        $finalVer = if ($finalCall.Output) { $finalCall.Output } else { "visum $targetVer" }

        Write-Host ''
        Write-Host "Installed $finalVer to $target."
        Write-Host ''

        # Dry run only: the owner decides when the configuration file is rewritten. A 1.x binary has no such command.
        # The socket refuses `config`, and `config migrate` every client key: run both without them.
        $clientKey = $env:VISUM_CLIENT_KEY
        $socket = $env:VISUM_SOCKET
        $env:VISUM_CLIENT_KEY = $null
        $env:VISUM_SOCKET = $null
        $migration = ''
        $migrationCode = 0
        $prev = $ErrorActionPreference
        try {
            if ((Invoke-VisumNative -Exe $target -ExeArgs @('config', '--help')).ExitCode -eq 0) {
                $ErrorActionPreference = 'Continue'
                $migration = (& $target config migrate 2>&1 | ForEach-Object { "$_" } | Out-String).Trim()
                $migrationCode = $LASTEXITCODE
            }
        } finally {
            # The script runs in the user's own session: whatever happens, it keeps its key and its socket.
            $ErrorActionPreference = $prev
            $env:VISUM_CLIENT_KEY = $clientKey
            $env:VISUM_SOCKET = $socket
        }
        if ($migrationCode -ne 0) {
            Write-Host $migration
            Write-Host ''
        } elseif ($migration -match 'config migrate --write') {
            Write-Host $migration
            Write-Host ''
            Write-Host 'Your configuration file uses former names, and Visum refuses it until it is converted. Run:'
            Write-Host "  & '$target' config migrate --write"
            return
        }
        Write-Host 'Next: open a new terminal, then tell your AI agent:'
        Write-Host '  "Visum is installed. Run `visum welcome` and help me set it up."'
        Write-Host 'Or look around with invented data:'
        Write-Host '  visum demo'
    } finally {
        if (Test-Path -LiteralPath $tmpDir) {
            Remove-Item -LiteralPath $tmpDir -Recurse -Force -ErrorAction SilentlyContinue
        }
    }
}

Invoke-VisumInstall -UninstallMode:$Uninstall
