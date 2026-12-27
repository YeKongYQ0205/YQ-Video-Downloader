using System;
using System.Collections.Generic;
using System.Drawing;
using System.IO;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Web.Script.Serialization;
using System.Windows.Forms;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow : Form
    {
        private const string Origin = "https://yq-desktop.invalid/";
        private const string Page = Origin + "index.html";
        private readonly JavaScriptSerializer json = new JavaScriptSerializer { MaxJsonLength = 2097152, RecursionLimit = 24 };
        private static readonly HashSet<string> Actions = new HashSet<string>(StringComparer.Ordinal)
        {
            "liveStart","liveChoose","liveStop","liveOpen",
            "followView","followStart","followEdit","followChoose",
            "historyList", "historyForget", "historyLocate", "historyAttach", "historyCopy",
            "searchAdd", "searchQueue", "searchPick", "searchStop", "searchOpen", "searchList", "searchForget", "searchLimit", "searchRetry",
            "plan", "retryFailed", "page", "search", "spaceSaved", "episodeStatus", "resolve", "stopResolve", "edit", "startSelected", "pause", "resume", "pauseItem",
            "resumeItem", "prioritize", "removeItem", "cancel", "choose", "chooseBatch", "defaultFolder", "applyFolder", "discardFolder", "open", "reset", "clean", "limit"
        };
        private readonly WebView2 web = new WebView2();
        private readonly NotifyIcon tray = new NotifyIcon();
        private readonly TrayMenu trayMenu;
        private readonly StartupScreen loading = new StartupScreen();
        private Engine engine;
        private bool retiring, startupDialog;
        private readonly Timer startupGuard = new Timer { Interval=18000 };
        private readonly Timer engineGuard = new Timer { Interval=10000 };
        private bool busy, ready, closing, blocked, exitConfirmed, picking;
        private bool liveBusy;
        private int pendingLiveStarts;
        private int generation;
        private bool darkTheme=true, closeToTray=true;
        private int pendingStarts;
        private readonly HashSet<string> notified = new HashSet<string>(StringComparer.Ordinal);
        private FormWindowState visibleState = FormWindowState.Normal;

        [DllImport("dwmapi.dll")]
        private static extern int DwmSetWindowAttribute(IntPtr handle, int attribute, ref int value, int length);
        [DllImport("user32.dll")] private static extern bool AllowSetForegroundWindow(int processId);
        [DllImport("user32.dll")] private static extern IntPtr GetWindow(IntPtr owner, uint command);
        [DllImport("user32.dll")] private static extern bool SetForegroundWindow(IntPtr window);

        internal DesktopWindow()
        {
            Text = Program.Name;
            Icon = Icon.ExtractAssociatedIcon(Application.ExecutablePath);
            StartPosition = FormStartPosition.CenterScreen;
            if (!loading.HasPreference && Directory.Exists(Path.Combine(Program.Profile, ProfilePaths.Main)))
                Opacity = 0;
            darkTheme = loading.Dark;
            BackColor = loading.BackColor;
            AutoScaleMode = AutoScaleMode.None;
            Font = new Font("Microsoft YaHei UI", 10F);
            loading.Dock = web.Dock = DockStyle.Fill;
            web.DefaultBackgroundColor = BackColor;
            Controls.Add(web);
            Controls.Add(loading);
            loading.BringToFront();
            tray.Icon = Icon;
            tray.Text = Program.Name;
            trayMenu = new TrayMenu(Font, Restore, ExitFromTray);
            tray.ContextMenuStrip = trayMenu;
            tray.MouseClick += delegate(object sender, MouseEventArgs e) { if (e.Button == MouseButtons.Left) Restore(); };
            tray.BalloonTipClicked += delegate { Restore(); };
            VisibleChanged+=NotifyVisibility;
            Resize+=NotifyVisibility;
        }

        private bool reducedProgress, engineResponded;
        private void NotifyVisibility(object sender,EventArgs e)
        {
            bool background=!Visible || WindowState==FormWindowState.Minimized;
            if (closing || engine==null || blocked || retiring || background==reducedProgress) return;
            if (engine.Send(json.Serialize(new {action="windowState",mode=background?"background":"foreground"})))
                reducedProgress=background;
        }

        protected override void OnLoad(EventArgs e)
        {
            base.OnLoad(e);
            var area = Screen.FromHandle(Handle).WorkingArea;
            var scale = DeviceDpi / 96.0;
            MinimumSize = new Size(Math.Min(area.Width, (int)(640 * scale)), Math.Min(area.Height, (int)(474 * scale)));
            Size = new Size(Math.Min(area.Width, (int)(1030 * scale)), Math.Min(area.Height, (int)(710 * scale)));
            CenterToScreen();
            UseTheme(darkTheme);
            // Publish the existing icon before WebView2 or the engine finishes starting.
            tray.Visible = true;
        }

        private void UseTheme(bool dark)
        {
            darkTheme = dark;
            trayMenu.SetTheme(dark);
            if (douyin != null) douyin.SetTheme(dark);
            int value = dark ? 1 : 0;
            DwmSetWindowAttribute(Handle, 20, ref value, sizeof(int));
            BackColor = StartupScreen.Surface(dark);
            web.DefaultBackgroundColor = BackColor;
        }

        protected override async void OnShown(EventArgs e)
        {
            base.OnShown(e);
            startupGuard.Tick+=delegate{if(!ready && !closing) Fail("startup-timeout");};
            startupGuard.Start();
#if UITEST
            if (Environment.GetEnvironmentVariable("YQ_TEST_PHASE")=="runtime-unavailable") { Fail("runtime-unavailable");return; }
#endif
            engineGuard.Tick+=delegate{
                engineGuard.Stop();
                if (engine!=null && !closing && !blocked && !retiring)
                    Send(new {status="offline",message="下载引擎尚未就绪。可先检查本机环境，等待当前引擎回复。"});
            };
            loading.Begin(Opacity == 0 ? (Action)(() => Opacity = 1) : null);
            try
            {
                CoreWebView2Environment.SetLoaderDllFolderPath(Program.Bin);
                var env = await CoreWebView2Environment.CreateAsync(null, Path.Combine(Program.Profile, ProfilePaths.Main));
                if (closing) return;
                await web.EnsureCoreWebView2Async(env);
                if (closing) return;
                ConfigureWebView(web.CoreWebView2);
                web.CoreWebView2.Navigate(Page);
            }
            catch (WebView2RuntimeNotFoundException)
            {
                Fail("runtime-unavailable");
            }
            catch (Exception error)
            {
                if (!closing) Fail(error is UnauthorizedAccessException?"profile-denied":"startup-failed");
            }
        }

        private void ConfigureWebView(CoreWebView2 core)
        {
            // No HTTP server or filesystem mount. The only executable content
            // is the application UI from this assembly, under an exact origin.
            var prefs = core.Settings;
            prefs.AreDefaultContextMenusEnabled = false;
            prefs.AreDevToolsEnabled = false;
            prefs.AreHostObjectsAllowed = false;
            prefs.AreBrowserAcceleratorKeysEnabled = false;
            prefs.AreDefaultScriptDialogsEnabled = false;
            prefs.IsPasswordAutosaveEnabled = false;
            prefs.IsGeneralAutofillEnabled = false;
            prefs.IsStatusBarEnabled = false;
            prefs.IsSwipeNavigationEnabled = false;
            prefs.IsZoomControlEnabled = false;
            core.AddWebResourceRequestedFilter(Origin + "*", CoreWebView2WebResourceContext.All, CoreWebView2WebResourceRequestSourceKinds.All);
            core.WebResourceRequested += ServeResource;
#if UITEST
            testInitialTheme = Opacity == 0 ? "pending" : loading.Dark ? "dark" : "light";
            ServeSpaceImages();
#endif
            core.NavigationStarting += (sender, args) => { args.Cancel = args.Uri != Page || ready; };
            core.FrameNavigationStarting += (sender, args) => { args.Cancel = true; };
            core.NewWindowRequested += (sender, args) => { args.Handled = true; };
            core.DownloadStarting += (sender, args) => { args.Cancel = true; };
            core.LaunchingExternalUriScheme += (sender, args) => { args.Cancel = true; };
            core.PermissionRequested += (sender, args) => { args.State = CoreWebView2PermissionState.Deny; };
            core.ProcessFailed += (sender, args) =>
            {
                if (args.ProcessFailedKind == CoreWebView2ProcessFailedKind.BrowserProcessExited ||
                    args.ProcessFailedKind == CoreWebView2ProcessFailedKind.RenderProcessExited)
                    Dispatch(() => Fail("renderer-exit"));
            };
            core.WebMessageReceived += OnWebMessage;
            core.NavigationCompleted += (sender, args) =>
            {
                if (!ready && !args.IsSuccess) Dispatch(() => Fail("navigation-failed"));
            };
        }

        private void ServeResource(object sender, CoreWebView2WebResourceRequestedEventArgs args)
        {
            var core = (CoreWebView2)sender;
            string url = args.Request.Uri;
            string name = url.StartsWith(Origin, StringComparison.Ordinal) ? url.Substring(Origin.Length) : "";
            if (name.StartsWith("douyin-preview.jpg?",StringComparison.Ordinal))
            {
                var frame=douyin==null?null:douyin.Preview;
                args.Response=core.Environment.CreateWebResourceResponse(
                    frame==null?null:new MemoryStream(frame,false),frame==null?404:200,frame==null?"Not Found":"OK",
                    "Content-Type: image/jpeg\r\nCache-Control: no-store\r\nX-Content-Type-Options: nosniff");
                return;
            }
            string mime = null;
            switch (name)
            {
                case "index.html": mime = "text/html; charset=utf-8"; break;
                case "diagnostics.css":
                case "app.css":
                case "history.css":
                case "search.css":
                case "douyin.css":
                case "live.css":
                case "follow.css":
                case "space.css": mime = "text/css; charset=utf-8"; break;
                case "history.js":
                case "search.js":
                case "search-exit.js":
                case "douyin.js":
                case "douyin-tabs.js":
                case "live.js":
                case "follow.js":
                case "app.js":
                case "space.js":
                case "diagnostics.js":
                case "settings.js":
                case "updates.js":
                case "model.js": mime = "text/javascript; charset=utf-8"; break;
                case "bili-banner.png":
                case "bili-scan.png":
                case "icon-small.png":
                case "icon.png": mime = "image/png"; break;
                case "bili-tv.gif": mime = "image/gif"; break;
            }
            var data = mime == null ? null : Assembly.GetExecutingAssembly().GetManifestResourceStream("web." + name);
            if (data == null)
            {
                args.Response = core.Environment.CreateWebResourceResponse(null, 404, "Not Found", "Content-Type: text/plain");
                return;
            }
            var bytes = new MemoryStream();
            using (data) { data.CopyTo(bytes); }
            bytes.Position = 0;
            string headers = "Content-Type: " + mime + "\r\nCache-Control: no-store\r\nX-Content-Type-Options: nosniff\r\nReferrer-Policy: no-referrer\r\n" +
                "Content-Security-Policy: default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' https:; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; object-src 'none'";
            args.Response = core.Environment.CreateWebResourceResponse(bytes, 200, "OK", headers);
        }

        private void OnWebMessage(object sender, CoreWebView2WebMessageReceivedEventArgs args)
        {
            if (closing || args.Source != Page || web.CoreWebView2.Source != Page) return;
            string raw = args.WebMessageAsJson;
            if (raw.Length > Engine.MaxRequest) { Note("输入过长，请分批处理。"); return; }
            Dictionary<string, object> data;
            try { data = json.Deserialize<Dictionary<string, object>>(raw); }
            catch (ArgumentException) { return; }
            catch (InvalidOperationException) { return; }
            object token;
            if (data == null || !data.TryGetValue("action", out token)) return;
            string action = token as string;
            if (action == "ready" && !ready)
            {
#if UITEST
                if (Environment.GetEnvironmentVariable("YQ_TEST_PHASE")=="startup-timeout") return;
#endif
                closeToTray = !data.TryGetValue("closeAction", out token) || !object.Equals(token, "exit");
                ready = true;
                startupGuard.Stop();
                DescribeInstallation();
                Connect();
                loading.PageReady(FinishStartup);
                return;
            }
            if (!ready || exitConfirmed) return;
            if (action=="searchExitChoice") { if (!retiring) SearchExitChoice(data); return; }
            if (HandleMaintenance(action, data)) return;
            if (HandleDiagnostic(action,data)) return;
            switch (action)
            {
                case "startupReady":
                    loading.ContentReady();
                    return;
                case "douyinSession":
                    if (data.TryGetValue("enabled", out token) && token is bool) SetDouyinSession((bool)token);
                    return;
                case "douyinOpen":
                    if (!picking && douyin != null && data.TryGetValue("id", out token) && token is string)
                    {
                        object retry, resume;
                        douyin.Open((string)token, data.TryGetValue("retry", out retry) && object.Equals(retry, true),
                            BiliSpace.Field(data,"kind"),DouyinInset(data),
                            data.TryGetValue("resume",out resume) && object.Equals(resume,true));
                    }
                    return;
                case "douyinPage":
                    if (douyin!=null) douyin.Command(BiliSpace.Field(data,"command"),DouyinInset(data));
                    return;
                case "douyinClose":
                    if (douyin!=null && data.TryGetValue("confirmed",out token) && object.Equals(token,true))
                        douyin.ClosePage();
                    return;
                case "biliSession":
                    if (data.TryGetValue("enabled", out token) && token is bool) SetBiliSession((bool)token);
                    return;
                case "biliSpace":
                    ReadBiliSpace(data);
                    return;
                case "playerInfo": DescribePlayer(""); return;
                case "playerSelect": ChangePlayer(false); return;
                case "playerReset": ChangePlayer(true); return;
                case "historyPlay": RequestPlayback(data); return;
                case "historyPick":
                    PickHistoryFile(data);
                    return;
                case "copyBiliUid":
                    string uid = BiliSpace.Field(data, "id");
                    if (biliAccess != "login" || signingOut || !BiliSpace.ValidId(uid)) return;
                    try
                    {
                        Clipboard.SetText(uid, TextDataFormat.UnicodeText);
                        Send(new { status = "biliUidCopied" });
                    }
                    catch (ExternalException) { Note("剪贴板正在使用中，请重试或手动复制 UID。"); }
                    return;
                case "biliLogin":
                    if (data.TryGetValue("request", out token) && token is int && (int)token > 0)
                    {
                        if (picking) Send(new { status = "biliQR", request = (int)token, phase = "error" });
                        else OpenBiliLogin((int)token);
                    }
                    return;
                case "biliCancel":
                    StopBiliLogin();
                    return;
                case "biliLogout":
                    if (data.TryGetValue("confirmed", out token) && object.Equals(token, true))
                    {
                        if (picking) Send(new { status = "biliLogout", cleared = false });
                        else LogoutBili();
                    }
                    return;
                case "reconnect":
                    if (engine == null || blocked || retiring) Connect();
                    else if (!engineResponded) Send(new {status="offline",message="当前引擎仍在运行，正在等待它完成初始化。"});
                    return;
                case "clipboard":
                    try
                    {
                        string input = Clipboard.GetText(TextDataFormat.UnicodeText);
                        if (input.Length > 100000) Note("剪贴板内容过长，请分批粘贴。");
                        else Send(new { status = "clipboard", value = input });
                    }
                    catch (ExternalException) { Note("剪贴板正在使用中，请稍后再试或按 Ctrl+V。"); }
                    return;
                case "theme":
                    if (data.TryGetValue("dark", out token) && token is bool)
                    {
                        UseTheme((bool)token);
                        loading.SetTheme(darkTheme, data.TryGetValue("choice", out token) ? token as string : null);
                    }
                    return;
                case "closeAction":
                    if (data.TryGetValue("value", out token) && (object.Equals(token,"exit") || object.Equals(token,"tray")))
                        closeToTray = object.Equals(token,"tray");
                    return;
                case "tray": if (!SearchClosing) HideInTray(); return;
                case "liveStopAll":
                    // Stopping the follow service is irreversible for this engine.
                    // Defer it to the existing, acknowledged exit sequence.
                    if (SearchClosing || ProtectHistoryExit()) return;
                    if (picking) { Note("请先关闭选择文件窗口，再重试退出。"); return; }
                    if (blocked || retiring || engine == null) { Note("引擎暂不可用，请稍后重试退出。"); return; }
                    SendSearchExit("freeze", true);
                    return;
                case "exit":
                    if (ProtectHistoryExit() || ProtectSearchExit()) return;
                    if (!picking && !liveBusy) { exitConfirmed = true; Dispatch(Close); }
                    return;
            }
            if (!Actions.Contains(action)) return;
            // A background batch can finish while the folder dialog is open.
            // Its list refresh is read-only and must not lose its reply.
            bool readSearch = action=="searchList" || action=="searchQueue";
            bool opensPicker = action == "choose" || action == "chooseBatch" || action=="liveChoose" || action=="followChoose";
            bool startsRecording = action=="liveStart" || action=="followStart";
            if (picking && !readSearch && action!="limit")
            {
                // The picker also covers the asynchronous player check after
                // its dialog closes. Release the caller's own pending action.
                if (action!="spaceSaved" && action!="episodeStatus" && action!="discardFolder")
                    RejectCommand(data,action,"正在选择文件或核对播放器，请稍后重试。");
                return;
            }
            if (SearchClosing && !readSearch && (action.StartsWith("search",StringComparison.Ordinal) ||
                opensPicker || startsRecording || StartsTransfer(action)))
            {
                RejectCommand(data,action,"请先完成退出确认。");
                return;
            }
            if (engine == null || blocked) { Send(new { status = "offline" }); return; }
            foreach (string key in data.Keys)
                if (key != "action" && string.Equals(key, "action", StringComparison.OrdinalIgnoreCase)) return;
            if (action.StartsWith("follow", StringComparison.Ordinal) &&
                (FollowOwner() == "" || BiliSpace.Field(data, "id") != FollowOwner()))
            {
                RejectCommand(data,action,"关注列表账号已变化，请刷新后再试。");
                return;
            }
            if ((action == "removeItem" || action == "cancel" || action == "historyForget" || action=="searchForget") &&
                (!data.TryGetValue("confirmed", out token) || !object.Equals(token, true))) return;
            if (action=="historyAttach" || action=="historyForget") { SendHistoryWrite(data,action,raw); return; }
            // Forward the user's activation to the specific child handling the
            // shell request before writing to its asynchronous command pipe.
            if (opensPicker || action == "open" || action=="liveOpen") AllowSetForegroundWindow(engine.ProcessId);
            if (!engine.Send(raw)) { RejectCommand(data,action,"操作繁忙或输入超出限制，请稍后分批重试。"); return; }
            if (opensPicker) picking = true;
            if (ChangesSearch(action)) ++pendingSearch;
            if (startsRecording) { ++pendingLiveStarts; liveBusy=true; }
            if (StartsTransfer(action)) { ++pendingStarts; busy = true; }
        }

        private void RejectCommand(Dictionary<string,object> data, string action, string message)
        {
            string id=BiliSpace.Field(data,"id");
            int ticket=SearchNumber(data,"ticket");
            if (action.StartsWith("search",StringComparison.Ordinal) && action!="search")
                Send(new { status="searchQueue", phase="error", local=true, reply=action, id, ticket, message });
            else if (action.StartsWith("history",StringComparison.Ordinal))
                Send(new { status="historyResult", reply=action, record=BiliSpace.Field(data,"record"), ticket, message });
            else if (action=="plan")
                Send(new { status="plan", id, ticket, plan=new { block=message }, message });
            else if (action=="liveChoose" || action=="liveStart")
                Send(new { status=action=="liveChoose"?"liveFolder":"liveBatch", id, ticket, message });
            else if (action=="followChoose")
                Send(new { status="followFolder", id, record=BiliSpace.Field(data,"record"), message });
            else if (action=="followStart")
                Send(new { status="followBatch", id, mode=BiliSpace.Field(data,"mode"), ticket, message });
            else if (action=="followView" || action=="followEdit")
                Send(new { status="followNotice", id, reply=BiliSpace.Field(data,"mode"), record=BiliSpace.Field(data,"record"), message });
            else Send(new { status="note", reply=action, id, message });
        }

        private int DouyinInset(Dictionary<string,object> data)
        {
            object value;
            int standard=(96*DeviceDpi+48)/96;
            return data.TryGetValue("top",out value) && value is int && (int)value>=standard-2 &&
                (int)value<standard+180 ? (int)value:standard;
        }

        private void FinishStartup()
        {
            if (closing) return;
            loading.Hide();
            if (Visible) web.Focus();
#if UITEST
            Dispatch(RunTests);
#endif
        }

        private async void RetireEngine(int current,bool restart,string reason=null)
        {
            if (retiring || current!=generation || engine==null || closing) return;
            retiring=true;
            playback=null;
            engineGuard.Stop();
            var old=engine;
            old.EndCommands();
            if (douyin!=null) douyin.CancelAll();
            // The old engine cannot acknowledge another choice. Dismiss only
            // the dialog and keep the exit guards until the process has ended.
            if (SearchClosing) ShowSearchExit("closed");
            if (!blocked && !old.HasExited) Send(new {status="offline",message=reason ?? "下载引擎已断开，正在核对进程退出状态。"});
            int waits=0;
            while (!closing && current==generation && !old.HasExited)
            {
                await System.Threading.Tasks.Task.Delay(200);
                if (waits<30 && ++waits==30 && !closing && current==generation && !old.HasExited)
                    Send(new {status="offline",message="原引擎已超过 6 秒未退出。为保护正在保存的文件，需等它退出后才能重新连接。"});
            }
            if (closing || current!=generation) return;
            old.Dispose();
            engine=null;
            retiring=false;
            historyWriteAction=null;
            liveBusy=busy=picking=false;
            ResetSearchExit();
            if (restart) Connect();
            else if (!blocked) Send(new {status="offline",message=reason ?? "下载引擎已断开。重新连接后可核对未完成的下载。"});
        }

        private void Connect()
        {
            if (retiring) { Send(new {status="offline",message="请等待原引擎退出后重连。"}); return; }
            if (engine!=null) {RetireEngine(generation,true);return;}
            int current = ++generation;
            if (douyin != null) douyin.CancelAll();
            blocked = picking = busy = liveBusy = false;
            ResetSearchExit();
            pendingStarts = 0;
            pendingLiveStarts = 0;
            notified.Clear();
            try
            {
                engine = new Engine(Program.Bin, Handle,
                    raw => Dispatch(() => { if (current == generation) FromEngine(raw); }),
                    () => Dispatch(() => RetireEngine(current,false)));
                engineResponded=false;
                reducedProgress=false;
                NotifyVisibility(this,EventArgs.Empty);
                engineGuard.Start();
                SyncFollowOwner();
            }
            catch (Exception)
            {
                blocked = true;
                Send(new { status = "blocked", message = "无法启动下载引擎，请检查 runtime 中的 YQEngine.exe 是否完整。" });
            }
        }

        private void FromEngine(string raw)
        {
            if (closing || retiring || engine == null) return;
            Dictionary<string, object> data;
            if (!EngineProtocol.TryRead(json, raw, engineResponded, out data))
            {
                RetireEngine(generation,false,"下载引擎返回的数据格式异常，请检查组件版本后重新连接。");
                return;
            }
            engineResponded=true;
            engineGuard.Stop();
            string next = (string)data["status"];
            if (next=="diagnostic") { ReceiveDiagnostic(data); return; }
            if (next == "searchQueue") { ReceiveSearch(data,raw); return; }
            if (next=="followRead") { ReadFollowPage(data); return; }
            if (next=="followFolder" || next=="followNotice" || next=="followState")
            {
                if (next=="followFolder") picking=false;
                string owner = BiliSpace.Field(data,"id");
                if (string.IsNullOrEmpty(owner) || owner != FollowOwner()) return;
                if (next=="followNotice") ShowFollowNotice(data);
                Post(raw);
                return;
            }
            if (next=="live" || next=="liveFolder" || next=="liveBatch" || next=="followBatch")
            {
                if (next=="liveFolder") picking=false;
                else
                {
                    if ((next=="liveBatch" || next=="followBatch") && pendingLiveStarts>0) --pendingLiveStarts;
                    object liveCount;
                    bool wasRecording=liveBusy;
                    liveBusy=pendingLiveStarts>0 || (data.TryGetValue("running",out liveCount) && liveCount is int && (int)liveCount>0);
                    if (wasRecording!=liveBusy && searchExitStage==SearchExitStage.Asking) ShowSearchExit("ask");
                    if (!liveBusy && searchExitStage==SearchExitStage.Finishing) FinishSearchExit();
                }
                Post(raw);
                return;
            }
            if (next == "historyResult")
            {
                if (BiliSpace.Field(data,"reply")=="historyPlay") PlayVerified(data);
                else HistoryResult(data,raw);
                return;
            }
            if (next == "folderError" || next == "spaceSaved" || next == "episodeStatus") { Post(raw); return; }
            if (next == "folderOpened")
            {
                RevealFolder((string)data["folder"]);
                return;
            }
            // Playback requests are private to the engine and account view.
            // They must never overwrite the queue state or reach the app page.
            if (next == "douyinCancel")
            {
                if (douyin != null) douyin.Cancel((string)data["id"]);
                return;
            }
            if (next == "douyin")
            {
                ReplyDouyin(engine, (string)data["id"], (Dictionary<string, object>)data["douyin"]);
                return;
            }
            if (next == "bili")
            {
                ReplyBili(engine, (string)data["id"], data["bili"]);
                return;
            }
            object value;
            string reply = data.TryGetValue("reply", out value) ? value as string : "";
            if (StartsTransfer(reply) && pendingStarts > 0) --pendingStarts;
            if (reply == "chooseBatch" || reply == "choose" || next == "blocked") picking = false;
            // Catalog messages and changes of save location have no bearing on
            // other transfers, or on the close/update guard.
            if (next != "catalog" && next != "preferences" && next != "folderChoice" && next != "folderDraft")
            {
                int running = data.TryGetValue("running", out value) && value is int ? (int)value : 0;
                bool wasBusy=busy;
                busy = pendingStarts > 0 || running > 0;
                if (wasBusy!=busy && searchExitStage==SearchExitStage.Asking) ShowSearchExit("ask");
                if (next != "note" && next != "plan")
                {
                    blocked = next == "blocked";
                    string batch = data.TryGetValue("batch", out value) && value is int
                        ? "批次 " + ((int)value).ToString("D2") : "";
                    string title = running > 1 ? running + " 个批次运行中" :
                        running == 1 && next != "merging" ? "正在下载" : Summary(next);
                    if (running == 0 && batch.Length > 0 && title.Length > 0) title = batch + " · " + title;
                    Text = title.Length == 0 ? Program.Name : title + "  ·  " + Program.Name;
                    tray.Text = Text;
                    string id = data.TryGetValue("id", out value) ? value as string : "";
                    if (next == "removed") notified.Remove(id);
                    if (next == "done" && reply != "restore" && object.Equals(data.TryGetValue("notify", out value) ? value : null, true) && notified.Add(id))
                    {
                        tray.Visible = true;
                        string label = batch.Length == 0 ? "下载已完成" : batch + " 下载完成";
                        tray.ShowBalloonTip(5000, label, "已保存 " + data["completed"] + " 项。", ToolTipIcon.Info);
                    }
                }
            }
            Post(raw);
        }

        private static bool StartsTransfer(string action)
        {
            return action == "retryFailed" || action == "startSelected" || action == "resume" || action == "resumeItem";
        }

        private static string Summary(string state)
        {
            switch (state)
            {
                case "done": return "下载已完成";
                case "paused": return "已暂停";
                case "failed": return "下载未完成";
                case "cleanup": return "等待清理";
                case "merging": return "正在处理文件";
                case "reconnecting": return "等待网络恢复";
                case "downloading": case "preparing": case "retrying": return "正在下载";
                default: return "";
            }
        }

        private void Note(string message) { Send(new { status = "note", message = message }); }
        private void Send(object value) { Post(json.Serialize(value)); }
        private void Post(string raw)
        {
            if (!closing && ready && web.CoreWebView2 != null && web.CoreWebView2.Source == Page)
                web.CoreWebView2.PostWebMessageAsJson(raw);
        }

        private void Dispatch(Action callback)
        {
            if (closing || IsDisposed || !IsHandleCreated) return;
            try { BeginInvoke((Action)delegate { if (!closing) callback(); }); }
            catch (InvalidOperationException) { }
        }
        internal void WakeUp() { Dispatch(Restore); }

        private void HideInTray()
        {
            if (picking) return;
            CancelUninstall();
            tray.Visible = true;
            if (WindowState != FormWindowState.Minimized) visibleState = WindowState;
            Hide();
        }

        // This command always requests a real exit, regardless of the X preference.
        // A cancelled prompt must not change the next window close.
        private void ExitFromTray()
        {
            if (picking || busy || liveBusy || SearchBusy || HistoryWriting) Restore();
            if (!CanExit()) return;
            exitConfirmed = true;
            Close();
        }

        private bool CanExit()
        {
            if (picking || ProtectHistoryExit()) return false;
            if (ProtectSearchExit()) return false;
            if (liveBusy) { Restore(); Send(new {status="liveClosing"}); return false; }
            if (!ready || !busy) return true;
            Send(new { status = "closing", busy });
            return false;
        }

        private void Restore()
        {
            if (!Visible) { Show(); WindowState = visibleState; }
            if (WindowState == FormWindowState.Minimized) WindowState = FormWindowState.Normal;
            if (picking)
            {
                const uint EnabledPopup = 6, Owner=4;
                // A tooltip may also be an enabled popup. Leave an already
                // active owned picker in front instead of activating it.
                if (GetWindow(GetForegroundWindow(),Owner)==Handle) return;
                var popup = GetWindow(Handle, EnabledPopup);
                if (popup != IntPtr.Zero && popup != Handle) SetForegroundWindow(popup);
                return;
            }
            Activate();
            if (ready) web.Focus();
        }

        private void Fail(string code)
        {
            if (closing || startupDialog || (code=="startup-timeout" && ready)) return;
            startupGuard.Stop();
            Opacity=1;
            startupDialog=true;
            DialogResult answer;
            try { answer=StartupDiagnostic.Show(this,code,code=="startup-timeout"); }
            finally { startupDialog=false; }
            if (answer==DialogResult.Ignore)
            {
                if (!ready && !closing) startupGuard.Start();
                return;
            }
            Program.Reopen=answer==DialogResult.Retry;
            exitConfirmed=true;
            Close();
        }

        protected override void OnFormClosing(FormClosingEventArgs e)
        {
            if (!closing && e.CloseReason == CloseReason.UserClosing && !exitConfirmed)
            {
                if (closeToTray && !SearchClosing)
                {
                    e.Cancel = true;
                    HideInTray();
                    return;
                }
                if (!CanExit()) { e.Cancel = true; return; }
            }
            closing = true;
            startupGuard.Dispose();
            engineGuard.Dispose();
            CancelChecks(false);
            StopMaintenance();
            StopBiliLogin();
            SetDouyinSession(false);
            if (bili != null) bili.Dispose();
            ++generation;
            tray.Visible = false;
            Hide();
            if (engine != null)
            {
                engine.Send(json.Serialize(new { action = "followExit" }));
                engine.Dispose();
                if (!engine.ExitedOnDispose) Program.Reopen=false;
            }
            tray.Dispose();
            trayMenu.Dispose();
            base.OnFormClosing(e);
        }
    }
}
