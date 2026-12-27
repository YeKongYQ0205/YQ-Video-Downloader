using System;
using System.IO;
using System.Threading.Tasks;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private async Task TestOfflineChecks()
        {
            await Wait("engine startup failed outside native diagnostic","model.screen==='setup' && !$('offlineDiagnostic').hidden");
            await ClickUI("#offlineDiagnostic");
            await ClickUI("#startChecks");
            await Wait("host diagnostics survive missing engine","$('stopChecks').hidden && $('check-engine').dataset.state==='error' && $('check-system').dataset.state==='ok' && $('check-progress').dataset.state==='unknown'",25);
            await Snapshot("offline-checks");
            await ClickUI("#previewChecks");
            await Wait("offline report includes engine failure","$('diagnosticReport').open && /engine-(missing|failed)/.test($('reportPreview').value)");
            await ClickUI("#reportClose");
            await ClickUI("#closeSide");
            Environment.SetEnvironmentVariable("YQ_TEST_ENGINE",Environment.GetEnvironmentVariable("YQ_TEST_RECONNECT"));
            await ClickUI("#reconnect");
            await Wait("engine reconnected once","editing() && model.home.canPlan");
            int original=engine.ProcessId;
            await Script("post('reconnect')");
            await Task.Delay(350);
            if (engine==null || engine.ProcessId!=original || engine.HasExited) throw new Exception("Duplicate engine after repeated request");
            await Wait("duplicate reconnect keeps ready interface","editing() && model.home.canPlan");
            Log("OK  reconnect cannot replace a running writer");
        }

        private async Task TestDiagnostics()
        {
            await Script("$('links').focus(); document.dispatchEvent(new KeyboardEvent('keydown',{key:',',ctrlKey:true}))");
            await Wait("keyboard shortcut opens settings", "model.side");
            await Script("document.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}))");
            await Wait("keyboard shortcut retains text focus","!model.side && document.activeElement===$('links')");
            await Script("$('settings').focus()");
            await ClickUI("#settings");
            await ClickUI("#diagnosticTab");
            await Wait("diagnostic center opens with all 12 checks", "!$('diagnosticOptions').hidden && document.querySelectorAll('.checkRow').length===12");
            await ClickUI("#startChecks");
            await Wait("diagnostics can be stopped", "!$('stopChecks').hidden");
            await ClickUI("#stopChecks");
            await Wait("cancel suppresses late replies", "$('stopChecks').hidden && !document.querySelector('.checkRow[data-state=busy]')");
            await ClickUI("#startChecks");
            await Wait("host and engine respond independently", @"$('stopChecks').hidden && $('check-engine').dataset.state==='ok' &&
                $('check-muxer').dataset.state==='ok' && $('check-downloader').dataset.state==='ok' && $('check-probe').dataset.state==='ok' &&
                $('check-profile').dataset.state==='ok' && $('check-system').dataset.state==='ok' && $('check-storage').dataset.state==='ok' &&
                $('check-network').dataset.state==='unknown' && $('check-media').dataset.state==='unknown'",30);
            await Snapshot("diagnostics-dark");
            await ClickUI("#check-storage button.link");
            await Wait("single check retains other results","$('check-storage').dataset.state==='ok' && $('check-engine').dataset.state==='ok'");
            await ClickUI("#previewChecks");
            await Wait("report contains only safe observations", @"$('diagnosticReport').open && $('reportPreview').value.includes('engine-ok') &&
                !$('reportPreview').value.match(/https?:|\\\\|[a-z]:\\|.exe|fixture|token=|cookie=/i)");
            await Snapshot("report-preview");
            string saved=Path.Combine(Program.Profile,"diagnostic-preview.txt");
            Environment.SetEnvironmentVariable("YQ_REPORT_TEST","cancel");
            await ClickUI("#reportSave");
            await Wait("cancelled export","$('reportOutcome').textContent.includes('取消')");
            if (File.Exists(saved)) throw new Exception("A cancelled report was written");
            Environment.SetEnvironmentVariable("YQ_REPORT_TEST","error");
            await ClickUI("#reportSave");
            await Wait("write failure permits retry","$('reportOutcome').textContent.includes('失败') && !$('reportSave').disabled");
            Environment.SetEnvironmentVariable("YQ_REPORT_TEST","ok");
            await ClickUI("#reportSave");
            await Wait("export saved","$('reportOutcome').textContent.includes('已保存')");
            if (File.ReadAllText(saved)!=previewReport || !await EqualPreview(saved)) throw new Exception("Export differs from preview");
            await ClickUI("#reportClose");
            await ClickUI("#generalTab");
            Environment.SetEnvironmentVariable("YQ_TEST_PLAYER",Environment.GetEnvironmentVariable("YQ_TEST_ENGINE"));
            await ClickUI("#playerSelect");
            await Wait("native selection changes in-app player only","!$('playerReset').hidden && $('playerName').textContent==='Harness.exe'");
            await Wait("old preferences default to balanced","$('performanceMode').value==='balanced'");
            await Script("$('performanceMode').value='performance';$('performanceMode').onchange()");
            await Snapshot("player-preferences");
            await ClickUI("#downloadTab");
            await ClickUI("#settingsRate");
            await Wait("both performance selectors share one preference","$('rateDialog').open && $('rateMode').value==='performance'");
            await Script("$('rateMode').value='eco';$('rateMode').onchange()");
            await Snapshot("download-modes");
            await ClickUI("#rateApply");
            await ClickUI("#generalTab");
            await Wait("low resource mode persisted without reducing saved cap","prefs.performanceMode==='eco' && $('performanceMode').value==='eco' && prefs.concurrency===5");
            await Script("$('performanceMode').value='balanced';$('performanceMode').onchange()");
            await ClickUI("#playerReset");
            await Wait("system default restored","$('playerReset').hidden && $('playerName').textContent.includes('系统默认')");
            await Script("saveOption('theme','light')");
            await ClickUI("#diagnosticTab");
            await Snapshot("diagnostics-light");
            Size=MinimumSize;
            await Task.Delay(400);
            await Wait("small desktop has no clipped actions",@"$('diagnosticOptions').scrollWidth<=$('diagnosticOptions').clientWidth+1 &&
              $('side').querySelector('.rail').scrollWidth<=$('side').querySelector('.rail').clientWidth+1 &&
              $('startChecks').getBoundingClientRect().right<=innerWidth");
            await Snapshot("diagnostics-small");
            await Script("document.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}))");
            await Wait("settings return to original focus","!model.side && document.activeElement===$('settings')");
            await Wait("diagnostic renderer errors","testErrors.length===0");
        }
        private async Task<bool> EqualPreview(string path)
        {
            string text=File.ReadAllText(path).Replace("\r\n","\n");
            return await Script("$('reportPreview').value==="+json.Serialize(text))=="true";
        }
    }
}
