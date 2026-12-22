using System;
using System.Collections;
using System.Collections.Generic;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.Web.WebView2.Core;

namespace YQDesktop
{
    internal sealed partial class DouyinSession
    {
        private static readonly string LibraryReader="(()=>{\n"+ScriptSource("douyin-library.js")+"\nreturn readDouyinLibrary(";
        private CancellationTokenSource libraryRead;
        private int librarySerial,libraryScope;
        private string libraryIdentity;

        private static string Limited(Dictionary<string,object> result,string field,int length)
        {
            string value=BiliSpace.Field(result,field)??"";
            return value.Length<=length?value:value.Substring(0,length);
        }

        private static bool LibraryFlag(Dictionary<string,object> data,string field)
        {
            object value;
            return data.TryGetValue(field,out value) && object.Equals(value,true);
        }

        // The page can replace a virtual grid on every scroll. Keep membership
        // and completion evidence in the host, never in the remote document.
        private sealed class LibraryGroup
        {
            internal readonly string Type,Name,Key,Folder;
            private readonly HashSet<string> seen=new HashSet<string>();
            private readonly HashSet<int> positions=new HashSet<int>();
            private int expected,highest;
            private bool ended;

            internal LibraryGroup(Dictionary<string,object> data,int knownTotal)
            {
                expected=knownTotal;
                Type=BiliSpace.Field(data,"type");
                if (Type!="author" && Type!="mix" && Type!="favorite" && Type!="like")
                    throw new InvalidOperationException();
                Name=Limited(data,"name",120);
                Key=Limited(data,"key",120);
                Folder=Limited(data,"folder",120);
            }
            internal bool Matches(Dictionary<string,object> data)
            {
                return Type==BiliSpace.Field(data,"type") && Name==Limited(data,"name",120) && Key==Limited(data,"key",120);
            }
            internal string Identity { get { return Type+":"+Key.Length+":"+Key+Name; } }
            internal int Total { get {return expected;} }
            internal bool LimitedAccess { get; private set; }
            internal bool Complete
            {
                get
                {
                    if (highest>0 && (highest!=positions.Count || highest>seen.Count)) return false;
                    return expected>0 ? seen.Count==expected : ended;
                }
            }
            internal List<object> Append(Dictionary<string,object> data,int offset)
            {
                int n=Number(data,"total");
                if (n>0 && n<=1000000) expected=n;
                ended=LibraryFlag(data,"end");
                LimitedAccess=LibraryFlag(data,"limited");
                object rows;
                if (!data.TryGetValue("rows",out rows) || !(rows is IList)) throw new InvalidOperationException();
                var added=new List<object>();
                int index=offset;
                foreach (object item in (IList)rows)
                {
                    index++;
                    var row=item as Dictionary<string,object>;
                    if (row==null) continue;
                    bool disabled=LibraryFlag(row,"disabled");
                    string id=BiliSpace.Field(row,"id");
                    if (id==null || !WorkId.IsMatch(id) && !(disabled && id=="" && Type=="mix")) continue;
                    int position=Number(row,"position");
                    if (position<0 || position>1000000) position=0;
                    string key=id!="" ? id : position>0 ? "p"+position : "i"+index;
                    if (!seen.Add(key)) continue;
                    if (position>0) {positions.Add(position);highest=Math.Max(highest,position);}
                    added.Add(new {id,kind=BiliSpace.Field(row,"kind")=="note"?"note":"video",
                        title=Limited(row,"title",120),position,disabled});
                }
                return added;
            }
        }

        private sealed class LibraryScan
        {
            internal readonly List<LibraryGroup> Groups=new List<LibraryGroup>();
            internal int Count;
            internal bool Complete {get {return Groups.Count>0 && Groups.TrueForAll(g=>g.Complete);}}

            internal bool Matches(IList entries)
            {
                if (entries.Count!=Groups.Count) return false;
                for (int i=0;i<entries.Count;i++)
                    if (!Groups[i].Matches((Dictionary<string,object>)entries[i])) return false;
                return true;
            }

