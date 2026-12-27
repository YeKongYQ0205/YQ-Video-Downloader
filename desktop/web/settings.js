'use strict';

const performanceHints={
  balanced:'根据传输速度、保存盘写入和系统负载，逐步调整并发。',
  performance:'优先使用空闲名额。内存紧张或写入变慢时会减少新任务。',
  eco:'最多同时下载 2 项，错开封装和文件核验，降低资源占用。'
};
function showPerformanceMode(){
  $('performanceMode').value=prefs.performanceMode;
  text('performanceHint',performanceHints[prefs.performanceMode]);
}
function initBandwidth() {
  const mode=$('rateMode');
  for (const option of $('performanceMode').options) mode.add(new Option(option.text,option.value));
  $('performanceMode').onchange=()=>{
    saveOption('performanceMode',$('performanceMode').value);
    showPerformanceMode();
  };
  const dialog=$('rateDialog'), input=$('rateInput'), slots=$('rateSlots');
  for (let n=1;n<=8;n++) slots.add(new Option(n+' 项',n));
  const presets=[...dialog.querySelectorAll('[data-rate]')];
  function previewRate() {
    const rate=input.valueAsNumber, n=Math.min(Number(slots.value),mode.value==='eco'?2:8);
    text('rateModeHint',performanceHints[mode.value]);
    const ok=input.validity.valid && Number.isInteger(rate);
    for (const button of presets) button.setAttribute('aria-pressed',String(rate===Number(button.dataset.rate)));
    text('rateEstimate',!ok?'请输入 0 至 1048576 之间的整数，0 表示不限速。':
      !rate?'不限速。所有批次最多同时传输 '+n+' 项。':
      n===1?'单项可用 '+size(rate*1024)+'/s。':
      '仅 1 项时可用 '+size(rate*1024)+'/s，'+n+' 项同时传输时每项约 '+size(Math.floor(rate*1024/n))+'/s。');
    $('rateApply').disabled=!ok;
  }
  $('bandwidth').onclick=$('settingsRate').onclick=()=>{
    input.value=prefs.rateKiB||0;
    slots.value=prefs.concurrency;
    mode.value=prefs.performanceMode;
    previewRate();
    dialog.showModal();
    input.focus();
    input.select();
  };
  mode.onchange=slots.onchange=input.oninput=previewRate;
  for (const button of presets) button.onclick=()=>{input.value=button.dataset.rate;previewRate();};
  $('rateCancel').onclick=()=>dialog.close();
  $('rateForm').onsubmit=e=>{
    e.preventDefault();
    if ($('rateApply').disabled) return;
    saveOptions({concurrency:Number(slots.value),rateKiB:input.valueAsNumber,performanceMode:mode.value});
    showPerformanceMode();
    $('concurrency').value=prefs.concurrency;
    settings.update();
    dialog.close();
  };
}

