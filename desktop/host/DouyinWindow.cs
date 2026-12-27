using System;
using System.Collections.Generic;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.Drawing.Imaging;
using System.IO;
using System.Text.RegularExpressions;
using System.Threading.Tasks;
using System.Web.Script.Serialization;
using System.Windows.Forms;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

namespace YQDesktop
{
    // The trusted application draws the tabs and toolbar. Only the rectangle
    // beneath them is occupied by this separately profiled child WebView.
    internal sealed class DouyinPage : IDisposable
    {
        internal readonly WebView2 View = new WebView2 { Visible=false };
        private readonly Form owner;
        private readonly Action<object,bool> emit;
        private readonly JavaScriptSerializer json = new JavaScriptSerializer { MaxJsonLength=4096, RecursionLimit=4 };
        private static readonly Regex WorkPath = new Regex(@"\A/(?:share/)?(?:video|note)/([1-9][0-9]{0,19})/?\z");
        private static readonly Regex DetailPath = new Regex(@"\A/(?:(?:share/)?(?:video|note|live)|(?:follow|root)/live)(?:/|\z)");
        private string selection = "", selectionSource = "";
        private bool ready, covered, shown, switching;
        private int top, revision;
        internal bool Active {get; private set;}
        internal bool Loading {get; private set;}
        internal bool Failed {get; private set;}
        internal bool Busy {get; private set;}
        internal bool IsDisposed {get {return View.IsDisposed;}}
        internal byte[] Preview {get; private set;}

        internal DouyinPage(Form owner, bool dark, int inset, Action<object,bool> emit)
        {
            this.owner=owner;
            this.emit=emit;
            Active=Loading=true;
            SetTheme(dark);
            owner.Controls.Add(View);
            View.BringToFront();
            owner.ClientSizeChanged+=OwnerChanged;
            owner.VisibleChanged+=OwnerChanged;
            Layout(inset);
        }

        internal void SetTheme(bool dark)
        {
            View.DefaultBackgroundColor=dark?Color.FromArgb(29,31,38):Color.White;
        }

        internal void Layout(int inset)
        {
            top=Math.Max(1,Math.Min(720,inset));
            Reposition();
        }

        private void Reposition()
        {
            var size=owner.ClientSize;
            if (owner.WindowState!=FormWindowState.Minimized && size.Height>top)
                View.SetBounds(0,top,size.Width,size.Height-top);
        }

        private void OwnerChanged(object sender,EventArgs args)
        {
            if (IsDisposed) return;
            Reposition();
            SyncVisibility(false);
        }

        internal void Start(string id,string kind)
        {
            var core=View.CoreWebView2;
            ready=true;
            core.HistoryChanged+=delegate {
                if (IsDisposed) return;
                if (selectionSource!=core.Source) selection=selectionSource="";
                Report();
            };
            core.NavigationStarting+=(sender,args)=>{
                if (IsDisposed || args.Cancel) return;
                selection=selectionSource="";
                Loading=true;
                Failed=false;
                Report();
            };
            core.NavigationCompleted+=(sender,args)=>{
                if (IsDisposed || args.WebErrorStatus==CoreWebView2WebErrorStatus.OperationCanceled) return;
                Loading=false;
                Failed=!args.IsSuccess;
                if (!shown) Playback("pause");
                Report();
            };
            SyncVisibility(false,true);
            GoToWork(id,kind);
        }

        internal void Report()
        {
            if (IsDisposed) return;
            emit(new {status="douyinPageState",loading=Loading,failed=Failed,busy=Busy,
                back=ready && View.CoreWebView2.CanGoBack},false);
        }

        internal void SetBusy(bool value) { Busy=value;Report(); }
        internal void Status(string message)
        {
            if (!IsDisposed) emit(new {status="douyinPageNotice",message},false);
        }

        internal void Back()
        {
            if (ready && View.CoreWebView2.CanGoBack) View.CoreWebView2.GoBack();
        }

        internal void Reload() {if (ready) View.CoreWebView2.Reload();}

        internal bool Matches(string id,string kind="video")
        {
            if (!ready || View.CoreWebView2 == null) return false;
            if (kind=="live") return DouyinSession.SameRoom(View.CoreWebView2.Source,id);
            // A verified work can open in a modal without a document navigation.
            // Prefer its current address over a previous manual feed selection.
            string source=View.CoreWebView2.Source;
            if (String.IsNullOrEmpty(id) || !DouyinSession.Allowed(source)) return false;
            var url=new Uri(source);
            if (url.Host!="www.douyin.com") return false;
            bool modal=false;
            foreach (string field in url.Query.TrimStart('?').Split('&'))
            {
                string[] pair=field.Split(new[]{'='},2);
                if (Uri.UnescapeDataString(pair[0])!="modal_id") continue;
                if (pair.Length!=2 || Uri.UnescapeDataString(pair[1])!=id) return false;
                modal=true;
            }
            var work=WorkPath.Match(url.AbsolutePath);
            if (work.Success) return work.Groups[1].Value==id;
            if (DetailPath.IsMatch(url.AbsolutePath)) return false;
            return modal || (selection==id && selectionSource==source);
        }

