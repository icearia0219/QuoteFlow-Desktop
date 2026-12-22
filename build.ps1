$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
  if (Test-Path -LiteralPath '.tools/go/bin/go.exe') {
    $env:Path = "$PSScriptRoot\.tools\go\bin;$env:Path"
    $env:GOPATH = "$PSScriptRoot\.tools\gopath"
    $env:GOCACHE = "$PSScriptRoot\.tools\cache"
  }
  $env:npm_config_cache = "$PSScriptRoot\.tools\npm"
  npm.cmd ci --prefix web --no-audit --no-fund
  if ($LASTEXITCODE) { throw 'npm ci failed' }
  npm.cmd run build --prefix web
  if ($LASTEXITCODE) { throw 'Frontend build failed' }
  go test -tags=nomsgpack -count=1 ./...
  if ($LASTEXITCODE) { throw 'Go tests failed' }
  go vet -tags=nomsgpack ./...
  if ($LASTEXITCODE) { throw 'go vet failed' }
  go build -tags=nomsgpack -buildvcs=false -trimpath -ldflags="-s -w" -o QuoteFlow.exe .
  if ($LASTEXITCODE) { throw 'Stop running instances of QuoteFlow before rebuilding.' }
} finally { Pop-Location }
