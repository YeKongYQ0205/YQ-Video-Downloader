// Included only in the test executable. The public release has no scripting
// endpoint, test URLs, profile override, or remote-debugging switch.
using System;
using System.Diagnostics;
using System.Drawing;
using System.IO;
using System.Threading.Tasks;
using System.Windows.Forms;
using Microsoft.Web.WebView2.Core;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private string phase;
        private string testServer;
        private bool TestMaintenance() { return !Environment.GetEnvironmentVariable("YQ_TEST_PHASE").StartsWith("online-"); }

        private void Log(string line)
        {
            File.AppendAllText(Path.Combine(Program.Profile, phase + ".txt"), line + Environment.NewLine);
        }

        private async Task<string> Script(string script)
        {
            return await web.CoreWebView2.ExecuteScriptAsync(script);
        }

        private async Task Wait(string name, string condition, int seconds = 18)
        {
            var timer = Stopwatch.StartNew();
            while (timer.Elapsed.TotalSeconds < seconds)
            {
                if (await Script("Boolean(" + condition + ")") == "true")
                {
                    Log("OK  " + name);
                    return;
                }
                await Task.Delay(100);
            }
            throw new Exception("Timed out: " + name);
        }

        private async Task ClickUI(string selector)
        {
            string el = "document.querySelector(" + json.Serialize(selector) + ")";
            if (await Script("Boolean(" + el + " && !" + el + ".disabled && " + el + ".getClientRects().length)") != "true")
                throw new Exception("Cannot click " + selector);
            await Script(el + ".click()");
        }

        private async Task AskDownloadLocation()
        {
            await ClickUI("#download");
            await Wait("confirm location before starting a new batch", @"$('destinationDialog').open &&
                $('destinationPath').textContent===model.home.folder && !$('rememberFolder').checked &&
                !$('confirmDestination').disabled && !$('browseDestination').disabled && !model.pending && model.view==='results'");
        }

        private async Task DownloadSelection()
        {
            await AskDownloadLocation();
            await ClickUI("#confirmDestination");
        }

        private async Task CaptureTestFrame(Microsoft.Web.WebView2.WinForms.WebView2 view, MemoryStream png, string name)
        {
            // After returning from the tray a static WebView can leave the
            // capture waiting for a frame. Keep one request in flight.
            var capture=view.CoreWebView2.CapturePreviewAsync(CoreWebView2CapturePreviewImageFormat.Png,png);
            if (await Task.WhenAny(capture,Task.Delay(2500))!=capture)
            {
                Log("Waiting for "+name+" client "+ClientSize+" bounds "+view.Bounds+
                    " visible "+view.Visible+" state "+WindowState+" DPI "+DeviceDpi);
                view.Invalidate(true);
                view.Update();
                if (await Task.WhenAny(capture,Task.Delay(1000))!=capture && Visible && WindowState==FormWindowState.Normal)
                {
                    var before=Size;
                    try { Size=new Size(before.Width+2,before.Height); }
                    finally { Size=before; }
                }
                if (await Task.WhenAny(capture,Task.Delay(10000))!=capture)
                    throw new TimeoutException("WebView capture timed out: "+name);
            }
            await capture;
            png.Position=0;
        }

        private async Task Snapshot(string name)
        {
            await Task.Delay(330);
            using (var png = new MemoryStream())
            {
                await CaptureTestFrame(web,png,name);
                using (var image=new Bitmap(png))
                    if (image.Width<1 || image.Height<1) throw new Exception("Empty screenshot: "+name);
                File.WriteAllBytes(Path.Combine(Program.Profile,name+".png"),png.ToArray());
            }
        }

        private async Task SwitchEditedSearch()
        {
            await Wait("previous edits survive the next search",
                "model.view==='search' && model.catalog?.edited && $('stopSearch').textContent==='查看结果' && !$('stopSearch').disabled",35);
            await ClickUI("#stopSearch");
            await Wait("switching away from previous choices needs confirmation",
                "$('confirm').open && model.confirm.type==='searchReplace' && model.catalog.edited && $('accept').textContent==='打开结果'");
            await ClickUI("#accept");
        }

        private async Task Search(string paths, int count)
        {
            string input = testServer + paths.Replace("\n", "\n" + testServer);
            bool changingEditedList = await Script("!!model.catalog?.edited") == "true";
            await Script("window.previousSearchID=model.catalog?.id;$('links').value=" + json.Serialize(input) + ";$('links').dispatchEvent(new Event('input'))");
            await ClickUI("#start");
            if (changingEditedList) await SwitchEditedSearch();
            await Wait("search " + count, "model.view==='results' && model.catalog?.phase==='results' && model.catalog.id!==previousSearchID && $('videos').childElementCount===" + count);
        }

        private async void RunTests()
        {
            phase = Environment.GetEnvironmentVariable("YQ_TEST_PHASE");
            try
            {
                if (phase == "wake") throw new Exception("Unexpected second download window");
                Log("Loaded desktop UI");
                if (!Visible || !tray.Visible || tray.Icon==null || tray.ContextMenuStrip!=trayMenu)
                    throw new Exception("Main window, tray icon or menu unavailable at startup");
                Log("OK  main window, tray icon and menu available before the first user action");
                if (phase.StartsWith("douyin") && phase!="douyin-live") ServeSpaceImages("https://p3.douyinpic.com/");
                if (phase == "installed")
                {
                    await InstalledSession();
                    return;
                }
                if (phase=="engine-offline"){
                    await TestOfflineChecks();
                    Log("PASS");
                    exitConfirmed=true;
                    Close();
                    return;
                }
                await Wait("engine connected", "model.screen!=='setup'");
                if (phase=="renderer-exit"){
                    Fail("renderer-exit");
                    return;
                }
                await Script("window.testErrors=[]; window.addEventListener('error', e=>testErrors.push(e.message));");
                testServer = "http://127.0.0.1:" + File.ReadAllText(Path.Combine(Program.Profile, "port.txt"));
                if (phase=="diagnostics")
                {
                    await TestDiagnostics();
                    Log("PASS");
                    exitConfirmed=true;
                    Close();
                    return;
                }
                if (phase=="resolution")
                {
                    await TestWebsiteRecovery();
                    await Wait("no resolution renderer errors", "testErrors.length===0");
                    Log("PASS");
                    exitConfirmed=true;
                    Close();
                    return;
                }
                if (phase.StartsWith("search-",StringComparison.Ordinal))
                {
                    await TestSearchQueue();
                    return;
                }
                if (phase == "episodes" || phase == "local-history" || phase == "history-restart" || phase == "queue-v14" || phase == "recovery")
                {
                    if (phase == "episodes") await TestEpisodes();
                    else if (phase == "queue-v14") await TestQueueControl();
                    else if (phase == "recovery") await TestNetworkRecovery();
                    else await TestDownloadHistory();
                    await Wait("no episode renderer errors", "testErrors.length===0");
                    Log("PASS");
                    exitConfirmed = true;
                    Close();
                    return;
                }
                if (phase == "follow-live" || phase == "follow-restart")
                {
                    await TestFollowLive();
                    await Wait("no follow recording renderer or privacy errors", "testErrors.length===0 && !privateLeak");
                    Log("PASS");
                    exitConfirmed = true;
                    Close();
                    return;
                }
                if (phase == "space" || phase == "space-restart" || phase == "space-migrate" || phase == "space-live")
                {
                    await TestSpaceFlow();
                    await Wait("no account browser errors", "testErrors.length===0");
                    Log("PASS");
                    exitConfirmed = true;
                    Close();
                    return;
                }
                if (phase == "multi")
                {
                    await TestMultipleBatches();
                    return;
                }
                if (phase == "media" || phase == "tracks" || phase == "layout" || phase == "plan" || phase == "multi-restart" || phase == "douyin" || phase.StartsWith("douyin-") || phase == "drops" || phase == "folders" || phase == "batch-folders" || phase == "login" || phase == "login-live" || phase == "destination" || phase == "destination-restart")
                {
                    if (phase == "media") await TestMediaOptions();
                    else if (phase == "destination" || phase == "destination-restart") await TestDownloadDestination();
                    else if (phase == "tracks") await TestAudioTracks();
                    else if (phase == "layout")
                    {
                        await TestLayouts();
                        Close();
                        if (Visible || !tray.Visible) throw new Exception("Idle window did not hide to tray");
                        trayMenu.Items[0].PerformClick();
                        if (!Visible || !tray.Visible) throw new Exception("Tray restore lost the main window or icon");
                        await ClickUI("#settings");
                        await ClickUI("#aboutTab");
                        // Stale view state must not allow a portable copy to launch another installation.
                        await Script("receiveUpdate({phase:'info',version:updates.version,installed:true})");
                        await ClickUI("#uninstall");
                        await ClickUI("#reviewUninstall");
                        await Wait("missing local uninstaller clears stale entry", @"!updates.installed && $('uninstallRow').hidden &&
                            !$('uninstallDialog').open && $('note').textContent.includes('没有找到卸载程序')");
                        if (uninstallTicket != null || Program.AfterExit != null) throw new Exception("Unexpected maintenance handoff");
                        await Script("note()");
                        await ClickUI("#generalTab");
                        await ClickUI("input[name=closeAction][value=exit]+span");
                        await Wait("explicit exit while idle", "prefs.closeAction==='exit'");
                        await Snapshot("close-exit");
                        if (closeToTray || exitConfirmed) throw new Exception("Unexpected idle exit guard");
                    }
                    else if (phase == "plan") await TestPlans();
                    else if (phase == "multi-restart") await TestMultipleRestart();
                    else if (phase == "douyin-live") await TestLiveDouyin();
                    else if (phase == "douyin-embedded") await TestEmbeddedDouyin();
                    else if (phase == "douyin-record") await TestRecording();
                    else if (phase == "douyin-timer") await TestLiveTimer();
                    else if (phase == "douyin-works") await TestDouyinWorks();
                    else if (phase == "douyin-gallery") await TestLargeGallery();
                    else if (phase == "douyin") await TestDouyin();
                    else if (phase == "douyin-pause") await TestDouyinPause();
                    else if (phase == "douyin-resume") await TestDouyinResume();
                    else if (phase == "drops") await TestLinkDrops();
                    else if (phase == "folders") await TestFolderPicker();
                    else if (phase == "batch-folders") await TestBatchFolders();
                    else if (phase == "login-live") await TestLiveQr();
                    else await TestBiliSession();
                    await Wait("no renderer errors", "testErrors.length===0");
                    Log("PASS");
                    // End the layout case with an ordinary X after saving the exit preference.
                    exitConfirmed = phase != "layout";
                    Close();
                    if (!closing) throw new Exception("Idle window did not exit");
                }
                else if (phase.StartsWith("online-")) await OnlineSession();
                else if (phase == "first") await FirstSession();
                else await SecondSession();
                return;
            }
            catch (Exception ex)
            {
                Log("FAIL " + ex.Message + Environment.NewLine + ex.StackTrace);
            }
            try
            {
                Log(await Script("JSON.stringify({screen:model.screen,state:model.state.status,batches:batches.size,phase:model.catalog?.phase,errors:window.testErrors,notice:$('note').textContent})"));
                if (phase != "login-live" && phase != "douyin-live") await Snapshot("failure");
            }
            catch { }
            Environment.ExitCode = 1;
            exitConfirmed = true;
            Close();
        }

        private async Task TestWebsiteRecovery()
        {
            await Wait("ready to test batch resolution", "editing() && !model.pending");
            await Script("saveOptions({autoResolve:false,mode:'',quality:'best',audioQuality:'best',concurrency:4})");
            await Search("/quality.m3u8\n/dash/tracks.mpd\n/暂时不可用.m3u8\n/需确认权限.m3u8",4);
            await ClickUI("#all");
            await ClickUI("#resolve");
            await Wait("retry waits without marking the temporary failure as final",
                @"model.catalog.retryRound===1 && model.catalog.completed===3 && model.catalog.total===4 &&
                $('resultCount').textContent.includes('自动重试') && $('videos').children[2].innerText.includes('重试中')",45);
            await Snapshot("resolution-retry");
            await Wait("temporary failure recovered, access denial reported",
                @"model.catalog.phase==='resolved' && model.catalog.completed===4 && model.catalog.items[2].status==='resolved' &&
                model.catalog.items[2].attempt===2 && model.catalog.items[3].status==='error' && $('resolve').innerText.includes('重试失败 1 项')",35);
            await Script(@"for (const query of ['.result:first-child .quality select','.result:nth-child(2) .audioTrack select']) {
                const control=document.querySelector('#videos '+query);
                control.value='2';control.dispatchEvent(new Event('change',{bubbles:true}));
            }");
            await ClickUI("#videos .result:nth-child(4) .rowToggle");
            await Wait("failure details explain access and selections remain editable",
                @"$('videos').children[3].querySelector('.rowDetails').innerText.includes('权限') &&
                model.catalog.choices.get(1)===2 && model.catalog.audioChoices.get(2)===2");
            await Snapshot("resolution-manual");
            File.WriteAllText(Path.Combine(Program.Profile,"allow-retry"),"ok");
            await ClickUI("#resolve");
            await Wait("manual retry verified exactly one row and kept quality and audio",
                @"model.catalog.phase==='resolved' && model.catalog.total===1 && model.catalog.items.every(i=>i.status==='resolved') &&
                model.catalog.selected.size===4 && model.catalog.choices.get(1)===2 && model.catalog.audioChoices.get(2)===2 &&
                model.catalog.submission(prefs).request.formats[1]===2 && model.catalog.submission(prefs).request.audioTracks[2]===2",35);
            await Snapshot("resolution-recovered");
            await ClickUI("#edit");
            await Wait("return to link input", "editing()");
            await Search("/one.mp4\n/等待重试.m3u8",2);
            await ClickUI("#all");
            await ClickUI("#resolve");
            await Wait("second backoff reached","model.catalog.retryRound===2 && model.catalog.completed===1",40);
            await ClickUI("#resolve");
            await Wait("stopped retry keeps successful item", @"model.catalog.phase==='results' &&
                model.catalog.items[0].status==='resolved' && model.catalog.items[1].status==='pending' &&
                $('resolve').innerText.includes('解析剩余 1 项')");
            await Task.Delay(3400);
            await Wait("no late update after stop","model.catalog.phase==='results' && !model.pending && !model.catalog.retryRound");
        }

        private async Task TestAudioTracks()
        {
            int batch=0;
            foreach (string name in new[] { "highest", "lower", "separate", "automatic" })
            {
                await Wait("ready for DASH selection", "editing() && model.home.canPlan");
                await Script("saveOption('naming','"+name+"-{序号}')");
                await Search(name=="automatic"?"/dash/auto/tracks.mpd":"/dash/tracks.mpd",1);
                await ClickUI("#all");
                await OpenResultMedia();
                await ClickUI("#resetOutput");
                if (name=="separate" || name=="automatic")
                {
                    await ClickUI("#modeAudio+span");
                    await ClickUI("#modeVideo+span");
                    await ClickUI("#saveImages+span");
                }
                await ClickUI("#closeSide");
                if (name=="automatic")
                    await Wait("unresolved audio-only job uses the automatic track", @"prefs.mode==='audio' && review &&
                        !model.catalog.submission(prefs).request.audioTracks && !review.duplicates?.length");
                else
                {
                    await ClickUI("#resolve");
                    await Wait("DASH exposes both available audio tracks", @"model.catalog.phase==='resolved' &&
                        document.querySelector('.audioTrack select')?.options.length===2 &&
                        document.querySelector('.audioTrack select').value==='1' &&
                        document.querySelector('.audioTrack .selectedFormat').innerText==='AAC 192 kbps' && review",30);
                }
                if (name=="lower")
                {
                    await Wait("identical DASH rendition verified from receipt", @"review?.matches?.[0]?.status==='same' &&
                        review.matches[0].height===270 && review.matches[0].savedHeight===270");
                    await AskDownloadLocation();
                    await Wait("per-batch override available", "!$('batchRepeat').hidden && review?.matches?.length===1");
                    await Script("$('batchPolicy').value='match';$('batchPolicy').dispatchEvent(new Event('change'))");
                    await Wait("preview skips only this batch", "review?.allSkipped && !prefs.repeatPolicy && $('confirmDestination').innerText.includes('全部跳过')");
                    await ClickUI("#confirmDestination");
                    await Wait("automatic skip creates no empty batch", @"!destination && !model.pending && !$('repeatDialog').open &&
                        model.view==='results' && model.catalog.selected.size===1 && batches.size===1 && !prefs.repeatPolicy");
                }
                if (name=="lower" || name=="separate")
                {
                    await Script(@"(()=>{const el=document.querySelector('.audioTrack select');
                        el.value='2';el.dispatchEvent(new Event('change',{bubbles:true}));})()");
                    await Wait("alternate audio chosen without a false duplicate", @"review && !review.duplicates?.length &&
                        document.querySelector('.audioTrack .selectedFormat').innerText==='AAC 64 kbps' &&
                        model.catalog.submission(prefs).request.audioTracks[1]===2",5);
                    await ClickUI("#toolbarSettings");
            await ClickUI("#downloadTab");
                    await ClickUI("#nameRaw");
                    await Script("$('naming').value='{序号} {标题} {画质} {编码} {音质} {来源}';$('naming').dispatchEvent(new Event('input'))");
                    await Wait("actual selection preview reflects manual audio", @"$('namePreview').textContent.includes('本批首项') &&
                        $('namePreview').textContent.includes('AAC 64 kbps') && $('namePreview').textContent.includes('127.0.0.1')");
                    await Snapshot("phase1-"+name+"-preview");
                    await Script("$('naming').value='"+name+"-{序号}';$('naming').dispatchEvent(new Event('input'))");
                    await ClickUI("#closeSide");
                }
                await DownloadSelection();
                ++batch;
                await Wait("saved DASH "+name, "model.state.status==='done' && batches.size==="+batch+" && model.state.completed===1",40);
                if (name!="automatic") await ClickUI("#backHome");
            }
            await TestResolutionPreferences();
        }

        private async Task TestResolutionPreferences()
        {
            await ClickUI("#backHome");
            await Wait("ready for auto selection", "editing()");
            await Script(@"saveOptions({autoResolve:true,resolveScope:'selected',mode:'',audioQuality:'64',naming:'pref-{序号}-{音质}'})");
            await Search("/dash/first/tracks.mpd\n/dash/next/tracks.mpd",2);
            await Task.Delay(500);
            await Wait("no unrelated resolution without selection", "model.catalog.phase==='results' && !model.catalog.selected.size");
            await Script("(()=>{const box=document.querySelector('#videos .result:first-child .pick');box.click();box.click()})()");
            await Task.Delay(550);
            await Wait("unchecking promptly cancels pending auto work", @"model.catalog.phase==='results' &&
                !model.catalog.selected.size && model.catalog.items.every(i=>i.status==='pending')");
            await ClickUI("#videos .result:first-child .pick");
            await Wait("selected-only resolves one and preserves unselected", @"model.catalog.phase==='resolved' &&
                model.catalog.items[0].status==='resolved' && model.catalog.items[1].status==='pending' &&
                document.querySelector('.audioTrack select').value==='2' && model.catalog.selected.size===1 &&
                model.catalog.submission(prefs).request.audioTracks[1]===2 && review?.example?.includes('64 kbps')",30);
            await Script(@"(()=>{const audio=document.querySelector('.audioTrack select');
                audio.value='1';audio.dispatchEvent(new Event('change',{bubbles:true}))})()");
            await ClickUI("#videos .result:nth-child(2) .pick");
            await Wait("new auto resolution preserves manual audio on the first item", @"model.catalog.phase==='resolved' &&
                model.catalog.items[1].status==='resolved' && model.catalog.audioChoices.get(1)===1 &&
                model.catalog.submission(prefs).request.audioTracks[1]===1 && model.catalog.submission(prefs).request.audioTracks[2]===2 &&
                $('resolve').innerText.includes('2')",30);
            await Snapshot("phase2-audio");
            await Script("$('filter').value='no matching text';$('filter').oninput()");
            await Wait("hidden selection is explicit", "$('selectedCount').textContent.includes('隐藏 2') && model.catalog.selected.size===2");
            await Script("$('filter').value='';$('filter').oninput()");
            await ClickUI("#videos .result:first-child .pick");
            await DownloadSelection();
            await Wait("preference applied to video download", "model.state.status==='done' && batches.size===5 && model.state.completed===1",45);
            await ClickUI("#backHome");
            await Script("saveOptions({autoResolve:false,mode:'audio',naming:'sound-{序号}-{音质}'})");
            await Search("/dash/pref-audio/tracks.mpd",1);
            await ClickUI("#all");
            await Wait("no auto inspection with setting off", "model.catalog.phase==='results' && model.catalog.items[0].status==='pending'");
            await ClickUI("#download");
            await Wait("download checks audio preference before asking for destination", @"$('destinationDialog').open &&
                model.catalog.phase==='resolved' && model.catalog.submission(prefs).request.audioTracks[1]===2 &&
                $('destinationExample').textContent.includes('64 kbps') && batches.size===5",35);
            await ClickUI("#confirmDestination");
            await Wait("audio-only download uses the preferred track", "model.state.status==='done' && batches.size===6 && model.state.completed===1",45);
            await ClickUI("#backHome");
            await Script("saveOptions({autoResolve:true,resolveScope:'all',mode:'',audioQuality:'best',naming:''})");
            await Search("/dash/scope1/tracks.mpd\n/dash/scope2/tracks.mpd",2);
            await Wait("all auto scope starts without checking rows", "model.catalog.phase==='resolving' && model.catalog.resolving.size===2 && !model.catalog.selected.size",8);
            await ClickUI("#resolve");
            await Wait("automatic resolution stops", "model.catalog.phase==='results' && !model.pending && model.catalog.autoPaused");
            await ClickUI("#all");
            await Task.Delay(750);
            await Wait("automatic stop sticks across selection changes", "model.catalog.phase==='results' && model.catalog.selected.size===2 && !destination && batches.size===6",3);
            await ClickUI("#edit");
            await Wait("editing again after stop keeps current selection", "editing() && model.catalog?.selected.size===2");
            await Search("/dash/scope3/tracks.mpd\n/dash/scope4/tracks.mpd",2);
            await Wait("next list auto resolves everything without starting a batch", @"model.catalog.phase==='resolved' &&
                model.catalog.items.every(i=>i.status==='resolved') && !model.catalog.selected.size && !destination && batches.size===6",40);
            await Script("saveOptions({autoResolve:false,resolveScope:'selected'})");
        }

        private async Task TestMediaOptions()
        {
            await Wait("ready for media options","editing() && model.home.canPlan");
            await ClickUI("#settings");
            await ClickUI("#mediaTab");
            await Wait("download content replaces the settings pane without a dialog",
                "model.side && !$('mediaOptions')?.hidden && $('downloadOptions').hidden && !document.querySelector('dialog[open]')", 3);
            await ClickUI("#resetOutput");
            await Script("$('codec').value='AV1';$('codec').dispatchEvent(new Event('change'))");
            await ClickUI("#modeAudio+span");
            await Wait("audio can accompany a video", @"prefs.extraAudio && !prefs.mode &&
                !$('videoFormatRow').hidden && !$('audioFormatRow').hidden && !$('subtitleOptions').hidden",3);
            await ClickUI("#modeVideo+span");
            await ClickUI("#saveImages+span");
            await Wait("audio alone leaves video preferences visible but unused", @"prefs.mode==='audio' && !prefs.extraAudio && !prefs.saveImages &&
                !$('videoFormatRow').hidden && !$('audioFormatRow').hidden && $('audioQuality').getClientRects().length &&
                $('codec').getClientRects().length && prefs.codec==='AV1' && !VideoBatch.outputFields(prefs).codec",3);
            await ClickUI("#cover");
            await ClickUI("#withSubtitles");
            await ClickUI("#subEn");
            await Wait("audio options persist","prefs.mode==='audio' && prefs.cover && JSON.parse(localStorage.preferences).subtitles[0]==='en'");
            await ClickUI("#closeSide");
            await Search("/media180",1);
            await ClickUI("#all");
            await Wait("audio mode applied","$('formatHeading').textContent==='音频' && review && !$('download').disabled");
            await OpenResultMedia();
            await Wait("media tab reflects the applied mode", @"model.side && $('main').hidden &&
                $('mediaTab').getAttribute('aria-pressed')==='true' && $('modeAudio').checked && $('subEn').checked");
            await Snapshot("21-audio");
            await ClickUI("#closeSide");
            await Wait("back preserves the expected output", @"!model.side && prefs.mode==='audio' && prefs.cover &&
                prefs.subtitles[0]==='en' && document.activeElement===$('toolbarSettings') && review");
            await DownloadSelection();
            await Wait("audio with cover and subtitles", "model.state.status==='done' && model.state.mode==='audio' && model.state.completed===1",50);
            string folder=Path.Combine(Program.Profile,"媒体选择");
            string[] saved=Directory.GetFiles(folder,"*.m4a",SearchOption.AllDirectories);
            if (saved.Length!=1) throw new Exception("Missing audio");
            string stem=Path.Combine(Path.GetDirectoryName(saved[0]),Path.GetFileNameWithoutExtension(saved[0]));
            if (!File.Exists(stem+".cover.png") || !File.ReadAllText(stem+".en.srt").Contains("The tide comes in.") ||
                Directory.GetFiles(folder,"*.mp4",SearchOption.AllDirectories).Length!=0) throw new Exception("Wrong audio attachments");
            await Snapshot("22-saved-audio");
            await ClickUI("#backHome");
            await Wait("new attachments batch","editing()");
            await Search("/media180",1);
            await ClickUI("#all");
            await OpenResultMedia();
            await ClickUI("#resetOutput");
            await ClickUI("#modeVideo+span");
            await ClickUI("#saveImages+span");
            await ClickUI("#cover");
            await Wait("only the selected attachment is requested","prefs.mode==='extras' && !prefs.saveImages && prefs.cover && $('cover').checked");
            await ClickUI("#withSubtitles");
            await Wait("first subtitle selection uses automatic language", "$('subAuto').checked && prefs.subtitles[0]==='auto'");
            await ClickUI("#subHans");
            await ClickUI("#subEn");
            await Wait("manual language selection excludes auto","!$('subAuto').checked && $('subEn').checked && $('subHans').checked");
            await ClickUI("#subHans");
            Size normal=Size;
            Size=MinimumSize;
            await Task.Delay(320);
            await Wait("narrow settings keep attachments and navigation visible", @"[$('side'),$('side').querySelector('.rail'),
                $('mediaOptions'),$('closeSide'),$('subtitleOptions')].every(el=>el.scrollWidth<=el.clientWidth+1 &&
                el.getBoundingClientRect().right<=innerWidth+1) && $('mediaOptions').getBoundingClientRect().bottom<=$('statusBar').getBoundingClientRect().top+1");
            await Wait("narrow settings retain every preset above the choices", @"$('outputTitle').getClientRects().length &&
                ['codec','quality','audioQuality','outputFormats','subtitleOptions','danmakuOptions'].every(id=>
                    $(id).getClientRects().length && $(id).getBoundingClientRect().bottom<=$('contentOptions').getBoundingClientRect().top) &&
                !$('subtitleOptions').hidden && $('subtitleHint').getClientRects().length", 2);
            await Snapshot("23-extras");
            Size=normal;
            await Task.Delay(300);
            await ClickUI("#closeSide");
            await Wait("attachments do not collide with audio","prefs.mode==='extras' && review && !review.duplicates?.length && $('formatHeading').textContent==='附件'");
            await DownloadSelection();
            await Wait("standalone cover and subtitles","model.state.status==='done' && model.state.mode==='extras' && batches.size===2",45);
            if (Directory.GetFiles(folder,"*.srt",SearchOption.AllDirectories).Length!=2 ||
                Directory.GetFiles(folder,"*.cover.png",SearchOption.AllDirectories).Length!=2 ||
                Directory.GetFiles(folder,"*.m4a",SearchOption.AllDirectories).Length!=1 ||
                Directory.GetFiles(folder,"*.mp4",SearchOption.AllDirectories).Length!=0) throw new Exception("Unexpected extra media");
            await ClickUI("#backHome");
            await Wait("new codec batch","editing()");
            await Search("/quality.m3u8",1);
            await ClickUI("#all");
            await OpenResultMedia();
            await ClickUI("#resetOutput");
            await Script("$('codec').value='H.264';$('codec').dispatchEvent(new Event('change'))");
            await Snapshot("24-codec");
            await ClickUI("#closeSide");
            await ClickUI("#resolve");
            await Wait("H264 selection by codec","prefs.codec==='H.264' && model.catalog.phase==='resolved' && model.catalog.items[0].options.some(o=>o.codec==='H.264') && review",35);
            await DownloadSelection();
            // The full suite saved a different H.264 rendition of the same manifest in its first session.
            if (File.Exists(Path.Combine(Program.Profile,"first.txt")))
            {
                await Wait("recognize previous H264 clip after restart", "$('repeatDialog').open && $('repeatList').childElementCount===1");
                await ClickUI("#downloadAgain");
            }
            await Wait("real H264 output","model.state.status==='done' && model.state.codec==='H.264' && batches.size===3",50);
            Log("OK  M4A, original PNG, English SRT, extras only and H.264 produced by the desktop UI");
        }

        private async Task TestPlans()
        {
            await Wait("plan support advertised", "model.home.canPlan && editing()");
            await ClickUI("#settings");
            await ClickUI("#downloadTab");
            await ClickUI("#nameRaw");
            await Script("$('naming').value='样例 - {序号} - {标题}';$('naming').dispatchEvent(new Event('input'))");
            await Wait("naming persisted", "prefs.naming && JSON.parse(localStorage.preferences).naming===prefs.naming && $('namePreview').textContent.includes('样例')");
            await Snapshot("17-naming");
            await ClickUI("#closeSide");
            await Search("/plan-a.mp4\n/plan-b.mp4",2);
            await ClickUI("#videos .result:nth-child(1)");
            await ClickUI("#resolve");
            await Wait("resolve only the chosen subset", "model.catalog?.phase==='resolved' && model.catalog.total===1 && model.catalog.selected.size===1 && model.catalog.selected.has(1)",40);
            await Wait("plan returned", "review?.outputNeed>0 && !$('planSummary').disabled");
            await Snapshot("18-results");
            await ClickUI("#planSummary");
            await Wait("storage and sample filename", "$('spaceDialog').open && $('planExample').textContent.includes('样例 - 01') && $('outputSpace').textContent && $('tempSpace').textContent");
            await Snapshot("19-plan");
            await ClickUI("#closePlan");
            await DownloadSelection();
            await Wait("one custom file completed", "model.state.status==='done' && model.state.completed===1",45);
            await ClickUI("#backHome");
            await Wait("ready for overlapping batch", "editing()");
            await Search("/plan-a.mp4\n/plan-b.mp4",2);
            await ClickUI("#all");
            await Wait("saved item recognized", "review?.duplicates?.length===1 && review.duplicates[0]===1");
            await DownloadSelection();
            await Wait("duplicate confirmation", "$('repeatDialog').open && $('repeatList').childElementCount===1 && !model.pending");
            await Snapshot("20-repeat");
            if (busy || pendingStarts!=0) throw new Exception("Review left host busy");
            await ClickUI("#skipSaved");
            await Wait("only second item retained", "model.state.status==='done' && model.state.completed===1 && batches.size===2 && model.submitted.length===1 && model.submitted[0].title.includes('plan-b')",45);
            await ClickUI("#backHome");
            await Wait("ready for re-download", "editing()");
            await Search("/plan-a.mp4",1);
            await ClickUI("#all");
            await DownloadSelection();
            await Wait("confirm re-download", "$('repeatDialog').open");
            await ClickUI("#downloadAgain");
            await Wait("re-download kept original", "model.state.status==='done' && model.state.completed===1 && batches.size===3",45);
            string output = Path.Combine(Program.Profile,"预检测试");
            if (Directory.GetFiles(output,"样例 - 01*.mp4",SearchOption.AllDirectories).Length!=3) throw new Exception("Missing named output");
            Log("OK  3 separate named outputs");
            await ClickUI("#backHome");
            await Search("/plan-a.mp4\n/plan-b.mp4",2);
            await ClickUI("#all");
            await Wait("two saved items in the same selection", "review?.duplicates?.length===2");
            await AskDownloadLocation();
            await Wait("batch-specific naming and default ask", @"$('batchPolicy').value==='ask' && !$('batchRepeat').hidden &&
                $('destinationExample').textContent.includes('样例 - 01 - plan-a')");
            await Snapshot("phase1-batch");
            await OpenPicker("#batchPolicy","batch-policy");
            await ClickUI("#confirmDestination");
            await Wait("no partial selection without a decision", "$('repeatDialog').open && $('applyRepeat').disabled && $('repeatList').childElementCount===2");
            await OpenPicker("#repeatList select","duplicate-options");
            await Script(@"window.decideDuplicate=(n,value)=>{const el=$('repeatList').querySelectorAll('select')[n];
                el.value=value;el.dispatchEvent(new Event('change'))};decideDuplicate(0,'skip')");
            await Wait("second item awaits a choice", "$('applyRepeat').disabled");
            await Script("decideDuplicate(1,'copy')");
            await Wait("partial skips reindex preview", @"!$('applyRepeat').disabled && $('repeatHelp').textContent.includes('样例 - 01 - plan-b')");
            await Snapshot("phase1-per-item");
            await ClickUI("#applyRepeat");
            await Wait("manual skip only downloads second video", @"model.state.status==='done' && model.state.completed===1 &&
                batches.size===4 && model.submitted.length===1 && model.submitted[0].title.includes('plan-b')",40);
            await ClickUI("#backHome");
            await Search("/plan-a.mp4",1);
            await ClickUI("#all");
            await Wait("saved item for automatic copy", "review?.duplicates?.length===1");
            await AskDownloadLocation();
            await Script("$('batchPolicy').value='copy';$('batchPolicy').dispatchEvent(new Event('change'))");
            await ClickUI("#confirmDestination");
            await Wait("copy without prompt keeps global defaults", @"model.state.status==='done' && batches.size===5 && !prefs.repeatPolicy &&
                !$('repeatDialog').open && !model.pending",40);
            if (Directory.GetFiles(output,"样例 - 01*.mp4",SearchOption.AllDirectories).Length!=5 ||
                Directory.GetFiles(output,"样例 - 01 - plan-b.mp4",SearchOption.AllDirectories).Length!=2)
                throw new Exception("Incorrect reindexed output names");
            // Same source, same encoding, distinct video heights. The two link
            // indices stay fixed while the downloaded subset is renumbered.
            await ClickUI("#backHome");
            const string pair="/quality.m3u8?case=1\n/quality.m3u8?case=2";
            await Script("saveOptions({naming:'{序号} - {画质} {编码}',repeatPolicy:'match'})");
            await Search(pair,2);
            await ClickUI("#all");
            await ClickUI("#resolve");
            await Wait("two HLS variants per row", @"model.catalog.phase==='resolved' &&
                model.catalog.items.every(i=>i.options.length===2) && review && !review.duplicates?.length",45);
            await DownloadSelection();
            await Wait("two HLS outputs", "model.state.status==='done' && model.state.completed===2 && batches.size===6",40);
            await ClickUI("#backHome");
            await Search(pair,2);
            await ClickUI("#all");
            await ClickUI("#resolve");
            await Wait("entire verified batch is skippable", "model.catalog.phase==='resolved' && review?.allSkipped && review.skipped.length===2",45);
            await Script(@"const quality=document.querySelector('#videos .result:nth-child(2) .quality select');
                quality.value='2'; quality.dispatchEvent(new Event('change',{bubbles:true}))");
            await Wait("changing height stops automatic skip", @"review?.matches?.[0]?.status==='same' &&
                review.matches[1]?.status==='different' && review.matches[1].height===180 && review.matches[1].savedHeight===360");
            await DownloadSelection();
            await Wait("only verified duplicate is preselected", @"$('repeatDialog').open && $('applyRepeat').disabled &&
                $('repeatList').querySelectorAll('select')[0].value==='skip' && !$('repeatList').querySelectorAll('select')[1].value");
            await Script("decideDuplicate(1,'copy')");
            await Wait("new quality has correct sequence number", "$('repeatHelp').textContent.includes('01 - 180P H.264')");
            await Snapshot("phase1-mixed");
            await ClickUI("#applyRepeat");
            await Wait("only changed rendition saved", "model.state.status==='done' && model.state.completed===1 && batches.size===7 && model.submitted[0].original===2",45);
            if (Directory.GetFiles(output,"01 - 180P H.264.*",SearchOption.AllDirectories).Length!=1 ||
                Directory.GetFiles(output,"* - 360P H.264.*",SearchOption.AllDirectories).Length!=2)
                throw new Exception("Mismatch between naming preview and verified HLS media");
            await ClickUI("#backHome");
            await Search("/quality.m3u8?case=1\n/quality.m3u8?case=3",2);
            await ClickUI("#all");
            await ClickUI("#resolve");
            await Wait("exact match beside a new video", @"model.catalog.phase==='resolved' && review?.skipped?.length===1 &&
                review.skipped[0]===1 && !review.confirm && !review.allSkipped && review.example.includes('01 - 360P')",45);
            await DownloadSelection();
            await Wait("automatic skip reports count", @"batches.size===8 && !$('repeatDialog').open && !$('note').hidden &&
                $('note').textContent.includes('已跳过 1 项')",8);
            await Wait("new item retains correct transfer preview", @"model.state.status==='done' && model.state.completed===1 &&
                model.submitted.length===1 && model.submitted[0].original===2",45);
            await ClickUI("#backHome");
            await ClickUI("#settings");
            await ClickUI("#downloadTab");
            await ClickUI("#nameDefault");
            await ClickUI("#autoNumber");
            await Wait("no automatic prefix for the next batch", "prefs.autoNumber===false && !prefs.naming");
            await ClickUI("#closeSide");
            await Search("/one.mp4?case=1\n/two.mp4?case=2\n/one.mp4?case=3",3);
            await ClickUI("#all");
            await Wait("duplicate suffix in the actual batch plan", "review?.example==='one (1)'");
            await AskDownloadLocation();
            await Wait("same suffix in destination preview", "$('destinationExample').textContent.includes('one (1)')");
            await ClickUI("#confirmDestination");
            await Wait("three unprefixed downloads completed", "model.state.status==='done' && model.state.completed===3",45);
            foreach (string file in new[] {"one (1).mp4", "two.mp4", "one (2).mp4"})
                if (Directory.GetFiles(output,file,SearchOption.AllDirectories).Length!=1)
                    throw new Exception("Incorrect duplicate or unnumbered filename " + file);
            Log("OK  two same-title files have natural suffixes and the distinct file has none");
            await Script("saveOptions({naming:'',autoNumber:true,repeatPolicy:'ask'})");
        }

        private async Task InstalledSession()
        {
            string id = Environment.GetEnvironmentVariable("YQ_TEST_KEY");
            if (!System.Text.RegularExpressions.Regex.IsMatch(id, @"\AYQTest[a-f0-9]{32}\z") ||
                BuildInfo.AppId!=id || Directory.GetParent(Program.Profile).Name!=id ||
                !Application.ExecutablePath.StartsWith(Directory.GetParent(Program.Profile).FullName+"\\",StringComparison.OrdinalIgnoreCase))
                throw new Exception("Expected an isolated test installation");
            await Wait("installer detected", "updates.installed && !$('uninstall').hidden && !$('offlineAbout').hidden");
            await ClickUI("#offlineAbout");
            await Wait("about accessible without engine", "!$('aboutOptions').hidden && $('aboutOptions').contains($('uninstall')) && !$('checkUpdate')");
            await ClickUI("#aboutUpdate");
            await Wait("no uninstall button in updates", "updates.phase==='current' && !$('updateDialog').textContent.includes('卸载') && !$('updateDialog').querySelector('#uninstall')");
            await Snapshot("updates");
            await ClickUI("#closeUpdate");
            await Wait("installed about page fits at normal size", @"innerHeight<660 || innerWidth<970 ||
                $('aboutOptions').scrollHeight<=$('aboutOptions').clientHeight+1",3);
            await Snapshot("installed-about");
            await ClickUI("#aboutAutoUpdate");
            await ClickUI("#uninstall");
            await Wait("immediate options allow maintenance without a save prompt", "$('uninstallDialog').open && prefs.autoUpdate===$('aboutAutoUpdate').checked");
            await ClickUI("#cancelUninstall");
            await ClickUI("#aboutAutoUpdate");
            await Script("post('uninstall',{confirmed:true})");
            await Wait("one-step legacy message rejected", "$('note').textContent.includes('确认已失效')");
            await Script("note()");
            await ClickUI("#uninstall");
            await Wait("first review defaults to cancel and three checked options", @"$('uninstallDialog').open &&
                $('uninstallSummary').textContent.includes('未完成的任务和临时文件') && $('uninstallSummary').textContent.includes('已下载的视频') &&
                $('uninstallSummary').querySelectorAll('input').length===3 && $('clearSettings').checked && $('clearHistory').checked &&
                document.activeElement===$('cancelUninstall') && $('finishUninstall').hidden && !$('reviewUninstall').hidden &&
                $('clearLogins').checked && !$('acknowledgeUninstall').checked && $('clearLogins').labels[0].textContent.includes('bilibili 和抖音')");
            await Snapshot("uninstall-first");
            await ClickUI("#clearSettings");
            await ClickUI("#clearHistory");
            await ClickUI("#clearLogins");
            await ClickUI("#reviewUninstall");
            await Wait("all three choices survive review without confirming removal", @"!$('uninstallConsent').hidden &&
                !$('clearSettings').checked && !$('clearHistory').checked &&
                !$('clearLogins').checked && !$('acknowledgeUninstall').checked && $('finishUninstall').disabled");
            await Snapshot("uninstall-keep");
            await ClickUI("#closeUninstall");
            await Wait("X cancels review", "!$('uninstallDialog').open && !$('aboutOptions').hidden");
            await ClickUI("#uninstall");
            await Script("$('uninstallDialog').dispatchEvent(new Event('cancel',{cancelable:true}))");
            await Wait("Escape cancels review", "!$('uninstallDialog').open && !$('aboutOptions').hidden");
            await ClickUI("#uninstall");
            await Script("$('reviewUninstall').click();$('reviewUninstall').click();$('finishUninstall').click()");
            await Wait("double click cannot confirm", @"!$('uninstallConsent').hidden && $('clearLogins').checked && $('finishUninstall').disabled &&
                $('clearSettings').checked && $('clearHistory').checked &&
                !$('acknowledgeUninstall').checked && document.activeElement===$('cancelUninstall')");
            await Snapshot("uninstall-final");
            await ClickUI("#acknowledgeUninstall");
            await Wait("explicit acknowledgement enables uninstall", "!$('finishUninstall').disabled");
            await ClickUI("#clearSettings");
            await Wait("changing data choices resets confirmation", @"!$('acknowledgeUninstall').checked && $('finishUninstall').disabled &&
                !$('clearSettings').checked && $('clearHistory').checked && $('clearLogins').checked");
            await ClickUI("#cancelUninstall");
            await Wait("cancel keeps application", "!$('uninstallDialog').open && !$('aboutOptions').hidden");
            await ClickUI("#uninstall");
            await ClickUI("#reviewUninstall");
            await Wait("previous consent not retained", "!$('finishUninstall').hidden && $('finishUninstall').disabled");
            await ClickUI("#acknowledgeUninstall");
            Close();
            if (Visible || !tray.Visible || uninstallTicket!=null) throw new Exception("Hide did not invalidate the confirmation");
            Restore();
            await Wait("tray restore cancels pending uninstall", "!$('uninstallDialog').open");
            if (Program.AfterExit!=null || RegisteredUninstaller()==null) throw new Exception("Unexpected uninstall command");
            await ClickUI("#generalTab");
            await ClickUI("input[name=theme][value=light]+span");
            await ClickUI("#aboutTab");
            Size initialSize=Size;
            Size=MinimumSize;
            await Task.Delay(300);
            await Script("$('links').value='https://fixture.example.test/';$('uninstall').scrollIntoView({block:'nearest'})");
            await ClickUI("#uninstall");
            await ClickUI("#reviewUninstall");
            await Wait("minimum size confirmation fits with draft warning", @"!$('uninstallConsent').hidden && !$('uninstallDraft').hidden && document.documentElement.dataset.theme==='light' &&
                $('uninstallDialog').scrollHeight<=$('uninstallDialog').clientHeight+1 && $('finishUninstall').getBoundingClientRect().bottom<=innerHeight",3);
            await Snapshot("uninstall-small-light");
            await ClickUI("#cancelUninstall");
            await Script("$('links').value=''");
            Size=initialSize;
            await ClickUI("#generalTab");
            await ClickUI("input[name=theme][value=dark]+span");
            await ClickUI("#aboutTab");
            await ClickUI("#uninstall");
            await ClickUI("#reviewUninstall");
            await Wait("last confirmation", "!$('uninstallConsent').hidden && $('clearLogins').checked && $('clearSettings').checked && $('clearHistory').checked && $('finishUninstall').disabled");
            if (Environment.GetEnvironmentVariable("YQ_TEST_KEEP_LOGINS") == "1")
            {
                await ClickUI("#clearLogins");
                await ClickUI("#clearHistory");
            }
            await ClickUI("#acknowledgeUninstall");
            await Snapshot("uninstall-checked");
            Log("PASS");
            await ClickUI("#finishUninstall");
            await Task.Delay(5000);
            throw new Exception("Confirmed uninstall did not exit");
        }

        private async Task OnlineSession()
        {
            bool previous=phase == "online-previous";
            if (previous)
            {
                await Wait("automatic release notification", "updates.phase==='available' || updates.phase==='error'",90);
                await Wait("new version in About", "$('aboutUpdate').classList.contains('new') && !$('updateDialog').open");
            }
            await ClickUI("#settings");
            await ClickUI("#aboutTab");
            await ClickUI("#aboutUpdate");
            await Wait("live check completed","['current','available','error'].includes(updates.phase)",90);
            Log(await Script("JSON.stringify({current:updates.version,latest:updates.latest,phase:updates.phase,status:$('updateText').textContent})"));
            await Wait("live release recognized",previous ?
                "updates.phase==='available' && $('updateAction').textContent==='下载更新' && updates.total>1024 && updates.notes.length>0" :
                "updates.phase==='current' && updates.latest===updates.version");
            await Snapshot(phase);
            if (previous)
            {
                // Confine even the actual update cache to this test process.
                string temp = Directory.CreateDirectory(Path.Combine(Program.Profile,"isolated-updates")).FullName;
                Environment.SetEnvironmentVariable("TMP",temp);
                Environment.SetEnvironmentVariable("TEMP",temp);
                if (!string.Equals(Path.GetTempPath().TrimEnd('\\'),temp,StringComparison.OrdinalIgnoreCase))
                    throw new Exception("Expected an isolated download directory");
                await ClickUI("#updateAction");
                await Wait("live update download ended","['ready','error'].includes(updates.phase)",480);
                if (await Script("updates.phase") != "\"ready\"")
                    throw new Exception("Live download failed: " + await Script("$('updateText').textContent"));
                if (package==null || !package.StartsWith(temp+"\\",StringComparison.OrdinalIgnoreCase) ||
                    available==null || !available.IsNew || !available.Matches(package))
                    throw new Exception("Verified package not found in isolated directory");
                Log("OK  live installer in application cache, " + available.Size + " verified bytes");
                await Snapshot("online-verified");
                await ClickUI("#updateAction");
                await Wait("user consent before update", "$('confirm').open && model.confirm.type==='maintenance'");
                await ClickUI("#keep");
                await Wait("back to verified package without launching", "!$('confirm').open && updates.phase==='ready'");
                if (Program.AfterExit!=null) throw new Exception("Unexpected pending installer command");
            }
            await ClickUI("#closeUpdate");
            await Wait("no renderer errors", "testErrors.length===0");
            Log("PASS");
            exitConfirmed=true;
            Close();
        }

        private async Task TestLinkDrops()
        {
            await Wait("ready for drops", "editing() && !model.pending");
            await Script(@"window.sampleUrl='https://www.bilibili.com/bangumi/play/ss1177?spm_id_from=333.1387.0.0';
                window.dropLinks=(uris,plain,...files)=>{
                  const dataTransfer=new DataTransfer();
                  if (uris) dataTransfer.setData('text/uri-list',uris);
                  if (plain) dataTransfer.setData('text/plain',plain);
                  for (const file of files) dataTransfer.items.add(file);
                  for (const type of ['dragover','drop'])
                    $('links').dispatchEvent(new DragEvent(type,{dataTransfer,bubbles:true,cancelable:true}));
                };
                dropLinks('# https://ignored.test/\r\n'+sampleUrl,sampleUrl,new File([''], '番剧.url'))");
            await Wait("one browser URL wins over the attached shortcut",
                "$('links').value===sampleUrl && $('note').hidden && $('hint').textContent.startsWith('已识别 1 个链接') && !$('editor').classList.contains('drag')", 3);
            await Wait("home tools retain the folder and account without colliding with tabs",
                @"Array.from($('toolbar').querySelectorAll('nav button')).filter(b=>b.getClientRects().length).map(b=>b.id).join(',')==='account'
                    && $('dyTabs').getBoundingClientRect().right<=$('account').getBoundingClientRect().left");
            await Snapshot("01-link-drop");
            await Script(@"dropLinks('file:///link.url',sampleUrl,new File([''], 'link.url'))");
            await Wait("plain URL fallback is deduplicated", "$('links').value===sampleUrl && $('note').textContent.includes('已合并 1 个重复链接')");
            await ClickUI("#clear");
            await Script(@"dropLinks('','',new File(['[InternetShortcut]\r\nURL='+sampleUrl+'\r\nIconFile=https://ignored.test/'], '番剧.URL'))");
            await Wait("file-only web shortcut", "$('links').value===sampleUrl && $('note').hidden");
            await ClickUI("#clear");
            await Script(@"window.dropWork='https://www.douyin.com/video/7719846097094479154';
                dropLinks('','',new File(['[InternetShortcut]\r\nURL='+dropWork+'?from=copy\r\n'],'作品.url'))");
            await Wait("Douyin shortcut keeps an exact 19 digit ID without sharing parameters","$('links').value===dropWork && !prefs.douyinAccess");
            await Script(@"dropLinks('','',new File(['分享 https://v.douyin.com/AbC123/复制此链接\n'+dropWork],'分享.txt'))");
            await Wait("Douyin TXT drop trims share copy and merges duplicate work",
                @"$('links').value===dropWork+'\nhttps://v.douyin.com/AbC123/' && $('note').textContent.includes('合并')");
            await ClickUI("#clear");
            await Script(@"dropLinks('','',new File([Uint16Array.from('\ufeff[InternetShortcut]\r\nURL='+sampleUrl,c=>c.charCodeAt(0))],'番剧.url'))");
            await Wait("UTF-16 Windows shortcut", "$('links').value===sampleUrl && $('note').hidden");
            await ClickUI("#clear");
            await Script(@"dropLinks('','',new File([sampleUrl],'sample.lnk'))");
            await Wait("unrelated file has no size warning", "!$('links').value && !$('note').hidden && $('note').textContent.includes('网页链接') && !$('note').textContent.includes('400 KB')");
            await Script(@"dropLinks('','',new File([sampleUrl],'a.txt'),new File([sampleUrl],'b.txt'))");
            await Wait("multiple files rejected", "!$('links').value && $('note').textContent.includes('一个文件')");
            await Script(@"dropLinks('','',new File(['[InternetShortcut]\nURL=file:///example\nIconFile=https://ignored.test/'], 'local.url'))");
            await Wait("local shortcut rejected", "!$('links').value && !$('note').hidden && $('note').textContent.includes('快捷方式')");
            await Script(@"dropLinks('','',new File([new Uint8Array(400001)],'large.txt'))");
            await Wait("TXT size limit retained", "!$('links').value && $('note').textContent.includes('400 KB')");
            await Script(@"dropLinks('file:///links.txt','',new File(['https://example.test/1\nhttps://example.test/2'], 'links.txt'))");
            await Wait("TXT drop expands editor", "parse($('links').value).urls?.length===2 && $('links').clientHeight>=48 && $('note').hidden");
            await ClickUI("#clear");
        }

        private async Task FirstSession()
        {
            await Wait("idle", "model.screen==='compose'");
            await Snapshot("01-home");
            await TestLinkDrops();
            await Script("note();receiveUpdate({phase:'available',latest:'2.0.0',remind:true})");
            await Wait("automatic update points to About without restoring the footer action", @"!$('checkUpdate') &&
                $('note').innerText.includes('关于软件') && $('aboutUpdate').innerText.includes('发现新版') && !$('updateDialog').open",3);
            await Script("note();receiveUpdate({phase:'idle',latest:''})");
            await ClickUI("#settings");
            await ClickUI("#aboutTab");
            await ClickUI("#aboutUpdate");
            await Wait("local update check", "$('updateDialog').open && updates.phase==='current' && $('version').textContent==='v'+updates.version");
            await Wait("portable build omits uninstall entry", "$('uninstallRow').hidden && $('uninstall').hidden && !$('updateDialog').querySelector('#uninstall') && $('autoUpdate').checked");
            await ClickUI("#autoUpdate");
            await Snapshot("01-updates");
            await Script("receiveUpdate({phase:'available',latest:(Number(updates.version.split('.')[0])+1)+'.0.0',total:10485760,notes:'下载管理\\n改进下载体验'})");
            await Wait("new release", "$('aboutUpdate').classList.contains('new') && $('updateAction').textContent==='下载更新' && !$('checkUpdate')");
            await Script("receiveUpdate({phase:'downloading',bytes:5242880})");
            await Wait("update progress", "$('updateProgress').position===0.5 && $('aboutUpdateLabel').textContent.includes('50%')");
            await Script("receiveUpdate({phase:'ready'})");
            await ClickUI("#updateAction");
            await Wait("install requires confirmation", "$('confirm').open && model.confirm.type==='maintenance'");
            await ClickUI("#keep");
            await Script("receiveUpdate({phase:'error',message:'连接失败'})");
            await ClickUI("#updateAction");
            await Wait("manual retry with automatic checks off", "updates.phase==='current' && !$('autoUpdate').checked");
            await ClickUI("#closeUpdate");
            await ClickUI("#closeSide");
            await Wait("home shortcuts", "$('side').hidden && $('links').clientHeight===24 && $('manager').getClientRects().length");
            await ClickUI("#manager");
            await Wait("empty manager while idle", "model.state.status==='idle' && !$('emptyQueue').hidden && $('batchActions').hidden");
            await Snapshot("01-empty-manager");
            await ClickUI("#finishedTab");
            await Wait("empty completed tab", "model.finished && !$('emptyQueue').hidden && $('finishedCount').textContent==='0'");
            await ClickUI("#emptyAction");
            await ClickUI("#settings");
            await Wait("settings fit standard window", @"(()=>{const panel=document.querySelector('.options');
                const rail=$('side').querySelector('.rail');
                return $('main').hidden && !panel.hidden && $('toolbar').offsetHeight<=52 &&
                    (rail.offsetWidth<=195 || rail.offsetHeight<=44) &&
                    (innerHeight<660 || panel.scrollHeight<=panel.clientHeight+1)})()");
            await Snapshot("01-settings");
            await ClickUI("#closeSide");
            await TestLayouts();
            await TestBiliSession();
            await TestFolderPicker();
            await Script("window.previousCatalog=model.catalog;$('links').value='no URL';$('start').click()");
            await Wait("invalid URL stays in editor and preserves the chosen episode",
                "editing() && $('links').getAttribute('aria-invalid')==='true' && model.catalog===previousCatalog && model.catalog.selected.has(2)");
            await ClickUI("#clear");
            await Script("addText('https://example.test/path?page=3\\nhttps://example.test/path?page=3')");
            await Wait("pasted links deduplicated", "$('links').value==='https://example.test/path?page=3'");
            await ClickUI("#clear");
            await Script("readFile(new File(['https://example.test/1\\nhttps://example.test/2'], 'links.txt'))");
            await Wait("TXT import expands editor", "parse($('links').value).urls.length===2 && $('links').clientHeight>=48");
            await ClickUI("#manager");
            await ClickUI("#backHome");
            await Wait("back from empty manager keeps import", "parse($('links').value).urls.length===2 && !$('start').disabled");
            await Snapshot("01-links");
            await ClickUI("#clear");
            Size big = Size;
            Size = MinimumSize;
            await Task.Delay(450);
            await Snapshot("02-small");
            await Wait("small editor fits", "$('start').getBoundingClientRect().bottom<=document.querySelector('footer').getBoundingClientRect().top+1");
            if (await Script("$('side').hidden") == "true") await ClickUI("#settings");
            await ClickUI("#downloadTab");
            await Snapshot("02-small-download-settings");
            await Wait("small settings fit", "fitsPage() && document.querySelector('.options').scrollHeight<=document.querySelector('.options').clientHeight+1");
            await ClickUI("#generalTab");
            await ClickUI("input[name=theme][value=light]");
            await Wait("light", "document.documentElement.dataset.theme==='light'");
            await Snapshot("03-small-options");
            if (await Script("model.side") == "true") await ClickUI("#closeSide");
            Size = big;
            await Task.Delay(450);
            if (await Script("$('side').hidden") == "true") await ClickUI("#settings");
            await ClickUI("#downloadTab");
            await ClickUI("#less");
            await ClickUI("#mediaTab");
            await Script("$('quality').value='720';$('quality').dispatchEvent(new Event('change'))");
            await Wait("settings", "prefs.quality==='720' && prefs.concurrency===4");
            await Snapshot("04-light");
            await ClickUI("#closeSide");
            await Script("$('links').focus()");
            await Snapshot("04-light-home");
            await ClickUI("#settings");
            await ClickUI("#generalTab");
            await ClickUI("input[name=theme][value=dark]");
            await ClickUI("input[name=closeAction][value=exit]+span");
            await Wait("save explicit exit preference", "prefs.closeAction==='exit'");
            await ClickUI("#closeSide");
            await Search("/list?page=4", 2);
            await Wait("empty selection disables resolution", "$('resolve').disabled && $('resolve').title.includes('勾选')");
            await ClickUI("#videos .result:nth-child(2)");
            await ClickUI("#resolve");
            await Wait("playlist resolution only touches item two", @"model.catalog?.phase==='resolved' && model.catalog.total===1 &&
                model.catalog.items[0].status==='pending' && model.catalog.items[1].status==='resolved' && model.catalog.items[1].size>0", 35);
            await Snapshot("05-list");
            await ClickUI("#edit");
            await Wait("draft restored", "model.screen==='compose' && $('links').value.includes('/list?page=4')");
            await Search("/one.mp4\n/two.mp4", 2);
            await Script("$('filter').value='two';$('filter').dispatchEvent(new Event('input'))");
            await ClickUI("#all");
            await Wait("select filtered items only", "model.catalog.selected.size===1 && model.catalog.selected.has(2)");
            await DownloadSelection();
            await Wait("downloaded only selection", "model.state.status==='done' && model.state.completed===1", 45);
            await Wait("completed tab selected automatically", "model.finished && !$('finishedList').hidden && $('finishedRows').childElementCount===1");
            await Snapshot("06-done");
            await ClickUI("#activeTab");
            await Wait("empty after download", "!$('emptyQueue').hidden && $('queue').hidden && $('activeCount').textContent==='0'");
            await ClickUI("#finishedTab");
            await ClickUI("#again");
            await Wait("new batch", "model.screen==='compose' && !$('links').value");
            await Search("/quality.m3u8",1);
            await ClickUI("#all");
            await ClickUI("#resolve");
            await Wait("two HLS renditions", "model.catalog?.phase==='resolved' && document.querySelector('.quality select').options.length===2", 30);
            await ClickUI("#all");
            await Script("const sel=document.querySelector('.quality select');sel.value='2';sel.dispatchEvent(new Event('change',{bubbles:true}))");
            await Wait("choice independent from selection", "model.catalog.selected.size===0 && model.catalog.choices.get(1)===2 && document.querySelector('.quality .selectedFormat').textContent.includes('180p')");
            await ClickUI("#all");
            await ClickUI("#toolbarSettings");
            await ClickUI("#closeSide");
            await Wait("quality and selection preserved", "model.catalog.selected.has(1) && document.querySelector('.quality select').value==='2'");
            await Snapshot("06-quality");
            await DownloadSelection();
            await Wait("HLS completed", "batches.size===2 && model.screen==='transfers' && model.state.status==='done' && model.state.completed===1", 45);
            await ClickUI("#backHome");
            await Wait("home after HLS batch", "editing() && !$('start').disabled && !$('batchNotice').hidden");
            await Search("/long.mp4\n/other.mp4", 2);
            await ClickUI("#all");
            await DownloadSelection();
            // A first progress packet can precede the first disk write. Do
            // not pause until the test download has a real resumable prefix.
            await Wait("active transfers", "model.state.items?.length===2 && model.state.items.every(x=>x.bytes>=262144)");
            await ClickUI("#items .itemToggle");
            await Wait("item paused", "model.state.items?.some(x=>x.link===1 && x.status==='paused')");
            await VerifyPartial("item");
            await Snapshot("07-paused-item");
            await ClickUI("#backHome");
            await Script("addText('https://example.test/next')");
            await Wait("can prepare a new batch while busy", "editing() && !$('start').disabled && !$('batchCount').hidden && !$('batchNotice').hidden");
            await Snapshot("07-home");
            await ClickUI("#batchNotice");
            await ClickUI("#finishedTab");
            await Wait("uncompleted jobs stay in queue", "$('activeCount').textContent==='2' && !$('emptyQueue').hidden");
            await ClickUI("#activeTab");
            await ClickUI("#items .itemToggle");
            await Wait("item resumed", "model.state.items?.some(x=>x.link===1 && x.status==='downloading')");
            await ClickUI("#items .transfer:nth-child(2) .itemMenu");
            await ClickUI("#details");
            await Wait("details", "!document.querySelector('#items .transfer:nth-child(2) .itemDetails').hidden");
            await ClickUI("#items .transfer:nth-child(2) .itemMenu");
            await ClickUI("#remove");
            await Wait("confirmation required", "$('confirm').open && model.state.items.length===2");
            await ClickUI("#keep");
            await ClickUI("#items .transfer:nth-child(2) .itemMenu");
            await ClickUI("#remove");
            await ClickUI("#accept");
            await Wait("removed one test job", "model.state.removed===1 && model.state.items?.length===1");
            await ClickUI("#toggle");
            await Wait("pause batch", "model.state.status==='paused'");
            await VerifyPartial("batch");
            string parts = Path.Combine(await SelectedCheckpoint(), "parts");
            if (Directory.Exists(Path.Combine(parts, "02")) || Directory.GetFiles(parts, "02.*").Length!=0)
                throw new Exception("Removed item left its partial or index files");
            Log("OK  removed item cleaned, paused sibling still resumable");
            await ClickUI("#backHome");
            await Wait("draft survives progress packets", "$('links').value==='https://example.test/next' && !$('start').disabled");
            await ClickUI("#clear");
            await ClickUI("#manager");
            await ClickUI("#cancel");
            await Wait("cancel requires confirmation", "$('confirm').open");
            await ClickUI("#keep");
            await ClickUI("#toggle");
            await Wait("resume batch", "model.state.status==='downloading' && model.state.items[0].bytes>0");
            await Script(@"saveOptions({autoResolve:true,resolveScope:'all',audioQuality:'128',
                mode:'audio',codec:'H.265',subtitleLanguages:['en','ja']})");
            await Wait("no renderer errors", "testErrors.length===0");
            Close();
            await Wait("close during transfer", "$('confirm').open && model.confirm?.type==='closing'");
            await Snapshot("08-close");
            Log("PASS");
            await Script("$('other').click()");
        }

        private async Task SecondSession()
        {
            await Wait("checkpoint restored on new launch", "model.state.status==='paused' && model.state.removed===1 && model.state.items?.length===1");
            await VerifyPartial("restart");
            await Wait("saved preferences", "prefs.quality==='720' && prefs.concurrency===4 && prefs.theme==='dark'");
            await Wait("saved X behavior survives restart", "prefs.closeAction==='exit'");
            if (closeToTray) throw new Exception("Restart ignored saved exit preference");
            await Wait("automatic update preference saved", "!$('autoUpdate').checked");
            await Wait("automatic resolution and quality survive restart", @"prefs.autoResolve && prefs.resolveScope==='all' &&
                prefs.audioQuality==='128' && !('profiles' in prefs)");
            await Wait("inactive codec and subtitle choices survive restart", @"prefs.mode==='audio' && prefs.codec==='H.265' &&
                !prefs.subtitles.length && prefs.subtitleLanguages.join()==='en,ja'");
            await Script("saveOptions({...VideoBatch.mediaConfig(),quality:'720',autoResolve:false,resolveScope:'selected',closeAction:'tray'})");
            await Snapshot("09-restart");
            await ClickUI("#toggle");
            await Wait("resumed to completion", "model.state.status==='done' && model.state.completed===1", 65);
            await ClickUI("#again");
            await Wait("start cancellation test", "model.screen==='compose'");
            await Search("/long.mp4",1);
            await ClickUI("#all");
            await DownloadSelection();
            await Wait("resumed item still on disk", "$('repeatDialog').open && $('repeatList').childElementCount===1");
            await ClickUI("#downloadAgain");
            await Wait("transferring temporary clip", "model.state.status==='downloading' && model.state.bytes>=262144");
            string checkpoint = await SelectedCheckpoint();
            string folder = json.Deserialize<string>(await Script("model.state.folder"));
            await VerifyPartial("cancel");
            await ClickUI("#cancel");
            await ClickUI("#accept");
            await Wait("cancel keeps only previous receipts", "batches.running===0 && batches.size===1 && model.state.status==='done' && model.screen==='transfers'");
            if (Directory.Exists(checkpoint) || Directory.Exists(folder))
                throw new Exception("Cancelled download left its checkpoint, partial files or empty destination");
            Log("OK  cancellation cleaned the live partial, checkpoint and empty output directory");
            await ClickUI("#clearDone");
            await Wait("clear final receipt returns to idle","model.state.status==='idle' && model.screen==='compose' && batches.size===0");
            await Wait("no renderer errors", "testErrors.length===0");
            Close();
            if (Visible || !tray.Visible) throw new Exception("Expected X to hide idle window");
            Log("PASS");
            trayMenu.Items[2].PerformClick();
        }

        private async Task<string> SelectedCheckpoint()
        {
            string id = json.Deserialize<string>(await Script("model.state.id"));
            if (id == null || !System.Text.RegularExpressions.Regex.IsMatch(id, @"\A[0-9]{8}-[0-9]{6}-[0-9a-f]{8}\z"))
                throw new Exception("Invalid selected batch ID");
            string root = Path.Combine(Program.Profile, "DSH-Go", "VideoBatchDesktop");
            string dir = Path.Combine(root, "batches", id);
            if (Directory.Exists(dir)) return dir;
            string legacy = Path.Combine(root, "active");
            if (!File.ReadAllText(Path.Combine(legacy, "task.json")).Contains(id))
                throw new Exception("No checkpoint for selected batch");
            return legacy;
        }

        private async Task VerifyPartial(string step)
        {
            var parts = Path.Combine(await SelectedCheckpoint(), "parts");
            var first = Path.Combine(parts, "01");
            // Generic and pre-2.4 downloads keep their original layout.
            // Confirmed files place their partial in the per-item ready directory.
            var files = new System.Collections.Generic.List<string>(Directory.GetFiles(parts, "*.part"));
            if (Directory.Exists(first)) files.AddRange(Directory.GetFiles(first, "*.part", SearchOption.AllDirectories));
            if (files.Count != 1) throw new Exception("Expected exactly one partial for the first item, found " + files.Count);
            long n = new FileInfo(files[0]).Length;
            if (n <= 0 || n >= new FileInfo(Path.Combine(Program.Profile, "fixture.mp4")).Length)
                throw new Exception("Expected a non-empty incomplete file");
            Log("Partial file bytes " + n);
            File.WriteAllText(Path.Combine(Program.Profile, "partial-" + step + ".txt"), n.ToString());
        }
    }
}