            internal List<object> Append(IList entries,int offset,LibraryScan original=null)
            {
                if (Groups.Count==0)
                {
                    // The detached page may not show the same count badge.
                    for (int i=0;i<entries.Count;i++)
                        Groups.Add(new LibraryGroup((Dictionary<string,object>)entries[i],original==null?0:original.Groups[i].Total));
                }
                int before=Count;
                var chunks=new List<object>();
                for (int i=0;i<entries.Count;i++)
                {
                    var group=Groups[i];
                    var rows=group.Append((Dictionary<string,object>)entries[i],offset);
                    Count+=rows.Count;
                    chunks.Add(new {type=group.Type,name=group.Name,total=group.Total,rows});
                }
                if (Count-before>240) throw new InvalidOperationException();
                return chunks;
            }
        }

        private async Task<Dictionary<string,object>> LibraryPass(CoreWebView2 core,object options,CancellationToken token)
        {
            string script=LibraryReader+json.Serialize(options)+");})()";
            string raw=await Within(core.ExecuteScriptAsync(script),token);
            if (raw==null || raw=="null") return null;
            if (Encoding.UTF8.GetByteCount(raw)>Engine.MaxRequest) throw new InvalidOperationException();
            return json.Deserialize<Dictionary<string,object>>(raw);
        }

        private static IList LibraryEntries(Dictionary<string,object> result)
        {
            object data;
            if (!result.TryGetValue("groups",out data) || !(data is IList)) throw new InvalidOperationException();
            var entries=(IList)data;
            if (entries.Count<1 || entries.Count>24) throw new InvalidOperationException();
            return entries;
        }

        private async Task<string> ScanLibrary(string source,LibraryScan seed,LibraryScan scan,int serial,CancellationToken token)
        {
            await slots.WaitAsync(token);
            try
            {
                token.ThrowIfCancellationRequested();
                using (var view=NewReader())
                {
                    view.CreateControl();
                    var core=await Within(Prepare(view,false),token);
                    if (core==null) return "error";
                    bool failed=false,navigating=true;
                    core.NavigationStarting+=(s,args)=>{if (!args.Cancel) navigating=true;};
                    core.NavigationCompleted+=(s,args)=>{
                        if (args.WebErrorStatus==CoreWebView2WebErrorStatus.OperationCanceled) return;
                        navigating=false;
                        failed=!args.IsSuccess;
                    };
                    // A list can share a page with an autoplaying video.
                    // Keep this worker silent and leave the real player alone.
                    await Within(core.AddScriptToExecuteOnDocumentCreatedAsync(
                        "document.addEventListener('play',e=>{if(e.target instanceof HTMLMediaElement)e.target.pause()},true)"),token);
                    core.Navigate(source);
                    string path=new Uri(source).AbsolutePath.TrimEnd('/');
                    string bound=null;
                    var target=seed.Groups[0];
                    int offset=0,idle=0,emptyPasses=0,passStart=0,attempts=0,settled=0,verify=0;
                    bool tabTried=false,folderTried=false;
                    while (true)
                    {
                        await Task.Delay(offset!=0?35:350,token);
                        if (failed) return "error";
                        // A slow first navigation should not consume the time
                        // allowed for the site to mount the selected list.
                        if (bound==null && (++attempts>360 || !navigating && ++settled>80)) return "unmatched";
                        string address=core.Source;
                        if (bound!=null && bound!=address) return "changed";
                        if (!Allowed(address) || new Uri(address).AbsolutePath.TrimEnd('/')!=path)
                            continue;

                        // An SPA can omit the selected tab/folder from its URL.
                        // Restore navigation once, only in this detached view.
                        var restore=bound!=null?null:new {type=target.Type,key=target.Key,folder=target.Folder,hasRows=seed.Count>0,tabTried,folderTried};
                        var result=await LibraryPass(core,new {start=bound==null,advance=true,offset,restore},token);
                        string state=result==null?"":BiliSpace.Field(result,"state");
                        if (state=="tab") tabTried=true;
                        if (state=="folder") folderTried=true;
                        if (address!=core.Source)
                        {
                            if (bound!=null) return "changed";
                            continue;
                        }
                        if (state=="verify")
                        {
                            if (bound!=null || ++verify>=4) return "verify";
                            continue;
                        }
                        verify=0;
                        if (state=="private") return "private";
                        if (state=="ambiguous") return "unmatched";
                        if (state!="ok")
                        {
                            if (bound==null) continue;
                            return "changed";
                        }
                        var entries=LibraryEntries(result);
                        if (!seed.Matches(entries))
                        {
                            if (bound==null) continue;
                            return "changed";
                        }
                        bound=address;
                        int before=scan.Count;
                        var chunks=scan.Append(entries,offset,seed);
                        int next=Number(result,"next");
                        if (next!=0 && (next<=offset || next-offset>240)) throw new InvalidOperationException();
                        if (scan.Count!=before)
                            emit(new {status="douyinLibraryPage",serial,scope=libraryScope,groups=chunks,count=scan.Count},false);
                        if (next==0)
                        {
                            if (scan.Complete) return "";
                            bool moved=LibraryFlag(result,"moved");
                            if (!moved && scan.Groups.Exists(g=>g.LimitedAccess)) return "limited";
                            // A single pass can span many chunks on long pages.
                            bool grew=scan.Count>passStart;
                            passStart=scan.Count;
                            idle=grew || moved ? 0 : idle+1;
                            emptyPasses=grew?0:emptyPasses+1;
                            if (idle>=(scan.Count==0?56:22) || emptyPasses>=80) return "stalled";
                        }
                        offset=next;
                    }
                }
            }
            finally {slots.Release();}
        }

