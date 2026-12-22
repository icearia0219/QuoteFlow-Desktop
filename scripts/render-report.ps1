# PowerShell 7. Render a portable report from the audit and the offline evaluation artifact.
$ErrorActionPreference = 'Stop'
$docs = Join-Path $PSScriptRoot '../docs'
$article = (ConvertFrom-Markdown -Path (Join-Path $docs 'QuoteFlow-源码审计.md')).Html
$report = Get-Content -Raw -Encoding utf8 -LiteralPath (Join-Path $docs 'evaluation-v3.json') | ConvertFrom-Json
$data = ConvertTo-Json -InputObject $report -Depth 12 -Compress -EscapeHandling EscapeHtml
$paired = Get-Content -Raw -Encoding utf8 -LiteralPath (Join-Path $docs 'comparison-v4.json') | ConvertFrom-Json
if ($paired.mode -ne 'scripted' -or $paired.cases.Count -ne 8) {throw 'Use eight simulated cases in the public report'}
$pairs = ConvertTo-Json -InputObject $paired -Depth 18 -Compress -EscapeHandling EscapeHtml
$template = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'report-template.html') -Encoding utf8 -Raw
$html = $template.Replace('<!--article-->',$article).Replace('<!--dataset-->',$data).Replace('<!--paired-->',$pairs)
Set-Content -LiteralPath (Join-Path $docs 'QuoteFlow-源码审计.html') -Encoding utf8 -Value $html
