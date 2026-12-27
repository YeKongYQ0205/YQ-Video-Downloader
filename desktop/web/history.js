'use strict';

// The engine owns paths, links and receipts. WebView actions only name a
// receipt returned by the latest query, even when rows move between pages.
function initLocalHistory() {
  const pane=$('historyPane'), list=$('historyList'), rows=$('historyRows'), menu=$('historyMenu');
  const selected=new Set(), types={audio:'音频',video:'视频',extras:'仅附件',live:'直播录制',note:'图文'};
  const extras=$('historyExtras'), query=$('historyQuery');
  let serial=0, latest=0, page=1, count=0, busy=null, popup=null, attachment=null;
  let debounce, refresh, pendingScroll=false, previousSearch=null;
  const localMinute=new Intl.DateTimeFormat('sv-SE',{year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit'});
  const active=()=>!pane.hidden;
  const filter=()=>({query:query.value.trim(),platform:$('historyPlatform').value,type:$('historyType').value,
    from:$('historyFrom').value,to:$('historyTo').value});

  function updateSelection() {
    const all=$('historyAll'), n=rows.childElementCount;
    const checked=rows.querySelectorAll('input:checked').length;
    all.disabled=!n;
    all.checked=n>0 && n===checked;
    all.indeterminate=checked>0 && checked<n;
    text('historyCount','共 '+count+' 条'+(selected.size?' · 已选 '+selected.size+' 条':''));
    $('historyForget').disabled=!selected.size || !!busy;
  }
  function closePopup(focus=false) {
    if (!popup) return;
    menu.hidden=true;
    const button=popup.querySelector('button');
    button.setAttribute('aria-expanded','false');
    if (focus) button.focus({preventScroll:true});
    popup=null;
  }
  function openPopup(row,e) {
    if (!row || busy) return;
    const again=popup===row && !e;
    closePopup();
    if (again) return;
    popup=row;
    const button=row.querySelector('button'), rect=button.getBoundingClientRect();
    button.setAttribute('aria-expanded','true');
    const record=row.entry;
    for (const action of ['Play','Once','System','Advice'])
      menu.querySelector('[data-act="'+action+'"]').hidden=['extras','note'].includes(record.type);
    if ($('playerReset').hidden) menu.querySelector('[data-act="System"]').hidden=true;
    menu.querySelector('[data-act="Extras"]').lastChild.textContent=record.platform==='抖音'?'补下封面或文案':
      VideoBatch.hasBiliMedia(record)?'补下附件和弹幕':'补下字幕或封面';
    menu.querySelector('[data-act="Extras"]').hidden=['extras','live'].includes(record.type);
    menu.querySelector('[data-act="Quality"]').hidden=['extras','live','note'].includes(record.type);
    menu.querySelector('[data-act="Replay"]').lastChild.textContent=record.type==='live'?'录制此直播间':'重新下载';
    menu.querySelector('[data-act="Quality"] span').textContent=record.type==='audio'?'改选音轨':'改选画质';
    menu.querySelector('[data-act="Pick"]').hidden=['extras','note'].includes(record.type);
    menu.hidden=false;
    const w=menu.offsetWidth, h=menu.offsetHeight;
    menu.style.left=Math.max(6,Math.min(innerWidth-w-6,e?.clientX??rect.right-w))+'px';
    menu.style.top=Math.max(6,Math.min(innerHeight-h-6,e?.clientY??rect.bottom+2))+'px';
    menu.querySelector('button:not([hidden])').focus({preventScroll:true});
  }
  function request(first=false,delay=0) {
    if (!active()) return;
    for (const input of [$('historyFrom'),$('historyTo')]) input.classList.toggle('filled',!!input.value);
    closePopup();
    clearTimeout(refresh);refresh=0;
    clearTimeout(debounce);
    if (first) {page=1;selected.clear();pendingScroll=true;}
    const ticket=latest=++serial;
    list.setAttribute('aria-busy','true');
    // Invalidate old results as soon as the query changes, before debounce.
    if (first) {rows.replaceChildren();count=0;updateSelection();show('historyEmpty',false);show('historyPages',false);}
    const send=()=>post('historyList',{filter:filter(),page,ticket});
    if (delay) debounce=setTimeout(send,delay);
    else send();
  }
  function changed() {
    if (active() && !refresh) refresh=setTimeout(()=>{
      refresh=0;
      if (popup || list.getAttribute('aria-busy')==='true') changed();
      else request();
    },450);
  }
  function makeRow(r) {
    const row=$('historyRow').content.firstElementChild.cloneNode(true);
    row.entry=r;
    row.dataset.state=r.state;
    const field=(selector,value)=>{
      const child=row.querySelector(selector);
      child.title=child.textContent=value;
    };
    const title=r.title||'标题未知', state=fileLabels[r.state]||'待核实';
    field('strong',title);
    field('time',r.date?localMinute.format(r.date):'完成时间未知');
    field('.historySource',[r.platform||'平台未知',r.author||'作者未知',r.number||'编号未知'].join(' · '));
    field('.historyState',state);
    const spec=[types[r.type]];
    if (r.type==='video' && ['mp4','mkv'].includes(r.videoFormat)) spec.push(r.videoFormat.toUpperCase());
    if (r.type==='audio' && r.audioFormat) spec.push(VideoBatch.audioFormatLabel(r.audioFormat));
    if (['video','live'].includes(r.type)) spec.push(r.height?r.height+'p':'画质未知',r.codec||'编码未知');
    if (!['extras','note'].includes(r.type)) spec.push(r.audio||'音轨未知');
    spec.push(r.size?size(r.size):'大小未知');
    // Keep the original options for replay. Only verified companions of
    // the current main file and embedded tracks belong in its summary.
    const embedded=r.saveMode==='embed' || r.saveMode==='both';
    if (embedded) spec.push(r.saveMode==='both' && r.extras?.length?'内嵌并另存':'内嵌');
    if (embedded && r.cover || r.extras?.includes('cover')) spec.push('封面');
    if (r.imageCount) spec.push(r.imageCount+' 张');
    if (r.extras?.includes('caption')) spec.push('文案');
    if (embedded && r.subtitles?.length || r.extras?.some(k=>!['cover','caption'].includes(k) && !k.startsWith('danmaku-'))) spec.push('字幕');
    const formats=['ass','xml','json'].filter(k=>r.extras?.includes('danmaku-'+k) || embedded && !r.danmakuExternal && r.danmaku?.includes(k));
    if (formats.length) spec.push((r.danmakuExternal?'弹幕另存 ':'弹幕 ')+formats.join('/').toUpperCase());
    if (r.chapters) spec.push('章节');
    field('.historySpec',spec.join(' · '));
    field('.historyPath',r.path?shortPath(r.path):'路径未知');
    row.querySelector('.historyPath').title=r.path||'路径未知';
    if (r.reason && r.state!=='saved') {field('.historyReason',r.reason);row.querySelector('.historyReason').hidden=false;}
    row.setAttribute('aria-label',title+'，'+state+'。按 Enter 打开，Shift+F10 查看操作。');
    const box=row.querySelector('input');
    box.checked=selected.has(r.record);
    box.setAttribute('aria-label','选择 '+title);
    box.onchange=()=>{
      if (box.checked) selected.add(r.record);
      else selected.delete(r.record);
      updateSelection();
    };
    return row;
  }
  function render(data,error) {
    closePopup();
    const platform=$('historyPlatform'), old=platform.value;
    const platforms=new Set(data?.platforms||[]);
    if (old) platforms.add(old);
    const options=['',...platforms];
    if (JSON.stringify(options)!==JSON.stringify([...platform.options].map(o=>o.value))) {
      platform.replaceChildren(...options.map(v=>new Option(v||'全部平台',v)));
      platform.value=old;
    }
    const top=list.scrollTop;
    const focus=document.activeElement, key=focus?.closest('.historyRow')?.entry.record;
    rows.replaceChildren(...(data?.rows||[]).map(makeRow));
    if (key && !pendingScroll) {
      const row=[...rows.children].find(r=>r.entry.record===key);
      if (row) (focus.tagName==='ARTICLE'?row:row.querySelector(focus.tagName)).focus({preventScroll:true});
    }
    list.scrollTop=pendingScroll?0:top;
    pendingScroll=false;
    list.removeAttribute('aria-busy');
    count=data?.count||0;
    page=data?.page||1;
    show('historyEmpty',!count);
    text('historyEmpty',error || (data?.total?'没有符合筛选条件的记录。':'还没有本地下载记录。下载完成后可在这里查找。'));
    show('historyPages',data?.pages>1);
    if (data?.pages>1) {
      const picker=$('historyPage');
      if (picker.length!==data.pages) picker.replaceChildren(...Array.from({length:data.pages},(_,i)=>new Option((i+1)+' / '+data.pages,i+1)));
      picker.value=page;
      $('historyPrev').disabled=page<=1;
      $('historyNext').disabled=page>=data.pages;
    }
    updateSelection();
  }
  function enter(first=false) {
    if (model.pending) return;
    liveUI.leave();searches.leave();
    closeMenu();
    rememberScroll();
    show('batchPane',false);
    show('historyPane',true);
    for (const id of ['activeTab','finishedTab']) $(id).setAttribute('aria-pressed','false');
    $('historyTab').setAttribute('aria-pressed','true');
    showBatchIndex();
    request(first);
    query.focus();
  }
  function leave() {
    if (!active()) return;
    closePopup();
    clearTimeout(refresh);refresh=0;
    clearTimeout(debounce);
    latest=++serial;
    selected.clear();
    if (previousSearch) {
      page=previousSearch.page;
      for (const [id,value] of previousSearch.filters) $(id).value=value;
      previousSearch=null;
    }
    show('historyPane',false);
    show('batchPane',true);
    $('historyTab').setAttribute('aria-pressed','false');
    showBatchIndex();
  }
  function act(action,params={}) {
    if (busy) return note('正在处理上一项记录，请稍候。');
    const ticket=++serial;
    busy={action,ticket,...params};
    if (action==='historyPlay') note('正在核对媒体文件…',true);
    if (action==='historyPick') note('将核对文件大小和完整内容。大文件可能需要一些时间。',true);
    updateSelection();
    post(action,{ticket,...params});
  }
  function forget(records) {
    if (!records.length || busy) return;
    ask('historyForget','删除 '+records.length+' 条本地下载记录？',
      '这些记录将不再参与查重，后续下载可能产生副本。磁盘文件和本次已完成列表会保留。','删除',()=>{
        if (active()) act('historyForget',{confirmed:true,records});
      });
  }
  function showExtras(r) {
    if (r.state!=='saved') return note(r.reason||'请先核对或重新关联主文件。');
    attachment=r;
    text('extrasPath',(r.type==='note'?'附件保存到原图文目录。':'附件沿用以下文件的目录和主文件名。')+'\n'+shortPath(r.path));
    $('extrasPath').title=r.path;
    const subs=r.platform!=='抖音';
    const dm=VideoBatch.hasBiliMedia(r);
    text('extrasTitle',dm?'补下字幕、封面或弹幕':subs?'补下字幕或封面':'补下封面或文案');
    show('extrasDmRow',dm);
    show('extrasDmResult',dm);
    $('extrasDmFormat').value='ass';
    $('extrasDmFormat').disabled=$('extrasDanmaku').disabled=$('extrasCover').disabled=false;
    $('extrasDmFormat').onchange();
    $('extrasLang').hidden=!subs;
    $('extrasLang').previousElementSibling.textContent=subs?'字幕语言':'原文案（UTF-8）';
    $('extrasLang').disabled=!subs;
    $('extrasSubtitle').disabled=false;
    text('extrasSubResult',!subs && r.extras?.includes('caption')?'已保存文案，可再次核对。':'');
    text('extrasCoverResult',r.extras?.includes('cover')?'已保存封面，可再次核对。':'');
    text('extrasCover','补下封面');
    text('extrasSubtitle',subs?'补下字幕':'补下文案');
    extras.showModal();
  }
  function attach(cover,dm=false) {
    if (busy || !attachment) return;
    $('extrasDmFormat').disabled=$('extrasDanmaku').disabled=$('extrasLang').disabled=$('extrasSubtitle').disabled=$('extrasCover').disabled=true;
    text(dm?'extrasDmResult':cover?'extrasCoverResult':'extrasSubResult','正在核对并下载…');
    const file=dm?{danmaku:[$('extrasDmFormat').value]}:cover?{cover:true}:
      attachment.platform==='抖音'?{caption:true}:{subtitles:[$('extrasLang').value]};
    act('historyAttach',{record:attachment.record,...file});
  }
  function choose(action,r) {
    if (busy || model.pending) return;
    if (action==='Once'||action==='System') return act('historyPlay',{record:r.record,mode:action==='Once'?'once':'system'});
    if (action==='Advice') {
      text('playbackInfo',DiagnosticModel.advice(r));
      return $('playbackAdvice').showModal();
    }
    if (action==='Forget') return forget([r.record]);
    if (['Replay','Quality','Copy','Extras'].includes(action) && !r.canSearch)
      return note('这条记录未保存可复用的原作品链接。请从首页输入作品编号或链接。');
    if (action==='Pick' && !r.canRelink) return note('旧记录缺少文件内容校验值，无法安全关联。原记录已保留。');
    if (action==='Replay' || action==='Quality') return replayHistory(r,action==='Replay');
    if (action==='Extras') return r.platform==='抖音'?withDouyinAccess(()=>showExtras(r)):showExtras(r);
    act('history'+action,{record:r.record});
  }
  function receive(s) {
    if (s.reply==='historyList') {
      if (s.ticket===latest && active()) render(s.history,s.message);
      return;
    }
    if (!busy || s.ticket!==busy.ticket || s.reply!==(busy.action==='historyPick'?'historyRelink':busy.action)) return;
    const last=busy;
    busy=null;
    updateSelection();
    if (s.cancelled) return note();
    if (s.reply==='historyAttach') {
      const cover=last.cover, dm=last.danmaku;
      const kind=dm?'弹幕':cover?'封面':last.caption?'文案':'字幕';
      const message=s.message || '已保存'+(dm?dm[0].toUpperCase()+' ':'')+kind+'。';
      if (extras.open && attachment?.record===last.record) {
        if (dm && !s.message) attachment.extras=[...new Set([...(attachment.extras||[]),'danmaku-'+dm[0]])];
        text(dm?'extrasDmResult':cover?'extrasCoverResult':'extrasSubResult',message);
        text(dm?'extrasDanmaku':cover?'extrasCover':'extrasSubtitle',s.message?'重试'+kind:'再次核对');
      } else note(message,!s.message);
      $('extrasLang').disabled=attachment?.platform==='抖音';
      $('extrasSubtitle').disabled=false;
      $('extrasCover').disabled=false;
      $('extrasDmFormat').disabled=$('extrasDanmaku').disabled=false;
    } else if (s.message) note(s.message);
    else if (s.reply==='historyPlay') note('已请求播放器打开文件。',true);
    else if (s.reply==='historyCopy') note('已复制原作品链接。',true);
    else if (s.reply==='historyForget') {
      for (const id of last.records) selected.delete(id);
      note('已删除 '+last.records.length+' 条历史记录，磁盘文件已保留。',true);
    } else if (s.reply==='historyRelink') note('已核对文件内容，并更新保存路径。',true);
    if (s.message || ['historyForget','historyRelink','historyAttach'].includes(s.reply)) {
      request();
      refreshLocalStatus();
      if (model.catalog) schedulePlan(true);
    }
  }
  function keydown(e) {
    if (!active() || model.side) return false;
    if (popup) {
      if (e.key==='Escape' || e.key==='Tab') {e.preventDefault();closePopup(true);}
      else if (['ArrowUp','ArrowDown','Home','End'].includes(e.key)) {
        e.preventDefault();
        const buttons=[...menu.querySelectorAll('button:not([hidden])')], n=buttons.length;
        const i=buttons.indexOf(document.activeElement)+(e.key==='ArrowUp'?-1:1);
        buttons[e.key==='Home'?0:e.key==='End'?n-1:(i+n)%n].focus();
      }
      return true;
    }
    if (e.ctrlKey && e.key.toLowerCase()==='f') {e.preventDefault();query.focus();query.select();return true;}
    if (e.target===query && e.key==='Escape' && query.value) {e.preventDefault();query.value='';request(true);return true;}
    return false;
  }
  $('historyTab').onclick=()=>enter();
  $('historyRefresh').onclick=()=>request();
  $('historyFilters').onsubmit=e=>{e.preventDefault();request(true);};
  $('historyFilters').onreset=()=>queueMicrotask(()=>request(true));
  query.oninput=()=>request(true,180);
  for (const id of ['historyType','historyPlatform','historyFrom','historyTo']) $(id).onchange=()=>request(true);
  $('historyAll').onchange=e=>{
    for (const row of rows.children) {
      row.querySelector('input').checked=e.target.checked;
      if (e.target.checked) selected.add(row.entry.record);
      else selected.delete(row.entry.record);
    }
    updateSelection();
  };
  $('historyForget').onclick=()=>forget([...selected]);
  $('historyPrev').onclick=()=>{page--;pendingScroll=true;request();};
  $('historyNext').onclick=()=>{page++;pendingScroll=true;request();};
  $('historyPage').onchange=e=>{page=Number(e.target.value);pendingScroll=true;request();};
  rows.onclick=e=>{if (e.target.closest('button')) openPopup(e.target.closest('.historyRow'));};
  rows.ondblclick=e=>{
    const row=e.target.closest('.historyRow');
    if (row && !e.target.closest('input,button')) choose(['extras','note'].includes(row.entry.type)?'Locate':'Play',row.entry);
  };
  rows.oncontextmenu=e=>{e.preventDefault();openPopup(e.target.closest('.historyRow'),e);};
  rows.onkeydown=e=>{
    const row=e.target.closest('.historyRow');
    if (e.key==='ContextMenu'||e.key==='F10' && e.shiftKey) {e.preventDefault();openPopup(row);}
    if (e.target===row && e.key==='Enter') choose(['extras','note'].includes(row.entry.type)?'Locate':'Play',row.entry);
  };
  menu.onclick=e=>{
    const action=e.target.closest('button')?.dataset.act, r=popup?.entry;
    if (action && r) {closePopup(true);choose(action,r);}
  };
  document.addEventListener('pointerdown',e=>{
    if (popup && !menu.contains(e.target) && !popup.querySelector('button').contains(e.target)) closePopup();
  });
  window.addEventListener('resize',()=>closePopup());
  list.addEventListener('scroll',()=>closePopup(),{passive:true});
  $('extrasLang').onchange=()=>{text('extrasSubResult','');text('extrasSubtitle','补下字幕');};
  $('extrasDmFormat').onchange=()=>{
    const format=$('extrasDmFormat').value;
    text('extrasDmResult',attachment?.extras?.includes('danmaku-'+format)?'已保存 '+format.toUpperCase()+' 弹幕，可再次核对。':'');
    text('extrasDanmaku','补下弹幕');
  };
  $('extrasDanmaku').onclick=()=>attach(false,true);
  $('extrasCover').onclick=()=>attach(true);
  $('extrasSubtitle').onclick=()=>attach(false);
  $('extrasClose').onclick=()=>extras.close();
  // 仅跳到标题筛选，用户核对原文件后再通过既有菜单补下附件。
  function showAttachments(title) {
    if (model.pending || busy || active()) return;
    const fields=['historyQuery','historyType','historyPlatform','historyFrom','historyTo'];
    previousSearch={page,filters:fields.map(id=>[id,$(id).value])};
    for (const id of fields) $(id).value='';
    query.value=Array.from(title||'').slice(0,240).join('');
    enter(true);
  }
  return {active,leave,changed,keydown,receive,showAttachments,showLive(){
    if(model.pending)return;
    for(const id of ['historyQuery','historyPlatform','historyFrom','historyTo'])$(id).value='';
    $('historyType').value='live';
    enter(true);
  },get writing(){
    return ['historyAttach','historyPick','historyForget'].includes(busy?.action);
  },reset(){
    leave();
    busy=null;
    if (extras.open) extras.close();
    $('extrasCover').disabled=false;
  }};
}
