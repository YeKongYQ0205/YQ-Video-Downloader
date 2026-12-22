'use strict';

// Each picture needs a nonempty key and at least one trusted address at
// transfer time. Reject impossible array sizes before walking page data.
const douyinGalleryBytes=2*1024*1024-256;
const douyinKeyCapacity=Math.floor(douyinGalleryBytes/'{"key":"x","urls":["https://a.byteimg.com/x"]},'.length);

// 只读已渲染的作品，不写网页、不监听网络，也不取浏览器凭证。
function readDouyinPage(expected,download) {
  const site='https://www.douyin.com';
  if (location.origin!==site) return {state:'changed'};
  const here=new URL(location.href);
  const path=here.pathname.match(/^\/(?:share\/)?(video|note)\/([1-9]\d{0,19})\/?$/);
  const linked=path?.[2],direct=here.pathname.startsWith('/share/')?undefined:linked;
  const modal=here.searchParams.get('modal_id');
  const route=modal||linked;
  if (here.searchParams.getAll('modal_id').some(value=>value!==modal) ||
      linked && modal!==null && linked!==modal || expected && route && expected!==route) return {state:'changed'};
  if (/^\/(?:(?:share|follow|root)\/)?live(?:\/|$)/.test(here.pathname)) return {state:'unavailable'};
  const validID=id=>typeof id==='string' && /^[1-9]\d{0,19}$/.test(id);
  const fixed=(n,max)=>{
    if (typeof n==='string' && /^\d{1,16}$/.test(n)) n=Number(n);
    return Number.isSafeInteger(n) && n>0 && n<=max ? n : 0;
  };
  const key=x=>typeof x==='string' && /^[\w.-]{1,256}$/.test(x) ? x : '';
  const list=(...values)=>values.find(a=>Array.isArray(a) && a.length)||[];
  // Player state can use booleans, numbers or their string forms. Missing
  // fields are common on ordinary playable videos and are distinct from a denial.
  const off=v=>v===false || v===0 || v==='0' || v==='false';
  const flagged=(...values)=>values.some(v=>!!v && !off(v));
  const protectedMedia=obj=>obj && (flagged(obj.isDrm,obj.isDRM,obj.is_drm,obj.isEncrypted,obj.is_encrypted) ||
    obj.drmType>0 || obj.drm_type>0 || !!obj.playerAccessKey || !!obj.player_access_key ||
    obj.encrypt===1 || obj.encrypt==='1' || obj.encrypt===true);
  // The site's download menu is independent of the current work's viewing
  // permissions. Only read the player's media and the displayed gallery.
  const cannotPlay=obj=>obj && ([obj.canPlay,obj.can_play,obj.allowPlay,obj.allow_play].some(off) ||
    flagged(obj.isPrivate,obj.is_private,obj.isPaid,obj.is_paid));
  const valid=(s,cover=false)=>{
    if (typeof s!=='string'||s.length>8192||/[\s\\]/.test(s)) return '';
    try {
      const u=new URL(s);
      if (u.protocol!=='https:' || u.username || u.password || u.port || u.hash || u.pathname==='/') return '';
      const ok=cover ? /\.(?:douyinpic\.com|douyinpic\.cn|byteimg\.com)$/.test(u.hostname) :
        /\.douyinvod\.(?:com|cn)$/.test(u.hostname);
      return ok ? u.href : '';
    } catch {return '';}
  };
  const linkGroup=value=>Array.isArray(value)?value:
    (typeof value==='string' && value || value?.url || value?.src)?[value]:[];
  const linksOf=a=>list(linkGroup(a?.urlList),linkGroup(a?.url_list),linkGroup(a));
  const sources=(a,photo=false,uri='')=>{
    const out=[];
    // Only images can retry the alternate spelling on this same address
    // object. Keep video track selection and its scan bound unchanged.
    const groups=photo?[linkGroup(a?.urlList),linkGroup(a?.url_list)].filter(g=>g.length):[];
    if (!groups.length) groups.push(linksOf(a));
    for (const group of groups) {
      // A page can provide a very long sparse array for a single image.
      const end=Math.min(group.length,photo?256:12);
      for (let i=0;i<end;i++) {
        const item=group[i];
        if (photo && typeof item==='object' && (restriction(item) || uri && item?.uri && item.uri!==uri)) continue;
        const url=valid(item?.src || item?.url || item,photo) || (photo && item?.src && valid(item.url,true));
        if (url && !out.includes(url)) out.push(url);
        if (out.length>=3) break;
      }
      if (out.length) break;
    }
    return out;
  };
  // 推荐流会同时保留上一条和下一条。先按可见面积定位播放器，只读当前节点的上级组件。
  const players=[],photos=[];
  function visible(v) {
    const box=v.getBoundingClientRect();
    const area=Math.max(0,Math.min(innerWidth,box.right)-Math.max(0,box.left))*
      Math.max(0,Math.min(innerHeight,box.bottom)-Math.max(0,box.top));
    if (area<4096) return 0;
    const css=getComputedStyle(v);
    return css.display==='none' || css.visibility==='hidden' || css.opacity==='0'?0:area;
  }
  const workID=info=>info?.awemeId||info?.aweme_id;
  const address=r=>linksOf(r?.playAddr).length?r.playAddr:r?.play_addr;
  const formatOf=r=>String(r?.videoFormat||r?.video_format||r?.format||'mp4').toLowerCase();
  const restricted=r=>[r,r?.playAddr,r?.play_addr].some(x=>protectedMedia(x) || cannotPlay(x) || flagged(x?.isPreview,x?.is_preview));
  const renditionsOf=video=>list(video?.bitRateList,video?.bit_rate);
  const audioOf=video=>list(video?.bitRateAudioList,video?.bit_rate_audio_list);
  const plainVideo=video=>!renditionsOf(video).length && !audioOf(video).length &&
    !video?.audioFileId && !video?.audio_file_id && !linksOf(address(video)).length && formatOf(video)==='mp4';
  function restriction(info) {
    if (!info) return '';
    const video=info.video;
    if (flagged(info.isAds,info.is_ads,info.isDelete,info.is_delete,info.status?.isDelete,info.status?.is_delete)) return 'unavailable';
    if ([info,info.status,info.videoControl,info.video_control,video].some(cannotPlay)) return 'denied';
    if (protectedMedia(info)||protectedMedia(video)||protectedMedia(info.status)) return 'protected';
    if (flagged(info.isPreview,info.is_preview,video?.isPreview,video?.is_preview,info.isTrySee,info.is_try_see,
        info.isTrial,info.is_trial,info.entertainmentPreviewConfig?.isPreview,info.entertainment_preview_config?.is_preview)) return 'preview';
    return '';
  }
  // A gallery can be repeated on the container and each slide. Check every
  // distinct list on the current work's path once, even on a partial layer.
  const checkedImages=new Set();
  function imageRestriction(parts) {
    if (!parts.length || checkedImages.has(parts)) return '';
    if (parts.length>douyinKeyCapacity) return 'unavailable';
    for (const img of parts) {
      const state=restriction(img) || restriction(img?.displayImage) || restriction(img?.display_image);
      if (state) return state;
    }
    checkedImages.add(parts);
    return '';
  }
  // A slide can expose one image or a window into the full list. Choose an
  // intact longest list, never stitch addresses together across layers.
  function galleryOf(lists) {
    let count=0,chosen;
    for (const parts of lists.keys()) count=Math.max(count,parts.length);
    const order=[];
    for (const [parts,info] of lists) {
      if (parts.length!==count) continue;
      const images=[];
      let stored=0,minimum=0;
      for (const [i,img] of parts.entries()) {
        const views=[img?.displayImage,img?.display_image].filter(Boolean);
        const display=views.find(x=>linksOf(x).length);
        const ref=img?.uri||display?.uri||views.find(x=>x.uri)?.uri;
        const uri=typeof ref==='string' && /^[\w./-]{1,512}$/.test(ref)?ref:'';
        // Even a layer missing some addresses may specify the order. Compare
        // explicit identities only, as resized versions can have other paths.
        if (uri && order[i] && uri!==order[i]) return {state:'changed'};
        order[i] ||= uri;
        if (chosen || images.length!==i || !display && views.some(x=>x.uri && x.uri!==img?.uri)) continue;
        let urls=sources(display||img,true,uri);
        if (!urls.length && display && uri && (display.uri||img?.uri)===uri) {
          // Only another display field for this exact image can replace a
          // nonempty invalid display list. Never borrow the raw image URLs.
          const alternate=views.find(x=>x!==display && x.uri===uri);
          if (alternate) urls=sources(alternate,true,uri);
        }
        if (!urls.length) continue;
        const key=uri||new URL(urls[0]).pathname.split('~')[0];
        // Do not keep an unbounded copy of a page's redundant long links.
        // Preserve the first slide's links for choosing an explicit cover.
        if (i && !download) urls=[];
        if (download) {
          const shortest=urls.reduce((a,b)=>a.length<=b.length?a:b);
          minimum+=shortest.length+key.length;
          if (minimum>douyinGalleryBytes) break;
          if (stored>3*douyinGalleryBytes) urls=[shortest];
          for (const link of urls) stored+=link.length;
        }
        images.push({key,urls});
      }
      if (images.length===count) chosen={info,images};
    }
    return chosen||{state:'unavailable'};
  }
  function currentInfo(node,photo=false) {
    // A player may hold an empty video object while another component has
    // its manifest or access state. Check all work identities on this path
    // before permitting a native source, never a sibling or global store.
    const seen=new Set(),lists=new Map(),layers=new Set();
    let partial,declared,blocked='',imageBlock='';
    for (let el=node;el;el=el.parentElement) {
      const handle=Object.keys(el).find(k=>k.startsWith('__reactFiber$'));
      if (!handle) continue;
      let item=el[handle];
      for (let i=0;item && i<32;i++,item=item.return) {
        if (seen.has(item)) continue;
        seen.add(item);
        const props=item.memoizedProps;
        if (!props) continue;
        for (const current of [props.awemeInfo,props.aweme,props.videoDetail,props.awemeDetail]) {
          if (!workID(current)) continue;
          if (partial && workID(current)!==workID(partial) ||
              current.awemeId && current.aweme_id && current.awemeId!==current.aweme_id)
            return {info:partial||current,blocked:'changed',lists:lists.size?lists:null};
          if (layers.has(current)) continue;
          layers.add(current);
          blocked ||= restriction(current);
          imageBlock ||= restriction(current.imagePostInfo) || restriction(current.image_post_info);
          for (const parts of [current.images,current.imagePostInfo?.images,current.image_post_info?.images,current.imageList]) {
            if (!Array.isArray(parts) || !parts.length || lists.has(parts)) continue;
            lists.set(parts,current);
            imageBlock ||= imageRestriction(parts);
          }
          if (!partial || !partial.video && current.video) partial=current;
          if (!lists.size && !declared && current.video && (!plainVideo(current.video) || restricted(current.video)))
            declared=current;
        }
      }
    }
    const info=declared||partial;
    if (lists.size && (photo || !declared || path?.[1]==='note')) return {info,blocked:blocked||imageBlock,lists,layers};
    return {info,blocked};
  }
  // A visible player behind a login or permission mask is not an authorization.
  function notice(text,overlay) {
    // The navigation and comment panel can contain "验证码登录" and "请先登录"
    // before the player is ready. Only a visible mask or an explicit playback
    // or verification requirement should stop the reader at this point.
    if (/安全验证|请完成.{0,8}验证|验证后继续/.test(text) ||
        /(?:请先登录|(?:登录|验证)后[，,\s]*(?:可(?:以)?|即可|才能|方可|才可(?:以)?)?(?:继续)?)(?:观看|播放|查看(?:完整)?(?:作品|图文|图片|内容|视频))/.test(text) ||
        overlay && /请输入.{0,4}验证码|(?:^|\n)\s*(?:验证码|请先登录|登录后继续)[。！]?\s*(?:$|\n)/.test(text) ||
        overlay?.matches?.('[data-e2e="verify-dialog"],[data-e2e="login-modal"]') && /验证码/.test(text)) return 'verify';
    // Ignore only a complete download notice. A second clause can still
    // restrict viewing, even in the same dialog.
    const downloadOnly=/^(?:您|你)?(?:[此本该]?(?:图文|作品|视频|图片))?(?:暂时?)?(?:不允许|不支持|禁止|无法|不可|不能)(?:下载|保存)(?:[此本该]?(?:图文|作品|视频|图片))?(?:到相册|到本地)?$/;
    const access=text.replace(/作者设置了权限[，,:：\s]*([^。！!，,；;\r\n]*)/g,
      (whole,reason)=>downloadOnly.test(reason.trim())?'':whole);
    if (/仅自己可见|(?:无权限?|没有权限|禁止|不允许|不可)(?:观看|查看)(?!评论)|作者设置了权限|私密作品|付费(?:后)?(?:观看|查看)/.test(access)) return 'denied';
    if (/作品已删除|视频已删除|作品不存在|视频不存在|暂时无法观看|作品已下架|该内容暂时无法查看/.test(text) ||
        /(?:^|[，,。！!；;\n])\s*无法观看\s*(?=$|[。！!，,；;\n])/.test(access)) return 'unavailable';
    return '';
  }
  const gates=document.querySelectorAll('[role="dialog"],[data-e2e="verify-dialog"],[data-e2e="login-modal"],[data-e2e="video-player"] [role="alert"],[class*="player-mask"]');
  for (const gate of gates) {
    if (!visible(gate)) continue;
    const text=(gate.innerText||'').slice(0,600);
    const state=notice(text,gate);
    if (state) return {state};
  }
  for (const v of document.querySelectorAll('video')) {
    const area=visible(v);
    if (area && !v.closest?.('[aria-hidden="true"]')) players.push({v,area,...currentInfo(v)});
  }
  players.sort((a,b)=>Number(a.v.paused)-Number(b.v.paused) || b.area-a.area);
  // A detail view can keep a playing recommendation next to a paused work.
  // On a feed without a route keep selecting the active item, never a preload.
  const matching=route?players.filter(({info})=>workID(info)===route):[];
  const primary=matching[0]||players[0];
  for (const img of document.querySelectorAll('img,[data-e2e="image-player"],[data-e2e="image-container"]')) {
    const area=visible(img);
    if (!area || img.closest?.('[aria-hidden="true"]') || !route && area<Math.max(16000,innerWidth*innerHeight*.09)) continue;
    const item=currentInfo(img,true);
    if (!item.lists || route && workID(item.info)!==route) continue;
    photos.push({v:img,area,...item});
  }
  photos.sort((a,b)=>b.area-a.area);
  const photo=photos[0];
  const isPhoto=photo && (route || photo.area>(primary?.area||0));
  const selected=isPhoto?photo:primary;
  const player=selected?.v;
  if (!player) {
    const text=(document.body?.innerText||'').slice(0,2500);
    return {state:notice(text)||'loading'};
  }
  if (player.mediaKeys || player.closest?.('[data-protected="true"],[data-protected="1"],[data-drm="true"],[data-drm="1"]')) return {state:'protected'};
  if (player.closest?.('[data-allow-play="false"],[data-allow-play="0"],[data-can-play="false"],[data-can-play="0"]') ||
      player.closest?.('[data-private="true"],[data-private="1"],[data-paid="true"],[data-paid="1"]')) return {state:'denied'};
  // 普通视频可能使用 blob:，它本身没有可下载的完整内容。
  // 从当前播放器持有的作品对象读取播放清单，避免在全页搜索时匹配到预加载数据。
  const {blocked,lists}=selected;
  const id=selected.info?workID(selected.info):direct;
  if (!validID(id)) return {state:'loading'};
  if (expected && expected!==id || route && id!==route) return {state:'changed'};
  if (blocked) return {state:blocked};
  const gallery=lists && galleryOf(lists);
  if (gallery?.state) return {state:gallery.state};
  const info=gallery?.info||selected.info;
  const video=info?.video;
  // The list owner can lack fields shown on another slide or detail layer.
  // Only fill missing metadata from this same checked work, never media URLs.
  let caption='',cover='',author='',published;
  const thumbnail=urls=>urls.find(u=>u.length<=2048)||urls[0]||'';
  for (const layer of gallery?new Set([info,...selected.layers]):[info]) {
    if (!caption && typeof layer?.desc==='string' && layer.desc.trim()) caption=layer.desc;
    cover ||= thumbnail(sources(layer?.video?.cover,true));
    if (download) continue;
    const name=layer?.author?.nickname,stamp=layer?.createTime??layer?.create_time;
    if (!author && typeof name==='string' && name.trim()) author=name.slice(0,120);
    if (!published && (Number.isSafeInteger(stamp) || typeof stamp==='string' && /^\d{10,13}$/.test(stamp)))
      published=Number(stamp);
  }
  const metadata={state:'ok',id,title:(caption||document.title.replace(/\s*[-_]\s*抖音\s*$/,'')).slice(0,240),cover};
  if (!download) {
    metadata.caption=caption.length<=(gallery?douyinGalleryBytes:65536)?caption:'';
    if (author) metadata.author=author;
    if (published) metadata.published=published;
  }
  if (gallery) {
    if (!metadata.cover) metadata.cover=thumbnail(gallery.images[0].urls);
    const images=download?gallery.images:gallery.images.map(({key})=>({key}));
    return {...metadata,kind:'note',imageCount:images.length,images};
  }
  if (flagged(info?.isImage) || info?.awemeType===68 || info?.aweme_type===68 || path?.[1]==='note') return {state:'unavailable'};
  const tracks=[];
  const audio=audioOf(video),renditions=renditionsOf(video);
  // A modal can sit over other visible videos. Its URL alone does not
  // identify a player; require a single matching work on the player itself.
  const detail=(modal?matching.length===1:direct && players.length===1) && !player.error &&
    player.closest('[data-e2e="video-detail"],[data-e2e="player-container"],[data-e2e="video-player"]');
  const selectedSource=detail && valid(player.currentSrc);
  const loadedSize=player.readyState>=1 && fixed(player.videoWidth,16384) && fixed(player.videoHeight,16384);
  let locked=false;
  function add(r,root=false,codecSource=r) {
    if (!r || tracks.length>=48) return;
    if (restricted(r)) {locked=true;return;}
    const format=formatOf(r);
    const split=format==='dash' || !!r.audioFileId || !!r.audio_file_id;
    if (!split && format!=='mp4') return;
    // The web player may keep rendition attributes on play_addr. Do not
    // take size, identity or dimensions from a different address field.
    const addr=address(r);
    const dimensions=r.width==null && r.height==null?addr:r;
    let width=fixed(dimensions?.width,16384),height=fixed(dimensions?.height,16384);
    const urls=sources(addr);
    if ((!width || !height) && loadedSize && !split && selectedSource && urls.includes(selectedSource)) {
      width=player.videoWidth;height=player.videoHeight;
    }
    if (!width || !height || !urls.length) return;
    const label=String(codecSource.codecType||codecSource.codec_type||codecSource.videoCodec||codecSource.codec||'').toLowerCase();
    const av1=codecSource.isAv1??codecSource.is_av1, h265=codecSource.isH265??codecSource.is_h265;
    const codec=/^(av01|av1)/.test(label) || av1===1 || av1===true ? 'av1' :
      /^(hevc|hvc1|hev1|h265)/.test(label) || h265===1 || h265===true ? 'h265' :
      /^(avc|h264)/.test(label) || h265===0 || h265===false ? 'h264' : 'unknown';
    const track={width,height,split,codec,needAudio:split || audio.length>0 || r.audioChannels>0,
      size:fixed(r.dataSize || r.data_size || r.playAddrSize || addr?.dataSize || addr?.data_size,32*2**30),
      bitrate:fixed(r.bitRate || r.bit_rate,1e9)};
    if (download) {
      track.urls=urls;
      track.fileID=key((root?r.playAddrFileHash:r.fileId||r.file_id) || addr?.fileHash || addr?.file_hash);
    }
    if (split) {
      const pair=key(r.audioFileId||r.audio_file_id);
      const a=pair && audio.find(a=>key(a?.fileId||a?.file_id)===pair);
      if (!a || restricted(a)) return;
      const directAudio=sources(a);
      const links=directAudio.length?directAudio:sources(address(a));
      if (!links.length) return;
      track.audio={size:fixed(a.size||a.dataSize,32*2**30),fileID:pair};
      if (download) track.audio.urls=links;
    }
    tracks.push(track);
  }
  for (const r of renditions.slice(0,48)) add(r);
  if (!tracks.length && video && !locked) add(video,true);
  // Some detail pages supply only a title and a native video source. A
  // declared track, DASH pair or restricted source must never be replaced.
  if (!tracks.length && !locked && plainVideo(video) && selectedSource) {
    // A background WebView can choose a source before decoding the first frame.
    // Use the work's declared dimensions in that case, never its CSS box.
    const width=loadedSize?player.videoWidth:fixed(video?.width,16384);
    const height=loadedSize?player.videoHeight:fixed(video?.height,16384);
    // Keep only an applicable codec hint. A byte count or resume ID from
    // another rendition must not be attached to a native source.
    const matches=video && (!video.width || fixed(video.width,16384)===width) &&
      (!video.height || fixed(video.height,16384)===height);
    add({width,height,playAddr:selectedSource,audioChannels:video?.audioChannels},false,matches?video:{});
  }
  if (!tracks.length) return {state:locked?'protected':'loading'};
  const duration=fixed(video?.duration,36e8)||fixed(Math.round(player.duration*1000),36e8);
  return {...metadata,kind:'video',duration,tracks};
}

