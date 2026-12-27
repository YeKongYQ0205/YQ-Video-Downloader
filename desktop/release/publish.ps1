#requires -Version 7.3
# Explicit, manual GitHub Releases workflow. Default mode is read-only.
using namespace System.Security.Cryptography
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Assets,
    [string]$SourceArchive,
    [ValidateSet('Verify','Draft','Publish')][string]$Mode='Verify',
    [string]$ConfirmTag,
    [string]$PortableArchive,
    [ValidatePattern('^[a-f0-9]{40}$')][string]$ExpectedCommit
)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$product=Import-PowerShellDataFile -LiteralPath "$PSScriptRoot\Product.psd1"
$repo=$product.Repository
$version=$product.Version
$tag="v$version"
if (($SourceArchive -or $PortableArchive) -and $Mode -eq 'Draft') { throw 'ZIP archives are verified separately and never auto-uploaded.' }
if ($repo -cne 'YeKongYQ0205/YQ-Video-Downloader') { throw 'Unexpected repository.' }
if ($Mode -ne 'Verify' -and $ConfirmTag -cne $tag) { throw "Specify -ConfirmTag $tag to authorize the selected operation." }
$assets=(Resolve-Path -LiteralPath $Assets).Path
$setup="YQVideoDownloader-Setup-$version-x64.exe"
$download='YQVideoDownloader-Download.exe'
$names=@($download,'latest.json','Guide.zh-CN.txt','THIRD-PARTY.txt','SHA256SUMS.txt',$setup)
$items=@(Get-ChildItem -LiteralPath $assets -Force)
if (Compare-Object -ReferenceObject $names -DifferenceObject @($items.Name) -CaseSensitive) { throw 'Only the six named release assets are accepted.' }
if ($items | Where-Object { $_.PSIsContainer -or ($_.Attributes -band [IO.FileAttributes]::ReparsePoint) }) { throw 'Release items must be ordinary files.' }
$expected=Get-Content -LiteralPath "$assets\SHA256SUMS.txt"
$digests=@{}
foreach ($name in $names) {
    $digest=(Get-FileHash -LiteralPath (Join-Path $assets $name)).Hash.ToLowerInvariant()
    if ($name -cne 'SHA256SUMS.txt' -and "$digest  $name" -cnotin $expected) { throw "Invalid local file: $name" }
    $digests[$name]=$digest
}
if ($expected.Count -ne 5) { throw 'Unexpected checksum file.' }
foreach ($exe in @($setup,$download)) {
    # Inno pads its display string. Compare the four numeric version fields.
    if ((Get-Item -LiteralPath (Join-Path $assets $exe)).VersionInfo.FileVersionRaw -ne [version]"$version.0") { throw "Unexpected version in $exe" }
}
$envelope=Get-Content -LiteralPath "$assets\latest.json" -Raw | ConvertFrom-Json
$bytes=[Convert]::FromBase64String($envelope.payload)
$signature=[Convert]::FromBase64String($envelope.signature)
$key=[CngKey]::Import([IO.File]::ReadAllBytes("$PSScriptRoot\verification-key.bin"),[CngKeyBlobFormat]::GenericPublicBlob)
$rsa=[RSACng]::new($key)
try {
    if (!$rsa.VerifyData($bytes,$signature,[HashAlgorithmName]::SHA256,[RSASignaturePadding]::Pkcs1)) { throw 'Invalid update signature.' }
} finally { $rsa.Dispose();$key.Dispose() }
$info=[Text.Encoding]::UTF8.GetString($bytes) | ConvertFrom-Json
if ($info.schema -ne 1 -or $info.product -cne $product.ProductId -or $info.version -cne $version -or
    $info.repository -cne $repo -or $info.sha256 -cne $digests[$setup] -or $info.size -ne (Get-Item -LiteralPath "$assets\$setup").Length -or
    $info.notes -cne ($product.Notes -join [char]10)) { throw 'Release metadata mismatch.' }
