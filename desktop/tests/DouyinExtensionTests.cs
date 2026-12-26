#if UITEST
using System;
using System.IO;
using System.Threading.Tasks;
using System.Windows.Forms;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private async Task WaitWorkNotice(string text)
        {
            await Wait("work notice "+text,"$('dyNotice').textContent.includes("+json.Serialize(text)+") && !$('dyWebAdd').disabled",10);
        }
        private async Task TestLargeGallery()
        {
            await Wait("ready for large gallery", "editing()");
            await Script("$('links').value='https://www.douyin.com/note/7719846097094479156';preview()");
            await ClickUI("#start");
            await ClickUI("#accept");
            await Wait("all 1028 slides in the catalog", "model.catalog?.phase==='results' && model.catalog.items[0]?.imageCount===1028",35);
            await ClickUI("#all");
            await DownloadSelection();
            const string select="document.querySelector('#items .imageRetry select')";
            await Wait("full long URL list transferred and two originals saved",
                "model.state.status==='failed' && document.querySelector('#items .percent')?.textContent==='2 / 1028 张' && "+select+"?.value==='2'",35);
            await Script(select+".focus()");
            // A background WebView can move activeElement without raising a focus event.
            if (await Script("document.hasFocus()")=="false")
                await Script(select+".dispatchEvent(new FocusEvent('focus'))");
            await Wait("keyboard focus exposes all 1026 missing pictures",
                select+".options.length===1026 && "+select+".options[1025].value==='1027'");
            await Script(select+".value='1027'");
            await Snapshot("15-large-retry");
            await ClickUI("#items .retryPicture");
            await Wait("only picture 1027 was retried",
                "model.state.status==='failed' && document.querySelector('#items .percent')?.textContent==='3 / 1028 张' && "+select+"?.value==='2'",35);
            string root=Path.Combine(Program.Profile,"抖音作品");
            var gifs=Directory.GetFiles(root,"1027.gif",SearchOption.AllDirectories);
            if (gifs.Length!=1 || new FileInfo(gifs[0]).Length<17*1024*1024)
                throw new Exception("Large original missing");
            string dir=Path.GetDirectoryName(gifs[0]);
            if (Directory.GetFiles(dir).Length!=3 || !File.Exists(Path.Combine(dir,"001.png")) || !File.Exists(Path.Combine(dir,"1028.png")))
                throw new Exception("Unexpected files after the single retry");
            await Script(select+".dispatchEvent(new PointerEvent('pointerdown'))");
            await Wait("the retried original is no longer in the list",
                select+".options.length===1025 && "+select+".options[1024].value==='1026'");
            await ClickUI("#items .itemToggle");
            await Wait("remaining 1025 pictures completed", "model.state.status==='done' && model.state.completed===1",80);
            if (Directory.GetFiles(dir).Length!=1028) throw new Exception("Unexpected gallery size");
            for (int n=1;n<=1028;n++)
                if (!File.Exists(Path.Combine(dir,n.ToString("000")+(n==1027?".gif":".png"))))
                    throw new Exception("Unexpected picture number");
            Log("OK  1028 numbered pictures including 17 MiB GIF");
        }

        // Each reader independently loads the route; the foreground DOM is
        // never cloned or shared. Local fixtures can change after navigation.
        private static string libraryFixtureScript;
        private const string GridFixture=@"document.title='山野手记';
            document.body.style.cssText='margin:0;background:#15161b;color:#ececf2;font:16px Microsoft YaHei';
            document.body.innerHTML='<style>header{padding:28px 6% 12px;font-size:23px;font-weight:600}nav{display:flex;gap:24px;padding:12px 6% 20px}nav [aria-selected=true]{color:#ff7389}main{margin:0 6%;scrollbar-color:#464955 transparent;overflow-anchor:none}section{display:grid;align-content:start;grid-template-columns:repeat(4,1fr);gap:10px 12px}section a{display:block;background:#23252e;color:#d4d5dd;text-decoration:none;border-radius:9px;padding:14px}</style><header>山野手记</header><nav><div role=tab aria-selected=true>作品</div></nav><main data-e2e=user-post-list aria-setsize=50 style=""height:300px;overflow:auto""><section></section></main>';
            window.grid=document.querySelector('main');
            window.tabTitle=document.querySelector('[role=tab]');
            window.renderRows=(from,n)=>grid.firstChild.innerHTML=Array.from({length:n},(_,i)=>
              '<a aria-posinset='+(i+from)+' href=/'+(i%2?'note':'video')+'/'+(100000+i+from)+'>山野手记 '+(i+from)+'</a>').join('');";

        private async Task SetListFixture(string path,string script)
        {
            var core=douyin.TestPage.View.CoreWebView2;
            libraryFixtureScript=GridFixture+script;
            await core.ExecuteScriptAsync("history.replaceState(null,'',"+json.Serialize(path)+");"+libraryFixtureScript);
            await Task.Delay(120);
            if (await core.ExecuteScriptAsync("!!document.querySelector('main a')")!="true") throw new Exception("Expected visible list");
        }

        private async Task OpenLibraryResult()
        {
            await Task.Delay(150);
            await Wait("completed reader leaves the user's page uncovered",
                "!$('dyViewResults').hidden && $('dyStop').hidden && !$('dyLibrary').open",35);
            if (douyin.TestReaders.Count!=0) throw new Exception("Background library view not released");
            await ClickUI("#dyViewResults");
        }

        private async Task TestReaderBoundaries(DouyinPage page)
        {
            // A freshly navigated profile may mount an empty grid, unmount
            // it during hydration, then replace it with the first real page.
            await SetListFixture("/user/loading","renderRows(1,8)");
            libraryFixtureScript=GridFixture+@"grid.removeAttribute('aria-setsize');setTimeout(()=>grid.hidden=true,1050);
                setTimeout(()=>{grid.hidden=false;renderRows(1,50)},2200);";
            await ClickUI("#dyWebLibrary");await OpenLibraryResult();
            await Wait("transient empty grid replaced before the first real page",
                "$('dyCount').textContent==='已选 0 / 50' && $('dyRetry').hidden");
            await ClickUI("#dyClose");

            const string profile="/user/self?showTab=collect";
            const string folders=@"tabTitle.textContent='收藏';grid.dataset.e2e='user-collect-list';
                const title=document.createElement('div');title.dataset.e2e='favorite-title';tabTitle.after(title);
                title.textContent='旅行笔记';renderRows(1,7);";
            const string initial=@"title.textContent='默认收藏';renderRows(75,9);const folder=document.createElement('div');
                folder.dataset.e2e='favorite-folder';folder.textContent='旅行笔记';title.after(folder);
                folder.onclick=()=>{title.textContent=folder.textContent;renderRows(1,50)};";
            await SetListFixture(profile,"{"+folders+"}");
            libraryFixtureScript=GridFixture+folders+initial;
            await ClickUI("#dyWebLibrary");await OpenLibraryResult();
            await Wait("unique named folder restored from the default folder","$('dyCount').textContent==='已选 0 / 50' && $('dyHint').textContent.includes('旅行笔记') && !$('dyRows').innerText.includes('100075')");
            await ClickUI("#dyClose");
            libraryFixtureScript+="folder.after(folder.cloneNode(true));";
            await ClickUI("#dyWebLibrary");await OpenLibraryResult();
            await Wait("ambiguous folder preserves only the confirmed snapshot","$('dyCount').textContent==='已选 0 / 7' && $('dyHint').textContent.includes('同一列表') && !$('dyRows').innerText.includes('100075')");
            await ClickUI("#dyClose");
            // The two pages must share the test site's local state without
            // sharing the browsing position or waking the hidden main window.
            await page.View.CoreWebView2.ExecuteScriptAsync(
                "localStorage.setItem('fixture-list-access','yes');document.body.style.height='2200px';scrollTo(0,200)");
            await Task.Delay(200);
            libraryFixtureScript=GridFixture+folders+@"
                if(localStorage.getItem('fixture-list-access')!=='yes')
                    grid.innerHTML='<p role=status>没有权限查看收藏</p>';";
            await ClickUI("#dyWebLibrary");
            await Wait("separate page can use the test site's shared profile","!$('dyStop').hidden && $('dyProgress').textContent.includes('7')");
            HideInTray();
            if (Visible || !tray.Visible) throw new Exception("Tray hide failed during a list read");
            await douyin.TestReaders[0].CoreWebView2.ExecuteScriptAsync("renderRows(1,50)");
            await Wait("read finishes without raising a tray window","!$('dyViewResults').hidden && $('dyProgress').textContent.includes('50') && !$('dyLibrary').open",12);
            if (Visible || !tray.Visible || douyin.TestReaders.Count!=0)
                throw new Exception("Completion in tray raised a window or retained the reader");
            trayMenu.Items[0].PerformClick();
            await VisibleDouyinWindow();
            if (!Visible || !tray.Visible || await page.View.CoreWebView2.ExecuteScriptAsync("Math.abs(scrollY-200)<1")!="true")
                throw new Exception("Restoring from the tray lost the current page position");
            await OpenLibraryResult();
            await Wait("the same tray result is usable after restoring","$('dyCount').textContent==='已选 0 / 50' && $('dyRetry').hidden");
            await ClickUI("#dyClose");
            await VisibleDouyinWindow();
            // Stop on the same UI turn, before WebView2 can deliver its first snapshot.
            douyin.Command("library",0);
            douyin.Command("stopLibrary",0);
            await Wait("immediate stop finishes before starting a background scan",
                "!$('dyViewResults').hidden && $('dyProgress').textContent.includes('已停止')",3);
            await OpenLibraryResult();
            await Wait("immediate stop retains the seven visible favorites",
                "$('dyFavoritesTab').getAttribute('aria-pressed')==='true' && $('dyCount').textContent==='已选 0 / 7' && $('dyHint').textContent.includes('已停止')",3);
            await ClickUI("#dyClose");
            // Cancel while waiting for the two other, unrelated readers.
            var first=douyin.Request("occupied-1","986",false,"video");
            var second=douyin.Request("occupied-2","986",false,"video");
            for (int i=0;i<60 && douyin.TestReaders.Count<2;i++) await Task.Delay(100);
            if (douyin.TestReaders.Count!=2) throw new Exception("Both slots should be occupied");
            await ClickUI("#dyWebLibrary");
            await Wait("stop available while waiting for a reader","!$('dyStop').hidden && !$('dyStop').disabled");
            await ClickUI("#dyStop");
            await Wait("a queued read can be stopped promptly","!$('dyViewResults').hidden && $('dyProgress').textContent.includes('已停止')",3);
            if (douyin.TestReaders.Count!=2 || first.IsCompleted || second.IsCompleted)
                throw new Exception("Stopping a library read interfered with a work lookup");
            douyin.CancelAll();
            try {await Task.WhenAll(first,second);} catch (OperationCanceledException) {}
            await OpenLibraryResult();
            await Wait("stop before opening a worker keeps the visible snapshot","$('dyCount').textContent==='已选 0 / 7' && $('dyHint').textContent.includes('已停止')");
            await ClickUI("#dyClose");

            const string movies=@"grid.dataset.e2e='user-post-list';renderRows(1,8);
                window.sample=document.createElement('video');sample.muted=sample.loop=true;sample.width=140;
                sample.src='https://v11-weba.douyinvod.com/sample/path/clip.mp4?test=ephemeral';
                document.body.append(sample);sample.play().catch(()=>{});";
            // A fresh document has no pause state from the preceding dialog.
            libraryFixtureScript=GridFixture+movies;
            var core=page.View.CoreWebView2;
            core.Navigate("https://www.douyin.com/user/sample");
            await Task.Delay(250);
            await VisibleDouyinWindow();
            for(int i=0;i<60 && await core.ExecuteScriptAsync("sample.currentTime>0 && !sample.paused")!="true";i++) await Task.Delay(100);
            if(await core.ExecuteScriptAsync("!sample.paused && sample.currentTime>0")!="true") throw new Exception("Foreground playback not established");
            await core.ExecuteScriptAsync("window.pauses=0;sample.addEventListener('pause',()=>pauses++)");
            await ClickUI("#dyWebLibrary");
            await Wait("video continues during background reading","!$('dyStop').hidden && $('dyProgress').textContent.includes('8')");
            await Task.Delay(400);
            if (await core.ExecuteScriptAsync("pauses===0 && !sample.paused")!="true" ||
                await douyin.TestReaders[0].CoreWebView2.ExecuteScriptAsync("sample.paused")!="true")
                throw new Exception("Library playback affected the current video or played in the background");
            Log("OK  only the original page plays the local clip");
            await ClickUI("#dyWebBasket");
            await Wait("user can still open the basket while reading","$('dyLibrary').open && $('dySources').hidden");
            await douyin.TestReaders[0].CoreWebView2.ExecuteScriptAsync("renderRows(1,50)");
            await Wait("finishing a read does not replace the user's basket","!$('dyViewResults').hidden && $('dyLibrary').open && $('dySources').hidden && $('dyLibraryTitle').textContent==='暂存篮'");
            await ClickUI("#dyClose");await VisibleDouyinWindow();
            await ClickUI("#dyWebLibrary");
            await Wait("new read before closing the browser","!$('dyStop').hidden && $('dyProgress').textContent.includes('8')");
            var abandoned=douyin.TestReaders[0];
            await ClickUI("#dyCloseTab");await Wait("close while reading prompts for confirmation","$('confirm').open");
            await ClickUI("#accept");
            await Wait("closing clears the read status and keeps the basket","!dyTabs.exists && $('dyReadStatus').hidden && !$('dyBasketShortcut').hidden");
            await Task.Delay(350);
            if(!abandoned.IsDisposed || !page.IsDisposed || douyin.TestReaders.Count!=0)
                throw new Exception("Closing leaked an active library reader");
        }

        private async Task TestLibraryPaging()
        {
            await ClickUI("#homeDouyin");
            var page=await VisibleDouyinWindow();
            var core=page.View.CoreWebView2;
            await SetListFixture("/user/sample",@"grid.firstChild.style.height='770px';
                grid.onscroll=()=>renderRows(!grid.scrollTop?1:grid.scrollTop<470?17:30,21);renderRows(1,21)");
            await core.ExecuteScriptAsync(@"grid.scrollTop=211; document.body.style.height='2400px';scrollTo(0,95)");
            await Task.Delay(200);
            await core.ExecuteScriptAsync(@"window.scrollChanges=0;grid.addEventListener('scroll',()=>scrollChanges++);window.addEventListener('scroll',()=>scrollChanges++)");
            await ClickUI("#dyWebLibrary");
            await Wait("foreground tools available while reading",
                "!$('dyStop').hidden && $('dyWebLibrary').disabled && !$('dyWebReload').disabled && !$('dyWebAdd').disabled && !$('dyWebBasket').disabled");
            await Wait("quiet completion without a modal","!$('dyViewResults').hidden && !$('dyLibrary').open",25);
            await CheckToolbar(page,"15-read-complete");
            if(!page.View.Visible || await core.ExecuteScriptAsync("scrollChanges===0 && Math.abs(grid.scrollTop-211)<1 && Math.abs(scrollY-95)<1")!="true")
                throw new Exception("Reading the library moved the visible page");
            Log("OK  document and nested virtual grid remained still throughout the read");
            await OpenLibraryResult();
            await Wait("overlapping virtual grid merged to 50 in source order",
                "$('dyLibrary').open && $('dyCount').textContent==='已选 0 / 50' && $('dyRetry').hidden && $('dyPage').textContent==='1 / 5'");
            await ClickUI("#dyLast");
            await Wait("virtual list last two entries","$('dyRows').children.length===2 && $('dyRows').lastChild.innerText.includes('山野手记 50')");
            await ClickUI("#dyClose");
            const string liked="grid.dataset.e2e='user-like-list';tabTitle.textContent='喜欢';renderRows(1,8)";
            await SetListFixture("/user/self?showTab=like",liked);
            await ClickUI("#dyWebLibrary");
            await Wait("visible progress for own likes", "!$('dyStop').hidden && $('dyProgress').textContent.includes('8') && !$('dyLibrary').open");
            await CheckToolbar(page,"15-list-loading");
            var worker=douyin.TestReaders[0];
            if (worker.Parent!=null || worker.TabStop || worker.Enabled || !worker.CoreWebView2.IsMuted ||
                worker.CoreWebView2.Settings.AreHostObjectsAllowed || worker.CoreWebView2.Settings.IsWebMessageEnabled)
                throw new Exception("Library reader not isolated");
            await ClickUI("#dyWebHome");
            await Wait("home footer can stop the running task","!dyTabs.active && !$('dyStop').hidden && !!$('statusBar').querySelector('#dyStop') && editing()");
            await Snapshot("15-read-home");
            await ClickUI("#dyPageTab");
            await VisibleDouyinWindow();
            await ClickUI("#dyStop");
            await core.ExecuteScriptAsync("renderRows(1,50)");
            await Task.Delay(700);
            if (!worker.IsDisposed) throw new Exception("Stop did not dispose the background page");
            await OpenLibraryResult();
            await Wait("stopped list ignores late rows", "$('dyLibrary').open && $('dyHint').innerText.includes('已停止') && $('dyCount').textContent==='已选 0 / 8' && !$('dyRetry').hidden");
            await Snapshot("15-stopped");
            await ClickUI("#dyAll");await ClickUI("#dyInclude");
            await Wait("stopped results usable","$('dyWebCount').textContent==='8'");
            await ClickUI("#dyRetry");
            await OpenLibraryResult();
            await Wait("retry loads all visible likes", "$('dyLibrary').open && $('dyCount').textContent==='已选 0 / 50' && $('dyLikesTab').getAttribute('aria-pressed')==='true' && $('dyRetry').hidden");
            await Snapshot("15-likes");
            await ClickUI("#dyClose");
            await SetListFixture("/user/another?showTab=like",liked+";grid.setAttribute('aria-label','公开的喜欢');renderRows(1,14)");
            await ClickUI("#dyWebLibrary");
            await Wait("another profile starts reading visible likes","!$('dyStop').hidden && $('dyProgress').textContent.includes('14')");
            await core.ExecuteScriptAsync(@"history.replaceState(null,'','/user/changed?showTab=like');renderRows(100,12)");
            await douyin.TestReaders[0].CoreWebView2.ExecuteScriptAsync("renderRows(1,50)");
            await OpenLibraryResult();
            await Wait("browsing a different author does not mix or interrupt the original list","$('dyLibrary').open && $('dyRetry').hidden && $('dyCount').textContent==='已选 0 / 50' && !$('dyRows').innerText.includes('100100')");
            await ClickUI("#dyClose");
            await core.ExecuteScriptAsync(@"grid.firstChild.insertAdjacentHTML('afterbegin','<p role=status>对方已将喜欢列表设为私密</p>')");
            await ClickUI("#dyWebLibrary");
            await OpenLibraryResult();
            await Wait("private likes never present recommended works","$('dyLibrary').open && $('dyLikesTab').getAttribute('aria-pressed')==='true' && !$('dyRows').children.length && $('dyHint').innerText.includes('不可公开查看')");
            await ClickUI("#dyClose");
            const string folder=@"grid.dataset.e2e='user-collect-list';grid.dataset.folderId='123';
                grid.setAttribute('aria-label','风景收藏');tabTitle.textContent='收藏';renderRows(1,10);";
            await SetListFixture("/user/self?showTab=collect",folder);
            await ClickUI("#dyWebLibrary");
            await Wait("reading visible folder", "!$('dyStop').hidden && $('dyProgress').textContent.includes('10')");
            await douyin.TestReaders[0].CoreWebView2.ExecuteScriptAsync("grid.dataset.folderId='456';renderRows(31,10)");
            await OpenLibraryResult();
            await Wait("folder change stops without mixing works", "$('dyLibrary').open && $('dyHint').innerText.includes('切换') && $('dyCount').textContent==='已选 0 / 10' && !$('dyRows').innerText.includes('100031')");
            const string longFolder=@"grid.setAttribute('aria-setsize','1200');
                grid.firstChild.style.cssText='display:block;height:6000px;line-height:6px';
                document.querySelector('style').textContent+='section a{display:inline;padding:0}';
                renderRows(1,1198);grid.onscroll=()=>{if(grid.scrollTop+grid.clientHeight>=grid.scrollHeight-5)renderRows(1,1200)}";
            libraryFixtureScript=GridFixture+folder+longFolder;
            await core.ExecuteScriptAsync(longFolder);
            await ClickUI("#dyRetry");
            await OpenLibraryResult();
            await Wait("all 1200 works browsable", "$('dyLibrary').open && $('dyFavoritesTab').getAttribute('aria-pressed')==='true' && $('dyCount').textContent==='已选 0 / 1200' && $('dyRetry').hidden",30);
            await ClickUI("#dyLast");
            await Wait("last page past old limit", "$('dyPage').textContent==='100 / 100' && $('dyRows').lastChild.innerText.includes('101200')");
            await ClickUI("#dyRows .dyWork:last-child input");await ClickUI("#dyInclude");
            await Wait("last work staged","$('dyWebCount').textContent==='9'");
            await ClickUI("#dyAll");await ClickUI("#dyInclude");
            await Wait("overflow stays selected", "$('dyWebCount').textContent==='1000' && $('dyCount').textContent==='已选 200 / 1200' && $('dyFeedback').innerText.includes('200')");
            await Snapshot("15-favorites");
            var regularSize=Size;
            Size=MinimumSize;
            await Wait("minimum window keeps paging and staged selection actions inside the dialog",
                @"innerWidth<750 && $('dyLibrary').scrollWidth<=$('dyLibrary').clientWidth+1 &&
                $('dyLibrary').scrollHeight<=$('dyLibrary').clientHeight+1 && $('dyRows').clientHeight>=60 &&
                $('dyInclude').getBoundingClientRect().bottom<=innerHeight && $('dyLast').getBoundingClientRect().right<=innerWidth",5);
            await Snapshot("15-favorites-small");
            Size=regularSize;
            await ClickUI("#dyClose");await ClickUI("#dyWebHome");
            await Wait("home after reading","!dyTabs.active && editing() && $('dyBasketShortcut').innerText==='1000'");
            await ClickUI("#homeBasket");
            await Wait("home basket has no source navigation","$('dySources').hidden && $('dyLibraryTitle').innerText==='暂存篮' && $('dyRows').children[8].innerText.includes('101200')");
            await ClickUI("#dyRemove");await ClickUI("#dyClose");
            await ClickUI("#dyPageTab");await VisibleDouyinWindow();
            await SetListFixture("/user/self?showTab=collect",folder+"grid.setAttribute('aria-setsize','1200');renderRows(1,12)");
            await ClickUI("#dyWebLibrary");
            await OpenLibraryResult();
            await Wait("stalled folder is incomplete without a reliable end", "$('dyLibrary').open && $('dyHint').innerText.includes('未继续加载') && $('dyCount').textContent==='已选 0 / 12' && !$('dyRetry').hidden",20);
            libraryFixtureScript=GridFixture+folder+longFolder;
            await core.ExecuteScriptAsync("renderRows(1,1200)");
            await ClickUI("#dyRetry");
            await OpenLibraryResult();
            await Wait("only unadded choices restored when rereading the same list", "$('dyLibrary').open && $('dyCount').textContent==='已选 200 / 1200' && $('dyInclude').disabled===false");
            await ClickUI("#dyLikesTab");
            await ClickUI("#dyFavoritesTab");
            await Wait("switching source tabs preserves restored choices","$('dyCount').textContent==='已选 200 / 1200'");
            await ClickUI("#dyInclude");
            await Wait("next basket contains remaining 200", "$('dyWebCount').textContent==='200' && $('dyCount').textContent==='已选 0 / 1200'");
            await ClickUI("#dyClose");
            await SetListFixture("/user/self",liked);
            // Navigation without a query string defaults to posts in the new document.
            libraryFixtureScript=GridFixture+@"renderRows(80,6);const t=document.createElement('div');
                t.setAttribute('role','tab');t.textContent='喜欢 50';tabTitle.after(t);
                t.onclick=()=>{tabTitle.removeAttribute('aria-selected');t.setAttribute('aria-selected','true');
                  grid.dataset.e2e='user-like-list';renderRows(1,50)};";
            await ClickUI("#dyWebLibrary");
            await OpenLibraryResult();
            await Wait("hidden page restores an unaddressed likes tab","$('dyLikesTab').getAttribute('aria-pressed')==='true' && $('dyCount').textContent==='已选 0 / 50' && !$('dyRows').innerText.includes('100080')");
            await ClickUI("#dyClose");
            await TestReaderBoundaries(page);
            await ClickUI("#dyPageTab");
            page=await VisibleDouyinWindow();
            await SetListFixture("/user/self?showTab=like",liked);
            await ClickUI("#dyWebLibrary");
            await Wait("start another background read","!$('dyStop').hidden && $('dyProgress').textContent.includes('8')");
            await ClickUI("#dyWebHome");
            await Wait("back from overflow selection","!dyTabs.active && editing()");
            await ClickUI("#dyStop");
            await OpenLibraryResult();
            await Wait("stop at home keeps results without reopening the browser","!dyTabs.active && $('dyHint').innerText.includes('已停止') && $('dyCount').textContent==='已选 0 / 8' && $('dyRetry').hidden");
            await ClickUI("#dyClose");
            await ClickUI("#dyPageTab");await VisibleDouyinWindow();
            await ClickUI("#dyWebLibrary");
            await Wait("read before permission revocation","!$('dyStop').hidden && $('dyProgress').textContent.includes('8')");
            var pendingReader=douyin.TestReaders[0];
            await Script("setDouyinAccess(false);setDouyinAccess(true)");
            await Task.Delay(400);
            if (!pendingReader.IsDisposed || !page.IsDisposed) throw new Exception("Opt-out leaked a library view");
            libraryFixtureScript=null;
            await Wait("new session empty","!dyTabs.exists && $('dyBasketShortcut').hidden && $('dyReadStatus').hidden && !$('dyLibrary').open");
        }

        private async Task TestDouyinWorks()
        {
            await Wait("ready for work selection","editing()");
            await Script(@"saveOptions({...VideoBatch.mediaConfig(),quality:'720',theme:'dark',autoResolve:false,repeatPolicy:'copy'});
                setDouyinAccess(true);$('links').value='';preview()");
            await ClickUI("#settings");
            await ClickUI("#mediaTab");
            await ClickUI("#caption");
            await ClickUI("#cover");
            await Wait("caption and cover stored","prefs.caption && prefs.cover && !prefs.subtitles.length");
            await Snapshot("15-attachments");
            await ClickUI("#closeSide");
            await TestLibraryPaging();
            await ClickUI("#homeDouyin");
            var current=await VisibleDouyinWindow();
            await ClickUI("#dyWebAdd");
            await WaitWorkNotice("暂存篮共 1 部");
            await ClickUI("#dyWebAdd");
            await WaitWorkNotice("重复作品");
            current.GoToWork("7719846097094479154");
            await Task.Delay(180);
            current=await VisibleDouyinWindow();
            var detail=current.View.CoreWebView2;
            for(int n=0;n<80;n++) {
                if (await detail.ExecuteScriptAsync("document.querySelector('video')?.videoWidth===720")=="true") break;
                if (n==79) throw new Exception("No decoded image in the visible native player");
                await Task.Delay(100);
            }
            await detail.ExecuteScriptAsync("awemeInfo.video={duration:2000}");
            await ClickUI("#dyWebAdd");
            await WaitWorkNotice("重复作品");
            Log("OK  visible native player identified the same work without rendition metadata");
            current.GoToWork("7719846097094479155","note");
            await Task.Delay(150);
            current=await VisibleDouyinWindow();
            await ClickUI("#dyWebAdd");
            await WaitWorkNotice("暂存篮共 2 部");
            if (await Script("$('dyWebCount').textContent==='2'")!="true" || !current.View.Visible) throw new Exception("Selection count lost");
            await Task.Delay(1850);await CheckToolbar(current,"15-toolbar");
            current.GoToWork("985","note");
            await Task.Delay(150);
            current=await VisibleDouyinWindow();
            await ClickUI("#dyWebAdd");
            await WaitWorkNotice("无法查看");
            current.GoToWork("987");
            await Task.Delay(150);
            current=await VisibleDouyinWindow();
            await ClickUI("#dyWebAdd");
            await WaitWorkNotice("登录或验证");
            if (await Script("$('dyWebCount').textContent==='2'")!="true") throw new Exception("Basket changed on denied work");
            current.View.CoreWebView2.Navigate("https://www.douyin.com/user/sample");
            await Task.Delay(250);
            current=await VisibleDouyinWindow();
            await ClickUI("#dyWebLibrary");
            await OpenLibraryResult();
            await Wait("loaded collection keeps unavailable position", @"$('dyLibrary').open && $('dyRows').children.length===3 &&
                $('dyRows').children[1].querySelector('input').disabled && $('dyHint').textContent.includes('不完整') &&
                $('dyRows').children[2].querySelector('.dyNumber').textContent==='3'");
            await ClickUI("#dyAll");
            await Wait("select all available in collection","$('dyCount').textContent.includes('2 / 2')");
            await Wait("viewable gallery stays selectable without a download menu",
                "$('dyRows').children[0].querySelector('input').checked && !$('dyRows').children[0].querySelector('input').disabled");
            await Snapshot("15-collection");
            await ClickUI("#dyInclude");
            await Wait("list shares work id deduplication","$('dyFeedback').textContent.includes('重复作品') && $('dyWebCount').textContent==='2' && !$('dyBasketTab')");
            await ClickUI("#dyAuthorTab");
            await Wait("author first page","$('dyPage').textContent==='1 / 2' && $('dyRows').children.length===12");
            await ClickUI("#dyRows input");
            await ClickUI("#dyNext");
            await ClickUI("#dyRows input");
            await Wait("author selection crosses pages","$('dyCount').textContent.includes('2 / 15') && $('dyPage').textContent==='2 / 2'");
            await Snapshot("15-author");
            await ClickUI("#dyInclude");
            await ClickUI("#dyFavoritesTab");
            await Wait("visible collection guidance","!$('dyRows').children.length && $('dyHint').textContent.includes('收藏') && !$('dySources').hidden");
            await ClickUI("#dyLikesTab");
            await Wait("like list guidance","!$('dyRows').children.length && $('dyHint').textContent.includes('喜欢')");
            await ClickUI("#dyClose");
            await ClickUI("#dyWebBasket");
            await Wait("selection combined in original order", @"$('dyLibrary').open && $('dySources').hidden && $('dyLibraryTitle').textContent==='暂存篮' && $('dyRows').children.length===4 &&
                $('dyRows').children[1].innerText.includes('图文 4 张') && $('dyRows').children[3].innerText.includes('第 13 集')");
            await ClickUI("#dyRows .dyWork:last-child button");
            await ClickUI("#dyRows .dyWork:last-child button");
            await Wait("removal leaves requested works","$('dyCount').textContent.includes('2 / 2')");
            await Snapshot("15-basket");
            await ClickUI("#dySearch");
            await Wait("preselected mixed catalog with image metadata", @"model.catalog?.phase==='results' && model.catalog.selected.size===2 &&
                model.catalog.items[1].imageCount===4 && model.catalog.items[1].hasCaption && $('videos').innerText.includes('南岸摄影') &&
                !$('links').value",35);
            await Wait("both video and gallery thumbnails loaded","$('videos').querySelectorAll('img.loaded').length===2");
            await Wait("native source preserves the declared codec and short-edge quality",
                "model.catalog.items[0].options.length===1 && $('videos').innerText.includes('H.264') && $('videos').innerText.includes('720p')");
            await Snapshot("15-works");
            await DownloadSelection();
            await Wait("video completed despite two missing pictures", @"model.state.finished?.includes(1) &&
                document.querySelector('#items .imageRetry select')?.options.length===2 &&
                document.querySelector('#items .percent')?.textContent==='2 / 4 张'",40);
            await Snapshot("15-image-retry");
            await ClickUI("#items .retryPicture");
            await Wait("only the selected image retried", @"document.querySelector('#items .imageRetry select')?.value==='4' &&
                document.querySelector('#items .percent')?.textContent==='3 / 4 张'",25);
            await ClickUI("#items .retryPicture");
            await Wait("mixed job complete","model.state.status==='done' && model.state.completed===2",35);
            string root=Path.Combine(Program.Profile,"抖音作品");
            var albums=Directory.GetFiles(root,"001.png",SearchOption.AllDirectories);
            var videos=Directory.GetFiles(root,"*.mp4",SearchOption.AllDirectories);
            if (albums.Length!=1 || videos.Length!=1) throw new Exception("Missing works");
            if (!System.Linq.Enumerable.SequenceEqual(File.ReadAllBytes(videos[0]),File.ReadAllBytes(Path.Combine(Program.Profile,"vertical.mp4"))))
                throw new Exception("Incorrect media saved from the player");
            Log("OK  byte-identical video saved with no download field, hidden native menu and no list of qualities");
            string album=Path.GetDirectoryName(albums[0]);
            for(int n=1;n<=4;n++) if (!File.Exists(Path.Combine(album,n.ToString("000")+".png"))) throw new Exception("Missing slide");
            Log("OK  saved all four display images despite disabled work, card and slide download menus");
            if (!File.Exists(Path.Combine(album,"作品.cover.png")) || File.ReadAllText(Path.Combine(album,"作品.txt"))!="海边日记 🌊\n\n傍晚的风")
                throw new Exception("Missing UTF-8 caption or cover");
            await ClickUI("#historyTab");
            await Script("$('historyType').value='note';$('historyType').dispatchEvent(new Event('change'))");
            await Wait("album in history", @"$('historyRows').children[0]?.entry?.type==='note' &&
                $('historyRows').children[0].entry.state==='saved' && $('historyRows').innerText.includes('4 张') && $('historyRows').innerText.includes('文案')");
            await Snapshot("15-work-history");
            // Keep both original files for comparison while simulating missing extras.
            string beforeCaption=Path.Combine(root,"before-caption.txt"), beforeCover=Path.Combine(root,"before-cover.png");
            File.Move(Path.Combine(album,"作品.txt"),beforeCaption);
            File.Move(Path.Combine(album,"作品.cover.png"),beforeCover);
            await HistoryCommand("Extras");
            await Wait("gallery uses caption action", "$('extrasLang').hidden && $('extrasSubtitle').textContent==='补下文案'");
            await ClickUI("#extrasSubtitle");
            await Wait("caption restored from history", "$('extrasSubResult').textContent==='已保存文案。' && !$('extrasCover').disabled",35);
            if (File.Exists(Path.Combine(album,"作品.cover.png"))) throw new Exception("Unrequested cover saved");
            await ClickUI("#extrasCover");
            await Wait("cover restored from history", "$('extrasCoverResult').textContent==='已保存封面。' && !$('extrasSubtitle').disabled",35);
            if (!System.Linq.Enumerable.SequenceEqual(File.ReadAllBytes(beforeCaption),File.ReadAllBytes(Path.Combine(album,"作品.txt"))) ||
                !System.Linq.Enumerable.SequenceEqual(File.ReadAllBytes(beforeCover),File.ReadAllBytes(Path.Combine(album,"作品.cover.png"))))
                throw new Exception("Backfilled attachments differ");
            await Snapshot("15-restore-attachments");
            await ClickUI("#extrasClose");
            await Script("setDouyinAccess(false);saveOptions({...VideoBatch.mediaConfig(),repeatPolicy:'ask'})");
            await Wait("revocation clears session-only basket","$('dyBasketShortcut').hidden && !$('dyRows').children.length && !$('dyGroup').children.length");
        }

        private async Task FindLive(string links,int count)
        {
            await Wait("ready to search for live rooms","editing() && !model.pending");
            await Script("$('links').value="+json.Serialize(links)+";preview()");
            await ClickUI("#start");
            await Wait("live results, no player or consent dialog","model.catalog?.phase==='results' && document.querySelectorAll('.liveResult').length==="+count+
                " && !$('liveDialog') && !$('liveRights') && !$('confirm').open");
        }
        private async Task SetLiveField(string key,string value)
        {
            await Script("(()=>{const e=document.querySelector('.liveResult [data-field="+key+"]');e.value="+json.Serialize(value)+";e.dispatchEvent(new Event('change',{bubbles:true}))})()");
        }
        private async Task TestLiveTimer()
        {
            await FindLive("https://live.douyin.com/123456",1);
            await SetLiveField("until","clock");
            await Wait("clock control available","!document.querySelector('.clockField').hidden && document.querySelector('.durationField').hidden");
            await SetLiveField("until","duration");
            await SetLiveField("minutes","2");
            await SetLiveField("segment","60");
            await ClickUI("#liveStart");
            await Wait("duration started","liveUI.state.running===1 && document.querySelector('.liveTask').dataset.phase==='recording' && !model.pending");
            var timer=System.Diagnostics.Stopwatch.StartNew();
            await ClickUI("#edit");
            await Wait("return home","editing()");
            await Search("/one.mp4",1);
            await ClickUI("#all");
            await DownloadSelection();
            await Wait("ordinary download completes during direct capture","model.state.status==='done' && liveUI.state.running===1",35);
            await ClickUI("#liveTab");
            await Wait("first minute saved while recording","document.querySelector('.liveStats').textContent.includes('1 段已保存') && liveUI.state.running===1",82);
            await Snapshot("16-recording-timer");
            await Wait("duration stopped automatically","document.querySelector('.liveTask').dataset.phase==='done' && document.querySelector('.liveMessage').textContent.includes('停止时间') && document.querySelector('.liveStats').textContent.includes('2 段已保存')",78);
            Log("Timer elapsed "+timer.Elapsed.TotalSeconds.ToString("F2")+"s");
            if (timer.Elapsed.TotalSeconds<118 || timer.Elapsed.TotalSeconds>132 || liveBusy) throw new Exception("Incorrect stop time");
            await ClickUI("#backHome");
            await FindLive("https://live.douyin.com/6789",1);
            var future=DateTime.Now.AddSeconds(75);
            var target=new DateTime(future.Year,future.Month,future.Day,future.Hour,future.Minute,0);
            string clock=target.ToString("HH':'mm");
            await SetLiveField("until","clock");
            await SetLiveField("clock",clock);
            await ClickUI("#liveStart");
            await Wait("clock started","liveUI.state.running===1 && document.querySelector('.liveTask:last-child').dataset.phase==='recording'");
            await ClickUI("#resultsManager");
            await Wait("clock stopped","document.querySelector('.liveTask:last-child').dataset.phase==='done' && document.querySelector('.liveTask:last-child .liveMessage').textContent.includes('停止时间')",86);
            var delay=(DateTime.Now-target).TotalSeconds;
            Log("Clock stop confirmed after "+delay.ToString("F2")+"s");
            if(delay<0 || delay>10 || liveBusy) throw new Exception("Incorrect wall clock stop");
        }

        private async Task TestRecording()
        {
            await Wait("four shortcuts and live tab","editing() && !$('homeLive') && $('liveTab') && document.querySelectorAll('.shortcuts button').length===4");
            await Script("saveOption('theme','dark');setDouyinAccess(false);saveOptions({...VideoBatch.mediaConfig(),repeatPolicy:'ask'})");
            await Snapshot("16-home");
            await ClickUI("#manager");
            await ClickUI("#liveTab");
            await Wait("empty recording pane","liveUI.active() && !$('liveEmpty').hidden");
            await ClickUI("#liveSearch");
            await Script("$('links').value='https://v.douyin.com/Ordinary/';preview()");
            await ClickUI("#start");
            await Wait("a short code resolving to a work still requires opt-in","$('confirm').open && model.confirm.type==='douyin' && !prefs.douyinAccess");
            await ClickUI("#keep");
            await ClickUI("#edit");
            await FindLive("https://b23.tv/room6\nhttps://live.bilibili.com/h5/321?share=discard\nhttps://www.douyin.com/follow/live/321?anchor_id=456\nhttps://v.douyin.com/Room/\nhttps://webcast.amemv.com/douyin/webcast/reflow/9876543210123456789?from=discard\nhttps://live.douyin.com/321?from=discard\nhttps://live.douyin.com/999\nhttps://live.douyin.com/222\n"+testServer+"/one.mp4",4);
            await Wait("follow link uses the room number, not the anchor", "model.catalog.items[1]?.source==='抖音' && model.catalog.items[1].liveID==='321' && model.catalog.items[1].liveQualities.length===2");
            await Wait("same room deduplicated but platforms distinct","model.catalog.items.length===5 && document.querySelectorAll('.liveResult .pick:disabled').length===2");
            await ClickUI(".liveResult .rowToggle");
            await ClickUI(".liveResult .liveBrowse");
            await Wait("per room directory","!model.pending && document.querySelector('.livePath').textContent.endsWith('录制位置') && !model.home.folder.endsWith('录制位置')");
            await SetLiveField("segment","60");
            await ClickUI("#all");
            await Wait("separate video and recording selections","model.catalog.selected.size===1 && liveUI.state.selected.size===2 && !$('liveStart').disabled");
            await DownloadSelection();
            // The full suite has already saved one.mp4 in the shared fixture profile.
            await Wait("ordinary selection reaches the queue or duplicate review","$('repeatDialog').open || model.view==='transfers'");
            if(await Script("$('repeatDialog').open")=="true")await ClickUI("#downloadAgain");
            await Wait("ordinary download keeps live drafts","model.state.status==='done' && liveUI.state.selected.size===2 && model.catalog && !model.catalog.selected.size",35);
            await ClickUI("#backHome");
            await Wait("live settings retained","document.querySelector('.livePath').textContent.endsWith('录制位置') && document.querySelector('[data-field=segment]').value==='60'");
            await Snapshot("16-live-settings");
            await Script(@"for(const el of document.querySelectorAll('.liveResult [data-field=segment]')){
                el.add(new Option('2 秒','2'));el.value='2';el.dispatchEvent(new Event('change',{bubbles:true}));
            }");
            await ClickUI("#liveStart");
            await Wait("both started, browser disabled","!model.pending && !prefs.douyinAccess && document.querySelectorAll('.liveTask[data-phase=recording]').length===2 && liveUI.state.running===2",20);
            if(douyin!=null || !liveBusy)throw new Exception("Unexpected browser or missing close guard");
            await ClickUI("#resultsManager");
            await Wait("live manager visible","liveUI.active() && !$('liveJobs').hidden");
            await Script(@"window.liveArtwork=()=>[...document.querySelectorAll('.liveTask')].every((el,i)=>{
                const poster=el.querySelector('.livePoster img.loaded'),face=el.querySelector('.liveAvatar img.loaded');
                return poster && face && poster.src!==face.src && el.querySelector('.liveAuthor').textContent===(i?'主播':'江畔摄影') &&
                    el.querySelector('h3').textContent===(i?'灯光秀':'城市风光 · 江畔日落');
            })");
            await Wait("distinct covers and portraits for both direct links","liveArtwork()");
            await Snapshot("16-live-recording");
            await Wait("first source disconnects independently","document.querySelector('.liveTask').dataset.phase==='reconnecting' && document.querySelector('.liveTask:last-child').dataset.phase==='recording'",12);
            await Wait("fresh stream reconnected","document.querySelector('.liveTask').dataset.phase==='recording' && document.querySelector('.liveTask:last-child .liveStats').textContent.includes('段已保存')",12);
            await Task.Delay(3500);
            await Snapshot("16-live-progress");
            await ClickUI(".liveTask .liveStop");
            await Wait("manual stop keeps other task active","document.querySelector('.liveTask').dataset.phase==='done' && liveUI.state.running===1");
            if(!liveBusy||CanExit())throw new Exception("Another recording must still inhibit exit");
            await Wait("aggregate exit prompt","$('confirm').open && $('confirmText').textContent.includes('1 场')");
            await ClickUI("#keep");
            await ClickUI(".liveTask:last-child .liveStop");
            await Wait("both recordings saved","document.querySelectorAll('.liveTask[data-phase=done]').length===2 && !liveUI.state.running");
            await Wait("direct link artwork survives reconnect and stop","liveArtwork()");
            if(liveBusy)throw new Exception("Close guard remained after saving");
            await Script("$('historyQuery').value='stale query';$('historyFrom').value='2099-01-01'");
            await ClickUI("#liveHistory");
            await Wait("records contain both platforms", @"$('historyRows').children.length>=6 &&
              Array.from($('historyRows').children).every(row=>row.entry.type==='live' && row.entry.state==='saved' && row.entry.number==='321') &&
              new Set(Array.from($('historyRows').children,row=>row.entry.platform)).size===2");
            await Snapshot("16-live-history");
            string saved=File.ReadAllText(Path.Combine(Program.Profile,"DSH-Go","VideoBatchDesktop","history.json"));
            if(saved.Contains("from=discard")||saved.Contains("fixture-secret")||saved.Contains("douyincdn")||saved.Contains("bilivideo.com")||saved.Contains("anchor_id")||saved.Contains("jomodns"))throw new Exception("Private URLs persisted");
            await Script("window.requestedRoom=$('historyRows').firstElementChild.entry.platform");
            await HistoryCommand("Replay");
            await SwitchEditedSearch();
            await Wait("history rechecks the right platform without starting a recording",
                "model.catalog?.items.length===1 && model.catalog.items[0].source===window.requestedRoom && model.catalog.items[0].liveID==='321' && !liveUI.state.running && !document.querySelector('.liveFields').hidden");
            await ClickUI("#edit");
            await FindLive("https://live.douyin.com/555\nhttps://live.bilibili.com/321\n"+testServer+"/one.mp4",2);
            await ClickUI("#all");
            await ClickUI("#liveStart");
            await Wait("offline at launch disables the stale room and leaves the video selected",
                "model.catalog.items[0].liveState==='offline' && document.querySelector('.liveResult .pick').disabled && model.catalog.selected.has(3) && !liveUI.state.selected.size && liveUI.state.running===1");
            await Wait("the other room still records", "Array.from(liveUI.state.jobs.values()).some(s=>s.phase==='recording' && s.livePlatform==='bilibili' && s.elapsed>=3 && s.bytes>50000)",15);
            await ClickUI("#resultsManager");
            await ClickUI(".liveTask[data-phase=recording] .liveStop");
            await Wait("the good stream saves after another room failed", "liveUI.state.running===0 && document.querySelectorAll('.liveTask[data-phase=done]').length===3 && document.querySelectorAll('.liveTask[data-phase=failed]').length===1");
            await ClickUI("#backHome");
            if(Environment.GetEnvironmentVariable("YQ_LIVE_STRESS")=="1") await TestManyRecordings();
            if (await Script("!!model.catalog")=="true") await ClickUI("#edit");
            await Wait("ready to import a followed room","editing() && !model.pending");
            await Script("window.previousLiveResults=model.catalog");
            await ClickUI("#clear");
            await ClickUI("#homeDouyin");
            await ClickUI("#accept");
            var browser=await VisibleDouyinWindow();
            await browser.View.CoreWebView2.ExecuteScriptAsync(@"history.replaceState(null,'','/follow/live/321?anchor_id=4321')");
            for(int i=0;i<30 && !browser.Matches("321","live");i++) await Task.Delay(50);
            if(!browser.Matches("321","live")) throw new Exception("Followed room not recognized");
            // The local fixture changes rooms while the last overlay is being read.
            await browser.View.CoreWebView2.ExecuteScriptAsync(@"document.querySelectorAll=function(selector) {
                if(selector.includes('[data-e2e=""live-end""]')) {
                    delete document.querySelectorAll;
                    history.replaceState(null,'','/root/live/765');
                }
                return Document.prototype.querySelectorAll.call(this,selector);
            }");
            await ClickUI("#dyWebLive");
            await Wait("switch during lookup explains the change without importing a stale room",
                "dyTabs.active && model.catalog===previousLiveResults && !liveUI.state.running && $('dyNotice').innerText.includes('直播间已切换') && !$('dyWebLive').disabled");
            await browser.View.CoreWebView2.ExecuteScriptAsync(@"history.replaceState(null,'','/root/live/765?anchor_id=4321');
                document.querySelector('video').setAttribute('data-allow-record','false');
                document.body.insertAdjacentHTML('beforeend','<div role=dialog style=""width:300px;height:50px"">禁止录屏，发送弹幕请先登录</div>')");
            for(int i=0;i<30 && !browser.Matches("765","live");i++) await Task.Delay(50);
            await ClickUI("#dyWebLive");
            await SwitchEditedSearch();
            await Wait("recommended room replaces old followed room without starting recording",
                "model.catalog?.phase==='results' && model.catalog.items.length===1 && model.catalog.items[0].liveID==='765' && !liveUI.state.running");
            await Wait("one recommended room is selected with recording settings open",
                "liveUI.state.selected.size===1 && !document.querySelector('.liveFields').hidden && !$('liveStart').disabled");
            await Snapshot("16-douyin-follow-live");
            await Script("setDouyinAccess(false)");
            await ClickUI("#liveStart");
            await Wait("direct recording from an imported room with the record menu disabled",
                "liveUI.state.running===1 && Array.from(liveUI.state.jobs.values()).some(j=>j.liveID==='765' && j.phase==='recording')",20);
            await ClickUI("#resultsManager");
            await Wait("this Douyin broadcast rechecks the same session after disconnection",
                "Array.from(liveUI.state.jobs.values()).some(j=>j.liveID==='765' && j.phase==='reconnecting')",15);
            await Wait("new segment receives media without a record action on the web page",
                "Array.from(liveUI.state.jobs.values()).some(j=>j.liveID==='765' && j.phase==='recording' && j.completed===1 && j.elapsed>=7)",18);
            await ClickUI(".liveTask[data-phase=recording] .liveStop");
            await Wait("both segments saved for the imported Douyin room",
                "!liveUI.state.running && Array.from(liveUI.state.jobs.values()).some(j=>j.liveID==='765' && j.phase==='done' && j.completed===2)",25);
            await Script("document.querySelector('.liveTask:last-child').scrollIntoView({block:'end',behavior:'instant'})");
            await Wait("the reconnected room shows both saved segments on screen", @"(()=>{
                const card=document.querySelector('.liveTask:last-child'), box=card.getBoundingClientRect();
                const list=$('liveJobs').getBoundingClientRect();
                return card.querySelector('.liveOrigin').textContent.includes('房间 765') &&
                    card.querySelector('.liveStats').textContent.includes('2 段已保存') &&
                    box.top>=Math.max(0,list.top)-1 && box.bottom<=Math.min(innerHeight,list.bottom)+1;
            })()");
            await Snapshot("16-douyin-reconnected");
            await ClickUI("#backHome");
        }

        private async Task TestManyRecordings()
        {
            await ClickUI("#edit");
            var links=new System.Collections.Generic.List<string>();
            for(int id=600;id<=611;id++)links.Add("https://live.douyin.com/"+id);
            await FindLive(String.Join("\n",links),12);
            await ClickUI("#all");
            await ClickUI("#liveStart");
            await Wait("twelve live jobs started without any players","liveUI.state.running===12 && document.querySelectorAll('.liveTask[data-phase=recording]').length===12",25);
            if(douyin!=null || !liveBusy)throw new Exception("Unexpected web browser or missing exit guard");
            await ClickUI("#resultsManager");
            await Wait("all twelve sources are receiving media",
                "Array.from(liveUI.state.jobs.values()).filter(s=>s.phase==='recording' && s.elapsed>=4 && s.bytes>50000).length===12",20);
            await Script("for(const stop of document.querySelectorAll('.liveTask[data-phase=recording] .liveStop'))stop.click()");
            await Wait("all twelve files saved independently",
                "Array.from(liveUI.state.jobs.values()).filter(s=>+s.liveID>=600 && s.phase==='done' && s.completed===1).length===12 && !liveUI.state.running",35);
            if(liveBusy)throw new Exception("Busy after saving twelve recordings");
            await ClickUI("#backHome");
        }
    }
}
#endif
