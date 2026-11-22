<#
.SYNOPSIS
  Derive all MokkiNote branding icons from mokkinote/app.png (strictly read-only).
.DESCRIPTION
  Verifies app.png SHA-256 integrity before and after generation, uses .NET System.Drawing
  HighQualityBicubic resampling with zero external network dependencies, and writes outputs
  to mokkinote/web/public/icons/.
#>

$ErrorActionPreference = "Stop"

$ExpectedSha256 = "0448579F991D3D06DB92A13C7CEEAA1275CE1336958760B2D1D9E02254A4DA6A"
$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..\..")).Path
$SourcePath = Join-Path $RepoRoot "app.png"
$OutputDir = Join-Path $RepoRoot "web\public\icons"

if (-not (Test-Path -LiteralPath $SourcePath)) {
  throw "Source brand icon not found: $SourcePath"
}

$actualHashBefore = (Get-FileHash -LiteralPath $SourcePath -Algorithm SHA256).Hash
if ($actualHashBefore -ne $ExpectedSha256) {
  throw "app.png SHA-256 mismatch! Expected $ExpectedSha256, got $actualHashBefore"
}

New-Item -ItemType Directory -Path $OutputDir -Force | Out-Null

Add-Type -AssemblyName System.Drawing

# Load source image purely read-only via MemoryStream so file handle is released immediately
$sourceBytes = [System.IO.File]::ReadAllBytes($SourcePath)
$memStream = New-Object System.IO.MemoryStream(, $sourceBytes)
$srcBitmap = [System.Drawing.Bitmap]::new($memStream)

