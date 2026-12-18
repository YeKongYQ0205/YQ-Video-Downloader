#requires -Version 7.0
param([Parameter(Mandatory)][string]$Exe,[Parameter(Mandatory)][string]$Tools,[string]$Online)
$ErrorActionPreference = 'Stop'
$dir = [IO.Path]::GetDirectoryName($Exe)
$profile = Join-Path $dir 'test-profile'
New-Item -ItemType Directory -Path $profile | Out-Null
$env:YQ_TEST_PROFILE = $profile
$env:YQ_TEST_KEY = [guid]::NewGuid().ToString('N')
$env:VB_BIN = $Tools
if (!$Online -and $env:YQ_UI_CASE -ne 'douyin-live') { $env:NO_PROXY = '*' }
Write-Host "Testing in $profile"
$sample = Join-Path $profile 'fixture.mp4'
& "$Tools\ffmpeg.exe" -nostdin -loglevel error -f lavfi -i 'testsrc2=s=640x360:r=30' -f lavfi -i 'sine=frequency=440:sample_rate=44100' -t 6 -c:v mpeg4 -q:v 3 -c:a aac -movflags +faststart $sample
if ($LASTEXITCODE -ne 0) { throw 'Cannot generate the local test clip' }
foreach ($rendition in @('low','high')) {
    $height = if ($rendition -eq 'low') { 180 } else { 360 }
    $bitrate = if ($rendition -eq 'low') { '250k' } else { '1000k' }
    & "$Tools\ffmpeg.exe" -nostdin -loglevel error -i $sample -t 2 -vf "scale=-2:$height" -c:v libopenh264 -b:v $bitrate -c:a aac -f mpegts "$profile\$rendition.ts"
    if ($LASTEXITCODE -ne 0) { throw "Could not create the $rendition rendition" }
}
$focused = !$Online -and $env:YQ_UI_CASE -in 'layout','media','tracks','plan','drops','folders','batch-folders','login','login-live','douyin','douyin-live','douyin-resume','multi','destination'
$steps = if ($Online) { "online-$Online" }
    elseif ($env:YQ_UI_CASE -eq 'douyin-resume') { 'douyin-pause','douyin-resume' }
    elseif ($env:YQ_UI_CASE -eq 'multi') { 'multi','multi-restart' }
    elseif ($env:YQ_UI_CASE -eq 'destination') { 'destination','destination-restart' }
    elseif ($focused) { $env:YQ_UI_CASE }
    else { 'first','restart','douyin','douyin-pause','douyin-resume','multi','multi-restart','plan','media','tracks','destination','destination-restart' }
