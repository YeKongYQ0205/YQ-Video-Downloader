# Run only from installer.ps1 with the unique test key and isolated application.
# No process can launch the user's registered copy from this fixture.
param([switch]$KeepLogins)

if ($testId -notmatch '^YQTest[a-f0-9]{32}$' -or $install -ne (Join-Path $testRoot '自定义 位置\YQ视频下载器') -or
    [IO.Path]::GetFileName($testRoot) -ne $testId) { throw 'No isolated installation found' }
$testProduct=$product.Clone()
$testProduct.AppId=$testId
$probe=Join-Path $install 'CheckInstalled.exe'
$config="$probe.config"
$profile=Join-Path $testRoot $(if ($KeepLogins) { 'UI-Keep' } else { 'UI' })
New-Item -Path $profile -ItemType Directory | Out-Null
Write-YQBuildInfo -Product $testProduct -Target "$profile\BuildInfo.cs"
$options=@('/nologo','/target:winexe','/platform:x64','/optimize+','/checked+','/codepage:65001','/warnaserror+',
    '/define:UITEST',"/out:$probe","/win32icon:$cache\YQ.ico","/win32manifest:$cache\app.manifest",
    '/reference:System.dll','/reference:System.Core.dll','/reference:System.Web.Extensions.dll',
    '/reference:System.Windows.Forms.dll','/reference:System.Drawing.dll','/reference:System.Net.Http.dll',
    "/reference:$install\runtime\Microsoft.Web.WebView2.Core.dll","/reference:$install\runtime\Microsoft.Web.WebView2.WinForms.dll",
    "/resource:$root\desktop\assets\icons\128.png,web.icon.png",
    "/resource:$root\desktop\assets\icons\32.png,web.icon-small.png",
    "/resource:$root\desktop\使用说明.txt,guide.txt",
    "/resource:$root\desktop\host\douyin.js,host.douyin.js",
    "/resource:$root\desktop\host\bili.js,host.bili.js",
    "/resource:$root\desktop\host\bili-qr.js,host.bili-qr.js",
    "/resource:$root\desktop\vendor\qrcodegen.js,host.qrcodegen.js")
foreach ($asset in @('bili-banner.png','bili-scan.png','bili-tv.gif')) {
    $options += "/resource:$root\desktop\assets\login\$asset,web.$asset"
}
foreach ($asset in @('index.html','app.css','model.js','updates.js','settings.js','app.js')) {
    $options += "/resource:$root\desktop\web\$asset,web.$asset"
}
$options+=@("$profile\BuildInfo.cs","$root\desktop\release\ReleaseClient.cs","$PSScriptRoot\DesktopTests.cs",
    "$PSScriptRoot\BiliTests.cs","$PSScriptRoot\PickerTests.cs","$PSScriptRoot\LayoutTests.cs",
    "$PSScriptRoot\DouyinTests.cs","$PSScriptRoot\BatchTests.cs")
$options+=(Get-ChildItem -LiteralPath "$root\desktop\host" -Filter '*.cs').FullName
& $csc @options
if ($LASTEXITCODE -ne 0) { throw 'Installed client test build failed.' }
Copy-Item -LiteralPath "$install\YQ视频下载器.exe.config" -Destination $config
$env:YQ_TEST_PROFILE=$profile
$env:YQ_TEST_KEY=$testId
$env:YQ_TEST_PHASE='installed'
$env:YQ_TEST_KEEP_LOGINS=if ($KeepLogins) { '1' } else { '0' }
# Exercise the maintenance controls with the download engine unavailable.
$env:YQ_TEST_ENGINE=Join-Path $profile 'MissingFixtureEngine.exe'
$runner=Start-Process -FilePath $probe -WorkingDirectory $install -WindowStyle Hidden -PassThru
if (!$runner.WaitForExit(50000)) { throw 'Installed UI timed out.' }
Get-Content -LiteralPath "$profile\installed.txt" | ForEach-Object { Write-Host $_ }
if ($runner.ExitCode -ne 0 -or (Get-Content -LiteralPath "$profile\installed.txt" -Tail 1) -ne 'PASS') {
    throw 'Installed UI checks failed.'
}
# Only move the two files created above, never anything from the installed app.
foreach ($owned in @($probe,$config)) {
    if ([IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($owned)) -ne $install -or
        [IO.Path]::GetFileName($owned) -notin @('CheckInstalled.exe','CheckInstalled.exe.config')) { throw 'Unexpected fixture path' }
    Move-Item -LiteralPath $owned -Destination $profile
}
