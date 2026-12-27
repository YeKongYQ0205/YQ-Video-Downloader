using System;
using System.Collections.Generic;
using System.IO;
using System.Threading;
using System.Threading.Tasks;
using System.Windows.Forms;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private sealed class PendingCheck
        {
            internal int ticket;
            internal string key;
            internal CancellationTokenSource stop = new CancellationTokenSource();
        }
        private readonly Dictionary<string,PendingCheck> checks = new Dictionary<string,PendingCheck>();
        private readonly Dictionary<string,CheckResult> observations = new Dictionary<string,CheckResult>();
        private readonly Dictionary<string,string> previousCodes = new Dictionary<string,string>();
        private readonly SemaphoreSlim toolChecks = new SemaphoreSlim(2,2);
        private int checkSerial, previewSerial;
        private string previewReport;
        private string checkedBatch = "";
        private int checkedLink;

#if UITEST
        private string TestReportSave(string report)
        {
            string outcome=Environment.GetEnvironmentVariable("YQ_REPORT_TEST");
            if (outcome=="cancel") return "save-cancelled";
            if (outcome=="error") return "write-failed";
            DiagnosticBook.Write(Path.Combine(Program.Profile,"diagnostic-preview.txt"),report);
            return "saved";
        }
#endif
        private static string PlayerStatus()
        {
            var local=LocalPlayer.Load(Program.Profile);
            if (local!=null) return local.Available() ? "player-ok" : "player-missing";
            return LocalPlayer.HasAssociation(".mp4") && LocalPlayer.HasAssociation(".mp3") ? "player-default" : "player-unassociated";
        }

        private void CancelCheck(PendingCheck check, bool notify)
        {
            checks.Remove(check.key);
            check.stop.Cancel();
            if (engine!=null && IsEngineCheck(check.key))
                engine.Send(json.Serialize(new {action="diagnosticCancel",ticket=check.ticket}));
            if (notify) Result(check.key, "cancelled");
            check.stop.Dispose();
        }
        private void CancelChecks(bool notify)
        {
            foreach (var check in new List<PendingCheck>(checks.Values)) CancelCheck(check,notify);
        }
        private static bool IsEngineCheck(string key)
        {
            return key=="engine" || key=="storage" || key=="network" || key=="queue" || key=="media" || key=="progress";
        }
        private void Result(string key,string code)
        {
            var result=DiagnosticBook.Result(key,code);
            observations[key]=result;
            Send(new {status="diagnostic",phase="result",result,pending=checks.Count});
        }
        private void CompleteCheck(PendingCheck check,string code)
        {
            PendingCheck current;
            if (closing || !checks.TryGetValue(check.key,out current) || current!=check) return;
            checks.Remove(check.key);
            check.stop.Cancel();
            check.stop.Dispose();
            Result(check.key,code);
        }
        private async void CheckDeadline(PendingCheck check,CancellationToken token)
        {
            try { await Task.Delay(check.key=="engine"?4500:14000,token); }
            catch (OperationCanceledException) { return; }
            if (token.IsCancellationRequested || closing) return;
            if (engine!=null && IsEngineCheck(check.key))
                engine.Send(json.Serialize(new {action="diagnosticCancel",ticket=check.ticket}));
            CompleteCheck(check,"check-timeout");
        }
        private void ReceiveDiagnostic(Dictionary<string,object> data)
        {
            string key=BiliSpace.Field(data,"phase");
            object ticket;
            PendingCheck check;
            if (String.IsNullOrEmpty(key) || !IsEngineCheck(key) || !checks.TryGetValue(key,out check) ||
                !data.TryGetValue("ticket",out ticket) || !object.Equals(ticket,check.ticket)) return;
            string code=BiliSpace.Field(data,"issue");
            if (key=="engine" && code=="engine-ok" && BiliSpace.Field(data,"reply")!=BuildInfo.Version) code="engine-mismatch";
            CompleteCheck(check,code);
        }
        private async void LocalCheck(PendingCheck check,bool rendererReady,CancellationToken token)
        {
            string key=check.key;
            string code="check-failed";
            try
            {
                code=await Task.Run(async delegate {
                    if (key=="system") return HostChecks.SystemCheck(rendererReady);
                    if (key=="profile") return HostChecks.Profile(Program.Profile);
                    if (key=="player") return PlayerStatus();
                    await toolChecks.WaitAsync(token).ConfigureAwait(false);
                    try
                    {
#if UITEST
                        string bin=Environment.GetEnvironmentVariable("VB_BIN");
#else
                        string bin=Program.Bin;
#endif
                        return HostChecks.Tool(key,bin,token);
                    }
                    finally { toolChecks.Release(); }
                },token);
            }
            catch (OperationCanceledException) { return; }
            catch (Exception) { }
            CompleteCheck(check,code);
        }
        private void StartChecks(Dictionary<string,object> data)
        {
            string scope=BiliSpace.Field(data,"mode");
            if (scope!="all" && Array.IndexOf(DiagnosticBook.Keys,scope)<0) return;
            string id=BiliSpace.Field(data,"id") ?? "";
            object value;
            int link=data.TryGetValue("link",out value) && value is int ? (int)value : 0;
            if (id.Length>128 || link<0 || link>1000) return;
            if (checkedBatch!=id || checkedLink!=link)
            {
                CancelChecks(false);
                observations.Clear();
                previousCodes.Clear();
                checkedBatch=id;
                checkedLink=link;
                Send(new {status="diagnostic",phase="reset"});
            }
            var fresh=new List<PendingCheck>();
            foreach (string key in DiagnosticBook.Keys)
            {
                if (scope!="all" && key!=scope) continue;
                PendingCheck old;
                if (checks.TryGetValue(key,out old)) CancelCheck(old,false);
                CheckResult before;
                if (observations.TryGetValue(key, out before))
                {
                    if (before.state=="error" || before.state=="warn") previousCodes[key]=before.code;
                    else previousCodes.Remove(key);
                }
                observations.Remove(key);
                var check=new PendingCheck {ticket=++checkSerial,key=key};
                checks[key]=check;
                fresh.Add(check);
            }
            foreach (var check in fresh)
            {
                string key=check.key;
                Send(new {status="diagnostic",phase="checking",key,pending=checks.Count});
                CancellationToken token=check.stop.Token;
                CheckDeadline(check,token);
                if (!IsEngineCheck(key))
                    LocalCheck(check,ready && web.CoreWebView2!=null,token);
                else if (engine==null || blocked || retiring)
                    CompleteCheck(check,key!="engine" ? "engine-offline" : retiring ? "engine-busy" :
                        File.Exists(Path.Combine(Program.Bin,"YQEngine.exe")) ? "engine-failed" : "engine-missing");
                else if (!engine.Send(json.Serialize(new {action="diagnose",mode=key,id=key=="engine" || key=="queue" ? "" : id,link,ticket=check.ticket})))
                    CompleteCheck(check,"check-busy");
            }
        }
        private bool HandleDiagnostic(string action,Dictionary<string,object> data)
        {
            switch (action)
            {
                case "diagnose":
                    StartChecks(data);
                    return true;
                case "diagnosticCancel":
                    CancelChecks(true);
                    return true;
                case "diagnosticReset":
                    CancelChecks(false);
                    observations.Clear();
                    previousCodes.Clear();
                    checkedBatch="";
                    checkedLink=0;
                    previewReport=null;
                    Send(new {status="diagnostic",phase="reset"});
                    return true;
                case "diagnosticPreview":
                    var rows=new List<CheckResult>();
                    foreach (string key in DiagnosticBook.Keys)
                    {
                        CheckResult result;
                        rows.Add(observations.TryGetValue(key,out result) ? result : DiagnosticBook.Result(key,"not-checked"));
                    }
                    previewReport=DiagnosticBook.Report(rows,previousCodes);
                    Send(new {status="diagnostic",phase="preview",ticket=++previewSerial,text=previewReport});
                    return true;
                case "diagnosticSave":
                    object ticket;
                    if (previewReport==null || picking || !data.TryGetValue("ticket",out ticket) || !object.Equals(ticket,previewSerial)) return true;
                    picking=true;
                    string phase;
                    try
                    {
#if UITEST
                        phase=TestReportSave(previewReport);
#else
                        phase=StartupDiagnostic.Save(this,previewReport);
#endif
                    }
                    catch (Exception) { phase="write-failed"; }
                    finally { picking=false; }
                    Send(new {status="diagnostic",phase,ticket=previewSerial});
                    return true;
            }
            return false;
        }

        // WM_POWERBROADCAST / PBT_APMRESUMEAUTOMATIC and WM_DEVICECHANGE /
        // DBT_DEVICEARRIVAL. Wake the scheduler; never start a paused job.
        protected override void WndProc(ref Message message)
        {
            base.WndProc(ref message);
            if (closing || engine==null || blocked || retiring) return;
            if ((message.Msg==0x218 && message.WParam.ToInt64()==0x12) ||
                (message.Msg==0x219 && message.WParam.ToInt64()==0x8000))
                engine.Send("{\"action\":\"environmentChanged\"}");
        }
    }
}
