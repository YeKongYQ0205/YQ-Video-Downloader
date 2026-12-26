#if UITEST
using System;
using System.Collections.Generic;
using System.Drawing;
using System.IO;
using System.Text;
using System.Text.RegularExpressions;
using System.Threading.Tasks;
using System.Web.Script.Serialization;
using Microsoft.Web.WebView2.Core;

namespace YQDesktop
{
    internal sealed partial class BiliSession
    {
        // The production guest path does not expose an account. For this
        // anonymous smoke test read just the two public nav image names.
        internal async Task<string> PublicImageNames()
        {
            var core=await ready;
            await core.ExecuteScriptAsync(@"window.publicNames='';
                biliNavigation().then(({access,data})=>{
                  if (access!=='guest') return;
                  const part=url=>url?.match(/\/([a-f0-9]{32})\.\w+$/i)?.[1] || '';
                  window.publicNames=part(data?.wbi_img?.img_url)+part(data?.wbi_img?.sub_url);
                });");
            for(int i=0;i<100;i++)
            {
                await Task.Delay(100);
                var names=(await core.ExecuteScriptAsync("window.publicNames")).Trim('"');
                if (Regex.IsMatch(names,@"\A[a-fA-F0-9]{64}\z")) return names;
            }
            throw new Exception("Public image names unavailable");
        }
    }

