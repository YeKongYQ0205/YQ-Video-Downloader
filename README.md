# YQ视频下载器

批量下载哔哩哔哩视频、番剧和抖音视频、图文，也能同时录制多个直播间。粘贴链接即可选集、调画质，或单独保存音频和附件。

**[下载 v2.0.0 完整安装包](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/download/v2.0.0/YQVideoDownloader-Setup-2.0.0-x64.exe)** · [在线安装助手](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/latest/download/YQVideoDownloader-Download.exe) · [更新内容](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/tag/v2.0.0) · [界面预览](#界面预览)

## 安装与升级

首次使用推荐完整安装包。在线安装助手会下载并校验最新正式版。旧版用户可在「设置 → 关于软件」检查更新，或退出软件后直接覆盖安装，无需卸载。

桌面版需要 .NET Framework 4.8 或更高版本和 [WebView2 运行时](https://developer.microsoft.com/microsoft-edge/webview2/)。安装包未做 Windows 代码签名，系统可能显示「未知发布者」。[安装要求](desktop/README.md#构建主程序) · [SHA-256 校验值](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/download/v2.0.0/SHA256SUMS.txt)

## 主要功能

| 场景 | 可以做什么 |
| --- | --- |
| **哔哩哔哩** | 按分 P 或剧集下载。登录后可从收藏夹、追更、稍后再看和观看历史选片，也可搜索 UP 主投稿并跨页多选。 |
| **抖音** | 边看边把作品加入暂存篮，或从投稿、合集、收藏和喜欢列表批量选择。图文按作品分目录保存，图片按原顺序编号，缺图可单张重试。 |
| **直播录制** | 两个平台可同时开录。逐个房间设置画质、分段时长、停止时间和保存目录。断线后尝试重连原场次，另存为新的 MKV 分段。 |
| **关注直播** | 登录哔哩哔哩后，可为关注的主播预约下一场或设置每场自动录制。隐藏到托盘仍会监测，完全退出会清空单次预约。 |
| **下载内容** | 自选画质、编码和音轨，提取 M4A 音频，或单独保存封面、哔哩哔哩字幕（SRT）和抖音文案（TXT）。 |
| **下载管理** | 自定义文件名、自动查重、限速、置顶和失败重试。来源支持时可断点续传。可搜索本地历史、补下附件或重新关联文件。 |

## 快速上手

首页可混合粘贴链接、分享文案、BV 号和 av 号。点「开始检索」或按 `Ctrl + Enter`，一次最多 50 个不同链接，自动去重。

- **下载作品**　勾选作品，按住 `Shift` 可连选分集。点「解析已选」调整画质和音轨，再点「下载选中项」，确认目录后开始下载。
- **录制直播**　勾选正在直播的房间，点「开始录制」。在「下载管理 → 直播录制」中可单独停止并保存某一场。

请仅下载或录制有权保存的内容。可用画质、音轨、字幕和直播流取决于平台及账号权限。

## 界面预览

以下为 v2.0.0 实际界面，账号和作品使用示例数据。点击图片可放大。

| 首页检索 | 选集与画质 |
| --- | --- |
| ![混合输入作品和直播间链接](docs/screenshots/home.png) | ![从摄影课的 16 个分 P 中勾选 4 个，逐项调整画质和音轨](docs/screenshots/selection.png) |
| **抖音视频与图文** | **直播录制** |
| ![同一批次中选择抖音视频和图文](docs/screenshots/downloads.png) | ![为不同直播间选择画质、分段时长和停止方式](docs/screenshots/presets.png) |

[使用说明](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/download/v2.0.0/Guide.zh-CN.txt) · [版本记录](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases) · [v2.0.0 源码](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/download/v2.0.0/YQVideoDownloader-Source-2.0.0.zip) · [构建指南](desktop/README.md) · [问题反馈](https://github.com/YeKongYQ0205/YQ-Video-Downloader/issues)
