'use strict';

// Keep a separate selection from the VOD catalog. Rows live only until the
// next search. Jobs outlive a search, and are addressed by their own IDs.
class LiveSelection {
  jobs=new Map();
  selected=new Set();
  drafts=new Map();
  anchor=0;
  resetCatalog() {
    this.drafts.clear();
    this.selected.clear();
    this.anchor=0;
  }
  key(item) {return (item.livePlatform||item.source)+'/'+item.liveID;}
  active(job) {return !['done','failed'].includes(job.phase);}
  get running() {
    let n=0;
    for (const job of this.jobs.values()) if (this.active(job)) n++;
    return n;
  }
  current(item) {
    const key=this.key(item);
    for (const job of this.jobs.values()) if (this.active(job) && this.key(job)===key) return job;
    return null;
  }
  canPick(item) {return !!item.liveID && !item.readOnly && item.liveState==='online' && !this.current(item);}
  draft(item) {
    const key=this.key(item);
    if (!this.drafts.has(key)) this.drafts.set(key,{
      quality:'best',segment:600,until:'manual',minutes:30,clock:'',ticket:0,folder:''
    });
    return this.drafts.get(key);
  }
  setVisible(items,checked) {
    for (const item of items) if (this.canPick(item)) {
      const key=this.key(item);
      if (checked) this.selected.add(key); else this.selected.delete(key);
    }
  }
  pick(items,item,checked,shift) {
    const anchor=shift && items.findIndex(x=>x.link===this.anchor && this.selected.has(this.key(x)));
    const end=items.indexOf(item);
    if (shift && anchor>=0 && end>=0) {
      this.setVisible(items.slice(Math.min(anchor,end),Math.max(anchor,end)+1),true);
    } else {
      this.setVisible([item],checked);
      this.anchor=checked?item.link:0;
    }
  }
  payload(items,now=new Date()) {
    const rooms=[];
    for (const item of items) {
      if (!this.canPick(item) || !this.selected.has(this.key(item))) continue;
      const d=this.draft(item);
      const opt={link:item.link,quality:d.quality,segment:d.segment,ticket:d.ticket};
      const invalid=(message,field)=>{throw Object.assign(new Error(message),{link:item.link,field});};
      if (d.until==='duration') {
        if (!Number.isInteger(d.minutes) || d.minutes<1 || d.minutes>1440)
          invalid('请输入 1–1440 分钟。','minutes');
        opt.stopAfter=d.minutes*60;
      } else if (d.until==='clock') {
        if (!/^(?:[01]\d|2[0-3]):[0-5]\d$/.test(d.clock)) invalid('请选择停止时间。','clock');
        const end=new Date(now);
        const [h,m]=d.clock.split(':').map(Number);
        end.setHours(h,m,0,0);
        if (end<=now) end.setDate(end.getDate()+1);
        opt.stopAt=+end;
      }
      rooms.push(opt);
    }
    return rooms;
  }
  update(job) {
    this.jobs.set(job.id,job);
    if (this.active(job)) this.selected.delete(this.key(job));
  }
}
if (typeof module!=='undefined') module.exports={LiveSelection};

