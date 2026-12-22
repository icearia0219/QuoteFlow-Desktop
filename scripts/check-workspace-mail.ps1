# Windows only. Credentials never pass through PowerShell or a command argument.
# Run interactively. No private account data is written to the progress file.
[CmdletBinding()]
param([switch] $BuildOnly, [switch] $ResumeInquiry)
$ErrorActionPreference='Stop'
if (-not $IsWindows -or $PSVersionTable.PSVersion.Major -lt 7) { throw 'Use PowerShell 7 on Windows.' }
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
Push-Location $root
$oldPath=$env:Path; $oldGoPath=$env:GOPATH; $oldCache=$env:GOCACHE
try {
  if (Test-Path -LiteralPath '.tools/go/bin/go.exe') {
    $env:Path = "$root\.tools\go\bin;$env:Path"
    $env:GOPATH = "$root\.tools\gopath"
    $env:GOCACHE = "$root\.tools\cache"
  }
  $dir = Join-Path $root '.tools/qq-trials'
  New-Item -ItemType Directory -Force -Path $dir | Out-Null
  $exe = Join-Path $dir ('workspace-' + [guid]::NewGuid().ToString('N') + '.exe')
  go test -c -trimpath -buildvcs=false '-tags=nomsgpack,qfmailqa' -o $exe .
  if ($LASTEXITCODE) { throw 'Cannot build workspace mail trial.' }
  if ($BuildOnly) { $exe; return }
  $options = @('-test.run=^TestQQWorkspaceLive$', '-test.count=1', '-test.timeout=0')
  if ($ResumeInquiry) { $options += '-qq-resume' }
  & $exe @options
  $rc = $LASTEXITCODE
  Write-Output ('Progress file: ' + $exe + '.steps')
  if ($rc) { throw 'Check the trial result. Do not resend automatically.' }
} finally {
  Pop-Location
  $env:Path=$oldPath; $env:GOPATH=$oldGoPath; $env:GOCACHE=$oldCache
}
