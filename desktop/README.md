# 从源码构建 YQ视频下载器

这是 Windows 11 x64 桌面版的独立源码。主程序、下载引擎、安装器、更新模块、测试与桌面图标均包含在内。

## 目录

| 位置 | 内容 |
| --- | --- |
| [host](host) | C# WinForms 桌面窗口、内嵌 WebView2、托盘、启动与卸载入口 |
| [web](web) | 本地 HTML、CSS 和 JavaScript 界面与更新对话框 |
| [assets/icons](assets/icons) | 应用图标和生成安装向导所用的资源 |
| [../source](../source) | Go 下载引擎、检索、画质选择、任务队列和续传 |
| [release](release) | 独立下载器、版本清单验证、安装向导及构建与发布脚本 |
| [tests](tests) | 界面、下载、安装和更新测试 |
| [../licenses](../licenses) | 第三方许可、项目地址和组件版本 |

## 构建主程序

使用 64 位 PowerShell 7.3 或更高版本，从仓库根目录执行。需要 Windows 11 x64、.NET Framework 4.8 或更高版本和 [WebView2 Evergreen 运行时](https://developer.microsoft.com/microsoft-edge/webview2/)。带 `-Check` 时还需要支持 `node --test` 的 Node.js，本项目使用 Node.js 26 验证。

```powershell
.\desktop\prepare-tools.ps1
.\desktop\build.ps1 -Check -Package
```

默认输出到仓库根目录下的 `YQ视频下载器-桌面版`，打开其中的 `YQ视频下载器.exe` 即可使用。`-Package` 会额外生成 ZIP。可用 `-Output` 指定独立的输出目录。

`prepare-tools.ps1` 将 yt-dlp、FFmpeg 和 FFprobe 放入本地 `native` 目录。网络中断后会尝试续传，重新运行时也可复用临时缓存。脚本会按 [SHA256SUMS.txt](../SHA256SUMS.txt) 核对完整文件，遇到已有的不同文件会停止。若上游历史包已下架，或已有同版本的安装版，可以改用本地应用的 `runtime` 目录作为来源。

```powershell
.\desktop\prepare-tools.ps1 -FromRuntime "D:\YQDownloader\runtime"
```

构建脚本会将 Go 1.27.5 和 WebView2 SDK 1.0.4402.50 下载到临时构建缓存，验证归档摘要和 Microsoft DLL 签名。`-Cache` 可以指定其他目录。应用不依赖独立的本机网页服务。

## 构建完整安装包

```powershell
$stage = Join-Path $env:TEMP ('YQ-Local-' + [guid]::NewGuid().ToString('N'))
.\desktop\release\build-release.ps1 -Stage $stage -TestUI
Get-ChildItem -LiteralPath "$stage\assets"
```

该命令下载并校验 Inno Setup 7.1.1，运行测试并生成本地安装包、小型下载器、校验文件及说明。它使用全新的输出目录，默认不会签署更新清单，也不会上传任何文件。独立下载器的默认下载来源仍是项目的 GitHub 正式版。要测试自己的本地构建，请使用本地生成的 Setup 文件。

[setup.iss](release/setup.iss) 负责目录校验与安装流程，[wizard.iss](release/wizard.iss) 负责安装位置、进度和完成页，[location.iss](release/location.iss) 负责可调整大小的目录选择窗口。首次安装默认使用 `D:\YQDownloader`。选择盘符根目录时，向导会补上 `YQDownloader`，选择具体文件夹时保留所选路径。安装目标须为新建或空目录。

更新默认复用原位置。交互式更换位置时，向导确认后检查新目录的空间和写入权限，再调用已安装程序的卸载器。静默安装不会替用户确认更换位置。视频保存位置由应用单独管理。

安装测试使用隔离目录、独立应用标识和临时卸载项，验证含中文和空格的自定义路径、快捷方式、非空目录保护、运行中保护、覆盖安装、卸载和用户文件保留。带上 `-TestUI` 会操作独立的测试向导，检查首次安装路径、目录窗口尺寸、盘符补全、重复选择和取消操作，再验证取消迁移、旧文件被占用后重试和换目录安装，并在自选路径中测试应用。测试结束后检查临时卸载项是否已移除。

## 离线组装免安装版

本地已有相同版本的三个媒体工具时，可选用 [build-light.ps1](release/build-light.ps1) 生成小体积的组装包。它独立于安装器和自动更新流程。请先完成上面的免安装构建，输出 ZIP 必须使用全新的本地绝对路径。

```powershell
$zip = Join-Path $env:TEMP ('YQ-Light-' + [guid]::NewGuid().ToString('N') + '.zip')
.\desktop\release\build-light.ps1 -Portable "$PWD\YQ视频下载器-桌面版" -Output $zip
```

完整解压后按包内说明选择现有的 runtime 和新位置。组装程序检查文件摘要，仅向新目录写入。自动化校验使用解压出的 `assemble.ps1 -NoUI -Runtime <媒体工具目录> -Destination <新目录>`。

## 测试与更新

```powershell
.\desktop\build.ps1 -TestUI
.\desktop\build.ps1 -TestOnline current
.\desktop\build.ps1 -TestOnline previous
```

- `-TestUI` 在本机回环地址提供合成媒体，验证检索、画质选择、暂停、恢复、关闭、重启与取消。测试使用独立的用户数据目录。
- `-TestUI` 也会在 WebView2 中模拟浏览器拖放，检查链接与虚拟文件同时出现、网页快捷方式、TXT 导入和首页按钮。单测拖放时可在当前 PowerShell 会话设置 `$env:YQ_UI_CASE='drops'`。
- [LayoutTests.cs](tests/LayoutTests.cs) 仅编入测试程序。在标准及最小窗口中检查作品信息、混合来源、分列选择、详情展开、深浅主题、设置草稿、列表位置与焦点返回。设置 `$env:YQ_UI_CASE='layout'` 可单测这些操作、50 条链接、跨盘预览、52 项队列翻页及仅重试失败。界面截图保存在测试命令输出的 `test-profile` 目录。
- `-TestOnline current` 通过实际更新入口核对当前版本。仅在源码版本与线上最新正式版相同时适用。
- `-TestOnline previous` 在隔离环境中模拟可更新状态，检查真实更新提醒，下载一次完整安装包到隔离缓存，校验后在安装确认窗口返回。
- 安装版和免安装版共用 `%LOCALAPPDATA%\DSH-Go\VideoBatchDesktop`。确认卸载并通过运行中检查后，[卸载脚本](release/uninstall.iss) 校验并调用[清理程序](release/ClearLogins.cs)。沿用 1.0.3 的文件名以便覆盖升级。清理失败时提示重试或停止卸载。
- [文件清理](release/UninstallFiles.cs) 自动移除 active 和合法批次目录中的 task.json、写入临时文件、parts 分片和暂存文件，以及更新临时目录内对应版本的缓存文件。仅在目录为空时移除目录，不读取记录中的下载路径。WebView2 的磁盘缓存也会清理。
- 软件内和 Windows 交互卸载均提供三项默认勾选的清理选项。个人设置包括主界面 WebView2 的本地存储及 folder.json。下载历史记录包括 history.json 和 recent-folders.json。两个站点的登录信息使用各自 WebView2 配置的 `AllSite` 清理。已下载的成品和用户另存的安装包保留。
- 静默卸载始终清理未完成任务和临时文件。三项可选数据分别通过 `/YQCLEARSETTINGS=1`、`/YQCLEARHISTORY=1`、`/YQCLEARLOGINS=1` 明确请求。更换安装位置时向导传入 `/YQMIGRATE=1` 跳过整套清理，另传 `/YQCLEARLOGINS=0` 兼容旧版。只有隔离测试构建包含[模拟登录数据](tests/LoginFixture.cs)的写入和验证逻辑。

## 单窗口多批次

下载引擎在一个会话中维护检索结果和多个独立任务。后台进度带批次 ID，交互应答另带操作名称。窗口用全部批次的运行状态判断退出、安装更新与卸载条件。已完成的批次记录保存在当前窗口的内存中。

- [batch_manager.go](../source/batch_manager.go) 在命令循环中按 ID 启动、暂停、继续、重试和清理任务。每批拥有自己的取消信号和单项操作通道。退出时停止并等候所有下载进程。
- [slots.go](../source/slots.go) 在批次间共享 1–8 个下载名额。优先给当前占用名额较少的批次，再按上次获得名额的先后顺序分配。调低上限不会打断正在下载的项目。
- [batch_store.go](../source/batch_store.go) 从任务目录的 active 和 batches 子目录恢复任务。可从 active/task.json 和 active/parts 恢复单批任务。多批次任务单独使用 `batches/<批次 ID>/task.json` 和对应的 parts。恢复时校验 ID 和路径，跳过异常记录并保留原数据。
- 设置 `$env:YQ_UI_CASE='multi'` 后运行 `.\desktop\build.ps1 -TestUI`，可单独检查三批争用两个名额、运行中调整并发数、托盘唤回、独立暂停与取消、重试、重启、续传偏移和文件校验。完整的 `-TestUI` 还会验证抖音和普通视频在不同批次中并行下载。

## 下载前检查与逐项核验

- [folder.go](../source/folder.go) 在成功创建批次后将最近使用的 10 个不同根目录写入当前用户的 `recent-folders.json`，首次升级从已有成品记录提取目录。默认目录单独保存在 `folder.json`。检索开始时固定目录列表，界面通过序号选择，预览和提交使用同一位置。启动时无需逐一访问历史目录。
- 设置 `$env:YQ_UI_CASE='destination'` 后运行 `.\desktop\build.ps1 -TestUI`，可单独检查目录切换、离线目录、取消与重复确认、重启后从列表下载、修改默认位置及成品校验。
- [plan.go](../source/plan.go) 对勾选和格式做快照，异步预览只展示最新结果。启动下载时重新核对大小、磁盘和重复项。新任务在 batches 下使用单独目录，active 路径也支持恢复。
- [settings.js](web/settings.js) 管理下载、媒体、通用和自动检查更新的设置草稿。自定义文件名预览与提交共享引擎的选择和命名逻辑。文件夹草稿只通过本机选择器生成的票据确认。WebView2 页面不能直接指定保存路径。
- 「关于软件」与底部入口共用 [updates.js](web/updates.js) 的更新状态。启动时也会读取单独保存的自动检查开关。桌面程序嵌入 [使用说明.txt](使用说明.txt)，离线阅读按原文标题分节。反馈与版本记录的目标由 [Maintenance.cs](host/Maintenance.cs) 固定，离线测试只核对目标地址。
- 关闭主窗口默认隐藏到托盘。只有已保存的 `closeAction=exit` 才会改为退出。[TrayMenu.cs](host/TrayMenu.cs) 在系统菜单上绘制主题颜色和图标。主动退出仍会检查正在下载的批次和未保存的设置。下拉菜单在支持 `base-select` 的 WebView2 中使用主题样式，旧运行时保留原生选择功能。
- 安装版在「关于软件」中分两步确认卸载。宿主核对当前目录下的注册卸载程序并签发一次性确认码，取消、隐藏窗口或使用后失效。最终确认通过后，程序退出并启动带进度窗口的卸载器。Windows 交互入口由 [uninstall.iss](release/uninstall.iss) 先展示保留范围，再由安装引擎确认。静默维护和安装位置迁移沿用已有流程。
- [安装测试](tests/installer.ps1) 会准备[模拟任务、历史、缓存和用户文件](tests/uninstall-data.ps1)，在离线测试页写入普通 Cookie、HttpOnly Cookie 及本地偏好，分别从 Windows 和应用内卸载，核对自动清理、选择性清理和文件保留。还会验证取消、托盘恢复、迁移、清理失败和运行中保护。运行 `-TestUI` 时另用 WebView2 内部输入检查展开的下拉框、键盘选择和 Esc 返回范围。
- [history.go](../source/history.go) 只将通过核验的本地成品记入当前桌面配置下的 history.json。记录上限为 5000 条，不保存临时播放地址。提交时复核原文件属性、所需附件、轨道规格摘要和本地媒体信息，按实际下载项重新编号。缺失、被改动或规格无法确认的媒体不会自动跳过。
- [outputs.go](../source/outputs.go) 按下载项记录成品。[retry.go](../source/retry.go) 区分失败和手动暂停。大批次分页只改变视图，跨批次继续共用下载名额。
- 设置 `$env:YQ_UI_CASE='plan'` 后运行 `.\desktop\build.ps1 -TestUI`，检查自定义命名、解析全部、空间预览、重复提醒、跳过与重下。该场景用新的临时配置和回环地址，不读取用户的下载记录。

## 下载内容与测试

- [catalog.go](../source/catalog.go) 在整份结果属于同一作品时提供一次作品摘要，分集仍保留原始标题和来源。[model.js](web/model.js) 分别提交画质规格和音轨序号。两者均从 1 开始，由引擎校验后生成下载和续传使用的格式编号。
- [formats.go](../source/formats.go) 将独立音轨按无损优先、码率降序排列。视频轨的大小与码率单独保留，切换音轨后重新计算合计值。固定配对的来源不允许替换视频里的音轨。
- 「下载内容」内置一个「默认预设」，与「恢复默认」使用同一组参数。个人预设仅保存模式、画质、编码、首选音质、字幕和封面。切换分类保留草稿，保存后生效，取消时恢复，带未保存的草稿退出会先询问。
- 自动解析默认关闭。开启后只对当前范围内待解析的可选项目发起请求，保留其他已选规格。用户停止后，本列表暂停自动解析。指定音质时，点击下载会在选择目录前核对待解析项的音轨。列表、命名预览、空间预估和下载共用音轨选择结果。
- [output_options.go](../source/output_options.go) 校验模式、编码和字幕语言。只有完成解析的目录能提供实际格式编号。新写入的选择保留手选编码，未指定输出模式的任务默认下载视频。
- [audio_windows.go](../source/audio_windows.go) 验证 M4A 包含有效的音轨且没有视频轨。通用页面及 bilibili 由随附的下载工具处理，抖音分轨只传输配对音频，混流在本地提取。明确选择的视频编码在成品发布前复核。
- [attachment.go](../source/attachment.go) 和 [attachment_subtitles.go](../source/attachment_subtitles.go) 分别处理原图和 SRT。通用网页从检索输出读取字幕和封面，bilibili 重新核对权限后读取相应内容编号的字幕轨。临时地址不写入恢复记录。
- [sidecars.go](../source/sidecars.go) 为每个条目独立记录成功的语言和封面文件。恢复、重试和结算分别核对主文件与所选附件。缺失项单独处理，已改动的文件保留并提示。
- 在 PowerShell 设置 `$env:YQ_UI_CASE='media'` 后运行 `.\desktop\build.ps1 -TestUI`，检查下载内容页、仅音频、独立附件、英文 SRT、PNG、H.264 和 AAC。完整套件另测同尺寸选编码、模拟账号下的字幕元数据及重启恢复。
- 设置 `$env:YQ_UI_CASE='tracks'` 后运行 `.\desktop\build.ps1 -TestUI`，使用本机生成的双音轨 DASH 验证默认选择、手选、指定音质、仅音频、直接下载、自动解析范围和停止行为。通过不同采样率核对六份成品中的实际音轨。

## 抖音网页与测试

[DouyinSession.cs](host/DouyinSession.cs) 按需创建独立的 `DouyinWebView2` 配置。用户窗口和最多两个临时读取页面共享该配置。网页与本地界面分开，禁止主机对象、网页消息、额外弹窗及外部协议。关闭开关会取消读取并关闭会话窗口，用户需要在网页内另行退出账号。

[douyin.js](host/douyin.js) 只检查可见播放器及关联的当前作品。检索和解析只返回作品摘要、画质及封面。下载时才向引擎提供临时播放地址。作品号保持十进制字符串。[douyin.go](../source/douyin.go) 再次核对作品、地址、尺寸和音轨。[douyin_transfer.go](../source/douyin_transfer.go) 在原有任务目录中管理分片，按文件标识和字节偏移续传。[douyin_media_windows.go](../source/douyin_media_windows.go) 使用本地文件合并和校验媒体。

- `-Check` 包括分享链接、短码跳转、页面识别、音轨配对、分辨率、地址范围、恢复与成品校验。测试媒体由本地 FFmpeg 生成。
- `-TestUI` 默认在隔离的 WebView2 中模拟网页和传输，检查授权、网页导入、登录提示、横竖屏选档、保存及重启续传。首次和重启时的地址不同，测试会校验续传起点和成品 SHA-256。
- 单测某一路径时，在新 PowerShell 会话中设置 `$env:YQ_UI_CASE='douyin'` 或 `$env:YQ_UI_CASE='douyin-resume'`，再运行 `.\desktop\build.ps1 -TestUI`。`douyin-live` 单独请求真实公开页面的匿名画质信息，不登录、不保存视频、不截图。遇到验证、网络限制或不可用作品时会报告状态，无法检索画质时该项检查不通过。
- `YQ_UI_CASE=folders` 使用临时目录检查资源管理器路径匹配、最小化恢复、窗口前置和切换焦点后停止调整。`YQ_UI_CASE=batch-folders` 从两个批次打开相同文件名所在的不同目录，核对资源管理器窗口的实际路径。慢目录与重复点击由 Go 测试单独覆盖。

## bilibili 登录和测试

默认由 Go 引擎检索公开列表并使用游客权限。主窗口显示二维码，扫码请求与播放请求使用独立的 `BiliWebView2` 配置，主界面仍使用原来的 `WebView2` 配置。扫码脚本只允许访问二维码生成和状态查询接口。它在本地生成二维码，向界面发送黑白点阵和状态。返回、换码或关闭窗口会停掉对应的轮询。手机确认后还需通过账号状态检查。

播放请求脚本只接收账号状态查询、单集 ID 或 BV 和分 P 的 CID。临时地址仅在下载时经私有管道传给引擎，由引擎验证并通过标准输入交给 yt-dlp。

关闭「使用 bilibili 登录状态」可暂停使用账号。在「bilibili 账号」中确认退出登录会清除本桌面版独立会话的 Cookie。应用不会接管扩展的账号、保存位置或任务，升级仍从原桌面版目录恢复。

- `-Check` 运行 Go 检查、引擎测试、界面模型和请求脚本测试。默认测试不会向 bilibili 请求媒体。
- `-TestUI` 另用模拟数据检查番剧合并、分集勾选、游客与登录后的画质、试看和受保护项、扫码状态变化、目录选择器的层级、DPI 与取消操作。所有测试使用临时配置。
- 在单次测试进程中设置 `YQ_UI_CASE=login` 可单独检查扫码与账号状态。`YQ_UI_CASE=login-live` 仅检查真实匿名二维码获取与轮询，取消后退出，不截图。`YQ_UI_CASE=folders` 会用临时目录测试系统选择器及资源管理器窗口的层级。
- 可选联网检查只验证公开数据。在 `source` 下设置 `YQ_BILI_LIVE=1` 后运行 `go test -count=1 -tags desktop -run TestBiliPublic -v .`。设置 `YQ_BILI_WEB_LIVE=1` 后运行 `desktop/build.ps1 -TestUI` 可单独验证 WebView2 的游客请求。样例的可用性及权限可能随站点调整。

## 更新签名

[verification-key.bin](release/verification-key.bin) 是用于验证正式版本清单的 RSA 公钥。客户端还会核对版本号、仓库、文件大小和 SHA-256。发布私钥不在仓库中。普通编译与本地安装包构建均不需要私钥。

`-SignUpdates` 仅供拥有对应签名密钥的发布者使用。如果要维护独立的发行渠道，应分开设置仓库、应用标识、安装路径、数据目录、签名密钥与验证公钥，并核对发布脚本中的目标仓库限制。发布脚本默认只做核验。

版本号由 [Product.psd1](release/Product.psd1) 统一管理。编译时间和文件元数据可能影响重新生成的文件摘要。发布页的校验清单只对应官方发布文件。