function initLiveRecordings() {
  const state=new LiveSelection(), cards=new Map();
  const phases={starting:'正在连接',recording:'录制中',reconnecting:'重连中',saving:'保存中',done:'已结束',failed:'录制失败',
    online:'直播中',offline:'未开播',denied:'受限制',verify:'需验证',missing:'未找到',network:'连接失败',changed:'场次变化',unavailable:'不可用',unsupported:'格式受限'};
  const active=()=>!$('livePane').hidden;
  const resultRow=link=>$('videos').children[link-1];
  const roomRows=()=>model.catalog?.items.filter(item=>item.liveID)||[];
  const segmentLabel=seconds=>'每段 '+(seconds%60?seconds+' 秒':seconds/60+' 分钟');
  const stamp=value=>[Math.floor(value/3600),Math.floor(value/60)%60,value%60].map(n=>String(n).padStart(2,'0')).join(':');
  function batchNotice(completed,failures=[],firstJob) {
    const notice=$('liveBatchNotice');
    notice.hidden=!failures.length;
    notice.querySelector('strong').textContent=failures.length?'已提交 '+completed+' 场，'+failures.length+' 场未提交':'';
    notice.querySelector('ul').replaceChildren(...failures.map(message=>{
      const item=document.createElement('li');
      item.textContent=message;
      return item;
    }));
    if(firstJob)cards.get(firstJob)?.scrollIntoView({block:'start'});
  }
  $('liveBatchDismiss').onclick=()=>batchNotice(0);
  function leave(){
    if(!active())return;
    batchNotice(0);
    show('livePane',false);show('batchPane',true);
    $('liveTab').setAttribute('aria-pressed','false');
  }
  function enter(){
    if(model.pending)return;
    if(model.view!=='transfers')navigate('transfers');
    localDownloads.leave();searches.leave();
    closeMenu();rememberScroll();
    show('batchPane',false);show('livePane',true);
    for (const id of ['activeTab','finishedTab','historyTab'])$(id).setAttribute('aria-pressed','false');
    $('liveTab').setAttribute('aria-pressed','true');
    $('liveSearch').querySelector('span').textContent=model.managerBack==='results'?'返回检索结果':model.managerBack==='search'?'返回检索进度':'检索直播间';
    showBatchIndex();
    summary();
  }
  function summary(){
    const n=state.running;
    text('liveCount',n);
    text('liveSummary',n?'正在录制 '+n+' 场':'本次共 '+state.jobs.size+' 场');
    show('liveEmpty',!state.jobs.size);
    show('liveJobs',!!state.jobs.size);
  }
  function expand(row,open){
    row.querySelector('.liveFields').hidden=!open;
    const toggle=row.querySelector('.rowToggle');
    toggle.setAttribute('aria-expanded',String(open));
    toggle.querySelector('span').textContent=open?'收起':'设置';
  }
  function paintFolder(row,folder){
    const path=row.querySelector('.livePath');
    path.title=folder||'默认保存位置';
    path.textContent=shortPath(path.title);
  }
  function paintOptions(row,item,d){
    paintFolder(row,d.ticket?d.folder:model.home.folder);
    row.querySelector('.liveDefault').hidden=!d.ticket;
    row.querySelector('.durationField').hidden=d.until!=='duration';
    row.querySelector('.clockField').hidden=d.until!=='clock';
    const label=item.liveQualities?.find(x=>x.id===d.quality)?.label||'最高可用';
    const meta=row.querySelector('.meta');
    const detail=item.readOnly?[item.message||'请重新检索直播间']:item.liveState==='online'?[label,segmentLabel(d.segment)]:[item.liveState==='offline'?'开播后请重新检索':item.message];
    meta.textContent=meta.title=[item.source,item.author,'房间 '+item.liveID,...detail].filter(Boolean).join(' · ');
  }
  function fill(row,item){
    const d=state.draft(item),pick=row.querySelector('.pick'),toggle=row.querySelector('.rowToggle');
    const job=!item.readOnly && state.current(item),status=job?.phase||item.liveState;
    const fields=row.querySelector('.liveFields');
    if(!row.dataset.ready){
      row.dataset.ready='1';
      fillImage(row.querySelector('img'),item.readOnly?'':item.thumbnail);
      row.querySelector('.index').textContent=String(item.link).padStart(2,'0');
      const title=row.querySelector('.title');
      title.textContent=title.title=item.title;
      pick.setAttribute('aria-label','选择直播间 '+item.title);
      fields.id='liveOptions'+item.link;
      toggle.setAttribute('aria-controls',fields.id);
      const quality=row.querySelector('[data-field=quality]');
      for(const q of item.liveQualities||[])quality.add(new Option(q.label,q.id));
      for(const input of fields.querySelectorAll('[data-field]')){
        const key=input.dataset.field;
        input.value=d[key];
        input.oninput=input.onchange=()=>{
          d[key]=key==='segment'||key==='minutes'?Number(input.value):input.value;
          paintOptions(row,item,d);
        };
      }
      toggle.onclick=e=>{
        e.stopPropagation();
        if(state.current(item)){enter();return;}
        expand(row,fields.hidden);
        if(!fields.hidden)row.scrollIntoView({block:'nearest'});
      };
      row.querySelector('.liveBrowse').onclick=()=>run('liveChoose',{id:model.catalog.id,link:item.link,ticket:d.ticket});
      row.querySelector('.liveDefault').onclick=()=>{
        d.folder='';d.ticket=0;paintOptions(row,item,d);
      };
      if(model.catalog.items.length===1 && state.canPick(item)){
        state.setVisible([item],true);
        expand(row,true);
      }
    }
    row.dataset.phase=status;
    pick.disabled=!state.canPick(item);
    if(item.readOnly)pick.setAttribute('aria-label','直播间 '+item.title+'，仅供查看，请重新检索');
    pick.checked=!pick.disabled&&state.selected.has(state.key(item));
    toggle.hidden=item.readOnly || item.liveState!=='online'&&!job;
    toggle.dataset.running=String(!!job);
    if(job||toggle.hidden)expand(row,false);
    toggle.querySelector('span').textContent=job?'查看任务':fields.hidden?'设置':'收起';
    toggle.setAttribute('aria-label',(job?'查看任务':'录制设置')+'，'+item.title);
    const label=row.querySelector('.liveStatus');
    label.textContent=item.readOnly?'仅供查看':phases[status]||'不可用';
    label.title=item.message||label.textContent;
    paintOptions(row,item,d);
  }
  function updateSelectionBar(c,counts){
    const items=c.items.filter(i=>i.liveID);
    const only=items.length>0&&items.length===c.items.length;
    $('results').classList.toggle('liveOnly',only);
    $('results').classList.toggle('mixedLive',!!items.length&&!only);
    show('liveStart',items.some(i=>!i.readOnly));
    show('resolve',!only);show('download',!only);
    if(!items.length)return;
    if(only){
      text('titleHeading','直播间');
      text('durationHeading','状态');
      text('formatHeading','录制设置');
      if(c.phase!=='searching')text('resultCount',model.filter.length===items.length?'共 '+items.length+' 个直播间':'显示 '+model.filter.length+' / '+items.length+' 个直播间');
      show('verifyFiles',false);show('overview',false);
    }else{
      const pending=$('results').dataset.mode==='pending';
      text('durationHeading',pending?'时长/状态':c.items.some(i=>i.imageCount)?'时长/张数':'时长');
      if(pending)text('formatHeading','解析/设置');
      if(c.phase==='results' && model.filter.length===c.items.length)
        text('resultCount',(c.items.length-items.length)+' 个作品 · '+items.length+' 个直播间');
    }
    const n=state.selected.size;
    const visible=model.filter.filter(i=>state.canPick(i));
    const checked=visible.filter(i=>state.selected.has(state.key(i))).length;
    const total=counts.total+visible.length, chosen=counts.checked+checked;
    const hidden=counts.hidden+n-checked;
    $('all').disabled=!total||!!model.pending;
    $('all').checked=!!total&&chosen===total;
    $('all').indeterminate=chosen>0&&chosen<total;
    const selection=only?'已选 '+n+' / '+items.filter(i=>state.canPick(i)).length+' 场':
      '作品 '+c.selected.size+' 项 · 直播 '+n+' 场';
    text('selectedCount',selection+(hidden>0?' · 隐藏 '+hidden:''));
    $('selectedCount').title=selection+(hidden?'，含 '+hidden+' 个已隐藏的选中项':'');
    $('selectedCount').classList.toggle('filtered',!!hidden);
    $('liveStart').disabled=!n||!!model.pending||!['resolved','results'].includes(c.phase);
    $('liveStart').querySelector('span').textContent=n?'开始录制 ('+n+')':'开始录制';
    $('liveStart').title=checked<n?'含 '+(n-checked)+' 场被筛选隐藏的直播':'只启动选中的直播间';
  }
  function paintJob(s){
    let card=cards.get(s.id);
    if(!card){
      card=$('liveTask').content.firstElementChild.cloneNode(true);
      cards.set(s.id,card);
      card.dataset.job=s.id;
      $('liveJobs').append(card);
      card.querySelector('.liveStop').onclick=e=>{
        e.currentTarget.disabled=true;
        post('liveStop',{id:s.id});
      };
      card.querySelector('.liveOpen').onclick=()=>post('liveOpen',{id:s.id});
      card.querySelector('.liveAgain').onclick=()=>search(s.livePlatform,s.liveID);
    }
    const set=(name,value)=>{
      const el=card.querySelector(name);
      if(el.textContent!==(value||''))el.textContent=value||'';
      return el;
    };
    const ongoing=state.active(s);
    const skipped=s.phase==='failed' && s.liveState==='quality' && !s.completed;
    card.dataset.phase=skipped?'skipped':s.phase;
    const title=set('h3',s.title||'直播间 '+s.liveID);title.title=title.textContent;
    const author=set('.liveAuthor',s.author||'房间 '+s.liveID);
    author.title=author.textContent;
    set('.liveOrigin',[s.livePlatform,s.author?'房间 '+s.liveID:''].filter(Boolean).join(' · '));
    fillImage(card.querySelector('.livePoster img'),s.thumbnail);
    fillImage(card.querySelector('.liveAvatar img'),s.avatar);
    set('.liveStatus',skipped?'已跳过':phases[s.phase]);
    set('.liveTime',stamp(s.elapsed||0));
    const clock=s.stopAt?new Date(s.stopAt).toLocaleTimeString('zh-CN',{hour12:false,hour:'2-digit',minute:'2-digit'}):'';
    set('.liveStats',[s.quality,s.format,s.bytes?size(s.bytes):'',(s.completed||0)+' 段已保存',
      s.segment?segmentLabel(s.segment):'',ongoing&&clock?clock+' 自动停止':''].filter(Boolean).join(' · '));
    const message=set('.liveMessage',s.message);
    message.hidden=!s.message||s.phase==='recording'&&s.message==='正在录制';
    // Reserve the directory line while the engine connects so that a batch
    // stays in view as its tasks start showing their output paths.
    const path=set('.liveOutput',s.folder?shortPath(s.folder):s.phase==='starting'?'正在准备保存目录…':'');
    path.title=s.folder||'';path.hidden=!path.textContent;
    const stop=card.querySelector('.liveStop');
    stop.hidden=!ongoing;
    if(s.phase==='saving')stop.disabled=true;
    card.querySelector('.liveAgain').hidden=ongoing;
    card.querySelector('.liveOpen').hidden=!s.folder;
  }
  function receive(s){
    switch(s.status){
      case 'preferences':
        // The main handler updates model.home after this listener returns.
        for(const item of roomRows()){
          const row=resultRow(item.link),draft=state.drafts.get(state.key(item));
          if(row&&draft&&!draft.ticket)paintFolder(row,s.folder);
        }
        return false;
      case 'live':{
        const old=state.jobs.get(s.id);
        state.update(s);paintJob(s);
        if(!old||old.phase!==s.phase){
          summary();
          showBatchIndex();
          for(const item of roomRows()){
            const row=resultRow(item.link);
            if(!row || item.readOnly || state.key(s)!==state.key(item))continue;
            if(s.liveState&&s.link){
              item.liveState=s.liveState;
              item.message=s.message;
            }
            fill(row,item);
          }
          if(model.catalog)updateSelection(false);
        }
        if(s.completed && old?.completed!==s.completed)localDownloads.changed();
        if(!state.active(s)){
          if(!active()&&!$('searchExitDialog').open)note(s.livePlatform+' '+s.liveID+' · '+s.message,s.phase==='done');
          if(!state.running&&model.confirm?.type==='liveExit')$('confirm').close();
        }
        break;
      }
      case 'liveFolder':{
        if(model.pending==='liveChoose')model.pending='';
        const item=model.catalog?.items[s.link-1];
        if(s.id===model.catalog?.id&&item?.liveID&&s.folder){
          Object.assign(state.draft(item),{ticket:s.ticket,folder:s.folder});
          fill(resultRow(s.link),item);
        }
        lockControls(false);
        if(s.message)note(s.message);
        break;
      }
      case 'liveBatch':
        if(model.pending==='liveStart')model.pending='';
        lockControls(false);
        if(s.message)note(s.message);
        else if(s.completed)note('已提交 '+s.completed+' 场录制，可在下载管理中查看。',true);
        break;
      case 'liveClosing':
        if(state.running)ask('liveExit','停止录制并退出？',
          '将先保存 '+state.running+' 场录制的最后分段。'+(batches.running?'普通下载将暂停，下次可继续。':''),
          '停止并退出',()=>post('liveStopAll'));
        break;
      case 'douyinRecord':if(prefs.douyinAccess)search('抖音',s.id);break;
      case 'offline':case 'blocked':case 'idle':
        state.resetCatalog();state.jobs.clear();cards.clear();
        $('liveJobs').replaceChildren();leave();summary();return false;
      default:return false;
    }
    return true;
  }
  function search(platform,id){
    if(model.pending||!/^([1-9]\d{0,19})$/.test(id))return;
    const url=(platform==='抖音'?'https://live.douyin.com/':'https://live.bilibili.com/')+id;
    if(model.side)side(false);
    if(model.login||space.visible||document.querySelector('dialog[open]')){note('请先返回检索页面。');return;}
    const room=model.catalog?.items.find(x=>x.source===platform&&x.liveID===id);
    if(room&&state.current(room)){enter();return;}
    searchLinks([url]);
  }
  $('liveStart').onclick=()=>{
    const c=model.catalog;
    if(!c||model.pending)return;
    let rooms;
    try{rooms=state.payload(c.items);}
    catch(err){
      if(!err.link)throw err;
      const row=resultRow(err.link);
      if(row.hidden){$('filter').value='';filterResults(false);}
      expand(row,true);row.scrollIntoView({block:'nearest'});
      row.querySelector('[data-field="'+err.field+'"]').focus();note('第 '+err.link+' 项，'+err.message);return;
    }
    if(rooms.length)run('liveStart',{id:c.id,rooms});
  };
  $('liveTab').onclick=enter;
  $('liveHistory').onclick=()=>localDownloads.showLive();
  $('liveSearch').onclick=()=>$('backHome').click();
  return {state,enter,leave,active,receive,fill,updateSelectionBar,search,batchNotice};
}
