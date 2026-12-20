<#
.SYNOPSIS
  Visum, Windows: folders, ACLs reserved to the current user, scheduled tasks DISABLED, running the standalone visum.exe.

.DESCRIPTION
  1. Finds the standalone `visum.exe` (no Python needed): -Visum, then $env:VISUM_BIN, then
     %LOCALAPPDATA%\visum\visum.exe (where `python tools\update_runtime.py --binary` installs it), then `visum` in PATH.
     Until the launcher switch of #490, bin\visum.cmd in a checkout still runs the Python code: pass a binary here.
  2. Creates the configuration folders (%APPDATA%\assistant, %APPDATA%\m365) and state folders (%LOCALAPPDATA%\assistant,
     %LOCALAPPDATA%\m365) and sets an ACL reserved to the current user: inheritance removed, full control for that user
     only, inherited by everything created inside (chmod protects nothing on Windows). `visum state` reports a missing ACL.
  3. Creates, DISABLED, the tasks of the \Assistant\ Task Scheduler folder, like the systemd units on Linux:
       collecte    every 5 min      visum.exe collect
       teams       every minute     visum.exe collect --teams
       sauvegarde  daily at 12:30   visum.exe backup (caught up if the machine was off)
     The working-hours window (weekdays 08:00-20:00, local time) is decided by the code. Tasks run only while the user is
     signed in. visum.exe is a console program: a console window may flash at each run.
  ENABLES NOTHING: enabling is a switch decided with the owner. Then:
       Enable-ScheduledTask -TaskPath '\Assistant\' -TaskName collecte   (then teams, sauvegarde)
  Re-runnable: existing folders keep their content, tasks are recreated (disabled).

.EXAMPLE
  powershell -NoProfile -ExecutionPolicy Bypass -File deploy\windows\installer.ps1 -Visum C:\path\to\visum.exe
#>
[CmdletBinding()]
param(
    # path of visum.exe; by default: $env:VISUM_BIN, %LOCALAPPDATA%\visum\visum.exe, then PATH
    [string]$Visum = ""
)
$ErrorActionPreference = "Stop"

# ------------------------------------------------------------------ 1. visum.exe
if (-not $Visum) { $Visum = $env:VISUM_BIN }
if (-not $Visum) {
    $default = Join-Path $env:LOCALAPPDATA "visum\visum.exe"
    if (Test-Path -LiteralPath $default) {
        $Visum = $default
    } else {
        $found = Get-Command visum -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
        if ($found) { $Visum = $found.Source }
    }
}
if (-not $Visum -or -not (Test-Path -LiteralPath $Visum -PathType Leaf)) {
    throw "visum.exe not found: install it (python tools\update_runtime.py --binary), or pass -Visum C:\path\to\visum.exe (or set VISUM_BIN)."
}
$Visum = (Resolve-Path -LiteralPath $Visum).Path

# ------------------------------------------------------------------ 2. Folders and ACLs
$sid = [System.Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$dossiers = @(
    (Join-Path $env:APPDATA "assistant"),
    (Join-Path $env:APPDATA "m365"),
    (Join-Path $env:LOCALAPPDATA "assistant"),
    (Join-Path $env:LOCALAPPDATA "m365")
)
foreach ($d in $dossiers) {
    New-Item -ItemType Directory -Force -Path $d -ErrorAction Stop | Out-Null
    # inheritance removed (/inheritance:r), only the current user (by SID), full control, inherited by
    # subfolders (CI) and files (OI); /T: also what already exists inside
    & icacls $d /inheritance:r /grant:r "*${sid}:(OI)(CI)F" /T /C /Q | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "icacls failed on $d (code $LASTEXITCODE)." }
    Write-Host "folder protected: $d"
}

# ------------------------------------------------------------------ 3. Scheduled tasks (disabled)
$chemin = "\Assistant\"
$compte = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name     # DOMAIN\name, AzureAD\name included
$principal = New-ScheduledTaskPrincipal -UserId $compte -LogonType Interactive -RunLevel Limited
$minuit = (Get-Date).Date
$taches = @(
    @{ Nom = "collecte"; Args = "collect"; Limite = 8;
       Declencheur = (New-ScheduledTaskTrigger -Once -At $minuit -RepetitionInterval (New-TimeSpan -Minutes 5));
       Rattraper = $false; Description = "Visum: collection pass (mail, calendar) every 5 min" },
    @{ Nom = "teams"; Args = "collect --teams"; Limite = 3;
       Declencheur = (New-ScheduledTaskTrigger -Once -At $minuit -RepetitionInterval (New-TimeSpan -Minutes 1));
       Rattraper = $false; Description = "Visum: Teams collection pass every minute" },
    @{ Nom = "sauvegarde"; Args = "backup"; Limite = 30;
       Declencheur = (New-ScheduledTaskTrigger -Daily -At "12:30");
       Rattraper = $true; Description = "Visum: database backup, daily" }
)
foreach ($t in $taches) {
    $action = New-ScheduledTaskAction -Execute $Visum -Argument $t.Args
    $rattraper = [bool]$t.Rattraper
    $reglages = New-ScheduledTaskSettingsSet -Disable -MultipleInstances IgnoreNew `
        -ExecutionTimeLimit (New-TimeSpan -Minutes $t.Limite) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
        -StartWhenAvailable:$rattraper -Priority 7
    Register-ScheduledTask -TaskPath $chemin -TaskName $t.Nom -Action $action -Trigger $t.Declencheur `
        -Settings $reglages -Principal $principal -Description $t.Description -Force | Out-Null
    $etat = (Get-ScheduledTask -TaskPath $chemin -TaskName $t.Nom).State
    Write-Host ("task {0}{1}: {2}" -f $chemin, $t.Nom, $etat)
}

Write-Host ""
Write-Host "visum: $Visum"
Write-Host "Tasks created and DISABLED; nothing is enabled. Enable: Enable-ScheduledTask -TaskPath '\Assistant\' -TaskName collecte"
