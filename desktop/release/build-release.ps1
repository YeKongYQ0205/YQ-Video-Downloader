#requires -Version 7.3
[CmdletBinding()]
param(
    [string]$Cache = (Join-Path $env:TEMP 'VideoBatch-Desktop-Build-1275'),
    [string]$Stage,
    [switch]$PackagePortable,
    [switch]$SignUpdates,
    [string]$SigningKeyName,
    [switch]$TestUI,
    [switch]$LocalPackage
)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
if (!$IsWindows -or ![Environment]::Is64BitProcess) { throw 'Use x64 PowerShell 7.3 or newer on Windows.' }
if ($LocalPackage -and ($SignUpdates -or $SigningKeyName -or $TestUI)) {
    throw 'LocalPackage cannot be combined with signing or UI tests.'
}
$releaseDir=$PSScriptRoot
$root=(Resolve-Path -LiteralPath "$releaseDir\..\..").Path
$cache=[IO.Path]::GetFullPath($Cache)
$product=Import-PowerShellDataFile -LiteralPath "$releaseDir\Product.psd1"
if (!$stage) { $stage=Join-Path $cache ("Release-v"+$product.Version+"-"+[guid]::NewGuid().ToString('N')) }
$stage=[IO.Path]::GetFullPath($Stage)
if (Test-Path -LiteralPath $stage) { throw 'Choose a fresh stage directory to keep earlier release bytes intact.' }
$assets=Join-Path $stage 'assets'
$portable=Join-Path $stage 'YQ视频下载器-桌面版'
$csc=Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319\csc.exe'
$compiler=Join-Path $cache 'Tools.InnoSetup.7.1.1\tools'
. "$releaseDir\signing.ps1"
. "$releaseDir\compiler.ps1"
. "$releaseDir\wizard-art.ps1"

if ($SignUpdates) {
    # A local container may have a different name. Always verify its public key.
    if ($SigningKeyName) { $product.SigningKeyName = $SigningKeyName }
    Initialize-YQReleaseKey -Name $product.SigningKeyName
}
New-Item -ItemType Directory -Path $assets -Force | Out-Null
$archive=Join-Path $cache 'Tools.InnoSetup.7.1.1.nupkg'
if (!(Test-Path -LiteralPath $archive)) {
    Invoke-WebRequest -Uri 'https://api.nuget.org/v3-flatcontainer/tools.innosetup/7.1.1/tools.innosetup.7.1.1.nupkg' -OutFile $archive -TimeoutSec 600
}
if ((Get-FileHash -LiteralPath $archive).Hash -ne '116CC1548C861F2F9BB9AEF9B3017ED834E49804B6435853A8B6BA2E8F76BA67') { throw 'Unexpected compiler package' }
if (!(Test-Path -LiteralPath "$compiler\ISCC.exe")) {
    [IO.Compression.ZipFile]::ExtractToDirectory($archive,(Split-Path $compiler -Parent))
}
foreach ($file in @('ISCC.exe','ISCmplr.dll','ISPP.dll')) {
    $sig=Get-AuthenticodeSignature -LiteralPath "$compiler\$file"
    if ($sig.Status -ne 'Valid' -or $sig.SignerCertificate.GetNameInfo('SimpleName',$false) -ne 'Pyrsys B.V.') { throw "Unverified compiler component $file" }
}
# A test build has a separate profile, fixture ID and compiler symbols.
if ($TestUI) { & "$root\desktop\build.ps1" -Cache $cache -TestUI }
& "$root\desktop\build.ps1" -Cache $cache -Check -Stage -Output $portable -Package:$PackagePortable
New-YQWizardArt $cache
if ($LocalPackage) {
    Write-Host 'Local package only. Install/uninstall smoke test skipped. No online download assistant.'
} else {
    & "$root\desktop\tests\installer.ps1"
    New-YQDownloader "$assets\YQVideoDownloader-Download.exe"
    New-YQDownloader "$stage\ReleaseTests.exe" -Test
}
Invoke-YQInstallerCompiler -OutputDirectory $assets
$setup=Join-Path $assets "YQVideoDownloader-Setup-$($product.Version)-x64.exe"
if ($SignUpdates) {
    Write-YQUpdateManifest -Product $product -Setup $setup -Output "$assets\latest.json"
    $report=Join-Path $stage ('ReleaseCheck-'+[guid]::NewGuid().ToString('N'))
    & "$stage\ReleaseTests.exe" $assets $report --local
    if ($LASTEXITCODE -ne 0) { throw 'Release verification failed.' }
}
Copy-Item -LiteralPath "$portable\licenses\THIRD-PARTY.txt" -Destination "$assets\THIRD-PARTY.txt"
Copy-Item -LiteralPath "$portable\使用说明.txt" -Destination "$assets\Guide.zh-CN.txt"
$names=@("YQVideoDownloader-Setup-$($product.Version)-x64.exe",'Guide.zh-CN.txt','THIRD-PARTY.txt')
if (!$LocalPackage) { $names=@('YQVideoDownloader-Download.exe')+$names }
if ($SignUpdates) { $names+='latest.json' }
$hashes=foreach ($name in $names) {
    (Get-FileHash -LiteralPath (Join-Path $assets $name)).Hash.ToLowerInvariant()+'  '+$name
}
[IO.File]::WriteAllLines("$assets\SHA256SUMS.txt",[string[]]$hashes)
$names+='SHA256SUMS.txt'
$actual=@(Get-ChildItem -LiteralPath $assets -Force | ForEach-Object {$_.Name})
if (Compare-Object -ReferenceObject $names -DifferenceObject $actual -CaseSensitive) { throw 'Release folder contains unexpected files.' }
foreach ($file in @("$portable\YQ视频下载器.exe","$portable\runtime\YQEngine.exe","$stage\Maintenance\YQClearLogins.exe") + @($names | ForEach-Object { Join-Path $assets $_ })) {
    $data=[IO.File]::ReadAllBytes($file)
    foreach ($encoding in @([Text.Encoding]::UTF8,[Text.Encoding]::Unicode)) {
        $s=$encoding.GetString($data)
        foreach($unwanted in @($env:USERPROFILE,$root,'github_pat_','-----BEGIN PRIVATE KEY-----','-----BEGIN RSA PRIVATE KEY-----','YQ_TEST_PROFILE','YQ_TEST_ENGINE','YQ_TEST_KEEP_LOGINS','LoginFixture','TestMaintenance','ReleaseTests.exe')) {
            if ($s.IndexOf($unwanted,[StringComparison]::OrdinalIgnoreCase) -ge 0) { throw "Private or test marker in $([IO.Path]::GetFileName($file))" }
        }
    }
}
Write-Host "Verified $($names.Count) public assets and checked for private paths and test markers."
Write-Host "Release files ready locally in $assets. Nothing was published."
