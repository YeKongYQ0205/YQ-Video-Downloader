'use strict';

function followElapsed(start,now=Math.floor(Date.now()/1000)) {
  const t=Math.max(0,now-start);
  return [Math.floor(t/3600),Math.floor(t/60)%60,t%60].map(n=>String(n).padStart(2,'0')).join(':');
}
function followList(items,tab,query) {
  const q=query.trim().toLowerCase();
  const score=u=>(u.rule.star?2:0)+(u.state==='online'?1:0);
  return items.filter(u=>(tab!=='online'||u.state==='online') && (tab!=='plans'||u.rule.plan) &&
    (!q||u.mid.includes(q)||u.name.toLowerCase().includes(q))).sort((a,b)=>score(b)-score(a));
}
function followBadge(u,job) {
  const r=u.rule;
  if (job) {
    if (job.phase==='starting') return '正在连接';
    if (job.phase==='reconnecting') return '重连中';
    if (job.phase==='saving') return '保存中';
    return r.plan==='once'?'预约录制中':r.plan==='always'?'自动录制中':'录制中';
  }
  if (u.message) return u.message.includes('本场没有符合设置的可用画质')?'无匹配画质，已跳过':u.message;
  if (r.stopped===u.room+'@'+u.start) return '本场已停止';
  if (r.plan==='always') return '每场自动录制';
  if (r.plan==='once') return r.bound?'仅录本场':'已预约';
  return '';
}
function followReminderDue(never,last,now=Date.now()) {
  const time=Number(last);
  return !never && (!Number.isFinite(time) || time<=0 || time>now || now-time>=86400000);
}
const followQualities=[['best','最高可用'],['10000','原画'],['400','蓝光'],['250','超清'],['150','高清'],['80','流畅']];
const followSegments=[1,5,10,15,30,60].map(n=>[String(n*60),n+' 分钟']);
const firstGrade=settings=>settings.priority.find(g=>g.enabled)?.id||'';
const gradeName=id=>followQualities.find(q=>q[0]===id)?.[1]||'未启用';
function followPreview(user,settings,overrides,root) {
  return {
    quality:overrides.quality||user.rule.quality||firstGrade(settings),
    segment:overrides.segment||user.rule.segment||settings.segment,
    folder:overrides.folder||user.rule.folder||settings.folder||root
  };
}
function followBatchRequest(users,{quality,segment,ticket}) {
  return {
    mode:'batch',records:users.map(u=>u.mid),
    followSessions:Object.fromEntries(users.map(u=>[u.mid,u.room+'@'+u.start])),
    followEdit:{quality,segment,ticket}
  };
}
if (typeof module!=='undefined') module.exports={followElapsed,followList,followBadge,followReminderDue,followPreview,followBatchRequest};

