#Requires -Version 5.1
<#
  Nexus Planner installer for Windows.

  From an extracted release ZIP:

    powershell -ExecutionPolicy Bypass -File scripts\install.ps1

  One command without cloning (downloads the release binary):

    $s = "$env:TEMP\nexus-install.ps1"
    irm https://raw.githubusercontent.com/aceroraas/nexus-planner/main/scripts/install.ps1 -OutFile $s
    & $s -Repo aceroraas/nexus-planner
#>
[CmdletBinding()]
param(
  [switch]$NoService,
  [string]$Repo = $env:NEXUS_REPO,
  [string]$Version = $env:NEXUS_VERSION
)

$ErrorActionPreference = "Stop"

if (-not $PSScriptRoot) {
  throw "Ejecutá el instalador desde un archivo: powershell -ExecutionPolicy Bypass -File scripts\install.ps1"
}
$Root = Split-Path -Parent $PSScriptRoot
$Install = Join-Path $env:LOCALAPPDATA "NexusPlanner"
$BinDir = Join-Path $Install "bin"
$DataDir = Join-Path $Install "data"
$Exe = Join-Path $BinDir "nexusd.exe"
$SourceExe = Join-Path $Root "bin\nexusd.exe"
if (-not $Version) { $Version = "latest" }

function Write-Step([string]$Message) { Write-Host "==> $Message" }
function Write-Note([string]$Message) { Write-Host "aviso: $Message" }

New-Item -ItemType Directory -Force -Path $BinDir, $DataDir | Out-Null

# 1. opencode is the execution runtime: check it before anything else.
function Resolve-OpenCode {
  $cmd = Get-Command opencode -ErrorAction SilentlyContinue
  if ($cmd) {
    if ($cmd.Source) { return $cmd.Source }
    if ($cmd.Path) { return $cmd.Path }
  }
  $local = Join-Path $BinDir "opencode.exe"
  if (Test-Path $local) { return $local }
  return $null
}

$opencodePath = Resolve-OpenCode
if ($opencodePath) {
  $ocVersion = (& $opencodePath --version 2>$null | Select-Object -First 1)
  if ($ocVersion -match '^v?1\.') {
    Write-Note "opencode v1 detectado; se instalará v2"
    $opencodePath = $null
  }
}
if (-not $opencodePath) {
  Write-Step "opencode no encontrado; descargando el CLI oficial"
  $arch = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "x64" }
  $zip = Join-Path $env:TEMP ("opencode-windows-" + $arch + ".zip")
  $url = "https://opencode.ai/update/api/latest/cli/opencode/opencode-windows-$arch.zip"
  try {
    Invoke-WebRequest -Uri $url -OutFile $zip -UseBasicParsing
    $tmp = Join-Path $env:TEMP ("opencode-" + [guid]::NewGuid().ToString("N"))
    Expand-Archive -Path $zip -DestinationPath $tmp -Force
    $found = Get-ChildItem -Path $tmp -Filter "opencode.exe" -Recurse | Select-Object -First 1
    if (-not $found) { throw "el ZIP no contiene opencode.exe" }
    Copy-Item -Force $found.FullName (Join-Path $BinDir "opencode.exe")
    Remove-Item -Recurse -Force $tmp
    $opencodePath = Join-Path $BinDir "opencode.exe"
  } catch {
    throw "No se pudo instalar opencode automáticamente: $($_.Exception.Message). Instalalo desde https://opencode.ai/docs/"
  }
}
Write-Step "opencode: $opencodePath"

# 2. Resolve the Nexus binary: package, local build, or GitHub release.
if (-not (Test-Path $SourceExe)) {
  $hasGo = Get-Command go -ErrorAction SilentlyContinue
  $hasNode = Get-Command node -ErrorAction SilentlyContinue
  $hasNpm = Get-Command npm -ErrorAction SilentlyContinue
  if ($hasGo -and $hasNode -and $hasNpm) {
    Write-Step "compilando la UI y el binario de Windows"
    Push-Location $Root
    try {
      npm --prefix web run build
      New-Item -ItemType Directory -Force -Path (Join-Path $Root "internal\webui\dist") | Out-Null
      Copy-Item -Recurse -Force (Join-Path $Root "web\dist\*") (Join-Path $Root "internal\webui\dist")
      go build -o $SourceExe ./cmd/nexusd
    } finally {
      Pop-Location
    }
  } else {
    if (-not $Repo) {
      try {
        $origin = git -C $Root remote get-url origin 2>$null
        if ($origin -match 'github\.com[:/](.+?)(\.git)?$') { $Repo = $matches[1] }
      } catch { }
    }
    if (-not $Repo) {
      throw "No hay binario en el paquete y faltan Go/Node. Descargá el ZIP de releases o usá -Repo aceroraas/nexus-planner."
    }
    $arch = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "x64" }
    $asset = "nexus-planner-windows-$arch.zip"
    $base = if ($env:NEXUS_BASE_URL) { $env:NEXUS_BASE_URL } else { "https://github.com/$Repo/releases" }
    $url = if ($Version -eq "latest") { "$base/latest/download/$asset" } else { "$base/download/$Version/$asset" }
    $tmp = Join-Path $env:TEMP ("nexus-" + [guid]::NewGuid().ToString("N"))
    New-Item -ItemType Directory -Force -Path $tmp | Out-Null
    $zip = Join-Path $tmp "nexus.zip"
    Write-Step "descargando $url"
    Invoke-WebRequest -Uri $url -OutFile $zip -UseBasicParsing
    Expand-Archive -Path $zip -DestinationPath $tmp -Force
    $found = Get-ChildItem -Path $tmp -Filter "nexusd.exe" -Recurse | Select-Object -First 1
    if (-not $found) { throw "el paquete de Nexus no contiene nexusd.exe" }
    $SourceExe = $found.FullName
  }
}

