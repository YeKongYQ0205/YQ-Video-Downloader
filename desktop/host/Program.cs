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
[assembly: AssemblyDescription("哔哩哔哩与抖音作品批量下载、直播录制")]
[assembly: System.Runtime.Versioning.TargetFramework(".NETFramework,Version=v4.8")]

namespace YQDesktop
{
    internal static class Program
    {
        internal const string Name = "YQ视频下载器";
        internal static Action AfterExit;
        internal static bool Reopen;
        internal static readonly string Bin = Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "runtime");
        internal static readonly string Profile =
#if UITEST
            Environment.GetEnvironmentVariable("YQ_TEST_PROFILE");
#else
            ProfilePaths.DefaultRoot;
#endif
        [STAThread]
        private static int Main()
        {
            Application.EnableVisualStyles();
            Application.SetCompatibleTextRenderingDefault(false);
            try
            {
                int result;
                do
                {
                    Reopen=false;
                    string problem=StartupDiagnostic.MissingComponent(Bin);
                    if (problem=="")
                    {
                        try
                        {
#if UITEST
                            if (Environment.GetEnvironmentVariable("YQ_TEST_PHASE")=="profile-denied") throw new UnauthorizedAccessException();
#endif
                            Directory.CreateDirectory(Profile);
                            if (HostChecks.Profile(Profile)!="profile-ok") problem="profile-denied";
                        }
                        catch (Exception) { problem="profile-denied"; }
                    }
                    if (problem!="")
                    {
                        if (StartupDiagnostic.Show(null,problem,false)!=DialogResult.Retry) return 1;
                        Reopen=true;
                        result=1;
                        continue;
                    }
                    result=RunOnce();
                } while (Reopen && AfterExit==null);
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