// A space visit keeps only local view choices. The engine owns all plans,
// including the ones monitored while this page is closed or in the tray.
function initFollowLive({viewport,node,action,icon,picture,portrait,openManager,owner}) {
  const header=$('followTop'),bar=$('followBar'),globalButton=$('followSettings');
  const dialog=$('followDialog'),panel=$('followPanel'),controls=$('followControls'),reminder=$('followReminder');
  const reminderKey='followReminderShownAt';
  let lastReminder,sequence=0;
  const tabs=[['all','全部关注'],['online','正在直播'],['plans','录制计划']];
  const items=new Map(),cards=new Map();
  let route,id,settings,error,loading,progress,editor,timer,frame,pending,total;
  const activeJob=u=>u.room && liveUI.state.current({livePlatform:'bilibili',liveID:u.room});
  const canPick=u=>u?.state==='online'&&!activeJob(u)&&!error;
  const send=(name,data)=>post(name,{id,...data});
  const edit=(mode,record,data)=>send('followEdit',{mode,record,...data});
  const refresh=()=>{if (route&&!editor) send('followView',{mode:'refresh'});};
  const labeled=(button,label)=>{button.title=label;button.setAttribute('aria-label',label);return button;};
  const title=label=>{text('spaceHeading',label);$('spaceHeading').focus({preventScroll:true});};
  function open(r) {
    id=owner();
    route=r;
    route.tab ||= 'all';
    route.query ||= '';
    route.limit ||= 48;
    route.restore=route.scroll||0;
    total=0;
    loading=true;
    error=progress='';
    pending=false;
    items.clear();
    listPage();
    send('followView',{mode:'open'});
    timer=setInterval(updateTimers,1000);
  }
  function hide() {
    if (!route) return;
    send('followView',{mode:'close'});
    clearInterval(timer);
    cancelAnimationFrame(frame);
    dismissDialog();
    if (reminder.open) reminder.close();
    route=editor=frame=settings=null;
    cards.clear();
    items.clear();
    for (const el of [header,bar,globalButton]) el.hidden=true;
    header.replaceChildren();
    bar.replaceChildren();
  }
  function dismissDialog() {
    if (dialog.open) dialog.close();
    panel.replaceChildren();
    controls.replaceChildren();
  }
  function back() {
    if (!editor) return false;
    if (editor.saving || editor.picking) return true;
    const source=editor.mid;
    editor=null;
    if (source) {
      dismissDialog();
      draw();
    } else {
      listPage();
      viewport.scrollTop=route.scroll;
    }
    const target=source==='batch'?bar.querySelector('.primary'):source?cards.get(source)?.querySelector('.followEdit'):globalButton;
    (target||$('spaceHeading')).focus({preventScroll:true});
    return true;
  }
  function keydown(e) {
    if (e.isComposing) return true;
    if (!route||editor) return false;
    const search=$('followSearch');
    if (e.ctrlKey && e.key.toLowerCase()==='f') {
      e.preventDefault();search.focus();search.select();
    } else if (e.key==='Escape' && search===e.target && search.value) {
      e.preventDefault();search.value='';search.oninput();
    } else return false;
    return true;
  }
  function listPage() {
    title('关注主播');
    show('spaceRefresh',true);
    show('spaceManager',true);
    show('followSettings',true);
    header.hidden=bar.hidden=false;
    const nav=node('div','followTabs');
    nav.setAttribute('role','group');
    nav.setAttribute('aria-label','筛选关注主播');
    for (const [key,label] of tabs) {
      const b=action('',label,()=>{
        route.tab=key;
        route.limit=48;
        viewport.scrollTop=0;
        draw();
      });
      b.dataset.tab=key;
      b.append(node('small'));
      nav.append(b);
    }
    const search=node('label','followSearchBox'),input=node('input');
    input.id='followSearch';
    input.type='search';
    input.placeholder='搜索昵称或 UID';
    input.setAttribute('aria-label','搜索昵称或 UID');
    input.maxLength=64;
    input.value=route.query;
    input.oninput=()=>{
      route.query=input.value;
      route.limit=48;
      viewport.scrollTop=0;
      draw();
    };
    search.append(icon('search'),input);
    header.replaceChildren(nav,search);
    const status=node('div','followStatus'),grid=node('div','followGrid');
    status.setAttribute('role','status');
    const more=action('followMore','加载更多',expand);
    cards.clear();
    viewport.replaceChildren(status,grid,more);
    draw();
  }
  function expand() {
    route.limit+=48;
    draw();
  }
  viewport.addEventListener('scroll',()=>{
    if (route&&!editor && viewport.scrollHeight-viewport.scrollTop-viewport.clientHeight<320 &&
        !viewport.querySelector('.followMore').hidden) expand();
  },{passive:true});
  function schedule() {
    if (route && !editor && !frame) frame=requestAnimationFrame(()=>{
      frame=null;
      if (route&&!editor) draw();
    });
  }
  function updateTimers() {
    if (!route||document.hidden) return;
    for (const timer of viewport.querySelectorAll('.followTime')) timer.textContent=followElapsed(+timer.dataset.start);
  }
  function start(records) {
    if (pending||!records.length) return;
    pending=true;
    send('followStart',{records});
    drawBar();
  }
  function drawBar() {
    const n=route.selected.size;
    const key=[n,pending,loading,!!error].join('/');
    if (bar.dataset.key===key && bar.childElementCount) return;
    bar.dataset.key=key;
    if (!n) {
      bar.replaceChildren(node('p','','预约只录下一场，下播后自动取消。每场自动录制可在主播卡片的「设置」中开启。'));
      return;
    }
    const clear=action('quiet','取消选择',()=>{route.selected.clear();draw();});
    const record=action('primary','录制选中项',()=>{
      if (pending || editor) return;
      const targets=[...route.selected.keys()].map(mid=>items.get(mid));
      if (!targets.length||!targets.every(canPick)) {draw();note('直播状态已变化，请重新选择。');return;}
      configure('batch',targets);
    });
    record.setAttribute('aria-haspopup','dialog');
    record.disabled=pending||loading||!!error;
    bar.replaceChildren(node('strong','','已选 '+n+' 位主播'),clear,record);
  }
  function booked() {
    let last=lastReminder;
    try {last??=localStorage.getItem(reminderKey);} catch {}
    const now=Date.now();
    if (!followReminderDue(settings.neverRemind,last,now) || reminder.open) {
      if (!reminder.open) note('已预约。',true);
      return;
    }
    note();
    reminder.showModal();
    lastReminder=now;
    try {localStorage.setItem(reminderKey,String(now));} catch {}
  }
  $('followAcknowledge').onclick=()=>reminder.close();
  $('followDismiss').onclick=back;
  dialog.oncancel=e=>{e.preventDefault();back();};
  function draw() {
    const people=[...items.values()];
    const filtered=followList(people,route.tab,route.query);
    if (!loading && !error && items.size>=total) {
      for (const mid of route.selected.keys()) if (!canPick(items.get(mid))) route.selected.delete(mid);
    }
    for (const b of header.querySelectorAll('[data-tab]')) {
      const key=b.dataset.tab;
      b.setAttribute('aria-pressed',String(key===route.tab));
      b.lastChild.textContent=key==='all'?items.size:people.filter(u=>key==='plans'?u.rule.plan:u.state==='online').length;
    }
    globalButton.disabled=!settings;
    $('spaceRefresh').disabled=loading;
    const status=viewport.querySelector('.followStatus');
    const searching=!!route.query.trim();
    const empty=searching?'没有匹配的主播。':route.tab==='plans'?'暂无录制计划，可在主播卡片上预约或开启每场自动录制。':
      route.tab==='online'?'当前没有正在直播的主播。':'还没有关注的 UP 主。';
    const checking=route.tab==='online' && people.some(x=>!x.state);
    const uncertain=people.filter(x=>x.state && !['offline','online','absent'].includes(x.state)).length;
    const warning=uncertain?uncertain+' 位主播的直播状态暂时无法确认，稍后会自动重试。':'';
    const message=error || (loading?'正在读取关注列表'+progress+'…':checking?'正在检查直播状态…':warning || (!filtered.length?empty:''));
    status.hidden=!message;
    status.classList.toggle('empty',!filtered.length);
    if (status.dataset.message!==message) {
      status.dataset.message=message;
      status.replaceChildren(node('p','',message));
      if (error || !loading && !checking && uncertain) status.append(action('subtle','刷新重试',refresh));
      else if (loading||checking) status.prepend(node('div','spinner'));
    }
    const grid=viewport.querySelector('.followGrid');
    const visible=filtered.slice(0,route.limit);
    const shown=new Set(visible.map(u=>u.mid));
    for (const [mid,card] of cards) {
      if (!shown.has(mid)) {card.remove();cards.delete(mid);}
    }
    let pos=0;
    for (const u of visible) {
      let el=cards.get(u.mid);
      const job=activeJob(u);
      const key=JSON.stringify([u,job?.id,job?.phase,!!error,loading]);
      if (el?.key!==key) {
        const focus=el?.contains(document.activeElement) && document.activeElement.className;
        const fresh=cardFor(u,job);
        fresh.key=key;
        if (el) el.replaceWith(fresh);
        cards.set(u.mid,fresh);
        el=fresh;
        if (focus) el.getElementsByClassName(focus)[0]?.focus({preventScroll:true});
      }
      el.querySelector('input').checked=route.selected.has(u.mid);
      if (grid.children[pos]!==el) grid.insertBefore(el,grid.children[pos]||null);
      pos++;
    }
    viewport.querySelector('.followMore').hidden=filtered.length<=route.limit;
    drawBar();
    if (route.restore && !loading && items.size>=total) {
      viewport.scrollTop=route.restore;
      if (viewport.scrollTop>=route.restore-1 || visible.length>=route.limit) route.restore=0;
    }
  }

  function cardFor(u,job) {
    const card=node('article','followCard'),cover=node('label','followCover');
    const online=u.state==='online',offline=['offline','absent'].includes(u.state),rule=u.rule;
    card.dataset.mid=u.mid;
    card.dataset.state=u.state;
    const art=node('span','followArt');
    art.append(icon('live'));
    cover.append(art);
    picture(cover,u.cover||u.face,true);
    if (!u.cover) cover.classList.add('faceOnly');
    const label=online?'直播中':offline?'未开播':!u.state?'查询中':u.state==='verify'?'需验证':'暂时无法确认';
    const state=node('span','followState',label);
    state.prepend(node('i'));
    cover.append(state);
    if (online && u.start) {
      const timer=node('span','followTime',followElapsed(u.start));
      timer.dataset.start=u.start;
      timer.title='本场已开播时长';
      cover.append(timer);
    }
    const badge=followBadge(u,job);
    if (badge) {
      const tag=node('span','followBadge',badge);
      tag.title=u.message&&!job?u.message:badge;
      tag.classList.toggle('active',!!job);
      tag.classList.toggle('warning',!!u.message&&!job);
      cover.append(tag);
    }
    const name=node('div','followName');
    const nickname=node('strong','',u.name);
    nickname.title=u.name+' · UID '+u.mid;
    const pin=labeled(action('followPin','',()=>edit('star',u.mid,{confirmed:!rule.star})),
      rule.star?'取消置顶':'星标置顶');
    pin.setAttribute('aria-pressed',String(!!rule.star));
    pin.append(icon('star'));
    name.append(portrait(node('span','avatar'),u,true),nickname,pin);
    const subtitle=node('p','followTitle',u.title || (u.state==='absent'?'暂无直播间':offline?'等待主播开播':label));
    subtitle.title=subtitle.textContent;
    const footer=node('div','followActions');
    const pick=node('input','followPick');
    pick.type='checkbox';
    pick.disabled=loading||!canPick(u);
    pick.setAttribute('aria-label','选择 '+u.name);
    pick.onchange=()=>{
      if (pick.checked && route.selected.size>=50) {
        pick.checked=false;
        note('每次最多选择 50 位主播。');
        return;
      }
      if (pick.checked) route.selected.set(u.mid,true);
      else route.selected.delete(u.mid);
      drawBar();
    };
    cover.append(pick);
    const prefs=labeled(action('followEdit','设置',()=>configure(u.mid)),u.name+' 的录制设置');
    prefs.prepend(icon('settings'));
    prefs.setAttribute('aria-haspopup','dialog');
    let primary;
    if (job) {
      primary=labeled(action('followMain stop','停止',e=>{
        e.currentTarget.disabled=true;
        post('liveStop',{id:job.id});
      }),'停止并保存本场录制');
      primary.disabled=job.phase==='saving';
    } else if (online) {
      primary=action('followMain record','录制',()=>start([u.mid]));
      primary.disabled=loading||!!error;
    } else if (rule.plan==='once'&&!rule.bound) {
      primary=action('followMain','取消预约',()=>edit('cancel',u.mid));
    } else if (offline && !rule.plan) {
      primary=action('followMain','预约',()=>edit('once',u.mid));
    } else {
      primary=action('followMain',offline?'等待开播':'刷新',refresh);
      primary.disabled=offline;
    }
    footer.append(prefs,primary);
    card.append(cover,name,subtitle,footer);
    return card;
  }
  function configure(mid='',targets=null) {
    if (!route||editor||!settings||mid&&!targets&&!items.has(mid)) return;
    note();
    route.scroll=viewport.scrollTop;
    if (!mid) {
      for (const el of [header,bar,globalButton,$('spaceRefresh'),$('spaceManager')]) el.hidden=true;
      title('全局设置');
    }
    const token=++sequence;
    editor=followPreferences({
      node,action,icon,portrait,viewport:mid?panel:viewport,controls:mid?controls:null,
      user:items.get(mid),targets,settings,
      choose:ticket=>send('followChoose',{record:mid,ticket}),
      save:changes=>{
        if (!targets) {edit('save',mid,{followEdit:changes});return;}
        pending=true;
        send('followStart',{...followBatchRequest(targets,changes),ticket:token});
      },
      close:back
    });
    editor.token=token;
    if (mid) {
      dialog.classList.toggle('batch',!!targets);
      text('followDialogTitle',targets?'确认录制':'主播设置');
      text('followDialogCount',targets?'已选 '+targets.length+' 位主播':'');
      dialog.showModal();
      (targets?$('followQuality'):$('followAlways')).focus({preventScroll:true});
    }
  }
  function submitted(s) {
    if (s.mode==='batch') {
      if (!editor?.targets||s.ticket!==editor.token) return;
      pending=false;
      const names=new Map(editor.targets.map(u=>[u.mid,u.name]));
      const rejected=s.followFailures||[];
      const issues=rejected.map(f=>(names.get(f.mid)||'UID '+f.mid)+' · '+f.message);
      if (!s.completed) {
        editor.saved(s.message||issues.join('\n')||'本次未提交任何录制，请核对直播状态。');
        return;
      }
      const first=editor.targets.find(u=>!rejected.some(f=>f.mid===u.mid));
      const job=first && activeJob(first);
      route.selected.clear();
      editor.saving=false;
      editor=null;
      dismissDialog();
      openManager(true);
      liveUI.batchNotice(s.completed,issues,job?.id);
      if (!issues.length) note('已提交 '+s.completed+' 场录制。',true);
      return;
    }
    pending=false;
    if (s.message) note(s.message);
    else if (s.completed) note('已提交录制，可在下载管理中查看。',true);
    schedule();
  }
  globalButton.onclick=()=>configure();
  function receive(s) {
    if (!s.id||s.id!==owner()) return;
    if (s.status==='followNotice') {
      if (route && id===s.id && s.reply==='save' && editor?.mid===(s.record||'')) editor.saved(s.message);
      else if (route && id===s.id && (s.reply==='open'||s.reply==='refresh')) {
        loading=false;
        error=s.message;
        schedule();
      } else note(s.message);
      return;
    }
    if (!route || id!==s.id) return;
    if (s.status==='followFolder') {
      if (editor?.mid===(s.record||'')) editor.folder(s);
      return;
    }
    if (s.status==='followBatch') {submitted(s);return;}
    if (s.status!=='followState' || !s.following) return;
    const data=s.following;
    settings=data.settings;
    total=data.total||0;
    error=data.error;
    loading=!!data.loading;
    progress=data.total?' '+(data.current||0)+' / '+data.total:'';
    if (data.reset) items.clear();
    for (const u of data.items||[]) items.set(u.mid,u);
    if (s.reply==='save' && editor) editor.saved(s.message);
    else if (s.message) note(s.message);
    else if (s.reply==='once') booked();
    else if (s.reply==='cancel') note('已取消预约。',true);
    schedule();
  }
  function live(job) {
    if (!route || editor || job.livePlatform!=='bilibili') return;
    if (route.phase?.get(job.id)===job.phase) return;
    (route.phase ||= new Map()).set(job.id,job.phase);
    schedule();
  }
  return {open,back,hide,keydown,receive,live,refresh};
}

