using System;
using System.Diagnostics;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.IO;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Threading;
using System.Threading.Tasks;
using System.Windows.Forms;
using Microsoft.Win32;

[assembly: AssemblyTitle("YQ视频下载器 · 下载程序")]
[assembly: AssemblyProduct("YQ视频下载器")]
[assembly: AssemblyDescription("下载并校验 YQ视频下载器正式版安装包")]
[assembly: System.Runtime.Versioning.TargetFramework(".NETFramework,Version=v4.8")]

namespace YQDesktop
{
    internal sealed partial class InstallerDownload : Form
    {
        private static Color Hex(string value) { return ColorTranslator.FromHtml("#"+value); }
        private readonly Color background, surface, ink, muted, line, accent, good, failure;
        private readonly Color brand = Hex("ed5269");
        private readonly Button primary = new Button(), change = new Button(), page = new Button();
        private readonly Label headline = new Label(), caption = new Label(), state = new Label(),
            detail = new Label(), directory = new Label(), folderTitle = new Label(), amount = new Label();
        private readonly PictureBox logo = new PictureBox();
        private readonly ToolTip tooltip = new ToolTip();
        private readonly ReleaseClient client;
        private CancellationTokenSource operation;
        private ReleaseInfo release;
        private string folder, package;
        private long bytes;
        private bool exitPending;
        private float dpi = 1;

        [DllImport("shell32.dll", ExactSpelling=true)]
        private static extern int SHGetKnownFolderPath(ref Guid id, uint flags, IntPtr token, out IntPtr path);
        [DllImport("dwmapi.dll")]
        private static extern int DwmSetWindowAttribute(IntPtr handle, int attribute, ref int value, int length);

