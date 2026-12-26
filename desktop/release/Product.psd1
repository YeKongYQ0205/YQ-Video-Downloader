@{
    Version = '2.1.0'
    Repository = 'YeKongYQ0205/YQ-Video-Downloader'
    ProductId = 'YQ.VideoDownloader.Windows.x64'
    AppId = 'YQVideoDownloaderDesktop'
    SigningKeyName = 'YQ.VideoDownloader.LocalSigning'
    Notes = @(
        '检索时按 Esc 即可返回首页，后续批次会自动排队。重启后可在「下载管理 → 检索记录」重开作品列表。'
        '批量解析遇到临时网络故障时，自动重试失败项最多 3 次。成功项已选的画质和音轨会保留。'
        '改进大批量选集、检索记录和下载历史的读取。历史记录会隐藏识别出的临时凭据。'
        '修复部分电脑缺少「下载」文件夹时无法启动的问题。遇到损坏的进度记录时，保留原文件并继续恢复其他批次。'
        '修复旧任务恢复后单项状态错位、抖音续传末段误判完成的问题，加强媒体完整性检查。'
    )
}
