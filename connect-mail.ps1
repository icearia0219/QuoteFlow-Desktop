#Requires -Version 5.1
[CmdletBinding()]
param([switch] $Desktop)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Assert-QuoteFlowMailPort {
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 8787)
    try {
        $listener.ExclusiveAddressUse = $true
        $listener.Start()
    } catch {
        throw '无法使用本机 8787 端口。请先关闭原有服务并确认端口可用，再重新运行向导。'
    } finally {
        $listener.Stop()
    }
}

function New-QuoteFlowMailLaunch {
    $info = [Diagnostics.ProcessStartInfo]::new()
    $info.UseShellExecute = $false
    $info.WorkingDirectory = $PSScriptRoot
    $info.FileName = Join-Path $PSScriptRoot 'QuoteFlow.exe'

    if ($Desktop) {
        $manifest = Join-Path $PSScriptRoot 'desktop\package.json'
        if (Test-Path -LiteralPath $manifest -PathType Leaf) {
            $version = (Get-Content -LiteralPath $manifest -Raw | ConvertFrom-Json).version
            if ($version -isnot [string] -or $version -cnotmatch '\A[0-9]+\.[0-9]+\.[0-9]+\z') {
                throw 'desktop/package.json 中的版本号无效。'
            }
            $info.WorkingDirectory = Join-Path $PSScriptRoot "release\验收-$version\app"
        } else {
            $info.WorkingDirectory = Join-Path $PSScriptRoot 'app'
            $version = $null
        }
        $info.FileName = Join-Path $info.WorkingDirectory 'QuoteFlow.exe'
        if (-not (Test-Path -LiteralPath $info.FileName -PathType Leaf)) {
            throw '未找到桌面验收版。请先准备当前版本，或将脚本放在已解压的验收目录中，与 app 目录同级。'
        }
        # Reject an unbranded Electron binary before deriving the acceptance profile.
        $product = (Get-Item -LiteralPath $info.FileName).VersionInfo
        if ($product.ProductName -cne 'QuoteFlow' -or
            $product.FileVersion -cnotmatch '\A([0-9]+\.[0-9]+\.[0-9]+)(?:\.0)?\z' -or
            ($version -and $version -cne $Matches[1])) {
            throw '无法确认桌面验收版的版本。请检查桌面包是否完整且与源代码版本一致。'
        }
        $version = $Matches[1]
        $local = [Environment]::GetFolderPath([Environment+SpecialFolder]::LocalApplicationData)
        if (-not [IO.Path]::IsPathRooted($local) -or $local -match '["\r\n]') { throw '找不到本机应用数据目录。' }
        $info.Arguments = '"--user-data-dir=' + (Join-Path $local "QuoteFlow-Acceptance\$version") + '"'
    } elseif (-not (Test-Path -LiteralPath $info.FileName -PathType Leaf)) {
        throw '当前目录缺少网页版 QuoteFlow.exe。请先构建网页版，或使用 -Desktop 启动桌面验收版。'
    }

    $running = Get-Process -Name QuoteFlow -ErrorAction SilentlyContinue |
        Where-Object { $_.Path -eq $info.FileName }
    if ($running) { throw '此版本的 QuoteFlow 仍在运行。请完全退出后重试，向导不会结束已有进程。' }
    if (-not $Desktop) { Assert-QuoteFlowMailPort }

    # Inherit only basic OS settings. Never inherit deployment, model, Node or other channel overrides.
    $info.Environment.Clear()
    foreach ($name in 'SystemRoot','WINDIR','PATH','TEMP','TMP','USERPROFILE','APPDATA','LOCALAPPDATA',
                      'PROGRAMDATA','HOMEDRIVE','HOMEPATH','SystemDrive','ComSpec','PATHEXT','USERNAME',
                      'USERDOMAIN','OS','PROCESSOR_ARCHITECTURE','NUMBER_OF_PROCESSORS') {
        $value = [Environment]::GetEnvironmentVariable($name)
        if ($value) { $info.Environment[$name] = $value }
    }
    if (-not $Desktop) {
        $info.Environment['QUOTEFLOW_PORT'] = '8787'
        $info.Environment['QUOTEFLOW_DATA'] = 'data\workspace.json'
    }
    return $info
}

