#requires -Version 7.0
[CmdletBinding()]
param(
    [switch]$Check,
    [switch]$TestUI,
    [ValidateSet('current','previous')][string]$TestOnline,
    [switch]$Package,
    [switch]$Stage,
    [string]$Cache = (Join-Path $env:TEMP 'VideoBatch-Desktop-Build-1275'),
    [string]$Output = (Join-Path $PSScriptRoot '..\YQ视频下载器-桌面版')
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
if (!$IsWindows -or ![Environment]::Is64BitProcess) { throw 'Use 64-bit PowerShell 7 on Windows.' }
if ($TestOnline) { $TestUI = $true }
if ($TestUI -and ($Package -or $Stage)) { throw 'Test builds cannot be packaged.' }
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
$Output = [IO.Path]::GetFullPath($Output)
$Cache = [IO.Path]::GetFullPath($Cache)
$appName = 'YQ视频下载器.exe'
$product = Import-PowerShellDataFile -LiteralPath "$PSScriptRoot\release\Product.psd1"
$version = $product.Version
. "$PSScriptRoot\release\signing.ps1"
$sdkVersion = '1.0.4402.50'
$sdk = Join-Path $Cache "Microsoft.Web.WebView2.$sdkVersion"
$csc = Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319\csc.exe'

function Get-VerifiedArchive([string]$Url, [string]$Archive, [string]$Digest) {
    if (!(Test-Path -LiteralPath $Archive) -or (Get-FileHash -LiteralPath $Archive).Hash -ne $Digest) {
        Write-Host "Downloading $([IO.Path]::GetFileName($Archive))"
        Invoke-WebRequest -Uri $Url -OutFile $Archive -TimeoutSec 600
    }
    if ((Get-FileHash -LiteralPath $Archive).Hash -ne $Digest) { throw "Unexpected SHA-256 for $Archive" }
}

function Invoke-BuildStep([string]$FilePath, [string[]]$Arguments) {
    & $FilePath @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$FilePath failed ($LASTEXITCODE)" }
}

function New-YQIcon([string]$Target) {
    # Preserve every resolution in the designer's original Windows icon.
    Copy-Item -LiteralPath "$root\desktop\assets\icons\yq-icon-crimson.ico" -Destination $Target -Force
}

New-Item -Path $Cache -ItemType Directory -Force | Out-Null
$go = Join-Path $Cache 'go\bin\go.exe'
if (!(Test-Path -LiteralPath $go)) {
    $goZip = Join-Path $Cache 'go1.27.5.windows-amd64.zip'
    Get-VerifiedArchive 'https://dl.google.com/go/go1.27.5.windows-amd64.zip' $goZip 'd32fac0b088b92c35df5c230fd5e8a71f3b68c5196c5c53dd349cbcb989e1847'
    [IO.Compression.ZipFile]::ExtractToDirectory($goZip, $Cache)
}
if (!(Test-Path -LiteralPath "$sdk\lib\net462\Microsoft.Web.WebView2.Core.dll")) {
    Get-VerifiedArchive "https://api.nuget.org/v3-flatcontainer/microsoft.web.webview2/$sdkVersion/microsoft.web.webview2.$sdkVersion.nupkg" "$sdk.nupkg" 'ce932a5fc2e49a050839434eec3d31f8ff0b7cb8e2ffcc79cb541b256f4b1f2b'
    [IO.Compression.ZipFile]::ExtractToDirectory("$sdk.nupkg", $sdk)
}
$env:GOTOOLCHAIN = 'local'
$env:GOPATH = Join-Path $Cache 'gopath'
$env:GOCACHE = Join-Path $Cache 'gocache'
$env:CGO_ENABLED = '0'
$env:VB_BIN = Join-Path $root 'native'
foreach ($tool in 'yt-dlp.exe','ffmpeg.exe','ffprobe.exe') {
    $file = Join-Path $env:VB_BIN $tool
    $record = @(Get-Content -LiteralPath "$root\SHA256SUMS.txt" | Where-Object { $_.EndsWith("  native/$tool") })
    if ($record.Count -ne 1 -or !(Test-Path -LiteralPath $file -PathType Leaf) -or
        (Get-FileHash -LiteralPath $file).Hash -ne $record[0].Substring(0,64)) {
        throw "Missing or invalid $tool. Run .\desktop\prepare-tools.ps1 first."
    }
}
if ($TestUI) {
    $Output = Join-Path $Cache ('UITest-' + [guid]::NewGuid().ToString('N'))
}
$bin = Join-Path $Output 'runtime'
$exe = Join-Path $Output $appName
New-Item -ItemType Directory -Path $bin,"$Output\licenses" -Force | Out-Null
Push-Location -LiteralPath "$root\source"
try {
    Invoke-BuildStep $go @('mod', 'download')
    Invoke-BuildStep $go @('mod', 'verify')
    if ($Check) {
        Invoke-BuildStep $go @('vet','-tags','desktop','./...')
        Invoke-BuildStep $go @('test','-count=1','-tags','desktop','./...')
        Invoke-BuildStep 'node.exe' @('--check',"$PSScriptRoot\web\app.js")
        Invoke-BuildStep 'node.exe' @('--check',"$PSScriptRoot\web\settings.js")
        Invoke-BuildStep 'node.exe' @('--check',"$PSScriptRoot\web\updates.js")
        Invoke-BuildStep 'node.exe' @('--test',"$PSScriptRoot\tests\model.test.cjs","$PSScriptRoot\tests\bili.test.cjs","$PSScriptRoot\tests\douyin.test.cjs")
    }
    if ($TestUI) {
        $env:YQ_TEST_ENGINE = "$Output\Harness.exe"
        Invoke-BuildStep $go @('test','-c','-tags','desktop,uitest','-o',$env:YQ_TEST_ENGINE,'.')
    } else {
        Invoke-BuildStep $go @('build','-trimpath','-buildvcs=false','-tags','desktop','-ldflags=-s -w -H=windowsgui','-o',"$bin\YQEngine.exe",'.')
    }
} finally { Pop-Location }

foreach ($name in @('yt-dlp.exe','ffmpeg.exe','ffprobe.exe')) {
    $src = Join-Path $root "native\$name"
    $wanted = (Get-Content -LiteralPath "$root\SHA256SUMS.txt" | Where-Object { $_.EndsWith("  native/$name") }).Substring(0,64)
    if ((Get-FileHash -LiteralPath $src).Hash -ne $wanted) { throw "Tool verification failed for $name" }
    if (!$TestUI -and (!(Test-Path -LiteralPath "$bin\$name") -or (Get-FileHash -LiteralPath "$bin\$name").Hash -ne $wanted)) {
        Copy-Item -LiteralPath $src -Destination $bin
    }
}
$lib = "$sdk\lib\net462"
foreach ($file in @("$lib\Microsoft.Web.WebView2.Core.dll", "$lib\Microsoft.Web.WebView2.WinForms.dll", "$sdk\runtimes\win-x64\native\WebView2Loader.dll")) {
    $signature = Get-AuthenticodeSignature -LiteralPath $file
    if ($signature.Status -ne 'Valid' -or $signature.SignerCertificate.Subject -notmatch 'O=Microsoft Corporation') { throw "Invalid Microsoft signature on $file" }
    Copy-Item -LiteralPath $file -Destination $bin
}
Copy-Item -LiteralPath "$PSScriptRoot\host\app.config" -Destination "$exe.config"
New-YQIcon "$Cache\YQ.ico"
$assemblyInfo = if ($TestUI) { "$Output\BuildInfo.cs" } else { "$Cache\BuildInfo.cs" }
# Simulate an update from a build below any public release, only in the UI harness.
if ($TestOnline -eq 'previous') { $product.Version = [version]::new(0,0,0).ToString(3) }
Write-YQBuildInfo -Product $product -Target $assemblyInfo
$appManifest = [IO.File]::ReadAllText("$PSScriptRoot\host\app.manifest").Replace('version="1.0.0.0"', "version=""$version.0""")
[IO.File]::WriteAllText("$Cache\app.manifest",$appManifest)
$compilerArgs = @(
    '/nologo','/target:winexe','/platform:x64','/optimize+','/checked+','/codepage:65001','/warnaserror+',
    "/out:$exe", "/win32icon:$Cache\YQ.ico", "/win32manifest:$Cache\app.manifest",
    '/reference:System.dll','/reference:System.Core.dll','/reference:System.Web.Extensions.dll',
    '/reference:System.Windows.Forms.dll','/reference:System.Drawing.dll','/reference:System.Net.Http.dll',
    "/reference:$lib\Microsoft.Web.WebView2.Core.dll","/reference:$lib\Microsoft.Web.WebView2.WinForms.dll",
    "/resource:$root\desktop\assets\icons\128.png,web.icon.png",
    "/resource:$root\desktop\assets\icons\32.png,web.icon-small.png",
    "/resource:$PSScriptRoot\使用说明.txt,guide.txt",
    "/resource:$PSScriptRoot\host\douyin.js,host.douyin.js",
    "/resource:$PSScriptRoot\host\bili.js,host.bili.js",
    "/resource:$PSScriptRoot\host\bili-qr.js,host.bili-qr.js",
    "/resource:$PSScriptRoot\vendor\qrcodegen.js,host.qrcodegen.js"
)
foreach ($asset in @('bili-banner.png','bili-scan.png','bili-tv.gif')) {
    $compilerArgs += "/resource:$PSScriptRoot\assets\login\$asset,web.$asset"
}
foreach ($asset in @('index.html','app.css','model.js','updates.js','settings.js','app.js')) {
    $compilerArgs += "/resource:$PSScriptRoot\web\$asset,web.$asset"
}
if ($TestUI) {
    $compilerArgs += @('/define:UITEST', "$PSScriptRoot\tests\DesktopTests.cs",
        "$PSScriptRoot\tests\BiliTests.cs", "$PSScriptRoot\tests\PickerTests.cs",
        "$PSScriptRoot\tests\LayoutTests.cs", "$PSScriptRoot\tests\DouyinTests.cs",
        "$PSScriptRoot\tests\BatchTests.cs")
}
$compilerArgs += @($assemblyInfo,"$PSScriptRoot\release\ReleaseClient.cs")
$compilerArgs += (Get-ChildItem -LiteralPath "$PSScriptRoot\host" -Filter '*.cs').FullName
Invoke-BuildStep $csc $compilerArgs
if ($TestUI) {
    & "$PSScriptRoot\tests\run-ui.ps1" -Exe $exe -Tools "$root\native" -Online $TestOnline
    return
}
$licenseFiles = @('Go-LICENSE.txt','GPL-3.0.txt','LGPL-3.0.txt','THIRD-PARTY.txt','x-sys-LICENSE.txt','yt-dlp-LICENSE.txt')
foreach ($name in $licenseFiles) { Copy-Item -LiteralPath "$root\licenses\$name" -Destination "$Output\licenses" }
Copy-Item -LiteralPath "$sdk\LICENSE.txt" -Destination "$Output\licenses\WebView2-LICENSE.txt"
Copy-Item -LiteralPath "$sdk\NOTICE.txt" -Destination "$Output\licenses\WebView2-NOTICE.txt"
$notice = [IO.File]::ReadAllText("$root\licenses\THIRD-PARTY.txt")
$notice = $notice.Replace('YQ视频下载器 Desktop {version}', "YQ视频下载器 Desktop $version").Replace('native\ffmpeg.exe','runtime\ffmpeg.exe')
$notice += [Environment]::NewLine + "Microsoft Edge WebView2 SDK $sdkVersion - see WebView2-LICENSE.txt and WebView2-NOTICE.txt." + [Environment]::NewLine
[IO.File]::WriteAllText("$Output\licenses\THIRD-PARTY.txt",$notice)
[IO.File]::WriteAllText("$Output\使用说明.txt",[IO.File]::ReadAllText("$PSScriptRoot\使用说明.txt").Replace('{version}',$version))

if ($Package -or $Stage) {
    # Pack only the named release files, never local user data or test binaries.
    $files = @($appName,"$appName.config",'使用说明.txt','runtime/YQEngine.exe',
        'runtime/yt-dlp.exe','runtime/ffmpeg.exe','runtime/ffprobe.exe',
        'runtime/Microsoft.Web.WebView2.Core.dll','runtime/Microsoft.Web.WebView2.WinForms.dll','runtime/WebView2Loader.dll',
        'licenses/WebView2-LICENSE.txt','licenses/WebView2-NOTICE.txt')
    $files += $licenseFiles | ForEach-Object { 'licenses/' + $_ }
    $checksums = foreach ($relative in $files) {
        (Get-FileHash -LiteralPath (Join-Path $Output $relative)).Hash.ToLowerInvariant() + '  ' + $relative
    }
    [IO.File]::WriteAllLines("$Output\SHA256SUMS.txt", [string[]]$checksums)
}
if ($Package) {
    $zipName = Join-Path (Split-Path -Path $Output -Parent) "YQ-VideoBatch-Desktop-$version-win-x64.zip"
    $zipStream = [IO.File]::Create($zipName)
    $archive = [IO.Compression.ZipArchive]::new($zipStream, [IO.Compression.ZipArchiveMode]::Create, $false, [Text.Encoding]::UTF8)
    try {
        foreach ($relative in ($files + 'SHA256SUMS.txt')) {
            [IO.Compression.ZipFileExtensions]::CreateEntryFromFile($archive, (Join-Path $Output $relative), "YQ视频下载器-桌面版/$relative", [IO.Compression.CompressionLevel]::Optimal) | Out-Null
        }
    } finally { $archive.Dispose(); $zipStream.Dispose() }
    Get-FileHash -LiteralPath $zipName | Format-List
}
Write-Host "Built $exe"
