// Compiled only into the private installer fixture. Never open a real site or
// use the normal desktop profile, even when running from the installed copy.
using System;
using System.IO;
using System.Text.RegularExpressions;
using System.Threading.Tasks;
using Microsoft.Web.WebView2.Core;

namespace YQDesktop
{
    internal static class LoginFixture
    {
        internal static string Root()
        {
            if (!Regex.IsMatch(BuildInfo.AppId, @"\AYQTest[a-f0-9]{32}\z"))
                throw new InvalidOperationException();
            var dir = new DirectoryInfo(AppDomain.CurrentDomain.BaseDirectory);
            while (dir != null && dir.Name != BuildInfo.AppId) dir = dir.Parent;
            if (dir == null || (dir.Attributes & FileAttributes.ReparsePoint) != 0)
                throw new InvalidOperationException();
            return Path.Combine(dir.FullName, "LoginProfiles");
        }

        internal static async Task Check(IntPtr owner, string root, string action)
        {
            if (action != "--seed" && action != "--kept" && action != "--cleared"
                && action != "--settings-cleared" && action != "--logins-cleared")
                throw new ArgumentException();
            const string domain = "session-check.example.test";
            string site = Directory.CreateDirectory(Path.Combine(root, "Blank")).FullName;
            File.WriteAllText(Path.Combine(site, "blank.html"), "<!doctype html><title>fixture</title>");
            foreach (string name in new[] { ProfilePaths.Main, ProfilePaths.Bili, ProfilePaths.Douyin })
            {
                var controller = await ClearLogins.Open(owner, Path.Combine(root, name));
                try
                {
                    var view = controller.CoreWebView2;
                    view.SetVirtualHostNameToFolderMapping(domain, site, CoreWebView2HostResourceAccessKind.DenyCors);
                    var loaded = new TaskCompletionSource<bool>(TaskCreationOptions.RunContinuationsAsynchronously);
                    view.NavigationCompleted += (sender, e) => loaded.TrySetResult(e.IsSuccess);
                    view.Navigate("https://" + domain + "/blank.html");
                    if (!await loaded.Task) throw new IOException();
                    var cookies = view.CookieManager;
                    if (action == "--seed")
                    {
                        var token = cookies.CreateCookie("fixture_http_only", "1", domain, "/");
                        token.IsSecure = token.IsHttpOnly = true;
                        token.Expires = DateTime.UtcNow.AddDays(1);
                        cookies.AddOrUpdateCookie(token);
                        await view.ExecuteScriptAsync("localStorage.setItem('preferences','test');localStorage.setItem('autoUpdate','0');document.cookie='marker=1; Max-Age=86400; Path=/; Secure'");
                    }
                    bool main = name == ProfilePaths.Main;
                    bool cookiesKept = main || (action != "--cleared" && action != "--logins-cleared");
                    bool storageKept = main ? action != "--cleared" && action != "--settings-cleared" : cookiesKept;
                    bool hasToken = (await cookies.GetCookiesAsync("https://" + domain + "/"))
                        .Exists(c => c.Name == "fixture_http_only");
                    string state = await view.ExecuteScriptAsync("[document.cookie.includes('marker=1'),localStorage.getItem('preferences'),localStorage.getItem('autoUpdate')]");
                    string expected = (cookiesKept ? "[true," : "[false,") + (storageKept ? "\"test\",\"0\"]" : "null,null]");
                    if (hasToken != cookiesKept || state != expected)
                    {
                        File.WriteAllText(Path.Combine(root, "fixture-failure.txt"), action + " " + name +
                            (hasToken != cookiesKept ? " HttpOnly marker mismatch" : " site data marker mismatch"));
                        throw new IOException();
                    }
                }
                finally { controller.Close(); }
            }
        }
    }
}
