function New-YQLoginCleaner([string]$Folder,[hashtable]$Config,[switch]$Test) {
    New-Item -ItemType Directory -Path $Folder -Force | Out-Null
    Write-YQBuildInfo -Product $Config -Target "$Folder\BuildInfo.cs"
    $argsForCompiler=@('/nologo','/target:winexe','/platform:x64','/optimize+','/checked+','/codepage:65001','/warnaserror+',
        "/out:$Folder\YQClearLogins.exe","/win32manifest:$cache\app.manifest",
        '/reference:System.dll','/reference:System.Core.dll','/reference:System.Windows.Forms.dll','/reference:System.Drawing.dll',
        "/reference:$portable\runtime\Microsoft.Web.WebView2.Core.dll",
        "$Folder\BuildInfo.cs","$root\desktop\host\ProfilePaths.cs","$releaseDir\UninstallFiles.cs","$releaseDir\ClearLogins.cs")
    if ($Test) {
        $argsForCompiler+=@('/define:LOGIN_TEST',"$root\desktop\tests\LoginFixture.cs")
        foreach ($dll in 'Microsoft.Web.WebView2.Core.dll','WebView2Loader.dll') {
            Copy-Item -LiteralPath "$portable\runtime\$dll" -Destination $Folder
        }
    }
    & $csc @argsForCompiler
    if ($LASTEXITCODE -ne 0) { throw 'Login cleaner compiler failed' }
}

function Invoke-YQInstallerCompiler([string]$OutputDirectory, [string]$TestRoot, [string]$TestId) {
    $product = Import-PowerShellDataFile -LiteralPath "$releaseDir\Product.psd1"
    $appId = $product.AppId
    $payloadBytes = [long](Get-ChildItem -LiteralPath $portable -File -Recurse | Measure-Object -Property Length -Sum).Sum
    $options = @('--no-ide-signtools','--messages-jsonl','--quiet',"--output-dir=$OutputDirectory",
        "--define=ProductVersion=$($product.Version)","--define=Repo=$($product.Repository)",
        "--define=PayloadBytes=$payloadBytes",
        "--define=Payload=$portable","--define=BuildCache=$cache","--define=SmallLogo=$root\desktop\assets\icons\128.png")
    if ($TestRoot) {
        if ($TestId -notmatch '^YQTest[a-f0-9]{32}$') { throw 'Invalid test identifier' }
        $appId = $TestId
        $options += "--define=TestRoot=$TestRoot"
    }
    $cleanerDir = if ($TestRoot) { Join-Path $TestRoot 'LoginTools' } else { Join-Path $stage 'Maintenance' }
    $product.AppId=$appId
    New-YQLoginCleaner -Folder $cleanerDir -Config $product -Test:([bool]$TestRoot)
    $cleaner=Join-Path $cleanerDir 'YQClearLogins.exe'
    $options+=@("--define=LoginCleaner=$cleaner","--define=LoginCleanerHash=$((Get-FileHash -LiteralPath $cleaner).Hash)")
    $options += @("--define=ApplicationId=$appId","$releaseDir\setup.iss")
    & "$compiler\ISCC.exe" @options
    if ($LASTEXITCODE -ne 0) { throw "Inno Setup failed ($LASTEXITCODE)" }
}

function New-YQDownloader([string]$Path,[switch]$Test) {
    $manifest = [IO.File]::ReadAllText("$cache\app.manifest").Replace('YQ.VideoBatch.Desktop','YQ.VideoBatch.Download').Replace('</assembly>',@'
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness>
    </windowsSettings>
  </application>
</assembly>
'@)
    [IO.File]::WriteAllText("$cache\download.manifest",$manifest)
    $options=@('/nologo','/platform:x64','/optimize+','/checked+','/codepage:65001','/warnaserror+',
        "/out:$Path", "/win32icon:$cache\YQ.ico", "/win32manifest:$cache\download.manifest",
        '/reference:System.dll','/reference:System.Core.dll','/reference:System.Web.Extensions.dll',
        '/reference:System.Net.Http.dll','/reference:System.Windows.Forms.dll','/reference:System.Drawing.dll',
        "/resource:$root\desktop\assets\icons\128.png,yq.png")
    if ($Test) {
        $options += @('/target:exe','/define:DOWNLOADTEST',"$root\desktop\tests\ReleaseTests.cs")
    } else { $options += '/target:winexe' }
    $options+=@("$cache\BuildInfo.cs","$releaseDir\ReleaseClient.cs","$releaseDir\Downloader.cs")
    & $csc @options
    if ($LASTEXITCODE -ne 0) { throw 'Downloader compiler failed' }
}