// 主页面的返回值不可信，只向本地转发规定字段。检索时再次剔除所有播放地址。
function douyinSummary(raw,id,download) {
  const state=raw?.state;
  if (state!=='ok') return {state:['preview','protected','denied','verify','unavailable','changed'].includes(state)?state:'loading'};
  if (raw.id!==id) return {state:'changed'};
  const num=(n,max)=>Number.isSafeInteger(n) && n>=0 && n<=max ? n : 0;
  const key=s=>typeof s==='string' && /^[\w.-]{1,256}$/.test(s) ? s : '';
  const url=(s,cover=false)=>{
    if (typeof s!=='string' || s.length>8192 || /[\s\\]/.test(s)) return '';
    try {
      const u=new URL(s);
      if (u.protocol!=='https:' || u.port || u.username || u.password || u.hash) return '';
      const domain=cover ? /\.(?:douyinpic\.com|douyinpic\.cn|byteimg\.com)$/ : /\.douyinvod\.(?:com|cn)$/;
      return domain.test(u.hostname) ? u.href : '';
    } catch {return '';}
  };
  const part=x=>{
    const item={size:num(x?.size,32*2**30)};
    if (download) {
      item.fileID=key(x?.fileID);
      item.urls=(Array.isArray(x?.urls)?x.urls:[]).slice(0,3).map(s=>url(s)).filter(Boolean);
    }
    return item;
  };
  const result={state:'ok',id,title:typeof raw.title==='string'?raw.title.slice(0,240):'',
    cover:url(raw.cover,true),duration:num(raw.duration,36e8),tracks:[]};
  // JavaScriptSerializer emits six-byte Unicode escapes for these characters.
  // Count those bytes without changing the actual media URLs.
  const encoder=new TextEncoder();
  const length=(data=result)=>encoder.encode(JSON.stringify(data).replace(/[&<>'\u0085\u2028\u2029]/g,'\\u0000')).length;
  if (!download) {
    if (typeof raw.caption==='string' && raw.caption.length<=(raw.kind==='note'?douyinGalleryBytes:65536)) result.caption=raw.caption;
    if (typeof raw.author==='string') result.author=raw.author.slice(0,120);
    const stamp=num(raw.published,253402300799999);
    if (stamp) result.published=stamp;
  }
  if (raw.kind==='note') {
    if (!Array.isArray(raw.images) || !raw.images.length || raw.images.length!==num(raw.imageCount,douyinKeyCapacity)) return {state:'unavailable'};
    result.kind='note';result.imageCount=raw.images.length;result.images=[];
    for (const image of raw.images) {
      if (typeof image?.key!=='string' || !image.key.length || image.key.length>1024) return {state:'unavailable'};
      const entry={key:image.key};
      if (download) {
        entry.urls=(Array.isArray(image.urls)?image.urls:[]).slice(0,3).map(s=>url(s,true)).filter(Boolean);
        if (!entry.urls.length) return {state:'unavailable'};
      }
      result.images.push(entry);
    }
    if (!download) {
      if (length()>douyinGalleryBytes) delete result.caption;
    } else if (length()>512*1024-256) {
      // Keep primary URLs in order. If even those won't fit, choose the
      // shortest trusted address for each position of this same image list.
      const primary=result.images.map(({key,urls})=>({key,urls:[urls[0]]}));
      if (length({...result,images:primary})<=douyinGalleryBytes) result.images=primary;
      else for (const image of result.images) {
        image.urls=[image.urls.reduce((a,b)=>length(a)<=length(b)?a:b)];
      }
    }
    if (length()>douyinGalleryBytes) return {state:'unavailable'};
    return result;
  }
  if (!Array.isArray(raw.tracks)) return {state:'loading'};
  for (const x of raw.tracks.slice(0,48)) {
    const width=num(x?.width,16384),height=num(x?.height,16384);
    if (!width || !height || !['h264','h265','av1','unknown'].includes(x.codec)) continue;
    const track={...part(x),width,height,codec:x.codec,bitrate:num(x.bitrate,1e9),split:x.split===true,needAudio:x.needAudio===true};
    if (track.split) {
      if (!x.audio) continue;
      track.audio=part(x.audio);
      if (!download) track.audio.fileID=key(x.audio.fileID);
    }
    if (download && (!track.urls.length || track.split && !track.audio.urls.length)) continue;
    result.tracks.push(track);
  }
  if (!result.tracks.length) return {state:'loading'};
  // 通常一帧只有几十 KB。如地址很长，先舍弃备用线路，再按本地输入帧上限检查。
  if (download) {
    if (length()>480*1024) {
      for (const r of result.tracks) {
        r.urls.length=1;
        if (r.audio) r.audio.urls.length=1;
      }
      if (length()>480*1024) return {state:'unavailable'};
    }
  }
  return result;
}

// 返回给桌面宿主的值再次由引擎按作品号、来源和轨道类型校验。
function queryDouyinPage(id,download) {
  const raw=readDouyinPage(id,download);
  return douyinSummary(raw,id||raw.id,download);
}
