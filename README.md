# YQ视频下载器

在 **Windows 11 x64** 上批量下载视频。粘贴哔哩哔哩链接，即可勾选需要的分 P 或番剧分集。抖音仅支持单条视频，可直接粘贴作品链接或分享文案。

## 下载安装

| 安装方式（任选一种） | 下载文件 |
| --- | --- |
| **完整安装包（推荐）**　下载后直接安装 | [YQVideoDownloader-Setup-1.1.0-x64.exe](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/download/v1.1.0/YQVideoDownloader-Setup-1.1.0-x64.exe) |
| **在线安装助手**　联网下载并校验最新正式版 | [YQVideoDownloader-Download.exe](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/latest/download/YQVideoDownloader-Download.exe) |

运行需要 .NET Framework 4.8 或更高版本及 [WebView2 运行时](https://developer.microsoft.com/microsoft-edge/webview2/)。

安装包未做 Windows 代码签名，系统可能显示「未知发布者」。[查看文件校验值](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/download/v1.1.0/SHA256SUMS.txt)

## 主要功能

以下是 v1.1.0 的实际界面，课程和下载任务使用示例数据。点击截图可查看大图。

| 批量检索 | 选集与画质 |
| --- | --- |
| ![首页的链接输入框、开始检索按钮和抖音网页入口](docs/screenshots/home.png) | ![从摄影基础课的 16 个分 P 中勾选 4 个，逐项选择音轨、画质和视频编码](docs/screenshots/selection.png) |
| 粘贴链接，每行一个，最多 50 个。点击「开始检索」，软件会自动去重。 | 只勾选需要的分 P 或分集。点击「解析已选」后，可逐项调整画质、编码和音轨。 |

| 下载预设 | 下载管理 |
| --- | --- |
| ![下载内容设置中的画质、音质、封面和字幕语言选项](docs/screenshots/presets.png) | ![下载管理中正在下载、已暂停和排队中的任务，以及每项的进度和速度](docs/screenshots/downloads.png) |
| 可下载带声音的视频、仅保存 M4A 音频，或单独保存封面和 SRT 字幕。常用组合可存为预设。 | 按批次查看进度，随时暂停、恢复或重试失败的任务。视频来源支持时可断点续传。 |

点击「下载选中项」，确认保存位置后点击「开始下载」。在「设置 → 下载设置」中，可以按标题、集号和画质等自动命名文件，也可以选择跳过重复项或另存一份。

请仅下载有权保存的内容。可用画质、音轨和字幕取决于视频来源及账号权限。抖音暂不支持字幕下载。

## 窗口与卸载

关闭主窗口默认隐藏到托盘，后台下载继续。单击托盘图标可恢复窗口，右键可选择「退出」。要改变关闭行为，请在「设置 → 通用设置 → 点击关闭按钮时」中选择并保存。

安装版的「卸载程序」在「设置 → 关于软件」底部。请先暂停下载，再核对将移除和保留的内容。点击「继续」并勾选确认后，才能点击「退出并卸载」。

**已下载的视频、音频和附件会保留。** 卸载时自动清除未完成的任务和临时文件。个人设置、下载历史记录、bilibili 和抖音的登录信息分为三项，默认勾选清除。要保留哪一项，取消该项勾选即可。

安装版与免安装版共用本机数据。覆盖升级或通过安装向导更换安装位置时，未完成的任务和个人数据都会保留。

## 更多资料

[使用说明（TXT）](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/latest/download/Guide.zh-CN.txt) · [版本记录](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases) · [v1.1.0 源码](https://github.com/YeKongYQ0205/YQ-Video-Downloader/releases/download/v1.1.0/YQVideoDownloader-Source-1.1.0.zip) · [构建指南](desktop/README.md) · [问题反馈](https://github.com/YeKongYQ0205/YQ-Video-Downloader/issues)
