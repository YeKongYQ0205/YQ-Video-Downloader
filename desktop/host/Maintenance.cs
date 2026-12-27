using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Text.RegularExpressions;
using System.Threading;
using System.Threading.Tasks;
using System.Windows.Forms;
using Microsoft.Win32;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private readonly ReleaseClient releases = new ReleaseClient();
        private CancellationTokenSource updateOperation;
        private ReleaseInfo available;
        private string package;
        private string lastNotice;
        private string uninstallTicket;

        // Never execute a command string from a message or the registry.
        private static string RegisteredUninstaller()
        {
            try
            {
                var dir = Path.GetFullPath(Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "maintenance"));
                using (var entry = Registry.CurrentUser.OpenSubKey(
                    @"Software\Microsoft\Windows\CurrentVersion\Uninstall\" + BuildInfo.AppId + "_is1"))
                {
                    if (entry == null) return null;
                    string path = (entry.GetValue("UninstallString") as string ?? "").Trim().Trim('"');
                    if (!Path.IsPathRooted(path) || !Regex.IsMatch(Path.GetFileName(path), @"\Aunins[0-9]{3}\.exe\z",
                        RegexOptions.IgnoreCase | RegexOptions.CultureInvariant)) return null;
                    string real = Path.GetFullPath(path);
                    return string.Equals(Path.GetDirectoryName(real), dir, StringComparison.OrdinalIgnoreCase)
                        && File.Exists(real) && File.Exists(Path.ChangeExtension(real,".dat")) ? real : null;
                }
            }
            catch (Exception) { return null; }
        }

        private void DescribeInstallation()
        {
            Send(new { status="update", phase="info", version=BuildInfo.Version, installed=RegisteredUninstaller()!=null });
        }

        private void MaintenanceWarning(string message)
        {
            Send(new { status="update", phase="warning", message });
        }

        private void CancelUninstall(string message = null)
        {
            uninstallTicket = null;
            Send(new { status="uninstall", message });
        }

        private void ReviewUninstall(bool final, Dictionary<string,object> data)
        {
            string ticket = uninstallTicket;
            uninstallTicket = null;
            object value, clearLogins = null, clearSettings = null, clearHistory = null;
            if (final && (ticket == null || !data.TryGetValue("ticket", out value) || !object.Equals(value,ticket)
                || !data.TryGetValue("confirmed", out value) || !object.Equals(value,true)
                || !data.TryGetValue("clearLogins", out clearLogins) || !(clearLogins is bool)
                || !data.TryGetValue("clearSettings", out clearSettings) || !(clearSettings is bool)
                || !data.TryGetValue("clearHistory", out clearHistory) || !(clearHistory is bool)))
            {
                CancelUninstall("确认已失效，请重新开始卸载。");
                return;
            }
            if (!Visible || busy || liveBusy || HistoryWriting || SearchBusy || picking || updateOperation != null || exitConfirmed)
            {
                CancelUninstall(HistoryWriting ? HistoryWait : SearchBusy ? "请等待检索和结果保存完成后再卸载。" : "请先暂停下载，并等待当前操作完成。");
                return;
            }
            string exe = RegisteredUninstaller();
            if (exe == null)
            {
                CancelUninstall("没有找到卸载程序，请使用 Windows 设置中的「已安装的应用」。");
                DescribeInstallation();
                return;
            }
            if (!final)
            {
                uninstallTicket = Guid.NewGuid().ToString("N");
                Send(new { status="uninstall", ticket=uninstallTicket });
                return;
            }
            // Both confirmations have completed. Inno shows the branded progress
            // window and errors, without a third Yes/No box or a forced restart.
            var launch = new ProcessStartInfo(exe, "/SILENT /NORESTART /YQTHEME=" + (darkTheme ? "dark" : "light")
                + " /YQCLEARLOGINS=" + ((bool)clearLogins ? "1" : "0")
                + " /YQCLEARSETTINGS=" + ((bool)clearSettings ? "1" : "0")
                + " /YQCLEARHISTORY=" + ((bool)clearHistory ? "1" : "0"))
            {
                UseShellExecute=false, WorkingDirectory=Path.GetDirectoryName(exe)
            };
            Program.AfterExit = delegate { using (Process.Start(launch)) { } };
            exitConfirmed = true;
            Dispatch(Close);
        }

        private void ShowGuide()
        {
            using (var stream = typeof(DesktopWindow).Assembly.GetManifestResourceStream("guide.txt"))
            {
                if (stream == null) { Note("使用说明暂不可用，请查看程序目录中的使用说明.txt。"); return; }
                using (var text = new StreamReader(stream))
                    Send(new { status="guide", text=text.ReadToEnd().Replace("{version}", BuildInfo.Version) });
            }
        }

        // The view never supplies a URL, command or file path. Opening Issues
        // does not include the user's links, settings or diagnostic data.
        private void OpenProjectPage(bool feedback)
        {
            string page = feedback ? "https://github.com/" + BuildInfo.Repository + "/issues" : ReleaseInfo.Releases;
#if UITEST
            if (TestMaintenance()) { Log("Project page " + page); return; }
#endif
            try { using (Process.Start(new ProcessStartInfo(page) { UseShellExecute = true })) { } }
            catch { Note("无法打开默认浏览器，请检查浏览器设置。"); }
        }

        private bool HandleMaintenance(string action, Dictionary<string,object> data)
        {
            object value;
            switch (action)
            {
                case "checkUpdate":
                    if (updateOperation == null) CheckOrDownload(false, data.TryGetValue("automatic",out value) && object.Equals(true,value));
                    return true;
                case "downloadUpdate":
                    if (updateOperation == null && available != null && available.IsNew) CheckOrDownload(true,false);
                    return true;
                case "cancelUpdate":
                    if (updateOperation != null) updateOperation.Cancel();
                    return true;
                case "releasePage":
                    try { ReleaseInfo.OpenPage(); }
                    catch { MaintenanceWarning("无法打开默认浏览器。"); }
                    return true;
                case "guide":
                    ShowGuide();
                    return true;
                case "feedback":
                case "releaseHistory":
                    OpenProjectPage(action == "feedback");
                    return true;
                case "cancelUninstall":
                    uninstallTicket = null;
                    return true;
                case "reviewUninstall":
                case "uninstall":
                    ReviewUninstall(action=="uninstall", data);
                    return true;
                case "installUpdate":
                    if (!data.TryGetValue("confirmed",out value) || !object.Equals(true,value)) return true;
                    if (busy || liveBusy || HistoryWriting || SearchBusy || picking || updateOperation != null || exitConfirmed)
                    {
                        MaintenanceWarning(HistoryWriting ? HistoryWait : SearchBusy ? "请等待检索和结果保存完成后再安装更新。" : "请先暂停下载或等待当前操作完成。");
                        return true;
                    }
                    ReleaseInfo version = available;
                    string path = package;
                    if (version == null || !version.IsNew || !File.Exists(path))
                    {
                        package = null;
                        Send(new { status="update",phase="error",message="安装包已失效，请重新检查更新。" });
                        return true;
                    }
                    Program.AfterExit = () => version.StartInstaller(path);
                    exitConfirmed = true;
                    Dispatch(Close);
                    return true;
                default: return false;
            }
        }

        private async void CheckOrDownload(bool download, bool automatic)
        {
            using (var operation = new CancellationTokenSource())
            {
                updateOperation = operation;
                try
                {
                    if (download)
                    {
                        Send(new { status="update",phase="downloading",bytes=0 });
                        var progress = new Progress<long>(bytes => {
                            if (!closing && updateOperation == operation) Send(new { status="update",phase="downloading",bytes });
                        });
                        var directory = Path.Combine(Path.GetTempPath(), "YQVideoDownloader", "Updates", available.Version.ToString());
                        var verified = await releases.Download(available, directory, progress, operation.Token);
                        operation.Token.ThrowIfCancellationRequested();
                        package = verified;
                        if (!closing) Send(new { status="update",phase="ready" });
                        return;
                    }
                    Send(new { status="update", phase="checking" });
#if UITEST
                    if (TestMaintenance())
                    {
                        await Task.Delay(100,operation.Token);
                        Send(new { status="update",phase="current",latest=BuildInfo.Version });
                        return;
                    }
#endif
                    var result = await releases.Check(operation.Token);
                    if (closing) return;
                    operation.Token.ThrowIfCancellationRequested();
                    if (available == null || result.Version != available.Version || result.Hash != available.Hash) package = null;
                    available = result;
                    string next = !result.IsNew ? "current" : File.Exists(package) ? "ready" : "available";
                    bool notify = result.IsNew && automatic && lastNotice != result.Version.ToString();
                    Send(new { status="update",phase=next,latest=result.Version.ToString(),notes=result.Notes,total=result.Size,remind=notify && Visible });
                    if (notify)
                    {
                        lastNotice = result.Version.ToString();
                        if (!Visible) tray.ShowBalloonTip(5000,"发现新版本 v" + lastNotice,"在「设置 → 关于软件」中查看新版内容并安装。",ToolTipIcon.Info);
                    }
                }
                catch (Exception error)
                {
                    if (closing) return;
                    if (operation.IsCancellationRequested)
                        Send(new { status="update",phase=download ? "available" : "idle" });
                    else
                        Send(new { status="update",phase="error",message=ReleaseClient.Explain(error) });
                }
                finally { updateOperation = null; }
            }
        }

        private void StopMaintenance()
        {
            if (updateOperation != null) updateOperation.Cancel();
            releases.Dispose();
        }
    }
}
