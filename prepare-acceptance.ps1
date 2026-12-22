# Prepare a separate, offline user trial without writing to the normal profile.
param([switch]$WithMailCheck)
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
  $version = (Get-Content -LiteralPath desktop/package.json -Raw | ConvertFrom-Json).version
  if ($version -notmatch '^\d+\.\d+\.\d+$') { throw 'Invalid version' }
  if (-not (Select-String -LiteralPath 'docs/Acceptance.html' -SimpleMatch "QuoteFlow.acceptance.$version'" -Quiet)) {
    throw 'Update the acceptance checklist for this version first'
  }
  $release = (Resolve-Path -LiteralPath 'release').Path
  $zip = Join-Path $release "QuoteFlow-Desktop-$version-x64.zip"
  $expected = ((Get-Content -LiteralPath ($zip + '.sha256') -Raw) -split '\s+')[0]
  if ((Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash -ne $expected) { throw 'Desktop ZIP checksum mismatch' }
  $dir = Join-Path $release "验收-$version"
  if (Test-Path -LiteralPath $dir) { throw "Refusing to overwrite $dir. Move it aside before rebuilding." }
  if ($WithMailCheck) {
    $checker = Join-Path $release "qfmailcheck-$version.exe"
    go build -tags=nomsgpack -trimpath -buildvcs=false -o $checker ./cmd/qfmailcheck
    if ($LASTEXITCODE) { throw 'Cannot build the optional mail diagnostic' }
  }
  New-Item -ItemType Directory -Path $dir | Out-Null
  $app = Join-Path $dir 'app'
  [IO.Compression.ZipFile]::ExtractToDirectory($zip, $app)
  foreach ($file in 'QuoteFlow.exe', 'resources/app.asar', 'resources/runtime/quoteflow-runtime.exe', 'resources/runtime/web/dist/index.html') {
    if (-not (Test-Path -LiteralPath (Join-Path $app $file) -PathType Leaf)) { throw "Missing $file" }
  }
  Copy-Item -LiteralPath 'docs/Acceptance.html', 'docs/sample-inquiry.eml', 'docs/sample-reply.eml', 'connect-mail.ps1' -Destination $dir
  # Keep the mail guides together, including when the optional CLI is absent.
  # References to files distributed only with source must not be dead links.
  $guides = @('ConnectMail.md','Mail-check.md','Workspace-mail.md')
  foreach ($guide in $guides) {
    $text = Get-Content -LiteralPath (Join-Path 'docs' $guide) -Raw -Encoding UTF8
    $text = [regex]::Replace($text, '\[([^\]\r\n]+)\]\(([^)\r\n]+)\)', {
      param($match)
      $target = $match.Groups[2].Value.Split('#')[0]
      if (!$target -or $target -match '^https?://' -or $target -in $guides) { return $match.Value }
      return $match.Groups[1].Value + '（见源码包）'
    })
    [IO.File]::WriteAllText((Join-Path $dir $guide), $text)
  }
  $commands = @(
    '@echo off'
    'setlocal DisableDelayedExpansion'
    'if not defined LOCALAPPDATA exit /b 1'
    ('start "" "%~dp0app\QuoteFlow.exe" "--user-data-dir=%LOCALAPPDATA%\QuoteFlow-Acceptance\' + $version + '"')
    ''
  )
  [IO.File]::WriteAllText((Join-Path $dir '启动验收版.cmd'), ($commands -join [Environment]::NewLine), [Text.Encoding]::ASCII)
  # Only offer existing local profiles. The default launcher stays isolated.
  foreach ($prior in '0.34.0','0.33.0','0.32.0','0.31.1','0.31.0','0.26.0') {
    $base = 'QuoteFlow-Acceptance\' + $prior
    if (-not $env:LOCALAPPDATA -or $prior -eq $version) { continue }
    if (-not (Test-Path -LiteralPath (Join-Path $env:LOCALAPPDATA "$base\workspace\workspace.json") -PathType Leaf)) { continue }
    $reuse = @(
      '@echo off'
      'setlocal DisableDelayedExpansion'
      'if not defined LOCALAPPDATA exit /b 1'
      ('set "QF_EXISTING=%LOCALAPPDATA%\' + $base + '"')
      'if not exist "%QF_EXISTING%\workspace\workspace.json" ('
      '  echo Profile not found. Use the standard launcher.'
      '  pause'
      '  exit /b 1'
      ')'
      'start "" "%~dp0app\QuoteFlow.exe" "--user-data-dir=%QF_EXISTING%"'
      ''
    )
    [IO.File]::WriteAllText((Join-Path $dir "沿用${prior}验收资料.cmd"), ($reuse -join [Environment]::NewLine), [Text.Encoding]::ASCII)
  }
  $mail = @(
    '@echo off'
    'setlocal DisableDelayedExpansion'
    '"%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -File "%~dp0connect-mail.ps1" -Desktop'
    'if errorlevel 1 ('
    '  echo Check Windows PowerShell and ConnectMail.md in this folder.'
    '  pause'
    '  exit /b 1'
    ')'
    ''
  )
  [IO.File]::WriteAllText((Join-Path $dir '连接QQ邮箱.cmd'), ($mail -join [Environment]::NewLine), [Text.Encoding]::ASCII)
  if ($WithMailCheck) {
    Copy-Item -LiteralPath $checker -Destination (Join-Path $dir 'qfmailcheck.exe')
    $check = @(
      '@echo off'
      'setlocal DisableDelayedExpansion'
      'title QuoteFlow - QQ Mail'
      'chcp 65001 >nul'
      '"%~dp0qfmailcheck.exe" -provider qq'
      'set "rc=%errorlevel%"'
      'echo.'
      'echo QuoteFlow Mail check code %rc%'
      'pause'
      'exit /b %rc%'
      ''
    )
    [IO.File]::WriteAllText((Join-Path $dir '验证QQ邮箱.cmd'), ($check -join [Environment]::NewLine), [Text.Encoding]::ASCII)
  }
  Get-ChildItem -LiteralPath $dir | Select-Object Name, Length
} finally { Pop-Location }
