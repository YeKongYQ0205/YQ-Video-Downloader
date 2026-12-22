'use strict';

// Optional import from the interactive window. The engine will independently
// recheck this room. No player, media address, or browser session is retained.
function queryDouyinLive() {
  function room() {
    if (new URL(location.href).searchParams.has('modal_id')) return;
    if (location.origin==='https://live.douyin.com') return location.pathname.match(/^\/([1-9]\d{0,19})\/?$/)?.[1];
    if (location.origin==='https://www.douyin.com') return location.pathname.match(/^\/(?:(?:share|follow|root)\/)?live\/([1-9]\d{0,19})\/?$/)?.[1];
  }
  const id=room();
  if (!id) return {state:'changed'};
  const inRoom=el=>!el.closest?.('[data-e2e*="recommend"],[data-e2e="live-card"],[data-e2e="live-ad"],[data-e2e="live-chat"],[role="log"],[aria-hidden="true"]');
  const visible=el=>{
    const b=el.getBoundingClientRect(), css=getComputedStyle(el);
    if (css.display==='none' || css.visibility==='hidden' || css.opacity==='0') return 0;
    return Math.max(0,Math.min(innerWidth,b.right)-Math.max(0,b.left))*
      Math.max(0,Math.min(innerHeight,b.bottom)-Math.max(0,b.top));
  };
  function restriction(v) {
    if (room()!==id) return 'changed';
    // Check playback access and protection separately from the player's export controls.
    if (v?.mediaKeys || v?.closest('[data-protected="true"],[data-protected="1"],[data-drm="true"],[data-drm="1"]')) return 'protected';
    if (v?.closest('[data-allow-play="false"],[data-allow-play="0"],[data-can-play="false"],[data-can-play="0"]') ||
        v?.closest('[data-private="true"],[data-private="1"],[data-paid="true"],[data-paid="1"],[data-trial="true"],[data-trial="1"]')) return 'denied';
    return '';
  }
  function block(v) {
    const status=restriction(v);
    if (status) return status;
    // Check player overlays, never ordinary chat messages or recommended rooms.
    const overlays=[...document.querySelectorAll('[role="dialog"],[data-e2e="login-modal"],[data-e2e="verify-dialog"],[data-e2e="live-end"],[class*="live-end"],[class*="LiveEnd"],[class*="player-mask"],[class*="PlayerMask"],[data-e2e="live-player"] [role="alert"]')];
    // Exclude only the named perk or replay. The same dialog may also
    // contain a separate restriction on the current broadcast.
    const messages=overlays.filter(inRoom).filter(visible).map(e=>(e.innerText||'')
      .replace(/会员专享[ \t]*(?:表情包?|礼物|头像框|徽章|勋章|进场特效)/g,'会员权益')
      .replace(/(?:(?:仅限(?:会员|粉丝|登录用户))?观看|播放|会员专享)[ \t]*(?:本场|本次|历史)?(?:直播)?回放(?:视频)?(?=[ \t]*(?:$|[，,。！!？?；;\r\n]))/g,'回放'));
    // A login prompt for comments, gifts or downloads need not block playback.
    if (messages.some(text=>/安全验证|请完成.{0,8}验证|请输入.{0,4}验证码|验证后继续/.test(text) ||
        /(?:^|\n)[^\S\n]*(?:验证码|请先登录|登录后继续)[。！]?[^\S\n]*(?:$|\n)/.test(text) ||
        /(?:请先登录|(?:登录|验证)后[，,\s]*(?:可(?:以)?|即可|才能|方可|才可(?:以)?)?(?:继续)?)(?:观看|播放|进入直播间)/.test(text))) return 'verify';
    if (messages.some(text=>/付费(?:后)?观看|会员专享|仅限(?!(?:在线)?观看).{1,6}观看|(?:无权(?:限)?|没有权限|不可|不允许|禁止|无法)(?:在线)?观看|试看(?:已结束|结束|中)|仅[可供]试看|正在试看|私密直播/.test(text))) return 'denied';
    return '';
  }
  const players=[...document.querySelectorAll('video')]
    .filter(v=>inRoom(v) && !v.closest('[data-e2e*="preview"]'))
    .map(v=>({v,area:visible(v),main:!!v.closest('[data-e2e="live-player"]')}))
    .filter(x=>x.area>4096).sort((a,b)=>Number(b.main)-Number(a.main) || b.area-a.area);
  const state=block(players[0]?.v)||'ok';
  return {id,state:room()===id?state:'changed'};
}
