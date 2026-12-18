'use strict';

// 模板始终只有一份。字段块和直接输入共用同一个值，保留旧模板中的固定文字。
function createNamingEditor(changed) {
  const {nameKeys,nameParts,namePresets}=VideoBatch;
  const input=$('naming'), sequence=$('nameSequence'), preset=$('namePreset');
  const specs=' [{画质} {编码}]';
  let current=-1, parts=[], drag=-1;

  function controls() {
    const active=current>=0 && current<parts.length;
    [...sequence.children].forEach((el,i)=>el.setAttribute('aria-pressed',String(i===current)));
    $('nameLeft').disabled=!active || current===0;
    $('nameRight').disabled=!active || current===parts.length-1;
    $('nameRemove').disabled=!active;
    text('blockHint',active?'选中第 '+(current+1)+' 项，可拖动排序':'点击下方字段添加');
  }
  function select(index,focus=false) {
    current=index;
    controls();
    if (focus) (sequence.children[current]||$('nameTokens').firstElementChild).focus({preventScroll:true});
  }
  function render(blocks) {
    preset.value=Object.keys(namePresets).find(key=>namePresets[key]===input.value) ??
      ['episode','course'].find(key=>namePresets[key]+specs===input.value) ?? 'custom';
    $('nameSpec').checked=input.value.endsWith(specs);
    $('nameSpec').disabled=!$('nameSpec').checked && /\{(画质|编码)\}/.test(input.value);
    $('nameSpec').parentElement.title=$('nameSpec').disabled?'模板已包含画质或编码，可直接调整字段。':'在名称末尾添加画质和编码';
    // 移动时相邻的两段固定文字仍独立，反向移动可原样还原。
    parts=blocks || nameParts(input.value);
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
  function expand(open) {
    show('nameEditor',open);
    text('editName',open?'收起规则':'编辑规则');
    $('editName').setAttribute('aria-expanded',String(open));
    if (open) reveal();
  }
  function reveal() {
    const el=$('namingOptions'), pane=$('downloadOptions');
    if (pane.hidden) return;
    const top=pane.getBoundingClientRect().top, bottom=el.getBoundingClientRect().bottom;
    if (bottom<=top+pane.clientHeight) return;
    const siblings=[...pane.querySelectorAll('.folderGroup,.option')];
    const first=siblings.find(row=>bottom-row.getBoundingClientRect().top+10<=pane.clientHeight)||el;
    pane.scrollTop+=first.getBoundingClientRect().top-top;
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
  $('nameSpec').onchange=e=>replace(e.target.checked?(input.value.trim()||'{标题}')+specs:input.value.slice(0,-specs.length));
  $('nameRaw').onclick=()=>{raw(input.hidden);if (!input.hidden) input.focus();reveal();};
  $('editName').onclick=()=>expand($('nameEditor').hidden);
  $('nameDefault').onclick=()=>replace('');
  preset.onchange=()=>{
    if (preset.value==='custom') {
      expand(true);
      if (!input.value) replace('{标题}');
      return;
    }
    replace(namePresets[preset.value]);
    reveal();
  };
  input.oninput=input.onchange=()=>{current=-1;render();changed();};
  return value=>{
    input.value=value||'';
    current=-1;
    raw(false);
    expand(false);
    render();
  };
}

// Profiles edit only the current settings draft. Use generated option keys,
// never a user-supplied name as an element ID or a property of an object.
function initMediaProfiles(read,fill,changed) {
  const {mediaConfig,mediaPresets,validProfileName}=VideoBatch;
  const select=$('mediaPreset'), dialog=$('profileDialog'), input=$('profileName');
  const key=v=>JSON.stringify(mediaConfig(v));
  const entries=new Map();
  const custom=new Option('自定义','custom');
  custom.hidden=custom.disabled=true;
  let profiles=[];

  function render() {
    entries.clear();
    const standard=mediaPresets.standard;
    entries.set('standard',standard);
    select.replaceChildren(new Option(standard.name,'standard'));
    // Keep room for the disclosure arrow even with a 24-character profile.
    if ('HTMLSelectedContentElement' in window) {
      const face=document.createElement('button');
      face.type='button';
      face.append(document.createElement('selectedcontent'));
      select.prepend(face);
    }
    if (!profiles.length) return;
    const mine=document.createElement('optgroup');
    mine.label='我的预设';
    profiles.forEach((profile,i)=>{
      const id='mine-'+i;
      entries.set(id,profile);
      const label=profile.name===standard.name?profile.name+'（个人）':profile.name;
      mine.append(new Option(label,id));
    });
    select.append(mine);
  }
  function update(draft,invalid) {
    const config=key(draft);
    let id=select.value;
    if (invalid) id='custom';
    else if (!entries.has(id) || key(entries.get(id))!==config)
      id=[...entries].find(([,profile])=>key(profile)===config)?.[0]||'custom';
    // Custom is a temporary label for the current settings, never a menu choice.
    if (id==='custom') {
      if (!custom.parentNode) select.append(custom);
    } else custom.remove();
    select.value=id;
    show('removeProfile',select.value.startsWith('mine-'));
    $('saveProfile').disabled=!!invalid;
    select.title=select.selectedOptions[0]?.textContent||'';
  }
  select.onchange=()=>{
    if (entries.has(select.value)) fill(mediaConfig(entries.get(select.value)));
    changed();
  };
  function validateName() {
    const name=input.value.trim();
    const error=!name?'请输入预设名称。':name==='自定义'?'「自定义」用于标记临时调整，请换一个名称。':
      !validProfileName(name)?'请使用 1 至 24 个可见字符。':
      [...entries.values()].some(p=>p.name===name)?'已有同名预设，请换一个名称。':'';
    const valid=!error;
    text('profileError',error||'添加后点击「保存设置」即可保留。');
    $('profileError').classList.toggle('invalid',!!name && !valid);
    input.setAttribute('aria-invalid',String(!!name && !valid));
    $('addProfile').disabled=!valid;
    return valid;
  }
  input.oninput=input.onchange=validateName;
  $('saveProfile').onclick=()=>{
    input.value='';
    validateName();
    dialog.showModal();
  };
  $('dismissProfile').onclick=()=>dialog.close();
  $('profileForm').onsubmit=e=>{
    e.preventDefault();
    if (!validateName()) return;
    profiles.push({name:input.value.trim(),...mediaConfig(read())});
    render();
    select.value='mine-'+(profiles.length-1);
    dialog.close();
    changed();
    select.focus({preventScroll:true});
  };
  $('removeProfile').onclick=()=>{
    const active=entries.get(select.value);
    if (!profiles.includes(active)) return;
    ask('profile','移除下载预设？','移除「'+active.name+'」后，当前下载选项保持不变。保存设置后生效。','移除',()=>{
      profiles=profiles.filter(entry=>entry!==active);
      render();
      changed();
      select.focus({preventScroll:true});
    });
  };
  return {
    load(values) { profiles=values.slice();render(); },
    update,
    get profiles(){return profiles;}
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

// 下载设置、下载内容、通用和更新偏好共享草稿。账号和站点授权仍由各自的确认流程管理。
function initSettings() {
  const radios=name=>[...document.querySelectorAll('input[name='+name+']')];
  const modes=radios('mode'), qualities=radios('quality'), languages=radios('subtitles'), themes=radios('theme');
  const closeActions=radios('closeAction');
  const count=$('concurrency'), leave=$('leaveSettings');
  const policyHelp={
    ask:'发现已保存的项目时，逐项选择跳过或另存一份。',
    match:'仅自动跳过已核实的相同规格。规格不同或无法确认时仍会询问。',
    copy:'在新的批次文件夹中保存，原文件不变。'
  };
  let dirty=false, folder=null, pendingSave=null, onLeave=null, previewTimer, previewID=0;
  const loadName=createNamingEditor(update);
  const profiles=initMediaProfiles(fields,fillMedia,update);

  function fields() {
    const mode=modes.find(r=>r.checked).value;
    return {mode,quality:qualities.find(r=>r.checked).value,codec:mode?'':$('codec').value,cover:$('cover').checked,
      subtitles:$('withSubtitles').checked?languages.filter(el=>el.checked).map(el=>el.value):[],
      audioQuality:$('audioQuality').value,profiles:profiles.profiles,
      autoResolve:$('autoResolve').checked,resolveScope:$('resolveScope').value,autoUpdate:$('aboutAutoUpdate').checked,
      theme:themes.find(r=>r.checked).value,closeAction:closeActions.find(r=>r.checked).value,
      notify:$('notify').checked,concurrency:count.valueAsNumber,
      naming:$('naming').value.trim(),repeatPolicy:$('repeatPolicy').value};
  }
  function mark(value) {
    if (dirty===value) return;
    dirty=value;
    post('settingsDirty',{dirty});
  }
  function refreshActions() {
    show('settingsActions',dirty||!$('downloadOptions').hidden||!$('mediaOptions').hidden||!$('generalOptions').hidden||!$('aboutOptions').hidden);
  }
  function preview(draft,error) {
    clearTimeout(previewTimer);
    const ticket=--previewID;
    const c=model.catalog;
    const example=()=>text('namePreview',draft.naming?'示例　'+VideoBatch.namingPreview(draft.naming,draft):
      '默认按标题命名，批量下载时自动编号。');
    if (error) return text('namePreview',error);
    if (!c?.selected.size || !model.home.canPlan || !model.side || !draft.naming) return example();
    const batch=c.submission(draft,{action:'plan'});
    if (!batch) return example();
    text('namePreview','正在预览所选项目…');
    // 负序号与结果页的预检隔离。文件名、截断及重名序号均来自实际提交所用的引擎。
    previewTimer=setTimeout(()=>{
      if (ticket===previewID && model.side && c===model.catalog) post('plan',{...batch.request,ticket});
    },160);
  }
  function receivePreview(s) {
    if (s.ticket!==previewID || !model.side || s.id!==model.catalog?.id) return;
    const p=s.plan;
    text('namePreview',p?.allSkipped?'所选项目均已保存，当前策略将全部跳过。':
      p?.example?'本批首项　'+p.example+(p.skipped?.length?'（已跳过 '+p.skipped.length+' 项）':''):
      '示例　'+VideoBatch.namingPreview($('naming').value.trim(),fields()));
  }
  function update() {
    const draft=fields();
    const subtitles=$('withSubtitles').checked;
    const mediaError=subtitles && !draft.subtitles.length?'请选择字幕语言或关闭字幕。':
      draft.mode==='extras' && !draft.cover && !subtitles?'请至少选择封面或字幕。':'';
    const nameError=VideoBatch.validNaming(draft.naming)?'':'请插入有效字段，勿使用路径或特殊符号。';
    const countError=count.validity.valid && Number.isInteger(draft.concurrency)?'':'并发数应为 1 至 8 之间的整数。';
    const error=countError || nameError || mediaError;
    profiles.update(draft,mediaError);
    show('trackOptions',!draft.mode);
    show('audioOptions',draft.mode!=='extras');
    $('audioQuality').disabled=draft.mode==='extras';
    show('scopeOption',draft.autoResolve);
    $('resolveScope').disabled=!draft.autoResolve;
    text('resolveHint',!draft.autoResolve?'开启后自动获取可用画质、音轨和大小，下载前仍需确认。':
      draft.resolveScope==='all'?'检索后解析全部可选项目，包括筛选隐藏的项目。保留当前勾选，可随时停止。':
      '自动解析已勾选的待解析项目。之后勾选的项目会接着解析，可随时停止。');
    show('subtitleOptions',subtitles);
    $('codec').disabled=!!draft.mode;
    count.setAttribute('aria-invalid',String(!!countError));
    $('less').disabled=draft.concurrency<=1;
    $('more').disabled=draft.concurrency>=8;
    $('naming').setAttribute('aria-invalid',String(!!nameError));
    text('repeatHint',policyHelp[draft.repeatPolicy]);
    text('closeHint',draft.closeAction==='tray'?'隐藏后继续下载，右键点击托盘图标可退出。':'正在下载或有未保存的设置时，退出前会先询问。');
    text('audioHint',draft.audioQuality==='best'?'优先无损或高码率音轨，解析后可逐项改选。':
      '优先选择最接近 '+draft.audioQuality+' kbps 的独立音轨。手选优先，混流沿用原声。');
    text('outputHint',draft.mode==='audio'?'保存为 M4A。没有独立音轨时先下载视频再提取。':
      draft.mode==='extras'?'只保存选中的封面或字幕，跳过视频和音频。':
      '解析后可逐项调整音轨、画质和编码。');
    const summary=VideoBatch.outputLabel(draft,true);
    text('outputSummary',draft.mode?summary:summary+' · '+(draft.quality==='best'?'最高画质':draft.quality+'p'));
    const downloads=!!folder || draft.naming!==(prefs.naming||'') || draft.concurrency!==prefs.concurrency ||
      draft.repeatPolicy!==(prefs.repeatPolicy||'ask') || !!nameError || !!countError;
    const media=!!mediaError || draft.mode!==prefs.mode || draft.quality!==prefs.quality || draft.codec!==prefs.codec ||
      draft.audioQuality!==prefs.audioQuality || JSON.stringify(draft.profiles)!==JSON.stringify(prefs.profiles) ||
      draft.cover!==prefs.cover || draft.subtitles.join()!==prefs.subtitles.join();
    const general=draft.theme!==prefs.theme || draft.closeAction!==prefs.closeAction || draft.notify!==prefs.notify ||
      draft.autoResolve!==prefs.autoResolve || draft.resolveScope!==prefs.resolveScope;
    const about=draft.autoUpdate!==prefs.autoUpdate;
    $('downloadTab').classList.toggle('modified',downloads);
    $('mediaTab').classList.toggle('modified',media);
    $('generalTab').classList.toggle('modified',general);
    $('aboutTab').classList.toggle('modified',about);
    mark(downloads||media||general||about);
    text('outputPreview',error||(dirty?'更改尚未保存':'设置已保存'));
    $('outputPreview').classList.toggle('invalid',!!error);
    $('applyOutput').disabled=$('saveSettings').disabled=!!error;
    refreshActions();
    preview(draft,nameError);
    return !error;
  }
  function fillMedia(value) {
    for (const radio of [...modes,...qualities]) radio.checked=radio.value===value[radio.name];
    $('codec').value=value.codec;
    $('audioQuality').value=value.audioQuality;
    $('cover').checked=value.cover;
    $('withSubtitles').checked=value.subtitles.length>0;
    for (const box of languages) box.checked=value.subtitles.includes(box.value);
  }
  function load() {
    if (folder) post('discardFolder',{ticket:folder.ticket});
    folder=null;
    profiles.load(prefs.profiles);
    fillMedia(prefs);
    for (const radio of themes) radio.checked=radio.value===prefs.theme;
    for (const radio of closeActions) radio.checked=radio.value===prefs.closeAction;
    $('notify').checked=prefs.notify;
    $('autoResolve').checked=prefs.autoResolve;
    $('resolveScope').value=prefs.resolveScope;
    $('aboutAutoUpdate').checked=prefs.autoUpdate;
    count.value=prefs.concurrency;
    $('repeatPolicy').value=prefs.repeatPolicy||'ask';
    loadName(prefs.naming);
    syncTheme();
    displayFolder();
    update();
  }
  function save(done) {
    if (model.pending || pendingSave || !update()) return;
    const draft=fields();
    if (folder) {
      // 确认本地偏好可写后才提交本机目录票据。失败时保留表单并恢复原偏好。
      if (!persistOptions(preferences({...prefs,...draft}))) return;
      pendingSave={draft,done};
      run('applyFolder',{ticket:folder.ticket});
      return;
    }
    if (!saveOptions(draft,true)) return;
    update();
    done?.();
  }
  function finishFolder(ok) {
    if (!pendingSave) return;
    const {draft,done}=pendingSave;
    pendingSave=null;
    if (!ok) {persistOptions(prefs);return;}
    folder=null;
    commitOptions(preferences({...prefs,...draft}));
    displayFolder();
    update();
    done?.();
  }
  function resetEngine() {
    // A folder ticket belongs to the native picker in the previous engine.
    // Never submit it after a reconnect, even when a new ticket has the same ID.
    finishFolder(false);
    const lost=!!folder;
    folder=null;
    return lost;
  }
  function receiveFolder(s) {
    if (model.pending!==s.reply) return;
    model.pending='';
    if (s.ticket && s.folder) {
      folder=s.folder===model.home.folder?null:s;
      if (!folder) post('discardFolder',{ticket:s.ticket});
    }
    lockControls();
    displayFolder();
    update();
    if (s.warning) note(s.warning);
    $('choose').focus({preventScroll:true});
  }
  function guard(done,exit=false) {
    if (leave.open || pendingSave) return;
    if (!dirty) return done();
    onLeave=done;
    text('leaveHelp',$('applyOutput').disabled?'部分设置还需要调整。请继续编辑或放弃本次更改。':
      '所有设置分类中的修改和新增预设将一起保存。');
    text('saveSettings',exit?'保存并继续':'保存并返回');
    leave.showModal();
  }
  $('keepEditing').onclick=()=>leave.close();
  $('discardSettings').onclick=()=>{
    const done=onLeave;
    leave.close();
    load();
    done?.();
  };
  $('saveSettings').onclick=()=>{const done=onLeave;leave.close();save(done);};
  // WebView can deliver the previous close event after a second prompt opens.
  leave.onclose=()=>{if (!leave.open) onLeave=null;};
  for (const el of [...modes,...qualities,...closeActions,$('cover'),$('codec'),$('audioQuality'),$('notify'),$('repeatPolicy'),
    $('autoResolve'),$('resolveScope'),$('aboutAutoUpdate')]) el.onchange=update;
  for (const el of themes) el.onchange=()=>{syncTheme();update();};
  $('withSubtitles').onchange=e=>{
    if (e.target.checked && !languages.some(el=>el.checked)) $('subAuto').checked=true;
    update();
    if (e.target.checked) $('subtitleOptions').scrollIntoView({block:'nearest'});
  };
  for (const box of languages) box.onchange=()=>{
    if (box.checked) {
      if (box===$('subAuto')) {
        for (const el of languages) if (el!==box) el.checked=false;
      } else $('subAuto').checked=false;
    }
    update();
  };
  $('outputOptions').onclick=()=>side(true,$('outputOptions'));
  $('outputSettings').onclick=()=>{settingsTab('media');$('mediaTab').focus();};
  $('resetOutput').onclick=()=>{$('mediaPreset').value='standard';fillMedia(preferences());update();};
  $('cancelOutput').onclick=()=>{
    load();
    if (model.returnTo===$('outputOptions')) side(false);
    else if (!$('mediaOptions').hidden) {settingsTab('download');$('outputSettings').focus();}
  };
  $('applyOutput').onclick=()=>save(()=>{if (model.returnTo===$('outputOptions')) side(false);});
  for (const id of ['choose','defaultFolder']) $(id).onclick=()=>run(id,{draftFolder:true,ticket:folder?.ticket||0});
  for (const [id,step] of [['less',-1],['more',1]]) $(id).onclick=()=>{
    count.value=Math.max(1,Math.min(8,Math.round(count.valueAsNumber||prefs.concurrency)+step));
    update();
  };
  count.oninput=count.onchange=update;
  return {load,refreshActions,guard,receiveFolder,finishFolder,resetEngine,receivePreview,update,
    get dirty(){return dirty;},get folder(){return folder;}};
}
