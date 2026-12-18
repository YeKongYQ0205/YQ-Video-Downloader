# YQ视频下载器

在 **Windows 11 x64** 上批量下载视频。粘贴哔哩哔哩链接，即可勾选需要的分 P 或番剧分集。抖音仅支持单条视频，可直接粘贴作品链接或分享文案。

## 下载安装

| 安装方式（任选一种） | 下载文件 |
| --- | --- |
| **完整安装包（推荐）**　下载后直接安装 | [YQVideoDownloader-Setup-1.0.1-x64.exe](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/download/v1.0.1/YQVideoDownloader-Setup-1.0.1-x64.exe) |
| **在线安装助手**　联网下载并校验最新正式版 | [YQVideoDownloader-Download.exe](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/latest/download/YQVideoDownloader-Download.exe) |

运行需要 .NET Framework 4.8 或更高版本及 [WebView2 运行时](https://developer.microsoft.com/microsoft-edge/webview2/)。

安装包未做 Windows 代码签名，系统可能显示「未知发布者」。[查看文件校验值](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/download/v1.0.1/SHA256SUMS.txt)

## 主要功能

- **视频与音频**　默认下载带声音的视频，也可只保存 M4A 音频。
- **字幕与封面**　可随视频下载，也可单独保存。字幕以 SRT 格式保存，暂不支持抖音字幕。
- **画质与音轨**　可逐条选择画质、视频编码和音轨，常用设置可存为预设。
- **任务管理**　支持多批次下载、暂停和失败重试。来源支持时可断点续传。
- **文件整理**　可按标题、集号、画质等自动命名，遇到重复内容时可跳过或另存。

## 如何下载视频

1. 在首页粘贴视频或播放列表链接，每行一个，最多 50 个。点击「开始检索」。
2. 勾选视频，选择画质和音轨。若未显示选项，先点击「解析已选」。
3. 点击「下载选中项」，确认保存位置，再点击「开始下载」。

请仅下载有权保存的内容。可用画质、音轨和字幕取决于视频来源及账号权限。

[使用说明（TXT）](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/latest/download/Guide.zh-CN.txt) · [版本记录](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases) · [v1.0.1 源码](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/download/v1.0.1/YQVideoDownloader-Source-1.0.1.zip) · [构建指南](https://github.com/YeKongYQ0205/YQ-Video-Downloader/blob/main/desktop/README.md) · [问题反馈](https://github.com/YeKongYQ0205/YQ-Video-Downloader/issues)
