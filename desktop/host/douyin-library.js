'use strict';

// The interactive view takes one read-only snapshot. Only a separate reader
// may restore the selected list and advance its virtual grid.
function readDouyinLibrary({offset=0,groupOffset=0,advance=false,start=false,restore=null}={}) {
  if (location.origin!=='https://www.douyin.com') return {state:'empty'};
  const url=new URL(location.href);
  const oneLine=s=>typeof s==='string'?s.replace(/\s+/g,' ').trim().slice(0,120):'';
  const hidden='[hidden],[inert],[aria-hidden="true"],[data-e2e*="recommend"]';
  const visible=el=>{
    if (!el || el.hidden || el.closest?.(hidden) || el.getClientRects && !el.getClientRects().length) return false;
    const style=getComputedStyle(el);
    return style.display!=='none' && style.visibility!=='hidden' && style.opacity!=='0';
  };
  const active=selector=>[...document.querySelectorAll(selector)].filter(visible);
  const selected=active('[role="tab"][aria-selected="true"],[data-e2e*="tab"][aria-current="true"],[data-e2e*="tab"][data-active="true"]')
    .map(el=>oneLine(el.innerText)).join(' ');
  const tab=(url.searchParams.get('showTab')||'').toLowerCase();
  if (/私密|观看历史|稍后再看/.test(selected) || /\/(?:private|history|watchlater)(?:\/|$)/i.test(url.pathname) ||
      /^(private|history|watchlater)$/.test(tab)) return {state:'private'};
  const dialogs=active('[role="dialog"],[data-e2e="verify-dialog"],[data-e2e="login-modal"],#captcha_container');
  if (dialogs.some(el=>/请完成.{0,8}验证|安全验证|请输入.{0,4}验证码|验证后继续/.test(el.innerText) ||
      /(?:^|\n)\s*(?:验证码|请先登录|登录后继续)[。！]?\s*(?:$|\n)/.test(el.innerText) ||
      /(?:请先登录|(?:登录|验证)后[，,\s]*(?:可(?:以)?|即可|才能|方可|才可(?:以)?)?(?:继续)?)(?:观看|播放|查看(?:完整)?(?:作品|图文|图片|内容|视频|合集|喜欢|收藏))/.test(el.innerText) ||
      el.matches?.('[data-e2e="verify-dialog"],#captcha_container') || el.matches?.('[data-e2e="login-modal"]') && /验证码|扫码登录/.test(el.innerText))) return {state:'verify'};
  if (advance && restore && document.readyState==='loading') return {state:'pending'};
  const byText=/喜欢|点赞/.test(selected)?'like':/收藏/.test(selected)?'favorite':/作品|投稿/.test(selected)?'author':'';
  const byURL=/^(?:like|liked)$/.test(tab)?'like':/^(?:collect|collection|favorite|favorites)$/.test(tab)?'favorite':
    /^(?:post|posts|works)$/.test(tab)?'author':'';
  const user=/^\/user\/[^/]+\/?$/.test(url.pathname);
  // Only replay explicit navigation controls. An action on an individual
  // work (like, bookmark, etc.) must never be used to switch lists.
  const navigate=el=>{
    if (el.disabled || el.getAttribute('aria-disabled')==='true' ||
        el.getAttribute('aria-selected')==='true' || el.getAttribute('aria-current')==='true' || el.getAttribute('data-active')==='true' ||
        el.closest?.('form,[data-aweme-id],[data-e2e="feed-active-video"]')) return false;
    const link=el.closest?.('a[href]')||el;
    if (link.href) {
      let target;
      try {target=new URL(link.href,url);} catch {return false;}
      if (target.origin!==url.origin || target.username || target.password ||
          target.pathname!==url.pathname || link.target && link.target!=='_self') return false;
    }
    el.click();
    return true;
  };
  if (advance && user && restore && !restore.tabTried && restore.type!==byText) {
    const tabs=active('[role="tab"],[data-e2e="user-work-tab"],[data-e2e="user-like-tab"],[data-e2e="user-collect-tab"],[data-e2e="user-tab-count"]')
      .map(el=>el.getAttribute('data-e2e')==='user-tab-count'?el.parentElement:el);
    const candidates=[...new Set(tabs)].filter(el=>{
      const label=oneLine(el?.innerText).match(/^(作品|投稿|喜欢|点赞|收藏)\s*(?:[（(]?\s*\d+(?:\.\d+)?[万亿+]*\s*[)）]?)?$/);
      return label && (/喜欢|点赞/.test(label[1])?'like':label[1]==='收藏'?'favorite':'author')===restore.type;
    });
    if (candidates.length===1 && navigate(candidates[0])) return {state:'tab'};
  }
  if (byText && byURL && byText!==byURL) return {state:'changed'};
  const type=byText||byURL;
  const lists=[];
  let skipped=0,moreGroups=false,mixRoots=[];
  const add=(roots,kind)=>{
    if (kind==='mix') mixRoots=roots;
    for (const root of roots) {
      if (moreGroups) break;
      if (roots.some(other=>other!==root && other.contains(root))) continue;
      // A grid nested in a mix on an earlier batch is still part of that mix.
      if (kind!=='mix' && mixRoots.some(el=>el===root || el.contains?.(root))) continue;
      if (skipped<groupOffset) {skipped++;continue;}
      if (lists.length>=24) {moreGroups=true;break;}
      lists.push({root,type:kind});
    }
  };
  const personal='[data-e2e*="favorite"],[data-e2e*="like-list"],[data-e2e*="collect-list"]';
  if (type!=='favorite' && type!=='like') {
    const mix=active('[data-e2e="video-mix"],[data-e2e="video-mix-list"],[data-e2e="mix-list"],[data-e2e="mix-container"],[data-e2e="mix-detail"],[aria-label^="合集剧集"],[aria-label^="合集列表"]')
      .filter(el=>!el.closest(personal));
    add(mix,'mix');
    if (!mix.length && /^\/(?:collection|mix)\/[1-9]\d{0,19}\/?$/.test(url.pathname))
      add(active('main [role="list"],main ul').filter(el=>!el.closest(personal)),'mix');
  }
  const favorites=/^\/(?:favorite|favorites|collect)(?:\/|$)/.test(url.pathname);
  if (user || favorites) {
    const likes=active('[data-e2e="user-like-list"],[data-e2e="like-list"],[data-e2e="user-liked-list"],[data-e2e="user-like-post-list"]');
    const saved=active('[data-e2e="user-collect-list"],[data-e2e="user-favorite-list"],[data-e2e="user-collection-list"],[data-e2e="collect-list"],[data-e2e="favorite-list"],[data-e2e="favorite-detail"]');
    const posts=active('[data-e2e="user-post-list"],[data-e2e="user-posts"],[data-e2e="user-post-list-container"]');
    const self=/^\/user\/self\/?$/.test(url.pathname);
    // Some profiles reuse the posts grid. A query parameter alone does not
    // establish that the grid has switched to likes or to the saved folder.
    const kind=type || (likes.length && !saved.length && !posts.length?'like':
      saved.length && !likes.length && !posts.length?'favorite':user && !self && !tab?'author':'');
    let roots=kind==='like'?likes:kind==='favorite'?saved:kind==='author'?posts.filter(r=>!r.closest(personal)):[];
    if (!roots.length && byText && kind===byText) {
      const panels=active('[role="tabpanel"]:not([hidden])');
      if (panels.length===1) roots=panels;
      else if (!panels.length && posts.length===1) roots=posts;
    }
    if (kind) add(roots,kind);
  }
  const folder=active('[data-e2e*="folder"][aria-selected="true"],[data-e2e*="folder"][aria-current="true"],[data-e2e="favorite-title"],[data-e2e="collect-title"]')[0];
  const listKey=(root,kind)=>oneLine(root.getAttribute('data-folder-id')||root.getAttribute('data-mix-id')||
    (kind==='favorite'&&folder?.getAttribute('data-folder-id'))||'');
  const folderName=oneLine(folder?.innerText);
  if (advance && restore && !restore.folderTried && (restore.type==='favorite' || restore.type==='mix')) {
    const mix=restore.type==='mix';
    const byName=!mix && !restore.key && restore.folder && type==='favorite';
    const matched=lists.some(l=>l.type===restore.type && listKey(l.root,l.type)===restore.key &&
      (!byName || folderName===restore.folder));
    if (byName || !matched && restore.key) {
      const choices=active(mix?'[role="tab"][data-mix-id],[data-e2e="mix-tab"][data-mix-id],[data-e2e="mix-toggle"][aria-expanded="false"][data-mix-id]':
        '[role="tab"][data-folder-id],[role="treeitem"][data-folder-id],[data-e2e="favorite-folder"],[data-e2e="collect-folder"]')
        .filter(el=>byName?oneLine(el.innerText)===restore.folder:
          el.getAttribute(mix?'data-mix-id':'data-folder-id')===restore.key);
      if (byName && choices.length>1) return {state:'ambiguous'};
      if (!matched && choices.length===1 && navigate(choices[0])) return {state:'folder'};
    }
  }
  if (!lists.length) return {state:'empty',type};
  if (advance && restore && !lists.some(l=>l.type===restore.type && listKey(l.root,l.type)===restore.key))
    return {state:'changed'};

  function scrollArea(root) {
    for (let el=root;el;el=el.parentElement) {
      if (el.clientHeight>0 && el.scrollHeight>el.clientHeight+1 && /auto|scroll|overlay/.test(getComputedStyle(el).overflowY))
        return el;
    }
    return document.scrollingElement;
  }
  const scrollers=advance?[...new Set(lists.map(l=>scrollArea(l.root)).filter(Boolean))]:[];
  if (start && scrollers.some(el=>el.scrollTop>1)) {
    for (const el of scrollers) el.scrollTop=0;
    return {state:'seek'};
  }
  const positive=value=>{const n=Number(value);return Number.isSafeInteger(n)&&n>0&&n<=1000000?n:0;};
  // Compare a visible profile identifier when available. Display names
  // alone cannot identify the user behind a relative /user/self route.
  const ownerOf=el=>{
    const id=el?.getAttribute?.('data-user-id')||el?.getAttribute?.('data-sec-uid')||'';
    return /^[A-Za-z0-9_-]{1,120}$/.test(id)?id:'';
  };
  const profile=(user||favorites) && document.querySelector?.('[data-e2e="user-info"]');
  const profileID=visible(profile)?ownerOf(profile):'';
  const groups=[],tails=new Map();
  let index=0,next=0;
  for (const {root,type} of lists) {
    const mix=type==='mix';
    // A recycled card may itself contain the first heading in a grid.
    // Never use that card's title to decide whether the user changed lists.
    const heading=mix?root.querySelector('[data-e2e="mix-title"],:scope > h1,:scope > h2'):
      document.querySelector?.('[data-e2e="user-info"] h1,main > h1');
    const name=oneLine((type==='favorite'&&folder?.innerText)||root.getAttribute('aria-label')||heading?.innerText||document.title);
    if (type==='like' || type==='favorite') {
      const status=root.querySelector('[role="status"],[data-e2e="private-tip"],[data-e2e="empty-state"]');
      if (visible(status) && /(?:对方|作者|该用户|该账号).{0,12}(?:私密|隐私|未公开|不公开|不可见)|(?:无权|没有权限|暂时无法)查看.{0,8}(?:喜欢|收藏)/.test(oneLine(status.innerText)))
        return {state:'private',type};
    }
    const key=listKey(root,type);
    const owner=mix?'':ownerOf(root)||profileID;
    const nodes=root.querySelectorAll('a[href],[data-aweme-id],[aria-disabled="true"],[data-e2e="unavailable-item"]');
    if (advance && nodes.length>48) {
      const last=nodes[nodes.length-1];
      if (last.getBoundingClientRect && visible(last)) tails.set(scrollArea(root),last);
    }
    const rows=[],ids=new Set();
    const first=index;
    index+=nodes.length;
    const begin=Math.max(0,offset-first), limit=Math.min(nodes.length,offset+240-first);
    if (index>offset+240) next=offset+240;
    for (let i=begin;i<limit;i++) {
      const a=nodes[i];
      if (!visible(a) || type==='author' && a.closest(personal) ||
          !mix && mixRoots.some(el=>root.contains?.(el) && el.contains(a))) continue;
      let id='',kind='video';
      const text=oneLine(a.getAttribute('title')||a.querySelector('img')?.alt||a.getAttribute('aria-label')||a.innerText);
      if (a.href) {
        let target;
        try {target=new URL(a.href,url);} catch {continue;}
        if (target.origin!==location.origin || target.username || target.password) continue;
        const path=target.pathname.match(/^\/(video|note)\/([1-9]\d{0,19})\/?$/);
        const modal=target.searchParams.get('modal_id');
        if (modal && path && modal!==path[2] || target.searchParams.getAll('modal_id').some(x=>x!==modal)) continue;
        if (path) {id=path[2];kind=path[1];}
        else if (modal && target.pathname===url.pathname) id=modal;
      } else id=a.getAttribute('data-aweme-id')||'';
      if (kind!=='note' && a.querySelector('[data-e2e="image-post"],[aria-label="图文"]')) kind='note';
      const disabled=a.getAttribute('aria-disabled')==='true' || /^(?:该)?(?:视频|作品|内容)?已(?:删除|失效|下架)|^暂时无法查看|^仅自己可见/.test(text)
        || !!a.closest('[aria-disabled="true"],[data-allow-play="false"],[data-allow-play="0"],[data-can-play="false"],[data-can-play="0"]')
        || !!a.closest('[data-private="true"],[data-private="1"],[data-paid="true"],[data-paid="1"]')
        || !!a.closest('[data-protected="true"],[data-protected="1"],[data-drm="true"],[data-drm="1"]');
      if (!/^[1-9]\d{0,19}$/.test(id)) {
        if (!mix || !disabled || a.querySelector('a[href]')) continue;
        id='';
      }
      if (id && ids.has(id)) continue;
      if (id) ids.add(id);
      const num=Number(a.closest('[aria-posinset]')?.getAttribute('aria-posinset')||0);
      const position=Number.isSafeInteger(num)&&num>0&&num<=1000000?num:0;
      rows.push({id,kind,title:text,disabled,position});
    }
    const size=positive(root.getAttribute('aria-setsize')||root.querySelector('[aria-setsize]')?.getAttribute('aria-setsize'));
    const label=root.getAttribute('aria-label')||'';
    const declared=/共\s*(\d+)\s*(?:集|部|个作品|条)/.exec(label);
    // On a public profile the author count lives above the grid. It can
    // exceed the guest preview. Never treat a rounded count as exact.
    let total=size || positive(declared?.[1]);
    if (!total && (type==='author' || type==='like')) {
      const counter=type==='like'?/^喜欢\s*\d+$/:/^作品\s*\d+$/;
      for (const badge of active('[data-e2e="user-tab-count"]')) {
        if (!counter.test(oneLine(badge.parentElement?.innerText))) continue;
        total=positive(oneLine(badge.innerText));
        if (total) break;
      }
    }
    // A grid that has stopped moving may just be waiting on the network.
    const endNode=root.querySelector('[data-e2e="list-end"],[data-e2e="no-more"],[role="status"]');
    const end=[endNode,root.lastElementChild,root.nextElementSibling].some(el=>
      el && visible(el) && /^(?:暂时没有更多(?:了)?|没有更多(?:作品|内容)?(?:了)?|已经?到底了|全部加载完毕|到底了|已显示全部作品)[~～。！!….\s]*$/.test(oneLine(el.innerText)));
    if (mix && rows.every(r=>r.position)) rows.sort((a,b)=>a.position-b.position);
    const complete=!offset && !next && (total?total===rows.length:end) && rows.every((r,i)=>!r.position||r.position===i+1);
    const boundary=[root.nextElementSibling,root.lastElementChild,root.parentElement?.nextElementSibling,root.parentElement?.lastElementChild];
    const limited=boundary.some(el=>el && el!==root && visible(el) &&
      /(?:登录|验证)(?:后|即可|，)?(?:查看|浏览|解锁|观看)更多(?:作品|内容|视频)?/.test(oneLine(el.innerText).replace(/\s/g,'')));
    groups.push({type,name,key,owner,folder:type==='favorite'?folderName:'',rows,total,end,complete,limited});
  }
  // Hydration may remove a placeholder grid and then mount the real one.
  // A placeholder cannot establish list identity or a reliable end.
  if (advance && start && restore && !next && !groups.some(g=>g.rows.length || g.limited) &&
      (restore.hasRows || !groups.every(g=>g.complete))) return {state:'pending'};
  let moved=false;
  if (advance && !next && !groups.every(g=>g.complete)) {
    for (const el of scrollers) {
      const before=el.scrollTop;
      // Revisit part of the last mounted row. Using scrollHeight alone
      // would jump over the virtual spacers of a windowed grid.
      const tail=tails.get(el);
      const top=el===document.scrollingElement?0:el.getBoundingClientRect?.().top||0;
      const toTail=tail?tail.getBoundingClientRect().bottom-top-el.clientHeight*.65:0;
      const step=Math.max(1,Math.floor(el.clientHeight*.85),Math.floor(toTail));
      el.scrollTop=Math.min(el.scrollHeight-el.clientHeight,before+step);
      if (el.scrollTop>before+1) moved=true;
    }
  }
  return {state:'ok',groups,next,moved,moreGroups};
}
