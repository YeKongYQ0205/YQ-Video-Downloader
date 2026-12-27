'use strict';

// Embedded only in the dedicated request view, never in the UI or login page.
// Space responses are reduced to display fields in bili-space.js.
const biliOrigin='https://api.bilibili.com';
const biliNumber=n=>Number.isSafeInteger(n) && n>0;
const biliFlag=n=>n===true || n===1 || n==='1';
const protectedMedia=f=>[f?.is_drm,f?.drm_type,f?.content_protection]
  .some(value=>!!value && value!=='0');
function optionalNumber(value) {
  const n=typeof value==='string' && /^\d+$/.test(value) ? Number(value) : value;
  return Number.isSafeInteger(n) && n>=0 ? n : undefined;
}

function frameRate(value) {
  if (typeof value!=='number' && (typeof value!=='string' || !/^\d{1,9}(?:[./]\d{1,9})?$/.test(value))) return;
  const [n,d='1']=String(value).split('/');
  const fps=Number(n)/Number(d);
  return fps>0 && fps<=1000 ? fps : undefined;
}

async function biliGet(path) {
  let response;
  try {
    response=await fetch(biliOrigin+path,{
      credentials:'include',cache:'no-store',redirect:'error',
      signal:AbortSignal.timeout(10000)
    });
  } catch (e) {
    // Treat a fetch failure as a network error, never a malformed playback object.
    if (e?.name==='TypeError') throw Object.assign(new Error(),{network:true});
    throw e;
  }
  // A rate limit may arrive as an HTTP response without a JSON body.
  // Only the status is needed by the account view.
  if (!response.ok) throw Object.assign(new Error(),{
    status:response.status, retryAfter:!!response.headers?.get('Retry-After')
  });
  return response.json();
}

// Ordinary status checks may share work. A fresh identity check starts its
// own request even when the previous account's response is still in flight.
let checkingBili;
function biliNavigation(fresh=false) {
  if (fresh || !checkingBili) {
    const pending=biliGet('/x/web-interface/nav').then(({data,code})=>({
      access:code===-101 || data?.isLogin===false ? 'guest' : data?.isLogin===true ? 'login' : 'unknown',
      data
    })).catch(()=>({access:'unknown'})).finally(()=>{
      if (checkingBili===pending) checkingBili=null;
    });
    checkingBili=pending;
  }
  return checkingBili;
}
async function biliStatus() { return (await biliNavigation()).access; }

// 只在下载时保留同一轨道的两个备用节点。解析只需确认有一个可用地址。
function biliMediaURLs(track,download) {
  const urls=new Set();
  for (const group of [[track.base_url,track.baseUrl,track.url],track.backup_url,track.backupUrl]) {
    if (!Array.isArray(group)) continue;
    for (const raw of group) {
      if (typeof raw!=='string' || raw.length>8192) continue;
      try {
        const u=new URL(raw);
        if (u.protocol!=='https:' || u.username || u.password || u.port ||
            !/\.bilivideo\.(?:com|cn)$/.test(u.hostname)) continue;
        u.hash='';
        if (u.href.length>8192) continue;
        urls.add(u.href);
        if (!download || urls.size===3) return [...urls];
      } catch {}
    }
  }
  return [...urls];
}
function biliTracks(tracks,download) {
  const result=[];
  for (const f of tracks || []) {
    if (protectedMedia(f)) continue;
    const [url,...backups]=biliMediaURLs(f,download);
    if (!url) continue;
    const track={id:optionalNumber(f.id),codecs:f.codecs};
    if (!track.id || typeof track.codecs!=='string' || !track.codecs || track.codecs.length>128) continue;
    for (const key of ['width','height','size','codecid','bandwidth']) track[key]=optionalNumber(f[key]);
    track.frame_rate=frameRate(f.frame_rate) ?? frameRate(f.frameRate);
    if (download) track.base_url=url;
    if (backups.length) track.backup_url=backups;
    result.push(track);
  }
  return result;
}
// 复用已核验分集的播放器响应，章节只传起止秒数和标题。
async function biliSubtitles(bvid,cid) {
  const {code,data}=await biliGet('/x/player/wbi/v2?bvid='+bvid+'&cid='+cid);
  const access=await biliStatus();
  if (code!==0 || !data || (data.cid!==undefined && optionalNumber(data.cid)!==cid) ||
      (data.bvid!==undefined && data.bvid!==bvid)) return {access,unavailable:true};
  if (biliFlag(data.is_preview) || biliFlag(data.isPreview)) return {access,preview:true};
  if (protectedMedia(data)) return {access,protected:true};
  const subtitles=[];
  for (const s of data.subtitle?.subtitles || []) {
    if (protectedMedia(s) || typeof s?.lan!=='string' || !/^[a-z0-9][a-z0-9_-]{0,31}$/i.test(s.lan) ||
        typeof s.subtitle_url!=='string' || s.subtitle_url.length>8192) continue;
    try {
      const raw=s.subtitle_url;
      const u=new URL(raw.startsWith('//')?'https:'+raw:raw);
      if (u.protocol!=='https:' || u.username || u.password || u.port || !/\.hdslb\.com$/.test(u.hostname)) continue;
      u.hash='';
      if (u.href.length>8192) continue;
      subtitles.push({lan:s.lan.toLowerCase(),subtitle_url:u.href});
      if (subtitles.length===48) break;
    } catch {}
  }
  const result={access,subtitles};
  if (Array.isArray(data.view_points)) {
    const points=[];
    for (const point of data.view_points.slice(0,1024)) {
      if (!point || typeof point.content!=='string' || !Number.isFinite(point.from) || point.from<0) continue;
      const row={from:point.from,content:point.content.slice(0,256)};
      if (Number.isFinite(point.to)) row.to=point.to;
      points.push(row);
    }
    if (points.length) result.view_points=points;
  }
  return result;
}

