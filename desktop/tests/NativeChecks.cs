using System;
using System.Collections.Generic;
using System.IO;
using System.Text;
using System.Web.Script.Serialization;

namespace YQDesktop
{
    // Standalone harness. Never linked into the application or the installer.
    internal static class NativeChecks
    {
        private static void Require(bool ok, string why)
        {
            if (!ok) throw new InvalidOperationException(why);
        }
        private static int Main(string[] args)
        {
            if (args.Length==1 && args[0]=="--slow-fixture") { System.Threading.Thread.Sleep(15000); return 1; }
            if (Environment.GetEnvironmentVariable("YQ_ARGUMENT_CHECK")=="1")
            {
                if (args.Length!=1 || args[0]!=Environment.GetEnvironmentVariable("YQ_EXPECTED_FILE")) return 2;
                string folder=Environment.GetEnvironmentVariable("YQ_TEST_PROFILE");
                if (!Path.GetFullPath(args[0]).StartsWith(folder+"\\",StringComparison.OrdinalIgnoreCase)) return 3;
                File.WriteAllText(Path.Combine(Path.GetDirectoryName(args[0]),"one-argument.txt"),"ok");
                return 0;
            }
            try
            {
                string profile = Environment.GetEnvironmentVariable("YQ_TEST_PROFILE");
                Require(!String.IsNullOrEmpty(profile) && Path.GetPathRoot(profile).Equals(@"E:\", StringComparison.OrdinalIgnoreCase), "Isolated profile required");
                Directory.CreateDirectory(profile);
                CheckPrivacy(profile);
                CheckTools(profile);
                CheckPlayer(profile);
                Require(StartupDiagnostic.MissingComponent(profile)=="runtime-missing","Missing startup DLLs");
                Console.WriteLine("Native checks passed");
                return 0;
            }
            catch (Exception e) { Console.Error.WriteLine(e.GetType().Name + " " + e.Message); return 1; }
        }
        private static void CheckPlayer(string profile)
        {
            string dir=Directory.CreateDirectory(Path.Combine(profile,"player-"+Guid.NewGuid().ToString("N"))).FullName;
            string source=System.Reflection.Assembly.GetExecutingAssembly().Location;
            string exe=Path.Combine(dir,"播放器 & 1.exe");
            File.Copy(source,exe);
            Require(LocalPlayer.Load(dir)==null,"Default preference");
            LocalPlayer player=LocalPlayer.Select(exe);
            Require(player!=null && player.Available(),"Local selection");
            player.Save(dir);
            LocalPlayer other=LocalPlayer.Load(dir);
            Require(other!=null && other.Available(),"Preference round trip");
            string media=Path.Combine(dir,"片名 [01] & 100%!.mka");
            var request=other.Command(media);
            Require(!request.UseShellExecute && request.Arguments=="\""+media+"\"" && request.FileName==exe,"Single file argument");
            foreach (string unsafePath in new[]{@"\\server\share\app.exe", "script.cmd", exe+" /argument", @"C:\Windows\System32\cmd.exe",media})
                Require(LocalPlayer.Select(unsafePath)==null,"Unsafe player selection");
            Environment.SetEnvironmentVariable("YQ_ARGUMENT_CHECK","1");
            Environment.SetEnvironmentVariable("YQ_EXPECTED_FILE",media);
            try
            {
                File.WriteAllBytes(media,new byte[]{0});
                Require(other.Launch(media),"Local player did not start");
                Require(System.Threading.SpinWait.SpinUntil(()=>File.Exists(Path.Combine(dir,"one-argument.txt")),5000),"Incorrect argument count or quoting");
            }
            finally
            {
                Environment.SetEnvironmentVariable("YQ_ARGUMENT_CHECK",null);
                Environment.SetEnvironmentVariable("YQ_EXPECTED_FILE",null);
            }
            Require(System.Threading.SpinWait.SpinUntil(delegate {
                try { File.AppendAllText(exe,"changed");return true; }
                catch (IOException) { return false; }
            },5000),"Test player still running");
            Require(!other.Available(),"Changed executable accepted");
            LocalPlayer.Reset(dir);
            Require(LocalPlayer.Load(dir)==null,"Default was not restored");
            foreach (string ext in new[]{".wav",".ogg",".flac",".opus",".mka",".aac",".ac3",".eac3",".ts",".m4v"})
                Require(DesktopWindow.CanOpenExtension(ext,false),"Unsupported media "+ext);
            foreach (string ext in new[]{".ass",".json",".xml",".srt"})
                Require(!DesktopWindow.CanOpenExtension(ext,false) && DesktopWindow.CanOpenExtension(ext,true),"Attachment policy");
        }
        private static void CheckTools(string profile)
        {
            var dir = Directory.CreateDirectory(Path.Combine(profile, "tools-" + Guid.NewGuid().ToString("N"))).FullName;
            var token = System.Threading.CancellationToken.None;
            Require(HostChecks.Tool("muxer", dir, token) == "tool-missing", "Missing file not detected");
            File.WriteAllText(Path.Combine(dir,"ffmpeg.exe"), "unexpected");
            Require(HostChecks.Tool("muxer", dir, token) == "tool-mismatch", "Changed tool was accepted");
            var slow=new System.Diagnostics.ProcessStartInfo {
                FileName=System.Reflection.Assembly.GetExecutingAssembly().Location,Arguments="--slow-fixture",
                WorkingDirectory=dir,UseShellExecute=false,CreateNoWindow=true,
                RedirectStandardInput=true,RedirectStandardOutput=true,RedirectStandardError=true
            };
            Require(HostChecks.RunTool(slow,token,250)=="tool-timeout","Unresponsive tool");
            Require(HostChecks.RunTool(slow,new System.Threading.CancellationToken(true),250)=="cancelled","Cancellation lost");
            Require(HostChecks.Profile(profile) == "profile-ok", "Isolated profile access");
            Require(HostChecks.Profile(Path.Combine(dir,"ffmpeg.exe")) == "profile-denied", "File mistaken for directory");
            foreach (string key in new[] { "muxer", "probe", "downloader" })
                Require(HostChecks.Tool(key, Environment.GetEnvironmentVariable("VB_BIN"), token) == "tool-ok", "Bundled tool check " + key);
        }

        private static void CheckPrivacy(string profile)
        {
            const string secret = @"Bearer pretend-token https://invalid.test/?cookie=private \\private-share\Videos E:\private\敏感标题";
            var rows = new List<CheckResult>();
            rows.Add(DiagnosticBook.Result("network", "login"));
            rows.Add(DiagnosticBook.Result("storage", "output-offline"));
            rows.Add(DiagnosticBook.Result("media", secret));
            rows.Add(DiagnosticBook.Result(secret, secret));
            string report = DiagnosticBook.Report(rows);
            var previous = new Dictionary<string,string> {{"network","network"},{"storage",secret},{"media","engine-ok"}};
            var followUp = new[] { DiagnosticBook.Result("network","receiving"), DiagnosticBook.Result("storage","storage-ok"),
                DiagnosticBook.Result("media","no-selection") };
            string recheck = DiagnosticBook.Report(followUp,previous);
            Require(recheck.Contains("复查通过") && recheck.Contains("网络连接中断") && !recheck.Contains("engine-ok") &&
                !recheck.Contains("pretend") && !recheck.Contains("敏感"), "Unsafe or missing recheck");
            Require(!DiagnosticBook.Report(new[] { DiagnosticBook.Result("network","no-request") },previous).Contains("复查通过"),
                "Insufficient evidence marked resolved");
            Require(DiagnosticBook.Result("queue","queue-waiting").state=="ok", "Parked queue classification");
            Require(report.Contains("login") && report.Contains("output-offline") && report.Contains(BuildInfo.Version), "No stage or version");
            foreach (string value in new[] { "Bearer", "https", "private", "cookie", "敏感", "pretend", @"E:\" })
                Require(!report.Contains(value) && !new JavaScriptSerializer().Serialize(rows).Contains(value), "Raw information returned");
            var entry = DiagnosticBook.Result("network", "no-request");
            Require(entry.state == "unknown", "Missing request treated as success");
            Require(DiagnosticBook.Result("storage", "engine-ok").state == "unknown", "Wrong stage accepted");
            string file = Path.Combine(profile, "preview-" + Guid.NewGuid().ToString("N") + ".txt");
            DiagnosticBook.Write(file, report);
            Require(File.ReadAllText(file, new UTF8Encoding(false, true)) == report, "Preview mismatch");
        }
    }
}
