'use strict';

function cancelledSearch(status,count) {
  if (status==='stopped' && !count) return '已停止检索，本批没有可保存的结果。';
  return status?'已放弃保存这批结果。':'已撤销该批检索。';
}

// Queue identities live across pages. The catalog id belongs to one opening of
// one batch, so a late progress frame can never be mistaken for that catalog.
class SearchSession {
  constructor() {this.ticket=0;this.reset();}
  reset() {
    this.requests=new Map();
    this.contexts=new Map();
    this.jobs=[];
    this.rows=[];
    this.selected=new Map();
    this.total=0;
    this.page=1;
    this.limit=20;
    this.loaded=this.busy=this.frozen=this.dismissed=false;
    this.progress=this.opening=this.recent=null;
    this.listTicket=0;
  }
  request(action,data={},context={}) {
    const ticket=++this.ticket;
    this.requests.set(ticket,{action,data,context});
    if (action==='searchList') this.listTicket=ticket;
    return {...data,ticket};
  }
  pending(action,id) {
    for (const r of this.requests.values()) if (action===r.action && (!id || id===r.data.id)) return true;
    return false;
  }
  forget(id) {
    this.selected.delete(id);
    if (this.recent?.id===id) this.recent=null;
    if (this.progress?.done?.id===id)
      this.progress.done={id,phase:'expired',message:'这批结果已从本机检索记录中清理。'};
  }
  receive(s,catalog) {
    const request=this.requests.get(s.ticket);
    if (s.reply) {
      if (!request || request.action!==s.reply || request.data.id && s.id!==request.data.id) return null;
      this.requests.delete(s.ticket);
      if (s.reply==='searchList' && this.listTicket!==s.ticket) return null;
      // A host-side rejection has no engine snapshot. Retain the queue, drafts
      // and exit freeze until a real engine frame supersedes them.
      if (s.local && s.phase==='error') return request;
    }
    this.jobs=s.searchJobs||[];
    this.frozen=!!s.searchFrozen;
    this.busy=!!(s.searchBusy || s.searchCount || this.jobs.length);
    // Keep waiting batches and their navigation context when the user stays.
    if (!s.reply && s.phase==='resumed') {
      const active=new Set(this.jobs.map(job=>job.id));
      for (const id of this.contexts.keys()) if (!active.has(id)) this.contexts.delete(id);
      if (this.progress && !this.progress.done && !active.has(this.progress.id)) {
        this.progress.done={id:this.progress.id,phase:'cancelled',message:cancelledSearch()};
      }
    }
    if (s.phase==='ok' && (s.reply==='searchList'||s.reply==='searchLimit')) {
      this.loaded=true;
      this.rows=s.searchRows||[];
      this.page=s.searchPage||1;
      this.total=s.searchTotal||0;
      this.limit=s.searchLimit||20;
      // Absence on one page does not mean deletion. Only reconcile references
      // with a complete, error-free inventory of this device's saved records.
      const inventory=s.searchIDs || (this.total===this.rows.length?this.rows.map(row=>row.id):null);
      if (!s.warning && inventory?.length===this.total) {
        const saved=new Set(inventory);
        // Retention may expire a record without closing its open list.
        if (catalog?.searchID) catalog.searchTransient=!saved.has(catalog.searchID);
        for (const id of this.selected.keys()) if (!saved.has(id)) this.selected.delete(id);
        for (const result of [this.recent,this.progress?.done]) {
          if (result?.phase==='saved' && !saved.has(result.id)) this.forget(result.id);
        }
      }
    }
    if (s.reply==='searchAdd' && s.phase==='accepted') {
      this.contexts.set(s.id,request.context);
    } else if (s.reply==='searchOpen' && s.phase==='ok') {
      this.opening={id:s.id,...request.context};
    } else if (!s.reply && s.id && ['saved','empty','cancelled'].includes(s.phase)) {
      const done={id:s.id,serial:s.serial,phase:s.phase,status:s.searchStatus,count:s.count,message:s.message||s.warning,context:this.contexts.get(s.id)};
      if (s.phase==='cancelled') done.message=cancelledSearch(s.searchStatus,s.count);
      if (s.phase!=='cancelled') this.recent=done;
      if (this.progress?.id===s.id) this.progress.done=done;
      this.contexts.delete(s.id);
    } else if (s.phase==='ok' && s.reply==='searchForget') {
      const removed=new Set(s.searchRemoved || (s.id?[s.id]:[]));
      for (const id of removed) this.forget(id);
      this.rows=this.rows.filter(row=>!removed.has(row.id));
      this.total=Math.max(0,this.total-removed.size);
    }
    return request||{};
  }
  accepts(s,catalog) {
    if (!s.id) return false;
    if (s.id===catalog?.id) return !catalog.searchID || s.searchID===catalog.searchID;
    if (s.searchID) return this.opening?.id===s.searchID && ['results','searching'].includes(s.phase);
    // Legacy, untagged catalog streams still serve older desktop hosts.
    return !catalog?.searchID && !this.opening && ['results','searching'].includes(s.phase);
  }
}

