# Only the installer compiled with LOGIN_TEST can access these synthetic paths.
if ($testId -notmatch '^YQTest[a-f0-9]{32}$' -or [IO.Path]::GetFileName($testRoot) -cne $testId -or
    ((Get-Item -LiteralPath $testRoot).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
    throw 'Expected a private installation test directory.'
}
$dataRoot=Join-Path $testRoot 'LoginProfiles'
$updateFolder=Join-Path $testRoot 'UpdateTemp\YQVideoDownloader\Updates\1.0.3'
$checkpoint=Join-Path $dataRoot 'batches\20261218-093015-bacdf012'
$settingsFiles=@("$dataRoot\folder.json","$dataRoot\startup-theme.txt","$dataRoot\follow-live.json")
$historyFiles=@("$dataRoot\history.json","$dataRoot\recent-folders.json",
    "$dataRoot\search-results\settings.json","$dataRoot\search-results\20261226-123456-0123abcd.json",
    "$dataRoot\search-results\20261226-123456-0123abcd.picks")
$temporaryFiles=@(
    "$dataRoot\search-results\20261226-123456-0123abcd.picks.tmp",
    "$dataRoot\search-results\20261226-123457-0123abcd.queue","$dataRoot\search-results\20261226-123457-0123abcd.queue.tmp",
    "$dataRoot\search-results\settings.json.tmp","$dataRoot\search-results\20261226-123456-0123abcd.json.tmp",
    "$dataRoot\folder.json.tmp","$dataRoot\history.json.tmp","$dataRoot\recent-folders.json.tmp","$dataRoot\follow-live.json.tmp",
    "$dataRoot\active\task.json","$dataRoot\active\task.json.tmp","$dataRoot\active\parts\legacy.part",
    "$checkpoint\task.json","$checkpoint\parts\01.ids","$checkpoint\parts\01.files.json",
    "$checkpoint\parts\01\video.mp4.part","$checkpoint\parts\01\ready\media.mp4",
    "$updateFolder\.yq-12345678123456781234567812345678.partial","$updateFolder\YQVideoDownloader-Setup-1.0.3-x64.exe"
)
$unrelatedFiles=@(
    "$dataRoot\search-results\保留.queue","$dataRoot\search-results\其他.picks","$dataRoot\search-results\settings.queue",
    "$dataRoot\search-results\保留.json","$dataRoot\search-results\其他.tmp","$dataRoot\search-results\子目录\settings.json",
    "$dataRoot\active\已下载的视频.mp4","$checkpoint\保留.txt","$dataRoot\batches\我的视频\parts\保留.mp4",
    "$dataRoot\保留.tmp","$dataRoot\视频.mp4","$updateFolder\我的文件.partial","$updateFolder\保留.exe",
    "$testRoot\下载目录\作品.mp4","$testRoot\下载目录\同名文件.part","$testRoot\下载目录\作品.srt"
)
function Initialize-YQRemovalData {
    foreach ($file in ($settingsFiles+$historyFiles+$temporaryFiles+$unrelatedFiles)) {
        $null=[IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($file))
        [IO.File]::WriteAllText($file,'test-fixture')
    }
}
function Test-YQRemovalData([switch]$Removed,[switch]$Settings,[switch]$History) {
    foreach ($file in ($settingsFiles+$historyFiles+$temporaryFiles+$unrelatedFiles)) {
        $clear=($Settings -and $file -in $settingsFiles) -or ($History -and $file -in $historyFiles) -or
               ($Removed -and $file -in $temporaryFiles)
        if ($clear) {
            if (Test-Path -LiteralPath $file) { throw "Expected uninstall to clear $file" }
        } elseif (!(Test-Path -LiteralPath $file -PathType Leaf) -or [IO.File]::ReadAllText($file) -cne 'test-fixture') {
            throw "Unexpected change to $file"
        }
    }
    if ($Removed -and ((Test-Path -LiteralPath "$checkpoint\parts") -or (Test-Path -LiteralPath "$dataRoot\active\parts"))) {
        throw 'Temporary download folders remain'
    }
    Write-Host "Verified cleanup: unfinished and temporary=$Removed settings=$Settings history=$History. Unrelated files retained."
}
