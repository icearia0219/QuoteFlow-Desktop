# Validate the exact ZIP, then run an isolated packaged process after extraction.
$ErrorActionPreference='Stop'
if ($env:QF_BASELINE) { throw 'Clear QF_BASELINE before verifying a release. Customer assertions must be enabled.' }
Push-Location $PSScriptRoot
$oldExe=$env:QF_DESKTOP_EXE
$oldRoot=$env:QF_SMOKE_ROOT
$oldBinary=$env:QF_SMOKE_BINARY
try {
  $version=(Get-Content -LiteralPath desktop/package.json -Raw|ConvertFrom-Json).version
  if ($version -notmatch '^\d+\.\d+\.\d+$') {throw 'Invalid version'}
  $release=(Resolve-Path -LiteralPath release).Path
  $zip=Join-Path $release "QuoteFlow-Desktop-$version-x64.zip"
  $expected=((Get-Content -LiteralPath ($zip+'.sha256') -Raw) -split '\s+')[0]
  if ((Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash -ne $expected) {throw 'Desktop package checksum mismatch'}
  $archive=[IO.Compression.ZipFile]::OpenRead($zip)
  try {
    $names=$archive.Entries.FullName
    foreach ($file in 'QuoteFlow.exe','resources/app.asar','resources/runtime/quoteflow-runtime.exe','resources/runtime/web/dist/index.html','LICENSE.txt','ThirdPartyNotices.txt','LICENSE.electron.txt','LICENSES.chromium.html') {
      if($file -notin $names -or $archive.GetEntry($file).Length -le 0){throw "Missing or empty $file"}
    }
    foreach($name in $names){
      if($name -match '(^|/)(\.\.|data|\.env[^/]*|node_modules|workspace|logs|\.git)(/|$)|\.(log|jsonl|pem|key)$|\.accounts\.json$|^resources/runtime/(?!quoteflow-runtime\.exe$|web/dist/(?:index\.html|logo\.svg|assets/[^/]+\.(?:js|css))$)') {
        throw "Unexpected desktop package entry $name"
      }
    }
  } finally {$archive.Dispose()}
  $dir=Join-Path $release ('check-desktop-'+[guid]::NewGuid().ToString('N'))
  New-Item -ItemType Directory -Path $dir -ErrorAction Stop|Out-Null
  try {
    [IO.Compression.ZipFile]::ExtractToDirectory($zip,$dir)
    $notices=@{
      'LICENSE.txt'='LICENSE'
      'ThirdPartyNotices.txt'='docs/ThirdPartyNotices.txt'
      'LICENSE.electron.txt'='desktop/node_modules/electron/dist/LICENSE'
      'LICENSES.chromium.html'='desktop/node_modules/electron/dist/LICENSES.chromium.html'
    }
    foreach($name in $notices.Keys){
      if((Get-FileHash -LiteralPath (Join-Path $dir $name)).Hash -ne (Get-FileHash -LiteralPath $notices[$name]).Hash){
        throw "Packaged notices differ from build inputs: $name"
      }
    }
    Write-Output 'PASS  Desktop MIT, third-party, Electron and Chromium notices'
    $env:QF_DESKTOP_EXE=Join-Path $dir 'QuoteFlow.exe'
    node desktop/smoke.cjs
    if($LASTEXITCODE){throw 'Packaged Electron check failed'}
    $env:QF_SMOKE_ROOT=Join-Path $dir 'resources/runtime'
    $env:QF_SMOKE_BINARY=Join-Path $env:QF_SMOKE_ROOT 'quoteflow-runtime.exe'
    foreach ($file in 'personal-smoke','backup-smoke','model-picker-smoke','memory-decisions-smoke','mail-thread-smoke','followup-smoke','model-settings-smoke','desk-model-smoke','memory-origin-smoke','desk-changes-smoke','customer-directory-smoke','workbench-smoke','desk-list-smoke','desk-quote-smoke','desk-guard-smoke','memory-smoke','options-smoke','customer-regression','smoke','order-smoke','inbox-smoke','manual-entry-smoke','mail-smoke','stock-smoke','receivables-smoke','agenda-smoke','board-smoke','chat-smoke','channels-smoke','reminders-smoke','wechat-lab-smoke','journey-smoke','trace-regression') {
      node "web/$file.mjs"
      if($LASTEXITCODE){throw "Packaged runtime test failed in $file"}
    }
    Write-Output "Desktop ZIP passed for SHA256 $expected"
  } finally {
    $target=(Resolve-Path -LiteralPath $dir).Path
    if((Split-Path -Parent $target) -ne $release -or (Split-Path -Leaf $target) -notmatch '^check-desktop-[a-f0-9]{32}$'){throw 'Unexpected extraction target'}
    Remove-Item -LiteralPath $target -Recurse -Force
  }
} finally {
  $env:QF_DESKTOP_EXE=$oldExe
  $env:QF_SMOKE_ROOT=$oldRoot
  $env:QF_SMOKE_BINARY=$oldBinary
  Pop-Location
}