// 模板始终只有一份。字段块和直接输入共用同一个值，保留旧模板中的固定文字。
function createNamingEditor(changed) {
  const {nameKeys,nameParts}=VideoBatch;
  const input=$('naming'), sequence=$('nameSequence');
  let current=-1, parts=[], drag=-1;

  function controls() {
    const active=current>=0 && current<parts.length;
    [...sequence.children].forEach((el,i)=>el.setAttribute('aria-pressed',String(i===current)));
    $('nameLeft').disabled=!active || current===0;
    $('nameRight').disabled=!active || current===parts.length-1;
    $('nameRemove').disabled=!active;
    show('blockTools',active);
    text('blockHint',active?'选中第 '+(current+1)+' 项，可拖动排序':'');
  }
  function select(index,focus=false) {
    current=index;
    controls();
    if (focus) (sequence.children[current]||$('nameTokens').firstElementChild).focus({preventScroll:true});
  }
  function render(blocks) {
    // 移动时相邻的两段固定文字仍独立，反向移动可原样还原。
    // 空模板沿用默认命名，界面以可编辑的标题块表示。
    parts=blocks || nameParts(input.value || '{标题}');
    current=Math.min(current,parts.length-1);
    sequence.replaceChildren(...parts.map((part,index)=>{
      const token=document.createElement('button');
      const field=part.startsWith('{') && nameKeys.includes(part.slice(1,-1)) && part.endsWith('}');
      token.textContent=field?part.slice(1,-1):part.trim() || '空格';
      token.classList.toggle('literal',!field);
      token.title=field?'可拖动，或按方向键移动':part.replaceAll(' ','␣');
      token.setAttribute('aria-label','第 '+(index+1)+' 项，'+token.textContent);
      token.draggable=true;
      token.onclick=()=>select(index);
      token.onkeydown=e=>{
        if (e.isComposing || !['ArrowLeft','ArrowRight','Backspace','Delete'].includes(e.key)) return;
        e.preventDefault();
        current=index;
        if (e.key==='Delete'||e.key==='Backspace') remove();
        else move(index+(e.key==='ArrowLeft'?-1:1));
      };
      token.ondragstart=e=>{
        drag=index;
        e.dataTransfer.effectAllowed='move';
        e.dataTransfer.setData('text/plain',part);
        select(index);
      };
      token.ondragover=e=>{
        if (drag<0) return;
        e.preventDefault();
        e.stopPropagation();
        e.dataTransfer.dropEffect='move';
        token.classList.add('drop');
      };
      token.ondragleave=()=>token.classList.remove('drop');
      token.ondrop=e=>{
        if (drag<0) return;
        e.preventDefault();
        e.stopPropagation();
        token.classList.remove('drop');
        current=drag;
        drag=-1;
        move(index);
      };
      token.ondragend=()=>{drag=-1;token.classList.remove('drop');};
      return token;
    }));
    controls();
  }
  function replace(value,index=-1,focus=false,blocks) {
    if (value.length>input.maxLength) {render();return note('命名模板最多 80 字。');}
    input.value=value;
    current=index;
    render(blocks);
    if (focus) select(current,true);
    changed();
  }
  function move(index) {
    if (index<0 || index>=parts.length || current<0) return;
    const next=[...parts];
    next.splice(index,0,...next.splice(current,1));
    replace(next.join(''),index,true,next);
  }
  function remove() {
    if (current<0) return;
    const next=[...parts];
    next.splice(current,1);
    replace(next.join(''),Math.min(current,next.length-1),true,next);
  }
  function insert(piece) {
    if (!input.hidden) {
      if (input.value.length+piece.length-(input.selectionEnd-input.selectionStart)>input.maxLength)
        return note('命名模板最多 80 字。');
      input.setRangeText(piece,input.selectionStart,input.selectionEnd,'end');
      input.focus();
      render();
      changed();
      return;
    }
    const next=[...parts], index=current<0?next.length:current+1;
    next.splice(index,0,piece);
    replace(next.join(''),index,false,next);
  }
  function raw(enabled) {
    show('naming',enabled);
    show('nameBlocks',!enabled);
    text('nameRaw',enabled?'分块编辑':'直接输入');
    $('nameRaw').setAttribute('aria-pressed',String(enabled));
  }
  for (const key of nameKeys) {
    const token=document.createElement('button');
    token.textContent=key;
    token.onclick=()=>insert('{'+key+'}');
    $('nameTokens').append(token);
  }
  for (const piece of [' - ','_',' ',' · ','.','[',']','(',')']) {
    const separator=document.createElement('button');
    separator.textContent=piece.trim()||'空格';
    separator.title='插入 '+piece.replaceAll(' ','␣');
    separator.onclick=()=>insert(piece);
    $('nameSeparators').append(separator);
  }
  $('nameLeft').onclick=()=>move(current-1);
  $('nameRight').onclick=()=>move(current+1);
  $('nameRemove').onclick=remove;
  $('nameRaw').onclick=()=>{raw(input.hidden);if (!input.hidden) input.focus();};
  input.oninput=input.onchange=input.oncompositionend=e=>{
    if (e?.isComposing) return;
    current=-1;
    render();
    changed();
  };
  return value=>{
    input.value=value||'';
    current=-1;
    raw(false);
    render();
  };
}

