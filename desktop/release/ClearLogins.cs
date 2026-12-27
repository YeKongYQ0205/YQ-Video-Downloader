using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Threading;
using System.Threading.Tasks;
using System.Windows.Forms;
using Microsoft.Web.WebView2.Core;

[assembly: AssemblyTitle("YQ视频下载器 · 卸载数据清理")]
[assembly: AssemblyDescription("清理未完成任务、临时文件和用户选择的本机数据")]

namespace YQDesktop
{
    // Keep the v1.0.3 installed name so an upgrade replaces the old cleaner.
    // The command line accepts switches only, never data paths.
    internal static class ClearLogins
    {
        [STAThread]
        private static int Main(string[] args)
        {
            try
            {
                if (args.Length < 1 || args.Length > 4) return 2;
#if LOGIN_TEST
                string root = LoginFixture.Root();
                string temp = Path.Combine(Path.GetDirectoryName(root), "UpdateTemp");
                if (args[0] != "--uninstall")
                    return Run(owner => LoginFixture.Check(owner, root, args[0]));
#else
                string root = ProfilePaths.DefaultRoot;
                string temp = Path.GetTempPath();
#endif
                if (args[0] != "--uninstall" || !Path.IsPathRooted(root)) return 2;
                var choices = new HashSet<string>(StringComparer.Ordinal);
                for (int i = 1; i < args.Length; ++i)
                {
                    if (args[i] != "--logins" && args[i] != "--settings" && args[i] != "--history") return 2;
                    if (!choices.Add(args[i])) return 2;
                }
                using (Mutex.OpenExisting(@"Local\" + BuildInfo.AppId + ".ClearLogins"))
                    return Clear(root, temp, choices);
            }
            catch (Exception) { return 1; }
        }

        // WebView2 needs a message pump on the STA. The owner is never shown.
        private static int Run(Func<IntPtr,Task> action, int timeoutMs = 60000)
        {
            int result = 1;
            using (var host = new Control())
            using (var timeout = new System.Windows.Forms.Timer { Interval = timeoutMs })
            {
                IntPtr owner = host.Handle;
                timeout.Tick += delegate { Application.ExitThread(); };
                timeout.Start();
                host.BeginInvoke((Action)(async () =>
                {
                    try
                    {
                        await action(owner);
                        result = 0;
                    }
#if LOGIN_TEST
                    catch (Exception ex)
                    {
                        File.WriteAllText(Path.Combine(LoginFixture.Root(), "fixture-status.txt"),
                            ex.GetType().Name + " " + ex.HResult.ToString("X8"));
                    }
#else
                    catch (Exception) { /* Report failure by exit code only. */ }
#endif
                    finally { Application.ExitThread(); }
                }));
                Application.Run();
            }
            return result;
        }

        internal static async Task<CoreWebView2Controller> Open(IntPtr owner, string folder)
        {
            var options = new CoreWebView2EnvironmentOptions() { ExclusiveUserDataFolderAccess = true };
            // The previous WebView2 process may still be finishing its shutdown.
            for (int retry = 0; ; ++retry)
            {
                if (retry != 0) await Task.Delay(350);
                try
                {
                    var env = await CoreWebView2Environment.CreateAsync(null, folder, options);
                    if (!String.Equals(Path.GetFullPath(env.UserDataFolder).TrimEnd('\\'), folder, StringComparison.OrdinalIgnoreCase))
                        throw new InvalidOperationException();
                    var controller = await env.CreateCoreWebView2ControllerAsync(owner);
                    if (Path.GetFullPath(controller.CoreWebView2.Profile.ProfilePath).StartsWith(folder + "\\", StringComparison.OrdinalIgnoreCase))
                        return controller;
                    controller.Close();
                    throw new InvalidOperationException();
                }
                catch (Exception ex)
                {
                    if (ex.HResult != unchecked((int)0x8007139F) || retry >= 6) throw;
                }
            }
        }

        private static int Clear(string root, string temp, HashSet<string> choices)
        {
            UninstallFiles.CheckParents(root);
            UninstallFiles.CheckParents(temp);
            var files = new UninstallFiles();
            files.CollectUpdates(temp);
            var selected = new List<string>();
            var caches = new List<string>();
            bool skippedCache = false;
            if (UninstallFiles.Exists(root))
            {
                files.Collect(root, choices.Contains("--settings"), choices.Contains("--history"));
                foreach (string site in new[] { ProfilePaths.Main, ProfilePaths.Bili, ProfilePaths.Douyin })
                {
                    bool required = choices.Contains(site == ProfilePaths.Main ? "--settings" : "--logins");
                    string folder = Path.Combine(root, site);
                    try
                    {
                        if (!UninstallFiles.Exists(folder) || !UninstallFiles.Exists(Path.Combine(folder, "EBWebView"))
                            || !UninstallFiles.Exists(Path.Combine(folder, "EBWebView", "Default"))) continue;
                    }
                    catch (Exception)
                    {
                        if (required) return 4;
                        skippedCache = true;
                        continue;
                    }
                    if (required) selected.Add(folder);
                    caches.Add(folder);
                }
            }
            // Only a failed explicit selection may stop removal. Cache cleanup
            // runs last and cannot block file cleanup, even if WebView2 is missing.
            if (!ClearProfiles(selected, false)) return 4;
            files.Apply();
            return ClearProfiles(caches, true) && !skippedCache ? 0 : 3;
        }

        private static bool ClearProfiles(List<string> folders, bool cacheOnly)
        {
            if (folders.Count == 0) return true;
            try { return Run(owner => ClearBrowserData(owner, folders, cacheOnly), cacheOnly ? 10000 : 60000) == 0; }
            catch (Exception) { return false; }
        }

        private static async Task ClearBrowserData(IntPtr owner, List<string> folders, bool cacheOnly)
        {
            var sessions = new Dictionary<CoreWebView2Controller, CoreWebView2BrowsingDataKinds>();
            try
            {
                // Open all selected profiles before changing any of them.
                foreach (string folder in folders)
                {
                    var profile = Path.Combine(folder, "EBWebView", "Default");
                    UninstallFiles.CheckParents(profile);
                    if (!UninstallFiles.Exists(profile)) continue;
                    var kinds = cacheOnly ? CoreWebView2BrowsingDataKinds.DiskCache :
                        Path.GetFileName(folder) == ProfilePaths.Main ? CoreWebView2BrowsingDataKinds.LocalStorage :
                        CoreWebView2BrowsingDataKinds.AllSite;
                    sessions.Add(await Open(owner, folder), kinds);
                }
                foreach (var session in sessions)
                    await session.Key.CoreWebView2.Profile.ClearBrowsingDataAsync(session.Value);
            }
            finally { foreach (var session in sessions.Keys) session.Close(); }
        }
    }
}