function initSearches() {
  const state=new SearchSession();
  const active=()=>!$('searchPane').hidden;
  const source={home:'链接',basket:'暂存篮',space:'个人空间',history:'下载历史'};
  const phases={queued:'排队中',searching:'正在检索',stopping:'正在停止',saving:'正在保存',failed:'保存失败',
    complete:'已完成',partial:'部分完成',stopped:'已停止 · 部分结果',saved:'已保存',empty:'没有有效结果',cancelled:'已撤销排队',expired:'记录已清理'};
  const running=()=>state.jobs.find(r=>r.phase!=='queued')||state.jobs[0];
  const queued=()=>state.jobs.filter(r=>r.phase==='queued').length;
  const foreground=()=>!model.side && !model.login && !space.visible && !dyTabs.active &&
    !document.querySelector('dialog[open]') && !document.hidden;
  const ready=()=>!model.pending && !state.frozen;
  const canSelect=()=>ready() && !state.pending('searchForget');
  let rowsReady;
  const current=()=>state.jobs.find(j=>j.id===state.progress?.id);
  const terminal=()=>state.progress?.done;
  const retired=()=>['cancelled','expired'].includes(terminal()?.phase);
  const batchLabel=job=>job?.serial?'批次 '+String(job.serial).padStart(2,'0')+' · ':'';
  const duplicate=value=>!!value && state.jobs.some(job=>state.contexts.get(job.id)?.initialText===value);
  const list=(page,scroll=false)=>request('searchList',{page:Math.max(1,page||state.page)},{scroll});
  const feedback=(message='',error=false)=>{
    text('searchFeedback',message);
    $('searchFeedback').classList.toggle('invalid',error);
    show('searchFeedback',message);
  };
  function request(action,data,context) {
    const payload=state.request(action,data,context);
    // Engine.MaxRequest counts the UTF-8 bytes of the entire serialized frame.
    if (action==='searchAdd' && new TextEncoder().encode(JSON.stringify({action,id:'',...payload})).byteLength>512*1024) {
      state.requests.delete(payload.ticket);
      note('输入过长，请分批添加链接。');
      return;
    }
    if (action==='searchAdd' || action==='searchOpen') run(action,{id:'',...payload});
    else post(action,payload);
  }
  function saveSelection(c,confirmed=false) {
    if (!c.searchID || c!==model.catalog || state.frozen) return;
    request('searchPick',{...c.selectionRequest(),confirmed,...(c.searchTransient?{transient:true}:{})});
  }
  function add(data,context={}) {
    if (!ready()) return;
    const back=data.fromSpace?'space':'compose';
    request('searchAdd',{...data,concurrency:prefs.concurrency},
      {...context,urls:data.urls,back,view:model.view});
  }
  function leave() {
    if (!active()) return;
    show('searchPane',false);
    show('batchPane',true);
    $('searchTab').setAttribute('aria-pressed','false');
  }
  function enter(restoreID='') {
    if (model.pending) return;
    if (model.view!=='transfers') navigate('transfers');
    liveUI.leave();
    localDownloads.leave();
    closeMenu();
    rememberScroll();
    show('batchPane',false);
    show('searchPane',true);
    for (const id of ['activeTab','finishedTab']) $(id).setAttribute('aria-pressed','false');
    $('searchTab').setAttribute('aria-pressed','true');
    showBatchIndex();
    feedback();
    renderRows();
    if (!restoreID) $('searchList').scrollTop=0;
    list(restoreID?state.page:1);
    const opener=restoreID && [...$('searchList').querySelectorAll('[data-search-action=open]')].find(el=>el.dataset.id===restoreID);
    (opener||$('searchHeading')).focus({preventScroll:true});
    if (opener) opener.scrollIntoView({block:'nearest'});
  }
  function backTarget() {
    const back=model.view==='search'?state.progress?.back:
      model.view==='results'?model.catalog?.back || (model.fromSpace?'space':'compose'):'compose';
    return back==='space' && ['guest','public'].includes(model.biliAccess)?'compose':back;
  }
  function managerTarget() {
    // Entering from a child of the records panel must not produce a back
    // button that loops between the same two views.
    if (backTarget()==='records') {
      if (model.view==='search' && model.managerBack==='results' && model.catalog) return 'results';
      if (model.view==='results' && model.managerBack==='search' && state.progress && !retired()) return 'search';
      return 'compose';
    }
    return model.view==='search' && !retired() || model.view==='results' && model.catalog?model.view:'compose';
  }
  function back() {
    if (model.pending) return;
    const target=backTarget();
    if (target==='records') {enter(model.view==='search'?state.progress.id:model.catalog.searchID);return;}
    model.managerFromSpace=false;
    navigate('compose');
    if (target==='space') space.resume();
  }
  function showProgress(id,back) {
    state.progress={id,back};
    if (state.recent?.id===id) state.progress.done=state.recent;
    navigate('search');
  }
  function resume(back) {
    if (!model.catalog || model.pending) return;
    if (back && !model.fromSpace) model.catalog.back=back;
    navigate('results');
    refreshResults();
  }
  function open(id,back,fresh=false) {
    if (!ready()) return;
    const c=model.catalog;
    if (c?.phase==='resolving') return note('当前列表仍在解析。请先返回结果停止解析，或等解析完成。');
    const context=fresh?(state.contexts.get(id) || (terminal()?.id===id?terminal().context:
      state.recent?.id===id?state.recent.context:null)):null;
    const load=()=>{
      if (!ready() || c!==model.catalog) return;
      request('searchOpen',{id,fresh,confirmed:!!c},{back,context});
    };
    if (c?.edited) {
      const title=c.searchID===id?'重新打开这批检索结果？':'打开另一批检索结果？';
      const hint=c.searchTransient?'这批记录已清理，切换后无法恢复当前选集。':'勾选和手动选择的规格会随检索记录保留。重新打开后，解析时会核对可用规格。';
      ask('searchReplace',title,hint,'打开结果',load);
    } else load();
  }
  function attach(c,s) {
    state.dismissed=false;
    const opening=state.opening;
    if (opening && opening.id===s.searchID) {
      state.opening=null;
      const context=!s.restored && opening.context;
      c.back=opening.back;
      c.urls=context?.urls;
      c.initialText=context?.initialText;
      c.draftRevision=context?.draftRevision;
      c.replay=context?.replay;
      model.fromSpace=c.back==='space';
      if (c.back!=='records') model.managerFromSpace=false;
      if (state.recent?.id===s.searchID) state.recent=null;
      if (state.progress?.id===s.searchID) state.progress=null;
    }
  }
  function closed(c) {
    state.dismissed=true;
    if (state.recent?.id===c.searchID) state.recent=null;
    if (state.progress?.id===c.searchID) state.progress=null;
  }
  function stop(job,mode) {
    if (!job || !ready() || state.pending('searchStop',job.id)) return;
    request('searchStop',{id:job.id,mode});
    paint();
  }
  function retry(id,discard=false) {
    if (!ready() || state.pending('searchRetry',id)) return;
    const send=()=>{
      if (!ready() || !state.jobs.some(j=>j.id===id && j.phase==='failed')) return;
      request('searchRetry',discard?{id,mode:'discard',confirmed:true}:{id});
      paint();
    };
    if (discard) ask('searchDiscard','放弃保存这批结果？','这批结果尚未写入记录，放弃后无法从记录中重开。其余检索会继续。','放弃保存',send);
    else send();
  }
  function forget(id) {
    if (!canSelect()) return;
    const row=id && state.rows.find(r=>r.id===id);
    if (id && !row) return;
    const records=id?[id]:[...state.selected.keys()];
    if (!records.length) return;
    const names=id?[row.title]:[...state.selected.values()];
    const preview=names.slice(0,3).join('\n')+(names.length>3?'\n等 '+names.length+' 批':'');
    const effect=records.includes(model.catalog?.searchID)?'\n删除当前批次后，将同时关闭结果并清空选集。':'';
    const title=id?'删除这批检索记录？':'删除选中的 '+records.length+' 批检索记录？';
    ask('searchForget',title,preview+'\n\n删除本机的检索结果及选集记忆，保留下载历史、文件和现有任务。'+effect,id?'删除记录':'删除所选',()=>{
      if (!canSelect() || !active()) return;
      request('searchForget',{...(id?{id}:{records}),confirmed:true});
      renderRows();
    });
  }
  function selectSaved(row,checked) {
    if (checked) state.selected.set(row.id,row.title||source[row.source]||'检索结果');
    else state.selected.delete(row.id);
  }
  function renderSelection() {
    const total=state.selected.size, count=state.rows.filter(row=>state.selected.has(row.id)).length;
    const all=$('searchSelectPage'), locked=!canSelect(), deleting=state.pending('searchForget');
    show('searchSavedBar',!!state.rows.length || !!total);
    all.checked=!!count && count===state.rows.length;
    all.indeterminate=!!count && !all.checked;
    all.disabled=locked || !state.rows.length;
    text('searchSelected',total?'已选 '+total+' 批':'');
    show('searchClearSelection',!!total);
    $('searchClearSelection').disabled=locked;
    $('searchDeleteSelected').disabled=locked || !total;
    text('searchDeleteSelected',deleting?'正在删除…':'删除所选');
    $('searchRefresh').disabled=deleting;
  }
  function description(job) {
    const phase=phases[job.phase]||'正在检索';
    if (job.phase==='queued') return phase+' · 前方 '+state.jobs.indexOf(job)+' 批';
    if (job.phase==='failed') return phase+' · '+(job.count||0)+' 项待保存';
    return job.total?phase+' '+(job.completed||0)+' / '+job.total:phase;
  }
  function progress() {
    const job=current(), done=terminal();
    const phase=job?.phase||done?.phase;
    const waiting=phase==='queued', failed=phase==='failed', stopped=phase==='stopping', saving=phase==='saving';
    const busy=!!job && !failed;
    const blocked=!!job && running()?.phase==='failed';
    const title=job?batchLabel(job)+description(job):phase==='cancelled'?(done.status?'已停止':'已撤销排队'):
      done?batchLabel(done)+(phase==='saved'?phases[done.status]||phases.saved:phases[phase]):'正在打开检索结果';
    if ($('searchStatus').textContent!==title) text('searchStatus',title);
    const next=queued()?'，然后开始下一批':'';
    const hint=failed?(job.message||'请检查本机可用空间，重试保存后继续队列。'):
      waiting && blocked?'前一批保存失败，请在检索记录中处理后继续。':
      waiting?'前一批结束后将自动开始。离开此页不影响排队。':
      stopped?'正在保存已检索到的有效结果'+next+'。':
      saving?'完成后可在「下载管理 → 检索记录」中查看。':
      done?done.message||(phase==='empty'?'请检查链接后重试。':'可从「下载管理 → 检索记录」重开已保存的结果。'):
      '离开此页会继续检索。停止时会保存已有的有效结果'+next+'。';
    text('searchHint',hint);
    show('searchSpinner',busy);
    show('searchProgress',busy && !waiting);
    if (job?.total && !waiting) $('searchProgress').value=(job.completed||0)/job.total;
    else $('searchProgress').removeAttribute('value');
    const action=$('stopSearch');
    action.hidden=retired() || !phase;
    action.textContent=failed?'重试保存':waiting?'撤销排队':done?'查看结果':stopped?'正在停止':saving?'正在保存':'停止检索';
    action.disabled=!ready() || stopped || saving || state.pending('searchStop',job?.id) || state.pending('searchRetry',job?.id);
    text('leaveSearch',blocked?'查看检索记录':busy?'后台检索':'返回');
  }
  function paint() {
    const job=running(), count=queued(), recent=state.recent;
    const hasResults=!!model.catalog && model.catalog.phase!=='searching';
    const summary=job?[batchLabel(job)+description(job),count && job.phase!=='queued'?'排队 '+count+' 批':''].filter(Boolean).join(' · '):
      recent?batchLabel(recent)+(recent.phase==='empty'?'没有有效结果':'已保存 '+(recent.count||0)+' 项'):
      !hasResults && !state.dismissed && state.total?'已保存 '+state.total+' 批检索结果':'';
    show('searchNotice',hasResults || !!summary);
    show('currentSearch',hasResults);
    show('searchActivity',!!summary);
    show('searchRecords',!hasResults);
    $('closeResults').disabled=!canSelect();
    if ($('searchSummary').textContent!==summary) text('searchSummary',summary);
    show('searchResume',!!(job || recent));
    show('searchLatest',!!(job && recent));
    $('searchLatest').title=recent?batchLabel(recent)+'查看最近一次检索结果':'';
    text('searchLatest',recent?.phase==='empty'?'上次检索':'上一批结果');
    text('searchResume',job?'返回检索':recent?.phase==='empty'?'查看原因':'查看结果');
    text('searchCount',state.jobs.length||'');
    if (model.view==='search') progress();
    if (active()) {
      // A save can finish behind the exit dialog. Re-enable its buttons
      // when dispatch resumes, without repainting all records on each tick.
      if (rowsReady!==ready()) renderRows();
      else renderJobs();
    }
    updateLimit();
  }
  // Update progress in place. Replacing the queue on each packet drops keyboard
  // focus and can turn an already-pressed Cancel into Stop on the next job.
  function render(entries,node,buttons) {
    const ids=new Set(entries.map(entry=>entry.id));
    const old=new Map();
    for (const row of [...node.children]) {
      if (ids.has(row.dataset.id)) old.set(row.dataset.id,row);
      else row.remove();
    }
    for (const [i,item] of entries.entries()) {
      const title=batchLabel(item)+(item.title||source[item.source]||'检索结果');
      let row=old.get(item.id);
      if (!row) {
        row=document.createElement('div');
        row.className='searchRow';
        row.dataset.id=item.id;
        const info=document.createElement('div'), actions=document.createElement('div');
        info.className='searchInfo';
        actions.className='actions';
        info.append(document.createElement('strong'),document.createElement('p'),document.createElement('progress'));
        if (node===$('searchRows')) {
          const check=document.createElement('input');
          check.type='checkbox';
          check.onchange=()=>{
            if (canSelect()) selectSaved(state.rows.find(r=>r.id===row.dataset.id)||item,check.checked);
            renderRows();
          };
          info.append(check);
        }
        row.append(info,actions);
      }
      const [info,actions]=row.children;
      const [heading,detail,bar]=info.children;
      heading.dir='auto';
      heading.title=heading.textContent=title;
      row.dataset.phase=item.phase||item.status;
      const created=item.created?new Date(item.created*1000).toLocaleString('zh-CN',{hour12:false}):'';
      const check=info.children[3];
      if (check) {
        check.checked=state.selected.has(item.id);
        check.disabled=!canSelect();
        check.setAttribute('aria-label','选择检索记录 · '+title+(created?' · '+created:''));
        row.classList.toggle('selected',check.checked);
      }
      const saved=[phases[item.status]||'已保存',(item.count||0)+' 项',created];
      const task=item.phase?[description(item),item.phase==='failed' && queued()?'队列暂停':'',item.message]:[source[item.source],...saved];
      detail.textContent=task.filter(Boolean).join(' · ');
      bar.hidden=item.phase!=='searching'||!item.total;
      if (!bar.hidden) {
        bar.value=(item.completed||0)/item.total;
        bar.setAttribute('aria-label',title+' 检索进度');
      }
      const choices=buttons(item);
      const existing=new Map(Array.from(actions.children,el=>[el.dataset.searchAction,el]));
      for (const [action,label] of choices) {
        const btn=existing.get(action)||document.createElement('button');
        existing.delete(action);
        btn.dataset.searchAction=action;
        btn.dataset.id=item.id;
        btn.className=action==='open'||action==='retry'?'subtle':'quiet';
        btn.textContent=label;
        btn.setAttribute('aria-label',label+' · '+title+(created?' · '+created:''));
        btn.disabled=!ready() || !!check && !canSelect() || state.pending('searchStop',item.id) || state.pending('searchRetry',item.id);
        if (!btn.parentNode) actions.append(btn);
      }
      for (const el of existing.values()) el.remove();
      if (node.children[i]!==row) node.insertBefore(row,node.children[i]||null);
    }
  }
  function renderJobs() {
    show('searchQueueTitle',state.jobs.length);
    show('searchSavedTitle',state.rows.length);
    show('searchEmpty',!state.rows.length && !state.jobs.length);
    render(state.jobs,$('searchJobs'),job=>{
      if (job.phase==='failed') return [['retry','重试保存'],['open','查看结果'],['discard','放弃']];
      const actions=[['open','查看进度']];
      if (job.phase==='queued') actions.push(['cancel','撤销排队']);
      if (job.phase==='searching') actions.push(['stop','停止检索']);
      return actions;
    });
    show('searchCurrent',!!model.catalog && model.catalog.phase!=='searching');
  }
  function renderRows() {
    rowsReady=ready();
    renderJobs();
    render(state.rows,$('searchRows'),()=>[['open','打开结果'],['forget','删除记录']]);
    renderSelection();
    text('searchTotals','已保存 '+state.total+' / '+state.limit+' 批');
    const pages=Math.max(1,Math.ceil(state.total/20));
    show('searchPages',pages>1);
    text('searchPage',state.page+' / '+pages);
    $('searchPrev').disabled=state.page<=1 || state.pending('searchForget');
    $('searchNext').disabled=state.page>=pages || state.pending('searchForget');
  }

  const input=$('searchLimit');
  let editingLimit=false;
  function limitMessage(message='',error=false) {
    text('searchLimitMessage',message);
    $('searchLimitMessage').classList.toggle('invalid',error);
    show('searchLimitMessage',message);
  }
  function updateLimit() {
    const invalid=!input.validity.valid;
    input.setAttribute('aria-invalid',String(invalid));
    input.disabled=model.screen==='setup' || state.frozen;
    $('applySearchLimit').disabled=invalid || !state.loaded || state.frozen ||
      input.valueAsNumber===state.limit || state.pending('searchLimit');
  }
  function loadSettings() {
    editingLimit=false;
    input.value=state.limit;
    const offline=model.screen==='setup';
    limitMessage(offline?'下载引擎未连接，暂时无法更改保留批数。':state.loaded?'':'正在读取检索记录设置…');
    if (!offline && !state.loaded && !state.pending('searchList')) list(1);
    updateLimit();
  }
  function applyLimit(confirmed=false,revision='') {
    if ($('applySearchLimit').disabled) return;
    request('searchLimit',{limit:input.valueAsNumber,confirmed,revision});
    limitMessage('正在应用…');
    updateLimit();
  }
  function reviewLimit(s,limit) {
    const count=s.searchRemove||0;
    const effect=count?'应用后会立即删除最早的 '+count+' 批检索记录，无法恢复。':'当前无需删除记录，超出上限后将自动清理最早的记录。';
    limitMessage(effect);
    const visible=()=>model.side && !$('generalOptions').hidden && input.valueAsNumber===limit;
    if (!visible() || document.querySelector('dialog[open]')) return;
    ask('searchLimit','只保留最近 '+limit+' 批检索记录？',
      (s.message||'')+effect+'下载历史和磁盘文件会保留。',count?'应用并删除':'应用',()=>{
        if (visible()) applyLimit(true,s.revision);
      });
  }
  function receive(s) {
    const req=state.receive(s,model.catalog);
    if (!req) return;
    if (model.view==='transfers' && model.managerBack==='search' && retired()) {
      model.managerBack='compose';
      if (state.progress.back==='space') model.managerFromSpace=true;
      updateManagerBack();
    }
    if (s.reply && model.pending===s.reply && (s.reply==='searchAdd' || s.reply==='searchOpen')) {
      if (s.reply!=='searchOpen' || s.phase!=='ok') {
        model.pending='';
        lockControls(false);
      }
    }
    if (s.reply==='searchPick') {
      if (s.phase==='error' && model.catalog?.id===s.id) note(s.message||'选片未保存，请重试。',true);
    } else if (!s.reply && s.phase==='restored' && s.message) {
      feedback(s.message,true);
      if (editing()) note(s.message,true);
    } else if (s.phase==='error') {
      const message=s.message||'检索操作未完成，请重试。';
      if (s.reply==='searchForget' && active()) renderRows();
      if (s.reply==='searchLimit') limitMessage(message,true);
      else if (active()) feedback(message,true);
      else if (s.reply==='searchList' && model.side) limitMessage(message,true);
      else if (s.reply!=='searchList' && s.reply!=='searchQueue' && (foreground() || req.context?.back==='space' && space.visible)) note(message);
    } else if (s.reply==='searchAdd' && s.phase==='accepted') {
      if (model.view===req.context.view && !model.side && !model.login) {
        if (req.context.back==='space' && space.visible) space.suspend(true);
        if (!space.visible) showProgress(s.id,req.context.back);
      }
    } else if (s.reply==='searchList' || s.reply==='searchLimit') {
      if (s.phase==='confirm') reviewLimit(s,req.data.limit);
      else if (s.phase==='ok') {
        if (s.reply==='searchLimit') {
          if (input.valueAsNumber===state.limit) editingLimit=false;
          limitMessage(s.warning||'已应用，保留最近 '+state.limit+' 批。',!!s.warning);
        } else if ($('searchLimitMessage').textContent==='正在读取检索记录设置…') limitMessage();
        if (!model.side || !editingLimit && input!==document.activeElement) input.value=state.limit;
        if (s.warning) feedback(s.warning,true);
        if (active()) {
          renderRows();
          if (req.context.scroll && state.rows.length && foreground()) $('searchSavedBar').scrollIntoView({block:'start'});
        }
      }
    } else if (s.reply==='searchForget') {
      const removed=s.searchRemoved || (s.id?[s.id]:[]), failed=s.searchFailedIDs?.length||0;
      feedback(failed?'已删除 '+removed.length+' 批，'+failed+' 批删除失败，已保留选择供重试。':
        req.data.records?'已删除 '+removed.length+' 批检索记录。':'已删除这批检索记录。',!!failed);
      if (active()) renderRows();
      list();
    } else if (!s.reply && ['saved','empty','cancelled','failed'].includes(s.phase)) {
      if (s.phase==='saved') {
        const c=model.catalog;
        if (c?.searchID===s.id) {
          c.searchTransient=false;
          if (c.edited) saveSelection(c);
        }
        list();
      }
      if (s.phase==='empty') feedback(s.message||s.warning||'本批未取得有效结果。');
      if (s.phase==='cancelled') {
        const message=cancelledSearch(s.searchStatus,s.count);
        if (model.view==='search' && state.progress?.id===s.id && foreground() && ready()) {
          back();
          if (!active()) note(message,true);
        }
        feedback(message);
      }
      if (editing()) preview();
      if (model.view==='search' && state.progress?.id===s.id && foreground() && ready() &&
          !model.catalog?.edited && model.catalog?.phase!=='resolving' && ['saved','empty'].includes(s.phase)) {
        open(s.id,state.progress.back,true);
      }
    }
    paint();
  }
  function reset(online) {
    state.reset();
    leave();
    paint();
    if (online) {
      request('searchQueue');
      list(1);
    }
  }
  $('searchList').onclick=e=>{
    const btn=e.target.closest('[data-search-action]');
    if (!btn || !ready()) return;
    const {id,searchAction:action}=btn.dataset;
    const job=state.jobs.find(r=>r.id===id);
    if (action==='open') {
      if (job && job.phase!=='failed') showProgress(id,'records');
      else open(id,'records',!!job);
    }
    if (action==='retry'||action==='discard') retry(id,action==='discard');
    if (action==='stop'||action==='cancel') stop(job,action);
    if (action==='forget') forget(id);
  };
  $('searchResume').onclick=()=>{
    const job=running(), recent=state.recent;
    if (job) showProgress(job.id,'compose');
    else if (recent) open(recent.id,'compose',true);
  };
  $('returnResults').onclick=()=>resume('compose');
  $('closeResults').onclick=()=>{
    const c=model.catalog;
    if (c && editing() && canSelect()) run('edit',{id:c.id});
  };
  $('searchLatest').onclick=()=>{if (state.recent) open(state.recent.id,'compose',true);};
  $('searchCurrent').onclick=()=>resume(model.managerBack==='results'?null:'records');
  $('searchTab').onclick=$('currentRecords').onclick=$('searchRecords').onclick=()=>enter();
  $('stopSearch').onclick=()=>{
    const job=current(), done=terminal();
    if (job?.phase==='failed') retry(job.id);
    else if (job) stop(job,job.phase==='queued'?'cancel':'stop');
    else if (done) open(done.id,state.progress.back,true);
  };
  $('leaveSearch').onclick=()=>current() && running()?.phase==='failed'?enter():back();
  $('searchRefresh').onclick=()=>{feedback();list();};
  $('searchSelectPage').onchange=()=>{
    if (canSelect()) for (const row of state.rows) selectSaved(row,$('searchSelectPage').checked);
    renderRows();
  };
  $('searchClearSelection').onclick=()=>{
    if (!canSelect()) return;
    state.selected.clear();
    renderRows();
  };
  $('searchDeleteSelected').onclick=()=>forget();
  $('searchPrev').onclick=()=>list(state.page-1,true);
  $('searchNext').onclick=()=>list(state.page+1,true);
  input.oninput=()=>{
    editingLimit=true;
    const invalid=!input.validity.valid;
    limitMessage(invalid?'请输入 1–200 之间的整数。':'',invalid);
    updateLimit();
  };
  input.onkeydown=e=>{
    if (e.key==='Enter' && !e.isComposing) {e.preventDefault();applyLimit();}
  };
  $('applySearchLimit').onclick=()=>applyLimit();
  return {active,leave,enter,add,reset,receive,paint,loadSettings,attach,closed,back,backTarget,managerTarget,duplicate,saveSelection,
    accepts:s=>state.accepts(s,model.catalog),
    get busy(){
      return state.busy || state.frozen || state.pending('searchAdd') || state.pending('searchPick') ||
        state.pending('searchLimit') || state.pending('searchForget');
    },
    get id(){return state.progress?.id;},get available(){return state.busy||!!state.total||!!model.catalog?.searchID;}};
}

if (typeof module!=='undefined') module.exports={SearchSession};
