// Linked only into ReleaseTests.exe, outside the public artifact directory.
using System;
using System.Drawing;
using System.IO;
using System.Linq;
using System.Net;
using System.Net.Http;
using System.Threading;
using System.Threading.Tasks;
using System.Windows.Forms;

namespace YQDesktop
{
    internal sealed partial class InstallerDownload
    {
        private sealed class Fixture : HttpMessageHandler
        {
            internal byte[] Json;
            internal string Source, Mode="";
            internal int Count;
            internal Fixture(string dir)
            {
                Json=File.ReadAllBytes(Path.Combine(dir,"latest.json"));
                Source=Path.Combine(dir,ReleaseInfo.Read(Json).Name);
            }

            protected override Task<HttpResponseMessage> SendAsync(HttpRequestMessage request,CancellationToken cancel)
            {
                Count++;
                string url=request.RequestUri.AbsoluteUri;
                if (Mode=="redirect" || Mode=="loop")
                {
                    var redirect=new HttpResponseMessage(HttpStatusCode.Redirect);
                    redirect.Headers.Location=Mode=="loop"?request.RequestUri:new Uri("https://outside.invalid/other.exe");
                    return Task.FromResult(redirect);
                }
                if (Mode=="missing") return Task.FromResult(new HttpResponseMessage(HttpStatusCode.NotFound));
                var response=new HttpResponseMessage(HttpStatusCode.OK);
                if (url==ReleaseInfo.Manifest)
                    response.Content=new ByteArrayContent(Json);
                else
                {
                    var info=ReleaseInfo.Read(Json);
                    Assert(url==info.DownloadUrl,"fixed version URL");
                    if (Mode=="short") response.Content=new ByteArrayContent(new byte[512]);
                    else if (Mode=="bad") response.Content=new ByteArrayContent(new byte[info.Size]);
                    else response.Content=new StreamContent(File.OpenRead(Source));
                }
                return Task.FromResult(response);
            }
        }

        private sealed class StopTransfer : IProgress<long>
        {
            private readonly CancellationTokenSource token;
            internal StopTransfer(CancellationTokenSource value) { token=value; }
            public void Report(long n) { if (n>0) token.Cancel(); }
        }

        private static void Assert(bool ok,string name)
        {
            if (!ok) throw new Exception("FAIL "+name);
            Console.WriteLine("OK  "+name);
        }

        private static async Task Reject(Func<Task> test,string name,string expected)
        {
            try { await test(); }
            catch (Exception error)
            {
                Assert(error.Message.Contains(expected),name);
                return;
            }
            throw new Exception("Accepted invalid input: "+name);
        }

        private static async Task Verify(string assetsDir,string workDir,string mode)
        {
            var none=CancellationToken.None;
            var info=ReleaseInfo.Read(File.ReadAllBytes(Path.Combine(assetsDir,"latest.json")));
            bool emulateOld=mode=="--older";
            Assert(info.IsNew==emulateOld,"version comparison");
            Assert(info.Matches(Path.Combine(assetsDir,info.Name)),"signed installer hash");
            Assert(info.DownloadUrl==ReleaseInfo.Releases+"/download/v"+info.Version+"/"+info.Name,"fixed release URL");
            if (mode=="--online" || mode=="--older")
            {
                using (var source=new ReleaseClient())
                {
                    var live=await source.Check(none);
                    Assert(live.Version==info.Version && live.Hash==info.Hash && live.IsNew==emulateOld,"live signed update response");
                    if (emulateOld) return;
                    string saved=await source.Download(live,workDir,null,none);
                    Assert(live.Matches(saved),"live anonymous download matches release");
                }
                return;
            }
            foreach (string bad in new[] { "http://github.com/"+BuildInfo.Repository+"/releases/x",
                "https://github.com/other/repo/releases/download/v1/file.exe","https://github.com.evil.invalid/x",
                "https://objects.githubusercontent.com:8080/file","https://gh@release-assets.githubusercontent.com/x",
                "https://objects.githubusercontent.com/x#fragment","file:///C:/program.exe" })
                Assert(!ReleaseClient.Trusted(new Uri(bad)),"untrusted address blocked");
            Assert(ReleaseClient.Trusted(new Uri(ReleaseInfo.Manifest)) &&
                ReleaseClient.Trusted(new Uri("https://release-assets.githubusercontent.com/x")),"GitHub release hosts accepted");
            var mock=new Fixture(assetsDir);
            using (var source=new ReleaseClient(mock))
            {
                byte[] original=mock.Json;
                mock.Json=(byte[])original.Clone();
                mock.Json[49]=mock.Json[49]==(byte)'A'?(byte)'B':(byte)'A';
                await Reject(()=>source.Check(none),"changed signed payload","签名");
                mock.Json=(byte[])original.Clone();
                mock.Json[mock.Json.Length-19]=(byte)(mock.Json[mock.Json.Length-19]==65?66:65);
                await Reject(()=>source.Check(none),"changed signature","签名");
                mock.Json=new byte[30000];
                await Reject(()=>source.Check(none),"oversized manifest","大小");
                mock.Json=original;
                mock.Mode="redirect";
                int count=mock.Count;
                await Reject(()=>source.Check(none),"redirect to outside domain","地址");
                Assert(mock.Count==count+1,"no request to outside domain");
                mock.Mode="loop";
                await Reject(()=>source.Check(none),"redirect loop","跳转");
                mock.Mode="missing";
                await Reject(()=>source.Check(none),"missing asset","正式版本");
                mock.Mode="short";
                await Reject(()=>source.Download(info,workDir,null,none),"truncated installer","大小");
                mock.Mode="bad";
                await Reject(()=>source.Download(info,workDir,null,none),"different installer with same size","完整性");
                mock.Mode="";
                bool stopped=false;
                using (var cancel=new CancellationTokenSource())
                {
                    try { await source.Download(info,workDir,new StopTransfer(cancel),cancel.Token); }
                    catch (Exception) { stopped=cancel.IsCancellationRequested; }
                }
                Assert(stopped && !Directory.EnumerateFiles(workDir).Any(),"cancellation cleans owned partial only");
                string originalFile=Path.Combine(workDir,info.Name);
                File.WriteAllText(originalFile,"unrelated data");
                string result=await source.Download(info,workDir,null,none);
                Assert(result!=originalFile && File.ReadAllText(originalFile)=="unrelated data" && info.Matches(result),
                    "never overwrite an existing different file");
                var verified=Path.Combine(workDir,"verified");
                var saved=await source.Download(info,verified,null,none);
                count=mock.Count;
                string cached=await source.Download(info,verified,null,none);
                Assert(cached==saved && count==mock.Count && info.Matches(cached),"reverify a matching local copy");
                Assert(!Directory.EnumerateFiles(workDir,"*.partial",SearchOption.AllDirectories).Any(),"no partial files left behind");
                bool refused=false;
                try { info.StartInstaller(originalFile); } catch (InvalidDataException) { refused=true; }
                Assert(refused,"reject a substituted file at launch");
            }
        }