// The about page owns both confirmation steps. Only a fresh reply from the
// host can arm step two. Reopening the dialog always starts over.
function initUninstall() {
  const dialog=$('uninstallDialog'), consent=$('acknowledgeUninstall');
  const review=$('reviewUninstall'), finish=$('finishUninstall');
  const clear=$('clearLogins'), clearSettings=$('clearSettings'), clearHistory=$('clearHistory');
  const choices=[clearSettings,clearHistory,clear];
  function describeLoginChoice() {
    text('clearLoginsHint',clear.checked?'仅清除本机 YQ 保存的登录状态，不影响浏览器。':'保留登录信息，重新安装后可能仍可直接使用账号。');
  }
  for(const choice of choices) choice.onchange=()=>{
    describeLoginChoice();
    consent.checked=false;
    finish.disabled=true;
  };
  let ticket='';
  function step(last) {
    text('uninstallTitle',last?'确认退出并卸载？':'卸载 YQ视频下载器？');
    text('uninstallStep','v'+updates.version+'  ·  '+(last?'最后确认':'第 1 步，共 2 步'));
    show('uninstallDraft',!!$('links').value.trim());
    show('uninstallConsent',last);
    review.hidden=last;
    review.disabled=last;
    finish.hidden=!last;
    finish.disabled=true;
    consent.checked=false;
  }
  function cancel() {
    ticket='';
    dialog.close();
    post('cancelUninstall');
  }
  function allowed() {
    const reason=maintenanceBlock();
    if (!reason && updates.installed && model.side && !$('aboutOptions').hidden) return true;
    if (dialog.open) cancel();
    if (reason) note(reason);
    return false;
  }
  $('uninstall').onclick=()=>{
    if (document.querySelector('dialog[open]') || !allowed()) return;
    ticket='';
    for(const choice of choices) {
      choice.checked=true;
      choice.disabled=false;
    }
    consent.disabled=false;
    describeLoginChoice();
    step(false);
    dialog.showModal();
  };
  dialog.oncancel=e=>{e.preventDefault();cancel();};
  $('cancelUninstall').onclick=$('closeUninstall').onclick=cancel;
  review.onclick=()=>{
    if (!dialog.open || review.hidden || !allowed()) return;
    review.disabled=true;
    post('reviewUninstall');
  };
  consent.onchange=()=>{finish.disabled=!ticket || !consent.checked;};
  finish.onclick=()=>{
    if (!dialog.open || finish.hidden || !ticket || !consent.checked || !allowed()) return;
    finish.disabled=consent.disabled=true;
    for(const choice of choices) choice.disabled=true;
    post('uninstall',{ticket,confirmed:true,clearSettings:clearSettings.checked,
      clearHistory:clearHistory.checked,clearLogins:clear.checked});
    ticket='';
  };
  return s=>{
    if (s.ticket && dialog.open && review.disabled && !review.hidden && allowed()) {
      ticket=s.ticket;
      step(true);
      $('cancelUninstall').focus();
    } else if (!s.ticket) {
      ticket='';
      consent.disabled=false;
      dialog.close();
      if (s.message) note(s.message);
    }
  };
}

