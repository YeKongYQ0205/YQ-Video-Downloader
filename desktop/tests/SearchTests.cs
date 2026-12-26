using System;
using System.IO;
using System.Threading.Tasks;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private async Task SubmitSearch(string paths)
        {
            string input = testServer + paths.Replace("\n", "\n" + testServer);
            await Script("$('links').value=" + json.Serialize(input) + ";$('links').dispatchEvent(new Event('input'))");
            await ClickUI("#start");
            await Wait("accepted search shows progress", "model.view==='search' && !$('search').hidden");
        }

        private async Task LeaveSearch(bool escape)
        {
            if (escape)
                await Script("document.body.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape',bubbles:true,cancelable:true}))");
            else await ClickUI("#leaveSearch");
            await Wait("progress stays accessible at home", "editing() && !$('searchNotice').hidden && !$('searchRecords').hidden");
        }

        private async Task SearchRecords(int jobs, int saved)
        {
            await ClickUI("#searchRecords");
            await Wait("queue and saved search counts", "!$('searchPane').hidden && $('searchJobs').childElementCount===" +
                jobs + " && $('searchRows').childElementCount===" + saved);
        }

        private async Task TestSearchQueue()
        {
            await Wait("search profile ready", "editing() && !model.pending");
            if (File.Exists(Path.Combine(Program.Profile,"unexpected-request")))
                throw new Exception("Cancelled waiting search started");
            if (phase=="search-queue")
            {
                await Script(@"saveOptions({autoResolve:false,concurrency:1,theme:'dark'});
                    window.queueFrames=[];chrome.webview.addEventListener('message',e=>{
                    if(e.data.status==='searchQueue')queueFrames.push(e.data);})");
                await SubmitSearch("/摄影基础-第一讲.mp4\n/摄影基础-第二讲.mp4\n/wait-for-stop");
                await Wait("two completed links and one blocked input",
                    "queueFrames.some(s=>s.searchJobs.some(j=>j.completed===2 && j.total===3))");
                await Snapshot("search-progress");
                await LeaveSearch(true);
                await SubmitSearch("/must-not-start");
                await LeaveSearch(false);
                await SearchRecords(2,0);
                await ClickUI("#searchJobs [data-search-action=cancel]");
                await Wait("cancelling a waiter leaves the active job running",
                    "$('searchJobs').childElementCount===1 && !!$('searchJobs').querySelector('[data-search-action=stop]')");
                await ClickUI("#backHome");
                await SubmitSearch("/海岸晨光.mp4");
                await LeaveSearch(false);
                await Script("$('links').value='https://example.invalid/new-draft';preview()");
                await SearchRecords(2,0);
                await Snapshot("search-waiters");
                await ClickUI("#searchJobs [data-search-action=stop]");
                await Wait("stopped batch saved once and next batch completes without interrupting the manager",
                    @"!$('searchPane').hidden && !$('searchJobs').childElementCount &&
                    $('searchRows').childElementCount===2 && $('searchRows').innerText.includes('已停止') &&
                    $('links').value.endsWith('/new-draft') && new Set(queueFrames.filter(s=>s.phase==='saved').map(s=>s.id)).size===2");
                await Snapshot("search-saved");
                await ClickUI("#backHome");
                await SubmitSearch("/山间日落.mp4\n/wait-for-stop");
                await Wait("one valid result before exit", "queueFrames.at(-1).searchJobs[0]?.completed===1");
                await LeaveSearch(false);
                await SubmitSearch("/must-not-start");
                await LeaveSearch(false);
                await Wait("one active job and one waiting", "queueFrames.at(-1).searchQueued===1");
                await Script("$('links').value='';preview()");
                await Snapshot("search-home");
                Close();
                if (Visible || closing || !SearchBusy) throw new Exception("Tray close stopped the search");
                ExitFromTray();
                await Wait("exit offers tray and warns about the cancelled waiter",
                    "$('searchExitDialog').open && $('searchExitText').innerText.includes('1 批') && !$('searchExitContinue').disabled");
                await Snapshot("search-exit");
                await ClickUI("#searchExitContinue");
                for (int i=0;i<60 && Visible;i++) await Task.Delay(60);
                if (Visible || !SearchBusy || SearchClosing) throw new Exception("Cannot resume searches in tray");
                Restore();
                ExitFromTray();
                await Wait("second prompt", "$('searchExitDialog').open");
                await ClickUI("#searchExitBack");
                await Wait("cancel exit keeps current jobs", "!$('searchExitDialog').open && testErrors.length===0");
                if (SearchClosing || !SearchBusy || searchQueued!=1) throw new Exception("Cancel changed jobs");
                await SearchRecords(2,2);
                await ClickUI("#searchJobs > :nth-child(2) [data-search-action=open]");
                await Wait("waiting batch progress remains available after cancelling exit",
                    "model.view==='search' && $('stopSearch').textContent==='撤销排队'");
                closeToTray=false;
                Close();
                await Wait("close set to exit also protects searches", "$('searchExitDialog').open");
                // Lock this test profile's staging file to exercise a real
                // Windows sharing violation, without changing any permissions.
                var id=json.Deserialize<string>(await Script("queueFrames.at(-1).searchJobs[0].id"));
                if (String.IsNullOrEmpty(id) || Path.GetFileName(id)!=id) throw new Exception("Invalid test search id");
                var path=Path.Combine(Program.Profile,"DSH-Go","VideoBatchDesktop","search-results",id+".json");
                using (var held=new FileStream(path+".tmp",FileMode.CreateNew,FileAccess.Write,FileShare.None))
                {
                    await ClickUI("#searchExitStop");
                    await Wait("exit stays open and offers a retry after a failed write",
                        @"$('searchExitDialog').open && $('searchExitContinue').textContent==='重试保存' &&
                        !$('searchExitContinue').disabled && queueFrames.at(-1).searchFailed && queueFrames.at(-1).searchQueued===0");
                    if (File.Exists(path) || exitConfirmed || !SearchBusy) throw new Exception("Lost an unsaved search");
                    await Snapshot("search-retry");
                    await ClickUI("#searchExitStop");
                    await Wait("a failed write requires a separate discard decision",
                        "!$('searchExitDiscard').hidden && $('searchExitStop').hidden && document.activeElement===$('searchExitBack')");
                    await ClickUI("#searchExitBack");
                    await Wait("cancelling discard still permits retry",
                        "$('searchExitDiscard').hidden && !$('searchExitContinue').hidden && !$('searchExitContinue').disabled");
                    await ClickUI("#searchExitBack");
                    await Wait("return from failed exit retires the cancelled waiting page",
                        @"!$('searchExitDialog').open && $('searchStatus').textContent==='已撤销排队' &&
                        $('stopSearch').hidden && queueFrames.at(-1).searchFailed && !queueFrames.at(-1).searchFrozen");
                    if (SearchClosing || !SearchBusy || searchQueued!=0) throw new Exception("Failed save lost its pending batch");
                    Close();
                    await Wait("a second exit still protects the unsaved batch", "$('searchExitDialog').open");
                    await ClickUI("#searchExitStop");
                    await Wait("pending save can be retried after returning",
                        "$('searchExitContinue').textContent==='重试保存' && !$('searchExitContinue').disabled");
                }
                // A retry must persist the partial result before this window
                // closes. The next process checks it and the cancelled waiter.
                FormClosed+=delegate { if (exitConfirmed && !searchBusy && !liveBusy && File.Exists(path)) Log("PASS"); };
                await ClickUI("#searchExitContinue");
                return;
            }
            if (phase=="search-restart")
            {
                await Script(@"saveOptions({autoResolve:true,resolveScope:'all'});
                    window.queueFrames=[];chrome.webview.addEventListener('message',e=>{
                    if(e.data.status==='searchQueue')queueFrames.push(e.data);})");
                await SubmitSearch("/seaside");
                await LeaveSearch(false);
                await SearchRecords(1,3);
                await Wait("two partial lists and one complete list survive restart",
                    "Array.from($('searchRows').children).filter(r=>r.innerText.includes('已停止')).length===2");
                var before=Size;
                Size=MinimumSize;
                await Script("saveOption('theme','light')");
                await Wait("search manager fits the minimum window",
                    @"['searchList','searchPane','transfers'].every(id=>$(id).scrollWidth<=$(id).clientWidth+1)");
                await Snapshot("search-small");
                Size=before;
                await ClickUI("#searchRows .searchRow:last-child [data-search-action=open]");
                await Wait("open saved search as a working list",
                    "model.view==='results' && model.catalog?.restored && model.catalog.items.length===2 && !model.catalog.selected.size");
                await Task.Delay(650);
                await Wait("no automatic network resolution on restore", "model.catalog.items.every(i=>i.status==='pending')");
                await Script("$('filter').value='第二讲';$('filter').oninput()");
                await Wait("Chinese text selects just the second file after restart",
                    "$('videos').querySelectorAll('.result:not([hidden])').length===1 && $('videos').innerText.includes('摄影基础-第二讲.mp4')");
                await ClickUI("#videos .result:not([hidden]) .pick");
                await Wait("filter keeps original index", "model.catalog.selected.size===1 && model.catalog.selected.has(2)");
                await Snapshot("search-restored");
                await ClickUI("#download");
                await Wait("one probe slot keeps selected-item verification waiting for the active search",
                    "prefs.concurrency===1 && model.catalog.phase==='resolving' && !$('destinationDialog').open");
                // One slot is held until we release the fixture from inside
                // the destination dialog. Allow verification in a second slot.
                await Script("saveOption('concurrency',2)");
                await Wait("only selected work verified before download",
                    @"$('destinationDialog').open && !$('confirmDestination').disabled &&
                    model.catalog.items[0].status==='pending' && model.catalog.items[1].status==='resolved'",35);
                await Script("window.currentSearch=model.catalog.id");
                File.WriteAllText(Path.Combine(Program.Profile,"release-seaside"),"ready");
                await Wait("background completion leaves the download dialog, selected row and filter intact",
                    @"queueFrames.some(s=>s.phase==='saved') && !$('confirmDestination').disabled && $('destinationDialog').open &&
                    model.view==='results' && model.catalog.id===currentSearch && model.catalog.selected.has(2) &&
                    model.catalog.selected.size===1 && $('filter').value==='第二讲'",35);
                await ClickUI("#confirmDestination");
                await Wait("successful single download from a saved search", "model.state.status==='done' && model.state.completed===1",50);
                await ClickUI("#backHome");
                await ClickUI("#settings");
                await ClickUI("#generalTab");
                await Wait("default limit", "$('searchLimit').value==='20'");
                await Script("$('searchRetention').scrollIntoView({block:'nearest'})");
                await Snapshot("search-settings");
                foreach (string invalid in new[]{ "0","1.5","201","" })
                {
                    await Script("$('searchLimit').value='"+invalid+"';$('searchLimit').dispatchEvent(new Event('input'))");
                    await Wait("reject invalid retention before writing", "$('applySearchLimit').disabled && $('searchLimit').getAttribute('aria-invalid')==='true'");
                }
                await Script("$('searchLimit').value='2';$('searchLimit').dispatchEvent(new Event('input'))");
                await ClickUI("#applySearchLimit");
                await Wait("reducing retention warns before removing records", "$('confirm').open && $('confirmText').innerText.includes('最早的 2 批')");
                await ClickUI("#keep");
                await ClickUI("#closeSide");
                await SearchRecords(0,4);
                await ClickUI("#backHome");
                await ClickUI("#settings");
                await ClickUI("#generalTab");
                await Script("$('searchLimit').value='2';$('searchLimit').dispatchEvent(new Event('input'))");
                await ClickUI("#applySearchLimit");
                await Wait("confirm shrinking the retained list", "$('confirm').open");
                await ClickUI("#accept");
                await Wait("custom limit applied", "$('searchLimit').value==='2' && $('applySearchLimit').disabled && !$('confirm').open");
                await ClickUI("#closeSide");
                await SearchRecords(0,2);
                await ClickUI("#searchRows [data-search-action=forget]");
                await Wait("confirm record removal", "$('confirm').open");
                await ClickUI("#accept");
                await Wait("only one record removed", "$('searchRows').childElementCount===1 && !$('confirm').open");
            }
            else
            {
                await SearchRecords(0,1);
                await ClickUI("#backHome");
                await ClickUI("#settings");
                await ClickUI("#generalTab");
                await Wait("retention survives restart", "$('searchLimit').value==='2'");
                await ClickUI("#closeSide");
                await TestSearchWhileExiting();
                await TestSearchInTray();
            }
            await Wait("search renderer clean", "!testErrors.length");
            if (SearchBusy) throw new Exception("Completed searches left an exit guard");
            Log("PASS");
            exitConfirmed=true;
            Close();
        }

        private async Task TestSearchWhileExiting()
        {
            await SubmitSearch("/sunset");
            await LeaveSearch(true);
            await SearchRecords(1,1);
            ExitFromTray();
            await Wait("exit freezes dispatch while a search is running", "$('searchExitDialog').open");
            File.WriteAllText(Path.Combine(Program.Profile,"release-sunset"),"ready");
            await Wait("a search can save while exit confirmation is open",
                @"$('searchExitDialog').open && !$('searchJobs').childElementCount &&
                $('searchRows').childElementCount===2 && $('searchRows').querySelector('button').disabled",35);
            await ClickUI("#searchExitBack");
            await Wait("cancel exit restores all saved record actions without a manual refresh",
                @"!$('searchExitDialog').open && $('searchRows').querySelectorAll('button:enabled').length===4");
            await ClickUI("#backHome");
            await Wait("ready for next search", "editing() && !model.pending");
        }

        private async Task TestSearchInTray()
        {
            string links = "https://www.bilibili.com/bangumi/play/ep990002\n" + testServer + "/sunrise";
            await Script(@"saveOptions({autoResolve:false,concurrency:2,closeAction:'tray'});
                window.queueFrames=[];chrome.webview.addEventListener('message',e=>{
                if(e.data.status==='searchQueue')queueFrames.push(e.data);});$('links').value=" + json.Serialize(links) + ";preview()");
            await ClickUI("#start");
            await Wait("one episode list received before leaving",
                "model.view==='search' && queueFrames.some(s=>s.searchJobs[0]?.completed===1)");
            await LeaveSearch(false);
            await Script("$('links').value='https://example.invalid/future';preview()");
            Close();
            if (Visible || !SearchBusy) throw new Exception("Expected an active tray search");
            File.WriteAllText(Path.Combine(Program.Profile,"release-sunrise"),"ready");
            for (int i=0;i<300 && SearchBusy;i++) await Task.Delay(100);
            if (Visible || SearchBusy) throw new Exception("The search did not finish in the tray");
            Restore();
            await Wait("the tray search finished without opening a result or changing the draft",
                "editing() && !model.catalog && $('links').value.endsWith('/future') && $('searchResume').innerText==='查看结果'");
            await ClickUI("#searchResume");
            await Wait("home reuses the latest batch with its requested episode preselected",
                @"model.view==='results' && !model.catalog.restored && model.catalog.items.length===4 &&
                model.catalog.selected.size===1 && model.catalog.selected.has(2)");
            await ClickUI("#edit");
            await Wait("latest batch kept the incoming draft", "editing() && $('links').value.endsWith('/future')");
            await SearchRecords(0,2);
            await ClickUI("#searchRows .searchRow:first-child [data-search-action=open]");
            await Wait("saved copies start with no authorization or implicit selection",
                "model.view==='results' && model.catalog.restored && model.catalog.items.length===4 && !model.catalog.selected.size");
            await ClickUI("#videos .result:nth-child(2) .pick");
            await ClickUI("#resolve");
            await Wait("reopening verifies just the selected episode at the current access level",
                @"model.catalog.phase==='resolved' && model.catalog.total===1 && model.catalog.items[1].height===720 &&
                model.catalog.items[1].biliAccess==='public' && model.catalog.items.filter(i=>i.status==='pending').length===3");
            await Snapshot("search-episode");
            await ClickUI("#edit");
            await Wait("return from an edited saved list", "!$('searchPane').hidden && !$('searchCurrent').hidden");
            await ClickUI("#searchRows .searchRow:last-child [data-search-action=open]");
            await Wait("switching a list protects pending choices", "$('confirm').open && model.confirm.type==='searchReplace'");
            await ClickUI("#keep");
            await ClickUI("#searchCurrent");
            await Wait("cancelling the switch keeps the exact resolution and selection",
                "model.view==='results' && model.catalog.selected.has(2) && model.catalog.items[1].height===720");
        }
    }
}
