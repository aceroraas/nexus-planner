#Requires -Version 5.1
<#
  Nexus Planner suite installer for Windows (daemon + web + desktop).

  One profile: Nexus Desktop.exe + nexusd.exe are installed together. The
  daemon runs as a logon task, so the web is available with or without
  opening the desktop. Data, settings and the keyring password survive
  installs and updates.

    $s = "$env:TEMP\nexus-install.ps1"
    irm https://raw.githubusercontent.com/aceroraas/nexus-planner/main/scripts/install.ps1 -OutFile $s
    & $s -Repo aceroraas/nexus-planner

  -Uninstall removes the suite and keeps data. -NoService skips the task.
#>
[CmdletBinding()]
param(
  [switch]$NoService,
  [switch]$Uninstall,
  [string]$Repo = $env:NEXUS_REPO,
  [string]$Version = $env:NEXUS_VERSION,
  [string]$Archive = $env:NEXUS_SUITE_ARCHIVE
)

$ErrorActionPreference = "Stop"
$SuiteDir = Join-Path $env:LOCALAPPDATA "Programs\Nexus Desktop"
$DataDir = Join-Path $env:LOCALAPPDATA "NexusPlanner\data"
$BinDir = Join-Path $env:LOCALAPPDATA "NexusPlanner\bin"
$EnvFile = Join-Path $DataDir "nexusd.env"
$RunScript = Join-Path $DataDir "run-nexusd.ps1"
$TaskName = "NexusPlanner"
$Shortcut = Join-Path ([Environment]::GetFolderPath("Programs")) "Nexus Desktop.lnk"
$Tmp = Join-Path $env:TEMP ("nexus-suite-" + [guid]::NewGuid().ToString("N"))

function Info([string]$Message) { Write-Host "==> $Message" }
function Note([string]$Message) { Write-Host "aviso: $Message" }
function Fail([string]$Message) { throw "error: $Message" }

if (-not $Version) { $Version = "latest" }
if (-not $Repo) {
  try {
    $origin = git -C (Split-Path -Parent $PSScriptRoot) remote get-url origin 2>$null
    if ($origin -match "github\.com[:/](.+?)(\.git)?$") { $Repo = $matches[1] }
  } catch { }
}
$Base = if ($env:NEXUS_BASE_URL) { $env:NEXUS_BASE_URL.TrimEnd("/") } else { "https://github.com/$Repo/releases" }

function Stop-Suite {
  schtasks /End /TN $TaskName 2>$null | Out-Null
  Start-Sleep -Milliseconds 400
  Get-Process -Name "nexusd" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
  Start-Sleep -Milliseconds 400
}

function Install-OpenCode {
  $cmd = Get-Command opencode -ErrorAction SilentlyContinue
  $path = if ($cmd) { if ($cmd.Source) { $cmd.Source } else { $cmd.Path } } else { $null }
  if (-not $path) {
    $local = Join-Path $BinDir "opencode.exe"
    if (Test-Path $local) { $path = $local }
  }
  if ($path) {
    $ver = (& $path --version 2>$null | Select-Object -First 1)
    if ($ver -match "^v?1\.") {
      Note "opencode v1 detectado; se instalará v2"
      $path = $null
    }
  }
  if (-not $path) {
    Info "opencode no encontrado; descargando el CLI oficial"
    $zip = Join-Path $Tmp "opencode.zip"
    $url = "https://opencode.ai/update/api/latest/cli/opencode/opencode-windows-x64.zip"
    try {
      Invoke-WebRequest -Uri $url -OutFile $zip -UseBasicParsing
      $dir = Join-Path $Tmp "opencode"
      Expand-Archive -Path $zip -DestinationPath $dir -Force
      $found = Get-ChildItem -Path $dir -Filter "opencode.exe" -Recurse | Select-Object -First 1
      if (-not $found) { Fail "el ZIP de opencode no contiene opencode.exe" }
      New-Item -ItemType Directory -Force -Path $BinDir | Out-Null
      Copy-Item -Force $found.FullName (Join-Path $BinDir "opencode.exe")
      $path = Join-Path $BinDir "opencode.exe"
    } catch {
      Fail "No pude instalar opencode: $($_.Exception.Message). Instalalo desde https://opencode.ai/docs/"
    }
  }
  Info "opencode: $path"
  return $path
}

