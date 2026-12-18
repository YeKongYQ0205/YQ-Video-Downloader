#requires -Version 7.3
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Portable,
    [Parameter(Mandatory)][string]$Output
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
if (!$IsWindows) { throw '请在 Windows 上构建桌面版轻量更新包。' }
if ($Output -notmatch '^[a-zA-Z]:[\\/]' -or [IO.Path]::GetExtension($Output) -ine '.zip') {
    throw '请指定新 ZIP 文件的本地绝对路径。'
}
$target = [IO.Path]::GetFullPath($Output)
$source = [IO.Path]::TrimEndingDirectorySeparator([IO.Path]::GetFullPath($Portable))
if ($source -notmatch '^[a-zA-Z]:\\' -or $target.StartsWith($source + '\', [StringComparison]::OrdinalIgnoreCase)) {
    throw '请使用本地免安装目录，并把 ZIP 存放在该目录之外。'
}
if (![IO.Directory]::Exists([IO.Path]::GetDirectoryName($target)) -or (Test-Path -LiteralPath $target)) {
    throw 'ZIP 的上级目录必须存在，ZIP 文件必须是新文件。'
}

# 对应 desktop/build.ps1 的正式免安装文件，不递归打包目录中的其他内容。
$tools = @('runtime/yt-dlp.exe', 'runtime/ffmpeg.exe', 'runtime/ffprobe.exe')
$payload = @(
    'YQ视频下载器.exe', 'YQ视频下载器.exe.config', '使用说明.txt', 'runtime/YQEngine.exe',
    'runtime/Microsoft.Web.WebView2.Core.dll', 'runtime/Microsoft.Web.WebView2.WinForms.dll', 'runtime/WebView2Loader.dll',
    'licenses/WebView2-LICENSE.txt', 'licenses/WebView2-NOTICE.txt', 'licenses/Go-LICENSE.txt',
    'licenses/GPL-3.0.txt', 'licenses/LGPL-3.0.txt', 'licenses/THIRD-PARTY.txt', 'licenses/x-sys-LICENSE.txt',
    'licenses/yt-dlp-LICENSE.txt'
)
$manifest = 'SHA256SUMS.txt'
$lines = [IO.File]::ReadAllLines((Join-Path $source $manifest))
$pinned = [IO.File]::ReadAllLines((Join-Path $PSScriptRoot '..\..\SHA256SUMS.txt'))
if ($lines.Length -ne ($tools.Count + $payload.Count)) { throw '免安装文件清单不完整或与当前项目不符。' }
$records = foreach ($name in ($tools + $payload + $manifest)) {
    $file = Join-Path $source $name
    $item = Get-Item -LiteralPath $file -Force
    if ($item.PSIsContainer -or $item.Length -le 0 -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw "无效的免安装文件 $name"
    }
    $hash = (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($name -ne $manifest -and $lines -cnotcontains "$hash  $name") { throw "免安装文件校验失败 $name" }
    if ($name -in $tools -and $pinned -cnotcontains ($hash + '  native/' + $item.Name)) {
        throw "与项目固定的媒体工具版本不符 $name"
    }
    "    '$name' = '$hash'"
}
$version = (Get-Item -LiteralPath (Join-Path $source 'YQ视频下载器.exe')).VersionInfo.ProductVersion
if ($version -notmatch '^\d+\.\d+\.\d+$') { throw '无法确认免安装程序的产品版本。' }
$script = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'assemble-light.ps1.in'))
$script = $script.Replace('@@VERSION@@', $version).Replace('@@HASHES@@', ($records -join [Environment]::NewLine))
$entryPoint = @'
@echo off
setlocal DisableDelayedExpansion
"%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe" -NoLogo -NoProfile -STA -File "%~dp0assemble.ps1"
if errorlevel 1 (
    pause
    exit /b 1
)
'@
$guide = @"
YQ视频下载器 · 桌面免安装版 v$version 轻量更新包

适用于已使用 YQ 桌面版的 Windows 11 x64 用户。同版本的旧版目录也可使用，三个媒体工具均须通过校验。首次使用请选完整免安装包。
此包只从本机旧版复制 yt-dlp.exe、ffmpeg.exe 和 ffprobe.exe。其余程序、引擎、配置和说明均来自本包。

1. 把 ZIP 完整解压到新文件夹，请勿解压到旧程序目录。不要直接运行 files 里的程序。
2. 双击「双击组装新版.cmd」，选择旧程序所在文件夹或它的 runtime 文件夹。
3. 选择一个可写入的本地目录作为保存位置，预留约 350 MB。程序将在其中新建「YQ视频下载器-桌面版 v$version」。
4. 等待文件全部通过 SHA-256 校验。请先暂停旧版任务并从托盘退出旧程序，再手动打开新目录里的「YQ视频下载器.exe」。

组装过程离线完成，不会启动下载器，不会修改旧目录、设置、任务或系统权限。两个版本运行时共享桌面版用户数据，请勿同时运行。
如果旧工具缺失、与要求的版本不符，或电脑限制运行脚本，请使用完整免安装包。若目标目录已存在，请改选其他保存位置。
若复制中断，生成的临时目录以 .YQ- 开头，请勿从中运行程序。
"@

function Add-YQLightText([string]$Name, [string]$Content, [bool]$WithBom) {
    $entry = $archive.CreateEntry("$prefix/$Name")
    $writer = [IO.StreamWriter]::new($entry.Open(), [Text.UTF8Encoding]::new($WithBom))
    try { $writer.WriteLine($Content.ReplaceLineEndings([Environment]::NewLine)) }
    finally { $writer.Dispose() }
}

# CreateNew 即使在前置检查后已有同名文件出现，也绝不截断或替换。
$prefix = "YQ视频下载器-桌面版 v$version 轻量更新"
$stream = [IO.File]::Open($target, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::None)
try {
    $archive = [IO.Compression.ZipArchive]::new($stream, [IO.Compression.ZipArchiveMode]::Create, $true, [Text.Encoding]::UTF8)
    try {
        Add-YQLightText '先读我.txt' $guide $true
        Add-YQLightText '双击组装新版.cmd' $entryPoint $false
        Add-YQLightText 'assemble.ps1' $script $true
        foreach ($name in ($payload + $manifest)) {
            [IO.Compression.ZipFileExtensions]::CreateEntryFromFile($archive, (Join-Path $source $name),
                "$prefix/files/$name", [IO.Compression.CompressionLevel]::Optimal) | Out-Null
        }
    } finally { $archive.Dispose() }
} finally { $stream.Dispose() }
Get-FileHash -LiteralPath $target -Algorithm SHA256