Write-Host "Verified signed $tag, local installer and asset checksums."
$env:GH_PROMPT_DISABLED='1'
$env:GH_NO_UPDATE_NOTIFIER='1'
function Invoke-YQGitHub([string[]]$Options) {
    $result=& gh @Options
    if ($LASTEXITCODE -ne 0) { throw 'GitHub CLI request failed.' }
    return $result
}
$account=Invoke-YQGitHub @('api','user','--jq','.login')
if ($account -cne $repo.Split('/')[0]) { throw 'Unexpected GitHub account.' }
function Assert-YQReleaseCommit {
    if (!$ExpectedCommit) { return }
    $commit=Invoke-YQGitHub @('api',"repos/$repo/commits/$tag",'--jq','.sha')
    if ($commit -cne $ExpectedCommit) { throw "Unexpected commit for $tag." }
}
Assert-YQReleaseCommit
$releases=@(Invoke-YQGitHub @('api',"repos/$repo/releases?per_page=100") | ConvertFrom-Json | ForEach-Object { $_ })
$existing=$releases | Where-Object {$_.tag_name -ceq $tag} | Select-Object -First 1
if ($Mode -ne 'Verify') {
    if ($existing -and !$existing.draft) { throw 'This version is already public. Use a new version number.' }
    foreach ($entry in $releases) {
        if (!$entry.draft -and !$entry.prerelease -and $entry.tag_name -match '^v(\d+\.\d+\.\d+)$' -and
            [version]$Matches[1] -ge [version]$version) { throw 'Only increasing release versions are accepted.' }
    }
}
if ($Mode -eq 'Draft' -and !$existing) {
    $notesFile=Join-Path $PSScriptRoot "..\..\docs\releases\$tag.md"
    if (Test-Path -LiteralPath $notesFile -PathType Leaf) {
        $notes=[IO.File]::ReadAllText($notesFile).Trim()
        if (!$notes) { throw 'Empty release notes.' }
    } else {
        $notes=($product.Notes | ForEach-Object { "- $_" }) -join [Environment]::NewLine
        $notes+=[Environment]::NewLine+[Environment]::NewLine+"[完整安装包](https://github.com/$repo/releases/download/$tag/$setup) · [在线安装助手](https://github.com/$repo/releases/download/$tag/$download)"
    }
    $options=@('release','create',$tag,'--repo',$repo,'--draft','--title',"YQ视频下载器 $tag",'--notes',$notes)
    if ($ExpectedCommit) { $options+='--verify-tag' }
    Invoke-YQGitHub $options
}
if ($Mode -eq 'Verify' -and !$existing) { Write-Host 'No matching GitHub release yet. No files were uploaded.'; return }
$release=Invoke-YQGitHub @('release','view',$tag,'--repo',$repo,'--json','databaseId,isDraft,isPrerelease,tagName,assets') | ConvertFrom-Json
if ($release.tagName -cne $tag -or $release.isPrerelease -or ($Mode -ne 'Verify' -and !$release.isDraft)) { throw 'Unexpected release state.' }
if ($Mode -eq 'Draft') {
    foreach ($name in $names) {
        if ($release.assets | Where-Object { $_.name -ceq $name }) { continue }
        Invoke-YQGitHub @('release','upload',$tag,'--repo',$repo,(Join-Path $assets $name))
    }
}
$remote=Invoke-YQGitHub @('api',"repos/$repo/releases/$($release.databaseId)/assets") | ConvertFrom-Json
$archives=@(
    @{Name="YQVideoDownloader-Source-$version.zip"; Path=$SourceArchive; Option='SourceArchive'}
    @{Name="YQ-VideoBatch-Desktop-$version-win-x64.zip"; Path=$PortableArchive; Option='PortableArchive'}
)
foreach ($archive in $archives) {
    $archiveName=$archive.Name
    $matchesByName=@($remote | Where-Object { $_.name -ceq $archiveName })
    if ($matchesByName.Count -eq 0 -and !$archive.Path) { continue }
    if ($matchesByName.Count -ne 1) { throw "Archive count mismatch: $archiveName" }
    $uploaded=$matchesByName[0]
    if ($uploaded.state -cne 'uploaded' -or $uploaded.size -le 0 -or $uploaded.digest -cnotmatch '^sha256:[0-9a-f]{64}$') { throw "Invalid archive: $archiveName" }
    if ($archive.Path) {
        $localArchive=Get-Item -LiteralPath $archive.Path
        if ($localArchive.PSIsContainer -or ($localArchive.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
            $localArchive.Name -cne $archiveName -or $localArchive.Length -ne $uploaded.size) { throw "Archive mismatch: $archiveName" }
        $hash='sha256:'+(Get-FileHash -LiteralPath $localArchive.FullName).Hash.ToLowerInvariant()
        if ($hash -cne $uploaded.digest) { throw "Archive SHA-256 mismatch: $archiveName" }
        Write-Host "Verified size and SHA-256 for $archiveName."
    } elseif ($Mode -eq 'Verify') {
        Write-Host "Separate $archiveName present. Supply -$($archive.Option) to verify its bytes."
    } else {
        throw "Supply -$($archive.Option) to verify $archiveName before publication."
    }
    $remote=@($remote | Where-Object { $_.name -cne $archiveName })
}
if (@($remote).Count -ne $names.Count) { throw 'Asset count mismatch.' }
foreach ($name in $names) {
    $asset=$remote | Where-Object { $_.name -ceq $name }
    if ($null -eq $asset -or $asset.state -ne 'uploaded' -or $asset.digest -cne ('sha256:'+$digests[$name]) -or
        $asset.size -ne (Get-Item -LiteralPath (Join-Path $assets $name)).Length) { throw "Remote asset mismatch: $name" }
}
Write-Host "All $($names.Count) GitHub asset hashes and sizes match."
if ($Mode -eq 'Publish') {
    Assert-YQReleaseCommit
    Invoke-YQGitHub @('release','edit',$tag,'--repo',$repo,'--draft=false','--latest')
    $live=Invoke-YQGitHub @('api',"repos/$repo/releases/latest") | ConvertFrom-Json
    if ($live.tag_name -cne $tag -or $live.draft -or $live.prerelease) { throw 'Latest release verification failed.' }
    Write-Host $live.html_url
} else { Write-Host "Draft = $($release.isDraft). No publication requested." }