function Get-SuiteArchive {
  if ($Archive) {
    if (-not (Test-Path $Archive)) { Fail "no existe $Archive" }
    return $Archive
  }
  if (-not $Repo) { Fail "no pude detectar el repositorio; usá -Repo aceroraas/nexus-planner" }
  New-Item -ItemType Directory -Force -Path $Tmp | Out-Null
  $latest = $Version -eq "latest"
  $manifestUrl = if ($latest) { "$Base/latest/download/update-windows-amd64.json" } else { "$Base/download/v$($Version.TrimStart('v'))/update-windows-amd64.json" }
  Info "consultando $manifestUrl"
  $manifest = Invoke-RestMethod -Uri $manifestUrl -UseBasicParsing
  $script:Version = [string]$manifest.version
  if (-not $script:Version) { Fail "el manifiesto no declara versión" }
  $asset = "nexus-desktop-$script:Version-windows-amd64.tar.gz"
  $url = "$Base/download/v$script:Version/$asset"
  $file = Join-Path $Tmp $asset
  Info "descargando $asset"
  Invoke-WebRequest -Uri $url -OutFile $file -UseBasicParsing
  if ($manifest.size -and (Get-Item $file).Length -ne [int64]$manifest.size) {
    Fail "el tamaño descargado no coincide con el manifiesto"
  }
  $sumsUrl = if ($latest) { "$Base/latest/download/SHA256SUMS.desktop.txt" } else { "$Base/download/v$script:Version/SHA256SUMS.desktop.txt" }
  $sums = Join-Path $Tmp "SHA256SUMS.desktop.txt"
  Invoke-WebRequest -Uri $sumsUrl -OutFile $sums -UseBasicParsing
  $line = Get-Content $sums | Where-Object { $_ -match [regex]::Escape($asset) } | Select-Object -First 1
  if (-not $line) { Fail "el release no publica el SHA-256 de $asset" }
  $expected = ($line -split "\s+")[0]
  $actual = (Get-FileHash -Algorithm SHA256 -Path $file).Hash.ToLowerInvariant()
  if ($actual -ne $expected.ToLowerInvariant()) { Fail "el SHA-256 de $asset no coincide: no instalo el archivo" }
  Info "SHA-256 verificado; la firma Ed25519 la verifica el updater de la app"
  return $file
}

function Write-RunScript {
  @"
`$ErrorActionPreference = "Stop"
Get-Content "$EnvFile" | ForEach-Object {
  if (`$_ -match '^\s*([^#=]+)=(.*)$') {
    Set-Item -Path ("Env:" + `$matches[1].Trim()) -Value `$matches[2].Trim()
  }
}
$log = "$DataDir\nexusd.log"
if ((Test-Path $log) -and ((Get-Item $log).Length -gt 5MB)) { Remove-Item $log -Force }
& "$SuiteDir\nexusd.exe" *>> $log
"@ | Set-Content -Encoding UTF8 $RunScript
}

