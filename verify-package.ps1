# Run the application from a fresh extraction, with throwaway data and no model credentials.
# The checksum detects mismatches with the locally built artifact. It is not a signature.
$ErrorActionPreference = 'Stop'
if ($env:QF_BASELINE) { throw 'Clear QF_BASELINE before verifying a release. Customer assertions must be enabled.' }
Push-Location $PSScriptRoot
$oldRoot = $env:QF_SMOKE_ROOT
$oldBinary = $env:QF_SMOKE_BINARY
try {
  $file = (Resolve-Path -LiteralPath 'release/QuoteFlow-Windows-x64.zip').Path
  $expected = ((Get-Content -LiteralPath ($file + '.sha256') -Raw) -split '\s+')[0]
  if ((Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash -ne $expected) {throw 'Package checksum mismatch'}
  $zip = [IO.Compression.ZipFile]::OpenRead($file)
  try {
    $files = @(& "$PSScriptRoot/scripts/notices-web-files.ps1")
    $reviewed = @(
      'LICENSE','docs/Assets.md','docs/ThirdPartyNotices.txt','docs/QuoteFlow-demo-0.34.mp4',
      'docs/QuoteFlow-workspace.png',
      'docs/QuoteFlow-agent.gif','docs/Demo-0.34.md','docs/Upgrade.md','docs/Usage.md','docs/Mail-check.md',
      'docs/Inbox-0.34.png','docs/Revision-0.34.png','docs/Order-0.34.png','docs/Workspace-mail.md',
      'docs/sample-inquiry.eml','docs/sample-reply.eml'
    )
    $seen = [Collections.Generic.HashSet[string]]::new([StringComparer]::OrdinalIgnoreCase)
    foreach ($entry in $zip.Entries) {
      $name = $entry.FullName
      if (-not $seen.Add($name) -or $entry.Length -le 0) { throw 'Duplicate or empty file in release package' }
      if ($name -cmatch '^QuoteFlow/web/dist/assets/[a-zA-Z0-9_-]+-[a-zA-Z0-9_-]{8}\.(?:js|css)$') { continue }
      if (-not $name.StartsWith('QuoteFlow/', [StringComparison]::Ordinal) -or $name.Substring('QuoteFlow/'.Length) -cnotin $files) { throw 'Unexpected file in release package' }
    }
    foreach ($required in $files) {
      if (-not $zip.GetEntry("QuoteFlow/$required")) { throw "Missing $required in release package" }
    }
  } finally {$zip.Dispose()}
  $release = (Resolve-Path -LiteralPath release).Path
  $extract = Join-Path $release ('verify-' + [guid]::NewGuid().ToString('N'))
  New-Item -ItemType Directory -Path $extract -ErrorAction Stop | Out-Null
  try {
    [IO.Compression.ZipFile]::ExtractToDirectory($file, $extract)
    $env:QF_SMOKE_ROOT = Join-Path $extract 'QuoteFlow'
    foreach ($path in $reviewed) {
      if ((Get-FileHash -LiteralPath (Join-Path $env:QF_SMOKE_ROOT $path)).Hash -ne (Get-FileHash -LiteralPath $path).Hash) {
        throw "Packaged file differs from source: $path"
      }
    }
    Write-Output 'PASS  Web distribution licenses, docs, launchers, example reply and demo'
    $env:QF_SMOKE_BINARY = Join-Path $env:QF_SMOKE_ROOT 'QuoteFlow.exe'
    node web/customer-regression.mjs
    if ($LASTEXITCODE) {throw 'Packaged customer regression failed'}
    node web/smoke.mjs
    if ($LASTEXITCODE) {throw 'Packaged browser regression failed'}
    node web/order-smoke.mjs
    if ($LASTEXITCODE) {throw 'Packaged order regression failed'}
    node web/inbox-smoke.mjs
    if ($LASTEXITCODE) {throw 'Packaged inbox-smoke failed'}
    node web/manual-entry-smoke.mjs
    if ($LASTEXITCODE) {throw 'Packaged manual-entry-smoke failed'}
    node web/mail-smoke.mjs
    if ($LASTEXITCODE) {throw 'Packaged mail-smoke failed'}
    node web/stock-smoke.mjs
    if ($LASTEXITCODE) {throw 'Packaged stock-smoke failed'}
    node web/receivables-smoke.mjs
    if ($LASTEXITCODE) {throw 'Packaged receivables-smoke failed'}
    node web/agenda-smoke.mjs
    if ($LASTEXITCODE) {throw 'Packaged agenda-smoke failed'}
    node web/board-smoke.mjs
    if ($LASTEXITCODE) {throw 'Packaged board-smoke failed'}
    node web/chat-smoke.mjs
    if ($LASTEXITCODE) {throw 'Packaged chat-smoke failed'}
    node web/channels-smoke.mjs
    if ($LASTEXITCODE) {throw 'Packaged channel checks failed'}
    node web/reminders-smoke.mjs
    if ($LASTEXITCODE) {throw 'Packaged reminder checks failed'}
    node web/wechat-lab-smoke.mjs
    if ($LASTEXITCODE) {throw 'Packaged WeChat practice failed'}
    node web/journey-smoke.mjs
    if ($LASTEXITCODE) {throw 'Packaged journey-smoke failed'}
    node web/trace-regression.mjs
    if ($LASTEXITCODE) {throw 'Packaged trace and recovery regression failed'}
    Write-Output "Packaged browser checks passed for SHA256 $expected"
  } finally {
    $target = (Resolve-Path -LiteralPath $extract).Path
    if ((Split-Path -Parent $target) -ne $release -or (Split-Path -Leaf $target) -notmatch '^verify-[0-9a-f]{32}$') {throw 'Unexpected extraction directory'}
    Remove-Item -LiteralPath $target -Recurse -Force
  }
} finally {
  $env:QF_SMOKE_BINARY = $oldBinary
  $env:QF_SMOKE_ROOT = $oldRoot
  Pop-Location
}
