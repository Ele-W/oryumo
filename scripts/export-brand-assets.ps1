# 从已确认的原图导出界面资源；仅裁去透明留白、拆分图文并转换图标格式，不重绘标志。
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing
$repoRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$sourcePath = Join-Path $repoRoot 'docs/design/oryumo-brand/refined-v2/oryumo-linked-ports-v2.png'
$outputRoot = Join-Path $repoRoot 'packages/branding/assets'
New-Item -ItemType Directory -Force -Path $outputRoot | Out-Null
$sourceImage = [System.Drawing.Image]::FromFile($sourcePath)

# 使用原稿像素坐标保留图形和字体；导出时使用高质量插值，确保小尺寸图标边缘平滑。
function Export-BrandImage {
    param([System.Drawing.Rectangle]$SourceBounds, [int]$Width, [int]$Height, [string]$Name)
    $bitmap = [System.Drawing.Bitmap]::new($Width, $Height)
    $graphics = [System.Drawing.Graphics]::FromImage($bitmap)
    try {
        $graphics.Clear([System.Drawing.Color]::Transparent)
        $graphics.CompositingMode = [System.Drawing.Drawing2D.CompositingMode]::SourceCopy
        $graphics.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
        $graphics.PixelOffsetMode = [System.Drawing.Drawing2D.PixelOffsetMode]::HighQuality
        $graphics.DrawImage($sourceImage, [System.Drawing.Rectangle]::new(0, 0, $Width, $Height), $SourceBounds, [System.Drawing.GraphicsUnit]::Pixel)
        $bitmap.Save((Join-Path $outputRoot $Name), [System.Drawing.Imaging.ImageFormat]::Png)
    } finally {
        $graphics.Dispose()
        $bitmap.Dispose()
    }
}

try {
    Copy-Item -LiteralPath $sourcePath -Destination (Join-Path $outputRoot 'oryumo-logo.png') -Force
    $markBounds = [System.Drawing.Rectangle]::new(125, 140, 465, 465)
    Export-BrandImage $markBounds 512 512 'oryumo-mark.png'
    Export-BrandImage ([System.Drawing.Rectangle]::new(632, 208, 1415, 365)) 1415 365 'oryumo-wordmark.png'

    # ICO 内保存多尺寸透明 PNG，浏览器和 Windows 可按显示比例选择清晰的图标帧。
    $frames = @()
    foreach ($size in @(16, 24, 32, 48, 64, 128, 256)) {
        $temporaryName = "oryumo-icon-$size.png"
        Export-BrandImage $markBounds $size $size $temporaryName
        $temporaryPath = Join-Path $outputRoot $temporaryName
        $frames += @{ Size = $size; Data = [System.IO.File]::ReadAllBytes($temporaryPath) }
        Remove-Item -LiteralPath $temporaryPath
    }
    $stream = [System.IO.File]::Create((Join-Path $outputRoot 'oryumo.ico'))
    $writer = [System.IO.BinaryWriter]::new($stream)
    try {
        $writer.Write([uint16]0)
        $writer.Write([uint16]1)
        $writer.Write([uint16]$frames.Count)
        $offset = 6 + 16 * $frames.Count
        foreach ($frame in $frames) {
            $encodedSize = if ($frame.Size -eq 256) { 0 } else { $frame.Size }
            $writer.Write([byte]$encodedSize)
            $writer.Write([byte]$encodedSize)
            $writer.Write([byte]0)
            $writer.Write([byte]0)
            $writer.Write([uint16]1)
            $writer.Write([uint16]32)
            $writer.Write([uint32]$frame.Data.Length)
            $writer.Write([uint32]$offset)
            $offset += $frame.Data.Length
        }
        foreach ($frame in $frames) { $writer.Write([byte[]]$frame.Data) }
    } finally {
        $writer.Dispose()
    }
} finally {
    $sourceImage.Dispose()
}
Write-Output "品牌资源已导出：$outputRoot"