function Start-QuoteFlowWithMail {
    if ([Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT) { throw '请在 Windows 中使用此向导。' }
    Write-Host '请先登录个人账号或团队管理员账号，在「消息中心 → 渠道接入」复制工作区 ID（团队版为团队 ID），然后完全退出该实例。'
    Write-Host '仅为本次启动配置邮箱。请使用专用测试邮箱，切勿输入网页登录密码。'
    $info = New-QuoteFlowMailLaunch
    if ($Desktop) {
        Write-Host '目标为桌面验收版，使用该版本独立的验收数据。'
    } else {
        Write-Host '目标为本机网页版，使用脚本目录下的 data\workspace.json。演示数据不可绑定邮箱，请另行注册个人账号。'
    }

    switch -CaseSensitive (Read-Host '输入 1 选择 QQ 个人邮箱，输入 2 选择腾讯企业邮（境内）') {
        '1' { $imap = 'imap.qq.com:993'; $smtp = 'smtp.qq.com:465' }
        '2' { $imap = 'imap.exmail.qq.com:993'; $smtp = 'smtp.exmail.qq.com:465' }
        default { throw '邮箱类型无效。仅支持 1 或 2。' }
    }
    $team = (Read-Host '工作区 ID').Trim()
    if ($team -cnotmatch '\A(?:legacy|team[0-9a-f]{16})\z') {
        throw '工作区 ID 无效。请使用渠道接入页复制的工作区 ID。'
    }
    $address = (Read-Host '完整收发邮箱地址').Trim()
    if ($address.Length -gt 254 -or $address.Contains('..') -or
        $address -cnotmatch '\A(?!\.)(?![^@]*\.@)[A-Za-z0-9.!#$%&''*+/=?^_`{|}~-]{1,64}@(?:[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)+[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?\z') {
        throw '请填写一个完整的英文邮箱地址，不要包含显示名或空格。'
    }
    if (($imap -eq 'imap.qq.com:993') -ne $address.EndsWith('@qq.com', [StringComparison]::OrdinalIgnoreCase)) {
        throw '请为 @qq.com 地址选择 QQ 个人邮箱，为腾讯企业邮选择对应的企业邮箱地址。'
    }

    $info.Environment['QUOTEFLOW_CHANNEL_TEAM'] = $team
    $info.Environment['QUOTEFLOW_MAIL_ADDRESS'] = $address
    $info.Environment['QUOTEFLOW_MAIL_USERNAME'] = $address
    $info.Environment['QUOTEFLOW_MAIL_IMAP'] = $imap
    $info.Environment['QUOTEFLOW_MAIL_SMTP'] = $smtp

    $code = Read-Host '邮箱客户端授权码或客户端专用密码（隐藏输入）' -AsSecureString
    $ptr = [IntPtr]::Zero
    try {
        $ptr = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($code)
        $info.Environment['QUOTEFLOW_MAIL_PASSWORD'] = [Runtime.InteropServices.Marshal]::PtrToStringBSTR($ptr)
        # Avoid -match here since PowerShell's automatic $Matches would retain the code.
        if (-not [regex]::IsMatch($info.Environment['QUOTEFLOW_MAIL_PASSWORD'], '\A[!-~]{1,256}\z')) {
            throw '授权码为空、过长或含有空白等不支持的字符。请检查后重新运行。'
        }
        try {
            $process = [Diagnostics.Process]::Start($info)
        } catch {
            throw 'QuoteFlow 启动失败。请检查安装目录和运行权限。'
        }
    } finally {
        $info.Environment.Clear()
        if ($ptr -ne [IntPtr]::Zero) { [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($ptr) }
        $code.Dispose()
    }

    if (-not $process) { throw 'QuoteFlow 未能启动。请检查运行权限。' }
    try {
        if ($process.WaitForExit(500)) { throw '程序提前退出。请确认已关闭原实例并检查工作区。' }
        if (-not $Desktop) { Write-Host '请在本机打开 http://127.0.0.1:8787/ ，保持此窗口开启。' }
        Write-Host '请登录对应个人账号或团队管理员账号，在「渠道接入」中手动同步邮箱。启动成功并不表示邮箱认证成功。'
        if (-not $Desktop) { $process.WaitForExit() }
        if ($process.HasExited -and $process.ExitCode -ne 0) { throw 'QuoteFlow 已异常退出，请检查本地服务日志。' }
    } finally {
        $process.Dispose()
    }
}

if ($MyInvocation.InvocationName -ne '.') { Start-QuoteFlowWithMail }
