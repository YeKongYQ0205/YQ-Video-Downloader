'use strict';

// The host owns the release URL, signature checks, executable and launch path.
// This view may request an action, but never supplies a path or a command.
const updates={phase:'idle',version:'',installed:false,latest:'',notes:'',bytes:0,total:0};
let pendingUpdateNotice='';

// The host sends one reminder per version. Keep it until the current message
// and every open dialog have gone, unless the user already viewed the update.
function showPendingUpdate() {
  if (!pendingUpdateNotice) return;
  if (!prefs.autoUpdate || $('updateDialog').open || updates.latest!==pendingUpdateNotice ||
      !['available','ready'].includes(updates.phase)) {
    pendingUpdateNotice='';
    return;
  }
  if (document.hidden || !$('note').hidden || document.querySelector('dialog[open]')) return;
  pendingUpdateNotice='';
  note('发现新版本 v'+updates.latest+'，可在「设置 → 关于软件」查看。',true);
}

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
    text('aboutVersion','v'+s.version+'  ·  '+(s.installed?'安装版':'免安装版'));
    text('updateVersion','当前版本 v'+s.version+(s.installed?'  ·  已安装':'  ·  免安装版'));
    show('uninstallRow',s.installed);
    show('uninstall',s.installed);
    return;
  }
  Object.assign(updates,s);
  paintUpdates();
  if (s.remind) pendingUpdateNotice=s.latest;
  showPendingUpdate();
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
    available:['发现新版本 v'+latest,'安装包大小  '+size(total),'下载更新'],
    downloading:[percent===100?'正在校验安装包…':'正在下载 v'+latest,
      size(bytes)+' / '+size(total)+'  ·  '+percent+'%','取消下载'],
    ready:['更新已就绪','v'+latest+' 安装包已通过校验。退出后将打开安装向导。','退出并安装'],
    error:['更新未完成',message,'重新检查']
  }[phase];
  if (!state) return;
  $('updateDialog').dataset.phase=phase;
  $('aboutUpdate').classList.toggle('new',found);
  text('aboutUpdateLabel',downloading?'更新 '+percent+'%':phase==='ready'?'安装更新':found?'发现新版':'检查更新');
  text('updateTitle',state[0]);text('updateText',state[1]);text('updateAction',state[2]);
  $('updateAction').classList.toggle('primary',!waiting&&!downloading);
  show('updateProgress',downloading||waiting);
  if (waiting) $('updateProgress').removeAttribute('value');
  if (downloading) { $('updateProgress').max=total; $('updateProgress').value=bytes; }
  show('updateNotes',found&&!!notes&&!downloading);
  text('updateNotes',found?notes:'');
}

function maintenanceBlock() {
  if (localDownloads.writing) return '请等待附件保存或本地记录更新完成。';
  if (liveUI.state.running) return '请先在「下载管理 → 直播录制」停止录制，等待最后一段保存完成。';
  if (searches.busy) return '请先在「下载管理 → 检索记录」处理检索队列，等待结果保存完成。';
  if (model.pending || batches.running) return '请先暂停所有正在下载的批次，或等待当前操作完成。';
  if (['searching','resolving'].includes(model.catalog?.phase)) return '请等待当前检索或解析完成。';
  if (['checking','downloading'].includes(updates.phase)) return '正在检查或下载更新，请稍后再试。';
  return '';
}

function requestUpdateInstall() {
  const reason=maintenanceBlock();
  if (reason) return updateWarning(reason);
  const draft=$('links').value.trim() ? '\n输入框里的链接不会保留。' : '';
  const message=updates.installed?'安装向导将更新现有程序，保留视频、设置和未完成的任务。':'安装向导会新建安装版，保留当前免安装版和个人设置。';
  ask('maintenance','安装 v'+updates.latest+'？',message+draft,'退出并安装',()=>{
    const blocked=maintenanceBlock();
    if (blocked) return updateWarning(blocked);
    post('installUpdate',{confirmed:true});
  });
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
  const noticeObserver=new MutationObserver(showPendingUpdate);
  noticeObserver.observe($('note'),{attributes:true,attributeFilter:['hidden']});
  document.querySelectorAll('dialog').forEach(d=>noticeObserver.observe(d,{attributes:true,attributeFilter:['open']}));
  document.addEventListener('visibilitychange',showPendingUpdate);
  $('autoUpdate').checked=prefs.autoUpdate;
  $('viewManual').onclick=()=>post('guide');
  $('closeGuide').onclick=()=>$('guideDialog').close();
  $('sendFeedback').onclick=()=>post('feedback');
  $('aboutReleases').onclick=()=>post('releaseHistory');
  const automatic=()=>{
    if (!prefs.autoUpdate || dialog.open || $('uninstallDialog').open || !updates.version ||
        !['idle','current','error','available'].includes(updates.phase)) return;
    post('checkUpdate',{automatic:true});
  };
  setTimeout(()=>{if (updates.phase==='idle') automatic();},4500);
  setInterval(automatic,6*60*60*1000);
  $('autoUpdate').onchange=e=>saveOption('autoUpdate',e.target.checked);
  $('aboutUpdate').onclick=()=>{
    closeMenu();
    updateWarning();
    $('autoUpdate').checked=prefs.autoUpdate;
    paintUpdates();
    dialog.showModal();
    if (['idle','current','error'].includes(updates.phase)) post('checkUpdate');
  };
  $('closeUpdate').onclick=()=>dialog.close();
  dialog.onclose=()=>{if (!dialog.open) $('autoUpdate').checked=prefs.autoUpdate;};
  $('releasePage').onclick=()=>post('releasePage');
  $('updateAction').onclick=()=>{
    updateWarning();
    switch (updates.phase) {
      case 'checking': case 'downloading': post('cancelUpdate');break;
      case 'available': post('downloadUpdate');break;
      case 'ready': requestUpdateInstall();break;
      default: post('checkUpdate');
    }
  };
}
