using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Text;
using System.Threading;
using System.Threading.Tasks;

namespace YQDesktop
{
    internal sealed partial class DouyinSession
    {
        private static readonly string LiveReader=ScriptSource("douyin-live.js");

        private static string ScriptSource(string name)
        {
            using (var input=new StreamReader(Assembly.GetExecutingAssembly().GetManifestResourceStream("host."+name)))
                return input.ReadToEnd();
        }

        private static int Number(Dictionary<string,object> data,string key)
        {
            object value;
            return data!=null && data.TryGetValue(key,out value) && value is int ? (int)value : 0;
        }

        internal static bool SameRoom(string source,string id)
        {
            if (!Allowed(source) || id==null || !WorkId.IsMatch(id)) return false;
            var u=new Uri(source);
            foreach (string field in u.Query.TrimStart('?').Split('&'))
                if (Uri.UnescapeDataString(field.Split('=')[0])=="modal_id") return false;
            string path=u.AbsolutePath;
            if (path.EndsWith("/",StringComparison.Ordinal)) path=path.Substring(0,path.Length-1);
            return u.Host=="live.douyin.com" ? path=="/"+id :
                 path=="/live/"+id || path=="/follow/live/"+id || path=="/root/live/"+id || path=="/share/live/"+id;
        }

        // This optional shortcut imports the page identity. Once the main
        // window has it, the browser can close or navigate independently.
        private async Task ReadLive(DouyinPage current)
        {
            try
            {
                var core=current.View.CoreWebView2;
                string url=core.Source;
                if (!Allowed(url)) return;
                string raw=await Within(core.ExecuteScriptAsync("(()=>{\n"+LiveReader+"\nreturn queryDouyinLive();})()"),
                    CancellationToken.None);
                if (disposed || !current.Active || current!=window || current.IsDisposed) return;
                if (raw==null || Encoding.UTF8.GetByteCount(raw)>1024) throw new InvalidOperationException();
                var info=json.Deserialize<Dictionary<string,object>>(raw);
                string id=BiliSpace.Field(info,"id"), state=BiliSpace.Field(info,"state");
                if (core.Source!=url || state=="changed" && SameRoom(url,id))
                {
                    current.Status("直播间已切换，请重新检索。");
                    return;
                }
                if (!SameRoom(url,id))
                {
                    current.Status("请先打开抖音直播间详情页。");
                    return;
                }
                if (state!="ok")
                {
                    current.Status(state=="verify"?"请先完成登录或验证。":"直播间限制观看或内容受保护。");
                    return;
                }
                if (!await current.Park() || disposed || current!=window) return;
                if (current.IsDisposed || !SameRoom(core.Source,id))
                {
                    notice("直播间已切换，请返回抖音网页重新检索。");
                    return;
                }
                emit(new {status="douyinRecord",id},true);
            }
            catch (Exception) { if (current==window) current.Status("无法识别直播间，请打开直播间详情页后重试。"); }
        }
    }
}
