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
        private int librarySerial,libraryScope,libraryGroupOffset;
        private string librarySource;
        private readonly Dictionary<int,string> libraryBatches=new Dictionary<int,string>();
        private bool libraryMoreGroups;
        private LibraryScan librarySnapshot;

        private void ClearLibrarySource()
        {
            librarySource=null;
            librarySnapshot=null;
            libraryBatches.Clear();
            libraryGroupOffset=0;
            libraryMoreGroups=false;
        }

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
            internal readonly string Type,Name,Key,Folder,Owner;
            private readonly HashSet<string> seen=new HashSet<string>();
            private readonly Dictionary<int,string> positions=new Dictionary<int,string>();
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
                Owner=Limited(data,"owner",120);
            }
            internal bool Matches(Dictionary<string,object> data)
            {
                return Type==BiliSpace.Field(data,"type") && Name==Limited(data,"name",120) && Key==Limited(data,"key",120);
            }
            internal string Identity { get { return Type+":"+Key.Length+":"+Key+Name; } }
            internal bool NeedsWitness { get { return Type!="mix" && Owner==""; } }
            internal bool Includes(LibraryGroup snapshot)
            {
                return !NeedsWitness || seen.Count==0 || snapshot.seen.Count>0 && snapshot.seen.IsSubsetOf(seen);
            }
            internal bool Overlaps(LibraryGroup prior)
            {
                return !NeedsWitness || seen.Overlaps(prior.seen);
            }
            // A relative profile URL can silently change accounts. Without a
            // visible owner, successive windows must share actual work IDs.
            internal bool Continues(Dictionary<string,object> data,bool requireOverlap)
            {
                if (!NeedsWitness || seen.Count==0) return true;
                bool any=false,overlap=false;
                foreach (Dictionary<string,object> row in (IList)data["rows"])
                {
                    string id=BiliSpace.Field(row,"id"),prior;
                    if (String.IsNullOrEmpty(id) || !WorkId.IsMatch(id)) continue;
                    if (positions.TryGetValue(Number(row,"position"),out prior) && prior!=id) return false;
                    any=true;
                    if (seen.Contains(id)) overlap=true;
                }
                return !requireOverlap || !any || overlap;
            }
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
                    if (position>0) {positions[position]=key;highest=Math.Max(highest,position);}
                    added.Add(new {id,kind=BiliSpace.Field(row,"kind")=="note"?"note":"video",
                        title=Limited(row,"title",120),position,disabled});
                }
                return added;
            }
        }

        private sealed class LibraryScan
        {
            internal readonly List<LibraryGroup> Groups=new List<LibraryGroup>();
            internal readonly List<object> Unconfirmed=new List<object>();
            internal int Count;
            internal bool MoreChunks;
            internal bool Complete {get {return !MoreChunks && Groups.Count>0 && Groups.TrueForAll(g=>g.Complete);}}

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

        private async Task<string> ScanLibrary(string source,LibraryScan seed,LibraryScan scan,int serial,int groupOffset,bool relative,CancellationToken token)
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
                    bool witness=relative && seed.Groups.Exists(g=>g.NeedsWitness);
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
                        var result=await LibraryPass(core,new {start=bound==null,advance=true,offset,groupOffset,restore},token);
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
                        for (int i=0;i<entries.Count;i++)
                        {
                            var entry=(Dictionary<string,object>)entries[i];
                            if (relative && seed.Groups[i].Owner!=Limited(entry,"owner",120)) return "account";
                            if (witness && (!seed.Groups[i].Continues(entry,false) ||
                                bound!=null && !scan.Groups[i].Continues(entry,true))) return "account";
                        }
                        bound=address;
                        int before=scan.Count;
                        int next=Number(result,"next");
                        int overlap=witness?8:0;
                        if (next!=0 && (next<=offset+overlap || next-offset>240)) throw new InvalidOperationException();
                        scan.MoreChunks=true;
                        var chunks=scan.Append(entries,offset,seed);
                        scan.MoreChunks=next!=0;
                        if (scan.Count!=before)
                        {
                            // The foreground may have been scrolled well past
                            // row one. Keep early chunks private until the
                            // reader has located the foreground work IDs.
                            bool confirmed=true;
                            if (witness)
                                for (int i=0;i<entries.Count;i++)
                                    if (!scan.Groups[i].Includes(seed.Groups[i])) confirmed=false;
                            var frame=new {status="douyinLibraryPage",serial,scope=libraryScope,groups=chunks,count=scan.Count};
                            if (!confirmed) scan.Unconfirmed.Add(frame);
                            else
                            {
                                foreach (var earlier in scan.Unconfirmed) emit(earlier,false);
                                scan.Unconfirmed.Clear();
                                emit(frame,false);
                            }
                        }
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
                        offset=next==0?0:next-overlap;
                    }
                }
            }
            finally {slots.Release();}
        }

        private void BindLibrary(string source,int groupOffset,LibraryScan seed,int serial,bool relative)
        {
            // Batch navigation retains the scope, but never reuse a former
            // group's selections when its source or visible owner changed.
            string identity=json.Serialize(seed.Groups.ConvertAll(g=>new {g.Identity,g.Owner}));
            string prior;
            bool changed=source!=librarySource || libraryBatches.TryGetValue(groupOffset,out prior) && prior!=identity;
            if (!changed && relative && librarySnapshot!=null)
            {
                if (groupOffset!=libraryGroupOffset)
                    changed=seed.Groups[0].Owner!=librarySnapshot.Groups[0].Owner || seed.Groups.Exists(g=>g.NeedsWitness);
                else
                    for (int i=0;i<seed.Groups.Count;i++)
                        if (!seed.Groups[i].Overlaps(librarySnapshot.Groups[i])) changed=true;
            }
            if (changed) {libraryBatches.Clear();libraryScope=serial;}
            libraryBatches[groupOffset]=identity;
            librarySnapshot=relative?seed:null;
            librarySource=source;
            libraryGroupOffset=groupOffset;
        }

        private async Task ReadLibrary(DouyinPage current,string command)
        {
            var core=current.View.CoreWebView2;
            string source=core.Source;
            if (!Allowed(source)) return;
            int groupOffset=0;
            if (command=="libraryNext" || command=="libraryPrev")
            {
                if (source!=librarySource || (command=="libraryNext"?!libraryMoreGroups:libraryGroupOffset==0))
                {
                    current.Status("网页已变化，请重新读取当前页。");
                    return;
                }
                groupOffset=libraryGroupOffset+(command=="libraryNext"?24:-24);
            }
            else if (command=="libraryRetry" && source==librarySource) groupOffset=libraryGroupOffset;
            string path=new Uri(source).AbsolutePath.TrimEnd('/');
            bool relative=path=="/user/self" || path.StartsWith("/favorite",StringComparison.Ordinal) ||
                path=="/collect" || path.StartsWith("/collect/",StringComparison.Ordinal);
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
                    result=await LibraryPass(core,new {advance=false,groupOffset},snapshot.Token);
                if (libraryRead!=cancel || disposed || window!=current) return;
                if (core.Source!=source || current.Loading) {reason="changed";return;}
                if (result==null) {reason="error";return;}
                string state=BiliSpace.Field(result,"state");
                if (state!="ok") {type=BiliSpace.Field(result,"type");reason=state;return;}
                fallback=seed.Append(LibraryEntries(result),0);
                type=seed.Groups[0].Type;
                BindLibrary(source,groupOffset,seed,serial,relative);
                libraryMoreGroups=LibraryFlag(result,"moreGroups");
                cancel.Token.ThrowIfCancellationRequested();
                // A visible end marker may belong to only the last virtual
                // window. Only an exact, fully mounted total can skip a scan.
                if (Number(result,"next")==0 && seed.Complete && seed.Groups.TrueForAll(g=>g.Total>0)) return;
                reason=await ScanLibrary(source,seed,scan,serial,groupOffset,relative,cancel.Token);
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
                    if (scan.Unconfirmed.Count>0) reason="account";
                    if (reason=="account")
                    {
                        ClearLibrarySource();
                        fallback=null;
                        scan=new LibraryScan();
                    }
                    // Never prepend a foreground slice to a scan that starts at
                    // row one. Retain the original slice if opening failed.
                    if (scan.Count==0 && fallback!=null && reason!="private")
                    {
                        scan=seed;
                        emit(new {status="douyinLibraryPage",serial,scope=libraryScope,groups=fallback,count=seed.Count},false);
                    }
                    emit(new {status="douyinLibrary",serial,reason,type,groupOffset,
                        moreGroups=fallback!=null && libraryMoreGroups,
                        complete=scan.Groups.ConvertAll(g=>!scan.MoreChunks && g.Complete && (scan!=seed || reason==""))},false);
                }
            }
        }
    }
}
