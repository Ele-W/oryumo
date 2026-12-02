# 构建 Windows 桌面与独立后台，发布包不包含开发数据、用户凭据或测试账户。
$ErrorActionPreference = 'Stop'
$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$desktopRoot = Join-Path $repoRoot 'apps/desktop'
$backendRoot = Join-Path $repoRoot 'v2'
$outputRoot = Join-Path $backendRoot 'bin/desktop-windows'
if ($env:OS -ne 'Windows_NT') { throw '本构建脚本当前只支持 Windows。' }

# 优先使用系统 Go；当前工作区可使用已校验的独立开发工具链。
$goCommand = Get-Command go -ErrorAction SilentlyContinue
$goExecutable = if ($goCommand) { $goCommand.Source } else { Join-Path $repoRoot '.tools/go/bin/go.exe' }
if (-not (Test-Path -LiteralPath $goExecutable)) { throw '请先安装 Go 1.26 或更新版本。' }
Push-Location $desktopRoot
try {
    if (-not (Test-Path -LiteralPath (Join-Path $desktopRoot 'node_modules'))) {
        npm ci
        if ($LASTEXITCODE -ne 0) { throw '桌面依赖安装失败。' }
    }
    npm run build
    if ($LASTEXITCODE -ne 0) { throw '桌面前端构建失败。' }
} finally { Pop-Location }

# 两个程序放在同一个发布目录，窗口只允许启动固定名称的同目录 Agent。
New-Item -ItemType Directory -Force -Path $outputRoot | Out-Null
Push-Location $backendRoot
try {
    & $goExecutable build -trimpath -tags production -ldflags '-s -w -H windowsgui' -o (Join-Path $outputRoot 'oryumo-desktop.exe') ./cmd/oryumo-desktop
    if ($LASTEXITCODE -ne 0) { throw 'Windows 桌面构建失败。' }
    & $goExecutable build -trimpath -ldflags '-s -w' -o (Join-Path $outputRoot 'oryumo-agent.exe') ./cmd/oryumo-agent
    if ($LASTEXITCODE -ne 0) { throw 'Windows 后台构建失败。' }
} finally { Pop-Location }

# 只打包固定白名单文件，不扫描或复制任何用户数据目录。
$readme = Join-Path $outputRoot '使用说明.txt'
@'
Oryumo Connect Windows 开发预览版

将 oryumo-desktop.exe 与 oryumo-agent.exe 放在同一目录，双击 oryumo-desktop.exe。
输入自己的 V2 服务器、用户名和密码，登录后点击“接入此电脑”。
默认数据目录为当前用户本地应用数据下的 OryumoConnect。
关闭窗口后后台 Agent 继续运行；停止连接或解除设备请在窗口中明确操作。
当前尚未包含托盘、开机启动、安装器和签名；macOS 版尚未实现。
本机回环可使用开发明文模式；远程连接须使用 HTTPS 与经过校验的 Agent TLS。
'@ | Set-Content -LiteralPath $readme -Encoding utf8
$archive = Join-Path $backendRoot 'bin/OryumoConnect-windows-x64.zip'
Compress-Archive -LiteralPath (Join-Path $outputRoot 'oryumo-desktop.exe'), (Join-Path $outputRoot 'oryumo-agent.exe'), $readme -DestinationPath $archive -Force
Write-Output "Windows 桌面包已生成：$archive"
