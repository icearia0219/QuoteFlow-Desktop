# Build a clean local distribution without workspace data, model keys, or the Go SDK.
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
  $files = @(& "$PSScriptRoot/scripts/notices-web-files.ps1")
  $files += @(Get-ChildItem -LiteralPath 'web/dist/assets' -File |
    Where-Object { $_.Name -cmatch '^[a-zA-Z0-9_-]+-[a-zA-Z0-9_-]{8}\.(?:js|css)$' } |
    ForEach-Object { "web/dist/assets/$($_.Name)" })
  if(-not ($files -match '^web/dist/assets/.+\.js$')) { throw 'Build the web client first' }
  foreach($path in $files) {
    if(-not (Test-Path -LiteralPath $path -PathType Leaf)) { throw "Missing $path in distribution inputs" }
  }
  New-Item -ItemType Directory -Force -Path release | Out-Null
  $zipPath = Join-Path $PSScriptRoot 'release/QuoteFlow-Windows-x64.zip'
  $file = [IO.File]::Open($zipPath, [IO.FileMode]::Create)
  try {
    $zip = [IO.Compression.ZipArchive]::new($file,[IO.Compression.ZipArchiveMode]::Create)
    try {
      foreach ($f in $files){
        $source = (Resolve-Path -LiteralPath $f).Path
        $name = 'QuoteFlow/' + $f.Replace('\','/')
        [IO.Compression.ZipFileExtensions]::CreateEntryFromFile($zip,$source,$name) | Out-Null
      }
    } finally { $zip.Dispose() }
  } finally { $file.Dispose() }
  $digest = (Get-FileHash -LiteralPath $zipPath -Algorithm SHA256).Hash.ToLowerInvariant()
  Set-Content -LiteralPath ($zipPath + '.sha256') -Value ($digest + '  ' + [IO.Path]::GetFileName($zipPath)) -Encoding ascii
  Get-Item -LiteralPath $zipPath | Select-Object Name,Length
} finally { Pop-Location }
