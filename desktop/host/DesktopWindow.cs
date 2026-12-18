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
            "plan", "retryFailed", "page", "search", "resolve", "stopResolve", "edit", "startSelected", "pause", "resume", "pauseItem",
            "resumeItem", "removeItem", "cancel", "choose", "chooseBatch", "defaultFolder", "applyFolder", "discardFolder", "open", "reset", "clean", "limit"
        };
        private readonly WebView2 web = new WebView2();
        private readonly NotifyIcon tray = new NotifyIcon();
        private readonly TrayMenu trayMenu;
        private readonly Label loading = new Label();
        private Engine engine;
        private bool busy, ready, closing, blocked, exitConfirmed, picking, settingsDirty;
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
            BackColor = Color.FromArgb(20, 21, 27);
            AutoScaleMode = AutoScaleMode.None;
            Font = new Font("Microsoft YaHei UI", 10F);
            loading.Text = "正在启动下载器…";
            loading.BackColor = BackColor;
            loading.ForeColor = Color.FromArgb(212, 214, 223);
            loading.Dock = web.Dock = DockStyle.Fill;
            loading.TextAlign = ContentAlignment.MiddleCenter;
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
        }

        protected override void OnLoad(EventArgs e)
        {
            base.OnLoad(e);
            var area = Screen.FromHandle(Handle).WorkingArea;
            var scale = DeviceDpi / 96.0;
            MinimumSize = new Size(Math.Min(area.Width, (int)(640 * scale)), Math.Min(area.Height, (int)(474 * scale)));
            Size = new Size(Math.Min(area.Width, (int)(1030 * scale)), Math.Min(area.Height, (int)(710 * scale)));
            CenterToScreen();
            UseTheme(true);
        }

        private void UseTheme(bool dark)
        {
            darkTheme = dark;
            trayMenu.SetTheme(dark);
            if (douyin != null) douyin.SetTheme(dark);
            int value = dark ? 1 : 0;
            DwmSetWindowAttribute(Handle, 20, ref value, sizeof(int));
            BackColor = dark ? Color.FromArgb(20, 21, 27) : Color.FromArgb(245, 246, 249);
            web.DefaultBackgroundColor = BackColor;
        }

        protected override async void OnShown(EventArgs e)
        {
            base.OnShown(e);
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
                Fail("未检测到 WebView2 运行时。请从微软官网安装 Microsoft Edge WebView2 Evergreen 运行时后重新打开。");
            }
            catch (Exception error)
            {
                if (!closing) Fail("桌面窗口加载失败，请检查 WebView2 运行时和应用文件。\n\n错误类型  " + error.GetType().Name + "  (" + error.HResult.ToString("X") + ")");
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
            core.NavigationStarting += (sender, args) => { args.Cancel = args.Uri != Page || ready; };
            core.FrameNavigationStarting += (sender, args) => { args.Cancel = true; };
            core.NewWindowRequested += (sender, args) => { args.Handled = true; };
            core.DownloadStarting += (sender, args) => { args.Cancel = true; };
            core.PermissionRequested += (sender, args) => { args.State = CoreWebView2PermissionState.Deny; };
            core.ProcessFailed += (sender, args) =>
            {
                if (args.ProcessFailedKind == CoreWebView2ProcessFailedKind.BrowserProcessExited ||
                    args.ProcessFailedKind == CoreWebView2ProcessFailedKind.RenderProcessExited)
                    Dispatch(() => Fail("桌面界面意外停止。请重新打开程序，未完成的下载可继续。"));
            };
            core.WebMessageReceived += OnWebMessage;
            core.NavigationCompleted += (sender, args) =>
            {
                if (!ready && !args.IsSuccess) Dispatch(() => Fail("无法载入内置界面，请检查桌面版文件。"));
            };
        }

        private void ServeResource(object sender, CoreWebView2WebResourceRequestedEventArgs args)
        {
            var core = (CoreWebView2)sender;
            string url = args.Request.Uri;
            string name = url.StartsWith(Origin, StringComparison.Ordinal) ? url.Substring(Origin.Length) : "";
            string mime = null;
            switch (name)
            {
                case "index.html": mime = "text/html; charset=utf-8"; break;
                case "app.css": mime = "text/css; charset=utf-8"; break;
                case "app.js":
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
                closeToTray = !data.TryGetValue("closeAction", out token) || !object.Equals(token, "exit");
                ready = true;
                loading.Hide();
                web.Focus();
                DescribeInstallation();
                Connect();
#if UITEST
                Dispatch(RunTests);
#endif
                return;
            }
            if (!ready) return;
            if (HandleMaintenance(action, data)) return;
            switch (action)
            {
                case "douyinSession":
                    if (data.TryGetValue("enabled", out token) && token is bool) SetDouyinSession((bool)token);
                    return;
                case "douyinOpen":
                    if (!picking && douyin != null && data.TryGetValue("id", out token) && token is string)
                    {
                        object retry;
                        douyin.Open((string)token, data.TryGetValue("retry", out retry) && object.Equals(retry, true));
                    }
                    return;
                case "biliSession":
                    if (data.TryGetValue("enabled", out token) && token is bool) SetBiliSession((bool)token);
                    return;
                case "biliLogin":
                    if (!picking && data.TryGetValue("request", out token) && token is int && (int)token > 0)
                        OpenBiliLogin((int)token);
                    return;
                case "biliCancel":
                    StopBiliLogin();
                    return;
                case "biliLogout":
                    if (!picking && data.TryGetValue("confirmed", out token) && object.Equals(token, true))
                        LogoutBili();
                    return;
                case "reconnect":
                    if (engine == null || blocked) Connect();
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
                case "settingsDirty":
                    if (data.TryGetValue("dirty", out token) && token is bool) settingsDirty = (bool)token;
                    return;
                case "theme":
                    if (data.TryGetValue("dark", out token) && token is bool) UseTheme((bool)token);
                    return;
                case "closeAction":
                    if (data.TryGetValue("value", out token) && (object.Equals(token,"exit") || object.Equals(token,"tray")))
                        closeToTray = object.Equals(token,"tray");
                    return;
                case "tray": HideInTray(); return;
                case "exit":
                    if (!picking) { exitConfirmed = true; Dispatch(Close); }
                    return;
            }
            if (!Actions.Contains(action) || picking) return;
            if (engine == null || blocked) { Send(new { status = "offline" }); return; }
            if ((action == "removeItem" || action == "cancel") &&
                (!data.TryGetValue("confirmed", out token) || !object.Equals(token, true))) return;
            // Forward the user's activation to the specific child handling the
            // shell request before writing to its asynchronous command pipe.
            bool opensPicker = action == "choose" || action == "chooseBatch";
            if (opensPicker || action == "open") AllowSetForegroundWindow(engine.ProcessId);
            if (!engine.Send(raw)) { Note("操作繁忙或输入超出限制，请稍后分批重试。"); return; }
            if (opensPicker) picking = true;
            if (StartsTransfer(action)) { ++pendingStarts; busy = true; }
        }

        private void Connect()
        {
            int current = ++generation;
            if (douyin != null) douyin.CancelAll();
            if (engine != null) engine.Dispose();
            engine = null;
            blocked = picking = busy = false;
            pendingStarts = 0;
            notified.Clear();
            try
            {
                engine = new Engine(Program.Bin, Handle,
                    raw => Dispatch(() => { if (current == generation) FromEngine(raw); }),
                    () => Dispatch(() =>
                    {
                        if (current != generation) return;
                        if (douyin != null) douyin.CancelAll();
                        if (engine != null) engine.Dispose();
                        engine = null;
                        busy = picking = false;
                        if (!blocked) Send(new { status = "offline", message = "下载引擎已断开。请重新连接以恢复未完成的下载。" });
                    }));
            }
            catch (Exception)
            {
                blocked = true;
                Send(new { status = "blocked", message = "无法启动下载引擎，请检查 runtime 中的 YQEngine.exe 是否完整。" });
            }
        }

        private void FromEngine(string raw)
        {
            var data = json.Deserialize<Dictionary<string, object>>(raw);
            string next = (string)data["status"];
            if (next == "folderError") { Post(raw); return; }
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
                busy = pendingStarts > 0 || running > 0;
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
            if (picking || busy || settingsDirty) Restore();
            if (!CanExit()) return;
            exitConfirmed = true;
            Close();
        }

        private bool CanExit()
        {
            if (picking) return false;
            if (!ready || (!busy && !settingsDirty)) return true;
            Send(new { status = "closing", busy });
            return false;
        }

        private void Restore()
        {
            if (!Visible) { Show(); WindowState = visibleState; }
            if (WindowState == FormWindowState.Minimized) WindowState = FormWindowState.Normal;
            if (picking)
            {
                const uint EnabledPopup = 6;
                var popup = GetWindow(Handle, EnabledPopup);
                if (popup != IntPtr.Zero && popup != Handle) SetForegroundWindow(popup);
                return;
            }
            Activate();
            if (ready) web.Focus();
        }

        private void Fail(string message)
        {
            if (closing) return;
            Program.Error(message);
            exitConfirmed = true;
            Close();
        }

        protected override void OnFormClosing(FormClosingEventArgs e)
        {
            if (!closing && e.CloseReason == CloseReason.UserClosing && !exitConfirmed)
            {
                if (closeToTray)
                {
                    e.Cancel = true;
                    HideInTray();
                    return;
                }
                if (!CanExit()) { e.Cancel = true; return; }
            }
            closing = true;
            StopMaintenance();
            StopBiliLogin();
            SetDouyinSession(false);
            if (bili != null) bili.Dispose();
            ++generation;
            tray.Visible = false;
            Hide();
            if (engine != null) engine.Dispose();
            tray.Dispose();
            trayMenu.Dispose();
            base.OnFormClosing(e);
        }
    }
}