function Register-Suite {
  if (-not $NoService) {
    try {
      $action = New-ScheduledTaskAction -Execute "powershell.exe" -Argument "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$RunScript`""
      $trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
      Register-ScheduledTask -TaskName $TaskName -Action $action -Trigger $trigger -Description "Nexus Planner suite daemon (web + planner)" -Force | Out-Null
      Start-ScheduledTask -TaskName $TaskName
      Info "tarea $TaskName registrada al iniciar sesión"
    } catch {
      Note "no pude registrar la tarea automática: $($_.Exception.Message)"
      Start-Process -FilePath "powershell.exe" -ArgumentList "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$RunScript`"" -WindowStyle Hidden
    }
  } else {
    Info "-NoService: no registro la tarea; arranco nexusd en segundo plano"
    Start-Process -FilePath "powershell.exe" -ArgumentList "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$RunScript`"" -WindowStyle Hidden
  }
  $ws = New-Object -ComObject WScript.Shell
  $lnk = $ws.CreateShortcut($Shortcut)
  $lnk.TargetPath = Join-Path $SuiteDir "Nexus Desktop.exe"
  $lnk.WorkingDirectory = $SuiteDir
  $lnk.IconLocation = (Join-Path $SuiteDir "Nexus Desktop.exe") + ",0"
  $lnk.Save()
  New-Item -Path "HKCU:\Software\Classes\nexus\shell\open\command" -Force | Out-Null
  Set-ItemProperty -Path "HKCU:\Software\Classes\nexus\shell\open\command" -Name "(Default)" -Value "`"$($lnk.TargetPath)`" `"%1`""
}

function Uninstall-Suite {
  Info "desinstalando la suite (los datos quedan en $DataDir)"
  Stop-Suite
  Get-Process -Name "Nexus Desktop" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
  Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false -ErrorAction SilentlyContinue
  Remove-Item -Recurse -Force $SuiteDir -ErrorAction SilentlyContinue
  Remove-Item -Force $Shortcut -ErrorAction SilentlyContinue
  Remove-Item -Recurse -Force "HKCU:\Software\Classes\nexus" -ErrorAction SilentlyContinue
  Info "suite desinstalada"
}

if ($Uninstall) {
  Uninstall-Suite
  return
}

New-Item -ItemType Directory -Force -Path $Tmp, $DataDir, $BinDir | Out-Null
$opencode = Install-OpenCode
$archiveFile = Get-SuiteArchive

# Data survives the app directory replacement.
$backup = Join-Path $DataDir ("backups\update-" + (Get-Date).ToUniversalTime().ToString("yyyyMMdd-HHmmss"))
New-Item -ItemType Directory -Force -Path $backup | Out-Null
foreach ($f in @("nexus.db", "master.key", "nexusd.env")) {
  $src = Join-Path $DataDir $f
  if (Test-Path $src) { Copy-Item -Force $src (Join-Path $backup $f) }
}

Stop-Suite
if (Get-Process -Name "Nexus Desktop" -ErrorAction SilentlyContinue) {
  Fail "cerrá Nexus Desktop antes de instalar o actualizar la suite (el updater desde Ajustes lo hace solo)"
}

if (-not (Get-Command tar -ErrorAction SilentlyContinue)) {
  Fail "Windows necesita tar.exe (Windows 10 1803 o posterior) para extraer la suite"
}
$stage = Join-Path $Tmp "app"
New-Item -ItemType Directory -Force -Path $stage | Out-Null
& tar -xzf $archiveFile -C $stage
if ($LASTEXITCODE -ne 0) { Fail "no pude extraer $archiveFile" }
if (-not (Test-Path (Join-Path $stage "Nexus Desktop.exe")) -or -not (Test-Path (Join-Path $stage "nexusd.exe"))) {
  Fail "el archivo no contiene la suite completa (Nexus Desktop.exe + nexusd.exe)"
}

New-Item -ItemType Directory -Force -Path (Split-Path -Parent $SuiteDir) | Out-Null
$old = "$SuiteDir.old"
Remove-Item -Recurse -Force $old -ErrorAction SilentlyContinue
if (Test-Path $SuiteDir) { Move-Item $SuiteDir $old }
try {
  Move-Item $stage $SuiteDir
} catch {
  if (Test-Path $old) { Move-Item $old $SuiteDir }
  Fail "no pude activar la versión nueva: $($_.Exception.Message)"
}
Remove-Item -Recurse -Force $old -ErrorAction SilentlyContinue