// Global changes save immediately. Both kinds of dialog own a draft until
// the user commits. Only the single-creator dialog writes a stored rule.
function followPreferences({node,action,icon,portrait,viewport,controls,user,targets,settings,choose,save,close}) {
  const modal=!!controls,batch=!!targets,base=batch?{}:user?.rule||settings;
  const view={mid:batch?'batch':user?.mid||'',targets,saving:false,picking:false,saved,folder};
  const pane=node('div','followPreferences'),fields=node('div','followFields');
  const notice=node('p','followSaveState');
  notice.setAttribute('role','status');
  let auto,priority,policy,ticket=0,path=base.folder||'',queued=false;
  if (user) {
    const identity=node('div','followOwner');
    const name=node('h2','',user.name);
    name.title=user.name;
    identity.append(portrait(node('span','avatar'),user),name,node('span','','UID '+user.mid));
    const label=node('label','followAuto');
    auto=node('input');
    auto.type='checkbox';
    auto.id='followAlways';
    auto.checked=base.plan==='always';
    label.append(auto,'每场开播自动录制');
    const hint=node('p');
    auto.onchange=()=>{
      hint.textContent=auto.checked?(base.plan==='once'?'保存后，单次预约将改为每场自动录制。':'已开播时会立即录制剩余部分。'):
        base.plan==='always'?'取消后本场继续录制，下次开播不再自动录制。':'可在主播卡片上单独录制本场或预约。';
    };
    auto.onchange();
    pane.append(identity,label,hint);
  } else if (batch) {
    pane.append(node('strong','followBatchTitle','统一调整本次设置'));
  } else {
    const header=node('div','followGradeHeading');
    header.append(node('h2','','录制默认值'),notice);
    pane.append(header,node('p','','手动录制、预约和每场自动录制共用默认值。为 UP 主单独设置的项目优先。'));
  }
  function select(id,label,values,value) {
    const el=node('select');
    el.id=id;
    el.setAttribute('aria-label',label);
    for (const [v,title] of values) el.add(new Option(title,v));
    el.value=value||'';
    return el;
  }
  function field(id,name,values,key) {
    const inherited=key==='quality'?gradeName(firstGrade(settings)):values.find(x=>x[0]===String(settings[key]))?.[1];
    const options=modal?[['',batch?'沿用各自设置':'跟随全局 · '+inherited],...values]:values;
    const el=select(id,name,options,base[key]);
    const box=node('label','followField',name);
    box.append(el);
    fields.append(box);
    if (!modal) el.onchange=commit;
    if (batch) el.onchange=preview;
    return el;
  }
  const quality=modal&&field('followQuality','指定画质',followQualities,'quality');
  const segment=field('followSegment','每段时长',followSegments,'segment');
  const directory=node('div','followField','保存位置'),folderRow=node('div','followFolder');
  const caption=node('span');
  const picker=action('','',()=>{
    if (view.saving||view.picking) return;
    view.picking=true;
    lock();
    choose(ticket);
  });
  picker.id='followChoose';
  picker.append(icon('folder'),caption);
  const reset=action('square','',resetFolder);
  reset.id='followResetFolder';
  reset.title=batch?'沿用各自保存位置':user?'跟随全局保存位置':'使用默认下载目录';
  reset.setAttribute('aria-label',reset.title);
  reset.append(icon('refresh'));
  function showFolder() {
    const inherited=settings.folder?shortPath(settings.folder):'默认下载目录';
    caption.textContent=path?shortPath(path):batch?'沿用各自设置':user?'跟随全局 · '+inherited:'默认下载目录';
    picker.title=path||(batch?'沿用各自设置':user&&settings.folder||model.home.folder||'默认下载目录');
    picker.setAttribute('aria-label','选择保存位置，当前为'+picker.title);
    reset.hidden=!path;
  }
  function resetFolder() {
    path='';
    ticket=batch?0:-1;
    showFolder();
    if (!modal) commit();
    if (batch) preview();
  }
  function lock() {
    if (!modal) return;
    for (const el of $('followDialog').querySelectorAll('input,select,button')) el.disabled=view.saving||view.picking;
  }
  function folder(s) {
    view.picking=false;
    lock();
    if (s.message) {saved(s.message);return;}
    if (modal) picker.focus({preventScroll:true});
    if (!s.folder||!s.ticket) return;
    path=s.folder;
    ticket=s.ticket;
    showFolder();
    if (!modal) commit();
    if (batch) preview();
  }
  showFolder();
  folderRow.append(picker,reset);
  directory.append(folderRow);
  fields.append(directory);
  pane.append(fields);

  // Retain the avatar elements and the scroll position when a choice changes.
  const rows=[];
  if (batch) {
    const list=node('div','followReview');
    list.setAttribute('aria-label','本次录制的实际设置');
    for (const u of targets) {
      const row=node('div','followPreview');
      const who=node('div','followPreviewName'),label=node('strong','',u.name);
      label.title=u.name;
      who.append(portrait(node('span','avatar'),u,true),label);
      const q=node('span'),time=node('span'),location=node('span','followPreviewPath');
      row.append(who,q,time,location);
      rows.push({u,q,time,location});
      list.append(row);
    }
    pane.append(list);
    preview();
  }
  function preview() {
    const overrides={quality:quality.value,segment:Number(segment.value),folder:path};
    for (const {u,q,time,location} of rows) {
      const o=followPreview(u,settings,overrides,model.home.folder||'默认下载目录');
      q.textContent=gradeName(o.quality);
      q.title=overrides.quality||u.rule.quality?'优先尝试指定画质，不可用时按全局顺序选择。':'按全局顺序选择可用画质。';
      time.textContent=o.segment/60+' 分钟';
      location.textContent=shortPath(o.folder);
      location.title=o.folder;
      q.classList.toggle('changed',!!overrides.quality);
      time.classList.toggle('changed',!!overrides.segment);
      location.classList.toggle('changed',!!overrides.folder);
    }
  }
  if (modal) {
    const actions=node('div','followPrefActions');
    const inherit=action('',batch?'恢复各自设置':'恢复全局设置',()=>{
      quality.value=segment.value='';
      resetFolder();
    });
    inherit.id='followInherit';
    const cancel=action('','取消',close);
    cancel.id='followCancel';
    const apply=action('primary',batch?'录制':'保存',commit);
    apply.id=batch?'followRecord':'followSave';
    actions.append(inherit,cancel,apply);
    notice.textContent=(batch?'仅本次生效。':'未单独设置的项目跟随全局。')+'指定画质不可用时，按全局顺序选择。';
    controls.replaceChildren(notice,actions);
    lock();
  } else {
    function option(id,name,choices,value) {
      const section=node('div','followPolicy'),line=node('div');
      const label=node('label','',name);
      label.htmlFor=id;
      const el=select(id,name,choices,value);
      const hint=node('p');
      const describe=()=>{hint.textContent=choices.find(x=>x[0]===el.value)[2];};
      describe();
      line.append(label,el);
      section.append(line,hint);
      pane.append(section);
      el.onchange=()=>{describe();commit();};
      return el;
    }
    priority=settings.priority.map(g=>({...g}));
    const section=node('section','followGrades'),heading=node('div','followGradeHeading');
    const list=node('ol'),hint=node('p');
    list.id='followPriority';
    list.setAttribute('aria-label','画质优先级');
    const defaults=action('quiet','恢复默认',()=>{
      priority=followQualities.slice(1).map(([id])=>({id,enabled:true}));
      renderGrades();
      commit();
    });
    defaults.id='followPriorityReset';
    defaults.title='恢复默认顺序并启用全部画质';
    defaults.prepend(icon('refresh'));
    heading.append(node('h3','','画质优先级'),defaults);
    section.append(heading,node('p','','按从上到下的顺序选择可用画质。单独指定的画质优先尝试，停用的档位不参与全局选择。'),list,hint);
    pane.append(section);
    function renderGrades() {
      const first=priority.find(g=>g.enabled);
      list.replaceChildren(...priority.map((grade,i)=>{
        const row=node('li','followPriorityRow setting');
        row.dataset.grade=grade.id;
        const name=gradeName(grade.id),toggle=node('input');
        toggle.type='checkbox';
        toggle.setAttribute('role','switch');
        toggle.setAttribute('aria-label','启用'+name);
        toggle.checked=grade.enabled;
        toggle.onchange=()=>{
          grade.enabled=toggle.checked;
          renderGrades();
          list.children[i].querySelector('input').focus({preventScroll:true});
          commit();
        };
        function move(delta) {
          const up=delta<0,target=i+delta;
          const btn=action('square quiet '+(up?'gradeUp':'gradeDown'),'',()=>{
            [priority[i],priority[target]]=[priority[target],priority[i]];
            renderGrades();
            const moved=list.children[target];
            const next=moved.querySelector(up?'.gradeUp':'.gradeDown');
            (next.disabled?moved.querySelector(up?'.gradeDown':'.gradeUp'):next).focus({preventScroll:true});
            commit();
          });
          btn.disabled=target<0||target>=priority.length;
          btn.title=(up?'上移':'下移')+name;
          btn.setAttribute('aria-label',btn.title);
          btn.append(icon('down'));
          return btn;
        }
        const state=node('span','followGradeState',grade===first?'首选':grade.enabled?'':'已停用');
        row.classList.toggle('preferred',grade===first);
        row.classList.toggle('off',!grade.enabled);
        row.append(node('span','followRank',i+1),node('span','followGradeName',name),state,move(-1),move(1),toggle);
        return row;
      }));
      hint.classList.toggle('allOff',!first);
      hint.textContent=first?'没有匹配画质时跳过本场。单次预约不顺延，每场自动录制下次仍生效。':'所有画质已停用。只有明确指定且可用的画质会被录制。';
    }
    renderGrades();
    policy=option('followReminderPolicy','预约提醒',[
      ['daily','每 24 小时提醒一次','首次预约成功时提醒退出软件会清空一次性预约。满 24 小时后，再次预约时提醒。'],
      ['never','永不提醒','预约成功后不再弹窗。退出软件仍会清空所有一次性预约，每场自动录制设置会保留。']
    ],settings.neverRemind?'never':'daily');
    notice.textContent='自动保存，仅对新录制生效。';
  }
  viewport.replaceChildren(pane);
  viewport.scrollTop=0;
  function commit() {
    if (view.picking) return;
    if (view.saving) {queued=!modal;return;}
    view.saving=true;
    lock();
    notice.classList.remove('error');
    notice.textContent=batch?'正在核对直播状态…':'正在保存…';
    save({quality:modal?quality.value:'',segment:Number(segment.value),ticket,always:auto?.checked,
      priority,neverRemind:policy?.value==='never'});
  }
  function saved(reason) {
    view.saving=false;
    lock();
    notice.classList.toggle('error',!!reason);
    if (reason) {queued=false;notice.textContent=reason;return;}
    if (queued) {
      queued=false;
      if (ticket>0) ticket=0;
      commit();
      return;
    }
    ticket=0;
    if (user) {close();note('已保存主播设置。',true);}
    else notice.textContent='已自动保存，仅对新录制生效。';
  }
  return view;
}
