// Compiled only in the isolated desktop harness.
using System;
using System.IO;
using System.Threading.Tasks;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private async Task TestQueueControl()
        {
            await Wait("ready for queue control", "editing() && model.home.canPlan");
            await TestQueueRepaint();
            await Script(@"saveOptions({mode:'',autoResolve:false,quality:'best',codec:'',theme:'dark',subtitles:[],cover:false,
                repeatPolicy:'copy',naming:'',biliSession:false});
                window.queueRow=n=>model.state.items?.find(x=>x.link===n);
                window.lane=n=>[...$('items').children].find(el=>Number(el.dataset.link)===n);");
            await ClickUI("#manager");
            await ClickUI("#bandwidth");
            await Script("$('rateSlots').value='2';$('rateInput').value='384';$('rateInput').dispatchEvent(new Event('input'))");
            await Wait("two 192 KB/s shares", "$('rateEstimate').textContent.includes('192 KB/s')");
            await Snapshot("bandwidth");
            await ClickUI("#rateApply");
            await Wait("bandwidth saved", "JSON.parse(localStorage.preferences).rateKiB===384 && prefs.concurrency===2");
            await ClickUI("#backHome");
            await Search("/one.mp4\n/two.mp4\n/plan-a.mp4\n/plan-b.mp4\n/destination.mp4",5);
            await ClickUI("#all");
            await ClickUI("#resolve");
            await Wait("known sizes for the entire queue", "model.catalog?.phase==='resolved' && review && !$('download').disabled",35);
            var timer=System.Diagnostics.Stopwatch.StartNew();
            await DownloadSelection();
            await Wait("both transfer slots active with recent ETA", "queueRow(1)?.eta>0 && queueRow(2)?.eta>0 && model.state.eta>0 && $('batchTime').textContent.includes('本批约剩')",30);
            await Wait("aggregate rate within shares", "model.state.speed>0 && model.state.speed<540*1024",5);
            await Snapshot("batch-eta");
            await Script("lane(3).querySelector('.itemToggle').click()");
            await Wait("manual pause removes finite batch ETA", "queueRow(3)?.status==='paused' && !model.state.eta && $('batchTime').textContent.includes('暂停')");
            await Script("lane(5).querySelector('.itemMenu').click()");
            await ClickUI("#prioritize");
            await Wait("queued item pinned without disrupting active transfers",
                "$('items').firstElementChild===lane(5) && queueRow(5)?.priority>0 && queueRow(1)?.status==='downloading' && queueRow(2)?.status==='downloading' && queueRow(3)?.status==='paused'");
            await Snapshot("queue-priority");
            await ClickUI("#bandwidth");
            await Script("$('rateSlots').value='1';$('rateInput').value='1024';$('rateInput').dispatchEvent(new Event('input'))");
            await ClickUI("#rateApply");
            await Wait("next grant honors pin and new limit", "queueRow(5)?.status==='downloading' && queueRow(4)?.status==='queued' && queueRow(3)?.status==='paused'",35);
            if (timer.Elapsed.TotalSeconds<9) throw new Exception("Active slots exceeded the original media budget");
            await Script("lane(3).querySelector('.itemToggle').click()");
            await Wait("all five files saved", "model.state.status==='done' && model.state.completed===5",48);
            string folder=Path.Combine(Program.Profile,"队列样例");
            if (Directory.GetFiles(folder,"*.mp4",SearchOption.AllDirectories).Length!=5) throw new Exception("Queue output count");
            await ClickUI("#bandwidth");
            await ClickUI("#rateDialog [data-rate='0']");
            await ClickUI("#rateApply");
            await Wait("rate removed", "!prefs.rateKiB");
        }

        private async Task TestQueueRepaint()
        {
            // Every message has fresh objects, even when only one transfer advanced.
            string result = await Script(@"(()=>{
                const items=Array.from({length:51},(_,i)=>({link:i+1,status:'queued',title:'作品 '+(i+1)}));
                const paint=(status='downloading')=>renderQueue({status,links:items.length,items:items.map(x=>({...x}))});
                const list=$('items'), row=n=>list.querySelector('[data-link=""'+n+'""]');
                Object.assign(items[0],{status:'downloading',size:1000,bytes:100});
                paint();
                const changes=new MutationObserver(()=>{});
                changes.observe(row(2),{attributes:true,childList:true,subtree:true,characterData:true});
                items[0].bytes=500;
                paint();
                const writes=changes.takeRecords().length;
                changes.disconnect();
                const advanced=row(1).querySelector('progress').value===50;
                const second=row(2);
                items[1].priority=1;
                [items[0],items[1]]=[items[1],items[0]];
                paint();
                const pinned=list.firstElementChild===second && second.dataset.priority==='true';
                paint('pausing');
                const locked=row(2).querySelector('.itemToggle').disabled;
                Object.assign(items[0],{status:'failed',imageCount:3,missing:[1,3]});
                paint();
                items[0].missing=[2];
                paint();
                const retry=row(2).querySelector('.imageRetry select');
                const changed=!retry.disabled && retry.options.length===1 && retry.value==='2';
                items.shift();
                paint();
                const removed=!second.isConnected && list.children.length===50 && row(1).querySelector('progress').value===50;
                list.replaceChildren();
                return writes===0 && advanced && pinned && locked && changed && removed || {writes,advanced,pinned,locked,changed,removed};
            })()");
            if (result != "true") throw new Exception("Unexpected queue repaint: " + result);
            Log("OK  progress leaves unchanged rows alone and updates priority, pause and image retries");
        }

        private async Task HistoryCommand(string action)
        {
            await Script(@"$('historyRows').firstElementChild.dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,cancelable:true,clientX:500,clientY:180}))");
            await ClickUI("#historyMenu [data-act='" + action + "']");
        }

        private async Task TestDownloadHistory()
        {
            await Wait("history fixture initialized", "editing() && model.home.canPlan");
            await Script(@"saveOptions({mode:'',autoResolve:false,quality:'best',codec:'',theme:'dark',subtitles:[],cover:false,
                repeatPolicy:'copy',naming:'',biliSession:false});
                window.filterLocal=value=>{$('historyQuery').value=value;$('historyQuery').dispatchEvent(new Event('input'));};
                window.currentRecord=()=>$('historyRows').firstElementChild?.entry;
                window.historyReady=()=>!$('historyList').hasAttribute('aria-busy') && !!currentRecord()");
            if (phase == "local-history")
            {
                await Search("/shoreline140",1);
                await ClickUI("#all");
                await Wait("one selected", "review && !$('download').disabled");
                await DownloadSelection();
                await Wait("local source download completed", "model.state.status==='done' && model.state.completed===1",50);
                await ClickUI("#finishedTab");
                await ClickUI("#clearDone");
                await Wait("clear current list", "editing() && !batches.size && !model.pending");
            }
            await ClickUI("#manager");
            await ClickUI("#historyTab");
            await Wait("history entries available", "localDownloads.active() && historyReady() && $('historyRows').children.length>=6");
            await Script("filterLocal('shoreline 140');$('historyPlatform').value='127.0.0.1';$('historyType').value='video';$('historyType').dispatchEvent(new Event('change'))");
            await Wait("combined history search", "historyReady() && currentRecord().title.includes('Shoreline') && currentRecord().path.includes('历史样例')");
            await Wait("completed metadata", "currentRecord().date>0 && currentRecord().size>0 && currentRecord().canSearch && currentRecord().canRelink && currentRecord().state==='saved'");
            if (phase == "local-history") return;
            string folder = Path.Combine(Program.Profile, "历史样例");
            string[] saved = Directory.GetFiles(folder,"*.mp4",SearchOption.AllDirectories);
            if (saved.Length!=1) throw new Exception("Missing fixture file");
            await Script("$('historyRows').firstElementChild.dispatchEvent(new MouseEvent('dblclick',{bubbles:true}))");
            await Task.Delay(450);
            if (testHistoryAction!="historyPlay" || testHistoryValue!=saved[0]) throw new Exception("Wrong default player request");
            await HistoryCommand("Locate");
            await Task.Delay(450);
            if (testHistoryAction!="historyLocate" || testHistoryValue!=saved[0]) throw new Exception("Wrong Explorer request");
            await HistoryCommand("Copy");
            await Wait("safe link transferred to test clipboard", "$('note').innerText.includes('已复制')");
            if (testHistoryAction!="historyCopy" || testHistoryValue!=testServer+"/shoreline140") throw new Exception("Wrong original link");
            string stem = Path.Combine(Directory.CreateDirectory(Path.Combine(Program.Profile,"迁移样例")).FullName,"潮汐");
            File.Move(saved[0],stem+".mp4");
            await ClickUI("#historyRefresh");
            await Wait("record survives move", "historyReady() && currentRecord().state==='missing' && !!currentRecord().reason");
            await HistoryCommand("Play");
            await Wait("missing path is never sent to the player", "historyReady() && $('note').textContent.includes(currentRecord().reason)");
            if (testHistoryAction!="historyCopy") throw new Exception("Missing file passed to shell");
            pickedTestFile=stem+".mp4";
            await HistoryCommand("Pick");
            await Wait("verified relink by digest", "historyReady() && currentRecord().state==='saved' && currentRecord().path.endsWith('潮汐.mp4')");
            await HistoryCommand("Extras");
            await Script("$('extrasLang').value='ja'");
            await ClickUI("#extrasSubtitle");
            await Wait("single attachment retry", "$('extrasSubtitle').textContent==='重试字幕' && !$('extrasCover').disabled",35);
            await ClickUI("#extrasCover");
            await Wait("cover succeeds independently", "$('extrasCoverResult').textContent.includes('已保存') && $('extrasSubtitle').textContent==='重试字幕'",35);
            await Snapshot("history-attachments");
            await Script("$('extrasLang').value='en';$('extrasLang').dispatchEvent(new Event('change'))");
            await ClickUI("#extrasSubtitle");
            await Wait("subtitle retry succeeds", "$('extrasSubResult').textContent.includes('已保存') && historyReady()",35);
            if (!File.Exists(stem+".cover.png") || !File.ReadAllText(stem+".en.srt").Contains("The tide comes in."))
                throw new Exception("Wrong history attachment path");
            await ClickUI("#extrasClose");
            await HistoryCommand("Replay");
            await Wait("reopened after restart", "model.catalog?.phase==='resolved' && model.catalog.selected.has(1) && review && !model.pending",40);
            await AskDownloadLocation();
            await Wait("intentional replay keeps the original", "$('batchPolicy').value==='copy'");
            await Script("cancelDestination()");
            await ClickUI("#edit");
            await Wait("return from replay", "editing() && !model.pending");
            await ClickUI("#manager");
            await ClickUI("#historyTab");
            await ClickUI("#historyClear");
            await Script("filterLocal('山川影像')");
            await Wait("author and platform metadata", "historyReady() && $('historyRows').childElementCount===5 && currentRecord().number.includes('av91002')");
            await Snapshot("download-history");
            var originalSize=Size;
            Size=MinimumSize;
            await Script("saveOption('theme','light')");
            await Wait("history in the minimum window", @"innerWidth<745 && $('historyPane').scrollWidth<=$('historyPane').clientWidth+1 &&
                $('transfers').scrollWidth<=$('transfers').clientWidth+1 && $('historyList').scrollWidth<=$('historyList').clientWidth+1 &&
                $('historyList').getBoundingClientRect().bottom<=$('statusBar').getBoundingClientRect().top+1");
            await ClickUI("#historyRows .historyRow:first-child button");
            await Wait("accessible history menu inside the window", @"!$('historyMenu').hidden && $('historyMenu').getBoundingClientRect().bottom<innerHeight &&
                $('historyMenu').getBoundingClientRect().right<innerWidth");
            await Snapshot("history-small");
            await Script("document.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}));saveOption('theme','dark')");
            Size=originalSize;
            await Wait("escape dismisses only the menu", "$('historyMenu').hidden && localDownloads.active()");
            await Script("filterLocal('av91002');$('historyFrom').value='2000-01-01';$('historyTo').value='2099-01-01';$('historyTo').dispatchEvent(new Event('change'))");
            await Wait("ID and date filter", "historyReady() && $('historyRows').childElementCount===5");
            await Script("filterLocal('如何选择镜头')");
            await Wait("second episode", "historyReady() && $('historyRows').childElementCount===1");
            await HistoryCommand("Quality");
            await Wait("only the matching episode is selected", "model.catalog?.selected.size===1 && model.catalog.selected.has(2) && !model.catalog.replay.reuseSpec");
            await ClickUI("#edit");
            await Wait("end quality review", "editing() && !model.pending");
            await ClickUI("#manager");
            await ClickUI("#historyTab");
            await ClickUI("#historyClear");
            await Script("filterLocal('山川影像')");
            await Wait("bulk cleanup page", "historyReady() && $('historyRows').childElementCount===5");
            await ClickUI("#historyAll");
            await Wait("history deletion labels", "$('historyForget').innerText==='删除选中项' && $('historyMenu').querySelector('[data-act=Forget]').textContent.trim()==='删除'");
            await ClickUI("#historyRows .historyRow:first-child button");
            await Wait("selected history actions are available", "!$('historyMenu').hidden && !$('historyForget').disabled");
            await Snapshot("history-actions");
            await Script("document.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}))");
            await Wait("dismissing actions keeps the selection", "$('historyMenu').hidden && $('historyAll').checked");
            await ClickUI("#historyForget");
            await Wait("delete requires confirmation", "$('confirm').open && $('accept').innerText==='删除'");
            await Snapshot("history-confirm");
            await ClickUI("#keep");
            await Wait("cancel keeps the full selection", "!$('confirm').open && $('historyRows').childElementCount===5 && $('historyAll').checked");
            await ClickUI("#historyForget");
            await Wait("confirmation explains deduplication and disk retention", "$('confirmText').textContent.includes('查重') && $('confirmText').textContent.includes('磁盘文件')");
            await ClickUI("#accept");
            await Wait("filtered rows removed", "!$('historyEmpty').hidden && !$('historyRows').childElementCount");
            await Script("filterLocal('shoreline 140')");
            await Wait("independent records survive removal", "historyReady() && currentRecord().path.endsWith('潮汐.mp4')");
            await HistoryCommand("Forget");
            await ClickUI("#accept");
            await Wait("single record removed", "!$('historyEmpty').hidden && !$('historyRows').childElementCount");
            if (!File.Exists(stem+".mp4") || !File.Exists(stem+".cover.png") || !File.Exists(stem+".en.srt"))
                throw new Exception("History removal touched files");
        }

        private async Task TestEpisodes()
        {
            await Wait("home is ready", "editing() && model.home.canPlan");
            await Script(@"saveOptions({quality:'1080',mode:'',codec:'',autoResolve:false,theme:'dark',biliSession:false});
                $('links').value='BV1Qn411X7Q9\nav91002\nBV123\nhttps://m.bilibili.com/video/BV1Qn411X7Q9/?p=3';
                $('links').dispatchEvent(new Event('input'))");
            await Wait("invalid ID reports the physical line", "$('hint').textContent.includes('第 3 行') && !$('start').disabled");
            await Snapshot("mixed-input");
            await ClickUI("#start");
            await Wait("BV, av and selected part converge on twelve distinct CIDs",
                "model.catalog?.phase==='results' && model.catalog.items.length===12 && model.catalog.local?.length===12");
            await Wait("file states separate an unavailable drive, a missing file and a different quality",
                "model.catalog.local.slice(0,6).map(x=>x.state).join(',')==='saved,saved,missing,unverified,different,new'");
            await Script(@"window.episodePick=(n,shift=false,selector='.pick')=>{
                 const row=$('videos').children[n-1],el=row.querySelector(selector);
                 el.dispatchEvent(new MouseEvent('click',{bubbles:true,cancelable:true,shiftKey:shift}));
               };
               episodePick(7);episodePick(4,true,'.title')");
            await Wait("upward range through the row caption", "[4,5,6,7].every(n=>model.catalog.selected.has(n)) && model.catalog.selected.size===4");
            await ClickUI("#all");
            await ClickUI("#all");
            await Script(@"$('filter').value='构图';$('filter').dispatchEvent(new Event('input'));episodePick(1);episodePick(6,true)");
            await Wait("filtered shift click leaves all hidden rows unchecked",
                "model.catalog.selected.size===2 && model.catalog.selected.has(1) && model.catalog.selected.has(6)");
            await Script(@"$('filter').value='';$('filter').dispatchEvent(new Event('input'));episodePick(1);episodePick(6);episodePick(3);episodePick(6,true)");
            await Wait("downward range marks the visible controls", "document.querySelectorAll('#videos .pick:checked').length===4 && model.catalog.selected.has(4)");
            await Wait("column alignment and no page overflow", "$('videos').scrollWidth<=$('videos').clientWidth+1 && document.body.scrollWidth<=innerWidth+1");
            await Snapshot("edition-states");
            await Script("saveOption('quality','best')");
            await Wait("automatic preference rechecks stored variants", "model.catalog.local[4].state==='saved'");
            await ClickUI("#verifyFiles");
            await Wait("manual disk check finishes", "$('verifyFiles').innerText.includes('刷新文件状态')");
            await ClickUI("#edit");
            await Wait("original input survives back", "editing() && $('links').value.includes('BV123')");
        }
    }
}
