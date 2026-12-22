# PowerShell 7 on Windows x64. Use -SkipInstall for an existing lockfile install.
param([switch]$SkipInstall,[switch]$SkipInstaller)
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
$vars = @('Path','GOPATH','GOCACHE','npm_config_cache','electron_config_cache','ELECTRON_BUILDER_CACHE','CSC_IDENTITY_AUTO_DISCOVERY')
$prior = @{}
foreach ($v in $vars) { $prior[$v] = [Environment]::GetEnvironmentVariable($v,'Process') }
function Assert-QuoteFlowExit([string]$Stage) {
  if ($LASTEXITCODE -ne 0) { throw "$Stage failed ($LASTEXITCODE)" }
}
function Write-QuoteFlowHash([string]$Source) {
  $hash = (Get-FileHash -LiteralPath $Source -Algorithm SHA256).Hash.ToLowerInvariant()
  Set-Content -LiteralPath ($Source+'.sha256') -Value ($hash+'  '+[IO.Path]::GetFileName($Source)) -Encoding ascii
}
try {
  if (-not $IsWindows -or $env:PROCESSOR_ARCHITECTURE -ne 'AMD64') { throw 'Use PowerShell 7 on Windows x64' }
  if (Test-Path -LiteralPath '.tools/go/bin/go.exe') {
    $env:Path="$PSScriptRoot\.tools\go\bin;$env:Path"
    $env:GOPATH="$PSScriptRoot\.tools\gopath"
    $env:GOCACHE="$PSScriptRoot\.tools\cache"
  }
  $env:npm_config_cache="$PSScriptRoot\.tools\npm-cache"
  $env:electron_config_cache="$PSScriptRoot\.tools\electron-cache"
  $env:ELECTRON_BUILDER_CACHE="$PSScriptRoot\.tools\builder-cache"
  $env:CSC_IDENTITY_AUTO_DISCOVERY='false'
  $version=(Get-Content -LiteralPath desktop/package.json -Raw | ConvertFrom-Json).version
  if ($version -notmatch '^\d+\.\d+\.\d+$' -or $version -ne (Get-Content -LiteralPath web/package.json -Raw | ConvertFrom-Json).version) {throw 'Invalid app version'}
  if (-not $SkipInstall) {
    foreach($project in 'web','desktop') {
      npm.cmd ci --prefix $project --no-audit --no-fund
      Assert-QuoteFlowExit "Install $project"
    }
  }
  node desktop/node_modules/electron/install.js
  Assert-QuoteFlowExit 'Electron runtime'
  New-Item -ItemType Directory -Force -Path desktop/runtime/web,release | Out-Null
  go test -tags=nomsgpack -count=1 ./...
  Assert-QuoteFlowExit 'Go tests'
  go vet -tags=nomsgpack ./...
  Assert-QuoteFlowExit 'Go vet'
  go build -tags=nomsgpack -buildvcs=false -trimpath -ldflags="-s -w" -o desktop/runtime/quoteflow-runtime.exe .
  Assert-QuoteFlowExit 'Build runtime'
  npm.cmd run build --prefix web -- --outDir ../desktop/runtime/web/dist --emptyOutDir
  Assert-QuoteFlowExit 'Build renderer'
  npm.cmd test --prefix desktop
  Assert-QuoteFlowExit 'Desktop tests'
  npm.cmd run dist --prefix desktop
  Assert-QuoteFlowExit 'Windows app'
  if (-not $SkipInstaller) {
    Push-Location desktop
    try {
      .\node_modules\.bin\electron-builder.cmd --win nsis --x64 --prepackaged dist/win-unpacked --publish never
      Assert-QuoteFlowExit 'NSIS'
    } finally {Pop-Location}
    $setup="QuoteFlow-Setup-$version-x64.exe"
    Copy-Item -LiteralPath "desktop/dist/$setup" -Destination "release/$setup" -Force
    Write-QuoteFlowHash "release/$setup"
  }
  $source=(Resolve-Path -LiteralPath 'desktop/dist/win-unpacked').Path
  $zip=Join-Path $PSScriptRoot "release/QuoteFlow-Desktop-$version-x64.zip"
  $staged=Join-Path $PSScriptRoot ("release/"+[guid]::NewGuid().ToString('N')+'.tmp')
  try {
    [IO.Compression.ZipFile]::CreateFromDirectory($source,$staged,[IO.Compression.CompressionLevel]::Fastest,$false)
    Move-Item -LiteralPath $staged -Destination $zip -Force
  } finally {
    if (Test-Path -LiteralPath $staged) {Remove-Item -LiteralPath $staged}
  }
  Write-QuoteFlowHash $zip
  Get-Item -LiteralPath $zip | Select-Object Name,Length
} finally {
  foreach ($v in $vars) { [Environment]::SetEnvironmentVariable($v,$prior[$v],'Process') }
  Pop-Location
}