if (-not (Test-Path $EnvFile)) {
  $chars = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
  $pass = -join (1..28 | ForEach-Object { $chars[(Get-Random -Maximum $chars.Length)] })
  @(
    "NEXUS_ADDR=0.0.0.0:8080",
    "NEXUS_DATA_DIR=$DataDir",
    "NEXUS_OPENCODE_PORT=4098",
    "NEXUS_OPENCODE_BIN=$opencode",
    "NEXUS_AUTH_USER=nexus",
    "NEXUS_AUTH_PASSWORD=$pass",
    "NEXUS_LOG_LEVEL=info"
  ) | Set-Content -Encoding UTF8 $EnvFile
} else {
  $content = Get-Content $EnvFile
  $ocLine = $content | Where-Object { $_ -match "^NEXUS_OPENCODE_BIN=" } | Select-Object -First 1
  if (-not $ocLine) {
    Add-Content -Encoding UTF8 $EnvFile "NEXUS_OPENCODE_BIN=$opencode"
  } elseif (-not (Test-Path ($ocLine.Substring("NEXUS_OPENCODE_BIN=".Length)))) {
    $content = $content -replace "^NEXUS_OPENCODE_BIN=.*$", "NEXUS_OPENCODE_BIN=$opencode"
    Set-Content -Encoding UTF8 $EnvFile $content
  }
}
Write-RunScript
Register-Suite

$authLine = Get-Content $EnvFile | Where-Object { $_ -match "^NEXUS_AUTH_USER=" } | Select-Object -First 1
$authUser = if ($authLine) { $authLine.Substring("NEXUS_AUTH_USER=".Length) } else { "nexus" }
$passLine = Get-Content $EnvFile | Where-Object { $_ -match "^NEXUS_AUTH_PASSWORD=" } | Select-Object -First 1
$pass = if ($passLine) { $passLine.Substring("NEXUS_AUTH_PASSWORD=".Length) } else { "" }
$addrLine = Get-Content $EnvFile | Where-Object { $_ -match "^NEXUS_ADDR=" } | Select-Object -First 1
$addr = if ($addrLine) { $addrLine.Substring("NEXUS_ADDR=".Length) } else { "0.0.0.0:8080" }
$port = ($addr -split ":")[-1]
if (-not $port) { $port = "8080" }

$ready = $false
for ($i = 0; $i -lt 90; $i++) {
  try {
    $headers = @{}
    if ($pass) {
      $token = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes("${authUser}:${pass}"))
      $headers["Authorization"] = "Basic $token"
    }
    $response = Invoke-WebRequest -Uri "http://127.0.0.1:$port/api/health" -Headers $headers -UseBasicParsing -TimeoutSec 2
    if ($response.StatusCode -eq 200) { $ready = $true; break }
  } catch { }
  Start-Sleep -Milliseconds 500
}

$ip = (Get-NetIPAddress -AddressFamily IPv4 -ErrorAction SilentlyContinue | Where-Object { $_.IPAddress -notlike "127.*" } | Select-Object -First 1).IPAddress
if (-not $ip) { $ip = "IP_LAN" }
Write-Host ""
if ($ready) { Write-Host "Nexus suite instalada y respondiendo." } else { Write-Host "Nexus suite instalada. nexusd todavía no responde; revisá el log." }
Write-Host "  Web:      http://${ip}:$port"
Write-Host "  Local:    http://127.0.0.1:$port"
Write-Host "  Desktop:  menú Inicio → Nexus Desktop"
Write-Host "  Usuario:  $authUser"
Write-Host "  Password: $(if ($pass) { $pass } else { "ver $EnvFile" })"
Write-Host "  Datos:    $DataDir"
Write-Host "  Tarea:    $TaskName"
Write-Host ""
Remove-Item -Recurse -Force $Tmp -ErrorAction SilentlyContinue
