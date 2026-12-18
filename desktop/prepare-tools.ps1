#requires -Version 7.3
[CmdletBinding()]
param(
    [string]$FromRuntime,
    [string]$Cache=(Join-Path $env:TEMP 'YQMediaTools-v1.0.0')
)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$root=(Resolve-Path -LiteralPath "$PSScriptRoot\..").Path
$native=Join-Path $root 'native'
$manifest=Get-Content -LiteralPath "$root\SHA256SUMS.txt"
$names=@('yt-dlp.exe','ffmpeg.exe','ffprobe.exe')
$hashes=@{}
$pending=@()
foreach ($name in $names) {
    $line=@($manifest|Where-Object {$_.EndsWith("  native/$name")})
    if ($line.Count -ne 1 -or $line[0] -notmatch '^([0-9a-f]{64})  native/') { throw "Missing SHA-256 for $name" }
    $hashes[$name]=$Matches[1]
    $target=Join-Path $native $name
    if (Test-Path -LiteralPath $target) {
        if ((Get-FileHash -LiteralPath $target).Hash -ne $hashes[$name]) { throw "Existing $name differs. No files were overwritten." }
    } else { $pending+=$name }
}
if ($pending.Count -eq 0) { Write-Host 'All media tools verified.'; return }

function Get-YQDependency([string]$Url,[string]$Expected,[string]$Suffix,[long]$Bytes) {
    $destination=Join-Path $Cache "$Expected.$Suffix"
    if (!(Test-Path -LiteralPath $destination)) {
        $part=$destination+'.partial'
        $limits=@{TimeoutSec=60}
        if ((Get-Command Invoke-WebRequest).Parameters.ContainsKey('OperationTimeoutSeconds')) {
            $limits.OperationTimeoutSeconds=45
        }
        # Resume is a transport optimization only. Verify the entire file before reuse.
        for ($attempt=1; $attempt -le 4; $attempt++) {
            $offset=0
            if (Test-Path -LiteralPath $part) {
                $entry=Get-Item -LiteralPath $part -Force
                if ($entry.PSIsContainer -or $entry.Attributes -band [IO.FileAttributes]::ReparsePoint) {
                    throw 'Unexpected download cache entry.'
                }
                $offset=$entry.Length
                if ($offset -eq $Bytes -and (Get-FileHash -LiteralPath $part).Hash -eq $Expected) { break }
                if ($offset -ge $Bytes) {
                    $part=$destination+'.'+[guid]::NewGuid().ToString('N')+'.partial'
                    $offset=0
                }
            }
            Write-Host "Fetching $Suffix dependency, attempt $attempt/4, $offset of $Bytes bytes cached."
            try {
                Invoke-WebRequest -Uri $Url -OutFile $part -Resume -Headers @{Accept='application/octet-stream'} -MaximumRedirection 6 @limits
            } catch {
                if ($attempt -eq 4) { throw 'GitHub download failed. Retry to resume or use -FromRuntime to supply verified local tools.' }
                continue
            }
            if ((Get-Item -LiteralPath $part).Length -eq $Bytes) { break }
        }
        if ((Get-Item -LiteralPath $part).Length -ne $Bytes -or (Get-FileHash -LiteralPath $part).Hash -ne $Expected) {
            throw 'Incomplete download or invalid SHA-256. No executable was installed.'
        }
        [IO.File]::Move($part,$destination)
    }
    if ((Get-FileHash -LiteralPath $destination).Hash -ne $Expected) { throw 'Cached download does not match the recorded hash.' }
    return $destination
}

$files=@{}
if ($FromRuntime) {
    $runtime=(Resolve-Path -LiteralPath $FromRuntime).Path
    foreach ($name in $pending) { $files[$name]=Join-Path $runtime $name }
} else {
    [IO.Directory]::CreateDirectory($Cache)|Out-Null
    if ('yt-dlp.exe' -in $pending) {
        $files['yt-dlp.exe']=Get-YQDependency 'https://github.com/yt-dlp/yt-dlp/releases/download/2026.12.12/yt-dlp.exe' $hashes['yt-dlp.exe'] 'exe' 23676803
    }
    if ('ffmpeg.exe' -in $pending -or 'ffprobe.exe' -in $pending) {
        $file=Get-YQDependency 'https://api.github.com/repos/FFmpeg-Builds/FFmpeg-Builds/releases/assets/891104819' '6f763ca5672d0f90b13d3457894a0d4fceb988e384b45aceafb9c3d019257328' 'zip' 170559144
        $archive=[IO.Compression.ZipFile]::OpenRead($file)
        try {
            foreach ($name in 'ffmpeg.exe','ffprobe.exe') {
                if ($name -notin $pending) { continue }
                $entry=@($archive.Entries|Where-Object { $_.Name -ceq $name -and $_.FullName.EndsWith("/bin/$name") })
                if ($entry.Count -ne 1 -or $entry[0].Length -gt 256MB) { throw "Unexpected archive entry for $name" }
                $output=Join-Path $Cache ($hashes[$name]+'.exe')
                if (!(Test-Path -LiteralPath $output)) { [IO.Compression.ZipFileExtensions]::ExtractToFile($entry[0],$output,$false) }
                $files[$name]=$output
            }
        } finally { $archive.Dispose() }
    }
}
foreach ($name in $pending) {
    if ((Get-FileHash -LiteralPath $files[$name]).Hash -ne $hashes[$name]) { throw "Invalid tool hash for $name" }
}
[IO.Directory]::CreateDirectory($native)|Out-Null
foreach ($name in $pending) {
    $target=Join-Path $native $name
    [IO.File]::Copy($files[$name],$target,$false)
    if ((Get-FileHash -LiteralPath $target).Hash -ne $hashes[$name]) { throw "Copy verification failed for $name" }
}
Write-Host 'All three media tools verified. No application installed.'
