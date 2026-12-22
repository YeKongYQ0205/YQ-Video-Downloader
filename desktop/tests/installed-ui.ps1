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
    "/out:$probe","/win32icon:$cache\YQ.ico","/win32manifest:$cache\app.manifest",
    '/reference:System.dll','/reference:System.Core.dll','/reference:System.Web.Extensions.dll',
    '/reference:System.Windows.Forms.dll','/reference:System.Drawing.dll','/reference:System.Net.Http.dll',
    "/reference:$install\runtime\Microsoft.Web.WebView2.Core.dll","/reference:$install\runtime\Microsoft.Web.WebView2.WinForms.dll",
    "$profile\BuildInfo.cs")
$options+=@(& "$root\desktop\client-files.ps1" -TestUI)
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