        internal void GoToWork(string id,string kind="video")
        {
            if (!ready) return;
            Loading=true;
            Report();
            View.CoreWebView2.Navigate(DouyinSession.Address(id,kind));
        }

        internal void SelectWork(string id)
        {
            selection=id;
            selectionSource=View.CoreWebView2.Source;
        }

        private async void Playback(string command)
        {
            try
            {
                if (ready && !IsDisposed && DouyinSession.Allowed(View.CoreWebView2.Source))
                    await View.CoreWebView2.ExecuteScriptAsync("window.__yqPlayback?.('"+command+"')");
            }
            catch (Exception) { /* The site can navigate or the tab can close during a switch. */ }
        }

        private void SyncVisibility(bool resume,bool first=false)
        {
            if (!ready || IsDisposed) return;
            bool visible=Active && !covered && owner.Visible && owner.WindowState!=FormWindowState.Minimized;
            if (shown==visible && !first) return;
            shown=visible;
            var core=View.CoreWebView2;
            core.IsMuted=true;
            if (!visible)
            {
                Playback("pause");
                View.Hide();
                return;
            }
            Reposition();
            View.Show();
            View.BringToFront();
            if (!first && !Loading) Playback(resume?"resume":"hold");
            core.IsMuted=false;
            if (owner.ContainsFocus) View.Focus();
        }

        internal void Cover(bool value)
        {
            covered=value;
            SyncVisibility(false);
        }

        internal void Reveal(bool resume=false)
        {
            ++revision;
            switching=false;
            Active=true;
            covered=false;
            SyncVisibility(resume);
            Report();
        }

        // The image stays in RAM and is served only to the trusted app. Never
        // include a reader, a sign-in page or an arbitrary page URL in the card.
        private async Task<byte[]> Capture()
        {
            using (var raw=new MemoryStream())
            {
                await View.CoreWebView2.CapturePreviewAsync(CoreWebView2CapturePreviewImageFormat.Jpeg,raw);
                if (IsDisposed || raw.Length==0) return null;
                raw.Position=0;
                using (var image=Image.FromStream(raw))
                {
                    int w=Math.Min(640,image.Width),h=Math.Max(1,w*image.Height/image.Width);
                    using (var scaled=new Bitmap(w,h))
                    using (var output=new MemoryStream())
                    {
                        using (var g=Graphics.FromImage(scaled))
                        {
                            g.InterpolationMode=InterpolationMode.HighQualityBilinear;
                            g.DrawImage(image,0,0,w,h);
                        }
                        scaled.Save(output,ImageFormat.Jpeg);
                        return output.ToArray();
                    }
                }
            }
        }

        private static int Seconds(Dictionary<string,object> info,string key)
        {
            object n;
            return info!=null && info.TryGetValue(key,out n) && n is int ? Math.Max(0,(int)n):0;
        }

        internal async Task<bool> Park()
        {
            if (!Active || switching || IsDisposed) return false;
            switching=true;
            int turn=++revision;
            string title="";
            int at=0,duration=0;
            bool live=false,video=false;
            byte[] preview=null;
            try
            {
                if (ready)
                {
                    var core=View.CoreWebView2;
                    core.IsMuted=true;
                    string url=core.Source;
                    if (!Loading && !Failed && DouyinSession.Allowed(url))
                    {
                        var inspect=core.ExecuteScriptAsync("window.__yqPlayback?.('park')");
                        if (await Task.WhenAny(inspect,Task.Delay(450))==inspect && !IsDisposed && turn==revision && core.Source==url)
                        {
                            var info=json.Deserialize<Dictionary<string,object>>(await inspect);
                            if (info!=null)
                            {
                                object value;
                                live=info.TryGetValue("live",out value) && object.Equals(value,true);
                                video=info.TryGetValue("video",out value) && object.Equals(value,true);
                                title=BiliSpace.Field(info,"title")??"";
                                if (title.Length>100) title=title.Substring(0,100);
                                at=Seconds(info,"at");duration=Seconds(info,"duration");
                                if (video && shown && info.TryGetValue("preview",out value) && object.Equals(value,true))
                                {
                                    var capture=Capture();
                                    if (await Task.WhenAny(capture,Task.Delay(360))==capture && !IsDisposed && core.Source==url)
                                        preview=await capture;
                                }
                            }
                        }
                    }
                }
            }
            catch (Exception) { /* A failed preview must never trap the user in the tab. */ }
            if (IsDisposed || turn!=revision) return false;
            bool wasShown=shown;
            Active=switching=false;
            try { SyncVisibility(false); }
            catch (Exception)
            {
                // SyncVisibility can fail after changing its cached visibility.
                // Let a retry actually mute and hide the view again.
                Active=true;
                shown=wasShown;
                return false;
            }
            Preview=preview;
            emit(new {status="douyinParked",title,at,duration,live,video,preview=preview!=null},false);
            return true;
        }

        public void Dispose()
        {
            ++revision;
            owner.ClientSizeChanged-=OwnerChanged;
            owner.VisibleChanged-=OwnerChanged;
            Preview=null;
            View.Dispose();
        }
    }
}
