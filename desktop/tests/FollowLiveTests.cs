using System;
using System.IO;
using System.Threading.Tasks;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private async Task OpenFollowLive()
        {
            await ClickUI("#account");
            await Wait("profile has follow shortcut and clickable submission count", @"document.querySelector('button[data-key=uploadCount]') &&
                document.querySelector('.spaceShortcut').dataset.key==='follow' && !document.querySelector('.spaceShortcut[data-key=uploads]')");
            await ClickUI("[data-key=follow]");
            await Wait("341 creators across seven private pages", @"$('spaceHeading').innerText==='关注主播' &&
                document.querySelector('[data-tab=all] small')?.textContent==='341' && fc(200)?.dataset.state==='online' && !privateLeak");
        }

        private async Task ChangeFollow(string id, string value)
        {
            await Script("$('"+id+"').value='"+value+"';$('"+id+"').dispatchEvent(new Event('change',{bubbles:true}))");
            await Wait("global option saved "+id, "document.querySelector('.followSaveState').textContent.includes('已自动保存')");
        }

        private async Task ChangePriority(string id,string control)
        {
            await ClickUI("[data-grade='"+id+"'] "+control);
            await Wait("grade change saved "+id+" "+control,"document.querySelector('.followSaveState').textContent.includes('已自动保存')");
        }

        private async Task SetFollowAutomatic(int mid, bool enabled)
        {
            await ClickUI("[data-mid='"+mid+"'] .followEdit");
            await Wait("creator overrides open "+mid,"$('followAlways') && $('followAlways').checked==="+(!enabled?"true":"false"));
            await ClickUI("#followAlways");
            await ClickUI("#followSave");
            await Wait("creator settings saved "+mid, "fc("+mid+") && !$('followSave')");
        }

        private async Task TestFollowLive()
        {
            fixtureLogin = true;
            await Script(@"window.privateLeak=false;
                bridge.addEventListener('message',e=>{if(/test-private|fixture-secret|followRead|wbi_img|qrcode_key/.test(JSON.stringify(e.data))) privateLeak=true;});
                window.fc=id=>document.querySelector('[data-mid='+JSON.stringify(String(id))+']');
                window.fj=id=>[...liveUI.state.jobs.values()].find(x=>x.liveID===String(id+1000));
                window.gradeOrder=()=>[...document.querySelectorAll('#followPriority li')].map(row=>(row.querySelector('input').checked?'':'-')+row.dataset.grade).join(',');
                window.followFits=()=>[$('space'),$('spaceScroll'),$('followTop'),$('followBar'),...document.querySelectorAll('.followActions,.followFields,.followPolicy,.followPriorityRow')]
                    .every(el=>el.hidden||el.scrollWidth<=el.clientWidth+1);
                saveOptions({biliSession:true,autoResolve:false,theme:'dark'});syncTheme();syncBiliSession()");
            await Wait("verified isolated profile", "model.biliAccess==='login' && editing()");
            if (phase=="follow-restart")
            {
                await Wait("enrolled creator starts after restart without opening space", "fj(206)?.phase==='recording' && liveUI.state.running===1");
                if (!liveBusy) throw new Exception("Background recording did not guard closing");
                await OpenFollowLive();
                await ClickUI("#followSettings");
                await Wait("saved order and disabled grades survive restart", "gradeOrder()==='400,10000,250,150,-80' && $('followSegment').value==='300'");
                await ClickUI("#spaceBack");
                await Wait("fresh launch clears once, preserves star and recurring rule", @"!fj(205) && !fj(207) && !fj(203) &&
                    fc(204).querySelector('.followPin').getAttribute('aria-pressed')==='true' && fc(207).querySelector('.followMain').textContent==='预约' &&
                    document.querySelector('[data-tab=plans] small').textContent==='1'");
                await ClickUI("[data-mid='207'] .followMain");
                await Wait("reminder clock survives restart", "fc(207).textContent.includes('取消预约') && !$('followReminder').open");
                await ClickUI("[data-mid='207'] .followMain");
                await Wait("cancel only this booking", "!fc(207).textContent.includes('取消预约')");
                await Script("localStorage.setItem('followReminderShownAt',String(Date.now()-86400001))");
                await ClickUI("[data-mid='207'] .followMain");
                await Wait("first success after 24 hours reminds again", @"$('followReminder').open && fc(207).textContent.includes('已预约') &&
                    Date.now()-Number(localStorage.getItem('followReminderShownAt'))<10000");
                await ClickUI("#followAcknowledge");
                await ClickUI("[data-mid='207'] .followMain");
                await Wait("cancel after reminder", "fc(207).querySelector('.followMain').textContent==='预约'");
                await ClickUI("[data-mid='205'] .followMain");
                await Wait("single card starts directly", "fj(205)?.phase==='recording' && liveUI.state.running===2 && space.visible && !$('followDialog').open");
                await ClickUI("[data-mid='200'] .followEdit");
                await Wait("per creator parameters persisted", @"$('followSegment').value==='60' && $('followQuality').value==='250' &&
                    $('followChoose').title.endsWith('关注单独') && !$('followAlways').checked");
                await ClickUI("#followInherit");
                await Wait("inherit global option by option", @"$('followSegment').value==='' && $('followQuality').value==='' && $('followChoose').title.endsWith('关注默认')");
                await ClickUI("#followSave");
                await Wait("back to grid", "fc(205) && !$('followDialog').open");
                await ClickUI("#spaceBack");
                await ClickUI("#spaceLogout");
                fixtureLogin=false;
                await ClickUI("#accept");
                await Wait("logout keeps two current recordings", "model.biliAccess==='guest' && !space.visible && liveUI.state.running===2");
                await ClickUI("#manager");
                await Wait("recording manager accessible while logged out", "liveUI.active() && fj(206).elapsed>=2 && fj(205).elapsed>=2");
                await ClickUI(".liveTask[data-phase=recording] .liveStop");
                await Wait("stop one after logout", "liveUI.state.running===1");
                await ClickUI(".liveTask[data-phase=recording] .liveStop");
                await Wait("both recordings saved after logout", "liveUI.state.running===0 && fj(206).completed===1 && fj(205).completed===1");
                return;
            }
            await Search("/one.mp4",1);
            await ClickUI("#all");
            await Wait("existing foreground selection", "model.catalog.selected.size===1");
            await Script("window.originalCatalog=model.catalog.id");
            await OpenFollowLive();
            await Wait("cover, user portrait, status, time and four columns", @"fc(200).querySelector('.followCover.pictured') &&
                fc(200).querySelector('.avatar.pictured') && fc(200).querySelector('.followTime').textContent.split(':').length===3 &&
                getComputedStyle(document.querySelector('.followGrid')).gridTemplateColumns.split(' ').length===4 && followFits()");
            await Wait("cover controls stay left, centered and right", @"(()=>{
                const box=s=>fc(200).querySelector(s)?.getBoundingClientRect(), c=box('.followCover'),t=box('.followTime'), p=box('.followCover input'), a=box('.followState');
                return p && a.left-c.left<17 && c.right-p.right<17 && Math.abs(t.left+t.width/2-c.left-c.width/2)<1 &&
                    a.right<t.left && t.right<p.left && !fc(200).textContent.includes('选择') && !fc(204).querySelector('.followPick:enabled') &&
                    fc(200).querySelector('.followActions').firstElementChild.classList.contains('followEdit');
            })()");
            await Script("window.firstStamp=fc(200).querySelector('.followTime').textContent");
            await Wait("elapsed clock ticks", "fc(200).querySelector('.followTime').textContent!==firstStamp");
            await ClickUI("[data-mid='200'] .followCover");
            await Wait("clicking cover selects and reveals check", @"fc(200).querySelector('.followPick').checked &&
                getComputedStyle(fc(200).querySelector('.followPick')).opacity==='1' && $('followBar').textContent.includes('已选 1')");
            WindowState=System.Windows.Forms.FormWindowState.Maximized;
            await Task.Delay(400);
            await Wait("maximized view remains four columns", @"getComputedStyle(document.querySelector('.followGrid')).gridTemplateColumns.split(' ').length===4 &&
                followFits() && fc(200).querySelector('.followPick').checked");
            await Snapshot("17-selected");
            WindowState=System.Windows.Forms.FormWindowState.Normal;
            await ClickUI("[data-mid='200'] .followCover");
            await Wait("second click unselects", "!fc(200).querySelector('.followPick').checked && !$('followBar').querySelector('.primary')");
            await Script("$('followSearch').value='540';$('followSearch').oninput()");
            await Wait("UID search includes the last page", "fc(540) && document.querySelectorAll('.followCard').length===1");
            await Script("$('followSearch').value='';$('followSearch').oninput()");
            await ClickUI("#followSettings");
            await Wait("recording defaults live inside the follow page", @"$('spaceHeading').innerText==='全局设置' && !$('followQuality') && !$('followFallback') &&
                $('followSegment').value==='600' && !$('followMissed') && !$('followHours') && $('followReminderPolicy').value==='daily' &&
                gradeOrder()==='10000,400,250,150,80' && followFits() && $('followPriority').querySelector('.gradeUp').disabled &&
                $('followPriority').lastChild.querySelector('.gradeDown').disabled");
            await Snapshot("17-global");
            await ChangePriority("250",".gradeUp");
            await ChangePriority("250",".gradeUp");
            await ChangePriority("10000","input");
            await Wait("grade order independent of toggle","gradeOrder()==='250,-10000,400,150,80' && $('followPriority').innerText.includes('首选')");
            var initialSize=Size;
            Size=MinimumSize;
            await Script("saveOption('theme','light');syncTheme()");
            await Wait("small global settings fit", "innerWidth<750 && followFits()");
            await Snapshot("17-global-small");
            Size=initialSize;
            await Script("saveOption('theme','dark');syncTheme()");
            await ChangePriority("250",".gradeDown");
            await Script(@"for(let i=0;i<4;i++)document.querySelector('#followPriority input:checked').click()");
            await Wait("rapid grade changes saved with explicit all-off warning", @"gradeOrder()==='-10000,-250,-400,-150,-80' &&
                document.querySelector('.followSaveState').textContent.includes('已自动保存') &&
                document.querySelector('.allOff').innerText.includes('所有画质已停用') && document.activeElement.getAttribute('role')==='switch'");
            await ClickUI("#spaceBack");
            await ClickUI("#followSettings");
            await Wait("rapid edits persisted together","gradeOrder()==='-10000,-250,-400,-150,-80'");
            await ClickUI("#followPriorityReset");
            await Wait("restore all grades","gradeOrder()==='10000,400,250,150,80' && document.querySelector('.followSaveState').innerText.includes('已自动保存')");
            await ChangeFollow("followReminderPolicy","never");
            await ClickUI("#spaceBack");
            await ClickUI("[data-mid='205'] .followMain");
            await Wait("never remind does not block booking", "fc(205).textContent.includes('取消预约') && !$('followReminder').open");
            await ClickUI("[data-mid='205'] .followMain");
            await Wait("return to book action", "fc(205).querySelector('.followMain').textContent==='预约'");
            await ClickUI("#followSettings");
            await Wait("saved reminder policy", "$('followReminderPolicy').value==='never'");
            await ChangeFollow("followReminderPolicy","daily");
            foreach (var grade in new[]{"400","250","150","80"}) await ChangePriority(grade,"input");
            await Wait("only original enabled","gradeOrder()==='10000,-400,-250,-150,-80'");
            await ChangeFollow("followSegment","300");
            await ClickUI("#followChoose");
            await Wait("native global folder saved","$('followChoose').title.endsWith('关注单独') && document.querySelector('.followSaveState').textContent.includes('已自动保存')");
            await ClickUI("#followResetFolder");
            await Wait("reset respects application folder", "$('followChoose').title.endsWith('关注默认') && document.querySelector('.followSaveState').textContent.includes('已自动保存')");
            await ClickUI("#spaceBack");
            await ClickUI("[data-mid='202'] .followMain");
            await Wait("disabled grades not used when no enabled grade matches", @"fj(202)?.phase==='failed' && !liveUI.state.running &&
                document.querySelector('.liveTask .liveStatus').textContent==='已跳过' &&
                fc(202).querySelector('.followBadge')?.textContent.includes('跳过')");
            await ClickUI("#followSettings");
            await Wait("priority reopens with switches intact","gradeOrder()==='10000,-400,-250,-150,-80'");
            foreach (var grade in new[]{"400","250","150"}) await ChangePriority(grade,"input");
            await ChangePriority("400",".gradeUp");
            await Wait("non-default global order","gradeOrder()==='400,10000,250,150,-80'");
            await Snapshot("17-priority");
            await ClickUI("#spaceBack");
            await ClickUI("[data-mid='200'] .followEdit");
            await Wait("creator settings are modal, with unchanged list and inherited defaults","$('followDialog')?.open && $('spaceHeading').innerText==='关注主播' && fc(200) && $('followDialog').offsetWidth<=552 && $('followSegment').value==='' && $('followQuality').value==='' && !$('followAlways').checked");
            await Script("$('followQuality').value='250';$('followSegment').value='60'");
            await ClickUI("#followChoose");
            await Wait("per creator folder drafted", "$('followChoose').title.endsWith('关注单独') && model.home.folder.endsWith('关注默认')");
            await Snapshot("17-personal");
            await ClickUI("#followSave");
            await Wait("return to creator card","fc(200) && !$('followDialog').open && document.activeElement===fc(200).querySelector('.followEdit')");
            await ClickUI("[data-mid='204'] .followPin");
            await Wait("local star pins only", "document.querySelector('.followCard').dataset.mid==='204' && !liveUI.state.running");
            await ClickUI("[data-mid='204'] .followMain");
            await Wait("booking succeeds before the reminder", "fc(204).querySelector('.followBadge')?.textContent==='已预约' && $('followReminder').open && $('followReminder').textContent.includes('一次性预约')");
            await Snapshot("17-reminder");
            await ClickUI("#followAcknowledge");
            await Wait("dismiss keeps booking", "!$('followReminder').open && fc(204).textContent.includes('取消预约')");
            await SetFollowAutomatic(203,true);
            await Wait("mid-show auto start uses enabled priority and global segment", @"fj(203)?.phase==='recording' && fj(203).quality.includes('首选不可用') &&
                fj(203).segment===300 && fc(203).textContent.includes('自动录制中')");
            await Script("note();$('spaceHeading').focus()");
            await Snapshot("17-follow");
            var big=Size;
            Size=MinimumSize;
            await Script("saveOption('theme','light');syncTheme()");
            await Wait("minimum light layout fits", "innerWidth<750 && followFits()");
            await Snapshot("17-small");
            Size=big;
            await Script("saveOption('theme','dark');syncTheme()");
            await SetFollowAutomatic(203,false);
            await Wait("uncheck leaves current recording running", "fj(203).phase==='recording' && fc(203).textContent.includes('录制中')");
            await ClickUI("[data-tab=online]");
            await Wait("live filter", "document.querySelectorAll('.followCard').length===4 && !fc(204)");
            await ClickUI("[data-mid='200'] .followPick");
            await ClickUI("#spaceManager");
            await Wait("manager visit with pending selection", "liveUI.active()");
            await ClickUI("#backHome");
            await Wait("manual selection survives a manager visit", "fc(200)?.querySelector('.followPick').checked && $('followBar').textContent.includes('已选 1')");
            await ClickUI("[data-mid='201'] .followPick");
            await Wait("multi selection count","$('followBar').textContent.includes('已选 2')");
            await ClickUI("#followBar .primary");
            await Wait("confirmation retains mixed settings without starting", @"$('followDialog').open && $('followRecord') && liveUI.state.running===1 &&
                document.querySelectorAll('.followPreview').length===2 && document.querySelector('.followPreview').textContent.includes('1 分钟') &&
                document.querySelector('.followPreview:last-child').textContent.includes('5 分钟')");
            await ClickUI("#followChoose");
            await Wait("temporary folder affects both previews", "[...document.querySelectorAll('.followPreview')].every(x=>x.textContent.includes('关注单独'))");
            await ClickUI("#followCancel");
            await Wait("cancel keeps selection", "!$('followDialog').open && $('followBar').textContent.includes('已选 2') && liveUI.state.running===1");
            await ClickUI("[data-mid='202'] .followPick");
            await ClickUI("#followBar .primary");
            await Wait("batch reopened with defaults", "$('followDialog').open && document.querySelectorAll('.followPreview').length===3 && !$('followSegment').value");
            await Script("$('followSegment').value='900';$('followSegment').dispatchEvent(new Event('change'))");
            await Wait("only segment overridden", "[...document.querySelectorAll('.followPreview')].every(x=>x.textContent.includes('15 分钟'))");
            await Snapshot("17-batch");
            File.WriteAllText(Path.Combine(Program.Profile,"follow-stage.txt"),"batch-none");
            await ClickUI("#followRecord");
            await Wait("all rejected leaves the dialog open with settings and reasons", @"space.visible && !$('followRecord').disabled &&
                $('followDialog').open && document.querySelector('#followControls .followSaveState.error')?.textContent.split('已下播').length===4 &&
                $('followSegment').value==='900' && liveUI.state.running===1 && !liveUI.active()");
            await Snapshot("17-batch-none");
            File.WriteAllText(Path.Combine(Program.Profile,"follow-stage.txt"),"batch-partial");
            await ClickUI("#followRecord");
            await Wait("confirmed starts jump to recording manager with only accepted tasks", @"liveUI.active() && !space.visible && liveUI.state.running===3 &&
                fj(200)?.phase==='recording' && fj(200).folder.includes('关注单独') && fj(200).segment===900 && fj(201)?.phase==='recording' &&
                fj(201).segment===900 && fj(201).folder.includes('关注默认') && !liveUI.state.selected.size &&
                !$('liveBatchNotice').hidden && $('liveBatchNotice').textContent.includes('已下播') && $('liveBatchNotice').textContent.includes('2 场')");
            await Wait("recording and failed tasks include covers, creator and title", @"fj(200).elapsed>=2 && fj(201).elapsed>=2 &&
                [...document.querySelectorAll('.liveTask')].every(x=>x.querySelector('.livePoster img.loaded') && x.querySelector('.liveAvatar img.loaded') &&
                x.querySelector('.liveAuthor').textContent && x.querySelector('h3').textContent && x.scrollWidth<=x.clientWidth+1)");
            await Wait("scroll to newly submitted recordings on arrival", @"(()=>{
                const list=$('liveJobs').getBoundingClientRect(), task=[...$('liveJobs').children].find(x=>x.dataset.job===fj(200).id).getBoundingClientRect();
                return task.top>=list.top-1 && task.bottom<=list.bottom+1 &&
                    (Math.abs(task.top-list.top)<=6 || $('liveJobs').scrollHeight-$('liveJobs').scrollTop<=$('liveJobs').clientHeight+1);
            })()");
            await Snapshot("17-manager");
            Size=MinimumSize;
            await Wait("narrow manager keeps artwork and controls inside list", @"innerWidth<750 && $('liveJobs').scrollWidth<=$('liveJobs').clientWidth+1 &&
                [...document.querySelectorAll('.liveTask')].every(row=>row.querySelector('.livePoster').offsetWidth>0 &&
                    row.querySelector('.liveTime').getBoundingClientRect().right<=row.getBoundingClientRect().right+1 &&
                    row.querySelector('.liveTaskActions').scrollWidth<=row.querySelector('.liveTaskActions').clientWidth+1)");
            await Script("[...$('liveJobs').children].find(row=>row.dataset.job===fj(200).id).scrollIntoView({block:'start'})");
            await Wait("narrow list can show full task with partial warning", @"(()=>{
                const list=$('liveJobs').getBoundingClientRect(), task=[...$('liveJobs').children].find(row=>row.dataset.job===fj(200).id).getBoundingClientRect();
                return task.top>=list.top-1 && task.bottom<=list.bottom+1 && !$('liveBatchNotice').hidden;
            })()");
            await Snapshot("17-manager-small");
            Size=big;
            await ClickUI(".liveTask[data-phase=recording] .liveStop");
            await Wait("stop in manager", "liveUI.state.running===2 && fj(203).phase==='done'");
            await ClickUI("#backHome");
            await Wait("return restores live filter", "space.visible && fc(200) && document.querySelector('[data-tab=online]').getAttribute('aria-pressed')==='true'");
            await ClickUI("[data-mid='200'] .followMain");
            await ClickUI("[data-mid='201'] .followMain");
            await Wait("manual stop saves both", "liveUI.state.running===0 && fj(200).completed===1 && fj(201).completed===1 && fj(203).completed===1");
            await ClickUI("[data-tab=plans]");
            await Wait("no persistent plan from manual recordings", "document.querySelectorAll('.followCard').length===1 && fc(204)");
            await ClickUI("#spaceBack");
            await ClickUI("#spaceBack");
            await Wait("original result preserved", "model.view==='results' && model.catalog.id===originalCatalog && model.catalog.selected.size===1 && !space.visible");
            string marker=Path.Combine(Program.Profile,"follow-stage.txt");
            File.WriteAllText(marker,"open");
            HideInTray();
            await Wait("scheduled show begins in tray", "fj(204)?.phase==='recording' && liveUI.state.running===1",35);
            Restore();
            File.WriteAllText(marker,"ended");
            await Wait("natural end saves one show", @"fj(204).phase==='done' && fj(204).completed===1 && fj(204).message.includes('下播') &&
                model.catalog.id===originalCatalog && model.catalog.selected.size===1",22);
            await OpenFollowLive();
            await ClickUI("#spaceRefresh");
            await Wait("booking cleared on confirmed end and star stays", "fc(204).dataset.state==='offline' && fc(204).querySelector('.followMain').textContent==='预约' && !fc(204).querySelector('.followBadge')");
            await ClickUI("[data-mid='205'] .followMain");
            await Wait("second booking within 24h is quiet","fc(205).textContent.includes('取消预约') && !$('followReminder').open");
            await ClickUI("[data-mid='207'] .followMain");
            await Wait("additional booking stays quiet","fc(207).textContent.includes('取消预约') && !$('followReminder').open");
            await SetFollowAutomatic(206,true);
            await Wait("offline creator enrolled without immediate job", @"fc(206).textContent.includes('每场自动录制') && liveUI.state.running===0");
            string persisted=File.ReadAllText(Path.Combine(Program.Profile,"DSH-Go","VideoBatchDesktop","follow-live.json"));
            if (persisted.Contains("test-private") || persisted.Contains("fixture-secret") || persisted.Contains("http") || persisted.Contains("山海放映室"))
                throw new Exception("Private data in recording choices");
            Log("OK  local plans persist only creator IDs, options and session markers");
        }
    }
}
