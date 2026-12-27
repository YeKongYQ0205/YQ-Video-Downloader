#requires -Version 7.0
param([Parameter(Mandatory)][string]$Exe,[Parameter(Mandatory)][string]$Tools,[string]$Online,[switch]$SearchOnly)
$ErrorActionPreference = 'Stop'
$dir = [IO.Path]::GetDirectoryName($Exe)
$profile = Join-Path $dir $(if ($SearchOnly -or $env:YQ_UI_CASE -eq 'search') { 'search-profile' } else { 'test-profile' })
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
$focused = !$Online -and $env:YQ_UI_CASE -in 'faults','diagnostics','layout','media','tracks','plan','drops','folders','batch-folders','login','login-live','space','space-live','douyin','douyin-works','douyin-embedded','douyin-timer','douyin-live','douyin-resume','multi','destination'
$steps = if ($Online) { "online-$Online" }
    elseif ($SearchOnly -or $env:YQ_UI_CASE -eq 'search') { 'search-queue','search-restart','search-final','search-picks','search-verify','search-cleared' }
    elseif ($env:YQ_UI_CASE -eq 'faults') { 'runtime-missing','profile-denied','runtime-unavailable','startup-timeout','renderer-exit','engine-offline' }
    elseif ($env:YQ_UI_CASE -eq 'resolution') { 'resolution' }
    elseif ($env:YQ_UI_CASE -eq 'douyin-resume') { 'douyin-pause','douyin-resume' }
    elseif ($env:YQ_UI_CASE -eq 'douyin-record') { 'douyin-record' }
    elseif ($env:YQ_UI_CASE -eq 'douyin-gallery') { 'douyin-gallery' }
    elseif ($env:YQ_UI_CASE -eq 'multi') { 'multi','multi-restart' }
    elseif ($env:YQ_UI_CASE -eq 'space') { 'space','space-migrate','space-restart' }
    elseif ($env:YQ_UI_CASE -eq 'follow-live') { 'follow-live','follow-restart' }
    elseif ($env:YQ_UI_CASE -eq 'destination') { 'destination','destination-restart' }
    elseif ($env:YQ_UI_CASE -eq 'episodes') { 'episodes' }
    elseif ($env:YQ_UI_CASE -eq 'history') { 'local-history','history-restart' }
    elseif ($env:YQ_UI_CASE -eq 'queue-v14') { 'queue-v14' }
    elseif ($env:YQ_UI_CASE -eq 'recovery') { 'recovery' }
    elseif ($focused) { $env:YQ_UI_CASE }
    else { 'first','restart','douyin','douyin-pause','douyin-resume','multi','multi-restart','plan','media','tracks','destination','destination-restart','space','space-migrate','space-restart','episodes','local-history','history-restart','queue-v14','douyin-works','douyin-record','follow-live','follow-restart','douyin-embedded' }
