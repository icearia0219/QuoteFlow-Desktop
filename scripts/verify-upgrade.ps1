# PowerShell 7, Windows x64. Check the binaries inside locally built installers.
# Never invoke an installer or change installed software on this computer.
param(
  [string[]] $Versions = @('0.32.0', '0.33.0', '0.34.0'),
  [string] $SevenZip = "$env:ProgramFiles\7-Zip\7z.exe"
)
$ErrorActionPreference = 'Stop'
if (-not $IsWindows -or $PSVersionTable.PSVersion.Major -lt 7) { throw 'Use PowerShell 7 on Windows' }
if (-not (Test-Path -LiteralPath $SevenZip -PathType Leaf)) { throw 'Specify the full path of 7z.exe using -SevenZip' }
if ($Versions.Count -lt 2) { throw 'At least two versions required' }
$previous = [version]'0.0.0'
foreach ($v in $Versions) {
  if ($v -notmatch '^\d+\.\d+\.\d+$' -or [version]$v -le $previous) { throw 'Use distinct ascending versions' }
  $previous = [version]$v
}
$release = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../release')).Path
function Get-VerifiedRelease([string]$fileName) {
  $file = Join-Path $release $fileName
  $sidecar = Get-Content -LiteralPath "$file.sha256" -Raw
  $expected = ($sidecar -split '\s+')[0]
  if ($expected -notmatch '^[0-9a-f]{64}$' -or (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash -ne $expected) {
    throw "Digest mismatch for $fileName"
  }
  return $file
}
function Expand-VerifiedPayload([string]$version, [string]$folder) {
  $setup = Get-VerifiedRelease "QuoteFlow-Setup-$version-x64.exe"
  $zip = Get-VerifiedRelease "QuoteFlow-Desktop-$version-x64.zip"
  $app = Join-Path $folder 'app'
  $payload = Join-Path $folder 'app-64.7z'
  & $SevenZip e -y -bso0 -bsp0 "-o$folder" $setup '$PLUGINSDIR\app-64.7z'
  if ($LASTEXITCODE -or !(Test-Path -LiteralPath $payload -PathType Leaf)) { throw "Cannot extract NSIS payload $version" }
  & $SevenZip x -y -bso0 -bsp0 "-o$app" $payload
  if ($LASTEXITCODE) { throw "Cannot unpack NSIS payload $version" }
  # Compare every file before launching anything. Reject unexpected payload files too.
  $actual = [Collections.Generic.Dictionary[string,string]]::new([StringComparer]::Ordinal)
  foreach ($item in (Get-ChildItem -LiteralPath $app -Recurse -Force)) {
    if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Unexpected link' }
    if (!$item.PSIsContainer) {
      $name = [IO.Path]::GetRelativePath($app,$item.FullName).Replace('\','/')
      $actual.Add($name,$item.FullName)
    }
  }
  $count = $actual.Count
  foreach ($required in 'QuoteFlow.exe','resources/app.asar','resources/runtime/quoteflow-runtime.exe','resources/runtime/web/dist/index.html') {
    if (!$actual.ContainsKey($required)) {throw "Incomplete installation $version"}
  }
  $archive = [IO.Compression.ZipFile]::OpenRead($zip)
  try {
    foreach ($entry in $archive.Entries) {
      if (!$entry.Name) { continue }
      $name = $entry.FullName.Replace('\','/')
      if (!$actual.ContainsKey($name)) { throw "Missing payload file $name" }
      $stream = $entry.Open()
      try { $hash = [Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($stream)) }
      finally { $stream.Dispose() }
      if ($hash -ne (Get-FileHash -LiteralPath $actual[$name] -Algorithm SHA256).Hash) { throw "Payload mismatch $name" }
      [void]$actual.Remove($name)
    }
    if ($actual.Count) { throw 'Unexpected files in the installer' }
  } finally { $archive.Dispose() }
  Write-Output "PASS $version installer payload matches portable ZIP ($count files)"
}

$tempRoot = (Resolve-Path -LiteralPath ([IO.Path]::GetTempPath())).Path.TrimEnd('\')
$scratch = Join-Path $tempRoot ('qf-upgrade-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $scratch | Out-Null
try {
  foreach ($version in $Versions) {
    Expand-VerifiedPayload $version (Join-Path $scratch $version)
  }
  node (Join-Path $PSScriptRoot 'verify-upgrade.cjs') $scratch @Versions
  if ($LASTEXITCODE) { throw 'Desktop upgrade smoke failed' }
} finally {
  $target = (Resolve-Path -LiteralPath $scratch).Path
  if ((Split-Path -Parent $target) -ne $tempRoot -or (Split-Path -Leaf $target) -notmatch '^qf-upgrade-[0-9a-f]{32}$' -or
      (Get-Item -LiteralPath $target).LinkType) { throw 'Unexpected upgrade test path' }
  Remove-Item -LiteralPath $target -Recurse -Force
}