        private static string Downloads()
        {
            var id = new Guid("374DE290-123F-4565-9164-39C4925E467B");
            IntPtr value = IntPtr.Zero;
            try
            {
                if (SHGetKnownFolderPath(ref id,0,IntPtr.Zero,out value)==0)
                {
                    string path = Marshal.PtrToStringUni(value);
                    if (!string.IsNullOrEmpty(path) && Path.IsPathRooted(path)) return path;
                }
            }
            finally { if (value!=IntPtr.Zero) Marshal.FreeCoTaskMem(value); }
            return Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.UserProfile),"Downloads");
        }

        private static bool DarkMode()
        {
            try
            {
                return object.Equals(Registry.GetValue(@"HKEY_CURRENT_USER\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize",
                    "AppsUseLightTheme",0),0);
            }
            catch { return true; }
        }

        internal InstallerDownload(ReleaseClient source, string destination, bool dark)
        {
            client = source;
            folder = destination;
            background = Hex(dark?"15161c":"f5f6f9");
            surface = Hex(dark?"1d1f26":"ffffff");
            ink = Hex(dark?"f4f4f7":"232430");
            muted = Hex(dark?"afb5c5":"626879");
            line = Hex(dark?"3a3e4a":"dfe1e9");
            accent = Hex(dark?"ff7288":"b52640");
            good = Hex(dark?"62d9a9":"087b58");
            failure = Hex(dark?"ffadba":"a31b36");
            Text = "YQ视频下载器 · 下载安装包";
            Icon = Icon.ExtractAssociatedIcon(Application.ExecutablePath);
            AutoScaleMode = AutoScaleMode.None;
            FormBorderStyle = FormBorderStyle.FixedSingle;
            MaximizeBox = false;
            StartPosition = FormStartPosition.CenterScreen;
            BackColor = background;
            DoubleBuffered = true;
            using (Stream icon = Assembly.GetExecutingAssembly().GetManifestResourceStream("yq.png"))
            using (Image img = Image.FromStream(icon)) { logo.Image = new Bitmap(img); }
            logo.SizeMode = PictureBoxSizeMode.Zoom;
            Controls.Add(logo);
            foreach (var item in new[] {headline,caption,state,detail,directory,folderTitle,amount})
            {
                item.TextAlign = ContentAlignment.MiddleLeft;
                item.BackColor = Color.Transparent;
                item.ForeColor = muted;
                item.UseMnemonic = false;
                item.AutoEllipsis = true;
                Controls.Add(item);
            }
            headline.ForeColor = state.ForeColor = directory.ForeColor = ink;
            headline.Text = "YQ视频下载器";
            caption.Text = "在线安装助手";
            folderTitle.Text = "安装包保存位置";
            amount.TextAlign = ContentAlignment.MiddleRight;
            amount.ForeColor = accent;
            foreach (Button b in new[] {primary,change,page})
            {
                b.FlatStyle = FlatStyle.Flat;
                b.FlatAppearance.BorderSize = 0;
                b.Cursor = Cursors.Hand;
                b.ForeColor = b==primary?Color.White:accent;
                b.UseVisualStyleBackColor = false;
                b.BackColor = b==primary?Hex("c82f4c"):background;
                b.FlatAppearance.MouseOverBackColor = b==primary?Hex("b7243e"):surface;
                b.FlatAppearance.MouseDownBackColor = b==primary?Hex("a01d36"):line;
                Controls.Add(b);
            }
            page.Text = "查看发布页";
            page.TextAlign = ContentAlignment.MiddleLeft;
            change.Text = "更改";
            primary.Text = "正在检查";
            primary.TabIndex=0; change.TabIndex=1; page.TabIndex=2;
            primary.Click += async delegate
            {
                if (operation!=null) { operation.Cancel(); return; }
                if (package!=null)
                {
                    try { release.StartInstaller(package); Close(); }
                    catch (Exception error) { package=null; ShowError(error); SetControls(); }
                    return;
                }
                await Run(release!=null);
            };
            change.Click += delegate
            {
                if (operation!=null) return;
                if (package!=null)
                {
                    try { using (Process.Start(new ProcessStartInfo(folder) { UseShellExecute=true })) { } }
                    catch { MessageBox.Show(this,"无法打开安装包目录。",Text); }
                    return;
                }
                using (var picker = new FolderBrowserDialog {
                    Description="选择安装包保存位置", ShowNewFolderButton=true, SelectedPath=folder })
                {
                    if (picker.ShowDialog(this)==DialogResult.OK) { folder=picker.SelectedPath; ShowDirectory(); }
                }
            };
            page.Click += delegate
            {
                try { ReleaseInfo.OpenPage(); } catch { MessageBox.Show(this,"请检查默认浏览器。",Text); }
            };
            FormClosing += delegate(object sender, FormClosingEventArgs e)
            {
                if (operation!=null && e.CloseReason==CloseReason.UserClosing)
                {
                    e.Cancel=true;
                    exitPending=true;
                    operation.Cancel();
                }
            };
            Load += delegate
            {
                int darkTitle=dark?1:0;
                DwmSetWindowAttribute(Handle,20,ref darkTitle,sizeof(int));
                Arrange(DeviceDpi);
                CenterToScreen();
            };
            DpiChanged += delegate(object sender,DpiChangedEventArgs e) { Arrange(e.DeviceDpiNew); };
            ShowDirectory();
        }

        private int D(float value) { return (int)Math.Round(dpi*value); }

        private void Place(Control control,int x,int y,int width,int height,int fontSize,bool bold)
        {
            control.SetBounds(D(x),D(y),D(width),D(height));
            if (fontSize>0)
                control.Font=new Font("Microsoft YaHei UI",fontSize*dpi,bold?FontStyle.Bold:FontStyle.Regular,GraphicsUnit.Pixel);
        }

        private void Arrange(int scale)
        {
            dpi = scale/96f;
            SuspendLayout();
            ClientSize = new Size(D(508),D(358));
            Place(logo,26,24,48,48,0,false);
            Place(headline,86,20,390,32,21,true);
            Place(caption,87,52,388,22,13,false);
            Place(state,45,108,326,29,16,true);
            Place(amount,365,108,95,29,14,true);
            Place(detail,45,137,418,40,13,false);
            Place(folderTitle,27,220,365,22,13,false);
            Place(directory,27,243,371,26,14,false);
            Place(change,400,234,83,36,13,false);
            Place(page,22,293,142,40,13,false);
            Place(primary,328,290,154,44,15,true);
            using (var outline = Rounded(0,0,primary.Width,primary.Height,D(9)))
            {
                var old = primary.Region;
                primary.Region = new Region(outline);
                if (old!=null) old.Dispose();
            }
            ResumeLayout();
            Invalidate();
        }

        private static GraphicsPath Rounded(int x,int y,int width,int height,int radius)
        {
            var p = new GraphicsPath();
            int size = radius*2;
            p.AddArc(x,y,size,size,180,90);
            p.AddArc(x+width-size,y,size,size,270,90);
            p.AddArc(x+width-size,y+height-size,size,size,0,90);
            p.AddArc(x,y+height-size,size,size,90,90);
            p.CloseFigure();
            return p;
        }

        protected override void OnPaint(PaintEventArgs e)
        {
            base.OnPaint(e);
            var g=e.Graphics;
            g.SmoothingMode=SmoothingMode.AntiAlias;
            using (var area=Rounded(D(26),D(94),D(456),D(111),D(13)))
            using (var fill=new SolidBrush(surface))
            using (var edge=new Pen(line,dpi))
            using (var track=new Pen(line,D(5)))
            using (var bar=new Pen(package==null?brand:good,D(5)))
            {
                g.FillPath(fill,area);
                g.DrawPath(edge,area);
                track.StartCap=track.EndCap=bar.StartCap=bar.EndCap=LineCap.Round;
                g.DrawLine(track,D(48),D(184),D(460),D(184));
                if (release!=null && bytes>0)
                    g.DrawLine(bar,D(48),D(184),D(48+412f*bytes/release.Size),D(184));
            }
        }

        private void ShowDirectory()
        {
            string path=package??folder;
            directory.Text=path;
            tooltip.SetToolTip(directory,path);
            folderTitle.Text=package==null?"安装包保存位置":"已保存安装包";
            change.Text=package==null?"更改":"打开目录";
        }

        private void SetControls()
        {
            ShowDirectory();
            primary.Text=operation!=null ? (release==null?"取消检查":"取消下载") :
                package!=null?"开始安装":release!=null?"下载安装包":"重新检查";
            change.Enabled=operation==null;
            Invalidate();
        }

        private static string SizeText(long count)
        {
            return (count/1048576.0).ToString("F1")+" MB";
        }

        private void ShowError(Exception error)
        {
            state.ForeColor=failure;
            state.Text="未能完成"+(release==null?"检查":"下载");
            detail.Text=ReleaseClient.Explain(error);
            tooltip.SetToolTip(detail,detail.Text);
            amount.Text="";
            bytes=0;
        }

        private void ProgressChanged(long value)
        {
            bytes=value;
            amount.Text=(100L*bytes/release.Size)+"%";
            detail.Text=SizeText(value)+"  /  "+SizeText(release.Size);
            if (bytes==release.Size) state.Text="正在校验安装包…";
            Invalidate(new Rectangle(D(42),D(178),D(424),D(14)));
        }

        private async Task Run(bool download)
        {
            using (var cancel=new CancellationTokenSource())
            {
                operation=cancel;
                state.ForeColor=ink;
                state.Text=download?"正在下载 v"+release.Version:"正在检查最新版本…";
                amount.Text="";
                bytes=0;
                detail.Text=download?"正在连接 GitHub Releases…":"正在获取正式版信息并验证清单签名。";
                tooltip.SetToolTip(detail,"");
                SetControls();
                try
                {
                    if (!download)
                    {
                        release=await client.Check(cancel.Token);
                        state.Text="可下载正式版 v"+release.Version;
                        amount.Text=SizeText(release.Size);
                        detail.Text="包含下载引擎和视频处理工具，下载完成后可离线安装。";
                    }
                    else
                    {
                        var progress=new Progress<long>(n=>{if (operation==cancel) ProgressChanged(n);});
                        var verified=await client.Download(release,folder,progress,cancel.Token);
                        cancel.Token.ThrowIfCancellationRequested();
                        package=verified;
                        bytes=release.Size;
                        state.ForeColor=good;
                        state.Text="安装包已通过校验";
                        amount.Text="100%";
                        detail.Text="点击「开始安装」打开 v"+release.Version+" 安装向导。";
                    }
                }
                catch (Exception error)
                {
                    if (cancel.IsCancellationRequested)
                    {
                        bytes=0;
                        amount.Text="";
                        state.Text=download?"下载已取消":"检查已取消";
                        detail.Text="可以随时重试。";
                    }
                    else { ShowError(error); }
                }
                finally
                {
                    operation=null;
                    if (!IsDisposed)
                    {
                        SetControls();
                        if (exitPending) Close();
                    }
                }
            }
        }

        protected override void Dispose(bool disposing)
        {
            if (disposing)
            {
                tooltip.Dispose();
                if (logo.Image!=null) { logo.Image.Dispose(); logo.Image=null; }
            }
            base.Dispose(disposing);
        }

#if !DOWNLOADTEST
        [STAThread]
        private static void Main()
        {
            Application.EnableVisualStyles();
            Application.SetCompatibleTextRenderingDefault(false);
            using (var source=new ReleaseClient())
            using (var form=new InstallerDownload(source,Downloads(),DarkMode()))
            {
                form.Shown+=async delegate { await form.Run(false); };
                Application.Run(form);
            }
        }
#endif
    }
}