try {
  # Detect tight non-transparent bounding box (alpha > 8) at 1px precision
  $minX = $srcBitmap.Width
  $minY = $srcBitmap.Height
  $maxX = 0
  $maxY = 0
  for ($y = 0; $y -lt $srcBitmap.Height; $y++) {
    for ($x = 0; $x -lt $srcBitmap.Width; $x++) {
      if ($srcBitmap.GetPixel($x, $y).A -gt 8) {
        if ($x -lt $minX) { $minX = $x }
        if ($y -lt $minY) { $minY = $y }
        if ($x -gt $maxX) { $maxX = $x }
        if ($y -gt $maxY) { $maxY = $y }
      }
    }
  }

  $subW = $maxX - $minX + 1
  $subH = $maxY - $minY + 1
  $subCenterX = $minX + ($subW / 2.0)
  $subCenterY = $minY + ($subH / 2.0)

  Write-Output ("Source: {0}x{1} ({2}), Subject BBox: L={3}, T={4}, R={5}, B={6} ({7}x{8})" -f `
    $srcBitmap.Width, $srcBitmap.Height, $srcBitmap.PixelFormat, $minX, $minY, $maxX, $maxY, $subW, $subH)

  function New-DerivedIcon {
    param(
      [string]$FileName,
      [int]$Size,
      [double]$SubjectWidthRatio,
      [string]$BackgroundHex = ""
    )

    $pixelFormat = if ([string]::IsNullOrEmpty($BackgroundHex)) {
      [System.Drawing.Imaging.PixelFormat]::Format32bppArgb
    } else {
      [System.Drawing.Imaging.PixelFormat]::Format24bppRgb
    }

    $dst = New-Object System.Drawing.Bitmap($Size, $Size, $pixelFormat)
    $g = [System.Drawing.Graphics]::FromImage($dst)
    try {
      $g.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
      $g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::HighQuality
      $g.PixelOffsetMode = [System.Drawing.Drawing2D.PixelOffsetMode]::HighQuality
      $g.CompositingQuality = [System.Drawing.Drawing2D.CompositingQuality]::HighQuality

      if ([string]::IsNullOrEmpty($BackgroundHex)) {
        $g.Clear([System.Drawing.Color]::Transparent)
      } else {
        $bgColor = [System.Drawing.ColorTranslator]::FromHtml($BackgroundHex)
        $g.Clear($bgColor)
      }

      # Compute destination rectangle centered on canvas, scaled from tight subject bbox
      $targetW = $Size * $SubjectWidthRatio
      $targetH = $targetW * ($subH / [double]$subW)
      $destX = ($Size - $targetW) / 2.0
      $destY = ($Size - $targetH) / 2.0

      $srcRect = [System.Drawing.RectangleF]::new([float]$minX, [float]$minY, [float]$subW, [float]$subH)
      $destRect = [System.Drawing.RectangleF]::new([float]$destX, [float]$destY, [float]$targetW, [float]$targetH)

      $imgAttr = New-Object System.Drawing.Imaging.ImageAttributes
      $imgAttr.SetWrapMode([System.Drawing.Drawing2D.WrapMode]::TileFlipXY)

      $g.DrawImage(
        $srcBitmap,
        [System.Drawing.PointF[]]@(
          [System.Drawing.PointF]::new($destRect.Left, $destRect.Top),
          [System.Drawing.PointF]::new($destRect.Right, $destRect.Top),
          [System.Drawing.PointF]::new($destRect.Left, $destRect.Bottom)
        ),
        $srcRect,
        [System.Drawing.GraphicsUnit]::Pixel,
        $imgAttr
      )
      $imgAttr.Dispose()

      $outPath = Join-Path $OutputDir $FileName
      $dst.Save($outPath, [System.Drawing.Imaging.ImageFormat]::Png)
      return $outPath
    } finally {
      $g.Dispose()
      $dst.Dispose()
    }
  }

  function Write-MultiFrameIco {
    param(
      [string]$IcoFileName,
      [string[]]$PngPaths,
      [int[]]$Sizes
    )

    $outPath = Join-Path $OutputDir $IcoFileName
    $fs = [System.IO.File]::Create($outPath)
    $bw = New-Object System.IO.BinaryWriter($fs)
    try {
      $count = $PngPaths.Count
      # ICONDIR header (6 bytes)
      $bw.Write([uint16]0)      # Reserved
      $bw.Write([uint16]1)      # Type: 1 = ICO
      $bw.Write([uint16]$count) # Image count

      $pngDataList = @()
      foreach ($p in $PngPaths) {
        $pngDataList += ,([System.IO.File]::ReadAllBytes($p))
      }

      $offset = 6 + (16 * $count)
      for ($i = 0; $i -lt $count; $i++) {
        $sz = $Sizes[$i]
        $data = $pngDataList[$i]
        $dimByte = if ($sz -ge 256) { [byte]0 } else { [byte]$sz }

        $bw.Write($dimByte)              # Width
        $bw.Write($dimByte)              # Height
        $bw.Write([byte]0)               # ColorCount
        $bw.Write([byte]0)               # Reserved
        $bw.Write([uint16]1)             # Planes
        $bw.Write([uint16]32)            # BitCount
        $bw.Write([uint32]$data.Length)  # BytesInRes
        $bw.Write([uint32]$offset)       # ImageOffset

        $offset += $data.Length
      }

      foreach ($data in $pngDataList) {
        $bw.Write($data)
      }
    } finally {
      $bw.Dispose()
      $fs.Dispose()
    }
  }

  # 1. Tight-cropped Favicons (~7% margin => ~86% subject width, transparent)
  $f16 = New-DerivedIcon -FileName "favicon-16x16.png" -Size 16 -SubjectWidthRatio 0.86
  $f32 = New-DerivedIcon -FileName "favicon-32x32.png" -Size 32 -SubjectWidthRatio 0.86
  $f48 = New-DerivedIcon -FileName "favicon-48x48.png" -Size 48 -SubjectWidthRatio 0.86
  Write-MultiFrameIco -IcoFileName "favicon.ico" -PngPaths @($f16, $f32, $f48) -Sizes @(16, 32, 48)

  # 2. Apple Touch Icon (180x180, solid #FAF7F4, ~76% subject width)
  $null = New-DerivedIcon -FileName "apple-touch-icon.png" -Size 180 -SubjectWidthRatio 0.76 -BackgroundHex "#FAF7F4"

  # 3. PWA Icons (transparent ~80%, maskable #FAF7F4 solid 66% safe zone)
  $null = New-DerivedIcon -FileName "pwa-192x192.png" -Size 192 -SubjectWidthRatio 0.80
  $null = New-DerivedIcon -FileName "pwa-512x512.png" -Size 512 -SubjectWidthRatio 0.80
  $null = New-DerivedIcon -FileName "pwa-maskable-512x512.png" -Size 512 -SubjectWidthRatio 0.66 -BackgroundHex "#FAF7F4"

  # 4. In-App Logos (transparent, ~10% margin => 80% subject width, NO circular crop)
  $null = New-DerivedIcon -FileName "logo-64.png" -Size 64 -SubjectWidthRatio 0.80
  $null = New-DerivedIcon -FileName "logo-128.png" -Size 128 -SubjectWidthRatio 0.80
  $null = New-DerivedIcon -FileName "logo-256.png" -Size 256 -SubjectWidthRatio 0.80

  Write-Output "Generated icon inventory:"
  Get-ChildItem -LiteralPath $OutputDir | Sort-Object Name | ForEach-Object {
    if ($_.Extension -eq ".png") {
      $checkBmp = [System.Drawing.Bitmap]::new($_.FullName)
      $info = "{0}x{1} {2}" -f $checkBmp.Width, $checkBmp.Height, $checkBmp.PixelFormat
      $checkBmp.Dispose()
      Write-Output ("  - {0,-26} {1,8} bytes  ({2})" -f $_.Name, $_.Length, $info)
    } else {
      Write-Output ("  - {0,-26} {1,8} bytes  (multi-frame 16/32/48 ICO)" -f $_.Name, $_.Length)
    }
  }
} finally {
  $srcBitmap.Dispose()
  $memStream.Dispose()
}

$actualHashAfter = (Get-FileHash -LiteralPath $SourcePath -Algorithm SHA256).Hash
if ($actualHashAfter -ne $ExpectedSha256) {
  throw "app.png was modified unexpectedly! Post-check SHA-256: $actualHashAfter"
}
Write-Output "Verified app.png SHA-256 unchanged: $actualHashAfter"
