using System;
using System.Collections.Generic;
using System.IO;
using System.Text;

namespace YQDesktop
{
    // No messages, names or paths from a renderer, a command line, an
    // exception or a task are accepted into the report.
    internal sealed class CheckResult
    {
        public string key { get; internal set; }
        public string name { get; internal set; }
        public string code { get; internal set; }
        public string state { get; internal set; }
        public string title { get; internal set; }
        public string detail { get; internal set; }
    }

    internal static class DiagnosticBook
    {
        internal static readonly string[] Keys = { "system", "profile", "engine", "downloader", "muxer", "probe", "network", "storage", "progress", "media", "player", "queue" };
        private static readonly string[] Names = { "Windows 与界面", "应用资料目录", "下载引擎", "下载工具", "封装工具", "媒体探测工具", "网络与来源", "保存位置与临时盘", "下载进度", "媒体与附件", "播放器", "性能与队列" };
        private sealed class Description
        {
            internal string keys, state, title, detail;
        }
        private static readonly Dictionary<string, Description> Reasons = new Dictionary<string, Description>(StringComparer.Ordinal);
        private static void Add(string keys, string code, string state, string title, string detail)
        {
            Reasons.Add(code, new Description { keys = " " + keys + " ", state = state, title = title, detail = detail });
        }
        static DiagnosticBook()
        {
            const string tools = "downloader muxer probe";
            const string storage = "storage progress media";
            const string ui = "system profile";
            const string engine = "engine network storage progress media queue";
            Add("*","not-checked","unknown","尚未检查","可单独检查此项。");
            Add("*","check-timeout","warn","检查超时","此项没有及时响应。其他检查可以继续，请稍后重查。");
            Add("*","check-busy","warn","检查尚未结束","请等待之前的操作结束后重新检查。");
            Add("*","check-failed","error","检查未完成","请重试此项。若反复出现，可预览并保存脱敏报告。");
            Add("*","cancelled","unknown","已停止检查","已保留其他项目的结果。");
            Add(ui,"runtime-missing","error","缺少界面运行文件","请完整解压桌面版，保留程序旁的 runtime 文件夹，或使用完整安装包修复。");
            Add(ui,"runtime-unavailable","error","界面运行时不可用","请安装或修复 Microsoft Edge WebView2 Evergreen 运行时后重试。");
            Add(ui,"startup-timeout","warn","界面尚未就绪","仍可继续等待。反复出现时，请关闭其他占用大量资源的程序，再尝试重新打开。");
            Add(ui,"renderer-exit","error","界面进程已退出","请重新打开程序。下载进度会在启动后复核，直播可能有缺口。");
            Add(ui,"navigation-failed","error","内置页面加载失败","请检查程序文件是否完整，并尝试修复 WebView2 运行时。");
            Add(ui,"startup-failed","error","桌面窗口启动失败","请检查运行文件、资料目录和 WebView2 运行时。");
            Add(ui,"os-unsupported","error","运行环境不满足要求","请使用支持 x64 应用的 Windows 11 系统，内部版本至少为 22000。");
            Add("system","framework-old","error",".NET Framework 版本过低","请安装或修复 .NET Framework 4.8 或更高版本。");
            Add("system","system-ok","ok","界面运行正常","Windows、x64 进程、.NET Framework 和 WebView2 均已就绪。");
            Add("profile","profile-ok","ok","应用资料可写","本地资料目录通过读写检查。");
            Add("profile","profile-denied","error","无法写入应用资料","请检查用户资料目录、磁盘空间和应用写入权限。请保留已有设置与登录信息。");
            Add(engine,"engine-offline","unknown","需要连接下载引擎","重新连接后再检查。仍可检查本机运行环境与工具文件。");
            Add("engine","engine-missing","error","缺少下载引擎","请用完整安装包修复，或重新解压整个便携版。");
            Add("engine","engine-failed","error","下载引擎未启动或已断开","请检查安装文件是否完整，等待上一个进程结束后再重新连接。");
            Add("engine","engine-busy","warn","正在保存任务进度","请等待上一个引擎退出。为保护进度，暂不启动第二个引擎。");
            Add("engine","engine-mismatch","error","下载引擎版本不一致","请使用同一版本的主程序和 runtime 目录。");
            Add("engine","engine-ok","ok","引擎已响应","已收到当前版本引擎的自检回复。");
            Add(tools,"tool-ok","ok","工具可用","文件与随包校验值相符，版本查询已正常返回。");
            Add(tools,"tool-missing","error","缺少工具文件","请重新解压完整的 runtime 目录，或使用完整安装包修复。");
            Add(tools,"tool-mismatch","error","工具与发行版本不符","本次未运行该文件。请恢复当前版本随附的工具。");
            Add(tools,"tool-failed","error","工具无法正常运行","请检查文件权限、运行环境和完整性后重查。");
            Add(tools,"tool-timeout","warn","工具没有及时响应","已停止本次探测。请检查资源占用，再单独重查此项。");
            Add("network","no-request","unknown","暂无可用请求记录","请从下载任务查看详情。本检查不会访问第三方测速站。");
            Add("network","receiving","ok","正在接收媒体","当前任务已有传输活动，其他来源的连通性未检查。");
            Add("network","source-changed","error","来源文件或分段范围已变化","已停止拼接。请保留原任务，重新检索并核对来源。");
            Add("network","resume-unsupported","warn","来源不支持可靠续传","进度仍保留。手动重试会从头接收，核对旧片段一致后再追加。");
            Add("progress","fragment-conflict","error","暂存片段与记录不符","已停止写入。请保留原有文件，重新检索并核对来源。");
            Add("progress","transfer-complete","ok","传输内容已核对","暂存文件与传输记录相符。恢复后还要检查媒体并完成保存。");
            Add("network","network","warn","网络连接中断","运行中的任务将按间隔重试。请检查网络，恢复后会先核对进度。");
            Add("network","timeout","warn","来源响应超时","请检查网络。持续超时时可稍后重试。");
            Add("network","server","warn","来源暂时不可用","请稍后重试。保留原有选择和已核对的进度。");
            Add("network","login","error","需要重新登录或验证","请在对应平台完成登录或验证后重试。");
            Add("network","denied","error","来源拒绝访问","请核对当前账号及内容访问权限。已停止连续重试。");
            Add("network","limited","warn","来源限制请求频率","请降低并发并稍后再试，避免连续提交。");
            Add("network","later","warn","来源要求稍后重试","请等待来源恢复服务后重试。");
            Add("network","protected","error","内容受保护","此内容无法保存，请使用平台提供的观看方式。");
            Add("network","missing","error","内容已不可用","请确认作品是否仍可访问，再重新检索。");
            Add("network media","format-changed","warn","已选规格不可用","请重新检索并核对画质和音轨。软件不会自动降低手选画质。");
            Add(engine,"task-ended","unknown","任务状态已变化","请返回任务列表重新选择需要检查的项目。");
            Add("progress media","no-selection","unknown","尚未选择下载项","请在下载管理中点“查看详情”，检查指定任务。");
            Add(storage,"storage-ok","ok","目录可用","已检查保存位置、临时盘写入权限和当前可用空间。");
            Add(storage,"size-unknown","warn","部分文件大小未知","目录当前可用。最终所需空间取决于来源和封装结果，请留出余量。");
            Add(storage,"size-warning","warn","单个文件可能过大","预计文件可能达到 4 GiB，请考虑改用 NTFS 或 exFAT 位置。");
            Add(storage,"file-limit","error","超出单个文件限制","当前 FAT 文件系统无法容纳达到 4 GiB 的单个文件，请另选位置。");
            Add(storage,"temp-full","warn","临时盘空间或配额不足","请在应用资料所在磁盘释放空间，勿清除仍在使用的暂存文件。");
            Add(storage,"temp-denied","error","临时目录不可写","请检查应用资料目录及写入权限，保留未完成的任务。");
            Add(storage,"output-full","warn","保存盘空间或配额不足","请释放保存盘空间或检查共享配额，运行中的任务会重新检查。");
            Add(storage,"output-denied","error","保存位置无法写入","请确认设备未被写保护，并检查原目录权限。");
            Add(storage,"output-busy","warn","文件正被使用","请关闭占用文件的程序。自动复查次数用尽后可手动重试。");
            Add(storage,"share-busy","warn","本机存储检查正在排队","其他共享目录的检查尚未结束，请稍后重试。");
            Add(storage,"share-offline","warn","网络存储暂时离线","请恢复原共享或映射。恢复后会重新确认位置和进度。");
            Add(storage,"output-offline","warn","暂时无法访问原目录","请接回原设备或恢复原目录，已有进度标记暂时保留。");
            Add(storage,"destination-changed","error","原保存位置已变化","已停止向该位置写入。请恢复原设备和原目录后手动继续。");
            Add(storage,"output-unknown","unknown","暂时无法核对目录","请检查设备连接和目录权限，再重新检查。");
            Add(storage,"output-conflict","error","文件或记录与原内容不符","已停止自动写入。请保留双方文件，核对后移走同名冲突文件再重试。");
            Add(storage,"progress-write","error","进度记录写入失败","已暂停新增写入。请检查本地资料目录的剩余空间和权限后再继续。");
            Add("progress","staged","ok","完整暂存文件已核验","恢复后会先检查原保存位置，再尝试直接保存。");
            Add("progress","copy-partial","warn","已核对目标盘的部分副本","已写入的内容与完整暂存文件一致。复核原位置和剩余空间后，可接着复制。");
            Add("progress","copy-ready","ok","目标盘的临时副本已完整","继续任务可再次核验副本并完成正式保存，无需重下媒体。");
            Add("progress","receipt-pending","warn","成品存在，等待补登记","内容摘要已匹配。继续任务可补写记录，无需再次下载。");
            Add("progress","needs-mux","warn","原始媒体已暂存","请继续任务以完成附件检查和封装。");
            Add("progress","verified","ok","本项已核验","已核对当前成品、保存记录和所选附件。");
            Add("progress","attributes-only","warn","只有文件属性记录","名称、大小和修改时间匹配。旧记录没有内容摘要。");
            Add("progress","fragments","warn","检测到暂存片段","能否继续取决于原规格、分片和来源的续传支持。");
            Add("progress","no-progress","unknown","未发现可核对的进度","等待任务开始传输后再检查。");
            Add("progress media","multiple-files","unknown","包含多个成品","请通过历史记录逐个核对文件。");
            Add("progress media","partial","warn","仅部分步骤完成","请检查封面、字幕、弹幕和封装设置，重试时优先补齐缺失项。");
            Add("media","no-media","unknown","暂无可探测成品","请等媒体保存后再检查。图文及独立附件不参与影音探测。");
            Add("media","media-ok","ok","音视频轨可读取","已抽样核验画面和声音。实际播放仍取决于外部播放器。");
            Add("media","audio-ok","ok","音轨可读取","已抽样检查音频。实际解码能力由播放器决定。");
            Add("media","media-invalid","error","未能核验媒体轨道","请检查媒体探测工具及文件完整性，确认来源仍提供所选画质。");
            Add("media","video-silent","warn","未检测到可解码音轨","请确认来源是否有声及音轨是否选对，再检查播放器解码支持。");
            Add("player","player-ok","ok","自选播放器可用","已核对所选程序文件，尚未请求实际播放。");
            Add("player","player-default","ok","系统已有播放关联","已检查常见音视频关联。具体文件仍取决于系统关联和解码支持。");
            Add("player","player-missing","warn","自选播放器不可用","请在通用设置中重新选择本地播放器，或切换到系统默认。");
            Add("player","player-unassociated","warn","部分常见格式缺少系统关联","请在 Windows 设置中检查默认应用，或在软件内自选播放器。");
            Add("queue","queue-idle","ok","当前没有普通下载","空闲期间不进行持续负载采样。");
            Add("queue","queue-waiting","ok","等待恢复的任务已让出名额","网络或保存位置恢复后会重新核对，手动暂停的任务保持暂停。");
            Add("queue","queue-active","ok","下载名额正常派发","未发现持续的调度压力。实际速度还受来源、网络及存储影响。");
            Add("queue","eco-limit","ok","低占用模式正在错峰运行","普通下载最多同时传输两项。更改模式不影响已经开始的传输。");
            Add("queue","queue-full","ok","任务正在等待空闲名额","各批次共享并发上限，运行中的任务结束后会继续派发。");
            Add("queue","rate-limited","warn","已设置总下载限速","普通音视频共享该上限。可在并发与下载限速窗口调整。");
            Add("queue","slow-storage","warn","保存盘写入较慢","暂缓向该盘派发新任务，写入恢复后逐步增加。");
            Add("queue","memory-pressure","warn","可用内存偏低","已减少新任务和重型处理，等待资源恢复。");
            Add("queue","cpu-pressure","warn","处理器持续繁忙","暂缓部分任务，已有传输继续运行。");
            Add("queue","retry-pressure","warn","来源反复重试","暂缓新传输，请检查来源限制和网络。");
        }
        internal static CheckResult Result(string key, string code)
        {
            int index = Array.IndexOf(Keys, key);
            Description d;
            if (index < 0 || code == null || !Reasons.TryGetValue(code, out d) ||
                (d.keys != " * " && !d.keys.Contains(" " + key + " ")))
            {
                code = "not-checked";
                d = Reasons[code];
            }
            return new CheckResult { key = index < 0 ? "unknown" : Keys[index],
                name = index < 0 ? "未识别的检查" : Names[index], code = code, state = d.state, title = d.title, detail = d.detail };
        }
        internal static string Label(string state)
        {
            switch (state) { case "ok": return "通过"; case "warn": return "提醒"; case "error": return "异常"; default: return "未检查"; }
        }
        internal static string Report(IEnumerable<CheckResult> rows, IDictionary<string,string> previous = null)
        {
            var text = new StringBuilder();
            text.AppendLine("YQ视频下载器  本地诊断报告");
            text.AppendLine("版本 " + BuildInfo.Version + "    Windows 内部版本 " + Environment.OSVersion.Version.Build);
            text.AppendLine("生成时间 " + DateTime.Now.ToString("yyyy-MM-dd HH:mm:ss"));
            text.AppendLine("仅含固定检查结果和建议。报告不会自动发送。");
            foreach (CheckResult r in rows)
            {
                CheckResult c = Result(r.key, r.code);
                text.AppendLine().AppendLine(c.name + "  [" + Label(c.state) + "]  " + c.code);
                text.AppendLine(c.title + "。 " + c.detail);
                string prior;
                if (c.state == "ok" && previous != null && previous.TryGetValue(c.key, out prior))
                {
                    // Reconstruct both sides from the same allowlist. A new
                    // observation proves only that this particular check passed.
                    var before = Result(c.key, prior);
                    if (before.state == "error" || before.state == "warn")
                        text.AppendLine("本项复查通过。上次结果为“" + before.title + "”（" + before.code + "）。");
                }
            }
            return text.ToString();
        }
        internal static void Write(string path, string preview)
        {
            using (var file = new FileStream(path, FileMode.CreateNew, FileAccess.Write, FileShare.None))
            using (var output = new StreamWriter(file, new UTF8Encoding(false, true))) output.Write(preview);
        }
    }
}
