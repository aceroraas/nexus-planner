# Empaqueta Nexus Desktop para Windows con el daemon incluido
# (P0: portable + instalador), espejo de desktop/scripts/package.sh.
#
#   powershell -ExecutionPolicy Bypass -File desktop\scripts\package.ps1
#       [-Version X.Y.Z] [-Out DIR] [-SkipWeb] [-SkipInstaller]
#       [-RequireInstaller]
#
# Compila el web UI (salvo -SkipWeb), compila nexusd.exe del núcleo y lo
# deja, solo durante el build, en desktop\resources\windows-amd64\ para que
# MyGo lo copie junto a "Nexus Desktop.exe" en el portable y el instalador.
# El instalador es el NSIS de MyGo: por usuario en
# %LOCALAPPDATA%\Programs\Nexus Desktop, sin admin, con acceso directo,
# entrada en Configuración > Aplicaciones, registro de nexus:// y
# desinstalador que conserva los datos. En Windows MyGo descarga NSIS solo
# si no está instalado. Artefactos en -Out (default desktop\dist) con
# SHA256SUMS. No sube nada ni toca datos, config de opencode ni keyring.
[CmdletBinding()]
param(
    [string]$Version = "",
    [string]$Out = "",
    [switch]$SkipWeb,
    [switch]$SkipInstaller,
    [switch]$RequireInstaller
)
$ErrorActionPreference = "Stop"

$DesktopDir = Split-Path -Parent $PSScriptRoot
$RootDir = Split-Path -Parent $DesktopDir
if (-not $Out) { $Out = Join-Path $DesktopDir "dist" }
$Go = if ($env:GO) { $env:GO } else { "go" }

function Info($msg) { Write-Host "==> $msg" }
function Die($msg) { Write-Error $msg; exit 1 }

if (-not (Get-Command $Go -ErrorAction SilentlyContinue)) {
    Die "no encontré Go ($Go); instalalo o definí `$env:GO"
}

if (-not $Version) {
    $config = Get-Content (Join-Path $DesktopDir "mygo.json") -Raw | ConvertFrom-Json
    $Version = $config.version
}
$Version = $Version -replace '^v', ''

# 1. Web UI embebida en nexusd (como `make web`).
if ($SkipWeb) {
    Write-Warning "-SkipWeb: nexusd se empaqueta con el web UI que ya haya en internal\webui\dist (en un clone limpio, sin UI)"
} else {
    if (-not (Get-Command npm -ErrorAction SilentlyContinue)) {
        Die "npm no está en PATH y el web UI va embebido en nexusd; instalá Node o usá -SkipWeb"
    }
    Info "compilando el web UI"
    Push-Location (Join-Path $RootDir "web")
    try {
        if (-not (Test-Path node_modules)) { npm ci; if ($LASTEXITCODE) { Die "npm ci falló" } }
        npm run build; if ($LASTEXITCODE) { Die "npm run build falló" }
    } finally { Pop-Location }
    $dist = Join-Path $RootDir "internal\webui\dist"
    New-Item -ItemType Directory -Force $dist | Out-Null
    Copy-Item (Join-Path $RootDir "web\dist\*") $dist -Recurse -Force
}

# 2. nexusd.exe staged como recurso de windows-amd64, solo durante el build.
$resourceDir = Join-Path $DesktopDir "resources\windows-amd64"
$staged = Join-Path $resourceDir "nexusd.exe"
if (Test-Path $staged) {
    Die "$staged ya existe y no lo creé yo; borralo o movelo antes de empaquetar"
}
New-Item -ItemType Directory -Force $resourceDir | Out-Null
try {
    Info "compilando nexusd windows/amd64"
    Push-Location $RootDir
    try {
        $env:CGO_ENABLED = "0"; $env:GOOS = "windows"; $env:GOARCH = "amd64"
        & $Go build -trimpath -ldflags "-s -w -X nexus/internal/version.Version=$Version" -o $staged ./cmd/nexusd
        if ($LASTEXITCODE) { Die "go build de nexusd falló" }
    } finally {
        Pop-Location
        Remove-Item Env:CGO_ENABLED, Env:GOOS, Env:GOARCH -ErrorAction SilentlyContinue
    }

    # 3. Build de MyGo (descarga NSIS en Windows si hace falta).
    $mygoArgs = @("tool", "mygo", "build", "-platform", "windows/amd64", "-version", $Version)
    if ($SkipInstaller) { $mygoArgs += "-skip-installer" }
    Info "mygo build windows/amd64 (versión $Version)"
    Push-Location $DesktopDir
    try {
        & $Go @mygoArgs
        if ($LASTEXITCODE) { Die "mygo build falló" }
    } finally { Pop-Location }
} finally {
    Remove-Item $staged -Force -ErrorAction SilentlyContinue
    if ((Test-Path $resourceDir) -and -not (Get-ChildItem $resourceDir)) {
        Remove-Item $resourceDir -Force
    }
}

# 4. Artefactos: portable .zip + instalador, con SHA256SUMS.
$build = Join-Path $DesktopDir "build\windows-amd64"
foreach ($f in "Nexus Desktop.exe", "nexusd.exe") {
    if (-not (Test-Path (Join-Path $build $f))) {
        Die "falta build\windows-amd64\$f: el build no produjo lo esperado"
    }
}
New-Item -ItemType Directory -Force $Out | Out-Null
$artifacts = @()

$stage = Join-Path ([IO.Path]::GetTempPath()) ("nexus-portable-" + [Guid]::NewGuid())
$portableDir = Join-Path $stage "Nexus Desktop"
New-Item -ItemType Directory -Force $portableDir | Out-Null
try {
    Copy-Item (Join-Path $build "Nexus Desktop.exe"), (Join-Path $build "nexusd.exe"),
        (Join-Path $build "icon.png") $portableDir
    (Get-Content (Join-Path $DesktopDir "packaging\README-PORTABLE.md") -Raw) `
        -replace '\{\{VERSION\}\}', $Version |
        Set-Content (Join-Path $portableDir "README.md") -Encoding utf8
    Copy-Item (Join-Path $RootDir "LICENSE") $portableDir
    $zipName = "nexus-desktop-$Version-windows-amd64-portable.zip"
    Compress-Archive -Path $portableDir -DestinationPath (Join-Path $Out $zipName) -Force
    $artifacts += $zipName
} finally {
    Remove-Item $stage -Recurse -Force -ErrorAction SilentlyContinue
}

$installer = "nexus-desktop-setup-$Version-amd64.exe"
if (Test-Path (Join-Path $build $installer)) {
    Copy-Item (Join-Path $build $installer) (Join-Path $Out $installer) -Force
    $artifacts += $installer
} elseif ($SkipInstaller) {
    Info "instalador salteado por -SkipInstaller"
} elseif ($RequireInstaller) {
    Die "MyGo no generó $installer; revisá la salida de mygo build (NSIS) y reintentá"
} else {
    Write-Warning "sin instalador Windows: revisá la salida de mygo build. El portable .zip sí quedó listo."
}

$lines = foreach ($f in $artifacts) {
    $hash = (Get-FileHash (Join-Path $Out $f) -Algorithm SHA256).Hash.ToLower()
    "$hash  $f"
}
$lines | Set-Content (Join-Path $Out "SHA256SUMS") -Encoding ascii

Info "artefactos en $Out`:"
$artifacts | ForEach-Object { Write-Host "  $_" }
Write-Host "  SHA256SUMS"
