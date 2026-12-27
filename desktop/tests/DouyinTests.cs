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
    internal sealed partial class DouyinSession
    {
        internal DouyinPage TestPage {get {return window;}}
        internal readonly System.Collections.Generic.List<Microsoft.Web.WebView2.WinForms.WebView2> TestReaders =
            new System.Collections.Generic.List<Microsoft.Web.WebView2.WinForms.WebView2>();
    }

    internal sealed partial class DesktopWindow
    {
        // Exercise the real WebView, script, private pipe and transfer code with a local player.
        internal static void InstallDouyinFixture(CoreWebView2 core)
        {
            if (Environment.GetEnvironmentVariable("YQ_TEST_PHASE") == "douyin-live") return;
            bool mixed=Environment.GetEnvironmentVariable("YQ_TEST_PHASE")=="douyin-works";
            const string localClip="https://v11-weba.douyinvod.com/sample/path/clip.mp4?test=ephemeral";
            core.AddWebResourceRequestedFilter("*", CoreWebView2WebResourceContext.All, CoreWebView2WebResourceRequestSourceKinds.All);
            core.WebResourceRequested += (sender,args) =>
            {
                if (args.ResourceContext != CoreWebView2WebResourceContext.Document)
                {
                    if (mixed && args.Request.Uri==localClip)
                    {
                        byte[] sample=File.ReadAllBytes(Path.Combine(Program.Profile,"vertical.mp4"));
                        args.Response=core.Environment.CreateWebResourceResponse(new MemoryStream(sample),200,"OK",
                            "Content-Type: video/mp4\r\nContent-Length: "+sample.Length+"\r\nCache-Control: no-store");
                        return;
                    }
                    args.Response=core.Environment.CreateWebResourceResponse(null,403,"Forbidden","");
                    return;
                }
                var clip=new FileInfo(Path.Combine(Program.Profile,"vertical.mp4"));
                string size=clip.Exists?clip.Length.ToString():"0";
                string html=@"<!doctype html><meta charset=utf-8><title>本地播放器样例</title>
                    <style>video{display:block;width:260px;height:310px}</style>
                    <video></video><script>
                    const id='7719846097094479154';
                    const variants=[1080,720,540].map(w=>({width:w,height:w*16/9,isH265:0,format:'mp4',
                        dataSize:w===720?"+size+@":0,audioChannels:2, fileId:'vertical-'+w,
                        playAddr:['https://v11-weba.douyinvod.com/sample/path/clip.mp4?test='+(w===720?'ephemeral':'invalid')]}));
                    const awemeInfo={awemeId:id,desc:'山间日落',author:{nickname:'山间漫步'},download:{allowDownload:false},video:{cover:{urlList:['https://p3.douyinpic.com/2.png']},duration:2000,bitRateList:variants}};
                    document.querySelector('video').__reactFiber$player={memoizedProps:{awemeInfo}};
                    </script>";
                // The site may not mount its player until the reader can render
                // a frame. Login widgets for comments can appear before it.
                if (Environment.GetEnvironmentVariable("YQ_TEST_PHASE")=="douyin" &&
                    args.Request.Uri.EndsWith("/video/7719846097094479154"))
                    html=html.Replace("<video></video>","<p>请先登录后发表评论 · 验证码登录</p>")
                        .Replace("document.querySelector('video').__reactFiber$player={memoizedProps:{awemeInfo}};",
                            @"function mount(){
                                if(document.hidden || document.querySelector('video'))return;
                                requestAnimationFrame(()=>{
                                    const video=document.createElement('video');
                                    video.__reactFiber$player={memoizedProps:{awemeInfo}};
                                    document.body.append(video);
                                });
                            }
                            document.addEventListener('visibilitychange',mount);mount();");
                // The public controls menu can be hidden independently of playback.
                // In this fixture the feed has renditions and the detail has only the selected media.
                if (mixed)
                {
                    html=html.Replace("<video>","<video controlslist='nodownload'>");
                    if (args.Request.Uri.EndsWith("/video/7719846097094479154"))
                        html=html.Replace("bitRateList:variants","bitRateList:[],width:720,height:1280,audioChannels:2,codecType:'avc1'")
                            .Replace("<video controlslist='nodownload'></video>",
                                     "<div data-e2e='video-detail'><video preload='metadata' muted controlslist='nodownload' src='"+localClip+"'></video></div>");
                }
                if (Environment.GetEnvironmentVariable("YQ_TEST_PHASE") == "douyin-resume")
                    html=html.Replace("ephemeral","ephemeral-refreshed");
                if (args.Request.Uri.Contains("/note/"))
                {
                    html=@"<!doctype html><meta charset=utf-8><title>海边日记</title>
                        <div data-e2e='image-player' data-allow-download='false' style='width:300px;height:320px;background:#516376'>海边日记 · 1/4</div>
                        <div role='dialog' style='width:260px;height:50px'>作者设置了权限，不允许下载</div>
                        <script>const id=location.pathname.split('/').pop(),root='https://p3.douyinpic.com/';
                        const awemeInfo={awemeId:id,author:{nickname:'南岸摄影'},
                            status:{isPrivate:id==='985'},download:{allowDownload:false},videoControl:{allow_download:0},
                            images:[1,2,3,4].map(n=>({uri:'slide-'+n,canDownload:false,
                                displayImage:{allowDownload:false,urlList:[root+'pic'+n]}}))};
                        const slide={awemeId:id,images:[awemeInfo.images[1]],allowDownload:false,
                            desc:'海边日记 🌊\n\n傍晚的风',video:{cover:{urlList:[root+'cover.png']}}};
                        document.querySelector('div').__reactFiber$gallery={memoizedProps:{awemeInfo:slide},
                            return:{memoizedProps:{awemeInfo}}};</script>";
                    if (Environment.GetEnvironmentVariable("YQ_TEST_PHASE")=="douyin-gallery")
                        html=html.Replace("[1,2,3,4].map","Array.from({length:1028},(_,i)=>i+1).map")
                            .Replace("root+'pic'+n","root+'large'+n+'?q='+'a'.repeat(660)+'&extra=ok'")
                            .Replace("1/4","1/1028").Replace("海边日记","沿海摄影合集");
                }
                if (args.Request.Uri.Contains("/user/"))
                    html=@"<!doctype html><meta charset=utf-8><title>山间漫步</title>
                        <main><h1>山间漫步</h1>
                        <div role='tab' aria-selected='true'>公开作品</div>
                        <div data-e2e='user-post-list' aria-label='山间漫步 · 公开作品' aria-setsize='19'></div>
                        <div data-e2e='mix-list' aria-label='沿海日记' aria-setsize='5'>
                            <a href='/note/7719846097094479155' data-allow-download='false' aria-posinset='1'>海边日记</a>
                            <div aria-disabled='true' aria-posinset='2'>作品已删除</div>
                            <a href='/video/7719846097094479154' aria-posinset='3'>山间日落</a>
                        </div></main>
                        <script>for(let i=1;i<=15;i++){const a=document.createElement('a');a.href='/video/'+(800+i);
                            a.textContent='山谷漫游 · 第 '+i+' 集';document.querySelector('[data-e2e=user-post-list]').append(a)}</script>";
                if (mixed && libraryFixtureScript!=null && args.Request.Uri.Contains("/user/"))
                    html="<!doctype html><meta charset=utf-8><title>山野手记</title><body><script>"+libraryFixtureScript+"</script>";
                if (args.Request.Uri.EndsWith("/video/987"))
                    html="<!doctype html><meta charset=utf-8><p>安全验证</p>";
                if (args.Request.Uri.EndsWith("/video/986"))
                    html="<!doctype html><meta charset=utf-8><p>等待播放器</p>";
                if (args.Request.Uri.EndsWith("/video/984"))
                    html=html.Replace("</script>","setTimeout(()=>{awemeInfo.awemeId='984'},1300);</script>");
                if (args.Request.Uri.StartsWith("https://live.douyin.com/"))
                {
                    string movie=Convert.ToBase64String(File.ReadAllBytes(Path.Combine(Program.Profile,"live-fixture.mp4")));
                    html=@"<!doctype html><meta charset=utf-8><title>晨光里的山谷 - 抖音直播</title>
                       <span data-e2e='live-author-name'>山间漫步</span>
                       <video autoplay playsinline loop muted style='width:90vw;height:66vh'></video>
                       <script>const player=document.querySelector('video');
                       player.src=URL.createObjectURL(new Blob([Uint8Array.from(atob('"+movie+@"'),c=>c.charCodeAt(0))],{type:'video/mp4'}));
                       player.play();</script>";
                    if (args.Request.Uri.EndsWith("/222")) html=html.Replace("autoplay","data-protected='true' autoplay");
                    else if (!args.Request.Uri.EndsWith("/333")) html=html.Replace("autoplay","controlslist='nodownload' autoplay");
                }
                if (Environment.GetEnvironmentVariable("YQ_TEST_PHASE")=="douyin-embedded")
                {
                    string movie=Convert.ToBase64String(File.ReadAllBytes(Path.Combine(Program.Profile,"live-fixture.mp4")));
                    html=html.Replace("本地播放器样例","山间日落 - 抖音").Replace("<video></video>",@"
                      <style>body{margin:0;background:#12141b;color:white;font:16px sans-serif;height:170vh}
                        input{color:white;background:#2c303a;border:0;padding:8px 20px;border-radius:8px}
                        .fixture{padding:14px 4vw}video{width:100%;height:65vh;background:#101116}</style>
                      <div class='fixture'>本地播放测试　<input value='山间漫步'></div>
                      <video controls playsinline muted loop></video><div class='fixture'>@山间漫步　山间日落</div>
                      <script>const player=document.querySelector('video');
                        player.src=URL.createObjectURL(new Blob([Uint8Array.from(atob('"+movie+@"'),c=>c.charCodeAt(0))],{type:'video/mp4'}));
                      </script>");
                }
                args.Response=core.Environment.CreateWebResourceResponse(new MemoryStream(Encoding.UTF8.GetBytes(html)),200,"OK",
                    "Content-Type: text/html; charset=utf-8\r\nCache-Control: no-store");
            };
        }

        private async Task TestEmbeddedDouyin()
        {
            await Wait("home ready", "editing() && !model.pending");
            await Script("saveOptions({theme:'dark'}); setDouyinAccess(false); $('links').value='';preview()");
            await ClickUI("#homeBasket");
            await Wait("empty basket does not read a site","$('dyLibrary').open && !$('confirm').open && !prefs.douyinAccess && !dyTabs.exists",3);
            await ClickUI("#dyReturn");
            await Wait("opening from empty basket requires permission","$('confirm').open && !prefs.douyinAccess",3);
            await ClickUI("#keep");
            await Script("setDouyinAccess(true)");
            await ClickUI("#homeDouyin");
            await Wait("Douyin opens inside the main window", "$('dyPageTab')?.getAttribute('aria-current')==='page' && $('dyWebAdd')?.disabled===false",8);
            var page=await VisibleDouyinWindow();
            var view=page.View;
            if (view.FindForm()!=this || Application.OpenForms.Count!=1) throw new Exception("Unexpected Douyin popup");
            var core=view.CoreWebView2;
            await core.ExecuteScriptAsync("window.sentinel='original';document.querySelector('input').value='changed';scrollTo(0,40);player.currentTime=2;player.play()");
            const string running="!player.paused && !player.seeking && player.readyState>=3 && player.currentTime>2.25";
            for(int n=0;n<50 && await core.ExecuteScriptAsync(running)!="true";n++) await Task.Delay(100);
            if (await core.ExecuteScriptAsync(running)!="true") throw new Exception("Fixture did not start");
            await CheckToolbar(page,"17-embedded");
            await ClickUI("#dyWebAdd");
            await Wait("keep browsing after add","$('dyWebBasket').textContent.includes('1')");
            await ClickUI("#dyHomeTab");
            await Wait("resume card includes the frame and position","!$('dyResume').hidden && $('dyResumeTime').textContent.includes('00:0') && $('dyResumeImage').naturalWidth>0");
            if (view.Visible || view.IsDisposed || !core.IsMuted || await core.ExecuteScriptAsync("player.paused")!="true")
                throw new Exception("Playback continued when parked");
            await core.ExecuteScriptAsync("window.parkedAt=player.currentTime;player.play().catch(()=>{})");
            await Task.Delay(520);
            if (await core.ExecuteScriptAsync("player.paused&&Math.abs(player.currentTime-parkedAt)<0.15")!="true") throw new Exception("Hidden autoplay");
            await Script("$('links').value='BV1xx411c7mD';preview()");
            await Snapshot("17-home");
            if (Environment.GetEnvironmentVariable("YQ_DY_LONG_PAUSE")=="1")
            {
                var timer=Stopwatch.StartNew();
                await Task.Delay(190000);
                if (view.IsDisposed || view.Visible || !core.IsMuted || await core.ExecuteScriptAsync(
                    "sentinel==='original' && player.paused && Math.abs(player.currentTime-parkedAt)<0.15")!="true")
                    throw new Exception("The three-minute timeout still released the tab or playback changed");
                Log("OK  hidden for "+timer.ElapsedMilliseconds+" ms without closing, navigating or playing");
            }
            await Script(@"for(const [id,batch,links] of [['demo01',1,6],['demo02',2,38]]) {
                batches.update({status:'downloading',reply:'restore',id,batch,links,completed:0,folder:'D:\视频',
                    items:[{link:1,status:'downloading',title:'山间漫步',size:64000000,bytes:16000000}]});
              } showBatchIndex()");
            const string reminder=@"(()=>{
                const card=$('dyResume').getBoundingClientRect(), line=$('batchNotice').getBoundingClientRect();
                return !$('batchNotice').hidden && $('batchNotice').innerText==='共 2 批 · 下载中 2 · 剩余 44 项' &&
                  $('batchCount').innerText==='44' && line.top>=card.bottom && line.bottom<=$('statusBar').getBoundingClientRect().top &&
                  Math.abs((line.left+line.right)/2-innerWidth/2)<10;
            })()";
            await Wait("resume and download summary visible together",reminder,4);
            await Snapshot("17-home-running");
            var normal=Size;
            Size=MinimumSize;
            await Task.Delay(350);
            await Wait("minimum size keeps the batch summary below the card",reminder,4);
            await Snapshot("17-home-running-min");
            Size=normal;
            await ClickUI("#batchNotice");
            await Wait("summary opens download manager","model.view==='transfers' && !$('transfers').hidden");
            await ClickUI("#backHome");
            await Wait("manager preserved the card","editing() && !$('dyResume').hidden");
            await Script("receive({status:'removed',id:'demo01'});receive({status:'removed',id:'demo02'})");
            await Script("$('dyPageTab').click();$('dyHomeTab').click()");
            await Wait("cancelled tab animation stays parked","!dyTabs.active && !$('dyResume').hidden");
            await ClickUI("#dyPageTab");
            await VisibleDouyinWindow();
            await Task.Delay(540);
            if (!view.Visible || await core.ExecuteScriptAsync("sentinel==='original' && document.querySelector('input').value==='changed' && scrollY===40 && player.paused && Math.abs(player.currentTime-parkedAt)<0.15")!="true")
                throw new Exception("Tab did not restore the paused page in place");
            await ClickUI("#dyHomeTab");
            await Wait("draft and basket retained","!$('dyResume').hidden && $('dyPageTab').getAttribute('aria-current')!=='page' && $('links').value==='BV1xx411c7mD' && !$('dyBasketShortcut').hidden");
            await ClickUI("#dyResume");
            await VisibleDouyinWindow();
            await Task.Delay(650);
            if (await core.ExecuteScriptAsync("!player.paused && player.currentTime>parkedAt+0.1")!="true") throw new Exception("Card did not resume");
            await ClickUI("#dyWebBasket");
            await Wait("basket over the embedded view","$('dyLibrary').open && $('dyRows').children.length===1");
            await Task.Delay(180);
            if (view.Visible || !core.IsMuted) throw new Exception("Native view obscured the app dialog");
            await Snapshot("17-basket");
            await ClickUI("#dyClose");
            await VisibleDouyinWindow();
            await ClickUI("#dyCloseTab");
            await Wait("closing requires confirmation","$('confirm').open");
            await ClickUI("#keep");
            await VisibleDouyinWindow();
            if (view.IsDisposed) throw new Exception("Close cancellation lost WebView");
            await ClickUI("#dyCloseTab");
            await Wait("confirm manual release","$('confirm').open");
            await ClickUI("#accept");
            await Wait("closed page clears snapshot only","$('dyResume').hidden && !$('dyResumeImage').hasAttribute('src') && !$('dyBasketShortcut').hidden && $('links').value==='BV1xx411c7mD'");
            if (!view.IsDisposed) throw new Exception("Manual close leaked the view");
            await ClickUI("#dyPageTab");
            var reopened=await VisibleDouyinWindow();
            if (reopened==page || await reopened.View.CoreWebView2.ExecuteScriptAsync("typeof sentinel==='undefined'")!="true")
                throw new Exception("Closed tab reused a disposed page");
            await Wait("reopened page has session basket","$('dyWebCount').textContent==='1'");
            await ClickUI("#dyCloseTab");
            await Wait("rapid reopen confirmation","$('confirm').open");
            await Script("$('accept').click();$('dyPageTab').click()");
            await Task.Delay(650);
            await Wait("late close acknowledgement cannot cover a reopened page",
                "dyTabs.active && !$('dyBrowser').hidden && !$('dyWebAdd').disabled",5);
            reopened=await VisibleDouyinWindow();
            await Script("saveOption('theme','light');dyTabs.basket(1000,'',false)");
            Size=MinimumSize;
            await CheckToolbar(reopened,"17-toolbar-min");
            await Script("saveOption('theme','dark');dyTabs.basket(1,'',false)");
            Size=normal;
            await ClickUI("#dyHomeTab");
            await Wait("reopened page can be parked","!dyTabs.active && !$('dyResume').hidden");
            await Script("setDouyinAccess(false)");
            await Wait("permission revocation clears all local controls","!dyTabs.exists && $('dyCloseTab').hidden && $('dyResume').hidden && $('dyBasketShortcut').hidden");
            await Task.Delay(200);
            if (!reopened.IsDisposed) throw new Exception("Hidden browser was not disposed on opt-out");
            Log("OK  embedded browser lifecycle");
        }

        private async Task<DouyinPage> VisibleDouyinWindow()
        {
            var timer=Stopwatch.StartNew();
            while (timer.Elapsed.TotalSeconds<12)
            {
                var page=douyin==null?null:douyin.TestPage;
                if (page!=null && page.View.Visible && !page.Loading &&
                    await Script("!$('dyBrowser').hidden && !$('dyWebAdd').disabled")=="true")
                {
                    var settings=page.View.CoreWebView2.Settings;
                    if (settings.AreHostObjectsAllowed || settings.IsWebMessageEnabled || settings.IsPasswordAutosaveEnabled)
                        throw new Exception("Web page linked to desktop host or password storage");
                    if (page.View.FindForm()!=this) throw new Exception("WebView is not embedded");
                    return page;
                }
                await Task.Delay(80);
            }
            throw new Exception("Expected embedded Douyin page");
        }

        private async Task CheckToolbar(DouyinPage page,string name)
        {
            await Task.Delay(400);
            await Wait("single row and unclipped controls: "+name,@"(()=>{
                const bar=$('dyWebTools'),buttons=Array.from(bar.querySelectorAll('button'));
                const row=bar.getBoundingClientRect();
                return buttons.length===7 && bar.scrollWidth<=bar.clientWidth && buttons.every((b,i)=>{
                    const r=b.getBoundingClientRect();
                    return r.width>0 && r.left>=row.left && r.right<=row.right+1 &&
                        b.scrollWidth<=b.clientWidth+1 && Math.abs(r.top-buttons[0].getBoundingClientRect().top)<1 &&
                        (!i || r.left>=buttons[i-1].getBoundingClientRect().right);
                }) && $('dyWebHome').innerText.includes('回到首页') && $('dyWebAdd').innerText.includes('加入暂存篮');
            })()",3);
            // DOM resize and native child layout are delivered separately
            // when restoring a tray window. Check two settled samples.
            var timer=Stopwatch.StartNew();
            Rectangle bounds;
            int stable=0;
            do
            {
                int top=int.Parse(await Script("Math.ceil($('dyFrame').getBoundingClientRect().top*devicePixelRatio)"));
                bounds=page.View.Bounds;
                bool fits=Math.Abs(bounds.Top-top)<=1 && bounds.Left==0 &&
                    bounds.Width==ClientSize.Width && bounds.Bottom==ClientSize.Height;
                stable=fits?stable+1:0;
                if (stable==2) break;
                if (timer.Elapsed.TotalSeconds>=3)
                    throw new Exception("WebView bounds do not match toolbar "+bounds+" expected top "+top+
                        " client "+ClientSize+" main "+web.Bounds+" DPI "+DeviceDpi+" state "+WindowState);
                await Task.Delay(100);
            } while (true);
            using (var ui=new MemoryStream())
            using (var content=new MemoryStream())
            {
                await CaptureTestFrame(web,ui,name);
                await CaptureTestFrame(page.View,content,name+" content");
                using (var bitmap=new Bitmap(ui))
                using (var frame=new Bitmap(content))
                {
                    using (var g=Graphics.FromImage(bitmap)) g.DrawImage(frame,bounds);
                    bitmap.Save(Path.Combine(Program.Profile,name+".png"),System.Drawing.Imaging.ImageFormat.Png);
                }
            }
        }

        // Anonymous metadata by default. Media tests require an explicit room
        // or a work ID and save request, and only write inside the test profile.
        // Opt-in, fresh guest profile. Do not capture addresses, work titles,
        // screenshots or page data in the test report.
        private async Task TestGuestDouyin(string author)
        {
            if (!System.Text.RegularExpressions.Regex.IsMatch(author,@"\A[\w-]{10,128}\z")) throw new Exception("Invalid public author");
            await Wait("guest profile ready","editing() && !model.pending");
            await Script("setDouyinAccess(true)");
            await ClickUI("#homeDouyin");
            // Let the public home page finish initializing the guest session
            // before navigating away, including when the home feed is slow.
            await Wait("embedded guest tab ready","dyTabs.active && !$('dyWebAdd').disabled",125);
            var core=douyin.TestPage.View.CoreWebView2;
            core.IsMuted=true;
            string requested="https://www.douyin.com/user/"+author;
            core.Navigate(requested);
            const string grid=@"(()=>{
                const root=document.querySelector('[data-e2e=user-post-list]');
                if (!root || !root.getClientRects().length) return 0;
                return new Set([...root.querySelectorAll('a[href]')].filter(a=>a.getClientRects().length)
                    .map(a=>/^\/(?:note|video)\/(\d+)/.exec(a.pathname)?.[1]).filter(Boolean)).size;
            })()";
            int mounted=0;
            for (int attempt=0;attempt<120 && mounted==0;attempt++)
            {
                await Task.Delay(500);
                if (douyin.TestPage.Loading) continue;
                int.TryParse(await core.ExecuteScriptAsync(grid),out mounted);
            }
            bool atAuthor=DouyinSession.Allowed(core.Source) &&
                new Uri(core.Source).AbsolutePath.TrimEnd('/')==new Uri(requested).AbsolutePath;
            if (!atAuthor || mounted<1)
            {
                Log("Guest target reached="+atAuthor+" loading="+douyin.TestPage.Loading+" failed="+douyin.TestPage.Failed);
                if (atAuthor)
                    Log("Guest page flags "+await core.ExecuteScriptAsync(@"({
                        verify:!!document.querySelector('#captcha_container,[data-e2e=verify-dialog]') || /请完成验证|安全验证/.test(document.body?.innerText),
                        login:!!document.querySelector('[data-e2e=login-modal]'),
                        list:!!document.querySelector('[data-e2e=user-post-list]'),
                        works:document.querySelectorAll('a[href*=""/video/""],a[href*=""/note/""]').length
                    })"));
                throw new Exception("No public posts visible at the requested guest profile");
            }
            await Wait("author page is ready for a read","!$('dyWebLibrary').disabled",10);
            Log("Initial public work count "+mounted);
            await core.ExecuteScriptAsync("window.testMoves=0;addEventListener('scroll',()=>testMoves++,true)");
            await ClickUI("#dyWebLibrary");
            for (int i=0;i<60 && await Script("$('dyViewResults').hidden")=="true";i++) await Task.Delay(500);
            if (await Script("$('dyViewResults').hidden")=="true") await ClickUI("#dyStop");
            if (await core.ExecuteScriptAsync("testMoves===0")!="true") throw new Exception("Guest reader moved the original document");
            await OpenLibraryResult();
            await Wait("guest can select the visible posts","$('dyLibrary').open && $('dyAuthorTab').getAttribute('aria-pressed')==='true' && !$('dyAll').disabled");
            await Wait("guest result includes at least the initial count","Number($('dyCount').textContent.split('/')[1])>="+mounted);
            Log("Guest result "+await Script("JSON.stringify({count:$('dyCount').textContent.match(/[0-9]+/g),login:$('dyHint').textContent.includes('登录'),incomplete:!$('dyRetry').hidden})"));
            await ClickUI("#dyClose");
            await ClickUI("#dyWebHome");
            await Wait("guest test leaves draft and basket empty","!dyTabs.active && editing() && !$('links').value && $('dyWebCount').textContent==='0'");
        }

        // Read metadata only. Follow one public link shown on the live index
        // and compare the recommended route with its standard room address.
        private async Task TestPublicLiveRoute()
        {
            await Wait("guest room test ready","editing() && !model.pending");
            await Script("setDouyinAccess(true)");
            await ClickUI("#homeDouyin");
            await Wait("embedded guest tab opens","dyTabs.active && !$('dyWebAdd').disabled",35);
            var core=douyin.TestPage.View.CoreWebView2;
            core.IsMuted=true;
            core.Navigate("https://live.douyin.com/");
            const string roomLinks=@"(()=>{
                if (!document.body || location.origin!=='https://live.douyin.com') return [];
                if (/安全验证|请完成验证|请先登录/.test(document.body.innerText)) return false;
                return [...new Set(Array.from(document.links).filter(a=>a.getClientRects().length && a.origin===location.origin)
                    .map(a=>/^\/([1-9]\d{0,19})\/?$/.exec(a.pathname)?.[1]).filter(Boolean))].slice(0,3);
            })()";
            string[] roomIDs=new string[0];
            for (int attempt=0;attempt<60 && roomIDs.Length==0;attempt++)
            {
                await Task.Delay(500);
                if (douyin.TestPage.Loading) continue;
                string raw=await core.ExecuteScriptAsync(roomLinks);
                if (raw=="false") throw new Exception("Guest verification required on live directory");
                if (String.IsNullOrEmpty(raw) || raw=="null") continue;
                roomIDs=json.Deserialize<string[]>(raw)??new string[0];
            }
            if (roomIDs.Length==0) throw new Exception("No public room links in the guest directory");
            Log("Available public room links "+roomIDs.Length);
            foreach (string id in roomIDs)
            {
                if (!System.Text.RegularExpressions.Regex.IsMatch(id,@"\A[1-9][0-9]{0,19}\z")) throw new Exception("Invalid room id");
                core.Navigate("https://www.douyin.com/root/live/"+id);
                for (int n=0;n<60;n++)
                {
                    await Task.Delay(500);
                    if (DouyinSession.SameRoom(core.Source,id) && !douyin.TestPage.Loading &&
                        await core.ExecuteScriptAsync("!!document.body && document.readyState!=='loading'")=="true") break;
                }
                Log("Recommended route retained="+core.Source.StartsWith("https://www.douyin.com/root/live/")+
                    ", matching room="+DouyinSession.SameRoom(core.Source,id));
                if (!DouyinSession.SameRoom(core.Source,id)) break;
                await ClickUI("#dyWebLive");
                await Wait("guest import resolves or explains an access restriction",
                    "model.catalog?.phase==='results' || dyTabs.active && /验证|受保护/.test($('dyNotice').textContent)",35);
                if (await Script("dyTabs.active")=="true") break;
                await Wait("only the public room was imported, recording not started",
                    "model.catalog.items.length===1 && model.catalog.items[0].liveID==='"+id+"' && !liveUI.state.running");
                Log("Room status "+await Script("model.catalog.items[0].liveState"));
                if (await Script("model.catalog.items[0]?.liveQualities?.length>0")=="true")
                {
                    const string currentGrades=@"(()=>{
                        const r=model.catalog.items[0], grades=r.liveQualities||[];
                        const picker=document.querySelector('.liveResult [data-field=quality]');
                        return r.liveState==='online' && grades.length>0 && new Set(grades.map(q=>q.id)).size===grades.length &&
                            picker?.value==='best' && picker.options.length===grades.length+1 &&
                            grades.every((q,i)=>q.id && q.label && picker.options[i+1].value===q.id && picker.options[i+1].text===q.label);
                    })()";
                    await Wait("recommended room offers its current grades",currentGrades);
                    await Script("window.publicRoom=JSON.parse(JSON.stringify(model.catalog.items[0]))");
                    await ClickUI("#edit");
                    await Wait("ready for direct link","editing() && !model.pending");
                    await FindLive("https://live.douyin.com/"+id,1);
                    Log("Public direct comparison "+await Script(@"(()=>{
                        const r=model.catalog.items[0];
                        return {state:r.liveState,sameRoom:r.liveID===publicRoom.liveID,
                            authorPresent:!!r.author,originalAuthorPresent:!!publicRoom.author,sameAuthor:r.author===publicRoom.author,
                            grades:r.liveQualities?.length||0,originalGrades:publicRoom.liveQualities.length,
                            sameGrades:JSON.stringify(r.liveQualities)===JSON.stringify(publicRoom.liveQualities)};
                    })()"));
                    // Two separate live responses may add or remove a grade.
                    // Both pickers must match their own snapshot exactly. Shared
                    // quality IDs must still agree on label and relative order.
                    await Wait("direct room offers its current grades",currentGrades);
                    await Wait("public direct URL and recommended route match author, room and shared grades",
                        @"(()=>{const r=model.catalog.items[0], a=publicRoom.liveQualities, b=r.liveQualities;
                            const shared=(x,y)=>x.filter(q=>y.some(other=>other.id===q.id));
                            return r.liveID===publicRoom.liveID && !!r.author && r.author===publicRoom.author &&
                                shared(a,b).length>0 && JSON.stringify(shared(a,b))===JSON.stringify(shared(b,a)) && !liveUI.state.running})()");
                    Log("Public room quality count "+await Script("publicRoom.liveQualities.length"));
                    return;
                }
                if (await Script("model.catalog.items[0].liveState!=='offline'")=="true") break;
                await Script("run('edit',{id:model.catalog.id})");
                await Wait("prepare another open room","editing() && !model.pending");
                await ClickUI("#dyPageTab");
                await VisibleDouyinWindow();
            }
            throw new Exception("No public room available to verify the recommended route");
        }

        private async Task TestLiveDouyin()
        {
            if (Environment.GetEnvironmentVariable("YQ_TEST_DOUYIN_GUEST")=="live") {await TestPublicLiveRoute();return;}
            string author=Environment.GetEnvironmentVariable("YQ_TEST_DOUYIN_AUTHOR");
            if (!String.IsNullOrEmpty(author)) {await TestGuestDouyin(author);return;}
            string room=Environment.GetEnvironmentVariable("YQ_TEST_DOUYIN_RECORD");
            if (!String.IsNullOrEmpty(room))
            {
                if (!System.Text.RegularExpressions.Regex.IsMatch(room,@"\A[1-9][0-9]{0,19}\z"))
                    throw new Exception("Expected a decimal Douyin room number");
                await FindLive("https://www.douyin.com/follow/live/"+room+"?anchor_id=123",1);
                await Wait("current public room with selectable quality and isolated save path",
                    "model.catalog.items[0].liveID==='"+room+"' && model.catalog.items[0].liveQualities?.length>0 && "+
                    "model.home.folder==="+json.Serialize(Path.Combine(Program.Profile,"保存位置")));
                await ClickUI("#liveStart");
                await Wait("public broadcast connected", "liveUI.state.running===1 && document.querySelector('.liveTask')?.dataset.phase==='recording'",35);
                await ClickUI("#resultsManager");
                await Wait("public broadcast delivered video data",
                    "Array.from(liveUI.state.jobs.values()).some(j=>j.phase==='recording' && j.elapsed>=8 && j.bytes>10000)",24);
                await ClickUI(".liveTask .liveStop");
                await Wait("manual stop produced a verified recording",
                    "!liveUI.state.running && Array.from(liveUI.state.jobs.values()).some(j=>j.phase==='done' && j.completed===1)",35);
                return;
            }
            string note=Environment.GetEnvironmentVariable("YQ_TEST_DOUYIN_NOTE");
            bool gallery=!String.IsNullOrEmpty(note);
            string id=gallery?note:Environment.GetEnvironmentVariable("YQ_TEST_DOUYIN_VIDEO")??"7719846097094479154";
            if (!System.Text.RegularExpressions.Regex.IsMatch(id,@"\A[1-9][0-9]{0,19}\z"))
                throw new Exception("Expected a decimal Douyin work ID");
            string path=gallery?"/note/":"/jingxuan?modal_id=";
            await Script("$('links').value='https://www.douyin.com"+path+id+"';preview()");
            await ClickUI("#start");
            await ClickUI("#accept");
            await Wait("public player response", "model.catalog?.phase==='results'", 95);
            string feedback=await Script(@"model.catalog.items[0]?.imageCount>0?'images':model.catalog.items[0]?.options?.length>0?'formats':
                /登录或验证/.test(model.catalog.warning)?'verify':/暂不可用/.test(model.catalog.warning)?'unavailable':
                /网络/.test(model.catalog.warning)?'network':/无法查看/.test(model.catalog.warning)?'denied':
                /受保护|试看/.test(model.catalog.warning)?'restricted':/已变化/.test(model.catalog.warning)?'changed':
                /没有读到/.test(model.catalog.warning)?'no-player':'unexpected'");
            Log("Anonymous metadata result " + feedback);
            if (feedback!=(gallery?"\"images\"":"\"formats\"")) throw new Exception("No matching public test item");
            if (Environment.GetEnvironmentVariable("YQ_TEST_DOUYIN_SAVE")!="1" ||
                !gallery && String.IsNullOrEmpty(Environment.GetEnvironmentVariable("YQ_TEST_DOUYIN_VIDEO"))) return;
            await Wait("single Douyin work in isolated folder", "model.catalog.items.length===1 && model.catalog.items[0].source==='抖音' && "+
                "model.home.folder==="+json.Serialize(Path.Combine(Program.Profile,"保存位置")));
            int count=gallery?int.Parse(await Script("model.catalog.items[0].imageCount")):0;
            await ClickUI("#all");
            await DownloadSelection();
            await Wait("public work transfer finished", "['done','failed','paused'].includes(model.state.status)",110);
            if (await Script("model.state.status==='done' && model.state.completed===1")!="true")
                throw new Exception("Public work transfer failed");
            if (gallery)
            {
                string folder=Path.Combine(Program.Profile,"保存位置");
                var first=Directory.GetFiles(folder,"001.*",SearchOption.AllDirectories);
                if (count<1 || first.Length!=1 || !Path.GetDirectoryName(first[0]).Contains("["+id+"]"))
                    throw new Exception("Unexpected public gallery output");
                for (int i=1;i<=count;i++)
                {
                    var pictures=Directory.GetFiles(Path.GetDirectoryName(first[0]),i.ToString("000")+".*");
                    if (pictures.Length!=1 || new FileInfo(pictures[0]).Length==0)
                        throw new Exception("Missing public image "+i);
                }
                Log("OK  verified all "+count+" images in the requested public gallery");
                return;
            }
            var files=Directory.GetFiles(Path.Combine(Program.Profile,"保存位置"),"*.mp4",SearchOption.AllDirectories);
            if (files.Length!=1 || !files[0].Contains("["+id+"]") || new FileInfo(files[0]).Length==0)
                throw new Exception("Unexpected public video file");
            Log("OK  verified the requested public MP4");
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

        private async Task CheckBackgroundReader()
        {
            const string id="7719846097094479154";
            await Script("$('links').focus()");
            bool hadFocus=web.ContainsFocus;
            var first=douyin.Request("pending-1","986",false,"video");
            var second=douyin.Request("pending-2","986",false,"video");
            var queued=douyin.Request("pending-3",id,true,"video");
            for (int i=0;i<60 && douyin.TestReaders.Count<2;i++) await Task.Delay(100);
            if (douyin.TestReaders.Count!=2 || queued.IsCompleted || hadFocus && !web.ContainsFocus ||
                await Script("document.activeElement===$('links')")!="true")
                throw new Exception("Unexpected concurrent readers or lost keyboard focus");
            foreach (var view in douyin.TestReaders)
                if (view.Enabled || view.TabStop || view.ContainsFocus || view.Parent!=null || !view.CoreWebView2.IsMuted)
                    throw new Exception("Background reader can interfere with local controls");
            douyin.CancelAll();
            try { await Task.WhenAll(first,second,queued); }
            catch (OperationCanceledException) { }
            if (!first.IsCanceled || !second.IsCanceled || !queued.IsCanceled || douyin.TestReaders.Count!=0)
                throw new Exception("Cancelling queued and running work left a reader");
            Log("OK  two muted readers preserve focus and release on cancellation with a third queued");
            var mounted=await douyin.Request("mount","984",false,"video") as System.Collections.Generic.Dictionary<string,object>;
            if (mounted==null || (string)mounted["state"]!="ok" || (string)mounted["id"]!="984")
                throw new Exception("Background lookup stopped on a previous work during mount");
            var mismatch=await douyin.Request("mismatch","983",true,"video") as System.Collections.Generic.Dictionary<string,object>;
            if (mismatch==null || (string)mismatch["state"]!="changed" || mismatch.Count!=1)
                throw new Exception("Background lookup accepted a different work");
            Log("OK  wait for the requested player and reject a persistent mismatch");
            var previous=WindowState;
            try
            {
                foreach (var mode in new[]{"minimized","tray"})
                {
                    if (mode=="minimized") WindowState=FormWindowState.Minimized;
                    else HideInTray();
                    await Task.Delay(250);
                    var reply=await douyin.Request(mode,id,true,"video") as System.Collections.Generic.Dictionary<string,object>;
                    if (reply==null || (string)reply["state"]!="ok" || (string)reply["id"]!=id)
                        throw new Exception("No playable work while "+mode);
                    if (mode=="minimized"?WindowState!=FormWindowState.Minimized:Visible)
                        throw new Exception("Reading a work restored the main window");
                    Log("OK  reader loads a new work while "+mode);
                    Restore();
                }
            }
            finally { Restore(); WindowState=previous; }
        }

        private async Task TestDouyin()
        {
            await Wait("Douyin access is opt-in", "editing() && prefs.douyinAccess===false && $('homeDouyin')?.offsetWidth>0", 3);
            await Script("saveOption('theme','dark');saveOption('quality','720')");
            await Snapshot("10-home");
            await Script(@"window.dyURL='https://www.douyin.com/video/7719846097094479154';
                $('links').value='分享 #风景 https://v.douyin.com/AbC123/复制此链接\nhttps://www.douyin.com/jingxuan?modal_id=7719846097094479154\n'+dyURL+'?from=share';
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
            await Wait("re-resolve keeps the selected portrait quality despite a different default",
                @"model.catalog?.phase==='resolved' && model.catalog.selected.size===1 && prefs.quality==='1080' &&
                model.catalog.choices.get(1)===2 && model.catalog.submission(prefs).request.formats[1]===2 &&
                document.querySelector('.quality .selectedFormat').textContent==='720p'",35);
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
            await Script("window.mixedSearch=model.catalog");
            await ClickUI("#edit");
            await Wait("return to draft after opting out","editing()");
            await ClickUI("#clear");
            await ClickUI("#homeDouyin");
            await ClickUI("#accept");
            var visible=await VisibleDouyinWindow();
            var normal=Size;
            await CheckToolbar(visible,"12-toolbar-light");
            await Script("saveOption('theme','dark')");
            await CheckToolbar(visible,"12-toolbar-dark");
            Size=MinimumSize;
            await CheckToolbar(visible,"12-toolbar-small");
            Size=normal;
            await Script("saveOption('theme','light')");
            if (DouyinSession.Allowed("https://www.douyin.com.invalid/") || DouyinSession.Allowed("https://user@www.douyin.com/") ||
                DouyinSession.Allowed("https://www.douyin.com:8080/") || DouyinSession.Allowed("file:///test") ||
                !DouyinSession.Allowed("https://www.douyin.com/video/123")) throw new Exception("Interactive navigation origin");
            await ClickUI("#dyWebAdd");
            await Wait("active feed item staged", "$('dyWebCount').textContent==='1' && dyTabs.active");
            await ClickUI("#dyWebBasket");
            await Wait("basket contains the exact work", "$('dyLibrary').open && $('dyRows').innerText.includes('7719846097094479154') && !$('dySources').getClientRects().length");
            await ClickUI("#dyClose");
            await ClickUI("#dyWebHome");
            await Wait("home keeps the empty draft and previous results separate",
                "!dyTabs.active && editing() && !$('links').value && !model.pending && model.catalog===mixedSearch && $('dyBasketShortcut').textContent==='1'");
            if (visible.View.Visible) throw new Exception("Site window not hidden after return");
            await Script("$('links').value=dyURL;preview()");
            await ClickUI("#start");
            await Wait("selected feed item can be searched","model.catalog?.phase==='results' && model.catalog.items[0]?.source==='抖音'");
            await ClickUI("#all");
            await Script("dyTabs.open()");await VisibleDouyinWindow();
            const string feedId="7719846097094479154", modalId="7719846097094479156";
            if (!visible.Matches(feedId)) throw new Exception("Selected feed item lost at its original address");
            var feedCore=visible.View.CoreWebView2;
            foreach (string path in new[]{"/user/example","/live?modal_id="+modalId,"/follow/live/?modal_id="+modalId,
                "/share/live?modal_id="+modalId,"/share/video/986?modal_id="+modalId,"/share/note/986?modal_id="+modalId,
                "/jingxuan?modal_id="+modalId+"&modal_id=986","/share/video/"+modalId,"/share/note/"+modalId+"/",
                "/jingxuan?modal_id="+modalId,"/jingxuan"})
            {
                await feedCore.ExecuteScriptAsync("history.replaceState(null,'',"+json.Serialize(path)+")");
                string address="https://www.douyin.com"+path;
                for (int i=0;i<30 && feedCore.Source!=address;i++) await Task.Delay(50);
                bool match=path=="/share/video/"+modalId || path=="/share/note/"+modalId+"/" || path=="/jingxuan?modal_id="+modalId;
                if (feedCore.Source!=address || visible.Matches(feedId) || visible.Matches("986") || visible.Matches(modalId)!=match)
                    throw new Exception("Wrong interactive work after same-document navigation to "+path);
            }
            await visible.View.CoreWebView2.ExecuteScriptAsync("awemeInfo.awemeId='7719846097094479155'");
            await ClickUI("#dyWebAdd");
            await Wait("second work staged without changing results", "dyTabs.active && $('dyWebCount').textContent==='2' && model.catalog.selected.size===1 && $('links').value===dyURL");
            await ClickUI("#dyHomeTab");
            await Wait("tab switch preserves selected results","!dyTabs.active && !model.confirm && model.catalog.selected.size===1 && $('links').value===dyURL");
            await Script("dyTabs.open()");await VisibleDouyinWindow();
            await ClickUI("#dyWebHome");
            await Wait("toolbar returns home without replacing the selection", "!dyTabs.active && !model.confirm && editing() && model.catalog?.selected.size===1 && $('links').value===dyURL && $('dyBasketShortcut').textContent==='2'");
            await ClickUI("#clear");
            await Script("$('links').value='https://www.douyin.com/video/987';preview()");
            await ClickUI("#start");
            await SwitchEditedSearch();
            await Wait("login assistance is actionable","!$('openDouyinError').hidden && $('emptyText').textContent.includes('验证')");
            await ClickUI("#openDouyinError");
            await VisibleDouyinWindow();
            await Task.Delay(350);
            if (!visible.Matches("987")) throw new Exception("Wrong interactive verification page");
            // Simulate the site displaying the selected work after the user completes verification.
            await visible.View.CoreWebView2.ExecuteScriptAsync(@"history.replaceState(null,'','/jingxuan?modal_id=987');
                document.body.innerHTML='<video style=""width:340px;height:420px""></video>';
                document.querySelector('video').__reactFiber$player={memoizedProps:{awemeInfo:{awemeId:'987',desc:'验证后的作品',
                video:{bitRateList:[{format:'mp4',width:1280,height:720,playAddr:['https://v11-weba.douyinvod.com/sample/landscape.mp4']}]}}}}");
            for (int i=0;i<30 && !visible.View.CoreWebView2.Source.Contains("modal_id=987");i++) await Task.Delay(50);
            if (!visible.Matches("987") || visible.Matches("986")) throw new Exception("Verified modal work lost on same-document navigation");
            await ClickUI("#dyHomeTab");await Wait("return to verified results","!dyTabs.active");
            await ClickUI("#edit");
            await Wait("return from verification", "editing()");
            await visible.View.CoreWebView2.ExecuteScriptAsync(@"const player=document.querySelector('video');
                const started=performance.now(); player.remove();
                setTimeout(()=>{document.body.append(player);window.mountDelay=Math.round(performance.now()-started);},600);");
            await ClickUI("#start");
            await Wait("verification lookup finished","model.catalog?.phase==='results'",9);
            Log("Hidden player mount delay (ms) "+await feedCore.ExecuteScriptAsync("window.mountDelay||-1"));
            await Wait("paste reuses the verified modal without adding it again",
                "model.catalog?.phase==='results' && model.catalog.items[0]?.title==='验证后的作品'",7);
            Log("OK  verified modal retained after same-document navigation");
            await ClickUI("#edit");
            await Wait("back to the verified draft", "editing()");
            await ClickUI("#dyPageTab");await VisibleDouyinWindow();
            await ClickUI("#dyWebHome");
            await Wait("verified draft is unchanged on return","!dyTabs.active && editing() && $('links').value==='https://www.douyin.com/video/987'");
            await Script("window.verifiedSearch=model.catalog.id");
            await ClickUI("#start");
            await Wait("retry reads the verified horizontal work", @"model.catalog?.phase==='results' && model.catalog.id!==verifiedSearch && model.catalog.items[0]?.title==='验证后的作品' &&
                document.querySelector('.quality').textContent.includes('720p')",7);
            await Script("dyTabs.open()");await VisibleDouyinWindow();
            await ClickUI("#dyCloseTab");await ClickUI("#accept");await Wait("released verified page","!dyTabs.exists");
            await ClickUI("#edit");
            await Wait("back from verified work","editing()");
            await CheckBackgroundReader();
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
            await Wait("reader started","model.view==='search' && !$('stopSearch').disabled");
            await Task.Delay(800);
            await ClickUI("#stopSearch");
            await Wait("cancel closes background reader and keeps draft","editing() && !model.pending && $('links').value.endsWith('/986')",3);
            await Task.Delay(600);
            if (douyin.TestReaders.Count!=0) throw new Exception("Background reader not released");
            await ClickUI("#clear");
            await ClickUI("#homeDouyin");
            var toClose=await VisibleDouyinWindow();
            if (toClose.Matches("987")) throw new Exception("Empty home reopened an unrelated verification prompt");
            await Script(@"$('links').value='https://www.douyin.com/';preview()");
            await toClose.View.CoreWebView2.ExecuteScriptAsync("document.body.replaceChildren();history.replaceState(null,'','/user/example')");
            await ClickUI("#dyWebHome");
            await Wait("return with no work preserves unsupported input","!dyTabs.active && !model.confirm && editing() && $('links').value==='https://www.douyin.com/' && !model.pending");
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
