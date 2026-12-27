#if UITEST
using System.Drawing;
using System.IO;
using System.Text;
using System.Threading.Tasks;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        // Use the same offline artwork in landscape and portrait crops. The
        // resource only exists in these tests, never in a packaged application.
        private void TestCovers()
        {
            var core = web.CoreWebView2;
            core.WebResourceRequested += (sender,args) =>
            {
                bool poster = args.Request.Uri == Origin + "poster.svg";
                if (!poster && args.Request.Uri != Origin + "coast.svg") return;
                string svg = @"<svg xmlns='http://www.w3.org/2000/svg' width='320' height='180' viewBox='0 0 320 180'>
                  <defs><linearGradient id='sky' x2='0' y2='1'>
                    <stop stop-color='#45518c'/><stop offset='.42' stop-color='#ef9b98'/><stop offset='.61' stop-color='#ffd6a6'/>
                    <stop offset='.62' stop-color='#9191b9'/><stop offset='1' stop-color='#2a5175'/></linearGradient></defs>
                  <path fill='url(#sky)' d='M0 0h320v180H0z'/><circle cx='132' cy='82' r='22' fill='#fff2c4'/>
                  <path fill='#ffced0' opacity='.6' d='M15 49l95 -5 47 3zM199 29l86 -5 21 4zM8 66l50 -4 75 3z'/>
                  <path fill='#887695' d='M0 70l20 6 24 -3 21 11 12 -1 37 22 50 6H0zM320 64l-55 27 -20 -2 -30 18 -60 4h165z'/>
                  <path fill='#4e537c' d='M0 80l37 9 8 9 38 3 21 10H0zM320 86l-69 13 -15 9 -35 4h119z'/>
                  <path fill='#ffd3b0' d='M103 113h57l-49 3 24 1 -18 2 38 2 -29 2 16 4 -42 -2 20 -3 -6 -2 5 -3zM104 131h39l-11 2zM112 139h25l-16 2z'/>
                  <path fill='#263857' d='M320 99l-51 8 -19 10 -38 -1 -21 7 -36 -1 -23 11 -34 5 -50 24 -48 -2v20h320z'/>
                  <path fill='#ffe1be' d='M178 74h12l6 49h-25z'/><path fill='#b36174' d='M186 74h4l6 49h-7z'/>
                  <path fill='#323357' d='M174 74h20v4h-20zM174 62l10 -8 10 8zM177 62h14v12h-14zM182 110h4v13h-4zM181 86h3v5h-3z'/>
                  <path fill='#ffec98' d='M179 63h10v9h-10z'/><path fill='#344165' d='M174 95h19l1 7h-21z'/>
                  <path fill='#182744' d='M320 127l-41 5 -31 11 -23 13 -70 6 -55 18h220zM0 124l28 5 43 19 66 26 17 6H0z'/>
                  <path stroke='#394363' fill='none' stroke-width='2' d='M118 42q6 0 9 4q3 -6 10 -6M140 33q5 0 7 3q2 -5 9 -5'/>
                </svg>";
                if (poster) svg = svg.Replace("width='320'", "width='135'").Replace("0 0 320 180", "95 0 135 180");
                args.Response = core.Environment.CreateWebResourceResponse(new MemoryStream(Encoding.UTF8.GetBytes(svg)),
                    200, "OK", "Content-Type: image/svg+xml\r\nCache-Control: no-store");
            };
        }

        // Click inside this isolated WebView only, so the real picker opens
        // with a user gesture. No global mouse or keyboard input.
        private async Task OpenPicker(string selector, string capture, bool chooseNext = false)
        {
            string node = "document.querySelector("+json.Serialize(selector)+")";
            string rect = await Script("(()=>{const el="+node+";el.scrollIntoView({block:'nearest'});const r=el.getBoundingClientRect();return [r.x+r.width/2,r.y+r.height/2]})()");
            var point = json.Deserialize<double[]>(rect);
            foreach (string type in new[] { "mousePressed","mouseReleased" })
                await web.CoreWebView2.CallDevToolsProtocolMethodAsync("Input.dispatchMouseEvent",
                    json.Serialize(new { type, x=point[0], y=point[1], button="left", clickCount=1 }));
            await Wait("themed picker opens "+selector, node+".matches(':open') && getComputedStyle("+node+").appearance==='base-select'",3);
            await Snapshot(capture);
            foreach (string key in chooseNext ? new[] { "ArrowDown", "Enter" } : new[] { "Escape" })
            {
                foreach (string type in new[] { "rawKeyDown", "keyUp" })
                    await web.CoreWebView2.CallDevToolsProtocolMethodAsync("Input.dispatchKeyEvent",
                        json.Serialize(new { type, key, code=key, windowsVirtualKeyCode=key=="Escape" ? 27 : key=="Enter" ? 13 : 40 }));
            }
            await Wait("picker closes without leaving page "+selector, "!document.querySelector('select:open')",3);
        }

        private void CaptureTrayMenu(string name)
        {
            trayMenu.Show(PointToScreen(new Point(30,30)));
            try
            {
                trayMenu.Items[0].Select();
                if (!trayMenu.Visible || trayMenu.Items[0].Width < 110*DeviceDpi/96 ||
                    trayMenu.Items[0].Height < 28*DeviceDpi/96 || trayMenu.Items[2].Bounds.Bottom>trayMenu.Height)
                    throw new System.Exception("Tray menu is clipped or too small: " + trayMenu.Size);
                using (var image=new Bitmap(trayMenu.Width,trayMenu.Height))
                {
                    trayMenu.DrawToBitmap(image,trayMenu.ClientRectangle);
                    image.Save(Path.Combine(Program.Profile,name+".png"),System.Drawing.Imaging.ImageFormat.Png);
                }
                Log("OK  themed "+name+" "+trayMenu.Size+" at "+trayMenu.DeviceDpi+" dpi");
            }
            finally { trayMenu.Close(); }
        }

        private async Task OpenResultMedia()
        {
            await ClickUI("#toolbarSettings");
            await ClickUI("#mediaTab");
        }

        private async Task TestImmediateSettings()
        {
            await Wait("settings starts on the home screen", "editing() && !model.pending");
            await Script(@"window.originalPreferences=JSON.stringify(prefs);
                window.changeSetting=(id,value)=>{$(id).value=value;$(id).dispatchEvent(new Event('change',{bubbles:true}))};
                window.settingsFit=()=>['downloadOptions','nameSequence','nameTokens','nameSeparators','namePreview','numberOption'].every(id=>{
                    const el=$(id);return !el.getClientRects().length||el.scrollWidth<=el.clientWidth+1;
                });
                window.centered=el=>{const r=el.getBoundingClientRect();return r.width>0 && Math.abs(r.left+r.width/2-innerWidth/2)<=1};
                window.edgeContrast=(el,background=document.body)=>{
                    const style=getComputedStyle(el);
                    if (!el.getClientRects().length || !parseFloat(style.borderTopWidth) || style.borderTopColor.startsWith('rgba')) return 0;
                    const luminance=rgb=>{
                        const [r,g,b]=rgb.match(/\d+/g).map(n=>n/255).map(n=>n<=.04045?n/12.92:((n+.055)/1.055)**2.4);
                        return .2126*r+.7152*g+.0722*b;
                    };
                    const a=luminance(style.borderTopColor), b=luminance(getComputedStyle(background).backgroundColor);
                    return (Math.max(a,b)+.05)/(Math.min(a,b)+.05);
                };
                window.stored=()=>JSON.parse(localStorage.preferences)");
            await Wait("new application images loaded", "Array.from(document.querySelectorAll('img[src^=icon]')).every(i=>i.complete && i.naturalWidth>0)");
            await Wait("home shortcuts and no update button", @"Array.from(document.querySelectorAll('.shortcuts button')).map(b=>b.id).join(',')===
                'homeDouyin,homeBasket,manager,settings' && !$('homeFolder') && !$('tray') &&
                !$('checkUpdate') && !$('statusBar').innerText.includes('检查更新') &&
                $('version').getClientRects().length",3);
            await Snapshot("phase1-home");
            await Script("$('links').blur();saveOption('theme','light')");
            await Snapshot("phase1-home-light");
            await Wait("light search field, paste, login and shortcut borders", @"edgeContrast($('editor'))>=3 &&
                edgeContrast($('paste'),$('editor'))>=3 && edgeContrast($('account'))>=3 &&
                Array.from(document.querySelectorAll('.shortcuts button>span')).every(el=>edgeContrast(el)>=3)",3);
            await Script("saveOption('theme','dark')");
            await Script(@"receive({status:'catalog',id:'no-match',phase:'results',items:[],total:0,
                warning:'未检索到视频，请检查链接或换用视频详情页。'})");
            await Wait("empty result button centered below the message", @"!$('empty').hidden && centered($('revise')) &&
                $('revise').getBoundingClientRect().top>$('emptyText').getBoundingClientRect().bottom && $('revise').offsetHeight>=40 &&
                !$('filterBox').getClientRects().length",3);
            await Snapshot("phase1-empty-results");
            await Script("receive({status:'catalog',id:'no-match',phase:'closed'})");
            CaptureTrayMenu("tray-dark");
            await ClickUI("#settings");
            await Wait("general settings first", "document.querySelector('#side nav button')===$('generalTab') && !$('generalOptions').hidden");
            await ClickUI("#downloadTab");
            await Wait("naming always shows a title, fields and an example", @"settingsFit() && $('repeatPolicy').value==='ask' &&
                !$('contentShortcut') && !$('namePreset') && !$('editName') && !$('settingsActions') && !$('leaveSettings') &&
                $('nameSequence').innerText==='标题' && $('nameTokens').getClientRects().length && $('namePreview').innerText.includes('示例') &&
                $('namePreview').innerText.includes('01 - 夏日.mp4') && $('autoNumber').checked &&
                $('autoNumber').getAttribute('role')==='switch' && $('numberOption').getBoundingClientRect().bottom<=$('downloadOptions').getBoundingClientRect().bottom &&
                !$('side').innerText.includes('保存设置')",3);
            await Snapshot("phase1-settings");
            await ClickUI("#autoNumber");
            await Wait("numbering off immediately changes the example", @"!$('autoNumber').checked && stored().autoNumber===false &&
                $('namePreview').innerText.includes('夏日.mp4') && !$('namePreview').innerText.includes('01 - ') &&
                $('namingHelp').innerText.includes('夏日 (1)') && $('namingHelp').innerText.includes('夏日 (2)') && settingsFit()",3);
            await Snapshot("phase1-no-numbers");
            await ClickUI("#closeSide");
            await ClickUI("#settings");
            await ClickUI("#downloadTab");
            await Wait("numbering off survives reopening", "!$('autoNumber').checked && prefs.autoNumber===false");
            await OpenPicker("#repeatPolicy","repeat-policy");
            await Script("changeSetting('repeatPolicy','match')");
            await ClickUI("#nameSeparators button");
            await ClickUI("#nameTokens button:nth-child(4)");
            await Wait("default title is editable, every change persists", @"prefs.naming==='{标题} - {画质}' &&
                stored().naming===prefs.naming && stored().repeatPolicy==='match' && settingsFit()",3);
            await ClickUI("#nameRaw");
            await Script("changeSetting('naming','{序号} - {标题} [{画质} {编码}]')");
            await ClickUI("#nameRaw");
            await Wait("direct entry builds tokens and preview", @"$('nameSequence').children.length===8 &&
                $('namePreview').textContent.includes('01 - 夏日') && $('autoNumber').disabled &&
                stored().naming==='{序号} - {标题} [{画质} {编码}]' && settingsFit()",3);
            await ClickUI("#nameSequence button:nth-child(3)");
            await Snapshot("phase1-template");
            await ClickUI("#nameLeft");
            await Wait("moved token and literal", "stored().naming.startsWith('{序号}{标题} - ')");
            await Script("document.activeElement.dispatchEvent(new KeyboardEvent('keydown',{key:'ArrowRight',bubbles:true}))");
            await Wait("keyboard reorders fields", "stored().naming.startsWith('{序号} - {标题}')");
            await Script(@"window.dragName=(a,b)=>{
                const parts=$('nameSequence').children, start=parts[a], end=parts[b], dataTransfer=new DataTransfer();
                for (const [el,type] of [[start,'dragstart'],[end,'dragover'],[end,'drop'],[start,'dragend']])
                    el.dispatchEvent(new DragEvent(type,{dataTransfer,bubbles:true,cancelable:true}));
            };dragName(2,0)");
            await Wait("drag reorders fields", "stored().naming.startsWith('{标题}{序号} - ')");
            await Script("dragName(0,2)");
            await Wait("drag restores original order", "stored().naming.startsWith('{序号} - {标题}')");
            await ClickUI("#nameRemove");
            await ClickUI("#nameTokens button:nth-child(7)");
            await Wait("author token inserted", "prefs.naming.includes('{作者}') && !prefs.naming.includes('{标题}')");
            await ClickUI("#nameRaw");
            await Script("window.validName=prefs.naming;changeSetting('naming','{标题}/无效');changeSetting('concurrency','9')");
            await Wait("invalid fields keep the last valid values", @"$('naming').getAttribute('aria-invalid')==='true' &&
                $('concurrency').getAttribute('aria-invalid')==='true' && $('namePreview').textContent.includes('特殊符号') &&
                stored().naming===validName && stored().concurrency===JSON.parse(originalPreferences).concurrency",3);
            await ClickUI("#mediaTab");
            await Script("changeSetting('quality','720')");
            await ClickUI("#generalTab");
            await ClickUI("input[name=theme][value='light']+span");
            await ClickUI("#notify");
            await Wait("unrelated changes apply despite invalid fields", @"prefs.quality==='720' && stored().theme==='light' &&
                stored().notify && stored().naming===validName && document.documentElement.dataset.theme==='light' &&
                !document.querySelector('#side .rail .modified')",3);
            await ClickUI("#downloadTab");
            await Script("changeSetting('concurrency','3');changeSetting('naming','{标题} [{画质} {编码}]')");
            await ClickUI("#nameRaw");
            await Wait("sample follows latest quality", "$('namePreview').textContent.includes('720P') && stored().concurrency===3",3);
            await Snapshot("phase1-template-light");
            await Wait("light settings fields and stepper stand out", @"edgeContrast($('directory'))>=3 &&
                edgeContrast($('repeatPolicy'))>=3 && edgeContrast($('nameSequence'))>=3 &&
                edgeContrast(document.querySelector('.stepper'))>=3",3);
            CaptureTrayMenu("tray-light");
            Close();
            if (Visible || !tray.Visible) throw new System.Exception("X did not hide to tray");
            trayMenu.Items[0].PerformClick();
            await Wait("tray restores settings without a prompt", "model.side && !document.querySelector('dialog[open]') && $('notify').checked");
            await ClickUI("#closeSide");
            await Wait("back returns immediately", "!model.side && !document.querySelector('dialog[open]')",3);
            await ClickUI("#settings");
            await ClickUI("#downloadTab");
            await Wait("reopening retains naming and policy", "$('naming').value==='{标题} [{画质} {编码}]' && $('repeatPolicy').value==='match'");
            await ClickUI("#nameDefault");
            await Wait("default naming restores the numbering switch", @"!prefs.naming && !stored().naming && stored().autoNumber &&
                $('autoNumber').checked && !$('autoNumber').disabled && $('nameSequence').innerText==='标题' &&
                $('namePreview').textContent.includes('01 - 夏日.mp4')",3);
            await Script(@"window.savedHome={...model.home,status:'idle'};changeSetting('repeatPolicy','copy');receive({status:'offline'})");
            await Wait("disconnect keeps applied values", "model.screen==='setup' && stored().repeatPolicy==='copy'",3);
            await Script("receive(savedHome)");
            await Wait("engine restore keeps applied settings", "model.screen==='compose' && prefs.repeatPolicy==='copy'");
            await Script("if(model.side) side(false);saveOptions({...JSON.parse(originalPreferences),repeatPolicy:'ask',naming:''})");
            await TestMediaAndAbout();
        }

        private async Task TestMediaAndAbout()
        {
            await ClickUI("#settings");
            await ClickUI("#mediaTab");
            await Script(@"window.mediaLayout=()=>['modeVideo','modeAudio','saveImages','cover','withSubtitles','caption','danmaku'].map(id=>{
                    const el=$(id), r=el.getBoundingClientRect();
                    return el.type!=='checkbox' || el.disabled || !r.width || !r.height ? null : [r.x,r.width,r.height].join();
                });
                window.initialMediaLayout=mediaLayout();
                window.stableMedia=()=>mediaLayout().every((rect,i)=>rect && rect===initialMediaLayout[i])");
            await Wait("download contents has no presets and aligned selectors", @"!$('mediaPreset') && !$('profileDialog') && !$('saveProfile') &&
                !$('cover').checked && !$('withSubtitles').checked && $('modeVideo').checked && $('saveImages').checked &&
                !$('modeAudio').checked && !$('subtitleOptions').hidden && !$('danmakuOptions').hidden && $('subAuto').checked && stableMedia() &&
                $('audioQuality').value==='best' && $('quality').value==='best' && !$('codec').value &&
                ['quality','audioQuality'].every(id=>{const a=$(id).getBoundingClientRect(), b=$('codec').getBoundingClientRect();
                    return Math.abs(a.left-b.left)<1 && Math.abs(a.width-b.width)<1 && a.top>=b.bottom}) &&
                $('audioQuality').getBoundingClientRect().top>=$('quality').getBoundingClientRect().bottom",3);
            await Snapshot("phase2-media-default");
            await Script(@"changeSetting('videoFormat','mp4');changeSetting('saveMode','both');$('danmaku').click()");
            await Wait("MP4 never silently changes the output", @"$('mp4Conflict').open && prefs.videoFormat==='mp4' &&
                !prefs.danmaku.length && !$('danmaku').checked && !stored().danmaku.length",3);
            await Snapshot("media-mp4-conflict");
            await ClickUI("#keepMp4");
            await Wait("MP4 can still embed subtitles while saving separate comments", @"!$('mp4Conflict').open &&
                $('danmaku').checked && $('dmAss').checked && !$('dmTypes').hidden && prefs.saveMode==='both' &&
                stored().danmakuExternal && stored().videoFormat==='mp4' && stored().danmaku.join()==='ass'",3);
            await Script(@"$('dmXml').click();$('dmJson').click();$('withSubtitles').click();$('subHans').click();
                $('subEn').click();$('chapters').click();changeSetting('saveMode','embed')");
            await Wait("changing the save mode asks again before embedding", "$('mp4Conflict').open",3);
            await ClickUI("#switchMkv");
            await Wait("MKV uses independent and combined tracks", @"!$('mp4Conflict').open && stored().videoFormat==='mkv' &&
                !stored().danmakuExternal && !$('dmTypes').hidden && stored().chapters && $('dmHint').textContent.includes('组合轨道') &&
                VideoBatch.outputFields(prefs).danmaku.join()==='ass'",3);
            await Script(@"changeSetting('saveMode','both');$('danmakuOptions').scrollIntoView({block:'end'})");
            await Wait("all independent comment formats survive a temporary embed selection", @"!$('dmTypes').hidden &&
                stored().danmaku.join()==='ass,xml,json' && $('danmakuOptions').getBoundingClientRect().bottom<=$('statusBar').getBoundingClientRect().top+1",3);
            await Snapshot("media-mkv-both");
            await Script(@"$('modeAudio').click();changeSetting('audioFormat','flac')");
            await Wait("combined selection preserves both formats", @"stored().extraAudio && stored().videoFormat==='mkv' &&
                VideoBatch.outputFields(prefs).audioFormat==='flac' && !$('videoFormatRow').hidden && !$('audioFormatRow').hidden",3);
            await Script(@"$('modeVideo').click();$('saveImages').click()");
            await Wait("audio controls keep the video preferences out of the download request", @"!$('videoFormatRow').hidden &&
                !$('audioFormatRow').hidden && $('audioFormat').length===5 && stored().audioFormat==='flac' &&
                !VideoBatch.outputFields(prefs).saveMode && !VideoBatch.outputFields(prefs).chapters",3);
            await Script("$('resetOutput').click();document.querySelector('.mediaScroll').scrollTop=0");
            await Wait("return to safe independent defaults", @"stableMedia() && !prefs.danmaku.length && !prefs.chapters &&
                prefs.videoFormat==='auto' && prefs.audioFormat==='m4a' && prefs.saveMode==='separate'",3);
            await ClickUI("#generalTab");
            await ClickUI("input[name=theme][value='light']+span");
            await ClickUI("#mediaTab");
            await ClickUI("#cover");
            await Snapshot("media-video-light");
            await OpenPicker("#codec","codec-open",true);
            await Wait("keyboard selection applies immediately", "$('codec').value==='H.264' && stored().codec==='H.264' && model.side",3);
            await Script("changeSetting('quality','1080');changeSetting('audioQuality','128')");
            await ClickUI("#modeAudio+span");
            await Wait("audio preserves preferences and positions", @"stableMedia() && stored().codec==='H.264' &&
                $('quality').value==='1080' && $('audioQuality').value==='128' && !prefs.subtitles.length",3);
            await Snapshot("media-audio-light");
            await Script("changeSetting('codec','H.265');changeSetting('quality','720');changeSetting('audioQuality','192')");
            await ClickUI("#modeAudio+span");
            await ClickUI("#modeVideo+span");
            await ClickUI("#saveImages+span");
            await Wait("cover alone retains visible media preferences", @"stableMedia() && $('codec').value==='H.265' &&
                stored().quality==='720' && stored().audioQuality==='192' && prefs.cover && !$('outputFormats').hidden",3);
            await ClickUI("#withSubtitles");
            await ClickUI("#subHans");
            await ClickUI("#subEn");
            await ClickUI("#withSubtitles");
            await ClickUI("#closeSide");
            await ClickUI("#settings");
            await ClickUI("#mediaTab");
            await Wait("extras reopens with stored preferences and subtitles still off", @"stableMedia() && prefs.mode==='extras' && !prefs.saveImages &&
                $('codec').value==='H.265' && $('quality').value==='720' && $('audioQuality').value==='192' &&
                $('subHans').checked && $('subEn').checked && !$('subAuto').checked && !$('withSubtitles').checked && !stored().subtitles.length",3);
            await Snapshot("media-extras-light");
            await ClickUI("#caption");
            await ClickUI("#danmaku");
            await ClickUI("#withSubtitles");
            await Wait("enabling subtitles uses the selected languages without scrolling", @"stableMedia() &&
                $('allContent').indeterminate && stored().caption && stored().subtitles.join()==='zh-Hans,en'",3);
            await ClickUI("#allContent");
            await Wait("select all includes every type of content", @"stableMedia() && $('allContent').checked && prefs.extraAudio &&
                prefs.saveImages && prefs.cover && prefs.caption && prefs.danmaku.length && stored().subtitles.join()==='zh-Hans,en'",3);
            await ClickUI("#allContent");
            await Wait("clearing all keeps language and video presets", @"stableMedia() && !VideoBatch.hasContent(prefs) &&
                $('outputHint').textContent.includes('至少') && $('subHans').checked && $('subEn').checked && stored().codec==='H.265'",3);
            await ClickUI("#resetOutput");
            await Wait("restore automatic defaults with languages still visible", @"stableMedia() && !prefs.codec && !$('subtitleOptions').hidden &&
                $('subAuto').checked && !$('subEn').checked && !$('withSubtitles').checked && !stored().subtitles.length",3);
            await ClickUI("#generalTab");
            await ClickUI("input[name=theme][value='dark']+span");
            await Wait("X defaults to tray", "prefs.closeAction==='tray' && document.querySelector('input[name=closeAction][value=tray]').checked");
            await Snapshot("close-behavior");
            await ClickUI("input[name=closeAction][value=exit]+span");
            await Wait("close preference immediately persisted", "stored().closeAction==='exit' && prefs.closeAction==='exit'");
            if (closeToTray) throw new System.Exception("Close preference did not reach the host");
            await ClickUI("input[name=closeAction][value=tray]+span");
            await Wait("automatic resolution is opt-in", "!$('autoResolve').checked && $('scopeOption').hidden",3);
            await ClickUI("#autoResolve");
            await Script("changeSetting('resolveScope','all')");
            await Wait("all scope applies immediately", "prefs.autoResolve && stored().resolveScope==='all' && !$('scopeOption').hidden");
            await Snapshot("phase2-general");
            await ClickUI("#mediaTab");
            await ClickUI("#modeVideo+span");
            await ClickUI("#saveImages+span");
            await Wait("empty selection has a prompt and no implicit output", @"!prefs.cover && !$('cover').checked &&
                !VideoBatch.hasContent(prefs) && $('outputHint').classList.contains('invalid') && $('outputHint').innerText.includes('至少')",3);
            await ClickUI("#withSubtitles");
            await ClickUI("#subEn");
            await ClickUI("#subEn");
            await Wait("empty language group falls back to automatic", "$('subAuto').checked && stored().subtitles.join()==='auto'",3);
            await ClickUI("#modeAudio+span");
            await Script("changeSetting('audioQuality','64')");
            await Wait("audio mode keeps bitrate choice", "prefs.mode==='audio' && stored().audioQuality==='64' && $('audioQuality').getClientRects().length");
            await ClickUI("#modeVideo+span");
            await Script("changeSetting('quality','720')");
            await ClickUI("#cover");
            await Wait("media reset only changes download contents", "stored().cover && stored().quality==='720' && prefs.autoResolve && prefs.resolveScope==='all'");
            await Wait("subtitle language help is visible on desktop", @"innerWidth<980 || innerHeight<670 ||
                ($('subtitleHint').getBoundingClientRect().bottom<=$('statusBar').getBoundingClientRect().top &&
                document.querySelector('.mediaScroll').scrollTop===0)",3);
            await Snapshot("phase2-media");
            await OpenPicker("#quality","quality-open");
            await ClickUI("#aboutTab");
            await Wait("about uses live desktop version", @"$('aboutVersion').textContent.includes('v'+updates.version) &&
                $('aboutVersion').textContent.includes('免安装版') && $('aboutAutoUpdate').checked===prefs.autoUpdate &&
                $('aboutUpdate').getClientRects().length && !$('statusBar').innerText.includes('检查更新')");
            await Snapshot("phase2-about");
            await ClickUI("#sendFeedback");
            await ClickUI("#aboutReleases");
            await ClickUI("#viewManual");
            await Wait("offline guide uses embedded version", @"$('guideDialog').open && $('guideSection').options.length>=8 &&
                $('guideBody').textContent.includes(updates.version) && !$('guideBody').textContent.includes('{version}')");
            await Script("changeSetting('guideSection','选择下载内容')");
            await Wait("guide opens the requested section", "$('guideBody').textContent.includes('首选音质')");
            await Snapshot("phase2-manual");
            await OpenPicker("#guideSection","guide-open");
            string pages = File.ReadAllText(Path.Combine(Program.Profile,phase + ".txt"));
            if (!pages.Contains("Project page https://github.com/" + BuildInfo.Repository + "/issues") ||
                !pages.Contains("Project page " + ReleaseInfo.Releases))
                throw new System.Exception("Incorrect feedback or release URL");
            Log("OK  about opens the configured project pages");
            await ClickUI("#closeGuide");
            await ClickUI("#aboutAutoUpdate");
            await ClickUI("#aboutUpdate");
            await Wait("update dialog shares the applied option", @"$('updateDialog').open && updates.phase==='current' &&
                $('autoUpdate').checked===prefs.autoUpdate && stored().autoUpdate===prefs.autoUpdate && $('autoUpdate').checked===$('aboutAutoUpdate').checked");
            await ClickUI("#autoUpdate");
            await Wait("update dialog restores preference", "$('aboutAutoUpdate').checked===prefs.autoUpdate && stored().autoUpdate===JSON.parse(originalPreferences).autoUpdate");
            await ClickUI("#closeUpdate");
            await ClickUI("#generalTab");
            await ClickUI("input[name=theme][value='light']+span");
            await Snapshot("general-light");
            await ClickUI("#aboutTab");
            await Wait("light about page shares the theme", "document.documentElement.dataset.theme==='light' && !$('aboutOptions').hidden");
            await Snapshot("phase2-about-light");
            await Wait("light about actions and current navigation tab are outlined", @"['aboutUpdate','viewManual','sendFeedback','aboutReleases']
                .every(id=>edgeContrast($(id))>=3) && edgeContrast($('aboutTab'),$('aboutTab').parentElement)>=3",3);
            await ClickUI("#mediaTab");
            await Snapshot("phase2-media-light");
            await Wait("light preference selectors are distinct from group frames", @"['codec','quality','audioQuality','resetOutput']
                .every(id=>edgeContrast($(id))>=3) && ['attachments','subtitleOptions'].every(id=>edgeContrast($(id))>=2)",3);
            await OpenPicker("#audioQuality","audio-light");
            await ClickUI("#generalTab");
            await ClickUI("input[name=theme][value='dark']+span");
            await ClickUI("#aboutTab");
            await ClickUI("#aboutAutoUpdate");
            await Wait("all three settings persist", @"prefs.autoResolve && prefs.resolveScope==='all' &&
                stored().autoUpdate!==JSON.parse(originalPreferences).autoUpdate && stored().audioQuality==='64' && stored().cover");
            await ClickUI("#closeSide");
            await ClickUI("#settings");
            await ClickUI("#mediaTab");
            await Wait("saved options survive reopening", "$('withSubtitles').checked && $('cover').checked && $('audioQuality').value==='64'");
            await ClickUI("#resetOutput");
            await Wait("media reset keeps general options", @"!prefs.cover && !prefs.subtitles.length && !prefs.mode && prefs.quality==='best' &&
                prefs.audioQuality==='best' && prefs.autoResolve && prefs.resolveScope==='all'");
            await ClickUI("#generalTab");
            await Script("changeSetting('resolveScope','selected')");
            await ClickUI("#autoResolve");
            await ClickUI("#aboutTab");
            await ClickUI("#aboutAutoUpdate");
            await Wait("reset preserves prior unrelated settings", "JSON.stringify(prefs)===originalPreferences");
            await ClickUI("#closeSide");
        }

        // Exercise the actual WebView at the host's DPI without starting a download.
        private async Task TestLayouts()
        {
            await TestImmediateSettings();
            TestCovers();
            Size original = Size;
            string idle = await Script("model.state");
            await Script(@"window.fitsPage=()=>Array.from(document.querySelectorAll(
                'header,footer,.split,.options,#editor,.actionBar,.list,.rail,.columns,.video,.stats,.shortcuts,#overview,#mediaOptions,.rowDetails'
                )).every(el=>!el.getClientRects().length || (el.scrollWidth<=el.clientWidth+1 &&
                el.getBoundingClientRect().right<=innerWidth+1 && el.getBoundingClientRect().left>=-1));
                window.matchesColumns=()=>{
                  const row=document.querySelector('.result:not([hidden])');
                  return Array.from($('columns').children).every((col,i)=>{
                    const el=row.children[i];
                    if (!el.getClientRects().length) return !col.getClientRects().length;
                    const heading=$('columns').children[i].getBoundingClientRect(), cell=el.getBoundingClientRect();
                    return Math.abs(heading.left-cell.left)<2 && Math.abs(heading.right-cell.right)<2;
                  });
                };
                window.pressKey=(key,ctrlKey=false)=>document.activeElement.dispatchEvent(
                    new KeyboardEvent('keydown',{key,ctrlKey,bubbles:true,cancelable:true}));
                window.toolbarButtons=()=>Array.from($('toolbar').querySelectorAll('nav button'))
                    .filter(b=>b.getClientRects().length).map(b=>b.id).join(',');
                window.destinationFits=()=>['destinationDialog','destinationSelect','browseDestination','cancelDestination','confirmDestination'].every(id=>{
                    const el=$(id), r=el.getBoundingClientRect();
                    return r.width>0 && r.left>=0 && r.right<=innerWidth && r.top>=0 && r.bottom<=innerHeight &&
                        el.scrollWidth<=el.clientWidth+1 && el.scrollHeight<=el.clientHeight+1;
                });
                window.listFits=()=>{
                    const list=$('destinationList'), box=list.getBoundingClientRect(), field=$('destinationSelect').getBoundingClientRect();
                    return !list.hidden && box.height>0 && box.left>=0 && box.right<=innerWidth && box.top>=0 && box.bottom<=innerHeight &&
                        (box.top>=field.bottom || box.bottom<=field.top) && Math.abs(box.width-field.width)<1 && list.scrollWidth<=list.clientWidth+1;
                };
                window.destinationPlan=()=>receivePlan({id:model.catalog.id,ticket:planTicket,plan:{same:false,
                    outputNeed:809500672,outputFree:182*1024**3,tempNeed:587202560,tempFree:42*1024**3,tempFolder:'C:\\Temp'}});
                window.managerToolbar=()=>toolbarButtons()==='bandwidth' && !$('openFolder') &&
                    $('backHome').getClientRects().length && !$('resultsFolder').getClientRects().length &&
                    (!batches.size ? !$('openBatch').getClientRects().length :
                      (!$('openBatch').disabled && $('openBatch').title===model.state.folder &&
                       $('openBatch').getBoundingClientRect().left>innerWidth/2 &&
                       Math.abs($('openBatch').getBoundingClientRect().right-$('openBatch').parentElement.getBoundingClientRect().right)<=3 &&
                       ($('stage').hidden || Math.abs($('openBatch').getBoundingClientRect().top+$('openBatch').offsetHeight/2-
                        $('stage').getBoundingClientRect().top-$('stage').offsetHeight/2)<2)));
                window.matchFormatFrames=()=>{
                    const rows=$('videos').children;
                    return [['audioTrack',0,1],['quality',1,0],['encoding',0,1]].every(([col,a,b])=>{
                        const cell=rows[a].querySelector('.'+col), fixed=cell.querySelector('.kind');
                        const menu=rows[b].querySelector('.'+col+' .picker');
                        const left=getComputedStyle(fixed), right=getComputedStyle(menu);
                        return fixed.getClientRects().length && !cell.querySelector('select').getClientRects().length &&
                            !cell.querySelector('svg').getClientRects().length && left.borderTopStyle==='solid' &&
                            ['border','borderRadius','height','width','paddingLeft','backgroundColor','fontSize','fontWeight','color']
                                .every(key=>left[key]===right[key]) &&
                            Math.abs(fixed.getBoundingClientRect().left-menu.getBoundingClientRect().left)<1 &&
                            fixed.scrollWidth<=fixed.clientWidth+1;
                    });
                };
                window.chooseTrack=(link,kind,value)=>{
                    const menu=$('videos').children[link-1].querySelector('.'+kind+' select');
                    if (menu.disabled || !menu.getClientRects().length || ![...menu.options].some(o=>o.value===String(value) && !o.disabled))
                        throw new Error('Unavailable track');
                    menu.value=String(value);
                    menu.dispatchEvent(new Event('change',{bubbles:true}));
                };
                window.knownCodecMenus=()=>Array.from($('videos').querySelectorAll('.encoding option,.quality option'))
                    .every(opt=>!opt.textContent.includes('编码未知') && !opt.textContent.includes('MP4'));
                window.layoutRows=[
                    '相机与镜头的选择','快门速度与运动轨迹','用光圈控制景深','从测光到曝光补偿',
                    '自然光下的人像拍摄','蓝调时刻的城市街景','寻找画面里的引导线','夜景拍摄与长曝光',
                    '拍摄移动中的列车','雨天的色彩与倒影','逆光拍摄与剪影','风景摄影的构图与取景',
                    '室内静物与布光','黑白影像的层次','高反差场景的曝光策略','整理素材与后期选片'
                ].map((t,i)=>({link:i+1,title:'摄影基础课  ·  '+t,source:'www.bilibili.com',duration:String(506+i*73),
                    status:'resolved',preselected:[1,2,4,6].includes(i),biliAccess:'public',preferred:1,
                    options:[{ext:'MP4',height:1080,codec:'H.264',audioCodec:'AAC',audioRate:192,size:(128+i*23)*1048576,estimated:true},
                             {ext:'MP4',height:720,codec:'H.264',audioCodec:'AAC',audioRate:128,size:(65+i*11)*1048576}]}));
                layoutRows[1].options=['H.264','H.265','AV1'].map((codec,n)=>({
                    ext:'MP4',height:1080,width:1920,size:(151-n*16)*1048576,codec,fps:n===1?60:30,audioRate:192,
                    audioCodec:'AAC',audioSize:12*1048576,estimated:true,video:{size:(139-n*16)*1048576,estimated:true}
                }));
                layoutRows[1].audioTracks=[{audioCodec:'AAC',audioRate:192,audioSize:12*1048576},
                    {audioCodec:'AAC',audioRate:128,audioSize:8*1048576},{audioCodec:'AAC',audioRate:64,audioSize:4*1048576}];
                layoutRows[1].options.push({ext:'MP4',height:1080,size:115*1048576});
                layoutRows[0].audioTracks=[layoutRows[1].audioTracks[0]];
                Object.assign(layoutRows[0].options[0],{video:{size:116*1048576,estimated:true},audioSize:12*1048576});
                layoutRows[2].options=layoutRows[2].options.flatMap(f=>[f,{...f,codec:'H.265',size:f.size-8*1048576}]);
                layoutRows[2].options.push({ext:'MP4',height:480,codec:'H.264',audioCodec:'AAC',audioRate:96,size:57*1048576});
                layoutRows[4].options=[
                    {ext:'MP4',height:1080,size:432*1048576},
                    {ext:'MP4',height:1080,codec:'H.264',fps:50,audioCodec:'AAC',size:439.5*1048576,estimated:true},
                    {ext:'MP4',height:720,audioCodec:'AAC',size:180*1048576}
                ];
                layoutRows[5].options=[{ext:'MP4'},{ext:'WEBM'}];
                layoutRows[14].title='超长标题测试'.repeat(45);
                layoutRows[15].thumbnail=location.origin+'/coast.svg';
                receive({status:'catalog',id:'layout',phase:'results',items:layoutRows,total:16});
                receive({status:'catalog',id:'layout',phase:'resolved',total:16,completed:16})");
            await Wait("aligned results columns", "!$('outputOptions') && !$('resolveAll') && centered($('filterBox')) && fitsPage() && matchesColumns() && model.catalog.selected.size===4");
            await Wait("results keep account, settings and footer folder without the tray shortcut",
                "toolbarButtons()==='account,toolbarSettings' && $('resultsFolder').getClientRects().length && !$('resultsFolder').disabled");
            await Wait("single audio, resolution and codec match the menu frames without arrows", "matchFormatFrames()", 2);
            await Script("$('videos').children[0].querySelector('.audioTrack .kind').click()");
            await Wait("fixed audio does not open a picker or change the selection", @"!model.catalog.selected.has(1) &&
                !$('videos').children[0].querySelector('.audioTrack select').getClientRects().length", 2);
            await Wait("common host appears only above the list", @"$('collectionSource').innerText==='bilibili' &&
                $('collectionSource').getClientRects().length && !$('videos').innerText.includes('www.bilibili.com')", 2);
            // A synthetic split-volume plan exercises both labels even on a single-drive machine.
            await Script(@"clearPlan();window.layoutHome=model.home.folder;
                model.home.folder='D:\\YQ_Downloads';
                receivePlan({id:model.catalog.id,ticket:planTicket,plan:{same:false,outputNeed:809500672,
                    outputFree:182*1024**3,tempNeed:587202560,tempFree:42*1024**3,estimated:true,
                    tempFolder:'C:\\Users\\User\\AppData\\Local\\DSH-Go\\VideoBatchDesktop\\batches',
                    example:'摄影基础课 02 - 快门速度与运动轨迹 [1080P]'}})");
            await Wait("disk details stay off the main list", @"fitsPage() && $('planText').textContent.includes('预计占用') &&
                !$('planText').textContent.includes('可用') && $('planSummary').title.includes('临时盘')", 3);
            await Snapshot("01-catalog");
            await Script(@"window.layoutRecent=model.home.recentFolders;
                model.home.recentFolders=['E:\\视频\\摄影基础课','D:\\YQ_Downloads','D:\\学习资料\\剪辑教程','F:\\视频归档\\2026 年']");
            await AskDownloadLocation();
            await Script("destinationPlan()");
            await Wait("destination shows choices directly and only applicable groups", @"destinationFits() && !batches.size &&
                !$('batchMedia').hidden && !$('batchMedia').querySelector('select') && !$('adjustBatch') &&
                $('batchSaveImages').disabled && $('batchCaption').disabled && !$('batchDanmaku').disabled &&
                !$('batchCaption').closest('.contentLine').getClientRects().length && $('destinationSpace').textContent.includes('剩余空间 182 GB')");
            await Snapshot("01-destination");
            await Script(@"window.beforeBatch=JSON.stringify(stored());window.beforeBatchTicket=planTicket;
                $('batchAllContent').click();destinationPlan()");
            await Wait("one batch can adjust media without writing preferences", @"!$('batchMedia').hidden && beforeBatchTicket<planTicket &&
                $('batchAllContent').checked && selectionOptions().extraAudio && !selectionOptions().saveImages && !selectionOptions().caption &&
                selectionOptions().danmaku.join()===prefs.danmakuFormats.join() && selectionOptions().chapters===prefs.chapters &&
                beforeBatch===JSON.stringify(stored()) && !$('confirmDestination').disabled &&
                $('batchMedia').scrollWidth<=$('batchMedia').clientWidth+1",3);
            await Snapshot("01-destination-media");
            await ClickUI("#batchAllContent");
            await Wait("an empty choice cannot submit", "$('confirmDestination').disabled && $('batchOutputHint').textContent.includes('至少')",3);
            await ClickUI("#cancelDestination");
            await AskDownloadLocation();
            await Script("destinationPlan()");
            await Wait("reopening restores defaults without changing the selection", @"destinationFits() && beforeBatch===JSON.stringify(stored()) &&
                $('batchModeVideo').checked && !$('batchModeAudio').checked && !$('batchSaveImages').checked && model.catalog.selected.size===4",3);
            await Script("$('destinationSelect').focus()");
            await ClickUI("#destinationSelect");
            await Wait("default pinned and recent folders listed once", @"listFits() && $('destinationSelect').getAttribute('aria-expanded')==='true' &&
                $('destinationOption0').getAttribute('aria-selected')==='true' && $('destinationList').querySelectorAll('[role=option]').length===4 &&
                $('destinationList').innerText.includes('最近使用')");
            await Snapshot("01-recent-open");
            await Script("pressKey('End');pressKey('Escape')");
            await Wait("escape dismisses only the dropdown without changing the folder", @"$('destinationDialog').open && $('destinationList').hidden &&
                $('destinationSelect').getAttribute('aria-expanded')==='false' && destination.folder===model.home.folder");
            await Script("pressKey('ArrowDown');pressKey('ArrowDown');pressKey('Enter');destinationPlan()");
            await Wait("keyboard commits highlighted folder", @"$('destinationList').hidden && destinationRequest().recentFolder===3 &&
                destination.folder.endsWith('剪辑教程') && document.activeElement===$('destinationSelect') && destinationFits()");
            await Snapshot("01-recent-selected");
            await ClickUI("#rememberFolder");
            await ClickUI("#destinationSelect");
            await ClickUI("#destinationOption0");
            await Wait("changing folder resets pending default preference", @"destination.folder===model.home.folder &&
                $('useDefaultFolder').hidden && !$('rememberFolder').checked");
            await Script(@"window.oldDestinationTicket=planTicket;
                setDestination('E:\\视频\\摄影基础课');
                receivePlan({id:model.catalog.id,ticket:oldDestinationTicket,plan:{block:'旧位置的错误'}});
                window.staleIgnored=review===null;
                receivePlan({id:model.catalog.id,ticket:planTicket,plan:{outputNeed:809500672,outputFree:0,
                    tempFolder:'C:\\Temp',block:'成品盘空间不足，请释放空间或更改保存位置。'}})");
            await Wait("stale plan ignored and insufficient space explained inline", @"staleIgnored && destinationFits() &&
                $('destinationWarning').innerText.includes('空间不足') && $('destinationSpace').textContent.includes('剩余空间 0 B') &&
                !$('browseDestination').disabled && !batches.size");
            await Script(@"setDestination('E:\\视频\\摄影基础课\\春季班');destinationPlan()");
            await ClickUI("#rememberFolder");
            await Wait("alternate folder fits without changing preferences", @"destinationFits() && $('rememberFolder').checked &&
                $('destinationWarning').hidden && !$('useDefaultFolder').hidden && model.home.folder==='D:\\YQ_Downloads'");
            await Snapshot("01-destination-picked");
            await ClickUI("#useDefaultFolder");
            await ClickUI("#destinationSelect");
            await Wait("temporary browser choice survives switching back to default", @"$('destinationOption1').title.endsWith('春季班') &&
                $('destinationOption1').innerText.includes('本次选择') && listFits()");
            await ClickUI("#destinationOption1");
            await Wait("temporary folder retains its native picker reference", "destinationRequest().usePickedFolder && !destinationRequest().recentFolder");
            await ClickUI("#cancelDestination");
            await Wait("cancelling does not start a transfer", @"!destination && !$('destinationDialog').open &&
                document.activeElement===$('download') && model.catalog.selected.size===4 && !batches.size");
            await Script("chooseTrack(2,'encoding',2)");
            await Wait("same resolution preserves exact codec", @"model.catalog.choices.get(2)===2 &&
                $('videos').children[1].querySelector('.encoding .selectedFormat').textContent==='H.265' &&
                $('videos').children[1].querySelector('.quality').innerText.trim()==='1080p' &&
                !$('videos').children[1].querySelector('.rowDetails').getClientRects().length &&
                !$('videos').children[1].querySelector('.caption').innerText.includes('60 fps') && fitsPage()");
            await Snapshot("01-selected-codec");
            await OpenPicker("#videos .result:nth-child(2) .encoding select","results-codec");
            await ClickUI("#videos .result:nth-child(2) .rowToggle");
            await Wait("technical details expand without changing selection", @"$('videos').children[1].querySelector('.rowDetails').getClientRects().length &&
                $('videos').children[1].querySelector('.rowDetails').innerText.includes('60 fps') &&
                $('videos').children[1].querySelector('.rowDetails').innerText.includes('AAC 192 kbps') && model.catalog.selected.size===4 && fitsPage()");
            await Snapshot("01-track-details");
            await Wait("highest audio selected initially and single or fixed audio is plain text", @"(()=>{
                const row=$('videos').children[1], menu=row.querySelector('.audioTrack select');
                return menu?.value==='1' && menu.options.length===3 && menu.getClientRects().length &&
                    menu.selectedOptions[0].textContent==='AAC 192 kbps' &&
                    !row.querySelector('.audioTrack .kind').getClientRects().length &&
                    !$('videos').children[3].querySelector('.audioTrack select').getClientRects().length &&
                    model.catalog.audioChoice(model.catalog.items[0],1,'')===1 &&
                    !$('videos').children[0].querySelector('.audioTrack select').getClientRects().length &&
                    $('videos').children[0].querySelector('.audioTrack .kind').innerText==='AAC 192 kbps';
            })()", 2);
            await Script("chooseTrack(2,'audioTrack',3)");
            await Wait("audio changes the estimate and details but not the video", @"(()=>{
                const row=$('videos').children[1], req=model.catalog.submission(prefs).request;
                return row.querySelector('.audioTrack .selectedFormat').innerText==='AAC 64 kbps' &&
                    row.querySelector('.rowDetails').innerText.includes('AAC 64 kbps') &&
                    row.querySelector('.fileSize').innerText==='≈ 127 MB' && req.formats[2]===2 && req.audioTracks[2]===3 &&
                    model.catalog.selected.size===4;
            })()", 2);
            await Script("chooseTrack(2,'encoding',3)");
            await Wait("switching the video codec preserves audio", @"$('videos').children[1].querySelector('.audioTrack select').value==='3' &&
                $('videos').children[1].querySelector('.fileSize').innerText==='≈ 111 MB'", 2);
            await ClickUI("#videos .result:nth-child(2) .rowToggle");
            await Wait("manual menus only contain actual formats", @"$('videos').children[1].querySelector('.encoding select').options.length===3 &&
                !$('videos').querySelector('select option[value=""0""]')", 2);
            await Wait("only recognized codecs are offered, including when the original default is unknown", @"(()=>{
                const row=$('videos').children[4], direct=$('videos').children[5];
                return knownCodecMenus() && row.querySelector('.encoding .fixedFormat')?.innerText==='H.264' &&
                    row.querySelector('.encoding .kind').title.includes('50 fps') &&
                    !row.querySelector('.encoding select').getClientRects().length &&
                    row.querySelector('.quality select').value==='2' && row.querySelector('.fileSize').innerText==='≈ 439.5 MB' &&
                    model.catalog.submission(prefs).request.formats[5]===2 &&
                    direct.querySelector('.encoding .kind').innerText==='编码未知' &&
                    direct.querySelector('.quality .kind').innerText==='原画' &&
                    getComputedStyle(direct.querySelector('.encoding .kind')).borderTopStyle==='solid' &&
                    getComputedStyle(direct.querySelector('.audioTrack .kind')).borderTopStyle==='none' &&
                    !direct.querySelector('.encoding select').getClientRects().length && !$('videos').innerText.includes('MP4');
            })()", 2);
            await ClickUI("#videos .result:nth-child(5) .rowToggle");
            await Wait("identified stream keeps its original frame rate and source number", @"(()=>{
                const fields=Array.from($('videos').children[4].querySelectorAll('.rowDetails>div'),x=>x.textContent);
                return fields.includes('格式MP4') && fields.includes('视频编码H.264') && fields.includes('帧率50 fps');
            })()", 2);
            await Snapshot("01-known-codec");
            await Script("chooseTrack(5,'quality',3)");
            await Wait("unknown-only quality automatically displays a read-only codec and remains downloadable", @"(()=>{
                const row=$('videos').children[4];
                return knownCodecMenus() && row.querySelector('.encoding .fixedFormat')?.innerText==='编码未知' &&
                    !row.querySelector('.encoding select').getClientRects().length && row.querySelector('.fileSize').innerText==='180 MB' &&
                    model.catalog.submission(prefs).request.formats[5]===3;
            })()", 2);
            await Wait("only the format field in details names the container", @"(()=>{
                const fields=Array.from($('videos').children[4].querySelectorAll('.rowDetails>div'),x=>x.textContent);
                return fields.includes('格式MP4') && fields.includes('视频编码编码未知') && fields.filter(x=>x.includes('MP4')).length===1;
            })()", 2);
            await Snapshot("01-unknown-codec");
            await Script("chooseTrack(5,'quality',2)");
            await Wait("switching back restores the identified codec", @"$('videos').children[4].querySelector('.encoding .fixedFormat')?.innerText==='H.264' &&
                model.catalog.submission(prefs).request.formats[5]===2 && knownCodecMenus()", 2);
            await ClickUI("#videos .result:nth-child(5) .rowToggle");
            await Script("chooseTrack(3,'encoding',2);chooseTrack(3,'quality',4)");
            await Wait("quality follows codec and updates track, size and actual format number", @"(()=>{
                const row=$('videos').children[2];
                return row.querySelector('.quality .selectedFormat').innerText==='720p' &&
                    row.querySelector('.encoding .selectedFormat').innerText==='H.265' &&
                    row.querySelector('.quality select option[value=""5""]').textContent.includes('H.264') &&
                    row.querySelector('.audioTrack').innerText.trim()==='AAC 128 kbps' &&
                    row.querySelector('.fileSize').innerText==='79 MB' && model.catalog.submission(prefs).request.formats[3]===4;
            })()", 3);
            await Script("chooseTrack(3,'quality',5)");
            await Wait("single codec at the next resolution is plain text", @"$('videos').children[2].querySelector('.encoding .kind').innerText==='H.264' &&
                !$('videos').children[2].querySelector('.encoding select').getClientRects().length &&
                model.catalog.submission(prefs).request.formats[3]===5", 3);
            await Wait("no reset entry after changing quality", @"$('videos').children[2].querySelector('.quality select').options.length===3 &&
                !$('videos').querySelector('select option[value=""0""]')", 2);
            await Script(@"clearPlan();receivePlan({id:model.catalog.id,ticket:planTicket,plan:{same:false,outputNeed:809500672,
                    outputFree:182*1024**3,tempNeed:587202560,tempFree:42*1024**3,estimated:true,
                    tempFolder:'C:\\Users\\User\\AppData\\Local\\DSH-Go\\VideoBatchDesktop\\batches',
                    example:'摄影基础课 02 - 快门速度与运动轨迹 [1080P]'}})");
            await ClickUI("#planSummary");
            await Wait("split volume names and file preview", @"$('spaceDialog').open &&
                $('outputLocation').textContent===model.home.folder && $('tempLocation').textContent.startsWith('C:') &&
                $('planExample').textContent.includes('快门速度') && $('spaceDialog').scrollWidth<=$('spaceDialog').clientWidth+1");
            await Snapshot("01-two-drives");
            await ClickUI("#closePlan");
            await Script("model.home.folder=layoutHome;clearPlan()");
            await Script("pressKey('f',true);$('filter').value='风景';$('filter').oninput();pressKey(',',true)");
            await Wait("keyboard opens settings from filter", "model.side && $('filterBox').hidden && document.activeElement===$('pageTitle')");
            await Wait("settings show only the back button and the directory in the form",
                "toolbarButtons()==='' && !$('closeSide').hidden && $('resultsFolder').hidden && $('directory').getClientRects().length>0");
            await Script("pressKey('Escape')");
            await Wait("filter, footer and focus restored", "!$('resultsFolder').hidden && document.activeElement===$('filter') && model.filter.length===1 && model.catalog.selected.size===4");
            await Script("pressKey('Escape');$('videos').scrollTop=$('videos').scrollHeight");
            await Wait("clear filter and show lazy poster", @"model.filter.length===16 && (innerWidth<=870 ||
                $('videos').lastElementChild.querySelector('img').classList.contains('loaded'))");
            await Script(@"receive({status:'catalog',id:'layout',phase:'closed'});
                window.seasonRows=['海风吹过的车站','遗失的旧相机','第一封信','开往南方的列车','暮色中的灯塔',
                    '旧书店的秘密','雨停之后','海边的约定','迟到的明信片','漫长的夏日','风筝与云','初次远航',
                    '岸边的贝壳','满月之夜','小镇的节日','深蓝色的梦','雾里的船','远行的朋友','灯光亮起时',
                    '海浪的声音','没有地址的信','回家的路','明天见'].map((title,i)=>({
                        link:i+1,episode:String(i+1),series:'海岸来信',source:'www.bilibili.com',title:(i+1)+' '+title,
                        thumbnail:location.origin+'/coast.svg',status:i?'preview':'resolved',biliAccess:'guest',preselected:true,
                        message:i?'仅可试看，没有正片权限。':'',duration:i?null:'1449',options:i?[]:[
                            {ext:'MP4',width:854,height:480,codec:'H.264',fps:23.97,audioCodec:'AAC',audioRate:191,size:101502156},
                            {ext:'MP4',width:640,height:360,codec:'H.264',fps:23.97,audioCodec:'AAC',audioRate:128,size:74824718}]
                    }));
                receive({status:'catalog',id:'season',phase:'results',total:23,items:seasonRows,collection:{
                    kind:'season',title:'海岸来信',thumbnail:location.origin+'/poster.svg',
                    intro:'夏天的第一班列车把小禾带回海边的故乡。整理外婆的旧相馆时，她发现了一卷没有冲洗的胶片，还有一封寄给未来的信。'}});
                receive({status:'catalog',id:'season',phase:'resolved',total:23,completed:23});
                clearPlan();receivePlan({id:model.catalog.id,ticket:planTicket,plan:{same:true,sharedNeed:202004312,
                    outputNeed:101502156,outputFree:182*1024**3,tempNeed:100502156,tempFree:182*1024**3}})");
            await Wait("one portrait for 23 episodes with 22 previews excluded", @"$('collectionCover').querySelector('img').naturalWidth===135 &&
                getComputedStyle($('videos').children[1].querySelector('.quality .kind')).borderTopStyle==='none' &&
                $('collectionCover').clientWidth<$('collectionCover').clientHeight && $('biliBrief').innerText.includes('22 项仅可试看') &&
                !$('videos').innerText.includes('正片权限') && !$('videos').querySelector('img[src]') &&
                document.querySelectorAll('#videos .pick:disabled').length===22 && model.catalog.selected.size===1 &&
                $('selectedCount').innerText==='已选 1 / 1' && matchesColumns() && fitsPage()", 4);
            await Snapshot("01-season");
            await ClickUI("#videos .result:nth-child(2) .rowToggle");
            await Wait("preview reason expands without selecting the row", @"$('videos').innerText.includes('正片权限') &&
                model.catalog.selected.size===1 && !model.catalog.selected.has(2)");
            await Script(@"receive({status:'catalog',id:'season',phase:'closed'});
                window.seriesRows=layoutRows.map((item,i)=>({...item,series:'摄影基础课',episode:String(i+1),
                    title:'摄影基础课 P'+(i+1)+' '+item.title.replace('摄影基础课  ·  ',''),
                    thumbnail:location.origin+'/coast.svg',
                    status:i===3?'preview':i===7?'protected':'resolved'}));
                receive({status:'catalog',id:'series',phase:'results',total:16,items:seriesRows,
                    collection:{kind:'parts',title:'摄影基础课',intro:'从镜头选择到光影构图，跟随实拍练习，记录日常生活中的风景。'}});
                receive({status:'catalog',id:'series',phase:'resolved',total:16,completed:16})");
            await Wait("one work overview and compact rows", @"$('collectionTitle')?.innerText==='摄影基础课' &&
                $('collectionIntro').innerText.includes('镜头选择') &&
                $('collectionCover').querySelector('img').naturalWidth===320 &&
                !$('videos').querySelector('img[src]') && !$('videos').innerText.includes('www.bilibili.com') &&
                $('videos').querySelectorAll('.pick:disabled').length===2 && fitsPage() && matchesColumns()");
            await Script(@"clearPlan();receivePlan({id:model.catalog.id,ticket:planTicket,plan:{same:false,
                outputNeed:809500672,outputFree:182*1024**3,tempNeed:587202560,tempFree:42*1024**3,estimated:true,
                tempFolder:'C:\\Temp'}})");
            await Snapshot("01-collection");
            await Script("saveOption('theme','light')");
            await Wait("light results retain matching frames", "fitsPage() && matchesColumns() && matchFormatFrames() && model.catalog.selected.size===4");
            await Snapshot("01-collection-light");
            await Script(@"model.home.folder='D:\\视频\\摄影基础课'");
            await AskDownloadLocation();
            await Script("destinationPlan()");
            await Wait("light destination dialog fits", "destinationFits()");
            await Snapshot("01-destination-light");
            await ClickUI("#destinationSelect");
            await Wait("light recent list fits", "listFits()");
            await Snapshot("01-recent-light");
            await ClickUI("#closeDestination");
            await Script("model.home.folder=layoutHome;model.home.recentFolders=layoutRecent");
            await Script("saveOption('theme','dark')");
            await ClickUI("#biliBrief");
            await Wait("access guidance on request", @"$('biliSummary').innerText.includes('重新检索')");
            await ClickUI("#biliBrief");
            await ClickUI("#collectionToggle");
            await Wait("collapse without losing selections", @"!$('collectionIntro').getClientRects().length && model.catalog.selected.size===4");
            await ClickUI("#collectionToggle");
            await Script(@"$('videos').scrollTop=220; window.earlierTop=$('videos').scrollTop;
                chooseTrack(7,'quality',2);");
            await OpenResultMedia();
            await Snapshot("01-media");
            await ClickUI("#modeAudio+span");
            await ClickUI("#modeVideo+span");
            await ClickUI("#saveImages+span");
            await ClickUI("#generalTab");
            await ClickUI("#mediaTab");
            await Wait("output applies immediately across tabs", "$('modeAudio').checked && prefs.mode==='audio' && stored().mode==='audio'");
            await ClickUI("#cover");
            await Script("pressKey('Escape')");
            await Wait("escape preserves list, format and focus without asking", @"!model.side && !document.querySelector('dialog[open]') &&
                model.catalog.choices.get(7)===2 && Math.abs($('videos').scrollTop-earlierTop)<2 && document.activeElement===$('toolbarSettings')");
            await Wait("audio mode retains the selected episodes and hides video controls", @"!model.side && prefs.mode==='audio' &&
                prefs.cover && model.catalog.selected.size===4 &&
                !$('videos').querySelector('.encoding').getClientRects().length && matchesColumns() &&
                !model.catalog.submission(prefs).request.formats");
            await Script("chooseTrack(2,'audioTrack',2)");
            await Wait("audio only submits an independent track and its own size", @"model.catalog.submission(prefs).request.audioTracks[2]===2 &&
                $('videos').children[1].querySelector('.fileSize').innerText==='≈ 8 MB'", 2);
            await OpenResultMedia();
            await ClickUI("#resetOutput");
            await ClickUI("#closeSide");
            await Wait("video mode restores the exact manual track", @"!model.side && !prefs.mode &&
                model.catalog.submission(prefs).request.formats[7]===2 && model.catalog.submission(prefs).request.audioTracks[2]===2 && model.catalog.selected.size===4 &&
                Math.abs($('videos').scrollTop-earlierTop)<2 && matchesColumns()", 3);
            await OpenResultMedia();
            await Script("$('codec').value='AV1';$('codec').dispatchEvent(new Event('change'))");
            await ClickUI("#closeSide");
            await Wait("missing preferred codec is explicit and manual choices take priority", @"prefs.codec==='AV1' &&
                knownCodecMenus() && $('videos').children[5].querySelector('.encoding .fixedFormat')?.innerText==='编码未知' &&
                $('videos').children[2].hasAttribute('data-no-codec') &&
                $('videos').children[2].querySelector('.encoding .selectedFormat').innerText.includes('无 AV1') &&
                !$('videos').children[6].hasAttribute('data-no-codec') && model.catalog.submission(prefs).request.formats[7]===2", 3);
            await Script("chooseTrack(3,'encoding',4)");
            await Wait("manual track can resolve a codec mismatch", @"!$('videos').children[2].hasAttribute('data-no-codec') &&
                model.catalog.submission(prefs).request.formats[3]===4 && matchesColumns()", 3);
            await Wait("manual fallback offers only the actual codecs", @"!$('videos').children[2].querySelector('.encoding option[value=""0""]')", 2);
            await OpenResultMedia();
            await ClickUI("#resetOutput");
            await ClickUI("#closeSide");
            await Script("$('videos').scrollTop=0;$('pageTitle').focus()");
            foreach (int width in new int[]{ 875, 866, 750, 742 }) {
                int chrome = Width - (int)(int.Parse(await Script("innerWidth")) * DeviceDpi / 96.0);
                Width = chrome + width * DeviceDpi / 96;
                await Task.Delay(220);
                await Wait("intermediate width " + width, @"fitsPage() && matchesColumns() && matchFormatFrames() &&
                    $('videos').children[1].querySelector('.audioTrack select').getClientRects().length &&
                    $('download').getBoundingClientRect().right<=innerWidth &&
                    centered($('filterBox')) && $('filterBox').getBoundingClientRect().right<=document.querySelector('#toolbar nav').getBoundingClientRect().left", 3);
            }
            Size = MinimumSize;
            await Task.Delay(360);
            await Wait("small results layout", "fitsPage() && matchesColumns() && centered($('filterBox')) && $('selection').getBoundingClientRect().bottom<=document.querySelector('footer').getBoundingClientRect().top+1");
            await Script("chooseTrack(2,'audioTrack',1)");
            await Wait("small window still offers usable audio selection", @"(()=>{
                const value=$('videos').children[1].querySelector('.audioTrack .selectedFormat');
                return value.innerText==='AAC 192 kbps' && value.scrollWidth<=value.clientWidth+1 && matchFormatFrames();
            })()", 2);
            await Script(@"clearPlan();receivePlan({id:model.catalog.id,ticket:planTicket,plan:{same:false,
                outputNeed:703594496,outputFree:182*1024**3,tempNeed:587202560,tempFree:42*1024**3,estimated:true,
                tempFolder:'C:\\Temp'}})");
            await Snapshot("02-small-results");
            await OpenPicker("#videos .result:nth-child(2) .audioTrack select","results-audio");
            await OpenPicker("#videos .result:nth-child(1) .quality select","results-quality");
            await Script(@"model.home.folder='D:\\YQ_Downloads';
                model.home.recentFolders=Array.from({length:10},(_,i)=>'E:\\课程资料\\'+('摄影基础课与后期处理\\'.repeat(i===9?7:1))+'第'+(i+1)+'讲')");
            await AskDownloadLocation();
            await Script("$('destinationSelect').focus();pressKey('End')");
            await Wait("narrow recent list scrolls to the last long location", @"listFits() && $('destinationList').scrollTop>0 &&
                $('destinationSelect').getAttribute('aria-activedescendant')==='destinationOption10' &&
                $('destinationOption10').getBoundingClientRect().bottom<=$('destinationList').getBoundingClientRect().bottom+1");
            await Snapshot("02-recent-long");
            await Script("pressKey('Enter');destinationPlan()");
            await Wait("long recent location wraps after selection", "destinationFits() && destination.folder.endsWith('第10讲')");
            await Script(@"setDestination('E:\\课程资料\\'+'摄影基础课与后期处理\\'.repeat(8)+'实操练习');destinationPlan()");
            await Wait("long path wraps with accessible actions", @"destinationFits() && !$('useDefaultFolder').hidden &&
                $('destinationPath').scrollWidth<=$('destinationPath').clientWidth+1");
            await Snapshot("02-destination-long");
            await ClickUI("#useDefaultFolder");
            await Wait("reset only restores dialog selection", "$('destinationPath').textContent===model.home.folder && $('useDefaultFolder').hidden");
            await Script("$('destinationDialog').dispatchEvent(new Event('cancel',{cancelable:true}))");
            await Wait("cancel event retains audio and results", @"!destination && !$('destinationDialog').open &&
                model.catalog.audioChoices.get(2)===1 && model.view==='results'");
            await Script("model.home.folder=layoutHome;model.home.recentFolders=layoutRecent");
            await OpenResultMedia();
            await Script("window.initialMediaLayout=mediaLayout()");
            await ClickUI("#withSubtitles");
            await Wait("narrow media controls fit without jumping", @"stableMedia() && fitsPage() &&
                $('subtitleOptions').scrollWidth<=$('subtitleOptions').clientWidth+1 &&
                $('subtitleHint').getBoundingClientRect().bottom<=$('contentOptions').getBoundingClientRect().top &&
                $('mediaOptions').getBoundingClientRect().bottom<=$('statusBar').getBoundingClientRect().top+1",3);
            await Snapshot("02-small-media");
            await Script("saveOption('theme','light')");
            await Snapshot("02-small-media-light");
            await Script("$('danmaku').click();$('danmakuOptions').scrollIntoView({block:'end'})");
            await Wait("format controls fit the narrow light window", @"['outputFormats','danmakuOptions'].every(id=>{
                const e=$(id);return e.scrollWidth<=e.clientWidth+1 && e.getBoundingClientRect().right<=innerWidth})",3);
            await Snapshot("02-small-formats-light");
            await Script("document.querySelector('.mediaScroll').scrollTop=0");
            int frame = Height - (int)(int.Parse(await Script("innerHeight")) * DeviceDpi / 96.0);
            foreach (int height in new[] { 480,530,625,675 }) {
                Height = frame + height * DeviceDpi / 96;
                await Task.Delay(200);
                await Wait("all groups fit the scroll area at height " + height, @"fitsPage() &&
                    ['outputFormats','subtitleOptions','danmakuOptions','contentOptions'].every(id=>
                        $(id).getClientRects().length && $(id).scrollWidth<=$(id).clientWidth+1) &&
                    document.querySelector('.mediaScroll').scrollTop===0",2);
            }
            Size = MinimumSize;
            await Task.Delay(250);
            await Script("saveOption('theme','dark')");
            await OpenPicker("#quality","small-quality");
            await ClickUI("#closeSide");
            await OpenResultMedia();
            await Wait("reopen at the top with applied settings", @"document.querySelector('.mediaScroll').scrollTop===0 &&
                $('withSubtitles').checked && $('modeVideo').checked && !$('subtitleOptions').hidden");
            await ClickUI("#resetOutput");
            await ClickUI("#generalTab");
            await ClickUI("#autoResolve");
            await Wait("automatic scope fits at minimum width", @"fitsPage() && !$('scopeOption').hidden &&
                $('scopeOption').scrollWidth<=$('scopeOption').clientWidth+1 &&
                document.querySelector('#side .rail').scrollWidth<=document.querySelector('#side .rail').clientWidth+1");
            await Snapshot("phase2-small-general");
            await OpenPicker("#resolveScope","scope-small");
            await ClickUI("#aboutTab");
            await Wait("about fits at minimum width", @"fitsPage() && !$('aboutOptions').hidden &&
                $('aboutOptions').scrollWidth<=$('aboutOptions').clientWidth+1 &&
                $('aboutUpdate').getBoundingClientRect().right<=innerWidth");
            await Snapshot("phase2-small-about");
            await ClickUI("#generalTab");
            await ClickUI("#autoResolve");
            await ClickUI("#closeSide");
            await Script(@"model.catalog.warning='部分链接没有返回完整资料。'.repeat(9);
                model.catalog.collection.intro='旅途的第一站，记录海边的光影和街道。'.repeat(6);
                showCollection(model.catalog);refreshResults();$('biliSummary').open=true;clearPlan()");
            await Wait("long messages leave the title and controls reachable", @"fitsPage() &&
                $('collectionTitle').getBoundingClientRect().top>=$('overview').getBoundingClientRect().top-1 &&
                $('selection').getBoundingClientRect().bottom<=$('statusBar').getBoundingClientRect().top+1 &&
                $('videos').clientHeight>=65 &&
                Math.abs($('all').getBoundingClientRect().top-$('download').getBoundingClientRect().top)<15", 3);
            await Script(@"receive({status:'catalog',id:'series',phase:'closed'});
                receive({status:'catalog',id:'two-seasons',phase:'results',items:[
                    {link:1,series:'秋天',title:'1 第一集',source:'www.bilibili.com',status:'pending'},
                    {link:2,series:'夏天',title:'1 第一集',source:'www.bilibili.com',status:'pending'}]})");
            await Wait("same site with different shows keeps both show names", @"$('videos').innerText.includes('秋天') &&
                $('videos').innerText.includes('夏天') && !$('videos').innerText.includes('www.bilibili.com') &&
                $('formatHeading').innerText==='状态' && !$('columns').querySelector('.encoding').getClientRects().length &&
                $('videos').innerText.includes('待解析') && fitsPage() && matchesColumns()", 3);
            // Closing a search clears its rows even if the next catalog reuses its ID.
            await Script(@"receive({status:'catalog',id:'two-seasons',phase:'closed'});
                receive({status:'catalog',id:'two-seasons',phase:'results',items:[
                    {link:1,title:'镜头一',source:'one.test',status:'pending'},
                    {link:2,title:'镜头二',source:'two.test',status:'pending'}]})");
            await Wait("mixed sources stay with their rows", @"$('overview').hidden && $('videos').innerText.includes('one.test') &&
                $('videos').innerText.includes('two.test') && !$('collectionTitle').textContent && fitsPage()");
            await Script(@"receive({status:'catalog',id:'two-seasons',phase:'closed'});
                addText(Array.from({length:50},(_,i)=>'https://example.test/video/'+(i+1)).join('\n'))");
            await Wait("50 links have a bounded editor", "fitsPage() && $('links').scrollHeight>$('links').clientHeight && $('compose').scrollHeight<=$('compose').clientHeight+1");
            await ClickUI("#clear");
            await ClickUI("#manager");
            await Wait("empty narrow manager", "managerToolbar() && fitsPage() && !$('emptyQueue').hidden && $('transfers').scrollHeight<=$('transfers').clientHeight+1");
            await Snapshot("02-empty");
            await Script("pressKey(',',true)");
            await Wait("manager settings keyboard shortcut", "model.side && toolbarButtons()==='' && !$('generalOptions').hidden");
            await Script("pressKey('Escape')");
            await Wait("manager restores visible focus", "managerToolbar() && document.activeElement===$('pageTitle')");
            await ClickUI("#backHome");
            await Script(@"model.previews=layoutRows.slice();
                receive({id:'demo',batch:1,reply:'startSelected',status:'downloading',links:8,completed:2,finished:[1,2],speed:6094848,folder:'D:\\视频\\摄影基础课',
                    items:['downloading','downloading','paused','queued','queued','queued'].map((status,i)=>({
                      status,link:i+3,size:layoutRows[i+2].options[0].size,format:'MP4',
                      bytes:[117338112,72351744,40894464][i]||0,speed:[3645440,2449408][i],eta:[18,56][i]}))})");
            await Wait("narrow transfer actions fit", @"managerToolbar() && fitsPage() && $('activeCount').textContent==='6' &&
                $('finishedCount').textContent==='2' && $('newBatch').getClientRects().length && $('batchSelect').clientWidth>70");
            await Snapshot("02-small-queue");
            await OpenPicker("#batchSelect","batch-select");
            // Capture only these synchronous button clicks. No synthetic batch
            // command should reach the live engine or change any on-disk task.
            await Script(@"window.beforePaging=model.state;
                window.queueClick=id=>{
                    const send=post;
                    try {
                        post=(action,data)=>{window.queueAction={action,...data};};
                        $(id).click();
                    } finally {post=send;}
                };
                window.pagingFits=()=>fitsPage() && managerToolbar() &&
                    ['prevPage','nextPage','queuePage','cancel','retryFailed','toggle'].every(id=>{
                        const el=$(id), r=el.getBoundingClientRect();
                        return r.width>0 && r.left>=0 && r.right<=innerWidth+1 &&
                            r.top>=$('queue').getBoundingClientRect().bottom-1 &&
                            r.bottom<=document.querySelector('footer').getBoundingClientRect().top+1 &&
                            el.scrollWidth<=el.clientWidth+1;
                    });
                window.pagedBatch={id:'demo',batch:1,status:'failed',links:52,waiting:52,pageSize:50,pages:2,
                    failed:1,paused:51,folder:beforePaging.folder};
                receive({...pagedBatch,page:1,items:Array.from({length:50},(_,i)=>({link:i+1,status:'paused'}))})");
            await Wait("first 50 waiting items and narrow queue controls fit", @"pagingFits() &&
                $('items').childElementCount===50 && $('activeCount').textContent==='52' &&
                $('queuePage').options.length===2 && $('queuePage').value==='1' &&
                $('prevPage').disabled && !$('nextPage').disabled && $('moreWaiting').hidden");
            await OpenPicker("#queuePage","queue-page");
            await Script(@"$('queue').scrollTop=$('queue').scrollHeight;queueClick('nextPage')");
            await Wait("next page targets the current batch", @"queueAction.action==='page' &&
                queueAction.id==='demo' && queueAction.page===2 && model.pending==='page'");
            await Script(@"receive({...pagedBatch,page:2,reply:'page',items:[
                {link:51,status:'failed',message:'网络中断，请重试。'},{link:52,status:'paused'}]})");
            await Wait("last page shows the error and keeps retry separate from manual pauses", @"!model.pending &&
                pagingFits() && $('items').childElementCount===2 && $('queue').scrollTop===0 &&
                $('queuePage').value==='2' && !$('prevPage').disabled && $('nextPage').disabled &&
                $('items').firstElementChild.dataset.link==='51' && !$('items').querySelector('.itemIssue').hidden &&
                $('items').querySelector('.itemIssue').textContent.includes('网络中断') &&
                $('items').lastElementChild.dataset.state==='paused' && !$('retryFailed').disabled &&
                $('retryFailed').textContent==='仅重试失败' && !$('toggle').disabled");
            await Snapshot("02-page-retry");
            await Script(@"receive({...pagedBatch,page:2,partial:true,items:[
                {link:51,status:'failed',partial:true,title:'摄影基础课',message:'部分完成，已保留视频，请重试未保存的字幕。'},
                {link:52,status:'paused'}]})");
            await Wait("partial media work stays independently retryable", @"pagingFits() && $('stage').textContent.includes('部分完成') &&
                $('items').querySelector('.itemIssue').textContent.includes('已保留视频') &&
                $('items').querySelector('.itemToggle').title.includes('仅重试') && !$('items').querySelector('.itemToggle').disabled",3);
            await Snapshot("02-partial-media");
            await Script(@"(()=>{const send=post;try {
                post=(action,data)=>{window.queueAction={action,...data};};
                $('items').querySelector('.itemToggle').click();
            } finally {post=send;}})()");
            await Wait("retry targets only the partial item", @"queueAction.action==='resumeItem' &&
                queueAction.id==='demo' && queueAction.link===51 && !model.pending",3);
            await Script("queueClick('retryFailed')");
            await Wait("retry only failed tasks targets the current batch", @"queueAction.action==='retryFailed' &&
                queueAction.id==='demo' && model.pending==='retryFailed'");
            await Script(@"receive({...beforePaging,reply:'retryFailed'})");
            await Wait("small batch hides pagination and retry controls", @"!model.pending && $('queuePages').hidden &&
                $('retryFailed').hidden && $('items').childElementCount===6 && $('finishedRows').childElementCount===2");
            Size = original;
            await Task.Delay(360);
            await Wait("wide transfer actions fit", @"managerToolbar() && fitsPage() && !$('queue').hidden && $('toolbar').offsetHeight<=52 &&
                Array.from($('transfers').querySelectorAll('.rail')).some(rail=>rail.offsetWidth<=195 || rail.offsetHeight<=44)");
            await Snapshot("01-manager");
            await Script("saveOption('theme','light')");
            await Snapshot("01-manager-light");
            await Wait("light transfer controls remain distinct", @"edgeContrast($('openBatch'))>=3 &&
                edgeContrast($('toggle'))>=3 && edgeContrast($('items').querySelector('.itemToggle'),$('queue'))>=3 && fitsPage()",3);
            await Script("saveOption('theme','dark')");
            await Script(@"model.previews=[{title:'傍晚的海岸线',duration:632}];
                window.demoB={id:'second',batch:2,links:1,completed:0,folder:'D:\\视频\\海岸线'};
                receive({...demoB,reply:'startSelected',status:'paused',paused:1,
                    items:[{link:1,status:'paused',format:'M3U8',size:164207002,bytes:9730785}]})");
            await Wait("paused batch uses the folder on its own row", @"managerToolbar() && $('stage').innerText.includes('02') &&
                $('stage').innerText.includes('已暂停') && $('openBatch').title.endsWith('海岸线') && !$('speed').innerText",3);
            await Snapshot("01-paused-manager");
            await Script(@"receive({...demoB,status:'downloading',links:38,
                items:[{link:1,status:'downloading',size:164207002,bytes:10000000}]})");
            await ClickUI("#backHome");
            await Wait("running batch summary centered, lower and slightly larger", @"centered($('batchNotice')) &&
                $('batchNotice').innerText==='共 2 批 · 下载中 2 · 剩余 44 项' &&
                parseFloat(getComputedStyle($('batchNotice')).fontSize)>=14 &&
                $('batchNotice').getBoundingClientRect().top-document.querySelector('.shortcuts').getBoundingClientRect().bottom>=28",3);
            await Snapshot("01-running-home");
            await ClickUI("#manager");
            await Script("receive({status:'removed',id:demoB.id})");
            await ClickUI("#finishedTab");
            await Wait("switch to saved items without affecting active tasks", "managerToolbar() && fitsPage() && $('finishedRows').childElementCount===2 && $('items').childElementCount===6 && $('cancel').hidden");
            await Snapshot("01-finished");
            await ClickUI("#clearDone");
            await Wait("clear receipts only", "!$('emptyQueue').hidden && model.state.completed===2 && $('activeCount').textContent==='6'");
            await ClickUI("#emptyAction");
            await Wait("return to active tasks", "!$('queue').hidden && $('items').childElementCount===6");
            await Script(@"receive({id:'demo',batch:1,status:'done',links:8,removed:6,completed:2,finished:[1,2],folder:'D:\\视频\\摄影基础课'})");
            await Wait("last unfinished removed after clearing earlier rows", "managerToolbar() && model.finished && !$('clearDone').hidden && !$('batchActions').hidden && !$('openBatch').disabled");
            await ClickUI("#activeTab");
            await Wait("finished batch folder stays available on empty active tab", @"managerToolbar() && $('emptyQueue').getClientRects().length &&
                $('stage').innerText.includes('下载已完成') && $('openBatch').getClientRects().length");
            await Script(@"try{for(let i=2;i<=20;i++){
                model.previews=[{title:layoutRows[(i-2)%layoutRows.length].title}];
                receive({id:'extra'+i,batch:i,reply:'startSelected',status:'queued',links:1000,completed:0,
                    folder:'D:\\视频\\批次'+i,items:[{link:1,status:'queued'}]});
            }}catch(e){testErrors.push(e.message)}");
            await Wait("long batch list scrolls to current job", @"fitsPage() && $('batchList').scrollTop>0 && $('batchList').childElementCount===20 &&
                $('batchList').lastElementChild.getBoundingClientRect().bottom<=$('batchList').getBoundingClientRect().bottom+2");
            await Script("receive(" + idle + ")");
            await Wait("layout test finished idle", "editing() && !model.submitted.length && !model.cleared.size && !testErrors.length");
        }
    }
}
#endif