    internal sealed partial class DesktopWindow
    {
        private const string SpaceImage = "https://i0.hdslb.com/bfs/yq-test/";
        private const string SpaceNav = @"{""code"":0,""data"":{
            ""isLogin"":true,""mid"":100,""uname"":""山海放映室"",""face"":""https://i0.hdslb.com/bfs/yq-test/0.svg?test-private"",
            ""level_info"":{""current_level"":5,""current_exp"":23120,""next_exp"":28800},
            ""money"":225.7,""vipStatus"":1,""vipType"":2,""moral"":70,""is_banned"":false,
            ""email"":""test-private"",""wbi_img"":{
              ""img_url"":""https://i0.hdslb.com/bfs/wbi/0123456789abcdef0123456789abcdef.png"",
              ""sub_url"":""https://i0.hdslb.com/bfs/wbi/fedcba9876543210fedcba9876543210.png""}}}";
        private static bool spaceLimited, uploadsLimited;
        private static int uploadCount=23;
        private string testInitialTheme;
        private static bool IsSpaceFixture(string path)
        {
            return path.StartsWith("/x/space/") || path.StartsWith("/x/relation/") || path.StartsWith("/x/polymer/web-dynamic/") ||
                path.StartsWith("/x/v3/fav/") || path.StartsWith("/x/v2/history/") ||
                path.StartsWith("/x/web-interface/card?") || path.StartsWith("/x/web-interface/history/");
        }

        // Test artwork is served entirely in memory. No account or CDN is needed.
        private void ServeSpaceImages(string imageRoot=SpaceImage)
        {
            var core = web.CoreWebView2;
            core.AddWebResourceRequestedFilter(imageRoot + "*",CoreWebView2WebResourceContext.Image,
                CoreWebView2WebResourceRequestSourceKinds.All);
            core.WebResourceRequested += (source,a) =>
            {
                if (!a.Request.Uri.StartsWith(imageRoot,StringComparison.Ordinal)) return;
                int id;
                if (!int.TryParse(Path.GetFileNameWithoutExtension(a.Request.Uri),out id)) id = 0;
                var palette = new [] {
                    "7895b5 ebc09b 698499 22445e","497388 aedaca 3b8388 244454",
                    "414568 e69c7b 785678 302e4b","7163a1 f0b0ae a6778d 58415f",
                    "486069 c9cc91 68817d 284450","436f9a a4ddec 3d7e9c 2a4a6a",
                    "57726b f4c188 77805d 334449","3e508b 8b92dd 4d598b 272d56"
                }[id%8].Split(' ');
                int sx=95+(id*81)%167, sy=44+id%5*10;
                string svg=@"<svg xmlns='http://www.w3.org/2000/svg' width='640' height='360' viewBox='0 0 320 180'>
                <defs><linearGradient id='sky' x2='0' y2='1'><stop stop-color='#sky1'/><stop offset='.66' stop-color='#sky2'/>
                <stop offset='1' stop-color='#sky1'/></linearGradient></defs>
                <path fill='url(#sky)' d='M0 0h320v180H0z'/><circle cx='sunx' cy='suny' r='22' fill='#ffedcc'/>
                <path fill='#eee' opacity='.5' d='M20 43l89 -3 40 3zM159 18l64 -3 30 3zM0 58l57 -2 63 2z'/>
                <path fill='#far' d='M0 62l54 31 17 -16 29 13 36 -12 47 25 37 -8 25 5 40 -34 35 -16v68H0z'/>
                <path fill='#near' opacity='.8' d='M0 70l34 19 23 -6 13 12 40 8 15 17H0zM320 78l-80 20 -31 24h111z'/>
                <path fill='#fff0c2' opacity='.65' d='M120 122h72l-50 4 41 2 -64 5 38 3 -4 5 -20 4 8 -7 -24 -4 40 -6z'/>
                <path fill='#near' d='M320 113l-36 10 -35 2 -15 15 -32 4 -16 11 -66 25h200zM0 112l23 10 32 -1 23 14 20 5 15 20 38 20H0z'/>
                <path stroke='#near' fill='none' stroke-width='2' d='M111 49q6 0 9 4q3 -6 10 -6M140 33q5 0 7 3q2 -5 9 -5'/>
                </svg>";
                svg=svg.Replace("sky1",palette[0]).Replace("sky2",palette[1]).Replace("far",palette[2]).Replace("near'",palette[3]+"'")
                    .Replace("sunx",sx.ToString()).Replace("suny",sy.ToString());
                if (id>=100 && id<200) svg=svg.Replace("width='640' height='360'","width='360' height='480' preserveAspectRatio='xMidYMid slice'");
                a.Response=core.Environment.CreateWebResourceResponse(new MemoryStream(Encoding.UTF8.GetBytes(svg)),
                    200,"OK","Content-Type: image/svg+xml\r\nAccess-Control-Allow-Origin: *\r\nCache-Control: no-store");
            };
        }

        private static string SpaceFixture(string path,string referer)
        {
            if (!fixtureLogin) return "{\"code\":-101}";
            bool uploads=path.StartsWith("/x/space/wbi/arc/");
            if (spaceLimited) return "{\"code\":-352,\"message\":\"test-private\"}";
            if (referer!=(uploads?"https://space.bilibili.com/":"https://www.bilibili.com/")) return "{\"code\":-403}";
            if (uploads && !Regex.IsMatch(path,@"wts=[0-9]{10}&w_rid=[a-f0-9]{32}\z")) return "{\"code\":-400}";
            bool second=path.Contains("pn=2"), me=path.Contains("mid=100");
            var list=new List<object>();
            string[] names={"漫游影像志","一起看星星","一座图书馆","光影笔记","风从北方来","城市切片","山间邮局","寻味小馆"};
            string[] headlines={"沿着海岸线走到灯塔","海风、月光和回家的路","山谷里的最后一班列车","用镜头记录一座城的清晨",
                "夜色中，怎样拍好一张星空照片？","湖畔的四季 · 春日篇","独自旅行的相机和镜头选择","时光放映室：消失的街角与依然守候的人"};
            string[] bios={"用影像收藏山川和城市的记忆。","聊聊宇宙、天文和星空。","好书和好故事，值得多读一遍。","摄影教程与器材体验。",
                "散步，旅行，听风声。","关于城市的人文短片。","在山间写信，也在山间收信。","寻找街头巷尾的家常味道。"};
            var actor=new { mid=200, name=names[0],face=SpaceImage+"1.svg"};
            int count=second?3:20;
            object data=null;
            switch (path.Split('?')[0])
            {
                case "/x/web-interface/card":
                    data=new {card=new {name=me?"山海放映室":names[0],mid=me?100:200,
                        level_info=new {current_level=me?5:6},face=SpaceImage+(me?"0":"1")+".svg",
                        sign=me?"记录每一场日落。":bios[0],vip=new {status=1,type=2}},archive_count=uploadCount,following=!me,
                        like_num=380064,space=new {l_img=SpaceImage+(me?"4":"5")+".svg"}};
                    break;
                case "/x/relation/stat": data=new {mid=me?100:200,following=me?23:57,whisper=0,follower=me?4:578900,black=1}; break;
                case "/x/space/upstat": data=new {archive=new {view=7205500},article=new {view=134}};break;
                case "/x/relation/tags":
                    data=new[]{new {tagid=-10,name="特别关注",count=1},new {tagid=0,name="默认分组",count=22},
                        new {tagid=6,name="悄悄关注",count=9},new {tagid=7,name="摄影",count=3},new {tagid=9,name="音乐",count=0}};break;
                case "/x/relation/tag":
                case "/x/relation/blacks":
                case "/x/relation/followers":
                case "/x/relation/followings":
                    if (path.Contains("&ps=50&") && me)
                    {
                        int firstCreator=(int.Parse(Regex.Match(path,@"[?&]pn=(\d+)").Groups[1].Value)-1)*50;
                        for (int i=firstCreator;i<Math.Min(341,firstCreator+50);i++)
                            list.Add(new {mid=200+i,uname=names[i%8]+(i>=8?" · "+i:""),sign="test-private",face=SpaceImage+(i+2)%8+".svg"});
                        data=new {list,total=341};
                        break;
                    }
                    int total=path.Contains("tagid=9&")?0:path.Contains("followers")?4:path.Contains("followings")?23:1;
                    for(int i=0;i<Math.Min(total,count);i++)
                        list.Add(new {mid=200+i,uname=names[i%8],sign=bios[i%8],face=SpaceImage+(1+i%8)+".svg"});
                    data=path.Contains("/tag?")?(object)list:new {list,total};
                    break;
                case "/x/v3/fav/folder/created/list-all":
                    data=new {list=new[]{new {id=7,title="默认收藏夹",media_count=23},
                        new {id=8,title="摄影与剪辑",media_count=2},new {id=9,title="空收藏夹",media_count=0}}};break;
                case "/x/v3/fav/folder/collected/list":
                    data=new {list=new[]{new {id=10,title="星空观测指南",type=21,media_count=3}}};break;
                case "/x/space/fav/season/list":
                case "/x/v3/fav/resource/list":
                    int n=path.Contains("id=7&")?23:path.Contains("id=10&")?3:path.Contains("id=8&")?2:0;
                    for(int i=0;i<Math.Min(n,count);i++) list.Add(new {id=second?66+i:i+1,
                        bvid=!second && i==0?"BV1GJ411x7h7":null, type=2,
                        title=i==2 && !second?"已失效视频":headlines[(i+(second?4:0))%8],cover=SpaceImage+i+".svg",
                        duration=140+i*20,upper=actor,fav_time=1764500000-i*300000});
                    data=new {info=new {media_count=n},medias=list,has_more=n>20 && !second};break;
                case "/x/space/bangumi/follow/list":
                    for(int i=0;i<9;i++) list.Add(new {season_id=990000+i,
                        title=(path.Contains("type=2")?"剧集 · ":"")+(i==0?"海岸来信":headlines[i%8]),
                        cover=SpaceImage+(i+102)+".svg",season_type_name="纪录片",areas=new[]{new {name="中国大陆"}},
                        evaluate="一段穿过山林、村庄与湖泊的旅程。跟随镜头走近自然和生活。",new_ep=new {index_show="全 3 集"},progress="看到第 2 集"});
                    data=new {list,total=9};break;
                case "/x/v2/history/toview":
                    for(int i=0;i<8;i++) list.Add(new {aid=61+i,bvid=i==0?"BV1GJ411x7h7":null,
                        pic=SpaceImage+i+".svg",owner=actor,title=headlines[i],duration=255+i});
                    data=new {list,count=8};break;
                case "/x/web-interface/history/cursor":
                    list.Add(new {title="海岸来信",history=new {business="pgc",epid=990002},show_title="第 2 集 正片",
                        progress=-1,new_desc="全 3 集",cover=SpaceImage+"2.svg",view_at=1764500000});
                    for(int i=0;i<5;i++) list.Add(new {title=headlines[i],history=new {business="archive",oid=i+1},
                        progress=i*59+1,cover=SpaceImage+(i+3)+".svg",author_mid=200,author_name=names[0],author_face=actor.face});
                    data=new {list,cursor=new {max=23,view_at=1764500000,business="archive"}};break;
                case "/x/polymer/web-dynamic/v1/feed/all":
                    bool more=!path.Contains("offset=1123456789999999999");
                    for(int i=0;i<(more?6:1);i++) {
                        var post=path.Contains("type=pgc")?
                            (object)new {pgc=new {title="海岸来信 · 第 "+(i+2)+" 集",epid=990002+i,cover=SpaceImage+(i+2)+".svg"}}:
                            new {archive=new {title=headlines[i%8],aid=more?i+1:55,bvid=i==0 && more?"BV1GJ411x7h7":null,
                                duration_text="04:31",cover=SpaceImage+(i+2)+".svg"}};
                        list.Add(new {modules=new {module_author=new {mid=200,name=actor.name,face=actor.face,pub_ts=1764500000-i*300000},
                            module_dynamic=new {major=post}}});
                    }
                    data=new {items=list,has_more=more,offset="1123456789999999999"};break;
                case "/x/space/wbi/arc/search":
                    string term=Uri.UnescapeDataString(Regex.Match(path,@"[?&]keyword=([^&]+)").Groups[1].Value);
                    bool popular=path.Contains("order=click"), life=path.Contains("tid=2&");
                    int hits=0, start=(int.Parse(Regex.Match(path,@"[?&]pn=(\d+)").Groups[1].Value)-1)*20;
                    int knowledge=uploadCount-3;
                    for(int k=0;k<uploadCount;k++) {
                        int i=popular?uploadCount-1-k:k;
                        if (life && i<knowledge || path.Contains("tid=1&") && i>=knowledge) continue;
                        string title=headlines[i%8]+" · "+(i+1);
                        if (uploadCount==23) {
                            if (i==4) title="视频导出无限制，画质如何？";
                            if (i==8) title="无限制出图，本地电脑能跑";
                            if (i==21) title="无限制";
                            if (me && i==12) title=new string('图',45)+"[A+B][A+B]";
                        }
                        // A service search may also return description-only hits.
                        string description=i==0?"无限制":"";
                        if (!title.Contains(term) && !description.Contains(term)) continue;
                        if (hits++<start || list.Count==20) continue;
                        list.Add(new {aid=100+i,bvid=i==0?"BV1GJ411x7h7":i==1?"BV0000000101":null,videos=i==1?12:1,
                            title,description,pic=SpaceImage+(i%20+2)+".svg",length="07:35",created=1764500000-i*280000,play=137560+i*22500});
                    }
                    data=new {list=new {vlist=list,tlist=new {a=new {tid=1,name="知识",count=knowledge},b=new {tid=2,name="生活",count=3}}},
                        page=new {count=hits}};break;
            }
            return new JavaScriptSerializer().Serialize(new {code=data==null?-400:0,data});
        }

        private async Task CheckCoverSize(string label, bool row=false)
        {
            var core=web.CoreWebView2;
            await core.CallDevToolsProtocolMethodAsync("Input.dispatchMouseEvent", "{\"type\":\"mouseMoved\",\"x\":1,\"y\":1}");
            await Wait(label+" image ready", @"document.querySelector('.spaceCover img')?.naturalWidth>0 &&
                !document.querySelector('.spaceCover:hover')");
            string measure=@"(()=>{
                const el=document.querySelector('.spaceCover'),b=el.getBoundingClientRect(),
                  t=document.querySelector('.spaceWorkTitle').getBoundingClientRect();
                return [b.x,b.y,b.width,b.height,t.x,t.y,t.width,t.height];
            })()";
            string before=await Script(measure);
            var rect=json.Deserialize<double[]>(before);
            await core.CallDevToolsProtocolMethodAsync("Input.dispatchMouseEvent",
                json.Serialize(new {type="mouseMoved",x=rect[0]+rect[2]/2,y=rect[1]+rect[3]/2}));
            await Wait(label+" hover indicates selection", @"document.querySelector('.spaceCover:hover .spaceTick')?.offsetWidth>0");
            string hovered=await Script(measure);
            if (before!=hovered || (row && rect[4]<rect[0]+rect[2]))
                throw new Exception(label+" changed cover or title bounds on hover: "+before+" -> "+hovered);
            await SpaceClick(".spaceCover");
            await Wait(label+" whole cover stays in place when selected", @"document.querySelector('.spaceCover').ariaPressed==='true' &&
                getComputedStyle(document.querySelector('.spaceCover img')).objectFit==='contain' && fitsSpace()");
            if (before!=await Script(measure)) throw new Exception(label+" changed layout on selection");
            if (label=="subscription" || label=="history") await Snapshot("space-"+label+"-selected");
            await SpaceClick(".spaceCover");
            await core.CallDevToolsProtocolMethodAsync("Input.dispatchMouseEvent", "{\"type\":\"mouseMoved\",\"x\":1,\"y\":1}");
        }

        private async Task SpaceClick(string selector, bool ctrl=false)
        {
            string el="document.querySelector("+json.Serialize(selector)+")";
            string rect=await Script("(()=>{const b="+el+";b.scrollIntoView({block:'nearest'});const r=b.getBoundingClientRect();return [r.x+r.width/2,r.y+r.height/2]})()");
            var pt=json.Deserialize<double[]>(rect);
            if (pt==null) throw new Exception("No target "+selector);
            foreach(string type in new[] {"mousePressed","mouseReleased"})
                await web.CoreWebView2.CallDevToolsProtocolMethodAsync("Input.dispatchMouseEvent",
                    json.Serialize(new {type,x=pt[0],y=pt[1],button="left",modifiers=ctrl?2:0,clickCount=1}));
        }

        // Optional smoke test. A newly created test profile may only be a guest.
        // Public responses, images and user identifiers are not written to disk.
        private async Task TestPublicSpace()
        {
            LiveBili=true;
            try
            {
                using (var account=new BiliSession(this))
                {
                    var status=await account.Request(new {space="identity"});
                    if (BiliSpace.Field(status,"access")!="guest" || status.ContainsKey("account"))
                        throw new Exception("Expected an anonymous WebView");
                    foreach (string kind in new[] {"card","stats","anime"})
                    {
                        string path=BiliSpace.PathFor(kind,"2","2","",1,"",null);
                        var result=await account.Request(new {space=kind,id="2",page=1,path},path);
                        object page;
                        if (!result.TryGetValue("page",out page)) throw new Exception("Public read failed: "+kind);
                        var fields=page as Dictionary<string,object>;
                        if (fields==null || (kind=="stats" && !fields.ContainsKey("following")) ||
                            (kind=="anime" && !fields.ContainsKey("items"))) throw new Exception("Unexpected shape: "+kind);
                        if (kind=="card")
                        {
                            var face=BiliSpace.Field(fields,"face");
                            if (string.IsNullOrEmpty(face) || !face.StartsWith("https://")) throw new Exception("No public image");
                            await Script("window.testImage=new Image();testImage.referrerPolicy='no-referrer';testImage.src="+json.Serialize(face));
                            await Wait("anonymous public avatar loads in the main WebView","testImage.naturalWidth>0");
                        }
                        Log("OK  public WebView read "+kind);
                    }
                    if (Environment.GetEnvironmentVariable("YQ_BILI_UPLOADS_LIVE")!="1") return;
                    var images=await account.PublicImageNames();
                    string keyword="", id="2";
                    foreach (var mode in new[]{"latest","popular","search"}) {
                        string path=BiliSpace.PathFor("uploads","2",id,"0",1,"",images,mode=="search"?keyword:"",
                            mode=="popular"?"click":"pubdate");
                        var result=await account.Request(new {space="uploads",id,page=1,path},path);
                        object page;
                        if (!result.TryGetValue("page",out page))
                            throw new Exception("Public uploads "+mode+" failed: "+BiliSpace.Field(result,"error"));
                        var fields=(Dictionary<string,object>)page;
                        var items=(System.Collections.IList)fields["items"];
                        if (items.Count==0) throw new Exception("No matching public uploads");
                        long previous=long.MaxValue;
                        bool match=false;
                        foreach (Dictionary<string,object> row in items)
                        {
                            var title=BiliSpace.Field(row,"title");
                            if (mode=="latest" && keyword=="") keyword=Regex.Match(title,@"[\u4e00-\u9fff]{2}").Value;
                            if (mode=="search" && title.Contains(keyword)) match=true;
                            if (mode=="search") continue;
                            long current=Convert.ToInt64(row[mode=="popular"?"views":"date"]);
                            if (current>previous) throw new Exception("Unexpected public upload ordering "+mode);
                            previous=current;
                        }
                        if (keyword=="" || (mode=="search" && !match)) throw new Exception("Expected matching titles");
                        Log("OK  public uploads "+mode+" with "+items.Count+" items");
                    }
                }
            }
            finally { LiveBili=false; }
        }

        private async Task TestSpaceFlow()
        {
            if (phase=="space-live")
            {
                await TestPublicSpace();
                return;
            }
            if (phase=="space-migrate")
            {
                if (testInitialTheme!="pending" || loading.Dark || darkTheme || loading.Visible || Opacity!=1 ||
                    File.ReadAllText(Path.Combine(Program.Profile,ProfilePaths.StartupTheme))!="light")
                    throw new Exception("Did not restore the old WebView-only light preference");
                await Wait("first launch after upgrade waits for the saved light theme", "prefs.theme==='light' && document.documentElement.dataset.theme==='light'");
                return;
            }
            fixtureLogin=true;
            if (phase=="space-restart")
            {
                await Wait("light background and saved account on restart", "prefs.theme==='light' && model.biliAccess==='login' && $('accountFace').classList.contains('pictured')");
                if (testInitialTheme!="light" || loading.Dark || darkTheme || loading.Visible || Opacity!=1)
                    throw new Exception("Incorrect native startup theme");
                await ClickUI("#account");
                await Wait("saved login opens space", "document.querySelector('.spaceStats')");
                await ClickUI("[data-key=recent]");
                await Wait("only this account's recent creator survives restart", @"document.querySelectorAll('.spacePerson').length===1 &&
                    $('spaceScroll').innerText.includes('漫游影像志')");
                await ClickUI("#spaceBack");
                await ClickUI("#spaceLogout");
                await ClickUI("#keep");
                await Wait("cancel logout keeps space", "space.visible && model.biliAccess==='login' && !$('confirm').open");
                await ClickUI("#spaceLogout");
                fixtureLogin=false;
                await ClickUI("#accept");
                await Wait("confirmed logout clears space and portraits", @"!space.visible && model.biliAccess==='guest' && editing() &&
                    !$('accountFace').querySelector('img') && !$('accountPortrait').querySelector('img') && !$('spaceScroll').innerHTML &&
                    !localStorage.getItem('biliRecentCreators')");
                return;
            }
            var names=new string('a',64);
            var encoded=BiliSpace.PathFor("uploads","100","200","2",3,"",names," 镜头 & ? ","click");
            if (encoded==null || !encoded.StartsWith("/x/space/wbi/arc/search?keyword="+Uri.EscapeDataString("镜头 & ?")+
                "&mid=200&order=click&pn=3&ps=20&tid=2&wts=") ||
                BiliSpace.PathFor("uploads","100","200","0",1,"",names,"test","click&tid=3")!=null ||
                BiliSpace.PathFor("uploads","100","200","0",1,"",names,new string('x',65))!=null ||
                BiliSpace.PathFor("uploads","100","200","0",1,"",names,"a\nb")!=null ||
                !BiliSpace.PathFor("updates","100","","",2,"1123456789999999999",null).EndsWith("&page=2&offset=1123456789999999999"))
                throw new Exception("Invalid search, sort or pagination parameters");
            Log("OK  uploads encode search text, restrict sorting and preserve full feed offsets");
            if (BiliSpace.PathFor("following","100","200","",1,"",null)!="/x/relation/followings?vmid=100&pn=1&ps=20&order_type=attention" ||
                BiliSpace.PathFor("liveFollowing","100","200","",3,"",null)!="/x/relation/followings?vmid=100&pn=3&ps=50&order_type=attention" ||
                BiliSpace.PathFor("liveFollowing","100","200","",201,"",null)!=null ||
                BiliSpace.PathFor("card","100","1&mid=2","",1,"",null)!=null ||
                BiliSpace.PathFor("group","100","","7&pn=9",1,"",null)!=null ||
                BiliSpace.PathFor("history","100","","",2,"23:12:archive&x",null)!=null ||
                BiliSpace.PathFor("history","100","","",2,"",null)!=null ||
                BiliSpace.PathFor("folders","0","","",1,"",null)!=null ||
                BiliSpace.PathFor("uploads","100","200","0",1,"",null)!=null ||
                BiliSpace.PathFor("whisper","100","","",1,"",null)!=null ||
                BiliSpace.PathFor("feed","100","","",2,"1&x=1",null)!=null ||
                BiliSpace.PathFor("updates","100","","",2,"",null)!=null ||
                BiliSpace.PathFor("https://example.test/","100","","",1,"",null)!=null)
                throw new Exception("Invalid space path accepted");
            Log("OK  requests pin the owner and reject arbitrary paths, identifiers, filters and cursors");
            await Script(@"window.privateLeak=false;
                bridge.addEventListener('message',e=>{if(/test-private|0123456789abcdef|w_rid|wbi_img|qrcode_key/.test(JSON.stringify(e.data))) privateLeak=true;});
                saveOptions({biliSession:true,autoResolve:false,theme:'dark'});syncBiliSession();
                window.fitsSpace=()=>!$('space').hidden && [$('space'),$('spaceScroll'),$('spaceGroups'),$('spaceTools'),document.querySelector('.spaceTop')]
                    .every(el=>el.hidden||el.scrollWidth<=el.clientWidth+1) &&
                    [...document.querySelectorAll('#spaceTools button,#spaceTools label,.spaceTop button')]
                      .filter(el=>el.getClientRects().length).every(el=>{const b=el.getBoundingClientRect();return b.right<=innerWidth+1&&b.left>=-1&&b.bottom<=innerHeight+1});
                window.hasWorks=(count)=>document.querySelectorAll('#space .spaceWork').length===count&&fitsSpace();
                window.spaceResultsReady=()=>!space.visible && model.view==='results' && !model.pending && model.fromSpace && model.catalog?.phase==='results';
                window.escSpace=()=>document.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}))");
            await Wait("logged in home renders the image without a label or outline", @"$('accountFace').classList.contains('pictured') &&
                model.biliAccess==='login' && $('accountLabel').hidden && $('account').innerText==='' && !privateLeak &&
                getComputedStyle($('account')).borderTopWidth==='0px' && $('account').getAttribute('aria-controls')==='space'");
            await Snapshot("space-home");
            await Script("addText('https://example.test/my-draft')");
            await ClickUI("#account");
            await Wait("personal stats and library shortcuts", @"space.visible && document.querySelector('.spaceStats') &&
                $('spaceScroll').innerText.includes('山海放映室') && $('spaceScroll').innerText.includes('记录每一场日落') &&
                [...document.querySelectorAll('.spaceStat strong')].map(n=>n.textContent).join('/')==='23/4/23/38万' &&
                [...document.querySelectorAll('.spaceStat span')].map(n=>n.textContent).join('/')==='关注数/粉丝数/投稿数/获赞数' &&
                [...document.querySelectorAll('.spaceShortcut')].map(n=>n.textContent).join('/')==='关注直播/我的订阅/我的追更/收藏夹/关注动态/稍后再看/最近访问/观看历史' &&
                !/悄悄关注|黑名单|硬币|经验|封禁|节操|UID/.test($('spaceScroll').innerText) &&
                !document.querySelector('.spaceWallet') && $('spaceRefresh').hidden && fitsSpace() && !model.side && !editing()");
            await Snapshot("space-profile");
            await ClickUI("[data-key=recent]");
            await Wait("no recent UP before first visit", "$('spaceScroll').innerText.includes('暂无访问记录') && $('spaceTools').hidden");
            await ClickUI("#spaceBack");
            await ClickUI("[data-key=feed]");
            await Wait("followed videos expose creators and durations", "hasWorks(6) && document.querySelector('.spaceAuthor') && $('spaceScroll').innerText.includes('04:31')");
            await Snapshot("space-feed");
            await ClickUI("[data-key=cover0]");
            await ClickUI("#spaceNext");
            await Wait("feed cursor keeps previous picks and stops at end", "hasWorks(1) && $('spaceCount').innerText==='已选 1' && $('spaceNext').disabled");
            await ClickUI("#spaceBack");
            await ClickUI("[data-key=updates]");
            await Wait("new episodes use series data", "hasWorks(6) && !document.querySelector('.spaceAuthor') && $('spaceScroll').innerText.includes('海岸来信')");
            await Snapshot("space-updates");
            await SpaceClick("[data-key=title0]");
            await Wait("episode update selects only the new episode", "spaceResultsReady() && model.catalog.selected.size===1 && model.catalog.selected.has(2)");
            await ClickUI("#edit");
            await Wait("return to updates", "space.visible && hasWorks(6)");
            await ClickUI("#spaceBack");
            await SpaceClick(".spaceStat[data-key=uploadCount]");
            await Wait("my submissions open directly", "hasWorks(20) && $('spaceHeading').innerText==='我的投稿' && !document.querySelector('.spaceHero')");
            await Wait("only the second work has a partial badge and no checkmark", @"document.querySelectorAll('.spaceSaved').length===1 &&
                document.querySelector('[data-key=cover1] .spaceSaved')?.innerText==='已下载 1/12' &&
                !document.querySelector('[data-key=cover1] .spaceSaved svg')");
            await Snapshot("space-own");
            await Script(@"$('spaceSearch').focus();$('spaceSearch').value='[A+B]';
                $('spaceSearch').dispatchEvent(new Event('input'))");
            await Wait("my uploads highlight repeated literal punctuation, including the end of a long title", @"
                document.querySelectorAll('.spaceSuggestion mark').length===2 &&
                document.querySelector('.spaceSuggestion mark').getBoundingClientRect().right<=$('spaceSuggestions').getBoundingClientRect().right");
            await Script(@"$('spaceSearch').dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true}));
                $('spaceSearch').value='相机';$('spaceSearch').dispatchEvent(new Event('input'))");
            await Wait("input typed during submission survives the result redraw", @"hasWorks(1) &&
                document.querySelectorAll('.spaceWorkTitle mark').length===2 && $('spaceSearch').value==='相机'");
            await Wait("new suggestions are visible with input focus after the result redraw",
                "document.activeElement===$('spaceSearch') && !$('spaceSuggestions').hidden && document.querySelectorAll('.spaceSuggestion').length===3");
            await ClickUI("#spaceBack");
            await Wait("return focus to the submission count", "document.activeElement.matches('.spaceStat[data-key=uploadCount]')");
            await ClickUI(".spaceStat[data-key=uploadCount]");
            await Wait("submission count opens my videos too", "hasWorks(20) && $('spaceHeading').innerText==='我的投稿'");
            await ClickUI("#spaceBack");
            await ClickUI("[data-key=favorites]");
            await Wait("favorite folders with selectable covers and invalid items", @"hasWorks(20) &&
                document.querySelectorAll('.spaceGroup').length===4 && document.querySelectorAll('.spaceCover:disabled').length===1");
            await SpaceClick("[data-key=cover0]");
            await Wait("cover selects a work without replacing the previous list",
                "$('spaceCount').innerText==='已选 1' && space.visible && model.catalog?.selected.size===1 && model.catalog.selected.has(2)");
            await SpaceClick("[data-key=cover1]",true);
            await Wait("Ctrl adds a second cover", "$('spaceCount').innerText==='已选 2' && document.querySelectorAll('.spaceCover[aria-pressed=true]').length===2");
            await Snapshot("space-favorites");
            await SpaceClick("[data-key=cover0]",true);
            await Wait("Ctrl toggles off without disturbing other selections", "$('spaceCount').innerText==='已选 1' && document.querySelector('[data-key=cover1]').getAttribute('aria-pressed')==='true'");
            await SpaceClick("[data-key=cover0]");
            await Wait("plain click selects exclusively", "$('spaceCount').innerText==='已选 1' && document.querySelector('[data-key=cover0]').getAttribute('aria-pressed')==='true'");
            await ClickUI("#spaceNext");
            await Wait("favorite second page", "hasWorks(3) && $('spacePage').value==='2' && !$('spaceAll').checked");
            await SpaceClick("[data-key=cover0]",true);
            await Wait("Ctrl selection spans pages", "$('spaceCount').innerText==='已选 2'");
            await ClickUI("#spaceSelected");
            await Wait("download selection includes both parts and the next page's work in list order", @"!space.visible &&
                spaceResultsReady() && model.catalog.items.length===3 && model.catalog.selected.size===3 &&
                model.catalog.items[2].title==='投稿 66' && !model.catalog.warning");
            await AskDownloadLocation();
            await ClickUI("#cancelDestination");
            await ClickUI("#edit");
            await Wait("download page returns to the second page with both picks", "space.visible && hasWorks(3) && $('spacePage').value==='2' && $('spaceCount').innerText==='已选 2'");
            await ClickUI("#spacePrev");
            await Wait("first page selection survives", "hasWorks(20) && document.querySelector('[data-key=cover0]').getAttribute('aria-pressed')==='true'");
            await SpaceClick("[data-key=title0]");
            await Wait("title opens only one multi-part download page", @"spaceResultsReady() &&
                model.catalog.items.length===2 && model.catalog.selected.size===2 && model.catalog.collection?.kind==='parts' && !privateLeak");
            await Snapshot("space-parts");
            await ClickUI("#account");
            await Wait("results avatar opens personal space without losing the list", "space.visible && document.querySelector('.spaceStats')");
            await ClickUI("#spaceBack");
            await Wait("back leaves existing results unchanged", "!space.visible && model.fromSpace && model.catalog.selected.size===2");
            await Script("escSpace()");
            await Wait("escape restores cross-page picks and input draft", "space.visible && hasWorks(20) && $('spaceCount').innerText==='已选 2' && $('links').value==='https://example.test/my-draft'");
            await ClickUI("#spaceAll");
            await Wait("select all skips unavailable items", "$('spaceCount').innerText==='已选 20' && $('spaceAll').checked");
            await ClickUI("#spaceAll");
            await Wait("unselect page preserves next page", "$('spaceCount').innerText==='已选 1'");
            await Script("document.body.dispatchEvent(new KeyboardEvent('keydown',{bubbles:true,key:'a',ctrlKey:true}))");
            await Wait("Ctrl+A adds all valid works on this page", "$('spaceCount').innerText==='已选 20' && $('spaceAll').checked");
            await ClickUI("#spaceAll");
            await ClickUI("#spaceEntire");
            await Wait("all pages expand parts, skip stale entries and reach download confirmation", @"spaceResultsReady() &&
                model.catalog.items.length===23 && model.catalog.selected.size===23 && !model.catalog.warning &&
                model.catalog.items[22].title==='投稿 68' && !model.catalog.items.some(item=>item.title==='投稿 3')");
            await ClickUI("#edit");
            await Wait("download all does not overwrite manual selection", "space.visible && hasWorks(20) && $('spaceCount').innerText==='已选 1'");
            await ClickUI("#spaceGroups button:nth-child(2)");
            await Wait("changing folders resets prior picks", "hasWorks(2) && $('spaceSelected').disabled");
            await ClickUI("#spaceGroups button:nth-child(3)");
            await Wait("empty folder has no disabled toolbar", "$('spaceScroll').innerText.includes('暂无作品') && $('spaceTools').hidden");
            await ClickUI("#spaceGroups button:last-child");
            await Wait("collected season", "hasWorks(3)");
            await ClickUI("#spaceBack");
            await ClickUI("[data-key=subscriptions]");
            await Wait("subscription posters", "hasWorks(9) && $('spaceScroll').innerText.includes('第 2 集')");
            await CheckCoverSize("subscription",true);
            await Snapshot("space-subscriptions");
            await ClickUI("#spaceTabs button:last-child");
            await Wait("switch to drama", "hasWorks(9) && $('spaceScroll').innerText.includes('剧集')");
            await ClickUI("#spaceTabs button:first-child");
            await Wait("switch to anime", "hasWorks(9) && !$('spaceScroll').innerText.includes('剧集')");
            await SpaceClick("[data-key=title0]");
            await Wait("season opens the actual episode list", @"spaceResultsReady() && model.catalog.collection?.kind==='season' &&
                model.catalog.items.length===3 && model.catalog.selected.size===3");
            await Snapshot("space-season");
            await ClickUI("#edit");
            await Wait("back to subscription tab keeps the season", "space.visible && hasWorks(9) && model.catalog?.collection?.kind==='season'");
            await ClickUI("#spaceBack");
            await ClickUI("[data-key=history]");
            await Wait("video and episode history with progress", "hasWorks(6) && $('spaceScroll').innerText.includes('已看完')");
            await CheckCoverSize("history",true);
            await Snapshot("space-history");
            await ClickUI("[data-key=cover0]");
            await ClickUI("#spaceSelected");
            await Wait("selected history episode does not preselect the entire season", "spaceResultsReady() && model.catalog.selected.size===1 && model.catalog.selected.has(2)");
            await ClickUI("#edit");
            await Wait("returns to selected history", "space.visible && hasWorks(6) && $('spaceCount').innerText==='已选 1'");
            await ClickUI("#spaceNext");
            await Wait("cursor prevents repeated history page", "hasWorks(6) && $('spacePage').value==='2' && $('spaceNext').disabled");
            await ClickUI("#spaceBack");
            await ClickUI("[data-key=later]");
            await Wait("watch later list", "hasWorks(8) && document.querySelector('.spaceAuthor img')");
            await CheckCoverSize("watch later",true);
            await Snapshot("space-later");
            await ClickUI(".spaceAuthor");
            await Wait("watch later author opens profile", "$('spaceHeading').innerText==='UP 主主页' && hasWorks(20)");
            await ClickUI("#spaceBack");
            await ClickUI("#spaceBack");
            await ClickUI("[data-key=following]");
            await Wait("following and custom groups", @"document.querySelectorAll('.spacePerson').length===20 && fitsSpace() &&
                $('spaceGroups').innerText.includes('特别关注') && !$('spaceGroups').innerText.includes('悄悄关注')");
            await Snapshot("space-people");
            await ClickUI("#spaceTabs button:last-child");
            await Wait("fans list", "document.querySelectorAll('.spacePerson').length===4 && $('spaceGroups').hidden");
            await ClickUI("#spaceTabs button:first-child");
            await Wait("back to following tab", "document.querySelectorAll('.spacePerson').length===20");
            await ClickUI("#spaceGroups button[title=音乐]");
            await Wait("empty following group", "$('spaceScroll').innerText.includes('这个分组还没有用户')");
            await ClickUI("#spaceGroups button[title=特别关注]");
            await Wait("special following group", "document.querySelectorAll('.spacePerson').length===1");
            await SpaceClick(".spacePerson img");
            await Wait("avatar opens UP profile with real counts and categories", @"$('spaceHeading').innerText==='UP 主主页' &&
                document.querySelectorAll('.spaceCategory').length===3 && $('spaceScroll').innerText.includes('57.9万') &&
                [...document.querySelectorAll('.spaceStat strong')].map(n=>n.textContent).join('/')==='57/57.9万/38万/720.6万/23' &&
                document.querySelector('.spaceUID').innerText.includes('200') && document.querySelector('.spaceFollow') &&
                $('spaceGroups').hidden && hasWorks(20) && !$('spaceTools').hidden");
            await Script(@"window.origPost=post;window.uidCopied='';
                post=(action,data)=>{if(action==='copyBiliUid')uidCopied=data.id;else origPost(action,data);};");
            await ClickUI(".spaceCopy");
            await Wait("UID copy only sends the numeric ID", "uidCopied==='200'");
            await Script("post=window.origPost");
            await Wait("saved marker and first row metadata fit the default window", @"document.querySelector('[data-key=cover1] .spaceSaved') &&
                document.querySelector('.spaceCaption .spaceLine').getBoundingClientRect().bottom<=$('spaceTools').getBoundingClientRect().top");
            await Snapshot("space-creator");
            await ClickUI("#spaceBack");
            await SpaceClick(".spacePerson strong");
            await Wait("name opens UP profile with submissions in place", @"hasWorks(20) && document.querySelector('.spaceCategories').innerText.includes('知识') &&
                $('spaceScroll').innerText.includes('07:35') && document.querySelector('.spaceCaption').innerText.includes('播放') &&
                Array.from($('spaceOrder').options,x=>x.text).join('/')==='最新发布/最早发布/最多播放'");
            await Script(@"window.spaceSortTo=value=>{$('spaceOrder').value=value;$('spaceOrder').dispatchEvent(new Event('change'));};
                window.keyUP=key=>$('spaceSearch').dispatchEvent(new KeyboardEvent('keydown',{key,bubbles:true,cancelable:true}));
                window.typeUP=value=>{const input=$('spaceSearch');input.focus({preventScroll:true});input.value=value;input.dispatchEvent(new Event('input'));};
                window.searchUP=value=>{typeUP(value);keyUP('Enter');};
                window.suggestions=()=>Array.from(document.querySelectorAll('.spaceSuggestion'),el=>el.textContent);
                window.suggestionsFit=()=>{
                  const box=$('spaceSearch').parentElement.getBoundingClientRect(), popup=$('spaceSuggestions').getBoundingClientRect();
                  return Math.abs(popup.left-box.left)<1 && Math.abs(popup.right-box.right)<1 &&
                    box.width>=Math.min(310,innerWidth/3) && popup.bottom<=$('spaceScroll').getBoundingClientRect().bottom &&
                    box.right<$('spaceOrder').getBoundingClientRect().left &&
                    document.querySelector('.spaceCategories').getBoundingClientRect().right<box.left;
                };
                window.nthTitle=(i=0)=>document.querySelectorAll('.spaceWorkTitle')[i]?.innerText || '';
                window.railTop=()=>{const v=$('spaceScroll'),lib=document.querySelector('.spaceLibrary');
                  return Math.round(lib.getBoundingClientRect().top-v.getBoundingClientRect().top+v.scrollTop+
                    lib.querySelector('.spacePublications').offsetHeight+1);};
                $('spaceScroll').scrollTop=railTop()");
            await Wait("header scrolled out while navigation, categories, filter and actions stay visible", @"$('spaceHeading').innerText==='漫游影像志' &&
                document.querySelector('.spaceStats').getBoundingClientRect().bottom<=$('spaceScroll').getBoundingClientRect().top &&
                ['.spaceCategories','#spaceSearch','#spaceOrder'].every(q=>{const y=document.querySelector(q).getBoundingClientRect().top-$('spaceScroll').getBoundingClientRect().top;
                  return y>=-1 && y<20;}) && document.elementFromPoint(35,innerHeight-22)?.closest('#spaceTools') && fitsSpace()");
            await Snapshot("space-uploads");
            await Script("$('spaceScroll').scrollTop=0");
            await CheckCoverSize("UP video");
            await ClickUI("[data-key=cover0]");
            await ClickUI("#spaceNext");
            await Wait("UP page 2 holds prior pick", "hasWorks(3) && nthTitle().endsWith('· 21') && $('spaceCount').innerText.includes('1')");
            await Wait("badges do not leak onto another page", "!document.querySelector('.spaceSaved')");
            await SpaceClick("[data-key=cover1]",true);
            await Wait("UP multi-select spans pages", "$('spaceCount').innerText.includes('2')");
            await ClickUI("#spaceSelected");
            await Wait("UP picks reach download review in display order", @"spaceResultsReady() &&
                model.catalog.items.length===3 && model.catalog.selected.size===3 && model.catalog.items[2].title==='投稿 121' && !model.catalog.warning");
            await ClickUI("#edit");
            await Wait("return to page 2 with both UP picks", @"space.visible && hasWorks(3) && $('spacePage').value==='2' &&
                $('spaceCount').innerText==='已选 2 项' && document.querySelector('[data-key=cover1]').ariaPressed==='true'");
            await ClickUI("#spaceNumbers button:first-child");
            await Wait("back to first UP page", "hasWorks(20) && nthTitle().endsWith('· 1')");
            await Script("$('spaceScroll').scrollTop=$('spaceScroll').scrollHeight;spaceSortTo('oldest')");
            await Wait("oldest first fills a page across the uneven server boundary", @"hasWorks(20) && nthTitle().endsWith('· 23') &&
                nthTitle(3).endsWith('· 20') && nthTitle(19).endsWith('· 4') && $('spaceOrder').value==='oldest' &&
                Math.abs($('spaceScroll').scrollTop-railTop())<=1 && $('spaceCount').innerText==='已选 2 项'");
            await ClickUI("#spaceNext");
            await Wait("oldest final page rechecks saved status", @"hasWorks(3) && nthTitle().endsWith('· 3') &&
                nthTitle(2).endsWith('· 1') && document.querySelector('[data-key=cover1] .spaceSaved')");
            await Script("spaceSortTo('popular')");
            await Wait("most viewed sort reaches beyond the first server page", "hasWorks(20) && nthTitle().endsWith('· 23') && $('spaceOrder').value==='popular'");
            await Script(@"document.dispatchEvent(new KeyboardEvent('keydown',{key:'f',ctrlKey:true,bubbles:true}));
                document.activeElement.dispatchEvent(new KeyboardEvent('keydown',{key:'a',ctrlKey:true,bubbles:true}))");
            await Wait("search keyboard shortcuts preserve page selection", "document.activeElement===$('spaceSearch') && $('spaceCount').innerText==='已选 2 项'");
            await Script(@"window.uploadReads=[];
                post=(action,data)=>{
                  if(action==='biliSpace' && data.kind==='uploads') {
                    uploadReads.push(data);
                    if(uploadReads.length===1) {window.pendingUpload=data;return;}
                  }
                  origPost(action,data);
                };
                $('spaceSearch').dispatchEvent(new CompositionEvent('compositionstart'));typeUP('wu')");
            await Wait("IME composition never searches unfinished input", "$('spaceSuggestions').hidden && !uploadReads.length");
            await Script(@"$('spaceSearch').value='无';$('spaceSearch').dispatchEvent(new CompositionEvent('compositionend'));
                typeUP('没有这条');typeUP('无限制')");
            await Wait("first-page matches appear before the second page returns", @"window.pendingUpload && suggestions().length===2 &&
                $('spaceSuggestions').querySelector('p') && suggestionsFit()");
            await Script("typeUP('相机');typeUP('无限制');origPost('biliSpace',pendingUpload)");
            await Wait("literal, ranked live suggestions include the exact match from the last page only once", @"
                suggestions().join('/')==='无限制/无限制出图，本地电脑能跑/视频导出无限制，画质如何？' &&
                $('spaceSearch').getAttribute('aria-expanded')==='true' && document.querySelectorAll('.spaceSuggestion mark').length===3 &&
                uploadReads.length===1 && uploadReads[0].page===2 && !uploadReads[0].keyword && hasWorks(20) && suggestionsFit()");
            await Snapshot("space-search");
            await Script("keyUP('ArrowDown');keyUP('ArrowDown')");
            await Wait("arrow selection follows the ranked results", "$('spaceSearch').getAttribute('aria-activedescendant')==='spaceSuggestion1'");
            await Script("keyUP('Enter')");
            await Wait("highlighted suggestion opens one download", @"spaceResultsReady() &&
                model.catalog.items.length===1 && model.catalog.items[0].title==='投稿 108'");
            await ClickUI("#edit");
            await Wait("download return preserves the draft, selection and cached titles", @"space.visible && hasWorks(20) &&
                $('spaceSearch').value==='无限制' && $('spaceSuggestions').hidden && $('spaceCount').innerText==='已选 2 项'");
            await Script("typeUP('无限制');keyUP('Escape')");
            await Wait("Escape dismisses the popup without clearing input", "$('spaceSuggestions').hidden && $('spaceSearch').value==='无限制'");
            await Script("keyUP('Enter')");
            await Wait("Enter filters all pages, highlights matches and excludes the description", @"hasWorks(3) && uploadReads.length===1 &&
                [0,1,2].map(nthTitle).join('/')==='无限制/无限制出图，本地电脑能跑/视频导出无限制，画质如何？' &&
                document.querySelectorAll('.spaceWorkTitle mark').length===3 && document.querySelector('.spaceCategory small').textContent==='23'");
            await ClickUI("#spaceEntire");
            await Wait("download all uses only literal matches in relevance order", @"spaceResultsReady() &&
                model.catalog.items.map(item=>item.title).join('/')==='投稿 121/投稿 108/投稿 104'");
            await ClickUI("#edit");
            await Wait("back to the cached result grid", "space.visible && hasWorks(3) && $('spaceSearch').value==='无限制'");
            await Script("typeUP('相机')");
            await Wait("typing again reuses both pages and breaks ties by views", "suggestions().length===3 && suggestions()[0].endsWith('· 23') && uploadReads.length===1");
            await SpaceClick("#spaceSuggestion0");
            await Wait("clicking a live match opens its download", @"spaceResultsReady() &&
                model.catalog.items.length===1 && model.catalog.items[0].title==='投稿 122'");
            await ClickUI("#edit");
            await Wait("mouse selection returns to the original grid", "space.visible && hasWorks(3) && $('spaceSearch').value==='相机'");
            await Script("post=window.origPost");
            await Script("searchUP('相机')");
            await Wait("search all this creator's submissions with active sort", @"hasWorks(3) && nthTitle().endsWith('· 23') &&
                [...document.querySelectorAll('.spaceWorkTitle')].every(n=>n.innerText.includes('相机')) && $('spaceSelected').disabled");
            await ClickUI("[data-key=category2]");
            await Wait("category combines with sort and keyword", "hasWorks(1) && nthTitle().endsWith('· 23') && $('spaceSearch').value==='相机'");
            await Snapshot("space-filter");
            await Script("window.previousSpaceCatalog=model.catalog.id");
            await SpaceClick("[data-key=title0]");
            await Wait("filtered submission title opens just this work", @"spaceResultsReady() &&
                model.catalog.id!==previousSpaceCatalog && model.catalog.items.length===1 && model.catalog.items[0].title==='投稿 122'");
            await ClickUI("#edit");
            await Wait("return to the exact filtered set", "space.visible && hasWorks(1) && $('spaceSearch').value==='相机' && $('spaceOrder').value==='popular'");
            await Script("searchUP('没有这样的投稿')");
            await Wait("empty search retains controls", "hasWorks(0) && $('spaceSearch') && $('spaceScroll').innerText.includes('没有找到')");
            await Script("searchUP('')");
            await Wait("clearing search preserves category", "hasWorks(3) && document.querySelector('.spaceCategory[aria-pressed=true]').innerText.includes('生活')");
            uploadsLimited=true;
            await Script("searchUP('相机')");
            await Wait("repeated search runs offline in the cached category", "hasWorks(1) && nthTitle().endsWith('· 23')");
            await ClickUI("#spaceRefresh");
            await Wait("a rate-limited gallery keeps profile, tabs, and query", @"$('spaceScroll').innerText.includes('暂时限制') &&
                document.querySelector('.spaceUID') && $('spaceSearch').value==='相机' && $('spaceOrder').value==='popular' &&
                document.querySelector('[data-key=category2]').ariaPressed==='true' && !privateLeak");
            uploadsLimited=false;
            await ClickUI(".spaceMessage button");
            await Wait("retry recovers the filtered list", @"hasWorks(1) && nthTitle().endsWith('· 23') && $('spaceOrder').value==='popular' &&
                $('spaceSearch').value==='相机' && document.querySelector('[data-key=category2]').ariaPressed==='true'");
            await Script("searchUP('')");
            await Wait("all works in this category restored", "hasWorks(3) && $('spaceSelected').disabled");
            await ClickUI("#spaceEntire");
            await Wait("download all stays inside the selected category and sort", @"spaceResultsReady() &&
                model.catalog.items.map(item=>item.title).join('/')==='投稿 122/投稿 121/投稿 120' && model.catalog.selected.size===3");
            await ClickUI("#edit");
            await Wait("back to the category after download review", "space.visible && hasWorks(3) && $('spaceOrder').value==='popular'");
            await ClickUI("[data-key=cover0]");
            await ClickUI("#spaceManager");
            await Wait("library can visit download manager", "!space.visible && model.view==='transfers'");
            await ClickUI("#backHome");
            await Wait("manager returns to active category", "space.visible && hasWorks(3) && $('spaceOrder').value==='popular' && !$('spaceSelected').disabled");
            await ClickUI("#spaceBack");
            await ClickUI("#spaceBack");
            await Wait("back stack returns to my space", "$('spaceHeading').innerText==='我的个人空间' && document.querySelector('.spaceStats')");
            await Script("saveOption('theme','light')");
            await Snapshot("space-light");
            await ClickUI("[data-key=recent]");
            await Wait("recent visits are deduplicated by UID", "document.querySelectorAll('.spacePerson').length===1 && $('spaceScroll').innerText.includes('漫游影像志')");
            await Snapshot("space-recent");
            uploadCount=219;
            await ClickUI(".spacePerson");
            await Wait("recent creator opens in the light theme", @"hasWorks(20) && $('spaceScroll').scrollTop===0 &&
                document.querySelector('.spaceStat[data-key=uploadCount] strong').textContent==='219' &&
                Array.from($('spaceNumbers').querySelectorAll('button'),el=>el.innerText).join('/')==='1/2/3/11'");
            await Wait("a saved badge also appears in light mode", "document.querySelector('[data-key=cover1] .spaceSaved')");
            await web.CoreWebView2.CallDevToolsProtocolMethodAsync("Input.dispatchMouseEvent", "{\"type\":\"mouseMoved\",\"x\":1,\"y\":1}");
            await Snapshot("space-light-creator");
            await Script(@"window.jumpUP=n=>{const p=$('spacePage');p.focus();p.value=String(n);
                p.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true}));};jumpUP(6)");
            await Wait("jump to the middle of the creator's posts", @"hasWorks(20) && nthTitle().endsWith('· 101') &&
                $('spacePage').value==='6' && $('spaceNumbers').querySelector('[aria-current=page]').textContent==='6' &&
                $('spaceNumbers').textContent.includes('…') && $('spaceJump').getBoundingClientRect().left>$('spaceNext').getBoundingClientRect().right");
            await ClickUI("[data-key=cover0]");
            await SpaceClick("[data-key=cover2]",true);
            await Snapshot("space-light-uploads");
            await ClickUI("#spaceNumbers button:last-child");
            await Wait("last page of 219 uploads", "hasWorks(19) && nthTitle(18).endsWith('· 219') && $('spaceNext').disabled");
            await Script("spaceSortTo('oldest')");
            await Wait("oldest of 219 uploads", "hasWorks(20) && nthTitle().endsWith('· 219') && nthTitle(19).endsWith('· 200')");
            await Script("jumpUP(6)");
            await Wait("middle page in reverse order preserves both picks", @"hasWorks(20) && nthTitle().endsWith('· 119') &&
                nthTitle(19).endsWith('· 100') && document.querySelectorAll('.spaceCover[aria-pressed=true]').length===2");
            await Script("jumpUP(11)");
            await Wait("oldest ordering reaches newest upload exactly once", @"hasWorks(19) && nthTitle().endsWith('· 19') &&
                nthTitle(18).endsWith('· 1') && document.querySelector('[data-key=cover17] .spaceSaved')");
            await ClickUI("[data-key=category1]");
            await Wait("changing categories resets page, choices and reverse cache", @"hasWorks(20) && nthTitle().endsWith('· 216') &&
                $('spacePage').value==='1' && $('spaceSelected').disabled");
            await Script("spaceSortTo('latest')");
            await Wait("newest first within category", "hasWorks(20) && nthTitle().endsWith('· 1')");
            await ClickUI("[data-key=category0]");
            await Wait("all posts available after switching back", "hasWorks(20) && document.querySelector('[data-key=category0]').ariaPressed==='true'");
            await Script("$('spaceScroll').scrollTop=0");
            var normal=Size;
            Size=MinimumSize;
            await Wait("small UP space has no horizontal overflow", "hasWorks(20) && $('spaceOrder').getBoundingClientRect().right<=innerWidth");
            await Snapshot("space-small-creator");
            await Script("$('spaceScroll').scrollTop=railTop()");
            await Wait("small pinned search fits beside category tabs", "fitsSpace() && $('spaceHeading').innerText==='漫游影像志' && $('spaceSearch').getBoundingClientRect().top>0");
            await Snapshot("space-small-uploads");
            await Script("typeUP('相机')");
            await Wait("ten live matches fit the small light window after all eleven pages arrive", @"
                suggestions().length===10 && !$('spaceSuggestions').querySelector('p') && fitsSpace() && suggestionsFit() &&
                $('spaceSuggestions').getBoundingClientRect().bottom<=$('spaceTools').getBoundingClientRect().top &&
                $('spaceSuggestions').getBoundingClientRect().left>=0");
            await Snapshot("space-small-search");
            await Script("keyUP('Enter')");
            await Wait("a cached multi-page query uses its own total", @"hasWorks(20) && $('spacePageCount').innerText.includes('2') &&
                document.querySelector('.spacePublications span').textContent==='27' && nthTitle().endsWith('· 7')");
            await ClickUI("#spaceNext");
            await Wait("page two contains all remaining matching titles", "hasWorks(7) && nthTitle(6).endsWith('· 215')");
            await Script("typeUP('')");
            await Wait("clearing restores unfiltered paging", "hasWorks(20) && $('spacePageCount').innerText.includes('11')");
            await Script("jumpUP(11)");
            await Wait("narrow window uses page entry instead of overflowing", @"hasWorks(19) && $('spacePage').value==='11' &&
                !$('spaceNumbers').getClientRects().length && $('spacePage').getClientRects().length");
            uploadCount=23;
            Size=normal;
            await ClickUI("#spaceBack");
            await ClickUI("#spaceBack");
            await ClickUI("[data-key=favorites]");
            await Wait("light favorite list", "hasWorks(20)");
            await CheckCoverSize("favorite");
            await ClickUI("[data-key=cover0]");
            await Snapshot("space-light-favorites");
            var big=Size;
            Size=MinimumSize;
            await Task.Delay(350);
            await Wait("smallest window has no clipped tools", "fitsSpace()");
            await Snapshot("space-small");
            await ClickUI("#spaceBack");
            await Wait("smallest window profile", "fitsSpace() && $('spaceScroll').scrollHeight<=$('spaceScroll').clientHeight+1");
            await Snapshot("space-small-profile");
            Size=big;
            spaceLimited=true;
            await ClickUI("[data-key=history]");
            await Wait("site limits show a retry without raw details", "$('spaceScroll').innerText.includes('暂时限制') && !privateLeak");
            spaceLimited=false;
            await ClickUI(".spaceMessage button");
            await Wait("retry recovers", "hasWorks(6)");
            await ClickUI("#spaceBack");
            fixtureLogin=false;
            await ClickUI("[data-key=later]");
            await Wait("expiry closes private pages, wipes avatar and keeps the draft", @"!space.visible && editing() && model.biliAccess==='guest' && !privateLeak &&
                !$('accountFace').querySelector('img') && !$('spaceScroll').innerHTML && $('links').value==='https://example.test/my-draft' &&
                !localStorage.getItem('biliRecentCreators')");
            fixtureLogin=true;
            await Script("syncBiliSession()");
            await Wait("new verified session", "model.biliAccess==='login' && !privateLeak");
            await ClickUI("#account");
            await Wait("personal space ready after sign in", "document.querySelector('.spaceStats')");
            await ClickUI("[data-key=following]");
            await Wait("following list ready after sign in", "document.querySelector('.spacePerson')");
            await ClickUI(".spacePerson");
            await Wait("a new visit is saved under this account only", @"hasWorks(20) &&
                JSON.parse(localStorage.getItem('biliRecentCreators')).owner==='100' && !localStorage.getItem('biliRecentCreators').includes('test-private')");
            await ClickUI("#spaceBack");
            await ClickUI("#spaceBack");
            await ClickUI("#spaceBack");
            if (File.ReadAllText(Path.Combine(Program.Profile,ProfilePaths.StartupTheme))!="light")
                throw new Exception("Theme mirror was not saved");
            CheckStartupFrames();
        }

        private void CheckStartupFrames()
        {
            foreach (bool dark in new[] {true,false})
            using (var bmp=new Bitmap(1024,672))
            using (var g=Graphics.FromImage(bmp))
            {
                Color bg=StartupScreen.Surface(dark);
                int previous=-1;
                foreach(int t in new[] {0,100,300,520})
                {
                    loading.Render(g,bmp.Size,dark,t);
                    int marked=0;
                    for(int y=0;y<bmp.Height;y+=2)
                    for(int x=0;x<bmp.Width;x+=2)
                    {
                        var pixel=bmp.GetPixel(x,y);
                        if (pixel.ToArgb()==bg.ToArgb()) continue;
                        if (Math.Abs(x-bmp.Width/2)>48 || Math.Abs(y-bmp.Height/2)>48)
                            throw new Exception("Unexpected splash decoration");
                        if (pixel.R>pixel.G+35) marked++;
                    }
                    if ((t==0 && marked!=0) || (t>=300 && marked<500) || marked<previous-20)
                        throw new Exception("Incorrect original icon or animation");
                    previous=marked;
                }
                bmp.Save(Path.Combine(Program.Profile,"startup-"+(dark?"dark":"light")+".png"),System.Drawing.Imaging.ImageFormat.Png);
            }
            Log("OK  startup uses the original red YQ mark alone, centered on both theme surfaces");
        }
    }
}
#endif
