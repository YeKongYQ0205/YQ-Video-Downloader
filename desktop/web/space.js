'use strict';

// Match the same literal text we highlight. The selected sort breaks ties
// between equally relevant titles, including matches on different pages.
function matchingUploads(items,keyword,sort) {
  const matches=[];
  for (const item of items) {
    const at=item.title.indexOf(keyword);
    if (at>=0) matches.push({item,rank:item.title===keyword?-1:at});
  }
  matches.sort((a,b)=>a.rank-b.rank || (sort==='popular'?(b.item.views||0)-(a.item.views||0):0) ||
    ((b.item.date||0)-(a.item.date||0))*(sort==='oldest'?-1:1));
  return matches.map(match=>match.item);
}

// A creator's partitions have independent server pagination. Never send a
// search term to that endpoint: it also returns non-title matches.
function createUploadCache(read,expire) {
  const owners=new Map(), lifetime=10*60*1000;
  let current;
  function remove(id) {
    const owner=owners.get(id);
    if (!owner) return;
    clearTimeout(owner.timer);
    owners.delete(id);
    expire(id);
  }
  function enter(id) {
    if (current===id) return;
    const previous=owners.get(current);
    if (previous) {
      const old=current;
      previous.until=Date.now()+lifetime;
      previous.timer=setTimeout(()=>remove(old),lifetime);
    }
    current=id;
    const owner=owners.get(id);
    if (!owner) return;
    clearTimeout(owner.timer);
    // Hidden WebViews may defer timers while the window is in the tray.
    if (owner.until<=Date.now()) remove(id);
  }
  function section(filter) {
    if (!current) throw 'cancelled';
    if (!owners.has(current)) owners.set(current,{sections:new Map()});
    const {sections}=owners.get(current);
    if (!sections.has(filter)) sections.set(filter,{items:[],next:1});
    return sections.get(filter);
  }
  function append(list,page) {
    const {items,size,total,groups}=page;
    if (!Number.isSafeInteger(total) || total<0 || !Number.isSafeInteger(size) || size<1 ||
        (list.next>1 && (list.total!==total || list.size!==size)) ||
        items.length!==Math.min(size,total-list.items.length)) throw 'invalid';
    if (list.next===1) Object.assign(list,{total,size,groups});
    list.items.push(...items);
    list.next++;
  }
  function prime(filter,page) {
    if (!page || page.error || !Number.isSafeInteger(page.total)) return;
    const list=section(filter);
    if (list.pending) return;
    if (list.next>1 && list.total===page.total && page.items.every((item,i)=>
      item.url===list.items[i]?.url && item.title===list.items[i]?.title)) return;
    owners.get(current).sections.delete(filter);
    if (page.items.length===Math.min(page.size,page.total)) append(section(filter),page);
  }
  async function fill(filter,progress) {
    const id=current, list=section(filter);
    const active=()=>owners.get(id)?.sections.get(filter)===list && current===id;
    while (list.items.length!==list.total) {
      // Typing again or pressing Enter joins the in-flight page.
      if (!list.pending) {
        list.pending=read(id,filter,list.next).then(page=>{
          if (!active()) throw 'cancelled';
          append(list,page);
        }).finally(()=>{list.pending=null;});
      }
      await list.pending;
      if (!active() || !progress(list)) throw 'cancelled';
    }
    return list;
  }
  function clear() {
    for (const id of owners.keys()) remove(id);
    current=undefined;
  }
  return {enter,remove,clear,section,prime,fill};
}

