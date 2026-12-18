#if UITEST
using System;
using System.Diagnostics;
using System.Drawing;
using System.Windows.Forms;
using System.IO;
using System.Threading.Tasks;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private async Task SelectBatch(int index)
        {
            await ClickUI("#batchList button:nth-child(" + index + ")");
            await Wait("selected batch " + index, "!model.pending && model.state.batch===" + index +
                " && $('openBatch').title===model.state.folder && $('footText').title===model.state.folder");
        }

        private async Task CheckBatchWakeup()
        {
            Close();
            await Wait("close offers tray while both batches are active",
                "$('confirm').open && model.confirm?.type==='closing' && $('accept').textContent==='转到托盘'");
            await ClickUI("#accept");
            for (int i = 0; i < 40 && Visible; i++) await Task.Delay(50);
            if (Visible || !tray.Visible) throw new Exception("Could not hide window in tray");
            var info = new ProcessStartInfo(Application.ExecutablePath) {
                UseShellExecute = false, CreateNoWindow = true, WindowStyle = ProcessWindowStyle.Hidden
            };
            info.EnvironmentVariables["YQ_TEST_PHASE"] = "wake";
            using (Process other = Process.Start(info))
            {
                if (!await Task.Run(() => other.WaitForExit(6000)) || other.ExitCode != 0)
                    throw new Exception("Second launch did not exit cleanly");
            }
            for (int i = 0; i < 40 && !Visible; i++) await Task.Delay(50);
            if (!Visible || !busy) throw new Exception("Second launch did not restore the active download window");
            await Wait("tray wake-up retains both batches", "batches.size===2 && batches.running===2 && model.state.batch===2");
        }

        private async Task OpenManagerSettings()
        {
            await Wait("only the default folder shortcut on the manager toolbar", @"!model.pending && model.view==='transfers' &&
                Array.from($('toolbar').querySelectorAll('nav button')).filter(b=>b.getClientRects().length).map(b=>b.id).join(',')==='openFolder' &&
                $('openFolder').title.endsWith(model.home.folder) && $('openBatch').title===model.state.folder");
            await Script("document.dispatchEvent(new KeyboardEvent('keydown',{key:',',ctrlKey:true,cancelable:true}))");
            await Wait("keyboard opens manager settings", "model.side && !$('downloadOptions').hidden");
        }

        // All transfers in this scenario run the production pipeline on local HTTP
        // media. Only the second batch loses access during the first restart.
        private async Task TestMultipleBatches()
        {
            await Wait("initial custom destination", "editing() && model.home.custom && model.home.folder.endsWith('首批位置')");
            await Script("saveOption('theme','dark');saveOption('quality','720');saveOption('concurrency',2);saveOption('notify',false)");
            await Search("/batch-a.mp4", 1);
            await ClickUI("#all");
            await DownloadSelection();
            await Wait("first batch writing", "batches.size===1 && model.state.bytes>=262144 && model.state.quality==='720'");
            await Script(@"window.batchA=batches.current;
                window.fitsMulti=()=>Array.from(document.querySelectorAll('header,footer,.rail,.split,#batchActions,#transfers,.video,.stats'))
                    .every(e=>!e.getClientRects().length||(e.scrollWidth<=e.clientWidth+1 && e.getBoundingClientRect().right<=innerWidth+1))");
            await OpenManagerSettings();
            await ClickUI("#defaultFolder");
            await Wait("default directory held in the draft", @"!model.pending && model.home.custom && $('path').textContent.endsWith('并行下载') && settings.dirty");
            await ClickUI("#cancelOutput");
            await Wait("cancel restores unchanged folder", @"!settings.dirty && model.home.custom && !$('directory').disabled &&
                $('path').textContent.endsWith('首批位置') && !$('defaultFolder').hidden");
            await ClickUI("#defaultFolder");
            await Wait("new ticket after cancelled folder", "!model.pending && settings.dirty && $('path').textContent.endsWith('并行下载')");
            await ClickUI("#mediaTab");
            await ClickUI("input[name=quality][value='1080']+span");
            await ClickUI("#applyOutput");
            await Wait("default changed only for new batches", @"!model.pending && !model.home.custom && model.home.folder.endsWith('并行下载')
                && batchA.state.folder.includes('首批位置') && batches.running===1 && !settings.dirty && prefs.quality==='1080'");
            await ClickUI("#closeSide");
            await ClickUI("#newBatch");
            await Search("/batch-b.mp4\n/quality.m3u8", 2);
            await ClickUI("#videos .result:nth-child(2) .pick");
            await ClickUI("#resolve");
            await Wait("more results during transfer", @"model.catalog.phase==='resolved' &&
                document.querySelector('#videos .result:nth-child(2) .quality select')?.options.length===2", 30);
            await Script(@"const rendition=document.querySelector('#videos .result:nth-child(2) .quality select');
                rendition.value='2';rendition.dispatchEvent(new Event('change',{bubbles:true}));
                $('videos').lastElementChild.querySelector('.pick').click();
                $('videos').firstElementChild.querySelector('.pick').click();
                window.criterion=model.catalog.items[0].title||'batch';
                $('filter').value=criterion;$('filter').oninput();window.progressA=batchA.state.bytes");
            await ClickUI("#resultsManager");
            await Wait("manager continues first batch", "model.view==='transfers' && batchA.state.bytes>progressA && !model.pending");
            await ClickUI("#backHome");
            await Wait("search, filter, check box and explicit quality kept", @"model.view==='results' && $('filter').value===criterion &&
                model.catalog.choices.get(2)===2 && model.catalog.selected.size===1 && model.catalog.selected.has(1) && !$('download').disabled");
            await DownloadSelection();
            await Wait("two real simultaneous transfers", @"batches.size===2 && batches.running===2 && model.state.bytes>=262144 &&
                batchA.state.status==='downloading' && model.state.quality==='1080' && batchA.state.quality==='720' &&
                model.state.folder.includes('并行下载') && model.state.id!==batchA.state.id && fitsMulti()");
            await CheckBatchWakeup();
            await Script("window.batchB=batches.current;window.progressB=batchB.state.bytes");
            await ClickUI("#newBatch");
            await Search("/batch-c.mp4", 1);
            await ClickUI("#all");
            await DownloadSelection();
            await Wait("third batch waits at shared limit", @"model.state.batch===3 && model.state.status==='queued' &&
                batches.remaining===3 && batchB.state.bytes>progressB && batchA.state.status==='downloading' && fitsMulti()");
            string checkpointC = await SelectedCheckpoint();
            await OpenManagerSettings();
            await ClickUI("#more");
            await Wait("draft does not raise concurrency", "prefs.concurrency===2 && model.state.status==='queued'");
            await ClickUI("#applyOutput");
            await ClickUI("#closeSide");
            await Wait("higher limit starts waiting job", "prefs.concurrency===3 && model.state.bytes>=65536 && batchA.state.status==='downloading' && batchB.state.status==='downloading'");
            await OpenManagerSettings();
            await ClickUI("#less");
            await ClickUI("#applyOutput");
            await ClickUI("#closeSide");
            await Wait("lower limit lets old transfers drain", "prefs.concurrency===2 && [...batches.jobs.values()].every(j=>j.state.status==='downloading')");
            await ClickUI("#toggle");
            await Wait("only C paused after lowering limit", "model.state.status==='paused' && batches.running===2 && !model.pending");
            await ClickUI("#toggle");
            await Wait("shared limit applies on resume", "model.state.status==='queued' && !model.pending");
            await ClickUI("#toggle");
            await Wait("pause while queued", "model.state.status==='paused' && batches.running===2 && !model.pending");
            await ClickUI("#toggle");
            await Wait("rejoin the queue", "model.state.status==='queued' && batches.running===3 && !model.pending");
            await SelectBatch(1);
            await Snapshot("13-multi");
            Size standard = Size;
            Size = MinimumSize;
            await Script("saveOption('theme','light')");
            await Wait("compact batch switcher fits", "fitsMulti() && $('batchSelect').getClientRects().length && $('batchSelect').options.length===3");
            await Script("$('batchSelect').selectedIndex=1;$('batchSelect').dispatchEvent(new Event('change'))");
            await Wait("compact switch changes selected batch", "model.state.batch===2 && model.state.quality==='1080' && fitsMulti()");
            await Snapshot("14-multi-small");
            Size = standard;
            await Script("saveOption('theme','dark')");
            await Wait("wide batch list restored", "$('batchList').getClientRects().length && fitsMulti()");
            await SelectBatch(1);
            await ClickUI("#toggle");
            await Wait("pausing A releases its slot to C", @"batchA.state.status==='paused' && batchB.state.status==='downloading' &&
                Array.from(batches.jobs.values())[2].state.bytes>=65536 && batches.running===2 && model.state.batch===1");
            await VerifyPartial("multi-paused");
            await SelectBatch(3);
            await ClickUI("#cancel");
            await Wait("cancel identifies selected batch", "$('confirm').open && $('confirmTitle').textContent.includes('03')");
            await ClickUI("#keep");
            await Wait("dismissal keeps all jobs", "!$('confirm').open && batches.size===3 && batches.running===2");
            await ClickUI("#cancel");
            await ClickUI("#accept");
            await Wait("cancelling C preserves A and B", @"batches.size===2 && batches.running===1 && batches.current===batchB &&
                batchA.state.status==='paused' && batchB.state.status==='downloading' && !model.pending");
            if (Directory.Exists(checkpointC)) throw new Exception("Cancelled batch still owns temporary files");
            await SelectBatch(1);
            if (!busy) throw new Exception("Background batch lost the native exit guard");
            Close();
            await Wait("close with a paused selection detects other active batch", "$('confirm').open && model.confirm?.type==='closing'");
            await Wait("no renderer errors", "testErrors.length===0");
            Log("PASS");
            await Script("$('other').click()");
        }

        private async Task TestMultipleRestart()
        {
            await Wait("restart restores both checkpoints paused", @"model.screen==='transfers' && batches.size===2 &&
                batches.running===0 && batches.remaining===2 && [...batches.jobs.values()].every(j=>j.state.status==='paused')");
            await SelectBatch(1);
            await Wait("A retains custom folder and quality", "model.state.folder.includes('首批位置') && model.state.quality==='720'");
            await VerifyPartial("multi-a");
            await SelectBatch(2);
            await Wait("B retains new folder and quality", "model.state.folder.includes('并行下载') && model.state.quality==='1080'");
            await VerifyPartial("multi-b");
            await ClickUI("#toggle");
            await Wait("only B fails, retry available", @"model.state.status==='failed' && $('toggle').textContent.includes('重试下载') &&
                batches.running===0 && [...batches.jobs.values()][0].state.status==='paused'", 65);
            if (!tray.Text.Contains("批次 02") || busy) throw new Exception("Tray did not identify the failed batch");
            await Snapshot("15-retry");
            File.WriteAllText(Path.Combine(Program.Profile, "retry-b"), "ok");
            await ClickUI("#toggle");
            await Wait("retry B uses the saved partial file", "model.state.status==='downloading' && model.state.bytes>0 && batches.running===1");
            await SelectBatch(1);
            await ClickUI("#toggle");
            await Wait("A resumes in parallel with retry B", "batches.running===2 && model.state.status==='downloading' && model.state.bytes>0");
            await Wait("two separate completed receipts", @"batches.running===0 && batches.size===2 && model.state.batch===1 &&
                [...batches.jobs.values()].every(j=>j.state.status==='done' && j.state.completed===1) && model.finished", 60);
            await Snapshot("16-complete");
            await ClickUI("#clearDone");
            await Wait("clear only selected receipt", "model.state.batch===2 && batches.size===1 && model.finished && $('finishedRows').childElementCount===1");
            await ClickUI("#clearDone");
            await Wait("all cleared, ready for next batch", "batches.size===0 && editing() && model.state.status==='idle' && !model.pending");
        }
    }
}
#endif