Write-Step "instalando el binario en $Exe"
Copy-Item -Force $SourceExe $Exe

# 3. Keep an existing database and vault; seed them from the repo on a dev box.
foreach ($f in @("nexus.db", "master.key")) {
  $src = Join-Path $Root "data\$f"
  $dst = Join-Path $DataDir $f
  if ((Test-Path $src) -and -not (Test-Path $dst)) { Copy-Item -Force $src $dst }
}
$srcSecrets = Join-Path $Root "data\run-secrets"
if ((Test-Path $srcSecrets) -and -not (Test-Path (Join-Path $DataDir "run-secrets"))) {
  Copy-Item -Recurse -Force $srcSecrets (Join-Path $DataDir "run-secrets")
}

$EnvFile = Join-Path $DataDir "nexusd.env"
if (-not (Test-Path $EnvFile)) {
  $chars = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
  $pass = -join (1..28 | ForEach-Object { $chars[(Get-Random -Maximum $chars.Length)] })
  @(
    "NEXUS_ADDR=0.0.0.0:8080",
    "NEXUS_DATA_DIR=$DataDir",
    "NEXUS_OPENCODE_PORT=4098",
    "NEXUS_OPENCODE_BIN=$opencodePath",
    "NEXUS_AUTH_USER=nexus",
    "NEXUS_AUTH_PASSWORD=$pass",
    "NEXUS_LOG_LEVEL=info"
  ) | Set-Content -Encoding UTF8 $EnvFile
} else {
  $content = Get-Content $EnvFile
  $line = $content | Where-Object { $_ -match '^NEXUS_AUTH_PASSWORD=' } | Select-Object -First 1
  $pass = if ($line) { $line.Substring("NEXUS_AUTH_PASSWORD=".Length) } else { "" }
  $ocLine = $content | Where-Object { $_ -match '^NEXUS_OPENCODE_BIN=' } | Select-Object -First 1
  if ($ocLine) {
    $configured = $ocLine.Substring("NEXUS_OPENCODE_BIN=".Length)
    if (-not (Test-Path $configured)) {
      $content = $content -replace '^NEXUS_OPENCODE_BIN=.*$', "NEXUS_OPENCODE_BIN=$opencodePath"
      Set-Content -Encoding UTF8 $EnvFile $content
    }
  } else {
    Add-Content -Encoding UTF8 $EnvFile "NEXUS_OPENCODE_BIN=$opencodePath"
  }
}
$authLine = Get-Content $EnvFile | Where-Object { $_ -match '^NEXUS_AUTH_USER=' } | Select-Object -First 1
$authUser = if ($authLine) { $authLine.Substring("NEXUS_AUTH_USER=".Length) } else { "nexus" }
$addrLine = Get-Content $EnvFile | Where-Object { $_ -match '^NEXUS_ADDR=' } | Select-Object -First 1
$addr = if ($addrLine) { $addrLine.Substring("NEXUS_ADDR=".Length) } else { "0.0.0.0:8080" }
$port = ($addr -split ":")[-1]
if (-not $port) { $port = "8080" }

$RunScript = Join-Path $Install "run-nexusd.ps1"
@"
`$ErrorActionPreference = "Stop"
Get-Content "$EnvFile" | ForEach-Object {
  if (`$_ -match '^\s*([^#=]+)=(.*)$') {
    Set-Item -Path ("Env:" + `$matches[1].Trim()) -Value `$matches[2].Trim()
  }
}
& "$Exe"
"@ | Set-Content -Encoding UTF8 $RunScript

# 4. Service: a scheduled task at logon; no admin rights required.
if (-not $NoService) {
  try {
    $action = New-ScheduledTaskAction -Execute "powershell.exe" -Argument "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$RunScript`""
    $trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
    Register-ScheduledTask -TaskName "NexusPlanner" -Action $action -Trigger $trigger -Description "Nexus Planner daemon" -Force | Out-Null
    Start-ScheduledTask -TaskName "NexusPlanner"
    Write-Step "tarea NexusPlanner registrada al iniciar sesión"
  } catch {
    Write-Note "no se pudo registrar la tarea automática: $($_.Exception.Message)"
    Start-Process -FilePath "powershell.exe" -ArgumentList "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$RunScript`"" -WindowStyle Hidden
  }
} else {
  Write-Step "-NoService: no se registra la tarea"
  Start-Process -FilePath "powershell.exe" -ArgumentList "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$RunScript`"" -WindowStyle Hidden
}

# 5. Health check.
$ready = $false
for ($i = 0; $i -lt 20; $i++) {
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
if ($ready) {
  Write-Host "Nexus Planner instalado y respondiendo."
} else {
  Write-Host "Nexus Planner instalado. El daemon todavía no responde; revisá el log."
}
Write-Host "  UI:       http://${ip}:$port"
Write-Host "  Local:    http://127.0.0.1:$port"
$shownPass = if ($pass) { $pass } else { "ver $EnvFile" }
Write-Host "  Usuario:  $authUser"
Write-Host "  Password: $shownPass"
Write-Host "  Datos:    $DataDir"
Write-Host "  Arranque: powershell -ExecutionPolicy Bypass -File `"$RunScript`""
Write-Host ""
Write-Host "Abrí la UI: el asistente te hace el tour de primeros pasos."
Write-Host "Si Windows Firewall bloquea $port, permitilo en la red privada o ZeroTier."