if ($steps -contains 'tracks') {
    # Distinct sample rates identify each source even after a lossless remux.
    New-Item -ItemType Directory -Path "$profile\dash" | Out-Null
    Push-Location -LiteralPath "$profile\dash"
    try {
        & "$Tools\ffmpeg.exe" -nostdin -v error -f lavfi -i 'testsrc2=size=480x270:rate=24:duration=3' `
            -f lavfi -i 'sine=frequency=320:sample_rate=32000:duration=3' -f lavfi -i 'sine=frequency=880:sample_rate=48000:duration=3' `
            -map 0:v -map 1:a -map 2:a -c:v libopenh264 -b:v 600k -c:a aac -b:a:0 64k -b:a:1 192k -ac 2 `
            -f dash -adaptation_sets 'id=0,streams=v id=1,streams=a' tracks.mpd
        if ($LASTEXITCODE -ne 0) { throw 'Cannot generate alternate audio tracks' }
    } finally { Pop-Location }
}
if ($steps -contains 'douyin' -or $steps -contains 'douyin-pause') {
    & "$Tools\ffmpeg.exe" -nostdin -v error -f lavfi -i 'testsrc2=s=720x1280:r=12:duration=2' -f lavfi -i 'sine=frequency=440:duration=2' -c:v libopenh264 -b:v 1900k -threads 2 -c:a aac -shortest "$profile\vertical.mp4"
    if ($LASTEXITCODE -ne 0) { throw 'Cannot generate vertical video' }
}
foreach ($step in $steps) {
    $env:YQ_TEST_PHASE = $step
    $process = Start-Process -FilePath $Exe -WindowStyle Hidden -WorkingDirectory $dir -PassThru
    $limit = if ($Online -eq 'previous') { 660000 } elseif ($step -eq 'tracks') { 260000 } else { 170000 }
    if (!$process.WaitForExit($limit)) {
        [void]$process.CloseMainWindow()
        throw "Desktop $step timed out, check $profile"
    }
    if (Test-Path -LiteralPath "$profile\startup-error.txt") { throw (Get-Content -LiteralPath "$profile\startup-error.txt" -Raw) }
    $report = Join-Path $profile "$step.txt"
    if (!(Test-Path -LiteralPath $report)) { throw "Missing $step test report, process exited $($process.ExitCode)" }
    Get-Content -LiteralPath $report
    if ($process.ExitCode -ne 0 -or (Get-Content -LiteralPath $report -Tail 1) -ne 'PASS') {
        throw "$step failed ($($process.ExitCode))"
    }
}
function Assert-NoCheckpoints {
    $state = Join-Path $profile 'DSH-Go\VideoBatchDesktop'
    if (Test-Path -LiteralPath "$state\active") { throw 'Legacy checkpoint still present' }
    if ((Test-Path -LiteralPath "$state\batches") -and (Get-ChildItem -LiteralPath "$state\batches" -Force)) {
        throw 'Batch checkpoint still present'
    }
}
if ($steps -contains 'destination-restart') {
    $expectedHash = (Get-FileHash -LiteralPath $sample).Hash
    foreach ($folder in '本次位置','新默认位置') {
        $saved = @(Get-ChildItem -LiteralPath "$profile\$folder" -File -Filter '*.mp4' -Recurse)
        $expectedCount = if ($folder -eq '本次位置') { 2 } else { 1 }
        if ($saved.Count -ne $expectedCount) { throw "Wrong file count in $folder" }
        foreach ($file in $saved) {
            if ((Get-FileHash -LiteralPath $file.FullName).Hash -ne $expectedHash) { throw "Wrong file content in $folder" }
        }
    }
    if (Test-Path -LiteralPath "$profile\初始下载目录") { throw 'Unexpected output at the old default' }
    if (Test-Path -LiteralPath "$profile\离线目录") { throw 'Recreated a missing recent destination' }
    Assert-NoCheckpoints
    Write-Host 'Verified recent folder reuse after restart, saved default, per-batch folders and three byte-identical media files.'
}
if ($steps -contains 'douyin-resume') {
    $saved = @(Get-ChildItem -LiteralPath "$profile\抖音续传" -File -Filter '*.mp4' -Recurse)
    if ($saved.Count -ne 1 -or (Get-FileHash -LiteralPath $saved[0].FullName).Hash -ne (Get-FileHash -LiteralPath "$profile\vertical.mp4").Hash) {
        throw 'Wrong bytes, duplicate or missing file after Douyin restart'
    }
    Assert-NoCheckpoints
    Write-Host 'Verified renewed player URL, exact byte offset, identical vertical MP4 and checkpoint cleanup after restart.'
}
if ($steps -contains 'multi-restart') {
    $requests = Get-Content -LiteralPath "$profile\requests.txt"
    foreach ($name in 'a','b') {
        $folder = if ($name -eq 'a') { '首批位置' } else { '并行下载' }
        $saved = @(Get-ChildItem -LiteralPath "$profile\$folder" -File -Filter '*.mp4' -Recurse)
        if ($saved.Count -ne 1 -or (Get-FileHash -LiteralPath $saved[0].FullName).Hash -ne (Get-FileHash -LiteralPath $sample).Hash) {
            throw "Incorrect content or destination for batch $name"
        }
        $n = Get-Content -LiteralPath "$profile\partial-multi-$name.txt"
        if (!($requests -like "multi-restart /batch-$name.mp4 bytes=$n-*")) { throw "Batch $name did not resume at $n" }
        Write-Host "Verified isolated output and exact byte offset $n for batch $name."
    }
    Assert-NoCheckpoints
}
if ($steps -contains 'media') {
    $audio=@(Get-ChildItem "$profile\媒体选择" -File -Recurse -Filter '*.m4a')
    $movie=@(Get-ChildItem "$profile\媒体选择" -File -Recurse -Filter '*.mp4')
    if ($audio.Count -ne 1 -or $movie.Count -ne 1) { throw 'Unexpected number of M4A or MP4 files' }
    $streams=@(& "$Tools\ffprobe.exe" -v error -show_entries stream=codec_type -of csv=p=0 $audio[0].FullName)
    if ($LASTEXITCODE -ne 0 -or $streams.Count -ne 1 -or $streams[0] -ne 'audio') { throw 'M4A must contain exactly one audio stream' }
    $codecs=@(& "$Tools\ffprobe.exe" -v error -show_entries stream=codec_name -of csv=p=0 $movie[0].FullName)
    if ($LASTEXITCODE -ne 0 -or $codecs -notcontains 'h264' -or $codecs -notcontains 'aac') { throw 'Expected H264 and AAC' }
    Assert-NoCheckpoints
    Write-Host 'Verified M4A only, subtitles, covers, selected H264 with AAC and cleanup.'
}
if ($steps -contains 'tracks') {
    foreach ($name in 'highest*.mp4','lower*.mp4','separate*.m4a','automatic*.m4a','pref-*64 kbps*.mp4','sound-*64 kbps*.m4a') {
        $saved=@(Get-ChildItem -LiteralPath "$profile\音轨选择" -File -Recurse -Filter $name)
        if ($saved.Count -ne 1) { throw "Expected one $name file" }
        $streams=& "$Tools\ffprobe.exe" -v error -show_entries stream=codec_name,codec_type,sample_rate -of json $saved[0].FullName | ConvertFrom-Json
        $audio=@($streams.streams | Where-Object codec_type -eq 'audio')
        $videos=@($streams.streams | Where-Object codec_type -eq 'video')
        $rate=if ($name -like 'highest*' -or $name -like 'automatic*') { 48000 } else { 32000 }
        $count=if ($name -like '*.m4a') { 0 } else { 1 }
        if ($LASTEXITCODE -ne 0 -or $audio.Count -ne 1 -or $audio[0].codec_name -ne 'aac' -or $audio[0].sample_rate -ne $rate -or
            $videos.Count -ne $count -or ($count -and $videos[0].codec_name -ne 'h264')) { throw "Wrong selected audio or video in $name" }
        Write-Host "Verified $name with $rate Hz AAC and $count video stream(s)."
    }
    Assert-NoCheckpoints
}
if ($Online -or $focused) { return }
$files = @(Get-ChildItem -LiteralPath "$profile\保存位置" -File -Filter '*.mp4' -Recurse)
if ($files.Count -ne 3) { throw "Expected exactly 3 saved videos, got $($files.Count)" }
$verified = 0
$renditions = 0
foreach ($video in $files) {
    $streams = & "$Tools\ffprobe.exe" -v error -show_entries stream=codec_type -of csv=p=0 $video.FullName
    if ($LASTEXITCODE -ne 0 -or $streams -notcontains 'audio' -or $streams -notcontains 'video') { throw 'Missing audio/video in output' }
    if ((Get-FileHash -LiteralPath $video.FullName).Hash -eq (Get-FileHash -LiteralPath $sample).Hash) {
        $verified++
    } else {
        $resolution = & "$Tools\ffprobe.exe" -v error -select_streams v:0 -show_entries stream=width,height -of csv=p=0 $video.FullName
        if ($LASTEXITCODE -ne 0 -or $resolution -ne '320,180') { throw "Quality choice not applied: $resolution" }
        $renditions++
    }
}
if ($verified -ne 2 -or $renditions -ne 1) { throw 'Some downloads are missing or duplicated' }
$requests = Get-Content -LiteralPath "$profile\requests.txt"
foreach ($step in 'item','batch','restart') {
    $n = Get-Content -LiteralPath "$profile\partial-$step.txt"
    $phase = if ($step -eq 'restart') { 'restart' } else { 'first' }
    if (!($requests -like "$phase /long.mp4 bytes=$n-*")) { throw "No HTTP Range resume from byte $n on $step" }
    Write-Host "Verified HTTP Range at byte $n ($step)."
}
Assert-NoCheckpoints
Write-Host 'Verified 2 identical MP4 files, one 320x180 HLS selection, audio/video, HTTP Range resume and cleanup.'