// 仅复用内容勾选区。确认窗口使用独立快照，格式、语言和章节取自设置页。
function createMediaEditor(batch,onSave) {
  const root=batch?$('contentOptions').cloneNode(true):$('contentOptions');
  if (batch) {
    for (const node of [root,...root.querySelectorAll('[id]')])
      node.id='batch'+node.id[0].toUpperCase()+node.id.slice(1);
    $('batchMedia').append(root);
  }
  const boxes=[...root.querySelectorAll('[data-content]')];
  const all=root.querySelector('.contentHeading input'), hint=root.querySelector('.contentHint');
  const languages=batch?[]:[...$('subtitleOptions').querySelectorAll('input')];
  const formats=batch?[]:[...$('dmTypes').querySelectorAll('input')];
  const selectors=batch?[]:['videoFormat','saveMode','audioFormat','quality','codec','audioQuality'];
  const choices=()=>Object.fromEntries(boxes.map(box=>[box.dataset.content,!box.disabled && box.checked]));
  let current;

  function fill(value,available) {
    let p=VideoBatch.mediaConfig(value);
    const checked=VideoBatch.checkedContent(p);
    for (const box of boxes) {
      const key=box.dataset.content;
      if (available) box.parentElement.hidden=box.disabled=!available[key];
      box.checked=!box.disabled && checked[key];
    }
    if (available) {
      for (const line of root.querySelectorAll('.contentLine'))
        line.hidden=!line.querySelector('label:not([hidden])');
      p=VideoBatch.withContent(p,choices());
    }
    current=p;
    const visible=boxes.filter(box=>!box.disabled);
    const n=visible.filter(box=>box.checked).length;
    all.disabled=!visible.length;
    all.checked=n>0 && n===visible.length;
    all.indeterminate=n>0 && !all.checked;
    const {video,audio,images}=VideoBatch.contentChoices(p);
    hint.classList.toggle('invalid',!n);
    hint.textContent=!n?'请至少勾选一项下载内容。':
      video && audio?'视频保留原声，同时另存一份音频文件。':
      video?'视频保留原声。勾选「音频」可另存音频文件。':
      audio && images?'分别保存视频中的音频和图文作品中的原图。':
      audio?'仅提取音频，不保存视频文件。':
      images?'图文按顺序保存原图，文案可单独勾选。':'只保存已勾选的内容。';
    if (batch) return p;

    for (const name of selectors) $(name).value=p[name];
    for (const box of languages) box.checked=p.subtitleLanguages.includes(box.value);
    for (const box of formats) box.checked=p.danmakuFormats.includes(box.value);
    $('chapters').checked=p.chapters;
    const embedded=p.saveMode!=='separate';
    const audioHint=p.audioFormat==='original'?'保留音轨原有编码，扩展名随音轨而定。':
      ['wav','flac'].includes(p.audioFormat)?'转换为无损格式不会提升源音质。':'';
    text('formatHint',(embedded?(p.saveMode==='both'?'内嵌到视频，同时保留独立文件。':'内嵌到视频，文案始终另存。'):
      '封面、字幕和弹幕与视频分别保存。')+audioHint);
    text('dmHint',p.danmakuExternal?'保留 MP4，弹幕单独保存。':
      embedded?'内嵌弹幕使用 MKV 和 ASS 格式，勾选的格式用于独立保存。'+
        (p.subtitles.length && p.danmaku.length?'同时生成字幕和弹幕的组合轨道。':''):
      '勾选「弹幕」后生效。可多选格式，ASS 可在播放器中显示滚动弹幕。');
    return p;
  }
  function commit(value) {
    fill(value);
    onSave(current);
  }
  function change({target}) {
    if (target===all) for (const box of boxes) box.checked=!box.disabled && all.checked;
    const next={...current};
    if (!batch) {
      if (languages.includes(target) && target.checked) {
        if (target===$('subAuto')) {
          for (const box of languages) box.checked=target===box;
        } else $('subAuto').checked=false;
      }
      if (!languages.some(box=>box.checked)) $('subAuto').checked=true;
      if (!formats.some(box=>box.checked)) $('dmAss').checked=true;
      const checked=inputs=>inputs.filter(box=>box.checked).map(box=>box.value);
      next.subtitleLanguages=checked(languages);
      next.danmakuFormats=checked(formats);
      next.chapters=$('chapters').checked;
      for (const name of selectors) next[name]=$(name).value;
      if (target===$('videoFormat') || target===$('saveMode')) next.danmakuExternal=false;
    }
    const media=VideoBatch.withContent(next,choices());
    if (!VideoBatch.mp4Conflict(media)) return commit(media);
    fill(current);
    const dialog=$('mp4Conflict');
    dialog.returnValue='cancel';
    dialog.onclose=()=>{
      if (dialog.returnValue==='external') commit({...media,danmakuExternal:true});
      if (dialog.returnValue==='mkv') commit({...media,videoFormat:'mkv',danmakuExternal:false});
    };
    dialog.showModal();
  }
  for (const input of [...boxes,all,...languages,...formats,...selectors.map($)]) input.onchange=change;
  if (!batch) $('chapters').onchange=change;
  return {fill};
}
// 有效值直接写入当前偏好。数值和文件名独立校验，编辑中的无效输入不会覆盖其他选项。
function initSettings() {
  const radios=name=>[...document.querySelectorAll('input[name='+name+']')];
  const themes=radios('theme'), closeActions=radios('closeAction');
  const count=$('concurrency'), naming=$('naming');
  const policyHelp={
    ask:'发现已保存的项目时，逐项选择跳过或另存一份。',
    match:'仅自动跳过已核实的相同规格。规格不同或无法确认时仍会询问。',
    copy:'在新的批次文件夹中保存，原文件不变。'
  };
  let previewTimer, previewID=0;
  const loadName=createNamingEditor(()=>{
    const value=naming.value.trim();
    if (VideoBatch.validNaming(value) && value!==(prefs.naming||'')) saveOption('naming',value);
    update();
  });

  function example() {
    const rule=prefs.naming||'';
    const sample=VideoBatch.namingPreview(rule,prefs,true);
    return !rule && prefs.autoNumber?'示例　'+VideoBatch.namingPreview('',prefs)+'　·　批量 '+sample:
      '示例　'+sample+(prefs.autoNumber && !rule.includes('{序号}')?'（批量）':'');
  }
  function preview(error) {
    clearTimeout(previewTimer);
    const ticket=--previewID, c=model.catalog;
    text('namePreview',error || example());
    if (error || !c?.selected.size || !model.home.canPlan || !model.side ||
        (!prefs.naming && (prefs.autoNumber || c.selected.size<2))) return;
    const batch=c.submission(selectionOptions(),{action:'plan'});
    if (!batch) return;
    // 负序号与结果页预检隔离。最终的文件名、截断与重名序号由引擎核对。
    previewTimer=setTimeout(()=>{
      if (ticket===previewID && model.side && c===model.catalog) post('plan',{...batch.request,ticket});
    },160);
  }
  function receivePreview(s) {
    if (s.ticket!==previewID || !model.side || s.id!==model.catalog?.id) return;
    const p=s.plan;
    text('namePreview',p?.example && !p.allSkipped?'示例　'+p.example+'（本批首项'+
      (p.skipped?.length?'，已跳过 '+p.skipped.length+' 项':'')+'）':example());
  }
  function validCount() {
    return count.validity.valid && Number.isInteger(count.valueAsNumber);
  }
  function update() {
    const nameError=VideoBatch.validNaming(naming.value.trim())?'':'请插入有效字段，勿使用路径或特殊符号。';
    const invalidCount=!validCount();
    count.setAttribute('aria-invalid',String(invalidCount));
    text('countHint',invalidCount?'并发数应为 1 至 8 之间的整数。':'所有批次共用 1 至 8 个下载名额');
    $('countHint').classList.toggle('invalid',invalidCount);
    $('less').disabled=prefs.concurrency<=1 && !invalidCount;
    $('more').disabled=prefs.concurrency>=8 && !invalidCount;
    naming.setAttribute('aria-invalid',String(!!nameError));
    const explicitNumber=!!prefs.naming?.includes('{序号}');
    $('autoNumber').disabled=explicitNumber;
    $('autoNumber').checked=!explicitNumber && prefs.autoNumber;
    text('namingHelp','点击字段添加，拖动可排序。'+(explicitNumber?
      '已按「序号」字段的位置编号，移除该字段后可切换自动编号。':
      prefs.autoNumber?'集号沿用原集号或分 P，序号按本批下载顺序排列。':'同批重名时用「夏日 (1)」「夏日 (2)」这样的后缀区分。'));
    show('scopeOption',prefs.autoResolve);
    $('resolveScope').disabled=!prefs.autoResolve;
    text('resolveHint',!prefs.autoResolve?'开启后自动获取可用画质、音轨和大小，下载前仍需确认。':
      prefs.resolveScope==='all'?'检索后自动解析所有可选项目，包括筛选隐藏的项目。保留当前勾选，可随时停止。':
      '自动解析已勾选的待解析项目。之后勾选的项目会接着解析，可随时停止。');
    text('repeatHint',policyHelp[prefs.repeatPolicy||'ask']);
    text('closeHint',prefs.closeAction==='tray'?'隐藏后继续检索、下载和录制，右键点击托盘图标可退出。':'有检索、下载或录制任务时，退出前会先询问。');
    text('audioHint',prefs.audioQuality==='best'?'优先无损或高码率音轨，解析后可逐项改选。':
      '优先选择最接近 '+prefs.audioQuality+' kbps 的独立音轨。手选优先，混流沿用原声。');
    preview(nameError);
  }
  const globalEditor=createMediaEditor(false,value=>{saveOptions(value);update();});
  const batchEditor=createMediaEditor(true,updateBatchMedia);
  function load() {
    searches.loadSettings();
    showPerformanceMode();
    globalEditor.fill(prefs);
    for (const radio of [...themes,...closeActions]) radio.checked=radio.value===prefs[radio.name];
    for (const id of ['notify','autoResolve']) $(id).checked=prefs[id];
    $('resolveScope').value=prefs.resolveScope;
    $('aboutAutoUpdate').checked=prefs.autoUpdate;
    count.value=prefs.concurrency;
    $('repeatPolicy').value=prefs.repeatPolicy||'ask';
    loadName(prefs.naming);
    displayFolder();
    update();
  }
  $('resetOutput').onclick=()=>{
    const defaults=VideoBatch.mediaConfig();
    globalEditor.fill(defaults);
    saveOptions(defaults);
    update();
  };
  $('nameDefault').onclick=()=>{
    loadName('');
    saveOptions({naming:'',autoNumber:true});
    update();
  };
  for (const el of [...themes,...closeActions,$('repeatPolicy'),$('resolveScope'),$('autoResolve'),$('notify'),$('aboutAutoUpdate'),$('autoNumber')]) {
    el.onchange=()=>{
      const key=el.id==='aboutAutoUpdate'?'autoUpdate':el.name||el.id;
      saveOption(key,el.type==='checkbox'?el.checked:el.value);
      update();
    };
  }
  // 原生选择器确认后直接应用，取消或失败仍由引擎回传原目录。
  for (const id of ['choose','defaultFolder']) $(id).onclick=()=>run(id);
  count.oninput=count.onchange=()=>{
    if (validCount() && count.valueAsNumber!==prefs.concurrency) saveOption('concurrency',count.valueAsNumber);
    update();
  };
  for (const [id,step] of [['less',-1],['more',1]]) $(id).onclick=()=>{
    count.value=Math.max(1,Math.min(8,prefs.concurrency+step));
    count.oninput();
  };
  return {load,receivePreview,update,batchEditor};
}
