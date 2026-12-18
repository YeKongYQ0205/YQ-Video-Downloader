using System;
using System.Collections.Generic;
using System.Drawing;
using System.IO;
using System.Reflection;
using System.Text;
using System.Text.RegularExpressions;
using System.Threading;
using System.Threading.Tasks;
using System.Web.Script.Serialization;
using System.Windows.Forms;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private DouyinSession douyin;

        // Turning the switch on alone does not load a site or start a browser.
        private void SetDouyinSession(bool enabled)
        {
            if (!enabled)
            {
                var old = douyin;
                douyin = null;
                if (old != null) old.Dispose();
            }
            else if (douyin == null)
            {
                douyin = new DouyinSession(this, darkTheme, id =>
                {
                    if (closing || douyin == null) return;
                    Restore();
                    Send(new { status = "douyinCurrent", id });
                }, message => Send(new { status = "douyinNotice", message }));
            }
        }

        private async void ReplyDouyin(Engine sender, string key, Dictionary<string, object> query)
        {
            var session = douyin;
            if (sender == null || closing) return;
            object result = new { state = "permission" };
            if (session != null)
            {
                object id, download;
                if (!query.TryGetValue("id", out id)) return;
                bool transfer = query.TryGetValue("download", out download) && object.Equals(download, true);
                try { result = await session.Request(key, id as string, transfer); }
                catch (OperationCanceledException)
                {
                    // A cancelled engine request no longer has a waiting reader.
                    if (session == douyin) return;
                }
                catch (Exception) { result = new { state = "error" }; }
                if (session != douyin) result = new { state = "permission" };
            }
            if (closing || sender != engine) return;
            // No page result, signed URL or exception text goes to the local UI.
            try
            {
                if (sender.Send(json.Serialize(new { action = "douyinResult", id = key, douyin = result }))) return;
            }
            catch (ArgumentException) { }
            catch (InvalidOperationException) { }
            sender.Send(json.Serialize(new { action = "douyinResult", id = key, douyin = new { state = "error" } }));
        }
    }

    // The interactive window and at most two temporary readers share only the
    // dedicated Douyin profile. All view and request ownership lives on the UI thread.
    internal sealed class DouyinSession : IDisposable
    {
        private const string Home = "https://www.douyin.com/";
        private static readonly Regex WorkId = new Regex(@"\A[1-9][0-9]{0,19}\z");
        private static readonly string Reader = LoadReader();
        private readonly Form owner;
        private readonly Action<string> add;
        private readonly Action<string> notice;
        private readonly SemaphoreSlim slots = new SemaphoreSlim(2, 2);
        private readonly Dictionary<string, CancellationTokenSource> requests = new Dictionary<string, CancellationTokenSource>();
        private readonly JavaScriptSerializer json = new JavaScriptSerializer { MaxJsonLength = Engine.MaxRequest, RecursionLimit = 12 };
        private Task<CoreWebView2Environment> environment;
        private DouyinWindow window;
        private string lastWork = "";
        private bool disposed, dark;

        internal DouyinSession(Form owner, bool dark, Action<string> add, Action<string> notice)
        {
            this.owner = owner;
            this.dark = dark;
            this.add = add;
            this.notice = notice;
        }

        private static string LoadReader()
        {
            using (var reader = new StreamReader(Assembly.GetExecutingAssembly().GetManifestResourceStream("host.douyin.js")))
                return "(()=>{\n" + reader.ReadToEnd() + "\nreturn queryDouyinPage(";
        }

        internal static bool Allowed(string address)
        {
            Uri url;
            return Uri.TryCreate(address, UriKind.Absolute, out url) && url.Scheme == "https" &&
                url.Host == "www.douyin.com" && url.IsDefaultPort && url.UserInfo.Length == 0;
        }

        private async Task<CoreWebView2> Prepare(WebView2 view, bool interactive)
        {
            if (environment == null || environment.IsFaulted)
                environment = CoreWebView2Environment.CreateAsync(null, Path.Combine(Program.Profile, ProfilePaths.Douyin));
            var env = await environment;
            if (disposed || view.IsDisposed) return null;
            await view.EnsureCoreWebView2Async(env);
            if (disposed || view.IsDisposed) return null;
            var core = view.CoreWebView2;
            var settings = core.Settings;
            settings.AreHostObjectsAllowed = false;
            settings.IsWebMessageEnabled = false;
            settings.AreDevToolsEnabled = false;
            settings.AreDefaultScriptDialogsEnabled = false;
            settings.AreDefaultContextMenusEnabled = false;
            settings.AreBrowserAcceleratorKeysEnabled = false;
            settings.IsPasswordAutosaveEnabled = false;
            settings.IsGeneralAutofillEnabled = false;
            settings.IsStatusBarEnabled = false;
            core.IsMuted = true;
            core.NavigationStarting += (s, args) => { args.Cancel = disposed || !Allowed(args.Uri); };
            core.LaunchingExternalUriScheme += (s, args) => { args.Cancel = true; };
            core.NewWindowRequested += (s, args) =>
            {
                args.Handled = true;
                if (!interactive || !args.IsUserInitiated || !Allowed(args.Uri)) return;
                string url = args.Uri;
                owner.BeginInvoke((Action)delegate {
                    if (!disposed && !view.IsDisposed) core.Navigate(url);
                });
            };
            core.DownloadStarting += (s, args) => { args.Cancel = true; };
            core.PermissionRequested += (s, args) => { args.State = CoreWebView2PermissionState.Deny; };
#if UITEST
            DesktopWindow.InstallDouyinFixture(core);
#endif
            return core;
        }

        // A stalled renderer must not prevent pause, shutdown, or the next reader.
        private static async Task<T> Within<T>(Task<T> task, CancellationToken token)
        {
            using (var timeout = CancellationTokenSource.CreateLinkedTokenSource(token))
            {
                var stop = Task.Delay(10000, timeout.Token);
                if (await Task.WhenAny(task, stop) != task)
                {
                    token.ThrowIfCancellationRequested();
                    throw new TimeoutException();
                }
                timeout.Cancel();
                token.ThrowIfCancellationRequested();
                return await task;
            }
        }

        private async Task<Dictionary<string, object>> Read(WebView2 view, string id, bool download, CancellationToken token)
        {
            if (disposed || view.IsDisposed || view.CoreWebView2 == null) return null;
            var core = view.CoreWebView2;
            string source = core.Source;
            if (!Allowed(source)) return null;
            // The script receives only numeric IDs that passed WorkId, never pasted text.
            string script = Reader + "'" + id + "'," + (download ? "true" : "false") + ");})()";
            string raw = await Within(core.ExecuteScriptAsync(script), token);
            if (disposed || view.IsDisposed || source != core.Source || raw == null || raw == "null" ||
                raw.Length > Engine.MaxRequest || Encoding.UTF8.GetByteCount(raw) > Engine.MaxRequest - 256) return null;
            var result = json.Deserialize<Dictionary<string, object>>(raw);
            object state, actual;
            if (result == null || !result.TryGetValue("state", out state)) return null;
            switch (state as string)
            {
                case "ok":
                    if (!result.TryGetValue("id", out actual) || !(actual is string) || !WorkId.IsMatch((string)actual) ||
                        (id.Length > 0 && id != (string)actual)) return null;
                    return result;
                case "verify": case "unavailable": case "preview": case "protected": case "changed":
                    return new Dictionary<string, object> { { "state", state } };
                default: return null;
            }
        }

        private async Task<object> Lookup(string id, bool download, CancellationToken token)
        {
            // A user-selected feed item can have no video ID in the address bar.
            // Read that window in place; never navigate or close it during a lookup.
            var current = window;
            if (current != null && !current.IsDisposed && current.Matches(id))
            {
                try
                {
                    var item = await Read(current.View, id, download, token);
                    if (item != null && (string)item["state"] != "changed") return item;
                }
                catch (OperationCanceledException) { throw; }
                catch (Exception) { /* The user may have closed the window. */ }
            }
            using (var view = new WebView2 { Visible = false, TabStop = false, Size = new Size(1280, 800) })
            {
                owner.Controls.Add(view);
                var core = await Within(Prepare(view, false), token);
                if (core == null) return new { state = "error" };
                bool failed = false;
                core.NavigationCompleted += (s, args) => {
                    failed = !args.IsSuccess && args.WebErrorStatus != CoreWebView2WebErrorStatus.OperationCanceled;
                };
                core.Navigate(Home + "video/" + id);
                int verify = 0;
                for (int i = 0; i < 40; i++)
                {
                    await Task.Delay(400, token);
                    if (failed) return new { state = "network" };
                    var result = await Read(view, id, download, token);
                    if (result == null) { verify = 0; continue; }
                    // The login overlay can disappear during the first render.
                    if ((string)result["state"] == "verify" && ++verify < 4) continue;
                    return result;
                }
                return new { state = "error" };
            }
        }

        internal async Task<object> Request(string key, string id, bool download)
        {
            if (disposed || id == null || !WorkId.IsMatch(id) || requests.ContainsKey(key)) return new { state = "invalid" };
            using (var cancel = new CancellationTokenSource())
            {
                requests.Add(key, cancel);
                try
                {
                    await slots.WaitAsync(cancel.Token);
                    try
                    {
                        cancel.Token.ThrowIfCancellationRequested();
                        object result = await Lookup(id, download, cancel.Token);
                        var fields = result as Dictionary<string, object>;
                        if (fields == null || (string)fields["state"] == "verify") lastWork = id;
                        return result;
                    }
                    finally { slots.Release(); }
                }
                finally { requests.Remove(key); }
            }
        }

        internal void Cancel(string key)
        {
            CancellationTokenSource cancel;
            if (requests.TryGetValue(key, out cancel)) cancel.Cancel();
        }

        internal void CancelAll()
        {
            foreach (var cancel in new List<CancellationTokenSource>(requests.Values)) cancel.Cancel();
        }

        internal void SetTheme(bool value)
        {
            dark = value;
            if (window != null) window.SetTheme(dark);
        }

        internal async void Open(string id, bool retry)
        {
            if (disposed || (id.Length > 0 && !WorkId.IsMatch(id))) return;
            if (retry && id.Length == 0) id = lastWork;
            if (window != null)
            {
                window.Reveal();
                if (id.Length > 0 && !window.Matches(id)) window.GoToWork(id);
                return;
            }
            var current = new DouyinWindow(owner, dark);
            window = current;
            current.FormClosed += delegate { if (window == current) window = null; };
            current.UseWork.Click += async delegate
            {
                current.UseWork.Enabled = false;
                try
                {
                    var result = await Read(current.View, "", false, CancellationToken.None);
                    if (disposed || current != window) return;
                    string state = result != null ? (string)result["state"] : "";
                    if (state == "ok")
                    {
                        string work = (string)result["id"];
                        current.SelectWork(work);
                        lastWork = "";
                        add(work);
                        return;
                    }
                    current.Status(state == "verify" ? "请先在网页中完成登录或验证" :
                        state == "protected" || state == "preview" || state == "unavailable" ? "该作品暂不支持保存" :
                        "请播放一条视频，画面稳定后再试");
                }
                catch (Exception) { if (current == window) current.Status("读取失败，请刷新网页后再试"); }
                finally { if (current == window) current.UseWork.Enabled = true; }
            };
            try
            {
                current.Show(owner);
                var core = await Within(Prepare(current.View, true), CancellationToken.None);
                if (disposed || current != window || core == null) return;
                current.Start(id);
            }
            catch (Exception)
            {
                if (!disposed && current == window)
                {
                    current.Close();
                    notice("抖音网页启动失败，请检查 WebView2 后重试。");
                }
            }
        }

        public void Dispose()
        {
            disposed = true;
            CancelAll();
            if (window != null) window.Close();
        }
    }
}