        private void CaptureClient(string path)
        {
            using (var shot=new Bitmap(ClientSize.Width,ClientSize.Height))
            {
                using (Graphics draw=Graphics.FromImage(shot))
                {
                    draw.Clear(BackColor);
                    OnPaint(new PaintEventArgs(draw,ClientRectangle));
                    foreach (Control c in Controls)
                    {
                        if (!c.Visible || c.Width<=0) continue;
                        using (var item=new Bitmap(c.Width,c.Height))
                        {
                            c.DrawToBitmap(item,new Rectangle(Point.Empty,c.Size));
                            draw.DrawImageUnscaled(item,c.Location);
                        }
                    }
                }
                shot.Save(path,System.Drawing.Imaging.ImageFormat.Png);
            }
        }

        private static void VerifyForm(string assetsDir,string workDir,bool dark)
        {
            string flavor=dark?"dark":"light";
            var mock=new Fixture(assetsDir);
            Exception failure=null;
            using (var http=new ReleaseClient(mock))
            using (var form=new InstallerDownload(http,Path.Combine(workDir,"verified"),dark))
            {
                form.ShowInTaskbar=false;
                form.Opacity=0;
                form.Shown+=async delegate
                {
                    try
                    {
                        mock.Mode="missing";
                        await form.Run(false);
                        Assert(form.primary.Text=="重新检查","show retry if offline");
                        mock.Mode="";
                        await form.Run(false);
                        Assert(form.release!=null && form.primary.Text=="下载安装包","ready to download");
                        form.CaptureClient(Path.Combine(workDir,"downloader-"+flavor+".png"));
                        form.ProgressChanged(form.release.Size/2);
                        Assert(form.amount.Text=="50%" || form.amount.Text=="49%","download progress");
                        await form.Run(true);
                        Assert(form.package!=null && form.primary.Text=="开始安装" && form.release.Matches(form.package),"install only after verification");
                        form.CaptureClient(Path.Combine(workDir,"ready-"+flavor+".png"));
                    }
                    catch (Exception e) { failure=e; }
                    finally { form.Close(); }
                };
                Application.Run(form);
            }
            if (failure!=null) throw failure;
        }

        [STAThread]
        private static int Main(string[] args)
        {
            try
            {
                Application.EnableVisualStyles();
                Application.SetCompatibleTextRenderingDefault(false);
                Assert(Path.IsPathRooted(Downloads()),"known Downloads folder");
                string mode=args.Length>2?args[2]:"--local";
                Directory.CreateDirectory(args[1]);
                Verify(args[0],args[1],mode).GetAwaiter().GetResult();
                if (mode=="--local")
                {
                    VerifyForm(args[0],args[1],true);
                    VerifyForm(args[0],args[1],false);
                }
                Console.WriteLine("PASS "+mode);
                return 0;
            }
            catch (Exception e)
            {
                Console.Error.WriteLine(e.GetType().Name+": "+(e.Message.StartsWith("FAIL ")?e.Message:ReleaseClient.Explain(e)));
                return 1;
            }
        }
    }
}
