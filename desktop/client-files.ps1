# One explicit resource list for the desktop build and its installed-client
# checks. Only a test build may link the WebView automation sources.
param([switch]$TestUI)
$ErrorActionPreference = 'Stop'
"/resource:$PSScriptRoot\assets\icons\128.png,web.icon.png"
"/resource:$PSScriptRoot\assets\icons\256.png,startup.icon.png"
"/resource:$PSScriptRoot\assets\icons\32.png,web.icon-small.png"
"/resource:$PSScriptRoot\使用说明.txt,guide.txt"
"/resource:$PSScriptRoot\..\SHA256SUMS.txt,host.tool-pins"
"/resource:$PSScriptRoot\vendor\qrcodegen.js,host.qrcodegen.js"
foreach ($script in @('douyin.js','douyin-playback.js','douyin-live.js','douyin-library.js','bili.js','bili-space.js','bili-qr.js')) {
    "/resource:$PSScriptRoot\host\$script,host.$script"
}
foreach ($asset in @('bili-banner.png','bili-scan.png','bili-tv.gif')) {
    "/resource:$PSScriptRoot\assets\login\$asset,web.$asset"
}
foreach ($asset in @('index.html','app.css','space.css','history.css','douyin.css','live.css','follow.css','search.css','model.js','updates.js','settings.js','diagnostics.js','diagnostics.css','space.js','history.js','douyin.js','douyin-tabs.js','live.js','follow.js','search.js','search-exit.js','app.js')) {
    "/resource:$PSScriptRoot\web\$asset,web.$asset"
}
if ($TestUI) {
    '/define:UITEST'
    foreach ($file in @('DesktopTests.cs','DiagnosticTests.cs','BiliTests.cs','BiliSpaceTests.cs','FollowLiveTests.cs','PickerTests.cs',
        'LayoutTests.cs','DouyinTests.cs','DouyinExtensionTests.cs','BatchTests.cs','EditionTests.cs','SearchTests.cs')) {
        "$PSScriptRoot\tests\$file"
    }
}
"$PSScriptRoot\release\ReleaseClient.cs"
(Get-ChildItem -LiteralPath "$PSScriptRoot\host" -Filter '*.cs' -File).FullName
