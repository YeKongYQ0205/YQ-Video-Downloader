using System;
using System.IO;
using System.Text;
using System.Threading.Tasks;
using System.Windows.Forms;
using Microsoft.Web.WebView2.Core;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private static bool fixtureLogin = Environment.GetEnvironmentVariable("YQ_TEST_PHASE") == "space-restart" ||
            Environment.GetEnvironmentVariable("YQ_TEST_PHASE") == "space-migrate";
        private static int fixturePlays;
        internal static bool LiveBili;

        private int livePolls;
        private int qrFixtureCode = 86101;
        private int qrCalls;
        private CoreWebView2WebResourceResponse QrFixture(CoreWebView2Environment env, string route)
        {
            qrCalls++;
            const string key = "localtest0123456789abcdef01234567";
            string data = "{\"code\":-1}";
            if (route == "generate")
            {
                var url = "https://account.bilibili.com/h5/account-h5/auth/scan-web?navhide=1&callback=return&qrcode_key=" + key + "&from=web";
                data = json.Serialize(new { code = 0, data = new { url, qrcode_key = key } });
            }
            if (route == "poll?qrcode_key=" + key)
            {
                if (qrFixtureCode == 0) fixtureLogin = true;
                data = json.Serialize(new { code = 0, data = new { code = qrFixtureCode, refresh_token = "test-private" } });
            }
            return env.CreateWebResourceResponse(new MemoryStream(Encoding.UTF8.GetBytes(data)), 200, "OK",
                "Content-Type: application/json\r\nCache-Control: no-store");
        }

        // Opt-in, no screenshots and no account input. The second poll can
        // only start after the first has returned a recognized status.
        private async Task TestLiveQr()
        {
            await ClickUI("#account");
            await Wait("public login endpoint supplied a QR", "model.login?.phase==='ready' && $('qrCode').width>0", 22);
            for (int i = 0; i < 150 && livePolls < 2; i++) await Task.Delay(100);
            if (livePolls < 2 || await Script("model.login?.phase") != "\"ready\"")
                throw new Exception("Public QR poll was not accepted");
            await ClickUI("#backLogin");
            await Wait("cancel live QR", "!model.login && editing() && !prefs.biliSession");
            Log("OK  passport accepted the anonymous QR request and poll");
        }

        // Exercise real WebView2 cookie sharing with an inert .test marker.
        // This never queries cookies for a real site or runs in live tests.
        private const string MarkerHost = "session-check.example.test";
        private void MarkTestProfile()
        {
            var manager = qrView.CoreWebView2.CookieManager;
            var marker = manager.CreateCookie("test_profile", "1", MarkerHost, "/");
            marker.IsSecure = marker.IsHttpOnly = true;
            marker.Expires = DateTime.UtcNow.AddMinutes(10);
            manager.AddOrUpdateCookie(marker);
        }

        private async Task CheckTestProfile(bool marked)
        {
            bool found = false;
            foreach (Control control in Controls)
            {
                var browser = control as Microsoft.Web.WebView2.WinForms.WebView2;
                if (browser == null || browser == qrView || browser.IsDisposed) continue;
                var cookies = await browser.CoreWebView2.CookieManager.GetCookiesAsync("https://" + MarkerHost + "/");
                bool account = browser != web;
                if (cookies.Exists(c => c.Name == "test_profile") != (account && marked))
                    throw new Exception("Incorrect session isolation or persistence");
                if (account) found = true;
            }
            if (!found) throw new Exception("Missing account view");
            Log(marked ? "OK  login and playback share only the isolated profile" : "OK  sign-out cleared the test profile marker");
        }

        private async Task TestQrPage()
        {
            await Script(@"window.loginLeak=false;
                bridge.addEventListener('message',e=>{if(/test-private|localtest0123|qrcode_key/.test(JSON.stringify(e.data))) loginLeak=true;});
                addText('https://example.test/draft')");
            int forms = Application.OpenForms.Count;
            qrFixtureCode = 86038;
            await ClickUI("#account");
            await Wait("QR drawn in the main window", @"model.login?.phase==='ready' && $('main').hidden && $('side').hidden &&
                !$('login').hidden && $('qrCode').width>0 && !$('qrCode').hidden && $('statusBar').hidden &&
                !document.querySelector('#login input,#login iframe') && document.querySelector('.loginBanner img').naturalWidth>0");
            if (Application.OpenForms.Count != forms || qrView == null || qrView.Visible || qrView.CoreWebView2.Settings.AreHostObjectsAllowed)
                throw new Exception("Login must not open another window or expose host objects");
            await Snapshot("01-login");
            await Wait("expired QR cleared", "model.login?.phase==='expired' && !$('qrRetry').hidden && $('qrCode').width===0");
            await Snapshot("01-expired");
            qrFixtureCode = 86101;
            await ClickUI("#qrRetry");
            await Wait("fresh QR after explicit refresh", "model.login?.phase==='ready' && !loginLeak && $('qrRetry').hidden");
            string oldTheme = await Script("prefs.theme");
            await Script("saveOption('theme','light')");
            await Wait("QR artwork fits light theme", @"document.documentElement.dataset.theme==='light' &&
                $('login').scrollHeight<=$('login').clientHeight+1 && $('login').scrollWidth<=$('login').clientWidth+1");
            await Snapshot("01-login-light");
            await Script("saveOption('theme'," + oldTheme + ")");
            var big = Size;
            Size = MinimumSize;
            await Task.Delay(430);
            await Wait("QR and artwork fit the minimum window", @"$('login').scrollHeight<=$('login').clientHeight+1 &&
                $('qrCode').clientWidth>=140 && $('qrPrompt').getBoundingClientRect().bottom<=innerHeight");
            await Snapshot("02-small-login");
            await Script("document.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}))");
            await Wait("escape cancels QR and keeps draft", "!model.login && editing() && !prefs.biliSession && $('links').value==='https://example.test/draft'");
            await Task.Delay(140);
            if (qrView != null || bili != null) throw new Exception("QR view or temporary session survived cancellation");
            int calls = qrCalls;
            Size = big;
            await Task.Delay(400);
            await ClickUI("#clear");
            await Task.Delay(1600);
            if (calls != qrCalls) throw new Exception("Closed QR still polled passport");
            Log("OK  no QR requests after cancellation");
        }

        internal static CoreWebView2WebResourceResponse BiliFixture(CoreWebView2Environment env, string path, string referer)
        {
            if (uploadsLimited && path.StartsWith("/x/space/wbi/arc/"))
                return env.CreateWebResourceResponse(null,429,"Too Many Requests","");
            string data = "{\"code\":-1}";
            if (path == "/x/web-interface/nav")
                data = fixtureLogin ? SpaceNav : "{\"code\":0,\"data\":{\"isLogin\":false}}";
            else if (IsSpaceFixture(path)) data = SpaceFixture(path,referer);
            else if (fixtureLogin && referer == "https://www.bilibili.com/")
            {
                fixturePlays++;
                if (path == "/x/player/wbi/v2?bvid=BV1GJ411x7h7&cid=22")
                    data = @"{""code"":0,""data"":{""cid"":22,""subtitle"":{""subtitles"":[
                        {""lan"":""zh-Hans"",""subtitle_url"":""//i0.hdslb.com/fixture.json"",""extra"":""private-field""},
                        {""lan"":""en"",""subtitle_url"":""https://i0.hdslb.com.example.test/blocked""}]}}}";
                if (path.EndsWith("ep_id=990001"))
                    data = "{\"code\":0,\"result\":{\"play_check\":{\"play_detail\":\"PLAY_PREVIEW\"}}}";
                if (path.EndsWith("ep_id=990002"))
                    data = @"{""code"":0,""result"":{""video_info"":{""timelength"":120000,""dash"":{
                        ""audio"":[{""id"":30216,""codecs"":""mp4a"",""bandwidth"":64000,""base_url"":""https://fixture.bilivideo.com/audio64""},
                            {""id"":30280,""codecs"":""mp4a"",""bandwidth"":192000,""base_url"":""https://fixture.bilivideo.com/audio""}],
                        ""video"":[{""id"":80,""width"":1920,""height"":1080,""codecid"":7,""codecs"":""avc1"",
                            ""bandwidth"":4000000,""base_url"":""https://fixture.bilivideo.com/video""},
                            {""id"":64,""width"":1280,""height"":720,""codecid"":7,""codecs"":""avc1"",
                            ""bandwidth"":1600000,""base_url"":""https://fixture.bilivideo.com/low""}]}}}}";
                if (path.EndsWith("ep_id=990003"))
                    data = "{\"code\":0,\"result\":{\"video_info\":{\"is_drm\":true}}}";
            }
            return env.CreateWebResourceResponse(new MemoryStream(Encoding.UTF8.GetBytes(data)), 200, "OK",
                "Content-Type: application/json\r\nCache-Control: no-store");
        }

        private async Task TestBiliSession()
        {
            await Wait("account disabled by default", "!prefs.biliSession && model.biliAccess==='public'");
            await TestQrPage();
            // Exercise a long, chunked list separately from the three-episode
            // fixture, so the requested episode starts outside the viewport.
            await Script(@"for (const start of [0,24]) receive({status:'catalog',id:'scroll',phase:'searching',
                items:Array.from({length:24},(_,i)=>({link:start+i+1,status:'pending',preselected:start+i===35}))});
                $('toolbarSettings').click();
                receive({status:'catalog',id:'scroll',phase:'results',total:48})");
            await Wait("wait for settings before revealing episode", "model.side && model.reveal===36");
            await ClickUI("#closeSide");
            await Wait("requested episode scrolled into view", @"(()=>{const list=$('videos'), target=list.children[35];
                return list.scrollTop>0 && target.querySelector('.pick').checked &&
                    target.getBoundingClientRect().top>=list.getBoundingClientRect().top &&
                    target.getBoundingClientRect().bottom<=list.getBoundingClientRect().bottom})()");
            await ClickUI("#toolbarSettings");
            await ClickUI("#closeSide");
            await Wait("settings preserve episode and scroll", "$('videos').scrollTop>0 && $('videos').children[35].querySelector('.pick').checked");
            await Script("receive({status:'catalog',id:'scroll',phase:'closed'})");
            await Script("window.leakedPlayback=false;bridge.addEventListener('message',e=>{if(e.data.status==='bili'||JSON.stringify(e.data).includes('fixture.bilivideo.com')) leakedPlayback=true;})");
            await Script("addText('https://www.bilibili.com/bangumi/play/ss990000\\nhttps://www.bilibili.com/bangumi/play/ep990002')");
            await ClickUI("#start");
            await Wait("season merged with selected episode", "model.catalog?.phase==='results' && model.catalog.items.length===3 && model.catalog.selected.size===1 && model.catalog.selected.has(2)");
            await Wait("season metadata delivered once to the main view", @"$('collectionTitle').innerText==='海岸来信' &&
                $('collectionIntro').innerText.includes('故乡') && $('videos').children[1].querySelector('.index').innerText==='02' &&
                $('videos').children[1].querySelector('.title').innerText==='正片' && !$('videos').innerText.includes('www.bilibili.com')");
            await ClickUI("#resolve");
            await Wait("only the checked episode was resolved as guest", @"model.catalog?.phase==='resolved' &&
                model.catalog.total===1 && model.catalog.completed===1 && model.catalog.items[1].height===720 &&
                model.catalog.items[1].biliAccess==='public' && model.catalog.items[0].status==='pending' &&
                model.catalog.items[2].status==='pending' && document.querySelectorAll('#videos [data-state=pending]').length===2");
            await Snapshot("01-selected-episode");
            if (bili != null || fixturePlays != 0) throw new Exception("Guest mode used the account view");
            await ClickUI("#toolbarSettings");
            await ClickUI("#accountTab");
            await ClickUI("#biliSession");
            await Wait("independent account profile", "model.biliAccess==='guest' && !$('biliLogin').hidden");
            await Snapshot("01-account-guest");
            qrFixtureCode = 86090;
            await ClickUI("#biliLogin");
            await Wait("scanned QR awaits phone confirmation", "model.login?.phase==='scanned' && $('qrCode').hidden && !loginLeak");
            MarkTestProfile();
            await Snapshot("01-scanned");
            qrFixtureCode = 0;
            await Wait("mock login and refresh", "!model.login && model.side && model.biliAccess==='login' && !loginLeak && $('biliSummary').textContent.includes('重新解析')");
            await Wait("settings displays the portrait without a space shortcut",
                "$('accountPortrait').classList.contains('pictured') && !$('accountPortrait').matches('a,button,[role=button],[tabindex]')");
            await CheckTestProfile(true);
            if (await Script("model.side") == "true") await ClickUI("#closeSide");
            await Wait("results shows only the user portrait", "model.view==='results' && $('accountLabel').hidden && $('accountFace').classList.contains('pictured')");
            await ClickUI("#account");
            await Wait("results opens personal space", "space.visible && document.querySelector('.spaceStats')");
            await ClickUI("#spaceBack");
            await Wait("return to results keeps earlier selection", "!space.visible && model.catalog.selected.has(2) && model.view==='results'");
            await ClickUI("#all");
            await ClickUI("#resolve");
            await Wait("recheck playback after login", "model.catalog?.phase==='resolved' && model.catalog.items[1].height===1080 && model.catalog.items[1].options.length===2 && model.catalog.items[1].biliAccess==='login'");
            await Wait("preview and DRM blocked", "model.catalog.items[0].status==='preview' && model.catalog.items[2].status==='protected' && model.catalog.items[2].message.includes('受保护') && document.querySelectorAll('#videos .pick:disabled').length===2 && model.catalog.selected.size===1 && model.catalog.selected.has(2) && !$('biliSummary').hidden && !window.leakedPlayback");
            await Wait("overview survives resolving with access restrictions", @"$('collectionTitle').innerText==='海岸来信' &&
                $('biliBrief').innerText.includes('仅可试看') && $('biliBrief').innerText.includes('受保护') && !$('biliSummary').open");
            if (fixturePlays != 3) throw new Exception("Missing private requests");
            await Wait("account tracks start at the highest audio rate", @"(()=>{
                const menu=$('videos').children[1].querySelector('.audioTrack select');
                return menu.options.length===2 && menu.value==='1' && menu.selectedOptions[0].textContent==='AAC 192 kbps';
            })()");
            await Snapshot("01-bili");
            await Script(@"(()=>{const menu=$('videos').children[1].querySelector('.audioTrack select');
                menu.value='2'; menu.dispatchEvent(new Event('change',{bubbles:true}));})()");
            await Wait("account track choice reaches the download request", @"model.catalog.submission(prefs).request.audioTracks[2]===2 &&
                $('videos').children[1].querySelector('.audioTrack .selectedFormat').innerText==='AAC 64 kbps' && !window.leakedPlayback");
            await ClickUI("#resolve");
            await Wait("rechecking the selected episode preserves its manual audio choice", @"model.catalog.phase==='resolved' && model.catalog.total===1 &&
                model.catalog.items[0].status==='preview' && model.catalog.items[2].status==='protected' &&
                model.catalog.submission(prefs).request.audioTracks[2]===2 && !window.leakedPlayback &&
                $('videos').children[1].querySelector('.audioTrack .selectedFormat').innerText==='AAC 64 kbps'");
            if (fixturePlays != 4) throw new Exception("Unexpected playback requests for unselected episodes");
            var result = await bili.Request(new { ep = 990002, download = true });
            if (!json.Serialize(result).Contains("fixture.bilivideo.com/video") || fixturePlays != 5)
                throw new Exception("Missing fresh download URL");
            string audioOnly = json.Serialize(await bili.Request(new { ep = 990002, download = true, audioOnly = true }));
            if (!audioOnly.Contains("fixture.bilivideo.com/audio") || audioOnly.Contains("fixture.bilivideo.com/video") ||
                audioOnly.Contains("fixture.bilivideo.com/low") || fixturePlays != 6)
                throw new Exception("Audio-only query exposed video URLs");
            string subtitles = json.Serialize(await bili.Request(new { bvid = "BV1GJ411x7h7", cid = 22, subtitles = true }));
            if (!subtitles.Contains("https://i0.hdslb.com/fixture.json") || !subtitles.Contains("zh-hans") ||
                subtitles.Contains("private-field") || subtitles.Contains("blocked") || fixturePlays != 7)
                throw new Exception("Subtitle route or metadata filter failed");
            Log("OK  private audio track and trusted subtitle metadata");
            await ClickUI("#edit");
            await Wait("leave season", "model.screen==='compose'");
            await ClickUI("#account");
            await Wait("avatar opens personal space", "space.visible && !model.side && !$('spaceLogout').hidden && document.querySelector('.spaceStats')");
            await Snapshot("01-account");
            await ClickUI("#spaceBack");
            await ClickUI("#settings");
            await ClickUI("#accountTab");
            await ClickUI("#biliSession");
            await Wait("return to public playback", "model.biliAccess==='public' && !$('biliLogin').hidden");
            await ClickUI("#biliSession");
            await Wait("re-enable saved session", "model.biliAccess==='login' && !$('biliLogout').hidden");
            await CheckTestProfile(true);
            await ClickUI("#biliLogout");
            await ClickUI("#keep");
            await Wait("cancel sign-out", "model.biliAccess==='login' && !$('confirm').open");
            await ClickUI("#biliLogout");
            fixtureLogin = false;
            await ClickUI("#accept");
            await Wait("sign out of desktop profile", "model.biliAccess==='guest' && !model.loggingOut && !loginLeak");
            await CheckTestProfile(false);
            await ClickUI("#biliSession");
            await Wait("return to guest", "model.biliAccess==='public'");
            await ClickUI("#closeSide");
            await ClickUI("#clear");
            // The common home shortcut starts without an existing account
            // view. Verify the handoff even when the QR is its only owner.
            await Script("addText('https://example.test/home-draft')");
            qrFixtureCode = 86101;
            await ClickUI("#account");
            await Wait("home can sign in with account switch off", "model.login?.phase==='ready' && !prefs.biliSession");
            if (bili != null) throw new Exception("Account view started before confirmation");
            MarkTestProfile();
            qrFixtureCode = 0;
            await Wait("home restores draft after confirmation", @"editing() && prefs.biliSession && model.biliAccess==='login'
                && $('links').value==='https://example.test/home-draft' && !loginLeak");
            await CheckTestProfile(true);
            await ClickUI("#account");
            await ClickUI("#spaceLogout");
            fixtureLogin = false;
            await ClickUI("#accept");
            await Wait("home session signed out", "model.biliAccess==='guest' && !model.loggingOut");
            await Wait("sign-out drops prior space and both portraits", @"!space.visible && !$('accountLabel').hidden &&
                !$('accountFace').querySelector('img') && !$('accountPortrait').querySelector('img') && !$('spaceScroll').childElementCount");
            await CheckTestProfile(false);
            await ClickUI("#settings");
            await ClickUI("#accountTab");
            await ClickUI("#biliSession");
            await Wait("home again in guest mode", "model.biliAccess==='public'");
            await ClickUI("#closeSide");
            await ClickUI("#clear");
            if (Environment.GetEnvironmentVariable("YQ_BILI_WEB_LIVE") == "1") await TestBiliPublicWeb();
        }

        // Optional smoke test through the release WebView network path. The
        // isolated UI profile has no actual login, and never requests media.
        private async Task TestBiliPublicWeb()
        {
            LiveBili = true;
            try
            {
                using (var account = new BiliSession(this))
                {
                    var access = await account.Request(null);
                    if (!object.Equals(access["access"], "guest")) throw new Exception("Guest status unavailable");
                    var full = await account.Request(new { ep = 34489 });
                    var trial = await account.Request(new { ep = 34500 });
                    var part = await account.Request(new { bvid = "BV1GJ411x7h7", cid = 137649199 });
                    if (!full.ContainsKey("info") || !trial.ContainsKey("preview") || !part.ContainsKey("info"))
                        throw new Exception("Unexpected public WebView playback response");
                    Log("OK  public WebView guest, episode, trial and BV part");
                }
            }
            finally { LiveBili = false; }
        }
    }
}