if ($steps -contains 'first') { $steps += 'resolution','recovery' }
if ($steps -contains 'douyin-record' -or $steps -contains 'douyin-timer' -or $steps -contains 'douyin-embedded') {
    & "$Tools\ffmpeg.exe" -nostdin -v error -f lavfi -i 'testsrc2=s=480x270:r=18:duration=8' -f lavfi -i 'anullsrc=sample_rate=44100:channel_layout=stereo:duration=8' -c:v libopenh264 -b:v 580k -threads 2 -c:a aac -shortest "$profile\live-fixture.mp4"
    if ($LASTEXITCODE -ne 0) { throw 'Cannot generate live fixture' }
}
if ($steps -contains 'search-picks') {
    New-Item -ItemType Directory -Path "$profile\dash" | Out-Null
    Push-Location -LiteralPath "$profile\dash"
    try {
        & "$Tools\ffmpeg.exe" -nostdin -v error -f lavfi -i 'testsrc2=size=640x360:rate=24:duration=3' `
            -f lavfi -i 'sine=frequency=320:sample_rate=32000:duration=3' -f lavfi -i 'sine=frequency=880:sample_rate=48000:duration=3' `
            -map 0:v -map 0:v -map 1:a -map 2:a -c:v libopenh264 -b:v:0 800k -b:v:1 250k -filter:v:1 scale=320:180 `
            -c:a aac -b:a:0 64k -b:a:1 192k -ac 2 -f dash -adaptation_sets 'id=0,streams=v id=1,streams=a' tracks.mpd
        if ($LASTEXITCODE -ne 0) { throw 'Cannot generate the selection fixture' }
    } finally { Pop-Location }
}
if ($steps -contains 'tracks' -or $steps -contains 'resolution') {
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
if ($steps -contains 'douyin' -or $steps -contains 'douyin-pause' -or $steps -contains 'douyin-works' -or $steps -contains 'douyin-gallery') {
    & "$Tools\ffmpeg.exe" -nostdin -v error -f lavfi -i 'testsrc2=s=720x1280:r=12:duration=2' -f lavfi -i 'sine=frequency=440:duration=2' -c:v libopenh264 -b:v 1900k -threads 2 -c:a aac -shortest "$profile\vertical.mp4"
    if ($LASTEXITCODE -ne 0) { throw 'Cannot generate vertical video' }
}
foreach ($step in $steps) {
    if ($step -eq 'space-migrate') {
        # Simulate a pre-1.2 profile that only has the WebView preference.
        Rename-Item -LiteralPath "$profile\startup-theme.txt" -NewName 'startup-theme-before-migration.txt'
    }
    $env:YQ_TEST_PHASE = $step
    $testExe=$Exe
    if($step -eq 'runtime-missing'){
        $testExe=Join-Path $profile 'without-runtime.exe'
        Copy-Item -LiteralPath $Exe -Destination $testExe
    }
    if($step -eq 'engine-offline'){
        $env:YQ_TEST_RECONNECT=$env:YQ_TEST_ENGINE
        $env:YQ_TEST_ENGINE=Join-Path $profile 'absent-engine.exe'
    }
    $process = Start-Process -FilePath $testExe -WindowStyle Hidden -WorkingDirectory $dir -PassThru
    $limit = if ($Online -eq 'previous') { 660000 } elseif ($step -in 'tracks','douyin-timer','douyin-live','douyin-embedded') { 260000 } else { 170000 }
    if (!$process.WaitForExit($limit)) {
        [void]$process.CloseMainWindow()
        throw "Desktop $step timed out, check $profile"
    }
    if ($step -in 'runtime-missing','profile-denied','runtime-unavailable','startup-timeout','renderer-exit'){
        $report=Join-Path $profile 'startup-error.txt'
        $safe=Get-Content -LiteralPath $report -Raw -Encoding UTF8
        if($process.ExitCode -ne 1 -or !$safe.Contains($step) -or $safe -match 'https?:|[a-z]:\\|\\\\|@|\.exe|\.dll'){throw "Invalid native diagnostic for $step"}
        Rename-Item -LiteralPath $report -NewName "$step.report.txt"
        Write-Host "OK  $step isolated failure handled without showing raw errors"
        continue
    }
    if (Test-Path -LiteralPath "$profile\startup-error.txt") { throw (Get-Content -LiteralPath "$profile\startup-error.txt" -Raw) }
    $report = Join-Path $profile "$step.txt"
    if (!(Test-Path -LiteralPath $report)) { throw "Missing $step test report, process exited $($process.ExitCode)" }
    Get-Content -LiteralPath $report
    if ($process.ExitCode -ne 0 -or (Get-Content -LiteralPath $report -Tail 1) -ne 'PASS') {
        throw "$step failed ($($process.ExitCode))"
    }
}
if ($steps -contains 'search-queue') {
    $saved = @(Get-ChildItem -LiteralPath "$profile\保存位置" -File -Filter '*.mp4' -Recurse)
    $direct=@($saved | Where-Object Name -NotLike 'pick-*')
    $picked=@($saved | Where-Object Name -Like 'pick-*')
    if ($direct.Count -ne 1 -or (Get-FileHash -LiteralPath $direct[0].FullName).Hash -ne (Get-FileHash -LiteralPath $sample).Hash) {
        throw 'Restoring a saved search must download just the selected media and preserve the original bytes.'
    }
    if ($picked.Count -ne 1) { throw 'Expected one selected rendition' }
    $media=& "$Tools\ffprobe.exe" -v error -show_entries stream=codec_type,height,sample_rate -of json $picked[0].FullName | ConvertFrom-Json
    $video=@($media.streams | Where-Object codec_type -eq 'video')
    $audio=@($media.streams | Where-Object codec_type -eq 'audio')
    if ($LASTEXITCODE -or $video.Count -ne 1 -or $video[0].height -ne 180 -or $audio.Count -ne 1 -or $audio[0].sample_rate -ne '32000') {
        throw 'Restored download did not match the chosen video and audio tracks.'
    }
    Write-Host 'Verified queue recovery, retention, explicit clearing and selective download with 180p video and 32 kHz audio.'
    return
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
if ($steps -contains 'douyin-record' -or $steps -contains 'douyin-timer' -or $steps -contains 'follow-live') {
    $paths=@()
    if ($steps -contains 'douyin-record' -or $steps -contains 'douyin-timer') { $paths+="$profile\直播默认" }
    if ($steps -contains 'follow-live') {
        $paths+=@("$profile\关注默认","$profile\关注单独")
        $single=@(Get-ChildItem -LiteralPath "$profile\关注单独" -File -Recurse -Filter '*.mkv')
        $defaults=@(Get-ChildItem -LiteralPath "$profile\关注默认" -File -Recurse -Filter '*.mkv')
        if ($single.Count -ne 1 -or $defaults.Count -ne 5) { throw "Followed room output counts differ. Individual $($single.Count), default $($defaults.Count)" }
        Write-Host "Verified manual, scheduled, automatic and post-restart capture in global and individual directories."
    }
    if ($steps -contains 'douyin-record') { $paths+="$profile\录制位置" }
    $segments=@(Get-ChildItem -LiteralPath $paths -Filter '*.mkv' -Recurse -File)
    if (@(Get-ChildItem -LiteralPath $paths -Filter '*.part' -Recurse -File).Count) { throw 'Unexpected raw live part' }
    if ($steps -contains 'douyin-record' -and $segments.Count -lt 6) { throw 'Expected independently playable recordings' }
    if ($steps -contains 'douyin-record' -and $env:YQ_LIVE_STRESS -eq '1') {
        foreach ($room in 600..611) {
            if (@($segments | Where-Object Name -eq "抖音直播 $room - 0001.mkv").Count -ne 1) {throw "Missing recording in room $room"}
        }
    }
    $history=@((Get-Content -LiteralPath "$profile\DSH-Go\VideoBatchDesktop\history.json" -Raw | ConvertFrom-Json) | Where-Object { $_.PSObject.Properties['mode'] -and $_.mode -eq 'live' })
    if ($history.Count -ne $segments.Count) {throw 'Recording history count mismatch'}
    foreach ($part in $segments) {
        $saved=@($history | Where-Object { $_.id -eq $part.Directory.Name -and $_.file.name -eq $part.Name })
        if ($saved.Count -ne 1 -or $saved[0].file.sha256 -ne (Get-FileHash -LiteralPath $part.FullName -Algorithm SHA256).Hash) {throw 'History digest mismatch'}
        $probe=& "$Tools\ffprobe.exe" -v error -show_entries 'stream=codec_type,width,height:format=duration' -of json $part.FullName | ConvertFrom-Json
        if ($LASTEXITCODE -ne 0 -or 'audio' -notin $probe.streams.codec_type -or 'video' -notin $probe.streams.codec_type -or [double]$probe.format.duration -le 0) { throw 'Live recording is missing audio, video or duration' }
    }
    Write-Host "Verified $($segments.Count) seekable live segments with audio and video."
}
if ($steps -contains 'douyin-timer') {
    $parts=@($segments | Where-Object Name -like '抖音直播 123456 -*' | Sort-Object FullName)
    if (@($segments | Where-Object Name -like '抖音直播 6789 -*').Count -ne 1) {throw 'Wall clock recording missing'}
    if ($parts.Count -ne 2) {throw "Expected two minute-long parts, got $($parts.Count)"}
    foreach ($part in $parts) {
        $probe=& "$Tools\ffprobe.exe" -v error -count_frames -show_entries 'stream=codec_type,nb_read_frames:format=duration' -of json $part.FullName | ConvertFrom-Json
        $frames=($probe.streams|Where-Object codec_type -eq 'video').nb_read_frames
        if ($LASTEXITCODE -ne 0 -or [double]$probe.format.duration -lt 57 -or [double]$probe.format.duration -gt 63 -or 'audio' -notin $probe.streams.codec_type -or [int]$frames -lt 800) {throw 'Expected actual audio and video across minute boundary'}
        Write-Host "Decoded $frames frames, duration $($probe.format.duration) s."
    }
}
if ($steps -contains 'recovery') {
    $ranges=@(Get-Content -LiteralPath "$profile\recovery-ranges.txt" | Where-Object { $_ })
    $completed=@(Get-ChildItem -LiteralPath "$profile\恢复测试" -File -Filter '*.mp4' -Recurse)
    $offset=[long](Get-Content -LiteralPath "$profile\partial-recovery.txt" -Raw)
    if ($offset -lt 458752 -or $offset -gt 524288 -or $ranges.Count -ne 1 -or $ranges[0] -notlike "bytes=$offset-*" -or $completed.Count -ne 1 -or
        (Get-FileHash -LiteralPath $completed[0].FullName).Hash -ne (Get-FileHash -LiteralPath $sample).Hash) {
        throw 'Recovery must use the original prefix exactly once and produce the original hash.'
    }
    Write-Host "Verified HTTP recovery from byte $offset, live rate adjustment and identical final SHA-256."
}
if ($Online -or $focused -or $env:YQ_UI_CASE -in 'resolution','episodes','history','queue-v14','recovery','douyin-record','douyin-gallery','follow-live') { return }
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
& $PSCommandPath -Exe $Exe -Tools $Tools -SearchOnly