async function biliPlayback({ep,bvid,cid,download,subtitles,audioOnly}={}) {
  if ((download!==undefined && typeof download!=='boolean') ||
      (subtitles!==undefined && typeof subtitles!=='boolean') ||
      (audioOnly!==undefined && typeof audioOnly!=='boolean') ||
      (audioOnly && !download) || (subtitles && (download || ep!==undefined)) ||
      (ep!==undefined && (bvid!==undefined || cid!==undefined))) return {access:'invalid'};
  let path;
  if (biliNumber(ep)) path='/pgc/player/web/v2/playurl?fnval=12240&ep_id='+ep;
  else if (typeof bvid==='string' && /^BV[a-zA-Z0-9]{10}$/.test(bvid) && biliNumber(cid))
    path='/x/player/wbi/playurl?bvid='+bvid+'&cid='+cid+'&fnval=4048&fourk=1';
  else return {access:'invalid'};
  try {
    if (subtitles) return await biliSubtitles(bvid,cid);
    const response=await biliGet(path);
    const {code,result,data}=response;
    if ([-352,-412,-429,-509,-799].includes(code)) return {access:'error',issue:'limited'};
    if (code===-101) return {access:'error',issue:'login'};
    if (code===-403) return {access:'error',issue:'denied'};
    if (code===-404) return {access:'error',issue:'missing'};
    const p=ep ? result || data : data;
    const v=ep ? p?.video_info : p;
    const session=p?.play_view_business_info?.user_status?.is_login;
    const access=biliFlag(session)?'login':await biliStatus();
    const mismatch=access==='login' && [false,0,'0'].includes(session);
    const detail=p?.play_check?.play_detail;
    if (detail==='PLAY_PREVIEW' || p?.play_video_type==='preview' || biliFlag(v?.is_preview) ||
        biliFlag(v?.isPreview) || biliFlag(p?.is_preview) || biliFlag(p?.play_view_business_info?.is_preview))
      return {access:mismatch?'mismatch':access,preview:true};
    if (mismatch) return {access:'mismatch'};
    if (code!==0 || !v || detail==='PLAY_NONE' || p.play_video_type==='none') return {access,unavailable:true};
    if (protectedMedia(v) || protectedMedia(p)) return {access,protected:true};
    const timelength=optionalNumber(v.timelength), quality=optionalNumber(v.quality);
    const {audio,dolby,flac}=v.dash||{};
    const tracks=[...(Array.isArray(audio)?audio:[])];
    if (!protectedMedia(dolby) && Array.isArray(dolby?.audio)) tracks.push(...dolby.audio);
    if (!protectedMedia(flac) && flac?.audio) tracks.push(flac.audio);
    const info={timelength,quality,dash:{
      video:biliTracks(v.dash?.video,download && !audioOnly),
      audio:biliTracks(tracks,download)
    }};
    // A shortened progressive clip must never become a regular download.
    if (v.durl?.length===1) {
      const direct=v.durl[0];
      if (protectedMedia(direct)) return {access,protected:true};
      const length=optionalNumber(direct.length), size=optionalNumber(direct.size);
      if (length>0 && length+2000<timelength) return {access,preview:true};
      const [url,...backups]=audioOnly && info.dash.audio.length ? [] : biliMediaURLs(direct,download);
      if (url) {
        const clip={size,length};
        if (download) clip.url=url;
        if (backups.length) clip.backup_url=backups;
        info.durl=[clip];
      }
    }
    if (!info.durl && (!info.dash.video.length || !info.dash.audio.length) &&
        (v.dash?.video?.some(protectedMedia) || protectedMedia(dolby) || protectedMedia(flac) || tracks.some(protectedMedia)))
      return {access,protected:true};
    const episode=p.play_view_business_info?.episode_info;
    const title=episode ? [episode.title,episode.long_title].filter(s=>typeof s==='string' && s).join(' ').slice(0,512) : undefined;
    return {access,info,title};
  } catch (e) {
    // An authenticated request that fails must not silently become a guest download.
    const status=e?.status;
    if ([412,429,509].includes(status)) return {access:'error',issue:'limited'};
    if (status===401) return {access:'error',issue:'login'};
    if (status===403) return {access:'error',issue:'denied'};
    if (status===404 || status===410) return {access:'error',issue:'missing'};
    if (e?.retryAfter) return {access:'error',issue:'later'};
    if (e?.name==='TimeoutError' || status===408 || status===504) return {access:'error',issue:'timeout'};
    if ([500,502,503].includes(status)) return {access:'error',issue:'server'};
    if (e?.network) return {access:'error',issue:'network'};
    return {access:'error'};
  }
}

const port=window.chrome.webview;
port.addEventListener('message',async ({data:{id,query}})=>{
  if (typeof id!=='string' || !/^[0-9a-f]{32}$/.test(id)) return;
  let result=query===null ? {access:await biliStatus()} :
    query?.space ? await biliSpaceRead(query) : await biliPlayback(query);
  // 给宿主消息头留出余量。长签名导致超限时，依次省去第二和第一备用地址，
  // 不裁掉整条轨道，也不改变用户原本可以选择的画质。
  const encoder=new TextEncoder();
  for (let keep=1;encoder.encode(JSON.stringify(result)).length>480*1024;keep--) {
    if (keep<0 || !result.info) {result={access:'error'};break;}
    const {dash,durl}=result.info;
    for (const group of [dash.video,dash.audio,durl || []]) {
      for (const track of group) {
        if (!track.backup_url) continue;
        if (keep) track.backup_url.length=keep;
        else delete track.backup_url;
      }
    }
  }
  port.postMessage({id,result});
});
