using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Text;
using System.Text.RegularExpressions;
using System.Threading.Tasks;
using System.Web.Script.Serialization;
using System.Windows.Forms;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private BiliSession bili;
        private string biliAccess = "public";
        private int statusCheck;

        private void SetBiliSession(bool enabled)
        {
            if (!enabled)
            {
                if (bili != null) bili.Dispose();
                bili = null;
                ReportBili("public");
                return;
            }
            if (bili == null) bili = new BiliSession(this);
            CheckBili();
        }

        private void ReportBili(string access)
        {
            if (access != "login")
            {
                biliAccount = null;
                biliImages = null;
            }
            biliAccess = access;
            SyncFollowOwner();
            Send(new { status = "biliSession", enabled = bili != null, access, account = biliAccount });
        }

        private async void CheckBili(int rebuildsLeft = 2)
        {
            var session = bili;
            int check = ++statusCheck;
            ReportBili("checking");
            var result = await session.Request(new { space = "identity" });
            if (closing || session != bili || check != statusCheck) return;
            string access = result["access"] as string;
            object value;
            if (access == "login" && result.TryGetValue("account", out value))
            {
                biliAccount = value as Dictionary<string, object>;
                biliImages = BiliSpace.Field(result, "images");
            }
            ReportBili(access == "login" || access == "guest" ? access : "unknown");
            // Starting the app offline must not require opening the account
            // page again before an existing plan can resume. Never retry a
            // confirmed guest session or a disabled account.
            if (biliAccess == "unknown")
            {
                if (!session.Initialized && rebuildsLeft == 0) return;
                await Task.Delay(60000);
                if (closing || session != bili || check != statusCheck ||
                    biliAccess != "unknown" || signingOut || qrView != null) return;
                if (session.Initialized) { CheckBili(); return; }
                // A failed initialization task cannot become a usable view.
                // Recreate only that view, using the existing account profile.
                try { bili = new BiliSession(this); }
                catch (Exception) { return; }
                session.Dispose();
                CheckBili(rebuildsLeft - 1);
            }
        }

        private async void ReplyBili(Engine sender, string id, object query)
        {
            var session = bili;
            int check = statusCheck;
            object result;
            if (session == null) result = new { access = "public" };
            else
            {
                var reply = await session.Request(query);
                if (closing || engine != sender) return;
                result = session == bili && check == statusCheck && !signingOut ? (object)reply : new { access = "error" };
                string access = reply["access"] as string;
                if (session == bili && check == statusCheck && !signingOut && access != biliAccess && biliAccess != "checking")
                {
                    if (access == "login") CheckBili();
                    else if (access == "guest") ReportBili(access);
                }
            }
            if (sender == null || closing) return;
            string message = json.Serialize(new { action = "biliResult", id, bili = result });
            if (!sender.Send(message))
                sender.Send(json.Serialize(new { action = "biliResult", id, bili = new { access = "error" } }));
        }
    }

    // The login and playback views share only this profile. Both are local,
    // non-navigable documents. The main UI uses a different profile.
    internal sealed partial class BiliSession : IDisposable
    {
        private const string Api = "https://api.bilibili.com";
        private const string Home = "https://www.bilibili.com/";
        private static readonly Regex PlayPath = new Regex(
            @"\A/(pgc/player/web/v2/playurl\?fnval=12240&ep_id=[1-9][0-9]{0,15}|x/player/wbi/playurl\?bvid=BV[A-Za-z0-9]{10}&cid=[1-9][0-9]{0,15}&fnval=4048&fourk=1|x/player/wbi/v2\?bvid=BV[A-Za-z0-9]{10}&cid=[1-9][0-9]{0,15})\z");
        private readonly string page = Api + "/yq-" + Guid.NewGuid().ToString("N");
        private readonly WebView2 view = new WebView2 { Visible = false, TabStop = false };
        private readonly JavaScriptSerializer json = new JavaScriptSerializer { MaxJsonLength = Engine.MaxRequest, RecursionLimit = 12 };
        private readonly Dictionary<string, TaskCompletionSource<Dictionary<string, object>>> pending =
            new Dictionary<string, TaskCompletionSource<Dictionary<string, object>>>();
        private readonly Dictionary<string, string> spaceReads = new Dictionary<string, string>();
        private readonly Task<CoreWebView2> ready;
        private bool disposed;
        internal bool Initialized { get { return ready.Status == TaskStatus.RanToCompletion && ready.Result != null; } }

        internal BiliSession(Form owner)
        {
            owner.Controls.Add(view);
            ready = Initialize();
        }

        internal static Task<CoreWebView2Environment> CreateEnvironment()
        {
            return CoreWebView2Environment.CreateAsync(null, Path.Combine(Program.Profile, ProfilePaths.Bili));
        }

        internal static void Restrict(CoreWebView2 core)
        {
            var prefs = core.Settings;
            prefs.AreHostObjectsAllowed = false;
            prefs.IsWebMessageEnabled = true;
            prefs.AreDevToolsEnabled = false;
            prefs.AreDefaultScriptDialogsEnabled = false;
            prefs.AreBrowserAcceleratorKeysEnabled = false;
            prefs.AreDefaultContextMenusEnabled = false;
            prefs.IsGeneralAutofillEnabled = false;
            prefs.IsPasswordAutosaveEnabled = false;
            core.IsMuted = true;
            core.NewWindowRequested += (sender, args) => { args.Handled = true; };
            core.DownloadStarting += (sender, args) => { args.Cancel = true; };
            core.LaunchingExternalUriScheme += (sender, args) => { args.Cancel = true; };
            core.PermissionRequested += (sender, args) => { args.State = CoreWebView2PermissionState.Deny; };
        }

        private async Task<CoreWebView2> Initialize()
        {
            var env = await CreateEnvironment();
            if (disposed) return null;
            await view.EnsureCoreWebView2Async(env);
            if (disposed) return null;
            var core = view.CoreWebView2;
            Restrict(core);
            var loaded = new TaskCompletionSource<bool>(TaskCreationOptions.RunContinuationsAsynchronously);
            bool served = false;
            core.NavigationStarting += (sender, args) => { args.Cancel = served || args.Uri != page; };
            core.FrameNavigationStarting += (sender, args) => { args.Cancel = true; };
            core.NavigationCompleted += (sender, args) => loaded.TrySetResult(served && args.IsSuccess && core.Source == page);
            core.AddWebResourceRequestedFilter("*", CoreWebView2WebResourceContext.All, CoreWebView2WebResourceRequestSourceKinds.All);
            core.WebResourceRequested += (sender, args) =>
            {
                // Space reads are allowed only for the exact path of a pending request.
                if (!served && args.Request.Uri == page && args.ResourceContext == CoreWebView2WebResourceContext.Document)
                {
                    served = true;
                    args.Response = RequestPage(env, "host.bili-space.js", "host.bili.js");
                    return;
                }
                string url = args.Request.Uri;
                string path = url.StartsWith(Api + "/", StringComparison.Ordinal) ? url.Substring(Api.Length) : "";
                bool play = PlayPath.IsMatch(path);
                bool space = spaceReads.ContainsValue(path);
                if (!served || disposed || args.Request.Method != "GET" || (!space && !play && path != "/x/web-interface/nav"))
                {
                    args.Response = env.CreateWebResourceResponse(null, 403, "Forbidden", "");
                    return;
                }
                if (play || space) args.Request.Headers.SetHeader("Referer",
                    path.StartsWith("/x/space/wbi/", StringComparison.Ordinal) ? "https://space.bilibili.com/" : Home);
#if UITEST
                if (!DesktopWindow.LiveBili)
                    args.Response = DesktopWindow.BiliFixture(env, path, play || space ? args.Request.Headers.GetHeader("Referer") : "");
#endif
            };
            core.WebMessageReceived += Receive;
            core.Navigate(page);
            if (await Task.WhenAny(loaded.Task, Task.Delay(8000)) != loaded.Task || !await loaded.Task)
                return null;
            return core;
        }

        internal static CoreWebView2WebResourceResponse RequestPage(CoreWebView2Environment env, params string[] scripts)
        {
            string nonce = Guid.NewGuid().ToString("N");
            var script = new StringBuilder();
            foreach (string name in scripts)
                using (var reader = new StreamReader(Assembly.GetExecutingAssembly().GetManifestResourceStream(name)))
                    script.AppendLine(reader.ReadToEnd());
            string html = "<!doctype html><meta charset=utf-8><script nonce=\"" + nonce + "\">" + script + "</script>";
            string headers = "Content-Type: text/html; charset=utf-8\r\nCache-Control: no-store\r\nReferrer-Policy: no-referrer\r\n" +
                "Content-Security-Policy: default-src 'none'; script-src 'nonce-" + nonce + "'; connect-src 'self'; " +
                "frame-ancestors 'none'; base-uri 'none'; form-action 'none'";
            return env.CreateWebResourceResponse(new MemoryStream(Encoding.UTF8.GetBytes(html)), 200, "OK", headers);
        }

        private void Receive(object sender, CoreWebView2WebMessageReceivedEventArgs args)
        {
            if (disposed || args.Source != page || view.CoreWebView2.Source != page) return;
            string raw = args.WebMessageAsJson;
            if (raw.Length > Engine.MaxRequest) return;
            Dictionary<string, object> data;
            try { data = json.Deserialize<Dictionary<string, object>>(raw); }
            catch (ArgumentException) { return; }
            catch (InvalidOperationException) { return; }
            object id, body, access;
            TaskCompletionSource<Dictionary<string, object>> reply;
            if (data == null || !data.TryGetValue("id", out id) || !(id is string) ||
                !pending.TryGetValue((string)id, out reply) || !data.TryGetValue("result", out body)) return;
            var result = body as Dictionary<string, object>;
            if (result != null && result.TryGetValue("access", out access) && access is string && (string)access != "public")
                reply.TrySetResult(result);
        }

        // A private correlation ID prevents late responses being attributed
        // to a restarted engine. Fail closed on timeout or account changes.
        internal async Task<Dictionary<string, object>> Request(object query, string spacePath = null)
        {
            string id = Guid.NewGuid().ToString("N");
            var error = new Dictionary<string, object> { { "access", "error" } };
            try
            {
                var deadline = Task.Delay(27000);
                if (await Task.WhenAny(ready, deadline) != ready)
                {
                    error["issue"] = "timeout";
                    return error;
                }
                var core = await ready;
                if (disposed || core == null || core.Source != page) return error;
                var reply = new TaskCompletionSource<Dictionary<string, object>>(TaskCreationOptions.RunContinuationsAsynchronously);
                pending.Add(id, reply);
                if (spacePath != null) spaceReads.Add(id, spacePath);
                core.PostWebMessageAsJson(json.Serialize(new { id, query }));
                if (await Task.WhenAny(reply.Task, deadline) == reply.Task) return await reply.Task;
                error["issue"] = "timeout";
            }
            catch (Exception) { /* Do not log URLs, response bodies or account data. */ }
            finally { pending.Remove(id); spaceReads.Remove(id); }
            return error;
        }

        internal async Task<bool> SignOut()
        {
            try
            {
                var core = await ready;
                if (core == null || disposed) return false;
                await core.Profile.ClearBrowsingDataAsync(CoreWebView2BrowsingDataKinds.Cookies);
                return !disposed;
            }
            catch (Exception) { return false; }
        }

        public void Dispose()
        {
            disposed = true;
            foreach (var reply in pending.Values) reply.TrySetCanceled();
            view.Dispose();
        }
    }
}
