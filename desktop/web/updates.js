'use strict';

// The host owns the release URL, signature checks, executable and launch path.
// This view may request an action, but never supplies a path or a command.
const updates={phase:'idle',version:'',installed:false,latest:'',notes:'',bytes:0,total:0};

function updateWarning(message='') {
  text('updateWarning',message);
  show('updateWarning',!!message);
}

function receiveUpdate(s) {
  if (s.phase==='warning') {updateWarning(s.message);return;}
  if (s.phase==='info') {
    updates.version=s.version;
    updates.installed=s.installed;
    text('version','v'+s.version);
    text('aboutVersion','v'+s.version+'  ·  '+(s.installed?'安装版':'免安装版')+'  ·  Windows x64');
    text('updateVersion','当前版本 v'+s.version+(s.installed?'  ·  已安装':'  ·  免安装版'));
    show('uninstall',s.installed);
    return;
  }
  Object.assign(updates,s);
  paintUpdates();
}

function paintUpdates() {
  const {phase,latest,total,notes,bytes,message}=updates;
  const downloading=phase==='downloading',waiting=phase==='checking';
  const found=['available','downloading','ready'].includes(phase);
  const percent=total?Math.min(100,Math.floor(bytes/total*100)):0;
  const state={
    idle:['检查更新','从 GitHub Releases 获取最新正式版。','检查更新'],
    checking:['正在检查更新…','正在连接 GitHub Releases。','取消检查'],
    current:['已是最新版本','当前使用的是最新正式版。','再次检查'],
    available:['发现新版本 v'+latest,'Windows 11  ·  x64  ·  '+size(total),'下载更新'],
    downloading:[percent===100?'正在校验安装包…':'正在下载 v'+latest,
      size(bytes)+' / '+size(total)+'  ·  '+percent+'%','取消下载'],
    ready:['更新已就绪','v'+latest+' 安装包已通过校验。退出后将打开安装向导。','退出并安装'],
    error:['更新未完成',message,'重新检查']
  }[phase];
  if (!state) return;
  $('updateDialog').dataset.phase=phase;
  $('checkUpdate').classList.toggle('new',found);
  text('checkLabel',downloading?'更新 '+percent+'%':phase==='ready'?'安装更新':found?'发现新版':'检查更新');
  $('aboutUpdate').querySelector('span').textContent=$('checkLabel').textContent;
  text('updateTitle',state[0]);text('updateText',state[1]);text('updateAction',state[2]);
  $('updateAction').classList.toggle('primary',!waiting&&!downloading);
  $('uninstall').disabled=waiting||downloading;
  show('updateProgress',downloading||waiting);
  if (waiting) $('updateProgress').removeAttribute('value');
  if (downloading) { $('updateProgress').max=total; $('updateProgress').value=bytes; }
  show('updateNotes',found&&!!notes&&!downloading);
  text('updateNotes',found?notes:'');
}

function requestMaintenance(remove) {
  if (settings.dirty) {
    updateWarning('设置尚未保存，请先返回设置页保存或取消更改。');return;
  }
  if (model.pending || batches.running) {
    updateWarning('请先暂停所有正在下载的批次，或等待当前操作完成。');return;
  }
  if (model.catalog) {
    updateWarning('请先返回编辑页面，保存需要的链接后再继续。');return;
  }
  const draft=$('links').value.trim() ? '\n输入框里的链接不会保留。' : '';
  const message=remove?'卸载将移除已安装的程序和快捷方式。下载的视频、个人设置和未完成任务会保留。':
    updates.installed?'安装向导将更新现有程序，保留视频、设置和未完成的任务。':'安装向导会新建安装版，保留当前免安装版和个人设置。';
  ask('maintenance',remove?'退出并打开卸载程序？':'安装 v'+updates.latest+'？',message+draft,
    remove?'打开卸载程序':'退出并安装',()=>post(remove?'uninstall':'installUpdate',{confirmed:true}));
}

// The manual is the same packaged plain-text document as the portable copy.
// Render its sections as text, including any examples and links.
function showGuide(content) {
  if (!model.side || $('aboutOptions').hidden || document.querySelector('dialog[open]')) return;
  const parts=content.trim().split(/\r?\n\s*\r?\n/);
  const title=parts.shift(), sections=new Map();
  for (const block of parts) {
    const [heading,...lines]=block.split(/\r?\n/);
    if (heading && lines.length) sections.set(heading,lines);
  }
  if (!sections.size) return note('使用说明暂不可用，请查看程序目录中的使用说明.txt。');
  const list=$('guideSection'), body=$('guideBody');
  list.replaceChildren(...[...sections.keys()].map(name=>new Option(name,name)));
  if (sections.has('新建下载')) list.value='新建下载';
  list.onchange=()=>{
    const version=document.createElement('small');
    version.textContent=title;
    body.replaceChildren(version,...sections.get(list.value).map(line=>{
      const paragraph=document.createElement('p');
      paragraph.textContent=line;
      return paragraph;
    }));
    body.scrollTop=0;
  };
  list.onchange();
  $('guideDialog').showModal();
}

function initUpdates() {
  const dialog=$('updateDialog');
  $('autoUpdate').checked=prefs.autoUpdate;
  $('viewManual').onclick=()=>post('guide');
  $('closeGuide').onclick=()=>$('guideDialog').close();
  $('sendFeedback').onclick=()=>post('feedback');
  $('aboutReleases').onclick=()=>post('releaseHistory');
  $('aboutUpdate').onclick=()=>$('checkUpdate').click();
  const automatic=()=>{
    if (!prefs.autoUpdate || dialog.open || !updates.version ||
        !['idle','current','error','available'].includes(updates.phase)) return;
    post('checkUpdate',{automatic:true});
  };
  setTimeout(()=>{if (updates.phase==='idle') automatic();},4500);
  setInterval(automatic,6*60*60*1000);
  $('autoUpdate').onchange=e=>{
    if (model.side) {
      $('aboutAutoUpdate').checked=e.target.checked;
      settings.update();
    } else if (!saveOptions({autoUpdate:e.target.checked},true)) {
      e.target.checked=prefs.autoUpdate;
      updateWarning('自动检查选项保存失败，请重试。');
    }
  };
  $('checkUpdate').onclick=()=>{
    closeMenu();
    updateWarning();
    $('autoUpdate').checked=model.side?$('aboutAutoUpdate').checked:prefs.autoUpdate;
    text('autoUpdateLabel',model.side?'自动检查更新（随设置保存）':'自动检查更新并提醒我');
    paintUpdates();
    dialog.showModal();
    if (['idle','current','error'].includes(updates.phase)) post('checkUpdate');
  };
  $('closeUpdate').onclick=()=>dialog.close();
  dialog.onclose=()=>{if (!dialog.open) $('autoUpdate').checked=prefs.autoUpdate;};
  $('releasePage').onclick=()=>post('releasePage');
  $('uninstall').onclick=()=>requestMaintenance(true);
  $('updateAction').onclick=()=>{
    updateWarning();
    switch (updates.phase) {
      case 'checking': case 'downloading': post('cancelUpdate');break;
      case 'available': post('downloadUpdate');break;
      case 'ready': requestMaintenance(false);break;
      default: post('checkUpdate');
    }
  };
}
