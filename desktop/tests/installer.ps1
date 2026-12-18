# Test-only Inno build. It has a unique AppId and its program files and
# shortcuts are confined to a newly allocated private temp directory.
$testId='YQTest'+[guid]::NewGuid().ToString('N')
$testRoot=[IO.Path]::GetFullPath((Join-Path $stage $testId))
if (!$testRoot.StartsWith([IO.Path]::GetFullPath($stage).TrimEnd('\')+'\',[StringComparison]::OrdinalIgnoreCase)) { throw 'Unexpected test directory' }
$reg="HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\$($testId)_is1"
$install=Join-Path $testRoot 'Program'
$installer=Join-Path $testRoot "YQVideoDownloader-Setup-$($product.Version)-x64.exe"
if ((Test-Path -LiteralPath $reg) -or (Test-Path -LiteralPath $testRoot)) { throw 'Fixture already exists.' }
New-Item -ItemType Directory -Path $testRoot | Out-Null
Invoke-YQInstallerCompiler $testRoot $testRoot $testId
function Invoke-YQTestWizard([string]$Program,[string]$Step, [string[]]$Extra=@()) {
    $target=[IO.Path]::GetFullPath($Program)
    if (!$target.StartsWith($testRoot+'\',[StringComparison]::OrdinalIgnoreCase)) { throw 'Outside the private fixture.' }
    $opts=@('/VERYSILENT','/NORESTART','/SUPPRESSMSGBOXES',('/LOG="'+$testRoot+'\'+$Step+'.log"')) + $Extra
    $p=Start-Process -FilePath $target -ArgumentList $opts -WorkingDirectory $testRoot -WindowStyle Hidden -PassThru
    if (!$p.WaitForExit(90000)) { throw "Timed out during $Step" }
    return $p.ExitCode
}
function Test-YQInstalledFiles {
    $manifest=Get-Content -LiteralPath "$portable\SHA256SUMS.txt"
    foreach ($line in $manifest) {
        $path=Join-Path $install $line.Substring(66)
        if ((Get-FileHash -LiteralPath $path).Hash -ne $line.Substring(0,64)) { throw "Installed file mismatch: $path" }
    }
    if ((Get-FileHash -LiteralPath "$install\SHA256SUMS.txt").Hash -ne (Get-FileHash -LiteralPath "$portable\SHA256SUMS.txt").Hash) { throw 'Installed manifest mismatch.' }
    Write-Host "Verified all $($manifest.Count+1) installed files"
}

function Test-YQRegistration {
    $row=Get-ItemProperty -LiteralPath $reg
    if ($row.DisplayVersion -ne $product.Version -or $row.DisplayName -ne 'YQ视频下载器' -or
        $row.InstallLocation.TrimEnd('\') -ne $install -or $row.UninstallString.Trim('"') -ne $expectedUninstaller -or
        !(Test-Path -LiteralPath $expectedUninstaller) -or !(Test-Path -LiteralPath "$install\maintenance\unins000.dat")) {
        throw 'Unexpected uninstall registration'
    }
    $shell=New-Object -ComObject WScript.Shell
    foreach ($link in @('Menu\YQ视频下载器.lnk','Menu\卸载 YQ视频下载器.lnk','Desktop\YQ视频下载器.lnk')) {
        $path=Join-Path $testRoot $link
        if (!(Test-Path -LiteralPath $path)) { throw "Missing shortcut: $link" }
        $target=if ($link -like 'Menu\卸载*') { $expectedUninstaller } else { "$install\YQ视频下载器.exe" }
        $shortcut=$shell.CreateShortcut($path)
        if ($shortcut.TargetPath -ne $target -or $shortcut.WorkingDirectory.TrimEnd('\') -ne $install) {
            throw "Incorrect shortcut destination: $link"
        }
    }
    Write-Host 'Verified installed version, uninstaller and 3 shortcuts.'
}
function Invoke-YQTestUninstall([string]$Step) {
    if ((Invoke-YQTestWizard $expectedUninstaller $Step) -ne 0) { throw 'Test uninstall failed' }
    for ($count=0; $count -lt 20 -and (Test-Path -LiteralPath $expectedUninstaller);$count++) { Start-Sleep -Milliseconds 300 }
    if ((Test-Path -LiteralPath $reg) -or (Test-Path -LiteralPath $expectedUninstaller) -or
        @(Get-ChildItem -LiteralPath $testRoot -Recurse -Filter '*.lnk').Count -ne 0) { throw 'Uninstall left application registrations' }
}

# Check the real first-run path before installing anything in the private fixture.
$moveTarget=Join-Path $testRoot '迁移 测试\YQ'
if ($TestUI) { & "$PSScriptRoot\wizard-ui.ps1" -CheckLocation }
$expectedUninstaller = Join-Path $install 'maintenance\unins000.exe'
if ((Invoke-YQTestWizard $installer 'default' @('/DIR="'+$install+'"')) -ne 0) { throw 'Initial installation failed.' }
Test-YQRegistration
Test-YQInstalledFiles
if ($TestUI) {
    $note=Join-Path $install 'my.note'
    [IO.File]::WriteAllText($note,'test-data')
    & "$PSScriptRoot\wizard-ui.ps1"
    if ([IO.File]::ReadAllText($note) -ne 'test-data') { throw 'Relocation changed an unrelated file.' }
    $install=$moveTarget
    $expectedUninstaller=Join-Path $install 'maintenance\unins000.exe'
    Test-YQRegistration
    Test-YQInstalledFiles
}
Invoke-YQTestUninstall 'remove-default'
# Preflight may have created the new location before Setup recorded its files.
if ((Test-Path -LiteralPath $install) -and
    (!$TestUI -or @(Get-ChildItem -LiteralPath $install -Force).Count)) { throw 'Default install left files.' }

$occupied = Join-Path $testRoot '已有文件'
New-Item -ItemType Directory -Path $occupied | Out-Null
[IO.File]::WriteAllText("$occupied\使用说明.txt",'original')
function Test-YQOccupiedDirectory([string]$Step) {
    if ((Invoke-YQTestWizard $installer $Step @('/DIR="'+$occupied+'"')) -eq 0 -or
        [IO.File]::ReadAllText("$occupied\使用说明.txt") -ne 'original' -or
        @(Get-ChildItem -LiteralPath $occupied -Force).Count -ne 1) { throw 'Existing files were not protected.' }
}
Test-YQOccupiedDirectory 'occupied-first'
if (Test-Path -LiteralPath $reg) { throw 'Refused installation created an uninstall entry.' }
$install = Join-Path $testRoot '自定义 位置\YQ视频下载器'
$expectedUninstaller = Join-Path $install 'maintenance\unins000.exe'
New-Item -ItemType Directory -Path $install | Out-Null
if ((Invoke-YQTestWizard $installer 'custom' @('/DIR="'+$install+'"')) -ne 0) { throw 'Custom installation failed.' }
Test-YQInstalledFiles
Test-YQOccupiedDirectory 'occupied-upgrade'
$other = Join-Path $testRoot '未确认的安装位置'
if ((Invoke-YQTestWizard $installer 'silent-move' @('/DIR="'+$other+'"')) -eq 0 -or
    (Test-Path -LiteralPath "$other\YQ视频下载器.exe")) { throw 'Silent setup relocated an existing installation.' }
Write-Host 'Verified silent setup cannot confirm a location change.'
Test-YQRegistration
$preserve=@("$install\unrelated.note","$install\runtime\download.mp4","$testRoot\saved.settings","$testRoot\paused.queue")
if ($TestUI) { & "$PSScriptRoot\installed-ui.ps1" }
foreach ($item in $preserve) { [IO.File]::WriteAllText($item,'test-data') }
$mutex = [Threading.Mutex]::new($false, "Local\$testId.AppRunning")
try {
    if ((Invoke-YQTestWizard $installer 'busy') -eq 0) { throw 'Expected install to stop while a copy is running' }
    if ((Invoke-YQTestWizard $expectedUninstaller 'busy-uninstall') -eq 0) { throw 'Expected uninstall to stop while a copy is running' }
    Write-Host 'Running app prevented install and uninstall.'
} finally { $mutex.Dispose() }
Test-YQInstalledFiles
if ((Invoke-YQTestWizard $installer 'repair') -ne 0) { throw 'Repair installation failed' }
Test-YQRegistration
Test-YQInstalledFiles
if (Test-Path -LiteralPath "$testRoot\Program\YQ视频下载器.exe") { throw 'Repair reverted to the default path.' }
Write-Host 'Verified custom install location, shortcut targets, occupied directory protection and path reuse on repair.'
Invoke-YQTestUninstall 'remove'
foreach ($item in $preserve) {
    if (!(Test-Path -LiteralPath $item) -or [IO.File]::ReadAllText($item) -ne 'test-data') { throw 'Unrelated item changed by installer' }
}
foreach ($file in (Get-ChildItem -LiteralPath $install -File -Recurse)) {
    if ($file.FullName -notin $preserve) { throw "Unexpected leftover: $($file.Name)" }
}
Write-Host 'Verified isolated uninstall, preserved mock download, unrelated file, settings and queue.'