// The stack is scoped to one account. It keeps the selection and scroll of
// each list while a profile, a work or the download manager is on top.
function initBiliSpace({openWorks,openManager}) {
  const stack=[], requests=new Map();
  const viewport=$('spaceScroll'), groups=$('spaceGroups');
  const titles={me:'我的个人空间',creator:'UP 主主页',friends:'好友',favorites:'收藏夹',
    subscriptions:'我的订阅',later:'稍后再看',history:'观看历史',uploads:'我的投稿',
    feed:'关注动态',updates:'我的追更',recent:'最近访问',follow:'关注直播'};
  const errors={account:'登录状态已变化，请重新确认账号。',denied:'当前账号无权查看这些内容。',
    limited:'bilibili 暂时限制了请求，请稍后再试。',unavailable:'bilibili 暂未提供这些内容。',
    network:'暂时未能读取 bilibili 数据，请稍后重试。',limit:'每批最多 1000 个作品，请分批选择。',
    invalid:'列表已变化，请刷新后再试。'};
  const top=()=>stack[stack.length-1];
  const isUploads=r=>r.kind==='uploads' || r.kind==='creator';
  const isPeople=r=>r.kind==='friends' || r.kind==='recent';
  const checkable=item=>!!item?.url;
  const usesCursor=r=>['history','feed','updates'].includes(r.kind);
  let user=null, visible=false, anchor, serial=0, collecting=false, busy=false, returnList=null;
  const uploads=createUploadCache(
    (id,filter,page)=>get('uploads',{id,filter,page,order:'pubdate'},true),
    id=>{
      // A suspended download page can still own a rendered page of titles.
      for (const r of [...stack,...(returnList || [])]) {
        if (!isUploads(r) || r.id!==id || (visible && r===top())) continue;
        r.data=r.reverse=null;
        r.loaded=false;
        if (r===top()) viewport.replaceChildren();
      }
    });
  window.addEventListener('pagehide',uploads.clear);

  function node(tag,cls='',label) {
    const el=document.createElement(tag);
    if (cls) el.className=cls;
    if (label!==undefined) el.textContent=label;
    return el;
  }
  function action(cls,label,handler) {
    const el=node('button',cls,label);
    el.onclick=handler;
    return el;
  }
  function icon(name) {
    const ns='http://www.w3.org/2000/svg';
    const svg=document.createElementNS(ns,'svg'), use=document.createElementNS(ns,'use');
    svg.setAttribute('aria-hidden','true');
    use.setAttribute('href','#i-'+name);
    svg.append(use);
    return svg;
  }
  function picture(el,url,lazy=false) {
    if (!url) return;
    const img=node('img');
    img.alt='';
    img.draggable=false;
    img.referrerPolicy='no-referrer';
    img.decoding='async';
    if (lazy) img.loading='lazy';
    img.onerror=()=>{if (img.parentNode===el) {img.remove();el.classList.remove('pictured');}};
    img.onload=()=>{if (img.parentNode===el) el.classList.add('pictured');};
    el.append(img);
    img.src=url;
  }
  function portrait(target,person,lazy=false) {
    const label=person?.name?.trim();
    target.classList.remove('pictured');
    target.replaceChildren(label?node('span','',Array.from(label)[0]):icon('user'));
    picture(target,person?.face,lazy);
    return target;
  }
  const follow=initFollowLive({viewport,node,action,icon,picture,portrait,openManager,owner:()=>user?.mid});
  // Only the most recently signed-in account can reopen its local visits.
  // Ignore damaged storage and do not reuse cached links as navigation URLs.
  let visits=[];
  let visitsPending=false;
  const recentKey='biliRecentCreators';
  function clearVisits() {
    const wasPending=visitsPending;
    try {localStorage.removeItem(recentKey);visitsPending=false;}
    catch {visitsPending=true;}
    if (wasPending!==visitsPending) showStorageWarning();
    return !visitsPending;
  }
  function readVisits(owner) {
    if (visitsPending) return [];
    try {
      const saved=JSON.parse(localStorage.getItem(recentKey));
      if (saved?.owner===owner && Array.isArray(saved.people)) {
        return saved.people.slice(0,20).filter(p=>/^[1-9]\d{0,15}$/.test(p?.mid) && typeof p.name==='string')
          .map(p=>({mid:String(p.mid),name:p.name.slice(0,64),
            face:typeof p.face==='string' && /^https:\/\/[a-z0-9-]+\.hdslb\.com\/[^?#\\\s]{1,800}$/.test(p.face)?p.face:''}));
      }
    } catch {}
    return [];
  }
  function visit(p) {
    if (!user?.mid || !p.mid || p.mid===user.mid) return;
    const {mid,name,face}=p;
    visits=[{mid,name,face},...visits.filter(entry=>entry.mid!==mid)].slice(0,20);
    try {
      localStorage.setItem(recentKey,JSON.stringify({owner:user.mid,people:visits}));
      // A new, successful write replaced the old record. A delayed retry
      // must never clear this account's newer visits.
      if (visitsPending) {visitsPending=false;showStorageWarning();}
    } catch {}
  }
  function showUser(account,access) {
    const changed=user && user.mid!==account?.mid;
    if (account?.mid && account.mid!==user?.mid) visits=readVisits(account.mid);
    if (!account) {
      visits=[];
      if (access==='guest') clearVisits();
    }
    user=account;
    if (changed || !account) {reset();uploads.clear();}
    portrait($('accountFace'),user);
    portrait($('accountPortrait'),user);
  }
  function get(kind,{page=1,id='',filter='',cursor='',order=''}={},indexing=false) {
    return new Promise((resolve,reject)=>{
      const request=++serial;
      requests.set(request,{resolve,reject,indexing});
      const send=()=>{
        if (requests.has(request)) post('biliSpace',{request,kind,page,id,filter,cursor,order});
      };
      // Space out long scans. A navigation can cancel a queued page
      // before it reaches the host.
      if (indexing && page>2) setTimeout(send,200);
      else send();
    });
  }
  function receive(s) {
    if (s.status==='spaceSaved') {
      const r=top();
      if (!visible || !r?.loaded || r.savedTicket!==s.ticket) return;
      const covers=[...viewport.querySelectorAll('.spaceCover')].filter((_,i)=>checkable(r.data.items[i]));
      for (const [index,cover] of covers.entries()) {
        const old=cover.querySelector('.spaceSaved');
        const mark=VideoBatch.coverLabel(s.covers?.[index]);
        if (!mark) {
          old?.remove();
          cover.removeAttribute('aria-description');
          continue;
        }
        const badge=old||node('span','spaceSaved');
        badge.replaceChildren();
        if (mark.complete) badge.append(icon('check'));
        badge.append(mark.label);
        badge.title=mark.description;
        cover.setAttribute('aria-description',badge.title);
        if (!old) cover.append(badge);
      }
      return;
    }
    const task=requests.get(s.request);
    if (!task) return;
    requests.delete(s.request);
    if (s.page) task.resolve(s.page);
    else task.reject(s.error || 'unavailable');
  }
  function checkSaved() {
    const r=top();
    if (!visible || !r?.loaded || !r.data?.items?.length || isPeople(r)) return;
    const items=r.data.items.filter(checkable), urls=items.map(item=>item.url);
    r.savedTicket=++serial;
    if (urls.length) post('spaceSaved',{ticket:r.savedTicket,urls,totals:items.map(item=>item.parts||0)});
  }
  function cancel(keepIndex=false) {
    for (const [id,task] of requests) {
      if (keepIndex===true && task.indexing) continue;
      task.reject('cancelled');
      requests.delete(id);
    }
    if (collecting) setCollecting(false);
    busy=false;
  }
  function remember() {
    const r=top();
    if (!r || !visible) return;
    r.scroll=viewport.scrollTop;
    r.sideScroll=groups.scrollTop;
    r.tabScroll=viewport.querySelector('.spaceCategories')?.scrollLeft || 0;
    r.focus=document.activeElement?.dataset?.key;
  }
  function restore(r) {
    viewport.scrollTop=r.atVideos?videosTop():(r.scroll||0);
    r.atVideos=false;
    groups.scrollTop=r.sideScroll||0;
    const focus=r.focus && [...viewport.querySelectorAll('[data-key]')].find(el=>el.dataset.key===r.focus);
    (focus || $('spaceHeading')).focus({preventScroll:true});
    syncHeading();
  }
  function reset() {
    follow.hide();
    cancel();
    uploads.enter();
    stack.length=0;
    returnList=null;
    viewport.replaceChildren();
    groups.replaceChildren();
    $('spaceTabs').replaceChildren();
    if (visible) {
      visible=false;
      paintPage();
      anchor?.focus({preventScroll:true});
    }
    anchor=null;
  }
  function open(from) {
    if (!user || visible || model.pending || model.loggingOut) return;
    // A second visit from a work's download page must not discard the
    // previous folder, scroll offset or picks underneath that page.
    const previous=(model.fromSpace || searches.backTarget()==='space') && stack.length ? stack.slice() : null;
    reset();
    returnList=previous;
    anchor=from;
    visible=true;
    paintPage();
    push('me',{person:user});
  }
  function push(kind,extra={}) {
    if (!visible || collecting) return;
    remember();
    cancel();
    note();
    const r={kind,number:1,selected:new Map(),cursors:[''],...extra};
    if (isUploads(r)) Object.assign(r,{id:r.person.mid,filter:'0',sort:'latest',keyword:''});
    stack.push(r);
    uploads.enter(isUploads(r)?r.id:undefined);
    load(r);
  }
  function back() {
    if (collecting) { cancel();return; }
    if (model.pending || model.loggingOut) return;
    if (top()?.kind==='follow') {
      if (follow.back()) return;
      follow.hide();
    }
    note();
    if (stack.length<2) {
      const previous=returnList;
      reset();
      if (previous) {
        stack.push(...previous);
        anchor=$('account');
      }
      return;
    }
    cancel();
    stack.pop();
    resume();
  }
  function suspend(replace=false) {
    remember();
    follow.hide();
    cancel();
    uploads.enter();
    if (replace) returnList=null;
    visible=false;
    paintPage();
  }
  function resume() {
    if (!top() || !user) return false;
    const r=top();
    uploads.enter(isUploads(r)?r.id:undefined);
    visible=true;
    paintPage();
    if (r.loaded) {draw(r);restore(r);}
    else load(r);
    return true;
  }
  function retry(r) {
    if (!visible || top()!==r || collecting) return;
    if (!user?.mid) {reset();syncBiliSession();return;}
    cancel();
    if (isUploads(r)) uploads.remove(r.id);
    r.loaded=false;
    if (isUploads(r) && r.data?.error) {
      // Retrying a failed query need not reload the profile or lose picks on other pages.
      remember();
      r.reverse=null;
      r.data=null;
      load(r);
      return;
    }
    r.selected.clear();
    r.scroll=r.sideScroll=0;
    r.focus='';
    r.cursors=[''];
    r.number=1;
    r.data=null;
    r.groups=null;
    r.details=null;
    if (isUploads(r)) r.reloadSections=true;
    r.reverse=null;
    load(r);
  }
  function tabs(r) {
    const tabs=$('spaceTabs');
    let items=[];
    if (r.kind==='friends') items=[['following','关注'],['fans','粉丝']];
    if (r.kind==='subscriptions') items=[['anime','追番'],['drama','追剧']];
    tabs.replaceChildren();
    for (const [key,label] of items) {
      const el=action('',label,()=>{
        if (r.tab!==key) change(r,{tab:key,mode:key,filter:'',groups:null});
      });
      el.setAttribute('aria-pressed',String(r.tab===key));
      tabs.append(el);
    }
    show('spaceTabs',items.length);
  }
  function change(r,options) {
    if (collecting) return;
    r.sideScroll=options.tab?0:groups.scrollTop;
    cancel();
    Object.assign(r,{number:1,scroll:0,focus:'',loaded:false,data:null,cursors:['']},options);
    r.selected.clear();
    load(r);
  }
  function drawGroups(r) {
    const before=groups.scrollTop;
    groups.replaceChildren();
    for (const entry of r.groups || []) {
      if (entry.header) {
        groups.append(node('h2','',entry.header));
        continue;
      }
      const selected=r.mode===entry.mode && (r.filter||'')===(entry.filter||'') && (entry.id===undefined || entry.id===r.id);
      const el=action('spaceGroup','',()=>{
        if (!selected) change(r,{mode:entry.mode,filter:entry.filter||'',id:entry.id||r.id,groupCount:entry.count});
      });
      el.setAttribute('aria-pressed',String(selected));
      el.title=entry.name;
      el.append(node('span','',entry.name));
      if (entry.count!==undefined) el.append(node('small','',entry.count));
      groups.append(el);
    }
    show('spaceGroups',groups.childElementCount);
    groups.scrollTop=r.sideScroll ?? before;
  }
  function frame(r) {
    text('spaceHeading',titles[r.kind]);
    show('followSettings',r.kind==='follow');
    $('space').classList.toggle('withUploads',isUploads(r));
    show('spaceRefresh',r.kind!=='me');
    show('spaceLogout',r.kind==='me');
    $('spaceLogout').disabled=model.loggingOut;
    show('spaceManager',r.kind!=='me');
    tabs(r);
    drawGroups(r);
    $('spaceTools').inert=false;
    show('spaceTools',false);
    $('spaceRefresh').disabled=busy;
    viewport.className='spaceContent '+r.kind;
    viewport.replaceChildren();
  }
  function message(r,label,again=false,loading=false,target=viewport) {
    const box=node('div','spaceMessage');
    box.setAttribute('role','status');
    if (loading) box.append(node('div','spinner'));
    box.append(node('p','',label));
    if (again) box.append(action('subtle','重试',()=>retry(r)));
    target.replaceChildren(box);
  }
  function optional(kind,options) {
    return get(kind,options).catch(error=>{
      if (error==='cancelled') throw error;
      return null;
    });
  }
  async function profile(r) {
    const id=r.person.mid;
    if (!id) throw 'account';
    const [card,stats,plays]=await Promise.all([
      optional('card',{id}),optional('stats',{id}),optional('plays',{id})
    ]);
    const p={...r.person,...card,...stats,...plays};
    if (r.kind==='me') {
      const {name,face,level,vip}=user;
      Object.assign(p,{name:name || card?.name,face:face || card?.face,level:level ?? card?.level,vip:vip || card?.vip});
    }
    return p;
  }

  async function uploadPage(r,number) {
    if (r.keyword) {
      const ticket=r.pending;
      const active=()=>visible && top()===r && ticket===r.pending;
      const list=await uploads.fill(r.filter,partial=>{
        if (!active()) return false;
        const label=viewport.querySelector('.spaceMessage .spinner + p');
        if (label) label.textContent='正在读取投稿标题… '+partial.items.length+' / '+partial.total;
        return true;
      });
      if (!active()) throw 'cancelled';
      const hits=matchingUploads(list.items,r.keyword,r.sort), size=list.size;
      return {items:hits.slice((number-1)*size,number*size),total:hits.length,size,
        groups:list.groups,unfilteredTotal:list.total};
    }
    const query={id:r.id,filter:r.filter,order:r.sort==='popular'?'click':'pubdate'};
    if (r.sort!=='oldest') return get('uploads',{...query,page:number});
    // Reverse the correct range even if the final server page is short.
    const cache=r.reverse || (r.reverse=new Map());
    async function read(page) {
      if (!cache.has(page)) {
        const data=await get('uploads',{...query,page});
        if (r.reverse!==cache) throw 'cancelled';
        if (page!==1 && data.total!==cache.get(1)?.total) throw 'invalid';
        cache.set(page,data);
        for (const prior of cache.keys()) if (cache.size>3 && prior!==1) cache.delete(prior);
      }
      return cache.get(page);
    }
    const head=await read(1);
    const {total,size}=head;
    if (!Number.isSafeInteger(total) || !size) throw 'invalid';
    const end=total-(number-1)*size, start=Math.max(0,end-size);
    const items=[];
    for (let i=Math.floor(start/size);i*size<end;i++) {
      const chunk=await read(i+1);
      items.push(...chunk.items.slice(Math.max(0,start-i*size),end-i*size));
    }
    if (items.length!==Math.max(0,end-start)) throw 'invalid';
    return {...head,items:items.reverse()};
  }
  function sections(r,page) {
    // Retain the previous tabs if a refresh failed. The selected partition
    // must remain visible and usable while the user retries.
    if (!page || page.error) {
      if (r.sections) return;
    } else r.reloadSections=false;
    const total=page?.unfilteredTotal ?? page?.total ?? r.details?.uploads ?? r.person.uploads;
    r.sections=[{id:'0',name:'全部',count:total},...(page?.groups || []).filter(g=>g.id!=='0')];
    if (r.details && total!==undefined) r.details.uploads=total;
  }
  async function folders(r) {
    const [created,collected]=await Promise.all([get('folders'),optional('collected')]);
    const entries=created.groups.map(item=>({...item,mode:'favorites'}));
    if (collected) {
      let current=collected, pn=1;
      const seen=new Set();
      while (current) {
        const extra=current.groups.filter(item=>!seen.has(item.id));
        if (!extra.length) break;
        for (const item of extra) {
          seen.add(item.id);
          entries.push({...item,mode:item.season?'season':'favorites',collected:true});
        }
        if (!current.more || pn>=50) break;
        current=await optional('collected',{page:++pn});
      }
    }
    const first=entries.find(item=>item.id===r.id && item.mode===r.mode) || entries[0];
    r.groups=[];
    if (!first) {r.id='';r.groupCount=0;return;}
    for (const entry of entries) {
      if (entry.collected && !r.groups.at(-1)?.collected) r.groups.push({header:'订阅的收藏夹与合集'});
      r.groups.push(entry);
    }
    r.id=first.id;
    r.groupCount=first.count;
    r.mode=first.mode;
  }
  async function friends(r) {
    if (r.tab==='fans') {r.groups=[];return;}
    const tags=await optional('tags');
    r.groups=[{mode:'following',name:'全部关注',count:r.stats?.following}];
    for (const tag of tags?.groups || []) {
      r.groups.push({mode:'group',filter:tag.id,count:tag.count,name:tag.name});
    }
    if (r.mode==='black' || r.stats?.black) r.groups.push({mode:'black',name:'黑名单',count:r.stats?.black});
  }
  function fetchPage(r,number,cursor=r.cursors[number-1]) {
    if (isUploads(r)) return uploadPage(r,number);
    return get(r.mode || r.kind,{id:r.id,filter:r.filter,page:number,cursor});
  }
  async function load(r) {
    if (r.kind==='follow') {
      busy=false;
      frame(r);
      follow.open(r);
      return;
    }
    busy=true;
    const current=++serial;
    r.pending=current;
    const active=()=>visible && r===top() && r.pending===current;
    const gallery=isUploads(r) && viewport.querySelector('.spaceGallery');
    const input=gallery && $('spaceSearch'), original=input?.value;
    if (gallery) {
      $('spaceRefresh').disabled=true;
      $('spaceTools').inert=true;
      message(r,'正在读取…',false,true,gallery);
      viewport.scrollTop=r.atVideos?videosTop():(r.scroll||0);
    } else {
      frame(r);
      $('spaceHeading').focus({preventScroll:true});
      message(r,'正在读取…',false,true);
    }
    try {
      if (r.kind==='me') {
        r.details=await profile(r);
      } else if (isUploads(r)) {
        const [details,page,all]=await Promise.all([
          r.kind==='creator' && !r.details?profile(r):r.details,
          uploadPage(r,r.number).catch(error=>{
            if (error==='cancelled') throw error;
            return {error,items:[]};
          }),
          (!r.sections || r.reloadSections) && r.filter!=='0'?optional('uploads',{id:r.id,filter:'0'}):null
        ]);
        if (!active()) return;
        if (all) uploads.prime('0',all);
        if (!r.keyword) uploads.prime(r.filter,r.sort==='latest' && r.number===1?page:r.reverse?.get(1));
        if (details && !r.details) visit(details);
        r.details=details;
        r.data=page;
        sections(r,r.filter==='0'?page:all);
      } else if (r.kind==='recent') {
        r.data={items:visits};
      } else {
        if (r.kind==='favorites' && !r.groups) await folders(r);
        if (r.kind==='friends' && !r.groups) await friends(r);
        if (r.kind==='favorites' && !r.id) r.data={items:[],total:0};
        else {
          const page=await fetchPage(r,r.number);
          if (!active()) return;
          r.data=page;
          if (page.cursor) r.cursors[r.number]=page.cursor;
        }
      }
      if (!active()) return;
      r.loaded=true;
      busy=false;
      // A slow submission must not overwrite a newer query being typed.
      const editing=input && input===document.activeElement && input.value!==original;
      if (editing) {r.draft=input.value;r.focus='search';}
      draw(r);
      restore(r);
      if (editing) $('spaceSearch').oninput();
    } catch(error) {
      if (error==='cancelled' || !active()) return;
      busy=false;
      frame(r);
      message(r,errors[error] || errors.network,true);
      if (r.number>1) drawTools(r);
    }
  }
  const quantity=n=>!Number.isFinite(n)?'—':n>=1e8?Math.round(n/1e7)/10+'亿':n>=1e4?Math.round(n/1e3)/10+'万':String(n);
  function day(t) {
    if (!t) return '';
    const d=new Date(t*1000);
    return isNaN(d)?'':[d.getFullYear(),...([d.getMonth()+1,d.getDate()].map(n=>String(n).padStart(2,'0')))].join('-');
  }
  function profileHead(r,p) {
    const panel=node('div','spaceHero');
    if (p.banner) picture(panel,p.banner);
    const row=node('div','spaceIdentity');
    row.append(portrait(node('span','avatar'),p));
    const details=node('div','spaceIdentityText'), line=node('div','spaceName');
    const heading=node('h2','',p.name || 'bilibili 用户');
    heading.title=heading.textContent;
    line.append(heading);
    if (p.level!==undefined) line.append(node('span','spaceLevel','LV'+p.level));
    if (p.vip) line.append(node('span','spaceVip',p.vip));
    if (r.kind==='creator' && p.follows) line.append(node('span','spaceFollow','已关注'));
    details.append(line);
    if (p.bio) {
      const intro=node('p','',p.bio);
      intro.title=p.bio;
      details.append(intro);
    }
    if (r.kind==='creator' && p.mid) {
      const uid=node('div','spaceUID');
      const copy=action('spaceCopy','',()=>post('copyBiliUid',{id:p.mid}));
      copy.setAttribute('aria-label','复制 UID');
      copy.title='复制 UID';
      copy.append(icon('copy'));
      uid.append(node('span','','UID '+p.mid),copy);
      details.append(uid);
    }
    row.append(details);
    panel.append(row);
    viewport.append(panel);
  }
  function profileContent(r) {
    const me=r.kind==='me', p=r.details;
    profileHead(r,p);
    const content=node('div','spaceProfile');
    const stats=node('div','spaceStats');
    const stat=(key,label,link)=>{
      const el=link?action('spaceStat','',link):node('div','spaceStat');
      el.dataset.key=key==='uploads'?'uploadCount':key;
      const count=node('strong','',quantity(p[key]));
      count.title=p[key]===undefined?'暂未获取':String(p[key]);
      el.append(count,node('span','',label));
      stats.append(el);
    };
    content.append(stats);
    if (me) {
      const list=mode=>()=>push('friends',{tab:mode,mode,stats:p});
      const mine=()=>push('uploads',{person:p});
      stat('following','关注数',list('following'));
      stat('fans','粉丝数',list('fans'));
      stat('uploads','投稿数',mine);
      stat('likes','获赞数');
      const links=node('div','spaceLinks');
      for (const [kind,symbol] of [['follow','live'],['subscriptions','heart'],['updates','bell'],['favorites','star'],
        ['feed','feed'],['later','later'],['recent','visits'],['history','history']]) {
        const el=action('spaceShortcut','',()=>push(kind,kind==='subscriptions'?{tab:'anime',mode:'anime'}:{}));
        el.dataset.key=kind;
        el.append(icon(symbol),node('span','',titles[kind]));
        links.append(el);
      }
      content.append(links);
      if ([p.following,p.fans,p.uploads,p.likes].every(v=>v===undefined)) {
        content.append(action('link spaceRetry','重新读取资料',()=>retry(r)));
      }
    } else {
      stat('following','关注');
      stat('fans','粉丝');
      stat('likes','获赞');
      stat('views','播放');
      stat('uploads','投稿',()=>scrollToVideos());
    }
    viewport.append(content);
  }
  function syncHeading() {
    const r=top();
    if (!visible || r?.kind!=='creator') return;
    const hero=viewport.querySelector('.spaceHero');
    const label=hero && viewport.scrollTop>=hero.offsetHeight?(r.details?.name || r.person?.name || titles.creator):titles.creator;
    if ($('spaceHeading').textContent!==label) text('spaceHeading',label);
  }
  viewport.addEventListener('scroll',syncHeading,{passive:true});
  function videosTop() {
    // A sticky rail's live position no longer tells us where the first row starts.
    const heading=viewport.querySelector('.spacePublications');
    return heading?Math.round(heading.getBoundingClientRect().bottom-viewport.getBoundingClientRect().top+viewport.scrollTop):0;
  }
  function scrollToVideos() {
    const bar=viewport.querySelector('.spaceLibrary');
    if (bar) viewport.scrollTop+=bar.getBoundingClientRect().top-viewport.getBoundingClientRect().top;
  }
  function refine(r,options) {
    if (collecting || r!==top()) return;
    const previousScroll=Math.min(viewport.scrollTop,videosTop());
    remember();
    cancel(!options.filter && !!(options.keyword ?? r.keyword));
    if (!options.sort) r.selected.clear();
    Object.assign(r,{number:1,scroll:previousScroll,focus:'',loaded:false,reverse:null,data:null},options);
    load(r);
  }
  function highlight(el,title,keyword) {
    // Treat punctuation and HTML-looking titles as plain text.
    if (!keyword) {el.textContent=title;return;}
    const parts=title.split(keyword);
    el.append(parts[0]);
    for (let i=1;i<parts.length;i++) el.append(node('mark','',keyword),parts[i]);
  }
  function fitSuggestions() {
    const list=$('spaceSuggestions');
    if (!list || list.hidden) return;
    const room=viewport.getBoundingClientRect().bottom-list.getBoundingClientRect().top-8;
    list.style.maxHeight=Math.max(54,Math.floor(room))+'px';
  }
  viewport.addEventListener('scroll',fitSuggestions,{passive:true});
  window.addEventListener('resize',fitSuggestions);
  function uploadSearch(r) {
    const search=node('div','filter'), input=node('input');
    const list=node('div','spaceSuggestions');
    list.id='spaceSuggestions';
    list.setAttribute('role','listbox');
    list.setAttribute('aria-label','相关投稿');
    list.hidden=true;
    input.id='spaceSearch';
    input.type='search';
    input.autocomplete='off';
    input.maxLength=64;
    input.placeholder='搜索投稿';
    input.value=r.draft ?? r.keyword;
    delete r.draft;
    input.dataset.key='search';
    input.setAttribute('aria-label','搜索该 UP 主的投稿标题');
    input.setAttribute('role','combobox');
    input.setAttribute('aria-autocomplete','list');
    input.setAttribute('aria-controls',list.id);
    input.setAttribute('aria-expanded','false');
    let timer, revision=0, composing=false, selected=-1, hits=[];
    function close() {
      clearTimeout(timer);
      revision++;
      hits=[];
      selected=-1;
      list.hidden=true;
      list.replaceChildren();
      input.setAttribute('aria-expanded','false');
      input.removeAttribute('aria-activedescendant');
    }
    function choose(index,scroll=false) {
      const option=list.children[index];
      list.children[selected]?.setAttribute('aria-selected','false');
      selected=index;
      option.setAttribute('aria-selected','true');
      input.setAttribute('aria-activedescendant',option.id);
      if (scroll) option.scrollIntoView({block:'nearest'});
    }
    function openHit(item) {
      if (!item?.url || !visible || top()!==r || collecting) return;
      r.draft=input.value;
      close();
      openWorks([item.url]);
    }
    function preview() {
      close();
      const keyword=input.value.trim();
      if (!keyword || composing || !visible || r!==top() || (busy && !r.keyword) || collecting) return;
      const token=revision;
      const active=()=>token===revision && input.isConnected && visible && top()===r && !collecting;
      const render=(data,error)=>{
        if (!active()) return false;
        const previous=hits[selected];
        hits=matchingUploads(data.items,keyword,r.sort).filter(item=>item.url).slice(0,10);
        selected=-1;
        input.removeAttribute('aria-activedescendant');
        list.replaceChildren();
        hits.forEach((item,i)=>{
          const option=node('div','spaceSuggestion');
          option.id='spaceSuggestion'+i;
          option.setAttribute('role','option');
          option.setAttribute('aria-selected','false');
          option.title=item.title;
          // Keep the first match visible even when a long title is clipped
          // on either side in a narrow window.
          const at=item.title.indexOf(keyword), after=node('span');
          highlight(after,item.title.slice(at+keyword.length),keyword);
          option.append(node('span','',item.title.slice(0,at)),node('mark','',keyword),after);
          option.onpointermove=()=>{if (selected!==i) choose(i);};
          option.onclick=()=>openHit(item);
          list.append(option);
          if (item===previous) choose(i);
        });
        const more=data.items.length!==data.total;
        const status=error?(errors[error] || errors.network):more?
          '正在读取投稿标题… '+(data.total===undefined?'':data.items.length+' / '+data.total):
          !hits.length?'没有找到匹配的投稿':'';
        if (status) {
          const message=node('p','',status);
          message.setAttribute('role','status');
          list.append(message);
        }
        list.hidden=false;
        input.setAttribute('aria-expanded','true');
        fitSuggestions();
        return true;
      };
      const data=uploads.section(r.filter);
      render(data);
      if (data.items.length!==data.total) timer=setTimeout(async()=>{
        if (!active()) return;
        // A request shared with the previous input may have completed
        // during the debounce, before this input subscribed to updates.
        if (data.items.length===data.total) {render(data);return;}
        try {await uploads.fill(r.filter,render);}
        catch (error) {if (error!=='cancelled') render(data,error);}
      },150);
    }
    const submit=()=>{
      if (composing) return;
      close();
      const keyword=input.value.trim();
      if (keyword!==r.keyword) refine(r,{keyword,focus:'search'});
    };
    input.onkeydown=e=>{
      if (e.isComposing || composing) return;
      if (e.key==='Enter') {
        e.preventDefault();
        if (selected>=0) openHit(hits[selected]);
        else submit();
      } else if (e.key==='Escape' && !list.hidden) {
        e.preventDefault();e.stopPropagation();close();
      } else if (e.key==='ArrowUp' || e.key==='ArrowDown') {
        if (list.hidden) preview();
        if (!hits.length) return;
        e.preventDefault();
        const down=e.key==='ArrowDown';
        choose(selected<0?(down?0:hits.length-1):(selected+(down?1:-1)+hits.length)%hits.length,true);
      }
    };
    input.oninput=e=>{
      if (composing || e?.isComposing) return;
      if (!input.value && r.keyword) submit();
      else preview();
    };
    input.addEventListener('compositionstart',()=>{composing=true;close();});
    input.addEventListener('compositionend',()=>{composing=false;input.oninput();});
    input.onclick=()=>{if (list.hidden) preview();};
    input.onblur=close;
    list.onmousedown=e=>e.preventDefault();
    const go=action('spaceFind','',submit);
    go.title='搜索投稿 (Enter)';
    go.setAttribute('aria-label','搜索投稿');
    go.append(icon('search'));
    search.append(go,input,list);
    return search;
  }
  function uploadControls(r) {
    const library=node('div','spaceLibrary');
    const controls=node('div','spaceFilters');
    const sort=node('select');
    sort.id='spaceOrder';
    sort.dataset.key='order';
    sort.setAttribute('aria-label','投稿排序');
    for (const [value,label] of [['latest','最新发布'],['oldest','最早发布'],['popular','最多播放']]) {
      sort.append(new Option(label,value));
    }
    sort.value=r.sort;
    if (r.keyword) sort.title='相关性相同时的排序方式';
    sort.onchange=()=>refine(r,{sort:sort.value,focus:'order'});
    controls.append(uploadSearch(r),sort);
    const heading=node('h2','spacePublications','投稿视频');
    const total=r.data.total;
    if (total!==undefined) heading.append(node('span','',total));
    const tabs=node('div','spaceCategories');
    tabs.setAttribute('role','group');
    tabs.setAttribute('aria-label','投稿分区');
    for (const entry of r.sections) {
      const el=action('spaceCategory','',()=>{
        if (r.filter!==entry.id) refine(r,{filter:entry.id,focus:el.dataset.key});
      });
      el.dataset.key='category'+entry.id;
      el.setAttribute('aria-pressed',String(entry.id===r.filter));
      el.append(node('span','',entry.name));
      if (entry.count!==undefined) el.append(node('small','',entry.count));
      tabs.append(el);
    }
    tabs.onwheel=e=>{
      if (e.ctrlKey || Math.abs(e.deltaX)>Math.abs(e.deltaY) || tabs.scrollWidth<=tabs.clientWidth) return;
      const before=tabs.scrollLeft;
      tabs.scrollLeft+=e.deltaY;
      if (before!==tabs.scrollLeft) e.preventDefault();
    };
    const rail=node('div','spaceRail'), gallery=node('div','spaceGallery');
    rail.append(tabs);
    library.append(controls,heading,rail,gallery);
    viewport.append(library);
    tabs.scrollLeft=r.tabScroll || 0;
    const chosen=tabs.querySelector('[aria-pressed=true]');
    if (chosen) {
      const offset=chosen.offsetLeft-tabs.scrollLeft;
      if (offset<0 || offset+chosen.offsetWidth>tabs.clientWidth) tabs.scrollLeft=chosen.offsetLeft;
    }
    return gallery;
  }
  function author(person,card=false) {
    const el=action(card?'spacePerson':'spaceAuthor','',()=>push('creator',{person}));
    el.dataset.key='up'+person.mid;
    el.title='查看 '+person.name+' 的主页';
    const who=node('span','spacePersonText');
    who.append(node('strong','',person.name));
    if (card && person.bio) who.append(node('span','',person.bio));
    el.append(portrait(node('span','avatar'),person),who);
    return el;
  }
  function draw(r) {
    frame(r);
    if (r.kind==='me' || r.kind==='creator') profileContent(r);
    if (r.kind==='me') return;
    if (r.kind==='recent') r.data.items=visits;
    const target=isUploads(r)?uploadControls(r):viewport;
    const items=r.data.items;
    if (r.data.error) {
      message(r,errors[r.data.error] || errors.network,true,false,target);
    } else if (!items.length) {
      const label=r.kind==='favorites' && !r.id?'暂无收藏夹':r.number>1?'这一页没有更多内容了。':
        r.kind==='recent'?'暂无访问记录':r.kind==='feed'?'本页暂无视频动态':r.kind==='updates'?'本页暂无追更动态':
        r.kind==='history'?'暂无视频观看记录':isPeople(r)?'这个分组还没有用户':
        r.keyword?'没有找到匹配的投稿':isUploads(r)?'暂无投稿':'暂无作品';
      message(r,label,false,false,target);
    } else {
      const list=node('div',isPeople(r)?'spacePeople':'spaceWorks');
      items.forEach((item,index)=>list.append(isPeople(r)?author(item,true):work(r,item,index)));
      target.append(list);
      checkSaved();
    }
    drawTools(r);
  }

  function work(r,item,index) {
    const el=node('article','spaceWork');
    const cover=action('spaceCover','',event=>{
      if (!item.url || busy || collecting) return;
      const selected=r.selected.has(item.url), multiple=event.ctrlKey || event.metaKey;
      const remove=selected && (multiple || r.selected.size===1);
      if (!multiple) r.selected.clear();
      if (remove) r.selected.delete(item.url);
      else if (r.selected.size<1000) r.selected.set(item.url,r.number*100+index);
      else note(errors.limit);
      updateChoice(r);
    });
    cover.dataset.key='cover'+index;
    cover.setAttribute('aria-label','选择 '+item.title);
    cover.title=item.url?'单击选中，按住 Ctrl 可多选':'作品已失效或不支持下载';
    cover.append(icon('video'));
    picture(cover,item.cover,true);
    const tick=node('span','spaceTick');
    tick.append(icon('check'));
    cover.append(tick);
    if (item.duration) cover.append(node('span','spaceTime',typeof item.duration==='number'?time(item.duration):item.duration));
    const textBox=node('div','spaceCaption');
    const title=action('spaceWorkTitle','',()=>openWorks([item.url]));
    highlight(title,item.title,r.keyword);
    title.title=item.url?'打开下载页\n'+item.title:cover.title;
    title.dataset.key='title'+index;
    title.disabled=cover.disabled=!item.url;
    textBox.append(title);
    if (item.detail) textBox.append(node('p','spaceDetail',item.detail));
    if (item.category) textBox.append(node('p','spaceLine',item.category));
    const meta=[];
    if (!item.url) meta.push('暂不可下载');
    else if (r.kind==='subscriptions') meta.push(item.progress || '尚未观看',item.update);
    else if (r.kind==='favorites' && item.date) meta.push('收藏于 '+day(item.date));
    else if (isUploads(r) || r.kind==='feed' || r.kind==='updates') meta.push(item.views!==undefined?quantity(item.views)+' 播放':'',day(item.date));
    else if (r.kind==='history') {
      meta.push(item.position===-1?'已看完':item.position?'看到 '+time(item.position):'',item.update,day(item.date));
    }
    const line=meta.filter(Boolean).join(' · ');
    if (line) textBox.append(node('p','spaceLine',line));
    if (item.author) {
      const by=author(item.author);
      by.dataset.key='author'+index;
      textBox.append(by);
    }
    el.append(cover,textBox);
    return el;
  }
  function pages(r) {
    const data=r.data || {}, total=data.total ?? r.groupCount;
    const count=total!==undefined?Math.ceil(total/(data.size||20)):0;
    const hasNext=usesCursor(r)?!!data.cursor && !r.cursors.slice(0,r.number).includes(data.cursor):
      count?r.number<count:!!data.more;
    return {count,hasNext};
  }
  function drawTools(r) {
    const {count,hasNext}=pages(r), people=isPeople(r), empty=!r.data?.items?.length;
    show('spaceChoice',!people && !empty);
    show('spaceDownloads',!people && !empty);
    show('spacePages',hasNext || r.number>1);
    show('spaceTools',(!people && !empty) || hasNext || r.number>1);
    $('spacePrev').disabled=r.number<=1;
    $('spaceNext').disabled=!hasNext || (empty && !usesCursor(r));
    const numbers=$('spaceNumbers');
    numbers.replaceChildren();
    const numbered=isUploads(r) && count>1;
    show('spaceNumbers',numbered);
    numbers.classList.toggle('withJump',count>7);
    if (numbered) {
      const active=r.number;
      const nearby=new Set([1,active-1,active,active+1,count]);
      if (active===1) nearby.add(3);
      if (active===count) nearby.add(count-2);
      let last=0;
      for (const n of [...nearby].filter(i=>i>=1 && i<=count).sort((a,b)=>a-b)) {
        if (n-last>1) numbers.append(node('span','','…'));
        const el=action('',String(n),()=>changePage(n));
        el.setAttribute('aria-label','第 '+n+' 页');
        if (n===active) el.setAttribute('aria-current','page');
        numbers.append(el);
        last=n;
      }
    }
    $('spacePage').value=String(r.number);
    $('spacePage').readOnly=!count;
    $('spacePage').title=count?'输入页码并按回车跳转':'当前页';
    text('spacePageCount',count?' / '+count+' 页':'页');
    if (!people && !empty) updateChoice(r);
  }
  function updateChoice(r) {
    const items=r.data.items, valid=items.filter(item=>item.url);
    const chosen=valid.filter(item=>r.selected.has(item.url));
    viewport.querySelectorAll('.spaceCover').forEach((el,i)=>{
      el.setAttribute('aria-pressed',String(r.selected.has(items[i].url)));
    });
    $('spaceAll').disabled=!valid.length;
    $('spaceAll').checked=valid.length>0 && chosen.length===valid.length;
    $('spaceAll').indeterminate=chosen.length>0 && chosen.length<valid.length;
    const n=r.selected.size;
    $('spaceSelected').disabled=!n;
    $('spaceEntire').disabled=!valid.length && !pages(r).hasNext && r.number===1;
    $('spaceEntire').title='读取当前列表的全部页面，在下载页确认';
    text('spaceCount',isUploads(r)?'已选 '+n+' 项':n?'已选 '+n:'Ctrl 多选');
    $('spaceCount').title='点击封面选择作品，按住 Ctrl 可跨页多选。点击标题进入下载页。';
  }
  function changePage(page) {
    const r=top();
    if (!r || busy || collecting) return;
    const {count,hasNext}=pages(r);
    $('spacePage').value=String(r.number);
    if (!Number.isSafeInteger(page) || page<1 || page>(count || r.number+Number(hasNext)) || page===r.number) return;
    r.sideScroll=groups.scrollTop;
    if (isUploads(r)) {
      r.tabScroll=viewport.querySelector('.spaceCategories')?.scrollLeft || 0;
      r.atVideos=true;
    }
    r.scroll=0;
    r.focus='';
    r.number=page;
    r.loaded=false;
    r.data=null;
    load(r);
  }
  function setCollecting(active) {
    collecting=active;
    show('spaceCollect',active);
    $('spaceTools').hidden=active;
    $('spaceRefresh').disabled=$('spaceManager').disabled=active;
    for (const part of [viewport,groups,$('spaceTabs')]) part.inert=active;
    if (active) $('spaceStop').focus();
    else $('spaceEntire').focus({preventScroll:true});
  }
  async function collect(r) {
    if (collecting || busy) return;
    const {count}=pages(r);
    if ((r.data.total ?? r.groupCount)>1000) {note(errors.limit);return;}
    if (r.kind==='later' && r.data.all) {
      if (!r.data.all.length) {note('当前列表没有可下载的作品。');return;}
      openWorks([...new Set(r.data.all)]);
      return;
    }
    const urls=new Set(), seen=new Set();
    let cursor='', index=1;
    setCollecting(true);
    try {
      for (;;) {
        $('spaceCollect').firstElementChild.textContent='正在读取第 '+index+' 页'+(count?'，共 '+count+' 页':'');
        const cached=index===r.number && (!usesCursor(r) || cursor===r.cursors[index-1]);
        const data=cached?r.data:await fetchPage(r,index,cursor);
        if (!visible || r!==top() || !collecting) return;
        for (const item of data.items) if (item.url) urls.add(item.url);
        if (urls.size>1000) throw 'limit';
        if (!data.items.length && !usesCursor(r)) {
          if (count && index<=count) throw 'invalid';
          break;
        }
        if (usesCursor(r)) {
          if (!data.cursor || seen.has(data.cursor)) break;
          cursor=data.cursor;
          seen.add(cursor);
        } else if (count?index>=count:!data.more) break;
        if (++index>100) throw 'limit';
      }
      if (!urls.size) {note('当前列表没有可下载的作品。');return;}
      setCollecting(false);
      openWorks([...urls]);
    } catch(error) {
      if (error!=='cancelled') note(errors[error] || errors.network);
    } finally {
      if (collecting && top()===r) setCollecting(false);
    }
  }
  $('spaceBack').onclick=back;
  $('spaceRefresh').onclick=()=>top()?.kind==='follow'?follow.refresh():retry(top());
  $('spaceManager').onclick=()=>openManager(top()?.kind==='follow');
  $('spaceStop').onclick=cancel;
  $('spacePrev').onclick=()=>changePage(top().number-1);
  $('spaceNext').onclick=()=>changePage(top().number+1);
  $('spacePage').onfocus=e=>e.target.select();
  $('spacePage').onkeydown=e=>{
    if (e.key==='Enter' && !e.isComposing && !e.target.readOnly) changePage(Number(e.target.value));
  };
  $('spacePage').onblur=e=>{if (top()) e.target.value=String(top().number);};
  $('spaceAll').onchange=e=>{
    const r=top(), checked=e.target.checked;
    r.data.items.forEach((item,index)=>{
      if (!item.url) return;
      if (!checked) r.selected.delete(item.url);
      else if (r.selected.size<1000) r.selected.set(item.url,r.number*100+index);
      else note(errors.limit);
    });
    updateChoice(r);
  };
  $('spaceSelected').onclick=()=>{
    const pairs=[...top().selected].sort((a,b)=>a[1]-b[1]);
    if (pairs.length) openWorks(pairs.map(([url])=>url));
  };
  $('spaceEntire').onclick=()=>collect(top());
  function keydown(e) {
    if (top()?.kind==='follow') {
      if (!follow.keydown(e) && e.key==='Escape') {e.preventDefault();back();}
      return;
    }
    const input=$('spaceSearch');
    if (e.ctrlKey && e.key.toLowerCase()==='f' && input && !collecting) {
      e.preventDefault();input.focus({preventScroll:true});input.select();
    } else if (e.key==='Escape') {
      e.preventDefault();
      if (input && e.target===input && input.value) {input.value='';input.oninput();}
      else back();
    } else if (e.ctrlKey && e.key.toLowerCase()==='a' && e.target!==$('spacePage') && e.target!==input &&
      !busy && !collecting && $('spaceAll').getClientRects().length) {
      e.preventDefault();
      if (!$('spaceAll').checked) $('spaceAll').click();
    }
  }
  return {get visible(){return visible;},get visitsPending(){return visitsPending;},clearVisits,
    open,showUser,reset,receive,checkSaved,suspend,resume,keydown,follow};
}
