using System;
using System.Collections.Generic;
using System.Text.RegularExpressions;
using System.Threading.Tasks;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private const string Passport = "https://passport.bilibili.com";
        private const string QrPath = "/x/passport-login/web/qrcode/";
        private static readonly Regex PollPath = new Regex(@"\Apoll\?qrcode_key=[a-zA-Z0-9_-]{16,128}\z");
        private WebView2 qrView;
        private int qrRequest;
        private bool signingOut;

        private void StopBiliLogin()
        {
            var view = qrView;
            qrRequest = 0;
            qrView = null;
            if (view != null) view.Dispose();
        }

        private void FinishQr(int request, string phase)
        {
            if (request != qrRequest || closing) return;
            StopBiliLogin();
            Send(new { status = "biliQR", request, phase });
        }

        // Only the rendered matrix and status reach the app page. The private
        // WebView has no visible window, remote scripts or navigable forms.
        private async void OpenBiliLogin(int request)
        {
            StopBiliLogin();
            qrRequest = request;
            var view = qrView = new WebView2 { Visible = false, TabStop = false };
            Controls.Add(view);
            var stopped = new TaskCompletionSource<bool>(TaskCreationOptions.RunContinuationsAsynchronously);
            view.Disposed += (sender, args) => stopped.TrySetResult(true);
            try
            {
                var loading = StartQrView(view, request);
                if (await Task.WhenAny(loading, stopped.Task, Task.Delay(15000)) != loading)
                {
                    if (qrView == view) FinishQr(request, "error");
                    return;
                }
                await loading;
                if (qrView != view) return;
                await Task.WhenAny(stopped.Task, Task.Delay(210000));
                if (qrView == view) FinishQr(request, "expired");
            }
            catch (Exception) { if (qrView == view) FinishQr(request, "error"); }
        }

        private async Task StartQrView(WebView2 view, int request)
        {
            var env = await BiliSession.CreateEnvironment();
            if (view != qrView) return;
            await view.EnsureCoreWebView2Async(env);
            if (view != qrView) return;
            var core = view.CoreWebView2;
            BiliSession.Restrict(core);
            var page = Passport + "/yq-login-" + Guid.NewGuid().ToString("N");
            var started = new TaskCompletionSource<bool>(TaskCreationOptions.RunContinuationsAsynchronously);
            bool served = false, terminal = false;
            view.Disposed += (sender, args) => started.TrySetResult(false);
            core.NavigationStarting += (sender, args) => { args.Cancel = served || args.Uri != page; };
            core.FrameNavigationStarting += (sender, args) => { args.Cancel = true; };
            core.NavigationCompleted += (sender, args) =>
            {
                if (!args.IsSuccess && view == qrView) Dispatch(() => FinishQr(request, "error"));
            };
            core.ProcessFailed += (sender, args) => Dispatch(() => FinishQr(request, "error"));
            core.AddWebResourceRequestedFilter("*", CoreWebView2WebResourceContext.All, CoreWebView2WebResourceRequestSourceKinds.All);
            core.WebResourceRequested += (sender, args) =>
            {
                string url = args.Request.Uri;
                if (!served && view == qrView && url == page && args.ResourceContext == CoreWebView2WebResourceContext.Document)
                {
                    served = true;
                    args.Response = BiliSession.RequestPage(env, "host.qrcodegen.js", "host.bili-qr.js");
                    return;
                }
                string route = url.StartsWith(Passport + QrPath, StringComparison.Ordinal) ?
                    url.Substring(Passport.Length + QrPath.Length) : "";
                if (!served || terminal || view != qrView || args.Request.Method != "GET" ||
                    (route != "generate" && !PollPath.IsMatch(route)))
                {
                    args.Response = env.CreateWebResourceResponse(null, 403, "Forbidden", "");
                    return;
                }
#if UITEST
                if (phase != "login-live") args.Response = QrFixture(env, route);
                else if (route != "generate") livePolls++;
#endif
            };
            core.WebMessageReceived += (sender, args) =>
            {
                if (view != qrView || terminal || !served || args.Source != page || core.Source != page) return;
                var message = args.WebMessageAsJson;
                if (message.Length > 33000) return;
                Dictionary<string, object> data;
                try { data = json.Deserialize<Dictionary<string, object>>(message); }
                catch (Exception) { return; }
                object value;
                if (data == null || !data.TryGetValue("phase", out value)) return;
                string state = value as string;
                if (state == "ready")
                {
                    string pixels = data.TryGetValue("pixels", out value) ? value as string : null;
                    if (pixels == null || !Regex.IsMatch(pixels, @"\A[01]+\z")) return;
                    int n = (int)Math.Sqrt(pixels.Length);
                    if (n < 21 || n > 177 || n % 4 != 1 || n*n != pixels.Length) return;
                    started.TrySetResult(true);
                    Send(new { status = "biliQR", request, phase = state, pixels });
                }
                else if (state == "scanned")
                    Send(new { status = "biliQR", request, phase = state });
                else if (state == "confirmed" || state == "expired" || state == "error")
                {
                    terminal = true;
                    started.TrySetResult(true);
                    Dispatch(() => FinishQr(request, state));
                }
            };
            core.Navigate(page);
            await started.Task;
        }

        private async void LogoutBili()
        {
            var session = bili;
            if (signingOut || session == null || qrView != null) return;
            signingOut = true;
            ++statusCheck;
            SyncFollowOwner();
            bool cleared = await session.SignOut();
            signingOut = false;
            if (closing || session != bili) return;
            Send(new { status = "biliLogout", cleared });
            CheckBili();
        }
    }
}
