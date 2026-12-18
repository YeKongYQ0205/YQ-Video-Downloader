using System;
using System.Drawing;
using System.IO;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Security.Principal;
using System.Threading;
using System.Windows.Forms;

[assembly: AssemblyTitle("YQ视频下载器")]
[assembly: AssemblyProduct("YQ视频下载器 · 桌面版")]
[assembly: AssemblyDescription("Windows 11 视频检索和批量下载")]
[assembly: System.Runtime.Versioning.TargetFramework(".NETFramework,Version=v4.8")]

namespace YQDesktop
{
    internal static class Program
    {
        internal const string Name = "YQ视频下载器";
        internal static Action AfterExit;
        internal static readonly string Bin = Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "runtime");
        internal static readonly string Profile =
#if UITEST
            Environment.GetEnvironmentVariable("YQ_TEST_PROFILE");
#else
            Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "DSH-Go", "VideoBatchDesktop");
#endif
        [STAThread]
        private static int Main()
        {
            Application.EnableVisualStyles();
            Application.SetCompatibleTextRenderingDefault(false);
            try
            {
                foreach (string dll in new[] { "Microsoft.Web.WebView2.Core.dll", "Microsoft.Web.WebView2.WinForms.dll", "WebView2Loader.dll" })
                {
                    if (File.Exists(Path.Combine(Bin, dll))) continue;
                    Error("缺少 " + dll + "。请完整解压桌面版，保留程序旁的 runtime 文件夹。");
                    return 1;
                }
                Directory.CreateDirectory(Profile);
                int result = RunOnce();
                if (AfterExit != null)
                {
                    try { AfterExit(); }
                    catch (Exception e) { Error("无法启动维护程序。\n" + ReleaseClient.Explain(e)); return 1; }
                }
                return result;
            }
            catch (Exception error)
            {
                Error("程序无法启动。请检查桌面版是否已完整解压，且当前用户可写入本地应用数据目录。\n\n错误类型  " + error.GetType().Name);
                return 1;
            }
        }

        private static int RunOnce()
        {
            var key = @"Local\YQVideoBatchDesktop_" + WindowsIdentity.GetCurrent().User.Value;
#if UITEST
            key += "_Test_" + Environment.GetEnvironmentVariable("YQ_TEST_KEY");
#endif
            bool first;
            using (var signal = new EventWaitHandle(false, EventResetMode.AutoReset, key + "_Show"))
            using (var instance = new Mutex(false, key, out first))
            {
                if (!first) { signal.Set(); return 0; }
                // The installer and uninstaller both wait for this marker to
                // disappear. A second launch still wakes the original window.
#if !UITEST
                using (var marker = new Mutex(false, @"Local\YQVideoDownloader.AppRunning"))
#endif
                using (var form = new DesktopWindow())
                {
                    // Start listening after creating the HWND. An early second
                    // launch remains signalled until the first window is up.
                    var handle = form.Handle;
                    var registration = ThreadPool.RegisterWaitForSingleObject(signal, delegate { form.WakeUp(); }, null, Timeout.Infinite, false);
                    try { Application.Run(form); }
                    finally { registration.Unregister(null); }
                    return Environment.ExitCode;
                }
            }
        }

        internal static void Error(string message)
        {
#if UITEST
            File.WriteAllText(Path.Combine(Profile, "startup-error.txt"), message);
            Environment.ExitCode = 1;
#else
            MessageBox.Show(message, Name, MessageBoxButtons.OK, MessageBoxIcon.Error);
#endif
        }
    }
}
