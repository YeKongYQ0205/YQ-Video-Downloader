// Installed only in the interactive browser. Keep element identity and playback
// position inside the site. No URL, storage value or page message crosses over.
(() => {
  'use strict';
  if (self !== top || !['https://www.douyin.com','https://live.douyin.com'].includes(location.origin)) return;
  let held=false, parked=null;
  const media=()=>Array.from(document.querySelectorAll('video,audio'));
  const live=()=>location.hostname==='live.douyin.com'||/^\/(?:(?:follow|share|root)\/)?live\//.test(location.pathname);
  function mainVideo() {
    let best=null, score=0;
    for (const v of document.querySelectorAll('video')) {
      const r=v.getBoundingClientRect();
      const w=Math.min(innerWidth,r.right)-Math.max(0,r.left);
      const h=Math.min(innerHeight,r.bottom)-Math.max(0,r.top);
      if (w<48 || h<48 || !v.readyState || v.closest('[aria-hidden="true"]')) continue;
      const style=getComputedStyle(v);
      if(style.display==='none' || style.visibility!=='visible' || style.opacity==='0')continue;
      const area=w*h*(v.paused?1:1.5);
      if (area>score) {best=v;score=area;}
    }
    return best;
  }
  function canPreview() {
    if (document.hidden) return false;
    const overlays='[role="dialog"],[aria-modal="true"],[data-e2e="login-modal"],[data-e2e="verify-dialog"],'+
      'input[type="password"],input[autocomplete="one-time-code"],iframe[src*="passport"],[class*="captcha"]';
    for (const el of document.querySelectorAll(overlays)) {
      if (el.getClientRects().length && getComputedStyle(el).visibility==='visible') return false;
    }
    return true;
  }
  function same(v) {
    return parked && parked.video===v && v.isConnected && v.currentSrc===parked.src;
  }
  function seekBack(v) {
    if (same(v) && !parked.live && Number.isFinite(v.duration) &&
        Math.abs(v.currentTime-parked.at)>.08 && parked.at<v.duration) {
      try {v.currentTime=parked.at;} catch {}
    }
  }
  function pause() {
    const video=mainVideo();
    if (!held || !video || !same(video)) {
      parked=video ? {video,src:video.currentSrc,at:video.currentTime||0,live:live()} : null;
    }
    held=true;
    for (const v of media()) if (!v.paused) v.pause();
  }
  function guard(e) {
    if (!held || !(e.target instanceof HTMLMediaElement)) return;
    e.target.pause();
    seekBack(e.target);
  }
  document.addEventListener('play',guard,true);
  document.addEventListener('playing',guard,true);
  for (const event of ['pointerdown','keydown','wheel']) {
    window.addEventListener(event,e=>{
      if (e.isTrusted && !document.hidden) {held=false;parked=null;}
    },{capture:true,passive:true});
  }
  document.addEventListener('visibilitychange',()=>{
    if (document.hidden && !held) pause();
  },true);
  Object.defineProperty(window,'__yqPlayback',{value:command=>{
    if(command==='park') {
      pause();
      const v=parked?.video;
      const title=v?.closest('[data-e2e="feed-active-video"],[data-e2e="video-detail"]')
        ?.querySelector('[data-e2e="video-desc"]')?.textContent || document.title;
      return {video:!!v,preview:!!v && canPreview(),live:live(),title:(title||'').replace(/\s*[-_|] *抖音.*$/,'').trim().slice(0,100),
        at:Math.floor(parked?.at||0),duration:Number.isFinite(v?.duration)?Math.floor(v.duration):0};
    }
    if(command==='pause') {if(!held)pause();return;}
    if(command!=='hold' && command!=='resume')return;
    const v=parked?.video;
    if(v)seekBack(v);
    if(command==='hold') {
      held=true;
      for (const el of media()) if (!el.paused) el.pause();
    } else {
      const target=v&&same(v)?v:mainVideo();
      held=false;parked=null;
      if(target)target.play().catch(()=>{});
    }
  }});
})();
