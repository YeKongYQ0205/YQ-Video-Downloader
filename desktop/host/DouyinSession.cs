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
                douyin = new DouyinSession(this, darkTheme, (value,focus) =>
                {
                    if (closing || douyin == null) return;
                    if (focus) Restore();
                    Send(value);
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
                string kind=BiliSpace.Field(query,"kind");
                try { result = await session.Request(key, id as string, transfer,kind=="note"?"note":"video"); }
                catch (OperationCanceledException)
                {
                    // A cancelled engine request no longer has a waiting reader.
                    if (session == douyin) return;
                }
                catch (TimeoutException) { result = new { state = "timeout" }; }
                catch (Exception) { result = new { state = "error" }; }
                if (session != douyin) result = new { state = "permission" };
            }
            if (closing || sender != engine) return;
            // No page result, signed URL or exception text goes to the local UI.
            try
            {
                var work = result as Dictionary<string, object>;
                bool gallery = work != null && BiliSpace.Field(work, "kind") == "note" && BiliSpace.Field(work, "state") == "ok";
                if (sender.Send(json.Serialize(new { action = "douyinResult", id = key, douyin = result }), gallery)) return;
            }
            catch (ArgumentException) { }
            catch (InvalidOperationException) { }
            sender.Send(json.Serialize(new { action = "douyinResult", id = key, douyin = new { state = "error" } }));
        }
    }

    // The embedded page and at most two temporary readers share only the
    // dedicated Douyin profile. All view and request ownership lives on the UI thread.
    internal sealed partial class DouyinSession : IDisposable
    {
        private const string Home = "https://www.douyin.com/";
        private static readonly Regex WorkId = new Regex(@"\A[1-9][0-9]{0,19}\z");
        private static readonly string Reader = LoadReader();
        private readonly Form owner;
        private readonly Action<object,bool> emit;
        private readonly Action<string> notice;
        private readonly SemaphoreSlim slots = new SemaphoreSlim(2, 2);
        private readonly Dictionary<string, CancellationTokenSource> requests = new Dictionary<string, CancellationTokenSource>();
        private readonly JavaScriptSerializer json = new JavaScriptSerializer { MaxJsonLength = Engine.MaxGalleryFrame, RecursionLimit = 12 };
        private Task<CoreWebView2Environment> environment;
        private DouyinPage window;
        private static readonly string PlaybackScript=ScriptSource("douyin-playback.js");
        internal byte[] Preview { get {return window==null ? null : window.Preview;} }
        private string lastWork = "", lastKind="video";
        private bool disposed, dark;

        internal DouyinSession(Form owner, bool dark, Action<object,bool> emit, Action<string> notice)
        {
            this.owner = owner;
            this.dark = dark;
            this.emit = emit;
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
                (url.Host == "www.douyin.com" || url.Host == "live.douyin.com") && url.IsDefaultPort && url.UserInfo.Length == 0;
        }

        internal static string Address(string id,string kind)
        {
            if (id.Length==0) return Home;
            return kind=="live"?"https://live.douyin.com/"+id:Home+(kind=="note"?"note/":"video/")+id;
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
            if (!interactive)
            {
                TestReaders.Add(view);
                view.Disposed += delegate { TestReaders.Remove(view); };
            }
            DesktopWindow.InstallDouyinFixture(core);
#endif
            if (interactive) await core.AddScriptToExecuteOnDocumentCreatedAsync(PlaybackScript);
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
                raw.Length > Engine.MaxGalleryFrame) return null;
            int bytes = Encoding.UTF8.GetByteCount(raw);
            if (bytes > Engine.MaxGalleryFrame - 256) return null;
            var result = json.Deserialize<Dictionary<string, object>>(raw);
            object state, actual;
            if (result == null || !result.TryGetValue("state", out state)) return null;
            if (bytes > Engine.MaxRequest - 256 &&
                (!object.Equals(state, "ok") || BiliSpace.Field(result, "kind") != "note")) return null;
            switch (state as string)
            {
                case "ok":
                    if (!result.TryGetValue("id", out actual) || !(actual is string) || !WorkId.IsMatch((string)actual) ||
                        (id.Length > 0 && id != (string)actual)) return null;
                    return result;
                case "verify": case "unavailable": case "preview": case "protected": case "changed": case "denied":
                    return new Dictionary<string, object> { { "state", state } };
                default: return null;
            }
        }

        // Unparented, non-interactive readers keep rendering even when the
        // app is minimized. They cannot take focus from the visible page.
        private static WebView2 NewReader()
        {
            return new WebView2 { Enabled = false, TabStop = false, Size = new Size(1280, 800) };
        }

        private async Task<object> Lookup(string id, bool download, string kind, CancellationToken token)
        {
            // A user-selected feed item can have no video ID in the address bar.
            // Read that window in place; never navigate or close it during a lookup.
            var current = window;
            if (current != null && !current.IsDisposed && current.Matches(id,kind))
            {
                try
                {
                    // A modal's address changes before its player mounts. The
                    // hidden renderer batches timers, so allow two extra ticks
                    // before falling back to a separate, unverified document.
                    string source = current.View.CoreWebView2.Source;
                    int attempts=current.View.Visible?5:12;
                    for (int i = 0; i <= attempts; i++)
                    {
                        if (i > 0) await Task.Delay(200, token);
                        if (current != window || current.IsDisposed || !current.Matches(id,kind) ||
                            current.View.CoreWebView2.Source != source) break;
                        var item = await Read(current.View, id, download, token);
                        if (item != null && (string)item["state"] != "changed") return item;
                    }
                }
                catch (OperationCanceledException) { throw; }
                catch (Exception) { /* The user may have closed the window. */ }
            }
            using (var view = NewReader())
            {
                view.CreateControl();
                var core = await Within(Prepare(view, false), token);
                if (core == null) return new { state = "error" };
                bool failed = false;
                core.NavigationCompleted += (s, args) => {
                    failed = !args.IsSuccess && args.WebErrorStatus != CoreWebView2WebErrorStatus.OperationCanceled;
                };
                core.Navigate(Address(id,kind));
                int verify = 0, changed = 0;
                for (int i = 0; i < 40; i++)
                {
                    await Task.Delay(400, token);
                    if (failed) return new { state = "network" };
                    var result = await Read(view, id, download, token);
                    if (result == null) { verify = 0; continue; }
                    // A detail page may briefly show a recommendation while
                    // mounting the requested work. Never return that media.
                    if ((string)result["state"] == "changed" && ++changed < 7) continue;
                    // The login overlay can disappear during the first render.
                    if ((string)result["state"] == "verify" && ++verify < 4) continue;
                    return result;
                }
                return new { state = "timeout" };
            }
        }

        internal async Task<object> Request(string key, string id, bool download,string kind)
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
                        object result = await Lookup(id, download, kind, cancel.Token);
                        var fields = result as Dictionary<string, object>;
                        if (fields == null || (string)fields["state"] == "verify") {lastWork = id;lastKind=kind;}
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

        internal async void Open(string id, bool retry,string kind,int inset,bool resume)
        {
            if (disposed || (id.Length>0 && !WorkId.IsMatch(id))) return;
            // A different background batch may have requested verification more recently.
            if (retry && id.Length==0 && lastWork.Length>0) {id=lastWork;kind=lastKind;}
            if (window!=null)
            {
                window.Layout(inset);
                window.Reveal(resume);
                if (id.Length>0 && !window.Matches(id,kind)) window.GoToWork(id,kind);
                return;
            }
            var current=window=new DouyinPage(owner,dark,inset,emit);
            current.Report();
            try
            {
                var core=await Within(Prepare(current.View,true),CancellationToken.None);
                if (!disposed && current==window && core!=null) current.Start(id,kind);
            }
            catch (Exception)
            {
                if (!disposed && current==window)
                {
                    ClosePage();
                    emit(new {status="douyinPageClosed"},false);
                    notice("抖音网页启动失败，请检查 WebView2 后重试。");
                }
            }
        }

        internal void ClosePage()
        {
            // A confirmed close already reset the local tabs synchronously.
            // A second, delayed reset could hide a newly opened WebView.
            var old=window;
            window=null;
            ClearLibrarySource();
            StopLibrary(false);
            if (old!=null) old.Dispose();
        }

        private void StopLibrary(bool keep)
        {
            var pending=libraryRead;
            if (pending==null) return;
            if (!keep) libraryRead=null;
            pending.Cancel();
        }

        internal async void Command(string command,int inset)
        {
            var current=window;
            if (disposed) return;
            if (current==null || current.IsDisposed)
            {
                if (command=="home")
                {
                    ClosePage();
                    emit(new {status="douyinPageClosed"},false);
                }
                return;
            }
            try
            {
                switch (command)
                {
                    case "layout": current.Layout(inset);return;
                    case "cover":current.Cover(true);return;
                    case "uncover":current.Cover(false);return;
                    case "stopLibrary":StopLibrary(true);return;
                    case "home":
                        if (!await current.Park() && current==window && !disposed)
                            emit(new {status="douyinParkFailed"},false);
                        return;
                }
                if (!current.Active || !current.View.Visible || current.Busy) return;
                if (command=="back") {current.Back();return;}
                if (command=="reload") {current.Reload();return;}
                if (current.Loading || current.Failed) return;
                if (command=="library" || command=="libraryNext" || command=="libraryPrev" || command=="libraryRetry")
                {
                    if (libraryRead==null) await ReadLibrary(current,command);
                    return;
                }
                current.SetBusy(true);
                try
                {
                    switch (command)
                    {
                        case "live":await ReadLive(current);break;
                        case "add":await SelectCurrent(current);break;
                    }
                }
                finally { if (window==current) current.SetBusy(false); }
            }
            catch (Exception)
            {
                if (current!=window || disposed) return;
                if (command=="home") emit(new {status="douyinParkFailed"},false);
                else current.Status("读取失败，请刷新网页后再试");
            }
        }

        private async Task SelectCurrent(DouyinPage current)
        {
            var result=await Read(current.View,"",false,CancellationToken.None);
            if (disposed || current!=window || !current.Active) return;
            string state=result!=null?(string)result["state"]:"";
            if (state=="ok")
            {
                string work=(string)result["id"];
                current.SelectWork(work);
                lastWork="";
                emit(new {status="douyinAdd",id=work,
                    kind=BiliSpace.Field(result,"kind")=="note"?"note":"video",
                    title=BiliSpace.Field(result,"title"),author=BiliSpace.Field(result,"author"),
                    count=Number(result,"imageCount")},false);
                return;
            }
            current.Status(state=="verify"?"请先在网页中完成登录或验证":
                state=="denied"?"当前无法查看这部作品，请确认网页中的访问状态":
                state=="protected"?"作品受保护，无法保存":state=="preview"?"仅有试看内容，无法保存":
                state=="unavailable"?"作品不可用，已保留暂存篮中的其他作品":
                "请打开一部视频或图文，加载完成后再试");
        }

        public void Dispose()
        {
            disposed=true;
            CancelAll();
            ClosePage();
        }
    }
}