        private async Task ReadLibrary(DouyinPage current)
        {
            var core=current.View.CoreWebView2;
            string source=core.Source;
            if (!Allowed(source)) return;
            var cancel=libraryRead=new CancellationTokenSource();
            int serial=++librarySerial;
            string reason="",type="";
            var seed=new LibraryScan();
            var scan=new LibraryScan();
            List<object> fallback=null;
            emit(new {status="douyinLibraryStart",serial},false);
            try
            {
                // The only call into the user's view is a bounded snapshot.
                // Do not seek, scroll, switch tabs, or track further navigation.
                // Stop can arrive while WebView2 is returning the visible rows.
                // Give that one read a short grace period. Closing the page or
                // revoking access drops it immediately, and no scan may start.
                Dictionary<string,object> result;
                using (var snapshot=new CancellationTokenSource())
                using (cancel.Token.Register(()=>{
                    if (libraryRead==cancel) snapshot.CancelAfter(750);
                    else snapshot.Cancel();
                }))
                    result=await LibraryPass(core,new {advance=false},snapshot.Token);
                if (libraryRead!=cancel || disposed || window!=current) return;
                if (core.Source!=source || current.Loading) {reason="changed";return;}
                if (result==null) {reason="error";return;}
                string state=BiliSpace.Field(result,"state");
                if (state!="ok") {type=BiliSpace.Field(result,"type");reason=state;return;}
                fallback=seed.Append(LibraryEntries(result),0);
                type=seed.Groups[0].Type;
                string identity=json.Serialize(new {source,lists=seed.Groups.ConvertAll(g=>g.Identity)});
                if (identity!=libraryIdentity) {libraryIdentity=identity;libraryScope=serial;}
                cancel.Token.ThrowIfCancellationRequested();
                // A visible end marker may belong to only the last virtual
                // window. Only an exact, fully mounted total can skip a scan.
                if (Number(result,"next")==0 && seed.Complete && seed.Groups.TrueForAll(g=>g.Total>0)) return;
                reason=await ScanLibrary(source,seed,scan,serial,cancel.Token);
            }
            catch (OperationCanceledException) {reason="stopped";}
            catch (Exception) {reason="error";}
            finally
            {
                bool currentRun=libraryRead==cancel;
                if (currentRun) libraryRead=null;
                cancel.Dispose();
                if (currentRun && !disposed && window==current)
                {
                    // Never prepend a foreground slice to a scan that starts at
                    // row one. Retain the original slice if opening failed.
                    if (scan.Count==0 && fallback!=null && reason!="private")
                    {
                        scan=seed;
                        emit(new {status="douyinLibraryPage",serial,scope=libraryScope,groups=fallback,count=seed.Count},false);
                    }
                    emit(new {status="douyinLibrary",serial,reason,type,
                        complete=scan.Groups.ConvertAll(g=>g.Complete && (scan!=seed || reason==""))},false);
                }
            }
        }
    }
}
