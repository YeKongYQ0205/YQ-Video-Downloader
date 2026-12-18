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

        private async Task TestSettingsDraft()
        {
            await Wait("settings draft starts on the home screen", "editing() && !model.pending");
            await Script(@"window.originalPreferences=JSON.stringify(prefs);
                window.changeSetting=(id,value)=>{$(id).value=value;$(id).dispatchEvent(new Event('change',{bubbles:true}))};
                window.settingsFit=()=>['downloadOptions','settingsActions','nameSequence','nameTokens','nameSeparators'].every(id=>{
                    const el=$(id);return !el.getClientRects().length||el.scrollWidth<=el.clientWidth+1;
                }) && $('applyOutput').getBoundingClientRect().bottom<=$('statusBar').getBoundingClientRect().top+1");
            await Wait("new application images loaded", "Array.from(document.querySelectorAll('img[src^=icon]')).every(i=>i.complete && i.naturalWidth>0)");
            await Snapshot("phase1-home");
            CaptureTrayMenu("tray-dark");
            await ClickUI("#settings");
            await Wait("initial settings fit", "settingsFit() && !settings.dirty && $('repeatPolicy').value==='ask'");
            await Snapshot("phase1-settings");
            await OpenPicker("#repeatPolicy","repeat-policy");
            await OpenPicker("#namePreset","naming-options");
            await Script("changeSetting('namePreset','course');changeSetting('repeatPolicy','match')");
            await ClickUI("#editName");
            await ClickUI("#nameSpec");
            await Wait("preset and file suffix", @"$('nameSequence').children.length===8 && $('naming').value==='{序号} - {标题} [{画质} {编码}]' &&
                $('namePreview').textContent.includes('01 - 夏日') && settings.dirty && settingsFit()");
            await ClickUI("#nameSequence button:nth-child(3)");
            await Snapshot("phase1-template");
            await ClickUI("#nameLeft");
            await Wait("moved token and literal", "$('naming').value.startsWith('{序号}{标题} - ')");
            await Script("document.activeElement.dispatchEvent(new KeyboardEvent('keydown',{key:'ArrowRight',bubbles:true}))");
            await Wait("keyboard reorders fields", "$('naming').value.startsWith('{序号} - {标题}')");
            await Script(@"window.dragName=(a,b)=>{
                const parts=$('nameSequence').children, start=parts[a], end=parts[b], dataTransfer=new DataTransfer();
                for (const [el,type] of [[start,'dragstart'],[end,'dragover'],[end,'drop'],[start,'dragend']])
                    el.dispatchEvent(new DragEvent(type,{dataTransfer,bubbles:true,cancelable:true}));
            };dragName(2,0)");
            await Wait("drag reorders fields", "$('naming').value.startsWith('{标题}{序号} - ')");
            await Script("dragName(0,2)");
            await Wait("drag restores original order", "$('naming').value.startsWith('{序号} - {标题}')");
            await ClickUI("#nameRemove");
            await ClickUI("#nameTokens button:nth-child(7)");
            await Wait("author token inserted", "$('naming').value.includes('{作者}') && !$('naming').value.includes('{标题}')");
            await ClickUI("#nameRaw");
            await Script("changeSetting('naming','{标题}/无效')");
            await Wait("invalid template blocks save", "$('applyOutput').disabled && $('namePreview').textContent.includes('特殊符号')");
            await ClickUI("#closeSide");
            await Wait("invalid leave cannot save", "$('leaveSettings').open && $('saveSettings').disabled");
            await ClickUI("#keepEditing");
            await Script("changeSetting('namePreset','episode')");
            await ClickUI("#nameRaw");
            await ClickUI("#nameSpec");
            await ClickUI("#mediaTab");
            await ClickUI("input[name=quality][value='720']+span");
            await ClickUI("#generalTab");
            await ClickUI("input[name=theme][value='light']+span");
            await ClickUI("#notify");
            await ClickUI("#downloadTab");
            await Wait("only live theme and sample change", @"JSON.stringify(prefs)===originalPreferences &&
                $('namePreview').textContent.includes('720P') && $('repeatPolicy').value==='match' && document.documentElement.dataset.theme==='light' &&
                document.querySelectorAll('#side .rail .modified').length===3");
            await Script("$('downloadOptions').scrollTop=$('downloadOptions').scrollHeight");
            await Snapshot("phase1-template-light");
            CaptureTrayMenu("tray-light");
            if (!settingsDirty) throw new System.Exception("Native close guard was not armed");
            Close();
            if (Visible || !tray.Visible) throw new System.Exception("X did not keep the draft in the tray");
            await Wait("hide to tray leaves the draft intact", "settings.dirty && !$('leaveSettings').open && $('notify').checked");
            trayMenu.Items[2].PerformClick();
            await Wait("tray exit protects unsaved settings", "$('leaveSettings').open && $('saveSettings').textContent.includes('继续')");
            // Reopen before the previous dialog's queued close event fires.
            await Script("$('keepEditing').click();$('closeSide').click()");
            await Wait("ordinary back protects settings", "$('leaveSettings').open");
            await Snapshot("phase1-leave");
            await ClickUI("#discardSettings");
            await Wait("discard restores original settings", "!model.side && !settings.dirty && JSON.stringify(prefs)===originalPreferences && document.documentElement.dataset.theme===prefs.theme");
            await ClickUI("#settings");
            await Script("changeSetting('repeatPolicy','copy');changeSetting('namePreset','archive')");
            await ClickUI("#closeSide");
            await ClickUI("#saveSettings");
            await Wait("save all on leave", @"!model.side && !settings.dirty && JSON.parse(localStorage.preferences).repeatPolicy==='copy' &&
                prefs.naming==='{标题} [{画质} {编码}]'");
            await ClickUI("#settings");
            await Wait("reopen with persisted preset", "$('namePreset').value==='archive' && $('repeatPolicy').value==='copy'");
            await ClickUI("#editName");
            await ClickUI("#nameDefault");
            await Script("changeSetting('repeatPolicy','ask');document.dispatchEvent(new KeyboardEvent('keydown',{key:'s',ctrlKey:true,bubbles:true}))");
            await Wait("control-S restores defaults", "!settings.dirty && JSON.stringify(prefs)===originalPreferences");
            await Script(@"window.savedHome={...model.home,status:'idle'};
                changeSetting('namePreset','course'); receive({status:'offline'})");
            await Wait("engine disconnect keeps draft editable", @"model.side && settings.dirty && document.body.dataset.page==='settings' &&
                model.screen==='setup' && $('namePreset').value==='course' && JSON.stringify(prefs)===originalPreferences",3);
            await Script("receive(savedHome)");
            await Wait("engine restore retains unsaved edits", "model.side && model.screen==='compose' && settings.dirty && $('namePreset').value==='course'");
            await ClickUI("#cancelOutput");
            await ClickUI("#closeSide");
            await TestProfilesAndAbout();
        }

        private async Task TestProfilesAndAbout()
        {
            await ClickUI("#settings");
            await ClickUI("#mediaTab");
            await Wait("download presets start with only the default", @"$('mediaPreset').options.length===1 &&
                $('mediaPreset').value==='standard' && $('mediaPreset').selectedOptions[0].textContent==='默认预设' &&
                $('removeProfile').hidden && !$('cover').checked && !$('withSubtitles').checked &&
                $('modeVideo').checked && $('audioQuality').value==='best' && !$('codec').value",3);
            await Snapshot("default-preset");
            await OpenPicker("#mediaPreset","default-preset-open");
            await OpenPicker("#codec","codec-open",true);
            await Wait("keyboard selection changes the draft", "$('codec').value==='H.264' && settings.dirty && model.side",3);
            await ClickUI("#resetOutput");
            await ClickUI("#generalTab");
            await Wait("X defaults to tray", "prefs.closeAction==='tray' && document.querySelector('input[name=closeAction][value=tray]').checked");
            await Snapshot("close-behavior");
            await ClickUI("input[name=closeAction][value=exit]+span");
            await Wait("X is a settings draft", "settings.dirty && $('generalTab').classList.contains('modified') && prefs.closeAction==='tray'");
            if (!closeToTray) throw new System.Exception("Unsaved close preference reached the host");
            await ClickUI("#cancelOutput");
            await Wait("cancelling X changes restores tray", "!settings.dirty && document.querySelector('input[name=closeAction][value=tray]').checked");
            await Wait("automatic resolution is opt-in", "!$('autoResolve').checked && $('scopeOption').hidden",3);
            await ClickUI("#autoResolve");
            await Script("changeSetting('resolveScope','all')");
            await Wait("all scope is a draft", "!prefs.autoResolve && !$('scopeOption').hidden && $('resolveHint').textContent.includes('全部')");
            await Snapshot("phase2-general");
            await ClickUI("#mediaTab");
            await ClickUI("input[name=quality][value='720']+span");
            await ClickUI("#withSubtitles");
            await Script("changeSetting('audioQuality','64')");
            await ClickUI("#cover");
            await Wait("custom label is not a second selectable preset", @"$('mediaPreset').value==='custom' &&
                $('mediaPreset').selectedOptions[0].hidden && $('mediaPreset').selectedOptions[0].disabled && !$('saveProfile').disabled");
            await ClickUI("#saveProfile");
            await Script("changeSetting('profileName','自定义')");
            await Wait("built-in custom label is reserved", "$('addProfile').disabled && $('profileError').textContent.includes('自定义')");
            await Script("changeSetting('profileName','  默认预设  ')");
            await Wait("preset names are unique", "$('profileDialog').open && $('addProfile').disabled && $('profileError').textContent.includes('已有')");
            await Script("changeSetting('profileName','我的网课')");
            await Snapshot("phase2-profile-dialog");
            await ClickUI("#addProfile");
            await Wait("profile remains in draft", @"!$('profileDialog').open && prefs.profiles.length===0 &&
                $('mediaPreset').selectedOptions[0].textContent==='我的网课' && !$('removeProfile').hidden");
            await ClickUI("#modeExtras+span");
            await Wait("attachments still hide media choices", "!$('audioQuality').getClientRects().length && $('cover').checked && $('subAuto').checked");
            await ClickUI("#modeAudio+span");
            await Wait("manual audio mode keeps bitrate choice", "$('modeAudio').checked && $('audioQuality').value==='64' && $('audioQuality').getClientRects().length");
            await Script("changeSetting('mediaPreset','standard')");
            await Wait("default clears only media choices and keeps the personal preset", @"$('mediaPreset').options.length===2 &&
                $('mediaPreset').options[0].textContent==='默认预设' && $('mediaPreset').options[1].textContent==='我的网课' &&
                $('modeVideo').checked && !document.querySelector('input[name=quality][value=best]').disabled &&
                document.querySelector('input[name=quality][value=best]').checked && $('audioQuality').value==='best' &&
                !$('codec').value && !$('cover').checked && !$('withSubtitles').checked && $('removeProfile').hidden &&
                $('autoResolve').checked && $('resolveScope').value==='all'");
            await Script("changeSetting('mediaPreset','mine-0')");
            await Wait("custom profile restores media only", @"$('audioQuality').value==='64' && $('cover').checked && $('subAuto').checked &&
                $('resolveScope').value==='all' && $('repeatPolicy').value==='ask' && !$('naming').value");
            await Wait("desktop video preset keeps subtitle choices and help above save bar", @"innerWidth<980 || innerHeight<670 ||
                ($('subtitleHint').getBoundingClientRect().bottom<=document.querySelector('.mediaActions').getBoundingClientRect().top &&
                document.querySelector('.mediaScroll').scrollTop===0)",3);
            await Snapshot("phase2-profile");
            await OpenPicker("#mediaPreset","profiles-open");
            await ClickUI("#aboutTab");
            await Wait("about uses live desktop version", @"$('aboutVersion').textContent.includes('v'+updates.version) &&
                $('aboutVersion').textContent.includes('免安装版') && $('aboutAutoUpdate').checked===prefs.autoUpdate");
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
            await Wait("update dialog shares draft", @"$('updateDialog').open && updates.phase==='current' &&
                $('autoUpdate').checked!==prefs.autoUpdate && $('autoUpdate').checked===$('aboutAutoUpdate').checked");
            await ClickUI("#autoUpdate");
            await Wait("update dialog restores preference", "$('aboutAutoUpdate').checked===prefs.autoUpdate && !$('aboutTab').classList.contains('modified')");
            await ClickUI("#closeUpdate");
            await ClickUI("#generalTab");
            await ClickUI("input[name=theme][value='light']+span");
            await ClickUI("#aboutTab");
            await Wait("light about page shares the theme", "document.documentElement.dataset.theme==='light' && !$('aboutOptions').hidden");
            await Snapshot("phase2-about-light");
            await ClickUI("#mediaTab");
            await OpenPicker("#audioQuality","audio-light");
            await ClickUI("#generalTab");
            await ClickUI("input[name=theme][value='dark']+span");
            await ClickUI("#aboutTab");
            await ClickUI("#aboutAutoUpdate");
            await ClickUI("#applyOutput");
            await Wait("all three settings persist", @"!settings.dirty && prefs.autoResolve && prefs.resolveScope==='all' &&
                prefs.autoUpdate!==JSON.parse(originalPreferences).autoUpdate && prefs.profiles.length===1 &&
                prefs.audioQuality==='64' && JSON.parse(localStorage.preferences).profiles[0].name==='我的网课'");
            await ClickUI("#closeSide");
            await ClickUI("#settings");
            await ClickUI("#mediaTab");
            await Wait("named preset survives reopening", "$('mediaPreset').value==='mine-0' && $('audioQuality').value==='64'");
            await ClickUI("#removeProfile");
            await ClickUI("#accept");
            await Wait("removing saved profile leaves current options intact", @"$('mediaPreset').value==='custom' && $('cover').checked &&
                $('audioQuality').value==='64' && prefs.profiles.length===1 && settings.dirty");
            await ClickUI("#cancelOutput");
            await ClickUI("#mediaTab");
            await Wait("cancel restores named preset", "$('mediaPreset').value==='mine-0' && !settings.dirty");
            await ClickUI("#removeProfile");
            await ClickUI("#accept");
            await ClickUI("#resetOutput");
            await Wait("removing the last personal preset and resetting leaves only default", @"$('mediaPreset').value==='standard' &&
                $('mediaPreset').options.length===1 && $('removeProfile').hidden");
            await ClickUI("#generalTab");
            await Script("changeSetting('resolveScope','selected')");
            await ClickUI("#autoResolve");
            await ClickUI("#aboutTab");
            await ClickUI("#aboutAutoUpdate");
            await ClickUI("#applyOutput");
            await Wait("reset preserves prior unrelated settings", "JSON.stringify(prefs)===originalPreferences && !settings.dirty");
            await ClickUI("#closeSide");
            await Script("saveOptions({profiles:[{name:'默认预设',mode:'audio',audioQuality:'64'}]})");
            await ClickUI("#settings");
            await ClickUI("#mediaTab");
            await Wait("an older personal preset with the default name remains distinguishable", @"$('mediaPreset').options.length===2 &&
                $('mediaPreset').options[1].textContent==='默认预设（个人）' && $('mediaPreset').value==='standard'");
            await Script("changeSetting('mediaPreset','mine-0')");
            await Wait("legacy personal preset can still be used", @"$('modeAudio').checked && $('audioQuality').value==='64' &&
                !$('removeProfile').hidden && prefs.profiles[0].name==='默认预设'");
            await ClickUI("#resetOutput");
            await Wait("reset leaves personal entry intact", @"$('mediaPreset').value==='standard' && $('mediaPreset').options.length===2 &&
                $('removeProfile').hidden && !settings.dirty");
            await ClickUI("#closeSide");
            await Script("saveOptions({profiles:[{name:'特别长的课程名称与视频编码及字幕封面下载预设',quality:'720'}]})");
            await ClickUI("#settings");
            await ClickUI("#mediaTab");
            await Script("changeSetting('mediaPreset','mine-0')");
            await OpenPicker("#mediaPreset","long-preset");
            await Wait("long profile fits while preserving full title", @"$('mediaPreset').title.endsWith('封面下载预设') &&
                $('mediaOptions').scrollWidth<=$('mediaOptions').clientWidth+1 && $('mediaPreset').getBoundingClientRect().right<=innerWidth &&
                $('mediaPreset').scrollWidth<=$('mediaPreset').clientWidth+1 &&
                $('mediaPreset').querySelector('selectedcontent').textContent===$('mediaPreset').title");
            await ClickUI("#resetOutput");
            await ClickUI("#closeSide");
            await Script("saveOptions({profiles:[]})");
            await Wait("saved options unchanged after compatibility test", "JSON.stringify(prefs)===originalPreferences");
        }

        // Exercise the actual WebView at the host's DPI without starting a download.
        private async Task TestLayouts()
        {
            await TestSettingsDraft();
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
                window.managerToolbar=()=>toolbarButtons()==='openFolder' && !$('openFolder').disabled &&
                    $('openFolder').title.endsWith(model.home.folder) && $('openFolder').getBoundingClientRect().left>innerWidth/2 &&
                    $('backHome').getClientRects().length && !$('resultsFolder').getClientRects().length;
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
            await Wait("aligned results columns", "fitsPage() && matchesColumns() && model.catalog.selected.size===4");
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
            await Wait("destination shows count, plan and disk, no task created", @"destinationFits() && !batches.size &&
                $('destinationSummary').textContent.includes('已选 4 项') && $('destinationSpace').textContent.includes('剩余空间 182 GB')");
            await Snapshot("01-destination");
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
            await ClickUI("#outputOptions");
            await ClickUI("#modeAudio+span");
            await ClickUI("#generalTab");
            await ClickUI("#mediaTab");
            await Wait("draft survives tab changes but has not affected the catalog", "$('modeAudio').checked && !prefs.mode");
            await Script("pressKey('Escape')");
            await Wait("escape protects the draft", "$('leaveSettings').open && model.side && !prefs.mode");
            await ClickUI("#keepEditing");
            await Wait("continued draft retained", "$('modeAudio').checked && !$('leaveSettings').open");
            await ClickUI("#closeSide");
            await ClickUI("#discardSettings");
            await Wait("explicit discard preserves exact list position", @"!prefs.mode && model.catalog.choices.get(7)===2 &&
                Math.abs($('videos').scrollTop-earlierTop)<2 && document.activeElement===$('outputOptions')");
            await ClickUI("#outputOptions");
            await Wait("fresh settings open from saved state", "$('modeVideo').checked && !$('codec').disabled");
            await Snapshot("01-media");
            await ClickUI("#cancelOutput");
            await ClickUI("#outputOptions");
            await ClickUI("#modeAudio+span");
            await ClickUI("#cover");
            await ClickUI("#applyOutput");
            await Wait("audio mode retains the selected episodes and hides video controls", @"!model.side && prefs.mode==='audio' &&
                $('outputLabel').textContent==='音频＋附件' && model.catalog.selected.size===4 &&
                !$('videos').querySelector('.encoding').getClientRects().length && matchesColumns() &&
                !model.catalog.submission(prefs).request.formats");
            await Script("chooseTrack(2,'audioTrack',2)");
            await Wait("audio only submits an independent track and its own size", @"model.catalog.submission(prefs).request.audioTracks[2]===2 &&
                $('videos').children[1].querySelector('.fileSize').innerText==='≈ 8 MB'", 2);
            await ClickUI("#outputOptions");
            await ClickUI("#resetOutput");
            await ClickUI("#applyOutput");
            await Wait("video mode restores the exact manual track", @"!model.side && !prefs.mode &&
                model.catalog.submission(prefs).request.formats[7]===2 && model.catalog.submission(prefs).request.audioTracks[2]===2 && model.catalog.selected.size===4 &&
                Math.abs($('videos').scrollTop-earlierTop)<2 && matchesColumns()", 3);
            await ClickUI("#outputOptions");
            await Script("$('codec').value='AV1';$('codec').dispatchEvent(new Event('change'))");
            await ClickUI("#applyOutput");
            await Wait("missing preferred codec is explicit and manual choices take priority", @"prefs.codec==='AV1' &&
                knownCodecMenus() && $('videos').children[5].querySelector('.encoding .fixedFormat')?.innerText==='编码未知' &&
                $('videos').children[2].hasAttribute('data-no-codec') &&
                $('videos').children[2].querySelector('.encoding .selectedFormat').innerText.includes('无 AV1') &&
                !$('videos').children[6].hasAttribute('data-no-codec') && model.catalog.submission(prefs).request.formats[7]===2", 3);
            await Script("chooseTrack(3,'encoding',4)");
            await Wait("manual track can resolve a codec mismatch", @"!$('videos').children[2].hasAttribute('data-no-codec') &&
                model.catalog.submission(prefs).request.formats[3]===4 && matchesColumns()", 3);
            await Wait("manual fallback offers only the actual codecs", @"!$('videos').children[2].querySelector('.encoding option[value=""0""]')", 2);
            await ClickUI("#outputOptions");
            await ClickUI("#resetOutput");
            await ClickUI("#applyOutput");
            await Script("$('videos').scrollTop=0;$('pageTitle').focus()");
            foreach (int width in new int[]{ 875, 866, 750, 742 }) {
                int chrome = Width - (int)(int.Parse(await Script("innerWidth")) * DeviceDpi / 96.0);
                Width = chrome + width * DeviceDpi / 96;
                await Task.Delay(220);
                await Wait("intermediate width " + width, @"fitsPage() && matchesColumns() && matchFormatFrames() &&
                    $('videos').children[1].querySelector('.audioTrack select').getClientRects().length &&
                    $('download').getBoundingClientRect().right<=innerWidth &&
                    $('outputOptions').getBoundingClientRect().left>=$('reviewLine').getBoundingClientRect().right-1", 3);
            }
            Size = MinimumSize;
            await Task.Delay(360);
            await Wait("small results layout", "fitsPage() && matchesColumns() && $('selection').getBoundingClientRect().bottom<=document.querySelector('footer').getBoundingClientRect().top+1");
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
            await ClickUI("#outputOptions");
            await ClickUI("#withSubtitles");
            await Wait("narrow video controls and actions fit", @"fitsPage() &&
                $('applyOutput').getBoundingClientRect().bottom<=$('statusBar').getBoundingClientRect().top");
            await Snapshot("02-small-media");
            await OpenPicker("#mediaPreset","small-preset");
            await ClickUI("#cancelOutput");
            await ClickUI("#outputOptions");
            await Wait("reopen at the top of the saved settings", @"document.querySelector('.mediaScroll').scrollTop===0 &&
                !$('withSubtitles').checked && $('modeVideo').checked && $('subtitleOptions').hidden");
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
            await ClickUI("#cancelOutput");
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
            await Wait("manager settings keyboard shortcut", "model.side && toolbarButtons()==='' && !$('downloadOptions').hidden");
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
                window.pagingFits=()=>fitsPage() &&
                    ['prevPage','nextPage','queuePage','openBatch','cancel','retryFailed','toggle'].every(id=>{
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
            await ClickUI("#finishedTab");
            await Wait("switch to saved items without affecting active tasks", "managerToolbar() && fitsPage() && $('finishedRows').childElementCount===2 && $('items').childElementCount===6 && $('cancel').hidden");
            await Snapshot("01-finished");
            await ClickUI("#clearDone");
            await Wait("clear receipts only", "!$('emptyQueue').hidden && model.state.completed===2 && $('activeCount').textContent==='6'");
            await ClickUI("#emptyAction");
            await Wait("return to active tasks", "!$('queue').hidden && $('items').childElementCount===6");
            await Script(@"receive({id:'demo',batch:1,status:'done',links:8,removed:6,completed:2,finished:[1,2],folder:'D:\\视频\\摄影基础课'})");
            await Wait("last unfinished removed after clearing earlier rows", "managerToolbar() && model.finished && !$('clearDone').hidden && !$('batchActions').hidden && !$('openBatch').disabled");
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
