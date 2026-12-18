#if UITEST
using System;
using System.Drawing;
using System.IO;
using System.Threading.Tasks;
using System.Text;
using System.Windows.Forms;
using System.Diagnostics;
using Microsoft.Web.WebView2.Core;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        // Exercise the real WebView, script, private pipe and transfer code with a local player.
        internal static void InstallDouyinFixture(CoreWebView2 core)
        {
            if (Environment.GetEnvironmentVariable("YQ_TEST_PHASE") == "douyin-live") return;
            core.AddWebResourceRequestedFilter("*", CoreWebView2WebResourceContext.All, CoreWebView2WebResourceRequestSourceKinds.All);
            core.WebResourceRequested += (sender,args) =>
            {
                if (args.ResourceContext != CoreWebView2WebResourceContext.Document)
                {
                    args.Response=core.Environment.CreateWebResourceResponse(null,403,"Forbidden","");
                    return;
                }
                string size=new FileInfo(Path.Combine(Program.Profile,"vertical.mp4")).Length.ToString();
                string html=@"<!doctype html><meta charset=utf-8><title>本地播放器样例</title>
                    <style>video{display:block;width:260px;height:310px}</style>
                    <video></video><script>
                    const id='7719846097094479154';
                    const variants=[1080,720,540].map(w=>({width:w,height:w*16/9,isH265:0,format:'mp4',
                        dataSize:w===720?"+size+@":0,audioChannels:2, fileId:'vertical-'+w,
                        playAddr:['https://v11-weba.douyinvod.com/sample/path/clip.mp4?test='+(w===720?'ephemeral':'invalid')]}));
                    const awemeInfo={awemeId:id,desc:'山间日落',video:{duration:2000,bitRateList:variants}};
                    document.querySelector('video').__reactFiber$player={memoizedProps:{awemeInfo}};
                    </script>";
                if (Environment.GetEnvironmentVariable("YQ_TEST_PHASE") == "douyin-resume")
                    html=html.Replace("ephemeral","ephemeral-refreshed");
                if (args.Request.Uri.EndsWith("/video/987"))
                    html="<!doctype html><meta charset=utf-8><p>安全验证</p>";
                if (args.Request.Uri.EndsWith("/video/986"))
                    html="<!doctype html><meta charset=utf-8><p>等待播放器</p>";
                args.Response=core.Environment.CreateWebResourceResponse(new MemoryStream(Encoding.UTF8.GetBytes(html)),200,"OK",
                    "Content-Type: text/html; charset=utf-8\r\nCache-Control: no-store");
            };
        }

        private async Task<DouyinWindow> VisibleDouyinWindow()
        {
            var timer=Stopwatch.StartNew();
            while (timer.Elapsed.TotalSeconds<12)
            {
                foreach (Form form in Application.OpenForms)
                {
                    var page=form as DouyinWindow;
                    if (page!=null && page.Visible && page.UseWork.Enabled)
                    {
                        var settings=page.View.CoreWebView2.Settings;
                        if (settings.AreHostObjectsAllowed || settings.IsWebMessageEnabled || settings.IsPasswordAutosaveEnabled)
                            throw new Exception("Web page linked to desktop host or password storage");
                        if (page.UseWork.Right>page.UseWork.Parent.ClientSize.Width ||
                            page.UseWork.Bottom>page.UseWork.Parent.ClientSize.Height)
                            throw new Exception("Interactive toolbar clipped");
                        return page;
                    }
                }
                await Task.Delay(100);
            }
            throw new Exception("Expected dedicated Douyin page");
        }

        private void CheckToolbar(DouyinWindow page, string name)
        {
            var bar=page.UseWork.Parent;
            if (page.UseWork.Text!="选中当前作品" || bar.Bottom>page.View.Top)
                throw new Exception("Unexpected toolbar label or height");
            int count=0;
            foreach (Control control in bar.Controls)
            {
                var button=control as Button;
                if (button==null)
                {
                    if (control.Width<TextRenderer.MeasureText(control.Text,control.Font).Width)
                        throw new Exception("Clipped toolbar hint: "+control.Bounds);
                    continue;
                }
                Size text=TextRenderer.MeasureText(button.Text,button.Font,Size.Empty,
                    TextFormatFlags.SingleLine | TextFormatFlags.NoPadding);
                if (!bar.ClientRectangle.Contains(button.Bounds) || button.Height<text.Height ||
                    button.Width<text.Width+44*button.DeviceDpi/96)
                    throw new Exception("Clipped toolbar button: "+button.Text+" "+button.Bounds);
                count++;
            }
            if (count!=3) throw new Exception("Missing toolbar action");
            using (var bitmap=new Bitmap(bar.Width,bar.Height))
            {
                bar.DrawToBitmap(bitmap,bar.ClientRectangle);
                bitmap.Save(Path.Combine(Program.Profile,name+".png"),System.Drawing.Imaging.ImageFormat.Png);
            }
            Log("OK  "+name+" at "+page.DeviceDpi+" dpi, "+bar.Width+" x "+bar.Height);
        }

        // Explicit opt-in. Anonymous public metadata only, with no account, download or screenshot.
        private async Task TestLiveDouyin()
        {
            await Script(@"$('links').value='https://www.douyin.com/video/7719846097094479154';preview()");
            await ClickUI("#start");
            await ClickUI("#accept");
            await Wait("public player response", "model.catalog?.phase==='results'", 95);
            string feedback=await Script(@"model.catalog.items[0]?.options?.length>0?'formats':
                /登录或验证/.test(model.catalog.warning)?'verify':/暂不可用/.test(model.catalog.warning)?'unavailable':
                /网络/.test(model.catalog.warning)?'network':/受保护|试看/.test(model.catalog.warning)?'restricted':'no-player'");
            Log("Anonymous metadata result " + feedback);
            if (feedback!="\"formats\"") throw new Exception("No playable public test item");
        }

        private async Task TestDouyinPause()
        {
            await Wait("new Douyin task", "editing() && !prefs.douyinAccess");
            await Script("saveOption('concurrency',2)");
            await Search("/long.mp4", 1);
            await ClickUI("#all");
            await DownloadSelection();
            if (File.Exists(Path.Combine(Program.Profile,"restart.txt")))
            {
                await Wait("recognize previously saved clip after restart", "$('repeatDialog').open");
                await ClickUI("#downloadAgain");
            }
            await Wait("regular download already running", "model.state.bytes>0 && batches.size===1", 30);
            await Script("window.regularBatch=batches.current");
            await ClickUI("#newBatch");
            await Script(@"saveOption('quality','1080');
                $('links').value='https://www.douyin.com/video/7719846097094479154?from=share';preview()");
            await ClickUI("#start");
            await ClickUI("#accept");
            await Wait("multiple qualities before pause","model.catalog?.phase==='results' && model.catalog.items[0]?.options?.length===3",35);
            await ClickUI("#all");
            await Script(@"var q=document.querySelector('.quality select');q.value='2';q.dispatchEvent(new Event('change',{bubbles:true}))");
            await DownloadSelection();
            if (File.Exists(Path.Combine(Program.Profile,"douyin.txt")))
            {
                await Wait("recognize saved Douyin work in another location", "$('repeatDialog').open");
                await ClickUI("#downloadAgain");
            }
            await Wait("real partial vertical MP4", @"batches.running===2 && regularBatch.state.status==='downloading' &&
                model.state.batch===2 && model.state.status==='downloading' && model.state.bytes>0",35);
            await ClickUI("#toggle");
            await Wait("paused with checkpoint", "model.state.status==='paused' && batches.running===1 && regularBatch.state.status==='downloading'");
            await Snapshot("12-mixed");
            await SelectBatch(1);
            await ClickUI("#items .itemToggle");
            await Wait("single item pause stays in regular batch", "model.state.status==='paused' && batches.running===0 && batches.size===2 && !model.pending");
            await ClickUI("#cancel");
            await ClickUI("#accept");
            await Wait("regular cancellation keeps the Douyin checkpoint", "batches.size===1 && model.state.batch===2 && model.state.status==='paused' && !model.pending");
            var task=Path.Combine(await SelectedCheckpoint(),"task.json");
            string checkpoint=File.ReadAllText(task);
            if (!checkpoint.Contains("dy_720x1280") || !checkpoint.Contains("7719846097094479154") ||
                checkpoint.Contains("ephemeral") || checkpoint.Contains("from=share") || checkpoint.Contains("douyinvod"))
                throw new Exception("Wrong format or private media in resume record");
            var parts=Directory.GetFiles(Path.GetDirectoryName(task),"dy-*.part",SearchOption.AllDirectories);
            if (parts.Length!=1) throw new Exception("Expected one partial file");
            long n=new FileInfo(parts[0]).Length;
            if (n<=0 || n>=new FileInfo(Path.Combine(Program.Profile,"vertical.mp4")).Length)
                throw new Exception("Expected non-empty incomplete MP4");
            File.WriteAllText(Path.Combine(Program.Profile,"dy-offset.txt"),n.ToString());
            Log("Verified saved selection and clean checkpoint at byte " + n);
        }

        private async Task TestDouyinResume()
        {
            await Wait("Douyin task and opt-in survive restart", "model.state.status==='paused' && prefs.douyinAccess && prefs.quality==='1080'");
            await ClickUI("#toggle");
            await Wait("manual 720p selection restored with renewed URL", "model.state.status==='done' && model.state.completed===1",45);
        }

        private async Task TestDouyin()
        {
            await Wait("Douyin access is opt-in", "editing() && prefs.douyinAccess===false && $('homeDouyin')?.offsetWidth>0", 3);
            await Script("saveOption('theme','dark');saveOption('quality','720')");
            await Snapshot("10-home");
            await Script(@"window.dyURL='https://www.douyin.com/video/7719846097094479154';
                $('links').value='分享 #风景 https://v.douyin.com/AbC123/复制此链接\n'+dyURL+'?from=share\nhttps://www.douyin.com/?modal_id=7719846097094479154';
                $('links').dispatchEvent(new Event('input'))");
            await Wait("share text recognized before network", "preview().hasDouyin && preview().urls.length===2 && $('hint').textContent.includes('抖音')");
            await ClickUI("#start");
            await Wait("consent before reading the player", "$('confirm').open && model.confirm.type==='douyin' && !model.catalog");
            await Snapshot("10-permission");
            await ClickUI("#keep");
            await Wait("declining preserves input", "editing() && !prefs.douyinAccess && !model.catalog && $('links').value.includes('风景')");
            await ClickUI("#start");
            await ClickUI("#accept");
            await Wait("short and long forms merged with immediate quality", @"model.catalog?.phase==='results' &&
                model.catalog.items.length===1 && model.catalog.items[0].options.length===3 &&
                document.querySelector('.quality .selectedFormat').textContent==='720p' && model.catalog.items[0].title==='山间日落'",35);
            await ClickUI("#all");
            await Snapshot("11-douyin");
            await Script("saveOption('quality','1080')");
            await Wait("portrait label changed with preference", "document.querySelector('.quality .selectedFormat').textContent==='1080p'");
            await Script(@"var q=document.querySelector('.quality select');q.value='2';q.dispatchEvent(new Event('change',{bubbles:true}))");
            await Wait("manual portrait override", "document.querySelector('.quality .selectedFormat').textContent==='720p'");
            await ClickUI("#resolve");
            await Wait("re-resolve keeps the selection and resets manual override",
                "model.catalog?.phase==='resolved' && model.catalog.selected.size===1 && document.querySelector('.quality .selectedFormat').textContent==='1080p'",35);
            await Script("saveOption('quality','720')");
            await DownloadSelection();
            await Wait("verified vertical media saved", "model.state.status==='done' && model.state.completed===1",35);
            var files=Directory.GetFiles(Path.Combine(Program.Profile,"抖音测试"),"*.mp4",SearchOption.AllDirectories);
            if (files.Length!=1 || !files[0].Contains("7719846097094479154") ||
                new FileInfo(files[0]).Length!=new FileInfo(Path.Combine(Program.Profile,"vertical.mp4")).Length)
                throw new Exception("Missing or duplicate Douyin file");
            await ClickUI("#again");
            await Wait("back to compose", "editing()");
            await ClickUI("#settings");
            await ClickUI("#douyinTab");
            await Wait("access saved", "$('douyinAccess').checked && !$('douyinOptions').hidden");
            await Snapshot("12-douyin-settings");
            Size oldSize=Size;
            Size=MinimumSize;
            await Task.Delay(250);
            await Wait("small settings still fit", @"[document.body,$('side'),$('side').querySelector('.rail'),$('douyinOptions')].every(x=>x.scrollWidth<=x.clientWidth+1)");
            await Snapshot("12-douyin-small");
            Size=oldSize;
            await ClickUI("#douyinAccess");
            await Wait("access revocation", "!prefs.douyinAccess && !$('douyinAccess').checked");
            await ClickUI("#closeSide");
            await ClickUI("#homeDouyin");
            await Wait("opening Douyin also requires permission","$('confirm').open && model.confirm.type==='douyin'");
            await ClickUI("#keep");
            await Script("saveOption('theme','light')");
            await Snapshot("12-light-home");
            await Script(@"$('links').value=dyURL+'\n'+ "+json.Serialize(testServer+"/one.mp4")+";preview()");
            await ClickUI("#start");
            await ClickUI("#other");
            await Wait("mixed search without site access", "model.catalog?.phase==='results' && model.catalog.items.length===1 && !prefs.douyinAccess");
            await ClickUI("#edit");
            await Wait("return to draft after opting out","editing()");
            await ClickUI("#clear");
            await ClickUI("#homeDouyin");
            await ClickUI("#accept");
            var visible=await VisibleDouyinWindow();
            var normal=visible.Size;
            CheckToolbar(visible,"12-toolbar-light");
            visible.SetTheme(true);
            CheckToolbar(visible,"12-toolbar-dark");
            visible.Size=visible.MinimumSize;
            CheckToolbar(visible,"12-toolbar-small");
            visible.Size=normal;
            visible.SetTheme(false);
            if (DouyinSession.Allowed("https://www.douyin.com.invalid/") || DouyinSession.Allowed("https://user@www.douyin.com/") ||
                DouyinSession.Allowed("https://www.douyin.com:8080/") || DouyinSession.Allowed("file:///test") ||
                !DouyinSession.Allowed("https://www.douyin.com/video/123")) throw new Exception("Interactive navigation origin");
            visible.UseWork.PerformClick();
            await Wait("active feed item adds the exact long id", "editing() && $('links').value===dyURL");
            if (visible.Visible) throw new Exception("Site window not hidden after import");
            await ClickUI("#start");
            await Wait("selected feed item can be searched","model.catalog?.phase==='results' && model.catalog.items[0]?.source==='抖音'");
            await ClickUI("#all");
            visible.Reveal();
            await visible.View.CoreWebView2.ExecuteScriptAsync("awemeInfo.awemeId='7719846097094479155'");
            visible.UseWork.PerformClick();
            await Wait("new feed item asks before replacing results","$('confirm').open && model.confirm.type==='douyinAdd'",5);
            await ClickUI("#keep");
            await Wait("declining preserves selection and feed draft","!model.confirm && model.catalog.selected.size===1 && $('links').value===dyURL");
            visible.Reveal();
            visible.UseWork.PerformClick();
            await Wait("new feed item can be accepted","$('confirm').open && model.confirm.type==='douyinAdd'",5);
            await ClickUI("#accept");
            await Wait("adding a second item keeps first work and returns to edit","editing() && $('links').value===dyURL+'\\nhttps://www.douyin.com/video/7719846097094479155'");
            await ClickUI("#clear");
            await Script("$('links').value='https://www.douyin.com/video/987';preview()");
            await ClickUI("#start");
            await Wait("login assistance is actionable","!$('openDouyinError').hidden && $('emptyText').textContent.includes('验证')");
            await ClickUI("#openDouyinError");
            await VisibleDouyinWindow();
            await Task.Delay(350);
            if (!visible.Matches("987")) throw new Exception("Wrong interactive verification page");
            // Simulate the site displaying the selected work after the user completes verification.
            await visible.View.CoreWebView2.ExecuteScriptAsync(@"document.body.innerHTML='<video style=""width:340px;height:420px""></video>';
                document.querySelector('video').__reactFiber$player={memoizedProps:{awemeInfo:{awemeId:'987',desc:'验证后的作品',
                video:{bitRateList:[{format:'mp4',width:1280,height:720,playAddr:['https://v11-weba.douyinvod.com/sample/landscape.mp4']}]}}}}");
            visible.UseWork.PerformClick();
            await Wait("verified work returns to input without duplication","editing() && $('links').value==='https://www.douyin.com/video/987'");
            await ClickUI("#start");
            await Wait("retry reads the verified horizontal work", @"model.catalog?.phase==='results' && model.catalog.items[0]?.title==='验证后的作品' &&
                document.querySelector('.quality').textContent.includes('720p')",7);
            visible.Close();
            await ClickUI("#edit");
            await Wait("back from verified work","editing()");
            await Script(@"$('links').value=dyURL+'\nhttps://www.douyin.com/video/987\nhttps://www.bilibili.com/bangumi/play/ep990002\n'+"
                +json.Serialize(testServer+"/one.mp4")+";preview()");
            await ClickUI("#start");
            await Wait("mixed catalog keeps three sources when one work needs verification",
                @"model.catalog?.phase==='results' && model.catalog.items.length===5 &&
                model.catalog.items[0].source==='抖音' && model.catalog.selected.size===1 &&
                model.catalog.warning.includes('验证') && !$('searchWarning').hidden",28);
            await ClickUI("#edit");
            await Wait("mixed draft restored","editing() && $('links').value.includes('ep990002')");
            await Script("$('links').value='https://www.douyin.com/video/986';preview()");
            await ClickUI("#start");
            await Wait("reader started","model.catalog?.phase==='searching'");
            await Task.Delay(800);
            await ClickUI("#stopSearch");
            await Wait("cancel closes background reader and keeps draft","editing() && !model.pending && $('links').value.endsWith('/986')",3);
            await Task.Delay(600);
            foreach (Control control in Controls)
                if (control is Microsoft.Web.WebView2.WinForms.WebView2 && control!=web && bili==null)
                    throw new Exception("Background reader not released");
            await ClickUI("#clear");
            await ClickUI("#homeDouyin");
            var toClose=await VisibleDouyinWindow();
            if (toClose.Matches("987")) throw new Exception("Empty home reopened an unrelated verification prompt");
            await Script(@"$('links').value='https://www.douyin.com/';preview()");
            toClose.UseWork.PerformClick();
            await Wait("replacement asks before removing unsupported input","$('confirm').open && model.confirm.type==='douyinAdd'");
            await ClickUI("#keep");
            await Wait("input kept after cancellation","!model.confirm && $('links').value==='https://www.douyin.com/'");
            toClose.Reveal();
            toClose.UseWork.PerformClick();
            await Wait("replacement offered again","$('confirm').open");
            await ClickUI("#accept");
            await Wait("replacement uses visible work","editing() && $('links').value===dyURL");
            toClose.Reveal();
            await ClickUI("#settings");
            await ClickUI("#douyinTab");
            await ClickUI("#douyinAccess");
            await Wait("revocation persists in preferences","!JSON.parse(localStorage.getItem('preferences')).douyinAccess");
            await Task.Delay(250);
            if (!toClose.IsDisposed) throw new Exception("Revoking access left page open");
            await Snapshot("12-douyin-disabled");
        }
    }
}
#endif
