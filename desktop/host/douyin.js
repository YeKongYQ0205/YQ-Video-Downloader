'use strict';

// 只读已渲染的播放器，不写网页、不监听网络，也不取下载按钮的地址或浏览器凭证。
function readDouyinPage(expected,download) {
  const site='https://www.douyin.com';
  if (location.origin!==site) return {state:'changed'};
  const here=new URL(location.href);
  const direct=here.pathname.match(/^\/video\/([1-9]\d{0,19})\/?$/)?.[1];
  const modal=here.searchParams.get('modal_id');
  const route=modal||direct;
  if (here.searchParams.getAll('modal_id').some(value=>value!==modal) ||
      direct && modal && direct!==modal || expected && route && expected!==route) return {state:'changed'};
  if (/^\/(?:share\/)?(?:note|live)(?:\/|$)/.test(here.pathname)) return {state:'unavailable'};
  const validID=id=>typeof id==='string' && /^[1-9]\d{0,19}$/.test(id);
  const fixed=(n,max)=>Number.isSafeInteger(n) && n>0 && n<=max ? n : 0;
  const key=x=>typeof x==='string' && /^[\w.-]{1,256}$/.test(x) ? x : '';
  const list=a=>Array.isArray(a)?a:[];
  const protectedMedia=obj=>!!(obj?.isDrm || obj?.isDRM || obj?.is_drm || obj?.drmType>0 ||
    obj?.isEncrypted || obj?.playerAccessKey || obj?.encrypt===1);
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
  const sources=a=>{
    const links=a?.urlList || a?.url_list || a;
    const out=[];
    for (const item of (Array.isArray(links)?links:[links]).slice(0,12)) {
      const url=valid(item?.src || item?.url || item);
      if (url && !out.includes(url)) out.push(url);
      if (out.length>=3) break;
    }
    return out;
  };
  // 推荐流会同时保留上一条和下一条。先按可见面积定位播放器，只读当前节点的上级组件。
  const players=[];
  for (const v of document.querySelectorAll('video')) {
    const box=v.getBoundingClientRect();
    const area=Math.max(0,Math.min(innerWidth,box.right)-Math.max(0,box.left))*
      Math.max(0,Math.min(innerHeight,box.bottom)-Math.max(0,box.top));
    if (area<4096) continue;
    const css=getComputedStyle(v);
    if (css.display==='none' || css.visibility==='hidden' || css.opacity==='0') continue;
    players.push({v,area});
  }
  players.sort((a,b)=>Number(a.v.paused)-Number(b.v.paused) || b.area-a.area);
  const player=players[0]?.v;
  if (!player) {
    const text=(document.body?.innerText||'').slice(0,2500);
    if (/安全验证|验证码|请完成.{0,8}验证|登录后即可观看|登录后观看|请先登录/.test(text)) return {state:'verify'};
    if (/作品已删除|视频已删除|作品不存在|视频不存在|暂时无法观看|作品已下架|该内容暂时无法查看/.test(text)) return {state:'unavailable'};
    return {state:'loading'};
  }
  if (player.mediaKeys) return {state:'protected'};
  // 普通视频可能使用 blob:，它本身没有可下载的完整内容。
  // 从当前播放器持有的作品对象读取播放清单，避免在全页搜索时匹配到预加载数据。
  let info;
  for (let el=player;el && !info;el=el.parentElement) {
    const handle=Object.keys(el).find(k=>k.startsWith('__reactFiber$'));
    if (!handle) continue;
    let node=el[handle];
    for (let i=0;node && i<32;i++,node=node.return) {
      const props=node.memoizedProps;
      const current=props?.awemeInfo || props?.aweme || props?.videoDetail;
      if (current?.video && (current.awemeId || current.aweme_id)) {info=current;break;}
    }
  }
  const id=info ? info.awemeId||info.aweme_id : direct;
  if (!validID(id)) return {state:'loading'};
  if (expected && expected!==id || route && id!==route) return {state:'changed'};
  if (info?.isAds || info?.isPrivate || info?.isDelete || info?.isImage || info?.awemeType===68 ||
      info?.status?.isPrivate || info?.status?.isDelete || info?.canPlay===false) return {state:'unavailable'};
  const video=info?.video;
  if (protectedMedia(info)||protectedMedia(video)) return {state:'protected'};
  if (info?.isPreview || video?.isPreview || info?.isTrySee || info?.isTrial ||
      info?.entertainmentPreviewConfig?.isPreview) return {state:'preview'};
  const tracks=[];
  const audio=list(video?.bitRateAudioList || video?.bit_rate_audio_list);
  let locked=false;
  function add(r,root=false) {
    if (!r || tracks.length>=48) return;
    if (protectedMedia(r)) {locked=true;return;}
    const format=String(r.videoFormat||r.format||'mp4').toLowerCase();
    const split=format==='dash' || !!r.audioFileId || !!r.audio_file_id;
    if (!split && format!=='mp4') return;
    const width=fixed(r.width,16384),height=fixed(r.height,16384);
    const urls=sources(r.playAddr||r.play_addr);
    if (!width || !height || !urls.length) return;
    const label=String(r.codecType||r.codec_type||r.videoCodec||r.codec||'').toLowerCase();
    const codec=/^(av01|av1)/.test(label) || r.isAv1===1 || r.isAv1===true ? 'av1' :
      /^(hevc|hvc1|hev1|h265)/.test(label) || r.isH265===1 || r.isH265===true ? 'h265' :
      /^(avc|h264)/.test(label) || r.isH265===0 || r.isH265===false ? 'h264' : 'unknown';
    const track={width,height,split,codec,needAudio:split || audio.length>0 || r.audioChannels>0,
      size:fixed(r.dataSize || r.playAddrSize || r.play_addr?.data_size,32*2**30),
      bitrate:fixed(r.bitRate || r.bit_rate,1e9)};
    if (download) {
      track.urls=urls;
      track.fileID=key(root ? r.playAddrFileHash : r.fileId || r.file_id);
    }
    if (split) {
      const pair=key(r.audioFileId||r.audio_file_id);
      const a=pair && audio.find(a=>key(a?.fileId||a?.file_id)===pair);
      if (!a || protectedMedia(a)) return;
      const links=sources(a.urlList||a.url_list||a.playAddr);
      if (!links.length) return;
      track.audio={size:fixed(a.size||a.dataSize,32*2**30),fileID:pair};
      if (download) track.audio.urls=links;
    }
    tracks.push(track);
  }
  for (const r of list(video?.bitRateList||video?.bit_rate).slice(0,48)) add(r);
  if (!tracks.length && video && !locked) add(video,true);
  // 没有作品元数据时，只接受唯一且明确属于当前详情页的标准视频源。
  if (!info && direct && !modal && players.length===1 && player.readyState>=1 &&
      player.closest('[data-e2e="video-detail"],[data-e2e="player-container"]')) {
    add({width:player.videoWidth,height:player.videoHeight,playAddr:player.currentSrc});
  }
  if (!tracks.length) return {state:locked?'protected':'loading'};
  const duration=fixed(video?.duration,36e8)||fixed(Math.round(player.duration*1000),36e8);
  const title=typeof info?.desc==='string' ? info.desc : document.title.replace(/\s*[-_]\s*抖音\s*$/,'');
  const result={state:'ok',id,title:title.slice(0,240),cover:valid(video?.cover,true),duration,tracks};
  if (!download) {
    const nickname=info?.author?.nickname, timestamp=info?.createTime??info?.create_time;
    if (typeof nickname==='string') result.author=nickname.slice(0,120);
    if (Number.isSafeInteger(timestamp) || typeof timestamp==='string' && /^\d{10,13}$/.test(timestamp))
      result.published=Number(timestamp);
  }
  return result;
}

// 主页面的返回值不可信，只向本地转发规定字段。检索时再次剔除所有播放地址。
function douyinSummary(raw,id,download) {
  const state=raw?.state;
  if (state!=='ok') return {state:['preview','protected','verify','unavailable','changed'].includes(state)?state:'loading'};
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
  if (!download) {
    if (typeof raw.author==='string') result.author=raw.author.slice(0,120);
    const stamp=num(raw.published,253402300799999);
    if (stamp) result.published=stamp;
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
    const length=()=>new TextEncoder().encode(JSON.stringify(result)).length;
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
