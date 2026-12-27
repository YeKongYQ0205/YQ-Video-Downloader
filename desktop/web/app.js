'use strict';

const $=id=>document.getElementById(id);
const show=(id,on)=>{$(id).hidden=!on;};
const text=(id,value)=>{$(id).textContent=value ?? '';};
const {Catalog,preferences,parse,droppedLinks,shortcutUrl,size,time,formatSize,describe,qualityLabel,formatMenus,canSelect}=VideoBatch;
const bridge=window.chrome.webview;
const labels={
  preparing:'正在准备',downloading:'正在下载',merging:'正在处理文件',retrying:'正在重试',reconnecting:'等待网络',
  queued:'排队中',paused:'已暂停',failed:'下载未完成',pausing:'正在暂停',cancelling:'正在取消',
  cleanup:'等待清理',done:'下载已完成'
};
const light=matchMedia('(prefers-color-scheme: light)');
const batches=new VideoBatch.Batches();
const model={
  home:{status:'connecting'},catalog:null,previews:[],biliAccess:'public',
  get state(){return batches.current?.state||this.home;},
  get submitted(){return batches.current?.previews||[];},
  get cleared(){return batches.current?.cleared||new Set();},
  get finished(){return batches.current?.finished??this.emptyFinished;},
  set finished(value){if(batches.current)batches.current.finished=value;else this.emptyFinished=value;},
  screen:'setup',view:'setup',pending:'',side:false,returnTo:null,emptyFinished:false,
  fromSpace:false,managerFromSpace:false,managerBack:'compose',draftRevision:0,
  pendingID:'',reveal:0,login:null,loggingOut:false,filter:[],menu:null,confirm:null
};
let prefs=preferences(), legacyProfiles, noteTimer, receiptKey='';
let resolutionTimer, audioReview=null;
function post(action,data={}) { bridge.postMessage({action,...data}); }
function run(action,data={}) {
  if (model.pending) return;
  model.pending=action;
  model.pendingID=data.id??model.state.id??'';
  post(action,{id:model.pendingID,...data});
  lockControls();
}
function note(message='',ok=false) {
  clearTimeout(noteTimer);
  $('note').querySelector('span').textContent=message;
  $('note').classList.toggle('ok',ok);
  show('note',message);
  if (message) noteTimer=setTimeout(()=>show('note',false),ok?3500:7000);
}
function button(el,label,icon) {
  el.querySelector('span').textContent=label;
  el.querySelector('use').setAttribute('href','#i-'+icon);
}
function syncTheme() {
  const theme=prefs.theme;
  const dark=theme==='system' ? !light.matches : theme==='dark';
  document.documentElement.dataset.theme=dark?'dark':'light';
  post('theme',{dark,choice:theme});
}
function showPreferences() {
  const rate=prefs.rateKiB?size(prefs.rateKiB*1024)+'/s':'不限速';
  text('settingsRate',prefs.rateKiB?'限速 '+rate:'下载限速');
  $('bandwidth').querySelector('span').textContent=prefs.rateKiB?'限速 '+rate:'下载限速';
  $('aboutAutoUpdate').checked=$('autoUpdate').checked=prefs.autoUpdate;
  $('biliSession').checked=prefs.biliSession;
  $('douyinAccess').checked=prefs.douyinAccess;
  text('douyinStatus',prefs.douyinAccess?'已允许读取作品':'网页读取已关闭');
  $('douyinStatus').classList.toggle('active',prefs.douyinAccess);
}
function showBiliSession(access,account) {
  const expired=access==='guest' && model.biliAccess==='login';
  const wasInSpace=space.visible;
  model.biliAccess=access;
  const labels={
    public:'当前使用游客画质',checking:'正在确认登录状态',
    login:'已登录 bilibili',guest:'未登录，使用游客画质',unknown:'登录状态未确认'
  };
  text('biliStatus',labels[access] || labels.unknown);
  $('biliStatus').classList.toggle('active',access==='login');
  const signedIn=access==='login';
  show('biliLogin',!signedIn);
  show('biliLogout',signedIn);
  $('biliLogin').disabled=access==='checking';
  show('biliHint',prefs.biliSession);
  space.showUser(signedIn?account || {}:null,access);
  if (!signedIn && (model.fromSpace || model.managerFromSpace || searches.backTarget()==='space')) {
    model.fromSpace=model.managerFromSpace=false;
    paintPage();
  }
  if (expired && model.catalog?.restored) accountChanged();
  if (expired && wasInSpace) note('bilibili 登录已过期，请重新扫码登录。');
  text('accountLabel',signedIn?'':access==='checking'?'确认登录中':'登录 bilibili');
  show('accountLabel',!signedIn);
  $('account').classList.toggle('active',signedIn);
  $('account').title=signedIn?'我的个人空间'+(account?.name?' · '+account.name:''):'扫码登录 bilibili';
  $('account').setAttribute('aria-controls',signedIn?'space':'login');
  $('account').disabled=access==='checking' || !!model.pending || model.screen==='setup';
  $('account').setAttribute('aria-label',$('account').title+'，'+$('biliStatus').textContent);
  if (model.login?.phase==='confirmed' && access!=='checking') {
    if (signedIn) { stopLogin();note('已登录 bilibili',true); }
    else showQr('unverified');
  }
  if (editing()) preview();
}
let nextLogin=0;
function showQr(phase,pixels='') {
  if (!model.login) return;
  model.login.phase=phase;
  const labels={
    loading:['扫码登录','正在获取二维码…'],
    ready:['扫码登录','请使用 bilibili 客户端\n扫描上方二维码'],
    scanned:['已扫码','请在手机上确认登录'],
    confirmed:['正在登录','正在确认登录状态…'],
    expired:['二维码已过期','请刷新后重新扫码'],
    error:['暂时无法登录','请检查网络后重试'],
    unverified:['登录未确认','请刷新后重新扫码']
  };
  const [title,prompt]=labels[phase];
  text('qrTitle',title);
  text('qrPrompt',prompt);
  show('qrLoading',phase==='loading'||phase==='confirmed');
  show('qrScanned',phase==='scanned');
  show('qrRetry',['error','expired','unverified'].includes(phase));
  const canvas=$('qrCode');
  show('qrCode',phase==='ready');
  canvas.width=canvas.height=0;
  if (phase!=='ready') return;
  const n=Math.sqrt(pixels.length);
  if (!Number.isInteger(n)||n<21||n>177||n%4!==1) { showQr('error'); return; }
  // Keep four white modules around the symbol on both application themes.
  const scale=8;
  canvas.width=canvas.height=(n+8)*scale;
  const ctx=canvas.getContext('2d');
  ctx.fillStyle='#fff';
  ctx.fillRect(0,0,canvas.width,canvas.height);
  ctx.fillStyle='#000';
  for (let y=0;y<n;y++) for (let x=0;x<n;x++)
    if (pixels[y*n+x]==='1') ctx.fillRect((x+4)*scale,(y+4)*scale,scale,scale);
}
function startLogin(anchor) {
  closeMenu();
  note();
  if (model.login) post('biliCancel');
  model.login={request:++nextLogin,anchor};
  paintPage();
  showQr('loading');
  $('pageTitle').focus();
  post('biliLogin',{request:model.login.request});
}
function stopLogin(returnToPage=true) {
  if (!model.login) return;
  const {anchor}=model.login;
  model.login=null;
  post('biliCancel');
  $('qrCode').width=$('qrCode').height=0;
  if (!returnToPage) return;
  paintPage();
  const target=anchor.hidden?$('biliLogout'):anchor;
  target.focus({preventScroll:true});
}
function qrEvent(s) {
  if (!model.login || s.request!==model.login.request) return;
  if (!['ready','scanned','expired','error','confirmed'].includes(s.phase)) return;
  showQr(s.phase,s.pixels);
  if (s.phase==='confirmed') {
    saveOption('biliSession',true);
    accountChanged();
    syncBiliSession();
  }
}
function syncBiliSession() {
  showBiliSession(prefs.biliSession?'checking':'public');
  post('biliSession',{enabled:prefs.biliSession});
}
function accountChanged() {
  if (!model.catalog) return;
  model.catalog.accountChanged();
  if (model.catalog.restored) refreshResults();
  else updateSelection();
}
function saveOption(key,value) {
  return saveOptions({[key]:value});
}
const optOutKeys=['biliSession','douyinAccess','autoUpdate'];
const pendingOff=new Set(),offKey='disabledPreferences';
let settingsPending=false;
function showStorageWarning() {
  const problems=[];
  if (settingsPending) problems.push('设置未完全保存，重启后可能恢复旧值。');
  if (space.visitsPending) problems.push('未能清除本机的 bilibili 最近访问记录。');
  text('storageMessage',problems.join(''));
  show('storageWarning',!!problems.length);
  show('retryUpdateSettings',settingsPending);
}
function retrySettings() {
  if (settingsPending) settingsPending=!persistOptions(prefs);
  showStorageWarning();
}
$('retryUpdateSettings').onclick=retrySettings;
$('storageRetry').onclick=()=>{
  if (space.visitsPending) space.clearVisits();
  retrySettings();
  if (!space.visitsPending && !settingsPending) note('本机记录已更新。',true);
};
function persistOptions(value) {
  // 旧版的个人预设仅原样保留在本机，升级不删除它们，也不参与当前选择。
  const stored=legacyProfiles?{...value,profiles:legacyProfiles}:value;
  try {
    localStorage.setItem('preferences',JSON.stringify(stored));
    if (pendingOff.size) localStorage.removeItem(offKey);
    pendingOff.clear();
    return true;
  } catch {
    // A small opt-out can still fit when the full settings record cannot.
    // Never use this fallback to grant access or replace other preferences.
    for (const key of optOutKeys) if (prefs[key] && !value[key]) pendingOff.add(key);
    if (pendingOff.size) {
      try {localStorage.setItem(offKey,[...pendingOff].join(','));} catch {}
    }
    return false;
  }
}
function commitOptions(value) {
  const previous=prefs;
  prefs=value;
  const outputChanged=JSON.stringify(VideoBatch.outputFields(prefs))!==JSON.stringify(VideoBatch.outputFields(previous));
  if (model.catalog?.replay && outputChanged) {
    if (prefs.mode!==previous.mode) model.catalog.replay.mode=prefs.mode;
    model.catalog.replay.extras=null;
  }
  showPreferences();
  if (prefs.theme!==previous.theme) syncTheme();
  if (prefs.closeAction!==previous.closeAction) post('closeAction',{value:prefs.closeAction});
  if (prefs.concurrency!==previous.concurrency || prefs.rateKiB!==previous.rateKiB || prefs.performanceMode!==previous.performanceMode)
    post('limit',{concurrency:prefs.concurrency,rateKiB:prefs.rateKiB||0,performanceMode:prefs.performanceMode});
  if (model.catalog && (prefs.autoResolve!==previous.autoResolve || prefs.resolveScope!==previous.resolveScope))
    model.catalog.resetAutomatic();
  if (model.catalog && (outputChanged || prefs.quality!==previous.quality || prefs.codec!==previous.codec ||
      prefs.audioQuality!==previous.audioQuality)) refreshResults();
}
function saveOptions(changes) {
  const value=preferences({...prefs,...changes});
  const saved=persistOptions(value);
  settingsPending=!saved;
  commitOptions(value);
  showStorageWarning();
  return saved;
}
// Engine status and the visible page can differ while the user prepares the next batch.
function updateManagerBack() {
  const backTo=model.managerFromSpace?'返回个人空间':model.managerBack==='search'?'返回检索进度':model.managerBack==='results'?'返回检索结果':'返回首页';
  $('backHome').title=backTo+' (Esc)';
  $('backHome').setAttribute('aria-label',backTo);
}
function paintPage() {
  const page=model.login?'login':model.side?'settings':model.view;
  const home=page==='compose', results=page==='results', manager=page==='transfers', searching=page==='search';
  document.body.dataset.page=space.visible?'space':page;
  show('space',space.visible);
  show('workspace',!space.visible);
  show('toolbar',!space.visible);
  $('toolbar').classList.toggle('homeBar',home || page==='setup');
  show('edit',results||searching);
  const target=searches.backTarget();
  const editTo=target==='records'?'返回检索记录':target==='space'?
    '返回作品列表':searching?'返回首页，继续检索':'返回修改链接';
  $('edit').title=editTo+' (Esc)';
  $('edit').setAttribute('aria-label',editTo);
  text('revise',editTo);
  show('backHome',manager);
  updateManagerBack();
  show('resultsManager',searching || results && (batches.size>0 || liveUI.state.jobs.size>0 || searches.available || model.catalog?.items.some(i=>i.liveID)));
  $('resultsManager').title=searching?'查看检索记录，继续后台检索':'查看下载管理，保留本次检索';
  $('resultsManager').setAttribute('aria-label',searching?'查看检索记录':'查看下载管理');
  const createLabel=model.catalog?'返回检索':'新建下载';
  for (const id of ['again','newBatch']) {
    $(id).title=createLabel;
    $(id).querySelector('span').textContent=createLabel;
  }
  show('backLogin',model.login);
  show('closeSide',page==='settings');
  show('pageTitle',!home && page!=='setup');
  text('pageTitle',model.login?'登录 bilibili':model.side?'设置':searching?'检索进度':results?(model.fromSpace?'下载作品':'检索结果'):'下载管理');
  show('resultCount',results);
  show('filterBox',results && model.catalog?.phase!=='searching' && model.catalog?.items.length);
  show('account',home||results||searching);
  show('toolbarSettings',results||searching);
  show('bandwidth',manager);
  show('main',!model.side&&!model.login);
  show('side',page==='settings');
  show('login',model.login);
  show('statusBar',!model.login && !space.visible);
  show('resultsFolder',results);
  show('verifyFiles',results && model.catalog?.items.some(item=>!item.liveID && !item.readOnly) && model.catalog.phase!=='searching');
  for (const id of ['setup','compose','search','results','transfers']) show(id,model.view===id);
  searches.paint();
  if (home) preview();
  if (results) revealEpisode();
  else audioReview=null;
  scheduleAutomatic();
  schedulePlan();
}
const settingsTabs=['general','download','media','account','douyin','diagnostic','about'];
function settingsTab(tab) {
  for (const id of settingsTabs) {
    $(id+'Tab').setAttribute('aria-pressed',String(id===tab));
    show(id+'Options',id===tab);
  }
  $(tab+'Options').scrollTop=0;
  if (tab==='general') post('playerInfo');
  if (tab==='media') document.querySelector('.mediaScroll').scrollTop=0;
}
function side(open,anchor) {
  if (space.visible || model.login || open && model.screen==='setup' && anchor!==$('offlineAbout') && anchor!==$('offlineDiagnostic') || $('side').inert) return;
  closeMenu();
  model.side=open;
  displayFolder();
  if (open) {
    note();
    model.returnTo=document.activeElement?.matches('input,textarea,select') ? document.activeElement : anchor;
    settings.load();
  }
  paintPage();
  if (open) {
    settingsTab(anchor===$('offlineAbout')?'about':anchor===$('offlineDiagnostic')?'diagnostic':'general');
    $('pageTitle').focus();
  } else {
    model.returnTo?.focus({preventScroll:true});
    model.returnTo=null;
    diagnostics.restore();
  }
}
function navigate(view) {
  if (view!=='transfers') {liveUI.leave();localDownloads.leave();searches.leave();}
  else if (model.view!=='transfers') model.managerBack=searches.managerTarget();
  stopLogin(false);
  closeMenu();
  note();
  model.returnTo=null;
  model.screen=model.view=view;
  // 引擎重连时刷新底层页面，保持用户当前的设置分类和输入位置。
  if (model.side) {
    paintPage();
    displayFolder();
    settings.update();
    return;
  }
  model.side=false;
  paintPage();
  displayFolder();
  if (view==='compose') $('links').focus({preventScroll:true});
  if (view==='results'||view==='transfers'||view==='search') $('pageTitle').focus();
}
function lockControls(refreshPlan=true) {
  const s=model.state;
  const locked=!!model.pending;
  const choosing=['choose','chooseBatch','defaultFolder','liveChoose'].includes(model.pending);
  for (const id of ['paste','links','clear','edit','revise','leaveSearch','again','manager','backHome','clearDone','batchNotice',
    'homeDouyin','newBatch','resultsManager','historyTab','liveTab','searchTab','searchResume','searchLatest','searchRecords','searchCurrent',
    'returnResults','currentRecords']) $(id).disabled=locked;
  $('start').disabled=locked;
  $('dyResume').disabled=$('homeBasket').disabled=locked;
  $('dyPageTab').disabled=locked&&!dyTabs.active;
  $('start').title='开始检索 (Ctrl+Enter)';
  $('choose').disabled=$('defaultFolder').disabled=locked;
  $('resultsFolder').disabled=!model.home.folder || choosing;
  $('directory').disabled=!model.home.folder || choosing;
  $('openBatch').disabled=!s.folder || choosing;
  $('batchSelect').disabled=locked;
  $('queuePages').inert=locked;
  $('retryFailed').disabled=locked;
  $('videos').inert=['startSelected','liveChoose','liveStart'].includes(model.pending);
  $('filter').disabled=model.pending==='startSelected';
  for (const job of batches.jobs.values()) if (job.tile) job.tile.disabled=locked;
  $('toggle').disabled=$('cancel').disabled=locked||['pausing','cancelling'].includes(s.status);
  $('settings').disabled=$('toolbarSettings').disabled=model.screen==='setup'||locked;
  $('account').disabled=$('settings').disabled || model.biliAccess==='checking';
  $('closeSide').disabled=choosing;
  $('side').inert=choosing;
  if (model.catalog) updateSelection(refreshPlan);
  searches.paint();
  if (destination) paintDestination();
}
function visibleFolder() {
  return model.view==='transfers' && !model.side && !model.login && batches.current ? model.state.folder : model.home.folder;
}
function shortPath(path) {
  const short=path.length>52 ? path.slice(0,3)+'…\\'+path.split('\\').slice(-2).join('\\') : path;
  return short.length>62?short.slice(0,3)+'…\\'+short.slice(-43):short;
}
function displayFolder() {
  const s=model.home, path=s.folder||'', visible=visibleFolder()||'';
  text('path',shortPath(path));
  text('footText',shortPath(visible));
  $('footText').title=visible;
  $('directory').title=path||'打开保存位置';
  $('directory').setAttribute('aria-label','打开保存位置 '+path);
  $('resultsFolder').title=s.folder?'打开文件夹\n'+s.folder:'打开保存位置';
  $('openBatch').title=model.state.folder||'打开本批文件夹';
  show('locked',batches.size>0);
  show('choose',s.canChoose);
  show('defaultFolder',s.canChoose && s.custom);
  $('directory').disabled=!s.folder || $('side').inert;
}
let startupPending=true;
function screen(name) {
  const online=name!=='setup';
  $('connection').className=online?'ok':'off';
  text('connection',online?'下载引擎已就绪':'未连接');
  if (model.view!==name) navigate(name);
  else displayFolder();
  lockControls();
  if (startupPending) {
    startupPending=false;
    requestAnimationFrame(()=>requestAnimationFrame(()=>post('startupReady')));
  }
}
function editing() {
  return model.view==='compose' && !model.side && !model.login && !space.visible;
}
function fitLinks() {
  const el=$('links');
  if (!editing()) return;
  const offset=el.scrollTop;
  el.style.height='auto';
  el.style.height=el.scrollHeight+'px';
  el.scrollTop=offset;
}
function preview(submitting=false) {
  const value=$('links').value.trim(), parsed=parse($('links').value);
  button($('start'),'开始检索','search');
  $('start').title='开始检索 (Ctrl+Enter)';
  text('searchKey','Ctrl + Enter 检索');
  const invalid=!!parsed.error && (!!value || submitting);
  const guest=parsed.hasBili && ['public','guest'].includes(model.biliAccess);
  const extra=parsed.hasLive?'含直播间，可在检索结果中设置录制':parsed.hasDouyin ? prefs.douyinAccess?'含抖音作品':'抖音普通作品需允许读取网页' :
    guest?'bilibili 游客画质，可在右上角登录':'';
  const hint=[parsed.hint || '每次最多 50 个链接，自动去重',extra].filter(Boolean).join(' · ');
  const message=invalid?parsed.error:parsed.warning?parsed.warning+'可继续检索其余 '+parsed.urls.length+' 项。':
    searches.duplicate($('links').value)?'这组链接已在检索队列中，再次提交将新建一批。':hint;
  text('hint',message);
  $('hint').title=message;
  $('hint').classList.toggle('invalid',!!(invalid || parsed.warning));
  $('links').setAttribute('aria-invalid',String(invalid));
  show('clear',$('links').value.length>0);
  fitLinks();
  return parsed;
}
function addText(input) {
  if (!editing() || model.pending) return;
  const incoming=parse(input);
  if (incoming.error) { note(incoming.error); return; }
  const old=$('links').value;
  const next=[old,input].filter(Boolean).join('\n');
  const result=parse(next);
  if (result.error) {note(result.error);return;}
  note();
  $('links').value=result.warning?next:result.urls.join('\n');
  model.draftRevision++;
  $('links').focus();
  preview();
  $('links').scrollTop=$('links').scrollHeight;
  const duplicates=result.duplicates;
  if (duplicates) note(`已合并 ${duplicates} 个重复链接。`,true);
}
async function readFile(file) {
  if (!file || !editing()) return;
  const shortcut=/\.url$/i.test(file.name);
  if (!shortcut && !/\.txt$/i.test(file.name)) {note('请拖入网页链接或 TXT 文本文件。');return;}
  if (file.size>400000) {note('文件过大，请选择不超过 400 KB 的文件。');return;}
  try {
    const bytes=await file.arrayBuffer();
    const bom=new Uint8Array(bytes,0,Math.min(2,bytes.byteLength));
    const encoding=bom[0]===255 && bom[1]===254 ? 'utf-16le' : bom[0]===254 && bom[1]===255 ? 'utf-16be' : 'utf-8';
    let input;
    try { input=new TextDecoder(encoding,{fatal:true}).decode(bytes); }
    catch { input=new TextDecoder('gb18030').decode(bytes); }
    if (shortcut) {
      input=shortcutUrl(input);
      if (!input) {note('此快捷方式没有可用的网页链接。');return;}
    }
    addText(input);
  } catch { note('无法读取文件，请直接粘贴链接。'); }
}

function video(template,link) {
  const row=$(template).content.firstElementChild.cloneNode(true);
  row.dataset.link=link;
  return row;
}
function fillImage(image,thumbnail) {
  const url=thumbnail?.startsWith('https://')?thumbnail:'';
  if ((image.getAttribute('src')||'')===url) return;
  image.hidden=!url;
  image.classList.remove('loaded');
  image.onload=()=>image.classList.add('loaded');
  image.onerror=()=>{image.hidden=true;};
  if (url) image.src=url; else image.removeAttribute('src');
}
function fillVideo(row,item,withImage=true) {
  fillImage(row.querySelector('img'),withImage?item.thumbnail:'');
  const title=row.querySelector('.title');
  title.title=title.textContent=item.title || `项目 ${item.link}`;
  const dur=item.imageCount?item.imageCount+' 张':item.duration||'';
  row.querySelector('.duration').textContent=/^\d{1,7}$/.test(dur)?time(Number(dur)):dur.replace(/^(\d):(?=\d\d$)/,'0$1:');
  return title.textContent;
}
function setCollectionOpen(open) {
  const info=model.catalog?.collection;
  $('overview').scrollTop=0;
  show('collectionIntro',open && info?.intro);
  show('collectionCover',open && info);
  $('collectionToggle').setAttribute('aria-expanded',String(open));
  $('collectionToggle').querySelector('span').textContent=open?'收起':'展开';
}
$('collectionToggle').onclick=()=>setCollectionOpen($('collectionToggle').getAttribute('aria-expanded')!=='true');
function showCollection(c) {
  const info=c?.collection, parts=info?.kind==='parts', season=info?.kind==='season';
  const cover=c?.restored?'':info?.thumbnail || (info && c.items.find(item=>item.thumbnail)?.thumbnail);
  const source=c?.commonSource;
  const site=/^(?:(?:www|m)\.)?bilibili\.com$/.test(source)?'bilibili':source;
  text('indexHeading',parts?'分 P':season?'集数':'序号');
  const works=c?.items.some(i=>i.imageCount || i.liveID);
  text('titleHeading',parts?'分段标题':season?'分集标题':works?'作品标题':'视频标题');
  text('durationHeading',works?'时长/张数':'时长');
  show('collectionHeading',info);
  show('collectionSource',info||source);
  text('collectionTitle',info?.title);
  $('collectionTitle').title=info?.title||'';
  text('collectionSource',[site,parts?'分 P 视频':season?'番剧':info?'播放列表':''].filter(Boolean).join(' · '));
  text('collectionIntro',info?.intro);
  $('collectionIntro').title=info?.intro||'';
  $('collectionCover').classList.toggle('poster',!!info?.thumbnail && season);
  fillImage($('collectionCover').querySelector('img'),cover);
  show('collectionToggle',info && (info.intro || cover));
  setCollectionOpen(true);
  $('biliSummary').open=false;
}
function fillPicker(cell,label,value,entries,picked,tip,showFrame) {
  const select=cell.querySelector('select'), picker=select.parentElement, kind=cell.querySelector('.kind');
  const active=entries.length>1 || entries.length===1 && !picked;
  picker.hidden=select.disabled=!active;
  kind.hidden=active;
  kind.classList.toggle('fixedFormat',showFrame && !active && !!value);
  kind.title=select.title=tip;
  kind.textContent=picker.querySelector('.selectedFormat').textContent=value;
  select.replaceChildren();
  if (!active) return;
  select.setAttribute('aria-label',label);
  if (!picked) {
    const missing=new Option(value,'0',true,true);
    missing.disabled=true;
    select.add(missing);
  }
  for (const option of entries) select.add(new Option(option.label,option.number,false,option.number===picked));
}
function selectionOptions() {
  if (destination) return destination.media;
  const replay=model.catalog?.replay;
  if (!replay) return prefs;
  return {...prefs,mode:replay.mode,extraAudio:false,saveImages:null,...replay.extras,repeatPolicy:'copy'};
}
function resultDetails(row,item,option,audio,reason) {
  const prefs=selectionOptions();
  const panel=row.querySelector('.rowDetails');
  if (panel.hidden) return;
  const fields=[['标题',item.title],['作者',item.author],['来源',item.source]];
  if (item.attempt>1) fields.push(['自动重试',(item.attempt-1)+' 次']);
  if (item.source==='抖音' && !item.liveID) fields.push(['文案',item.hasCaption?'可保存为 UTF-8 文本':'未提供文案']);
  if (reason) fields.push(['说明',reason]);
  else if (item.status==='pending') fields.push(['状态',row.dataset.state==='resolving'?'解析中':'待解析']);
  if (item.imageCount) fields.push(['图文',item.imageCount+' 张 · 按原序编号，每部作品单独保存']);
  else if (item.status==='resolved' && !reason) {
    if (!prefs.mode) {
      fields.push(['格式',VideoBatch.videoContainer(prefs,item)||option.ext||item.format],['分辨率',option.width && option.height?
        option.width+' × '+option.height:qualityLabel(option)],['视频编码',VideoBatch.codecLabel(option)],
        ['帧率',option.fps && option.fps+' fps'],['码率',option.bitrate && option.bitrate+' kbps']);
    } else fields.push(['下载内容',VideoBatch.outputLabel(prefs)]);
    if (prefs.mode!=='extras') fields.push(['音轨',audio],['大小',row.querySelector('.fileSize').textContent]);
  }
  panel.replaceChildren();
  for (const [name,value] of fields) {
    if (!value) continue;
    const field=document.createElement('div'), label=document.createElement('span');
    label.textContent=name;
    field.append(label,String(value));
    panel.append(field);
  }
}
const fileLabels={saved:'已下载',queued:'排队中',downloading:'下载中',reconnecting:'等待网络',new:'未下载',missing:'文件缺失',different:'规格不同',unverified:'待核实',paused:'已暂停'};
let fileRequest=0,fileTimer,queueTimer;
function showFileState(row,entry) {
  if (!row || row.classList.contains('liveResult')) return;
  const prefs=selectionOptions();
  const label=row.querySelector('.localState');
  if (!label) return;
  const item=model.catalog?.items[Number(row.dataset.link)-1];
  label.hidden=!item || item.readOnly || !VideoBatch.applicable(item,prefs);
  if (label.hidden) return;
  const state=entry?.state;
  label.dataset.state=state||'';
  label.textContent=state?fileLabels[state]||'待核实':'核对中';
  const type=item.imageCount?(VideoBatch.contentChoices(prefs).images?'图文':'附件'):
    prefs.mode==='extras'?'附件':prefs.mode==='audio'?'音频':prefs.extraAudio?'视频和独立音频':'视频';
  label.title=type+' · '+label.textContent+(entry?.reason?'。'+entry.reason:'');
  label.setAttribute('aria-label',label.title);
}
function verifyEpisodes(now=false) {
  const prefs=selectionOptions();
  const c=model.catalog;
  clearTimeout(fileTimer);
  const ticket=++fileRequest;
  if (!c?.items.some(item=>!item.liveID && !item.readOnly) || c.phase==='searching') return;
  fileTimer=setTimeout(()=>{
    if (model.catalog!==c) return;
    post('episodeStatus',c.statusRequest(prefs,ticket));
  },now?0:100);
}
$('verifyFiles').onclick=()=>{
  button($('verifyFiles'),'正在核对','scan');
  verifyEpisodes(true);
  schedulePlan(true);
};
function refreshLocalStatus() {
  if (queueTimer) return;
  queueTimer=setTimeout(()=>{
    queueTimer=0;
    if (model.catalog) verifyEpisodes();
    if (space.visible) space.checkSaved();
  },280);
}
function fillResult(row,item) {
  if (item.liveID) {liveUI.fill(row,item);return;}
  const prefs=selectionOptions();
  const c=model.catalog, link=item.link;
  const title=fillVideo(row,item,!c.collection && (!c.restored || item.status==='resolved')), caption=c.rowLabel(item);
  row.querySelector('.title').textContent=caption.title;
  row.querySelector('.index').textContent=caption.index;
  const status=item.status==='pending' && c.phase==='resolving' && c.resolving.has(link)?'resolving':
    item.status==='resolved' && c.stale.has(link)?'stale':item.status;
  const label=({pending:'待解析',stale:'待核验',error:'解析失败',resolving:c.retryRound?'重试中':'解析中',preview:'仅可试看',protected:item.readOnly?'仅供查看':'受保护',live:'直播'})[status] || '';
  row.dataset.state=status;
  showFileState(row,c.local?.[link-1]);
  const checkbox=row.querySelector('.pick');
  checkbox.disabled=!canSelect(item);
  checkbox.title=checkbox.disabled?label:'按住 Shift 点击另一行可连续选择可见的分集';
  checkbox.setAttribute('aria-label',`选择作品 ${link}，${title}`+(checkbox.disabled?'，'+label:''));
  checkbox.checked=!checkbox.disabled && c.selected.has(link);
  const toggle=row.querySelector('.rowToggle');
  row.querySelector('.rowDetails').id='resultDetails'+link;
  toggle.setAttribute('aria-controls','resultDetails'+link);
  toggle.setAttribute('aria-label','作品 '+link+' 的详情，'+title);
  const fileSize=row.querySelector('.fileSize');
  const video=!item.imageCount && !prefs.mode && status==='resolved';
  const picked=video?c.choice(item,prefs.quality,prefs.codec):0;
  const {qualities,variants}=video?formatMenus(item.options,picked,prefs.codec):{qualities:[],variants:[]};
  const option=c.picked(item,prefs.quality,prefs.codec,prefs.mode,picked,prefs.audioQuality);
  const track=status==='resolved'?c.audioChoice(item,picked,prefs.mode,prefs.audioQuality):0;
  const tracks=track?VideoBatch.audioMenu(item.audioTracks):[];
  const mismatch=video && prefs.codec && !picked && (item.options?.length || item.codec!==prefs.codec);
  const known=mismatch && (item.options?.length?item.options.every(opt=>opt.codec):item.codec);
  row.toggleAttribute('data-no-codec',!!known);
  let quality=label, codec='', audio='', tip=item.message||'', reason=tip;
  let bytes=item.size?formatSize(item):'';
  if (item.imageCount && VideoBatch.contentChoices(prefs).images && canSelect(item)) {
    quality='图文';
    tip='按原顺序编号，独立目录保存';
  } else if ((prefs.mode || item.imageCount) && (status==='resolved'||status==='pending')) {
    const sound=prefs.mode==='audio' && !item.imageCount;
    quality=sound?VideoBatch.audioFormatLabel(prefs.audioFormat):VideoBatch.attachmentLabels(item,prefs).join('、')||'不适用';
    tip=quality==='不适用'?'未勾选适用的内容，可在下载前调整。':VideoBatch.outputLabel(prefs);
    audio=sound?VideoBatch.audioLabel(option):'';
    bytes=sound && option.audioSize?formatSize({size:option.audioSize,estimated:true}):'';
  } else if (mismatch) {
    quality=qualities.length?'选择画质':'—';
    codec=known?'无 '+prefs.codec:variants.length?'选择编码':'编码未知';
    tip=reason=known?'未提供 '+prefs.codec+'，请改选规格或切换为自动编码。':'来源未标明所选编码，下载时将核验。';
    bytes='';
  } else if (video) {
    quality=qualityLabel(option)||'原画';
    codec=VideoBatch.codecLabel(option);
    audio=VideoBatch.audioLabel(option);
    tip=describe(option);
    bytes=option.size?formatSize(option):'';
  }
  if (track) audio=tracks[track-1].label;
  const showFrame=!item.imageCount && status==='resolved' && !mismatch && prefs.mode!=='extras';
  fillPicker(row.querySelector('.audioTrack'),'视频 '+link+' 的音轨',audio,tracks,track,audio,showFrame);
  fileSize.textContent=bytes;
  fileSize.title=tip;
  const meta=row.querySelector('.meta');
  const series=!c.collection && item.series && !title.includes(item.series)?item.series:'';
  const douyinWork=item.source==='抖音' && !item.liveID;
  meta.title=meta.textContent=[series,c.commonSource===item.source?'':item.source,
    douyinWork?item.author:'',item.readOnly?item.message:douyinWork && !item.hasCaption?'未提供文案':''].filter(Boolean).join(' · ');
  fillPicker(row.querySelector('.quality'),'视频 '+link+' 的画质',quality,qualities,picked,tip,showFrame);
  fillPicker(row.querySelector('.encoding'),'视频 '+link+' 的编码',codec,variants,picked,tip,showFrame || mismatch && !known);
  toggle.title=reason||'查看详情';
  resultDetails(row,item,option,audio,reason);
}
function updateSelection(refreshPlan=true) {
  const prefs=selectionOptions();
  const c=model.catalog;
  if (!c) return;
  const busy=c.phase==='resolving', locked=!!model.pending;
  const n=c.selected.size, total=c.items.length, shown=model.filter.length;
  const summary=c.biliSummary();
  const available=c.items.filter(canSelect).length;
  const explain=c.phase!=='searching' && summary.limited;
  show('overview',c.phase!=='searching' && (c.collection || c.commonSource || explain));
  show('biliSummary',explain);
  $('biliBrief').querySelector('span').textContent=summary.brief;
  text('biliHelp',summary.advice);
  let checked=0, selectable=0;
  for (const row of model.filter) {
    if (!canSelect(row)) continue;
    selectable++;
    if (c.selected.has(row.link)) checked++;
  }
  $('all').disabled=!selectable || locked;
  $('all').checked=selectable>0 && selectable===checked;
  $('all').indeterminate=checked>0 && checked<selectable;
  text('allLabel',$('filter').value.trim()?'全选筛选项':'全选');
  const hidden=n-checked;
  text('selectedCount',hidden>0?`已选 ${n} · 隐藏 ${hidden}`:`已选 ${n} / ${available}`);
  $('selectedCount').classList.toggle('filtered',hidden>0);
  const hiddenHint=hidden>0?'，其中 '+hidden+' 项被筛选隐藏':'';
  $('selectedCount').title=`已选 ${n} 个作品，可选 ${available} 个`+hiddenHint;
  $('download').disabled=!n || busy || locked;
  $('download').title=n?(c.restored?'核验并下载选中的 ':'下载选中的 ')+n+' 项'+hiddenHint+' · '+VideoBatch.outputLabel(prefs):'请先勾选作品';
  $('resolve').disabled=locked || (!busy && !n);
  const repeat=c.phase==='resolved' && c.items.some(item=>c.selected.has(item.link) && item.status!=='pending');
  const retry=busy?null:c.retryTargets();
  const action=retry?(retry.every(i=>i.status==='error')?'重试失败':'解析剩余'):repeat?'重新解析':'解析已选';
  button($('resolve'),busy?'停止解析':n?action+' '+(retry?.length||n)+' 项':'解析已选',busy?'close':'scan');
  $('resolve').title=busy?'停止并保留已解析的信息':retry?'仅解析勾选的未完成项，保留成功项的画质和音轨'+hiddenHint:
    n?`仅解析选中的 ${n} 个作品`+hiddenHint:'请先勾选作品';
  const failed=c.phase==='resolved'?c.items.filter(item=>item.status==='error').length:0;
  if (refreshPlan) schedulePlan();
  const unit=c.collection?.kind==='season'?'集':c.collection?.kind==='parts'?'个分 P':c.items.some(i=>i.imageCount || i.liveID)?'个作品':'个视频';
  const activity=c.retryRound?`自动重试 ${c.retryRound}/3 · 已处理`:
    audioReview===c?(c.restored?'核验所选':'确认音轨'):c.autoRunning?'自动解析':'解析中';
  text('resultCount',c.phase==='searching'?'':busy?`${activity} ${c.completed} / ${c.total}`:
    failed?`共 ${total} 个，${failed} 个解析失败`:shown!==total?`显示 ${shown} / ${total}`:`共 ${total} ${unit}`);
  liveUI.updateSelectionBar(c,{total:selectable,checked,hidden});
}
function filterResults(refreshPlan=true) {
  const c=model.catalog;
  if (!c || c.phase==='searching') return;
  const list=$('videos');
  model.filter=c.filter($('filter').value);
  const visible=new Set(model.filter.map(row=>row.link));
  for (const row of list.children) row.hidden=!visible.has(Number(row.dataset.link));
  show('noMatches',c.items.length && !model.filter.length);
  show('videos',model.filter.length);
  updateSelection(refreshPlan);
}
function refreshResults(changed=null) {
  const prefs=selectionOptions();
  const c=model.catalog;
  if (!c) return;
  const searching=c.phase==='searching', ready=!searching&&c.items.length>0;
  show('loadingResults',searching);
  show('restoredHint',ready && c.restored);
  if (ready && c.restored) {
    const readOnly=c.items.filter(i=>i.readOnly).length;
    text('restoredHint',readOnly===c.items.length?'这批仅保留摘要。请用有效链接重新检索后下载或录制。':
      (c.selectionSaved?'已恢复上次选片，解析或下载时核对画质和音轨。':'已保存的结果 · 仅在解析或下载时联网核验所选作品。')+(readOnly?'其中 '+readOnly+' 项仅供查看。':''));
  }
  show('empty',!searching&&!ready);
  show('filterBox',ready&&model.view==='results'&&!model.side&&!model.login);
  show('verifyFiles',ready&&model.view==='results'&&!model.side&&!model.login&&c.items.some(item=>!item.liveID && !item.readOnly));
  show('columns',ready);
  show('selection',ready && c.items.some(item=>!item.readOnly));
  show('searchWarning',ready&&c.warning);
  const retryDouyin=!!c.retryDouyin && /抖音网页/.test(c.warning||'');
  show('openDouyinWarning',ready && retryDouyin);
  show('openDouyinError',!searching && !ready && retryDouyin);
  if (!ready) {
    show('videos',false);
    show('noMatches',false);
    if (!searching) text('emptyText',c.warning || '请检查链接后重试。');
    updateSelection();
    return;
  }
  text('searchWarningText',c.warning);
  const list=$('videos');
  const firstRender=list.dataset.id!==c.id;
  // Keep the columns steady during re-analysis. On the first search there
  // are no tracks to compare until the source supplies a resolved item.
  const pending=!prefs.mode && !c.items.some(item=>item.status==='resolved' || item.size) &&
    (firstRender || c.phase!=='resolving' || $('results').dataset.mode==='pending');
  $('results').dataset.mode=pending?'pending':prefs.mode;
  text('formatHeading',pending?'状态':prefs.mode==='audio'?'音频':prefs.mode==='extras'?'附件':c.items.some(i=>i.imageCount || i.liveID)?'画质/类型':'画质');
  if (firstRender) {
    showCollection(c);
    button($('verifyFiles'),'刷新文件状态','scan');
    list.dataset.id=c.id;
    list.replaceChildren(...c.items.map(item=>video(item.liveID?'liveRow':'resultRow',item.link)));
    changed=null;
  }
  for (const item of changed||c.items) fillResult(list.children[item.link-1],item);
  if (c.phase!=='resolving' || firstRender) verifyEpisodes();
  if (changed && !$('filter').value) {
    model.filter=c.items;
    updateSelection();
  } else filterResults();
  if (firstRender) {
    model.reveal=c.items.findIndex(item=>item.preselected && c.selected.has(item.link))+1;
    revealEpisode();
  }
}
function revealEpisode() {
  if (!model.reveal || model.side || model.login || space.visible || model.view!=='results') return;
  $('videos').children[model.reveal-1]?.scrollIntoView({block:'center'});
  model.reveal=0;
}
function catalogEvent(s) {
  if (destination && (s.id!==destination.catalog.id || s.phase==='closed')) closeDestination();
  if (s.phase==='closed') {
    searches.closed(model.catalog);
    audioReview=null;
    if (model.managerBack==='results') model.managerBack='compose';
    model.fromSpace=false;
    model.catalog=null;model.filter=[];model.reveal=0;
    $('filter').value='';
    $('all').checked=$('all').indeterminate=false;
    text('selectedCount','');
    clearPlan();
    verifyEpisodes();
    showCollection(null);
    delete $('videos').dataset.id;
    $('videos').replaceChildren();
    liveUI.state.resetCatalog();
    if (model.view==='results') navigate('compose');
    else paintPage();
    lockControls();
    return;
  }
  const first=model.catalog?.id!==s.id;
  if (first) {
    $('filter').value='';
    $('videos').scrollTop=0;
    liveUI.state.resetCatalog();
    model.catalog=new Catalog(s.id);
    searches.attach(model.catalog,s);
    model.reveal=0;
    model.filter=[];
  }
  const resolving=model.catalog.phase==='resolving';
  model.catalog.update(s);
  if (first || model.view==='results') screen('results');
  else lockControls();
  refreshResults(resolving && s.items ? s.items : null);
  if (model.side) settings.update();
  const c=model.catalog;
  if (s.phase==='resolved' && destination?.confirmingAudio && destination.catalog===c) {
    destination.confirmingAudio=false;
    schedulePlan(true);
    paintDestination();
  }
  if (s.phase==='results' && s.needDouyin && !c.restored && !prefs.douyinAccess &&
      c.urls?.some(url=>url.startsWith('https://v.douyin.com/')) && canInspect(c)) {
    withDouyinAccess(()=>{
      if (model.pending || model.catalog!==c) return;
      searches.add({urls:c.urls},{initialText:c.initialText,draftRevision:c.draftRevision});
    });
  }
  if (s.phase==='resolved' && audioReview===c) {
    audioReview=null;
    if (canInspect(c)) {
      if (c.restored && (c.needsVerification() || c.selected.size!==c.reviewLinks.length ||
          c.reviewLinks.some(link=>!c.selected.has(link)))) {
        note('部分已选作品未通过核验。请查看失败原因，重新解析或取消勾选后再下载。');
      } else openDestination();
    }
  }
  const replay=c.replay;
  if (replay && s.phase==='results' && !replay.started && canInspect(c)) {
    replay.started=true;
    if (model.catalog.selected.size) {
      resolveSelection(false);
      return;
    }
  }
  if (replay && s.phase==='resolved' && !replay.reviewed && canInspect(c)) {
    replay.reviewed=true;
    const original=model.catalog.items.find(item=>item.preselected);
    const matched=replay.mode==='audio'?original?.originalAudio:original?.originalFormat;
    if (original?.imageCount) note('已选中原图文，请核对图片数量和保存位置。',true);
    else if (replay.reuseSpec && !matched && replay.mode!=='extras')
      note('已选中原分集，未能匹配原规格。请核对当前画质和音轨。');
    else note(replay.reuseSpec?'已选中原分集。确认规格和保存位置后，将另存一份。':'已选中原分集，可在列表中改选画质和音轨。',true);
  }
  if (s.phase==='results' || s.phase==='resolved') scheduleAutomatic();
}

function canInspect(c) {
  return c && model.catalog===c && ['results','resolved'].includes(c.phase) && model.view==='results' &&
    !model.pending && !model.side && !model.login && !space.visible && !dyTabs.active && !destination && !document.querySelector('dialog[open]');
}
// Wait for streamed rows and rapid checkbox clicks to settle. An old timer
// must never inspect rows in a new catalog or act behind a modal.
function scheduleAutomatic() {
  const prefs=selectionOptions();
  clearTimeout(resolutionTimer);
  const c=model.catalog;
  if (!prefs.autoResolve || !canInspect(c) || c.restored || c.autoPaused || c.sessionChanged) return;
  resolutionTimer=setTimeout(()=>{
    if (!canInspect(c)) return;
    const req=c.autoResolution(prefs);
    if (!req) return;
    c.autoRunning=true;
    run('resolve',req);
  },350);
}
document.addEventListener('close',scheduleAutomatic,true);

// A pending destination belongs to one selection. Only the engine's preferences
// reply, after a successful start, may update the default folder.
let destination=null;
const destinationSelect=$('destinationSelect'), destinationList=$('destinationList');
function destinationRequest() {
  if (!destination) return {};
  const {usePickedFolder,recentFolder}=destination.options[destination.index];
  return {usePickedFolder,recentFolder,repeatPolicy:destination.policy};
}
function closeDestinationList() {
  destinationList.hidden=true;
  destinationSelect.setAttribute('aria-expanded','false');
  destinationSelect.removeAttribute('aria-activedescendant');
}
function positionDestinationList() {
  const rect=destinationSelect.getBoundingClientRect(), below=innerHeight-rect.bottom;
  const up=below<Math.min(300,destinationList.scrollHeight+14) && rect.top>below;
  Object.assign(destinationList.style,{
    left:rect.left+'px',width:rect.width+'px',
    top:up?'auto':rect.bottom+5+'px',bottom:up?innerHeight-rect.top+5+'px':'auto',
    maxHeight:Math.min(288,(up?rect.top:below)-14)+'px'
  });
}
function highlightDestination(index,scroll=true) {
  const row=$('destinationOption'+index);
  if (!row) return;
  destinationList.querySelector('.active')?.classList.remove('active');
  row.classList.add('active');
  destination.active=index;
  destinationSelect.setAttribute('aria-activedescendant',row.id);
  if (scroll) row.scrollIntoView({block:'nearest'});
}
function openDestinationList() {
  destinationSelect.focus({preventScroll:true});
  destinationList.replaceChildren();
  let recent=false;
  destination.options.forEach((choice,index)=>{
    if (!recent && choice.recentFolder) {
      const label=document.createElement('small');
      label.className='recentLabel';
      label.textContent='最近使用';
      label.setAttribute('aria-hidden','true');
      destinationList.append(label);
      recent=true;
    }
    const row=$('destinationOption').content.firstElementChild.cloneNode(true);
    row.id='destinationOption'+index;
    row.setAttribute('aria-selected',String(index===destination.index));
    row.title=row.querySelector('span').textContent=choice.folder;
    const badge=row.querySelector('small');
    badge.textContent=index===0?'默认位置':choice.usePickedFolder?'本次选择':'';
    badge.hidden=!badge.textContent;
    row.onpointermove=()=>{if (destination.active!==index) highlightDestination(index,false);};
    row.onclick=()=>index===destination.index?closeDestinationList():selectDestination(index);
    destinationList.append(row);
  });
  destinationList.hidden=false;
  destinationSelect.setAttribute('aria-expanded','true');
  positionDestinationList();
  highlightDestination(destination.index);
}
destinationSelect.onclick=()=>destinationList.hidden?openDestinationList():closeDestinationList();
destinationList.onmousedown=e=>e.preventDefault();
destinationSelect.onblur=closeDestinationList;
destinationSelect.onkeydown=e=>{
  if (e.isComposing || model.pending) return;
  if (['ArrowDown','ArrowUp','Home','End'].includes(e.key)) {
    e.preventDefault();
    if (destinationList.hidden) openDestinationList();
    const index=e.key==='Home'?0:e.key==='End'?destination.options.length-1:
      destination.active+(e.key==='ArrowDown'?1:-1);
    highlightDestination(index);
  } else if (!destinationList.hidden && ['Escape','Enter',' '].includes(e.key)) {
    e.preventDefault();
    if (e.key==='Escape' || destination.active===destination.index) closeDestinationList();
    else selectDestination(destination.active);
  }
};
$('destinationDialog').onpointerdown=e=>{
  if (!destinationSelect.contains(e.target) && !destinationList.contains(e.target)) closeDestinationList();
};
$('destinationDialog').querySelector('.destinationBody').onscroll=closeDestinationList;
function eligibleCount(c) {
  const p=selectionOptions();
  return c.items.filter(item=>c.selected.has(item.link) && canSelect(item) && VideoBatch.applicable(item,p)).length;
}
function selectionContent(c) {
  const prefs=selectionOptions();
  if (!VideoBatch.hasContent(prefs)) return '未选择下载内容';
  const selected=c.items.filter(item=>c.selected.has(item.link) && VideoBatch.applicable(item,prefs));
  const videos=selected.filter(item=>!item.imageCount), albums=selected.filter(item=>item.imageCount);
  const custom=prefs.mode==='extras'?0:videos.filter(item=>{
    if (!prefs.mode && c.choices.has(item.link)) return true;
    return c.audioChoices.has(item.link) && c.audioChoice(item,c.choice(item,prefs.quality,prefs.codec),prefs.mode,prefs.audioQuality);
  }).length;
  const output={...prefs,saveImages:false,caption:prefs.caption && videos.some(i=>i.source==='抖音'),
    subtitles:videos.some(i=>i.source!=='抖音')?prefs.subtitles:[],
    danmaku:videos.some(VideoBatch.hasBiliMedia)?prefs.danmaku:[]};
  const gallery=VideoBatch.contentChoices(prefs).images;
  const label=[videos.length?(albums.length?videos.length+' 项 · ':'')+VideoBatch.outputLabel(output):'',
    albums.length?[albums.length+' 部图文'+(gallery?'（'+albums.reduce((n,i)=>n+i.imageCount,0)+' 张原图）':'（仅附件）'),
      ...VideoBatch.attachmentLabels(albums[0],prefs)].join(' · '):''].filter(Boolean).join('；') || '没有适用的下载内容';
  return label+(custom?'（'+custom+' 项按手选规格保存）':'');
}
function updateBatchMedia(value) {
  if (!destination || model.pending) return;
  destination.media={...destination.media,...value};
  destination.warning='';
  destination.saved=0;
  schedulePlan(true);
  paintDestination();
}
function paintDestination() {
  const busy=!!model.pending || !!destination.confirmingAudio, submitting=model.pending==='startSelected';
  const path=destination.folder, picked=destination.index!==0;
  const c=destination.catalog, prefs=destination.media, count=eligibleCount(c), skipped=c.selected.size-count;
  const checkAudio=prefs.mode!=='extras' && prefs.audioQuality!=='best';
  const pendingAudio=checkAudio && c.items.some(i=>c.selected.has(i.link) && !i.imageCount && i.status==='pending');
  const unknown=checkAudio?c.items.filter(i=>c.selected.has(i.link) && !i.imageCount && i.status==='error').length:0;
  const exceptions=[
    skipped && count?'将跳过 '+skipped+' 项没有适用内容的作品，处理其余 '+count+' 项。':'',
    unknown?unknown+' 项未能确认音轨，将尝试使用来源默认音轨。':''
  ].join('');
  show('batchExceptions',exceptions);
  text('batchExceptions',exceptions);
  $('batchMedia').disabled=busy;
  text('destinationPath',path||'请选择文件夹');
  $('destinationPath').title=path||'';
  show('useDefaultFolder',picked);
  text('destinationSpace',!count?'':review?.tempFolder || review?.allSkipped?VideoBatch.describePlan(review).destination:
    model.home.canPlan && !review?'正在检查剩余空间…':'暂时无法获取剩余空间');
  const warning=destination.warning || review?.block || review?.warning || '';
  text('destinationWarning',warning);
  show('destinationWarning',warning);
  if (review) destination.saved=review.duplicates?.length||0;
  show('batchRepeat',destination.saved>0);
  text('batchPolicyLabel',(review?.matches?.some(partlySaved)?'已有部分文件':'已保存 '+destination.saved+' 项')+' · 本批处理方式');
  $('batchPolicy').disabled=busy;
  show('destinationExample',!!review?.example);
  text('destinationExample',review?.example?'首项命名　'+review.example:'');
  $('closeDestination').disabled=$('cancelDestination').disabled=!!model.pending;
  $('useDefaultFolder').disabled=busy;
  destinationSelect.disabled=busy;
  $('browseDestination').disabled=$('rememberFolder').disabled=busy || !model.home.canChooseBatch;
  $('confirmDestination').disabled=busy || !path || !count;
  $('confirmDestination').querySelector('span').textContent=destination.confirmingAudio?'正在确认音轨…':
    submitting?'正在确认…':pendingAudio?'先确认音轨':review?.allSkipped?'全部跳过':
    count && (skipped || review?.skipped?.length)?'下载其余 '+(count-(review?.skipped?.length||0))+' 项':'开始下载';
  if (!destinationList.hidden) positionDestinationList();
}
function askDestination() {
  const prefs=selectionOptions();
  const c=model.catalog;
  if (!canInspect(c)) return;
  if (requestSelectionAccess(c,askDestination)) return;
  // Only an explicit Download click continues on to the destination dialog.
  // A bitrate preference needs real tracks. Preserve every resolved row.
  const req=c.downloadResolution(prefs);
  if (req) {
    audioReview=c;
    c.reviewLinks=[...c.selected];
    c.edited=true;
    run('resolve',req);
    return;
  }
  openDestination();
}
function openDestination() {
  const prefs=selectionOptions();
  const c=model.catalog;
  if (model.pending || destination || !c?.selected.size || !['results','resolved'].includes(c.phase)) return;
  const changed=c.items.filter(item=>c.selected.has(item.link) && item.pickChanged);
  if (changed.length && prefs.mode!=='extras') {
    const names=changed.slice(0,3).map(item=>item.title).join('、');
    return ask('changedPicks','上次选择的规格已变化',names+(changed.length>3?' 等':'')+
      '有 '+changed.length+' 项无法匹配原画质或音轨。可以返回重新选择，或使用列表中当前显示的规格。','使用当前规格',()=>{
      if (c!==model.catalog) return;
      for (const item of changed) item.pickChanged=false;
      searches.saveSelection(c,true);
      openDestination();
    });
  }
  note();
  const available=VideoBatch.availableContent(c.items.filter(item=>c.selected.has(item.link)));
  const media={...prefs,...settings.batchEditor.fill(prefs,available)};
  destination={catalog:c,media,index:0,warning:'',policy:prefs.repeatPolicy||'ask',saved:review?.duplicates?.length||0,
    options:VideoBatch.destinationOptions(model.home.folder,model.home.recentFolders),
    get folder(){return this.options[this.index].folder;}};
  $('batchPolicy').value=destination.policy;
  $('rememberFolder').checked=false;
  paintDestination();
  $('destinationDialog').showModal();
  $('destinationDialog').querySelector('.destinationBody').scrollTop=0;
  schedulePlan(true);
}
function closeDestination() {
  closeDestinationList();
  destinationList.replaceChildren();
  destination=null;
  for (const id of ['destinationDialog','repeatDialog']) if ($(id).open) $(id).close();
}
function cancelDestination() {
  if (model.pending) return;
  closeDestination();
  schedulePlan();
  $('download').focus({preventScroll:true});
}
function setDestination(folder) {
  destination.options=VideoBatch.destinationOptions(model.home.folder,model.home.recentFolders,folder);
  selectDestination(destination.options.findIndex(o=>o.folder.toLowerCase()===folder.toLowerCase()));
}
function selectDestination(index) {
  closeDestinationList();
  destination.index=index;
  destination.warning='';
  $('rememberFolder').checked=false;
  schedulePlan(true);
  paintDestination();
  $('destinationPath').scrollTop=0;
}
function receiveFolderChoice(s) {
  if (model.pending!=='chooseBatch' || s.id!==model.pendingID) return;
  model.pending='';
  lockControls(false);
  if (!destination || model.catalog!==destination.catalog) return;
  if (s.folder) setDestination(s.folder);
  else {
    destination.warning=s.warning||'';
    paintDestination();
  }
  $('browseDestination').focus({preventScroll:true});
}
$('browseDestination').onclick=()=>run('chooseBatch',{id:destination.catalog.id,...destinationRequest()});
$('useDefaultFolder').onclick=()=>{selectDestination(0);destinationSelect.focus({preventScroll:true});};
$('closeDestination').onclick=$('cancelDestination').onclick=cancelDestination;
$('destinationDialog').oncancel=$('repeatDialog').oncancel=e=>{e.preventDefault();cancelDestination();};
$('confirmDestination').onclick=()=>submitSelection();
$('batchPolicy').replaceChildren(...[...$('repeatPolicy').options].map(el=>el.cloneNode(true)));
$('batchPolicy').onchange=e=>{
  if (!destination || model.pending) return;
  destination.policy=e.target.value;
  destination.warning='';
  schedulePlan(true);
  paintDestination();
};

// Only the latest check for the current catalog may update the review line.
// A submitted request has its own ticket and must wait for the engine to
// recheck both disk space and saved files, even when a preview is visible.
let planTimer,planTicket=0,review=null;
function clearPlan() {
  clearTimeout(planTimer);
  ++planTicket;
  review=null;
  if (!destination) show('reviewLine',false);
  for (const id of ['spaceDialog','repeatDialog']) if ($(id).open) $(id).close();
}
function schedulePlan(immediate=false) {
  const prefs=selectionOptions();
  // A background batch refresh must not dismiss an open confirmation or
  // replace the duplicate list. Directory changes request an explicit check.
  if (model.pending==='startSelected' || model.pending==='chooseBatch' || (destination && !immediate)) return;
  clearPlan();
  const c=model.catalog;
  if (!model.home.canPlan || model.side || model.login || space.visible || model.view!=='results' || model.pending ||
      !c?.selected.size || c.needsVerification() || !['results','resolved'].includes(c.phase)) return;
  if (!destination) {
    show('reviewLine',true);
    $('planSummary').disabled=$('refreshPlan').disabled=true;
    $('planSummary').classList.remove('alert');
    $('planSummary').title='';
    text('planText','正在检查…');
  }
  const ticket=planTicket;
  const check=()=>{
    if (ticket!==planTicket || model.catalog!==c) return;
    const batch=c.submission(prefs,{action:'plan',...destinationRequest()});
    if (batch) post('plan',{...batch.request,ticket});
    else clearPlan();
  };
  if (immediate) check();
  else planTimer=setTimeout(check,180);
}
function submitSelection(repeat='') {
  const prefs=selectionOptions();
  if (model.pending || !destination || destination.confirmingAudio || destination.catalog!==model.catalog) return;
  if (!eligibleCount(model.catalog)) return;
  if (repeat ? !review?.confirm || !$('repeatDialog').open : !$('destinationDialog').open) return;
  // A batch may enable media for the first time after opening with just
  // attachments. Resolve its preferred bitrate before final confirmation.
  if (!repeat) {
    const req=model.catalog.audioResolution(prefs);
    if (req) {
      destination.confirmingAudio=true;
      clearPlan();
      run('resolve',req);
      return;
    }
  }
  if (prefs.naming && !model.home.canPlan) {
    destination.warning='请使用配套的下载引擎，再尝试自定义命名。';
    return paintDestination();
  }
  const batch=model.catalog.submission(prefs,{repeat,duplicates:review?.duplicates,matches:review?.matches,revision:review?.revision,
    skip:repeat==='partial'?repeatChoices().skip:undefined,
    ...destinationRequest(),pinDefault:destination.index===0,rememberFolder:$('rememberFolder').checked});
  if (!batch) {
    cancelDestination();
    return note('请检查勾选项目和下载内容。');
  }
  destination.warning='';
  clearPlan();
  if (model.home.canPlan) batch.request.ticket=planTicket;
  model.previews=batch.previews;
  run('startSelected',batch.request);
}
function receivePlan(s) {
  const prefs=selectionOptions();
  const c=model.catalog, p=s.plan;
  if (!p || !c || s.id!==c.id || s.ticket!==planTicket) return;
  const submitted=model.pending==='startSelected';
  const skippedAll=submitted && p.allSkipped;
  if (!submitted && $('repeatDialog').open && review?.confirm) {
    if (p.confirm || p.revision!==review.revision) {
      text('repeatHelp','本地文件已变化，请返回列表重新确认。');
      $('applyRepeat').disabled=true;
    } else {
      text('repeatHelp',repeatSummary()+(p.block?'　'+p.block:p.example?'\n首项命名　'+p.example:''));
    }
    return;
  }
  if (submitted) {
    model.previews=[];
    model.pending='';
    lockControls(false);
  }
  if (destination && (!submitted || (p.block && p.tempFolder && !p.confirm))) {
    review=p;
    paintDestination();
    if (submitted && !$('destinationDialog').open) $('destinationDialog').showModal();
    return;
  }
  // A changed receipt or an entirely skipped batch has no disk estimate.
  if (p.block && !p.tempFolder) {
    closeDestination();
    clearPlan();
    if (submitted) {note(p.block,skippedAll);schedulePlan();}
    return;
  }
  review=p;
  show('reviewLine',true);
  const info=VideoBatch.describePlan(p);
  const unavailable=$('videos').querySelectorAll('[data-no-codec] .pick:checked').length;
  const mismatch=unavailable?unavailable+' 项未提供 '+prefs.codec+'，可手选其他规格。':'';
  const warning=[p.block,p.warning,mismatch].filter(Boolean).join(' ');
  text('planText',p.block||mismatch||info.brief);
  $('planSummary').title=[mismatch,info.summary].filter(Boolean).join(' · ')+'，点击查看详情';
  $('planSummary').classList.toggle('alert',!!warning);
  $('planSummary').disabled=$('refreshPlan').disabled=false;
  text('spaceWarning',warning);show('spaceWarning',!!warning);
  text('planContent',selectionContent(c));
  text('spaceTotal',info.total);
  text('outputSpace',info.output);
  text('outputLocation',destination?.folder??model.home.folder);
  text('tempSpace',info.temp);
  text('tempLocation',p.tempFolder);
  text('planExample',p.example);
  for (const id of ['exampleLabel','planExample']) show(id,!!p.example);
  text('spaceHelp',[p.unknown?'有 '+p.unknown+' 项大小未知，未计入估算。'+(prefs.mode?'':'可先解析再检查。'):'',
    prefs.cover||prefs.caption||prefs.subtitles.length||prefs.danmaku?.length?'附件大小以实际保存的文件为准。':'',
    prefs.mode==='audio'?'混合音视频需要先下载再提取音频，可能占用更多临时空间。':'',
    '估算考虑并发、合并和运行中批次的已知用量。下载时实际占用可能变化。'].filter(Boolean).join('\n'));
  if (!submitted) return;
  if (p.confirm && p.duplicates?.length) showDuplicates(p,c);
  else if (p.block) $('spaceDialog').showModal();
}
function partlySaved(m) {return m.savedPart==='video' || m.savedPart==='audio';}
function repeatChoices() {
  const skip=[];
  let pending=0, supplement=0;
  for (const el of $('repeatList').querySelectorAll('select')) {
    if (el.value==='skip') {
      skip.push(Number(el.dataset.link));
      if (el.dataset.partial) supplement++;
    }
    else if (!el.value) pending++;
  }
  return {skip,pending,supplement,whole:skip.length-supplement};
}
function repeatSummary() {
  const {whole,pending,supplement}=repeatChoices(), count=eligibleCount(model.catalog)-whole;
  if (pending) return '还有 '+pending+' 项待确认。另存会保留原文件。';
  if (!count) return '本批全部跳过，保留当前列表和原文件。';
  return (whole?'跳过 '+whole+' 项，':'')+'共下载 '+count+' 项'+(supplement?'，其中 '+supplement+' 项只补缺少的文件':'')+'，保留原文件。';
}
function refreshRepeat() {
  const {skip,pending,whole}=repeatChoices();
  const ticket=++planTicket;
  clearTimeout(planTimer);
  $('applyRepeat').disabled=!!pending;
  const allSkipped=whole===eligibleCount(model.catalog);
  text('applyRepeat',allSkipped?'确认跳过':'按选择下载');
  text('repeatHelp',repeatSummary());
  if (pending || !review?.revision || allSkipped) return;
  planTimer=setTimeout(()=>{
    if (ticket!==planTicket || !$('repeatDialog').open || !destination) return;
    const batch=model.catalog.submission(selectionOptions(),{...destinationRequest(),action:'plan',repeat:'partial',
      duplicates:review.duplicates,revision:review.revision,skip});
    if (batch) post('plan',{...batch.request,ticket});
  },120);
}
function showDuplicates(p,c) {
  const prefs=selectionOptions();
  if ($('destinationDialog').open) $('destinationDialog').close();
  const saved=p.duplicates.length, matches=new Map((p.matches||[]).map(m=>[m.link,m]));
  const spec=(height,codec)=>[height?height+'P':'',codec].filter(Boolean).join(' ')||'规格未知';
  const partial=p.matches?.some(partlySaved);
  text('repeatTitle',partial?saved+' 项存在已保存的文件':saved+' 项已保存');
  $('repeatList').replaceChildren(...p.duplicates.map(n=>{
    const m=matches.get(n)||{};
    const label=String(n).padStart(2,'0')+'　'+(c.items[n-1]?.title||'项目 '+n);
    const li=document.createElement('li'), info=document.createElement('div');
    const title=document.createElement('span'), detail=document.createElement('small');
    title.textContent=title.title=label;
    const old=spec(m.savedHeight,m.savedCodec), now=spec(m.height,m.codec);
    const comparison=m.status==='same'?'规格相同':m.status==='different'?'规格不同':'规格待确认';
    const difference=old!==now?'已保存 '+old+' → 本次 '+now:
      m.status==='different'?'轨道不同':now==='规格未知'?'':now;
    const existing={video:'已有视频',audio:'已有独立音频',both:'已有视频和独立音频'}[m.savedPart];
    detail.textContent=[existing,comparison,prefs.mode?VideoBatch.outputLabel(prefs,true):difference].filter(Boolean).join(' · ');
    info.append(title,detail);
    const choose=document.createElement('select');
    choose.setAttribute('aria-label',label+' 的处理方式');
    choose.dataset.link=n;
    if (partlySaved(m)) choose.dataset.partial=m.savedPart;
    const skipLabel=m.savedPart==='video'?'只补音频':m.savedPart==='audio'?'只补视频':'跳过';
    choose.append(new Option('待确认',''),new Option(skipLabel,'skip'),new Option('另存一份','copy'));
    if (destination.policy==='match' && m.status==='same') choose.value='skip';
    choose.onchange=refreshRepeat;
    li.append(info,choose);
    return li;
  }));
  text('skipSaved',partial?'只补缺少的文件':eligibleCount(c)===saved?'全部跳过':'跳过已保存项');
  $('repeatDialog').showModal();
  $('repeatList').scrollTop=0;
  refreshRepeat();
}
$('planSummary').onclick=()=>{if (review) $('spaceDialog').showModal();};
$('refreshPlan').onclick=()=>schedulePlan(true);
$('closePlan').onclick=()=>$('spaceDialog').close();
$('returnToList').onclick=cancelDestination;
$('skipSaved').onclick=()=>submitSelection('skip');
$('downloadAgain').onclick=()=>submitSelection('again');
$('applyRepeat').onclick=()=>submitSelection('partial');

function partialResult(s) {
  return s.status==='failed' && (s.partial || s.message?.includes('部分完成') || s.items?.some(partialResult));
}
function downloadStage(s) {
  if (s.status==='reconnecting') return DiagnosticModel.waitLabel(s.issue);
  return partialResult(s)?'部分完成':labels[s.status]||'正在准备';
}
function updateItem(row,raw,stopping,format) {
  const preview=model.submitted[raw.link-1];
  const item={...preview,...raw};
  if (preview?.title && !raw.size && !raw.format) item.title=preview.title;
  if (format) item.format=format;
  // A batch pause changes the controls on every waiting row, but the
  // title, thumbnail, retry list and progress are still exactly the same.
  const renderKey=JSON.stringify(item);
  if (row.rendered===renderKey) {
    if (row.stopping===stopping) return;
    if (['paused','failed','queued'].includes(item.status) && !item.speed) {
      row.stopping=stopping;
      row.querySelector('.itemToggle').disabled=row.querySelector('.itemMenu').disabled=stopping;
      const retry=row.querySelector('.imageRetry');
      if (!retry.hidden) retry.querySelector('select').disabled=retry.querySelector('button').disabled=stopping;
      return;
    }
  }
  row.stopping=stopping;
  const title=fillVideo(row,item);
  row.dataset.state=item.status;
  row.dataset.priority=String(!!item.priority);
  const toggle=row.querySelector('.itemToggle'), more=row.querySelector('.itemMenu');
  const paused=['paused','failed'].includes(item.status);
  const partial=partialResult(item);
  const label=paused?(item.status==='failed'?'重试':'恢复'):'暂停';
  button(toggle,label,paused?'play':'pause');
  toggle.disabled=stopping || item.status==='pausing';
  more.disabled=stopping;
  more.setAttribute('aria-label',`下载项 ${item.link} 更多操作`);
  toggle.setAttribute('aria-label',partial?'重试下载项 '+item.link+' 未完成的处理':label+'下载项 '+item.link);
  const progress=row.querySelector('progress');
  const album=item.imageCount>0;
  const known=album || item.size>0 && (item.status==='downloading'||item.status==='reconnecting'||paused);
  const pct=album?Math.floor((item.imageDone||0)*100/item.imageCount):known?Math.min(99,Math.floor((item.bytes||0)*100/item.size)):0;
  if (known || paused || item.status==='queued'||item.status==='reconnecting') progress.value=pct;
  else progress.removeAttribute('value');
  progress.setAttribute('aria-label',`下载项 ${item.link} 当前分段传输进度`);
  const current=item.priority && item.status==='queued'?'已置顶':downloadStage(item);
  row.querySelector('.percent').textContent=album?(item.imageDone||0)+' / '+item.imageCount+' 张':known?pct+'%':current;
  const eta=album || item.status!=='downloading' || stopping?'':item.eta?'约剩 '+time(item.eta):known?'估算中':'大小未知';
  row.querySelector('.timeLeft').textContent=eta;
  const stats=[String(item.link).padStart(2,'0'),known?current:'',item.format==='MP4'?'':item.format,
    album?'':known?size(item.bytes)+' / '+size(item.size):item.bytes?size(item.bytes):'',
    item.speed&&!paused&&!stopping?size(item.speed)+'/s':''].filter(Boolean);
  if (stats.length===1) stats.push(item.status==='failed'?'可单独重试此项':paused?'等待继续下载':
    item.status==='queued'?'等待空闲下载位置':item.status==='reconnecting'?DiagnosticModel.waitLabel(item.issue)+'后继续':'正在获取媒体信息');
  const meta=row.querySelector('.meta');
  meta.title=meta.textContent=stats.join('  ·  ');
  const issue=row.querySelector('.itemIssue');
  issue.hidden=!partial && (!item.message||!['failed','retrying','reconnecting'].includes(item.status));
  row.querySelector('.itemProblem').hidden=issue.hidden;
  if (!issue.hidden) row.querySelector('.inspectIssue').setAttribute('aria-label','查看下载项 '+item.link+' 的诊断详情');
  issue.textContent=issue.hidden?'':item.message||'部分完成，已保留主文件，可单独重试未完成的处理。';
  const retry=row.querySelector('.imageRetry');
  retry.hidden=!(album && item.status==='failed' && (item.missing?.length || item.missingMask));
  if (!retry.hidden) {
    const select=retry.querySelector('select'), key=item.missingMask?'m'+item.imageCount+'-'+item.missingMask:item.missing.join(',');
    if (key!==select.dataset.key) {
      const ids=VideoBatch.missingPictures(item);
      const option=n=>new Option('第 '+String(n).padStart(3,'0')+' 张',n);
      select.onpointerdown=select.onfocus=null;
      // Render the first choice on every row and expand a large list only
      // when its own select receives a pointer or keyboard focus.
      if (item.missingMask && ids.length && document.activeElement!==select) {
        select.replaceChildren(option(ids[0]));
        select.onpointerdown=select.onfocus=()=>{
          select.onpointerdown=select.onfocus=null;
          select.replaceChildren(...ids.map(option));
        };
      } else select.replaceChildren(...ids.map(option));
      retry.hidden=!ids.length;
      select.dataset.key=key;
    }
    select.disabled=retry.querySelector('button').disabled=stopping;
    toggle.title='重试此作品的所有缺图';
  } else toggle.title=partial?'保留主文件，仅重试未完成的处理':'';
  row.querySelector('.itemDetails').textContent=[title,meta.textContent,eta,item.format==='MP4'?'格式　MP4':'',
    item.attempt>1?`第 ${item.attempt} 轮尝试`:'',item.message].filter(Boolean).join('\n');
  row.rendered=renderKey;
}
// Keep focus and open menus on the same link when the queue is reordered.
function videoRows(list,template,rows,render) {
  const old=new Map([...list.children].map(el=>[Number(el.dataset.link),el]));
  // Build new rows off-document. Keep existing live rows and their focus.
  let pending=null,start=0;
  const insert=()=>{
    if (!pending) return;
    list.insertBefore(pending,list.children[start]||null);
    pending=null;
  };
  rows.forEach((item,i)=>{
    const link=item.link??item;
    const existing=old.get(link);
    if (!existing) {
      const row=video(template,link);
      render(row,item,false);
      if (!pending) {pending=document.createDocumentFragment();start=i;}
      pending.appendChild(row);
      return;
    }
    insert();
    old.delete(link);
    if (list.children[i]!==existing) list.insertBefore(existing,list.children[i]||null);
    render(existing,item,true);
  });
  insert();
  for (const row of old.values()) row.remove();
}
function renderQueue(s) {
  const stopping=['pausing','cancelling','cleanup'].includes(s.status);
  const format=model.state.mode || model.state.extraAudio?VideoBatch.outputLabel(model.state,true):'';
  const rows=s.items||[];
  videoRows($('items'),'transferRow',rows,(row,item)=>updateItem(row,item,stopping,format));
  if (model.menu && (!model.menu.isConnected || stopping || (!$('prioritize').hidden && model.menu.closest('.video').dataset.state!=='queued'))) closeMenu();
  if (model.confirm?.type==='remove' && !rows.some(it=>it.link===model.confirm.link)) $('confirm').close();
  const more=(s.links||0)-(s.removed||0)-(s.finished?.length||0)-rows.length;
  show('moreWaiting',!(s.pages>1) && !stopping && rows.length && more>0);
  text('moreWaiting',`另有 ${more} 项，将随队列进度显示`);
}
function renderPages(s,visible) {
  const paged=visible && s.pages>1 && s.pageSize>0;
  show('queuePages',paged);
  if (!paged) return;
  const select=$('queuePage');
  const key=[s.pages,s.pageSize,s.waiting].join('/');
  if (key!==select.dataset.key) {
    select.dataset.key=key;
    select.replaceChildren(...Array.from({length:s.pages},(_,i)=>{
      const start=i*s.pageSize+1, end=Math.min(s.waiting,start+s.pageSize-1);
      return new Option('第 '+(i+1)+' 页 · '+start+'–'+end,i+1);
    }));
  }
  select.value=s.page;
  text('pageLabel','待处理 '+s.waiting+' 项');
  $('prevPage').disabled=s.page<=1;
  $('nextPage').disabled=s.page>=s.pages;
}
function changePage(page) {
  const s=model.state;
  if (model.pending || !s.pages || page<1 || page>s.pages || page===s.page) return;
  closeMenu();
  run('page',{id:s.id,page});
}
$('prevPage').onclick=()=>changePage(model.state.page-1);
$('nextPage').onclick=()=>changePage(model.state.page+1);
$('queuePage').onchange=e=>changePage(Number(e.target.value));
function renderCompleted(s) {
  const finished=(s.finished||[]).filter(n=>!model.cleared.has(n));
  // 结算可能晚于最后一行的完成进度，已有行也要显示本项缺失的附件。
  const key=(s.id||'done')+':'+finished.join(',')+':'+(s.warning||'');
  if (key!==receiptKey) {
    receiptKey=key;
    const label=s.mode || s.extraAudio || s.cover || s.caption || s.subtitles?.length || s.danmaku?.length || s.chapters ||
      s.videoFormat && s.videoFormat!=='auto'?VideoBatch.outputLabel(s):'';
    videoRows($('finishedRows'),'finishedRow',finished,(row,n,existing)=>{
      const warning=s.itemWarnings?.[n]||'';
      if (existing && row.completionWarning===warning) return;
      row.completionWarning=warning;
      const item=model.submitted[n-1] || {};
      if (!existing) {
        fillVideo(row,{...item,link:n});
        row.querySelector('.index').textContent=String(n).padStart(2,'0');
      }
      const details=row.querySelector('.meta');
      const summary=item.imageCount?'图文 · '+item.imageCount+' 张':label || (item.format==='MP4'?'视频':item.format||'');
      details.title=details.textContent=warning||summary;
      const saved=row.querySelector('.saved');
      row.querySelector('.supplement')?.remove();
      if (s.mode!=='extras' && /来源未提供[^。]*(封面|文案|字幕|弹幕)/.test(warning)) {
        const find=document.createElement('button');
        find.type='button';
        find.className='quiet supplement';
        find.textContent='查找原记录';
        find.title='在历史记录中核对原文件，打开菜单补下附件';
        find.onclick=()=>localDownloads.showAttachments(item.title);
        saved.append(find);
      }
    });
  }
  return finished.length;
}
function batchName(s) {
  return '批次 '+String(s.batch||1).padStart(2,'0');
}
function showBatchIndex(changedID) {
  const {remaining,running,queued,failed}=batches.counts, n=batches.size;
  const liveCount=liveUI.state.running;
  show('batchCount',remaining+liveCount);
  text('batchCount',remaining+liveCount);
  show('batchNotice',n);
  const reconnecting=[...batches.jobs.values()].filter(job=>job.state.status==='reconnecting').length;
  const overview=n>1?['共 '+n+' 批', running>queued+reconnecting?'下载中 '+(running-queued-reconnecting):'',
    reconnecting?'等待恢复 '+reconnecting:'',
    queued?'排队 '+queued:'', failed?'待重试 '+failed:'', !running&&!failed&&remaining?'已暂停':'']:[downloadStage(model.state)];
  overview.push(remaining?'剩余 '+remaining+' 项':failed?'查看详情':'查看已完成的下载');
  text('batchNotice',overview.filter(Boolean).join(' · '));
  show('batchBrowser',n);
  text('batchTotal',n);
  show('newBatch',n && model.state.status!=='done');
  show('resultsManager',!model.side && !model.login && (model.view==='search' ||
    model.view==='results' && (n || liveUI.state.jobs.size || searches.available || model.catalog?.items.some(i=>i.liveID))));
  for (const [id,job] of batches.jobs) {
    if (changedID && id!==changedID && job.tile) continue;
    if (!job.tile) {
      const tile=document.createElement('button');
      tile.className='quiet';
      tile.dataset.id=id;
      tile.append(document.createElement('b'),document.createElement('span'),document.createElement('em'),document.createElement('small'));
      tile.disabled=!!model.pending;
      tile.onclick=()=>switchBatch(id);
      $('batchList').append(tile);
      job.tile=tile;
      job.option=new Option('',id);
      $('batchSelect').add(job.option);
    }
    const {tile,option,state:s}=job;
    const label=batchName(s), count=(s.completed||0)+' / '+Math.max(s.completed||0,(s.links||0)-(s.removed||0));
    const stage=downloadStage(s);
    const speed=s.speed && s.status==='downloading'?' · '+size(s.speed)+'/s':'';
    const info=stage+speed, active=id===batches.selected && !localDownloads.active() && !liveUI.active() && !searches.active();
    tile.setAttribute('aria-pressed',String(active));
    tile.dataset.state=VideoBatch.runningBatch(s)&&s.status!=='queued'?'running':s.status;
    const first=job.previews.find(item=>item?.title)?.title||'';
    const quality=s.quality==='best'?'最高':s.quality?s.quality+'p':'';
    const title=[label+' · '+stage,first,VideoBatch.outputLabel(s),!s.mode && quality?'首选画质 '+quality:'',s.folder].filter(Boolean).join('\n');
    if (tile.title!==title) tile.title=title;
    if (tile.children[0].textContent!==label) tile.children[0].textContent=label;
    if (tile.children[1].textContent!==count) tile.children[1].textContent=count;
    if (tile.children[2].textContent!==first) tile.children[2].textContent=first;
    if (tile.children[3].textContent!==info) tile.children[3].textContent=info;
    const caption=label+' · '+stage+'  '+count;
    if (option.text!==caption) option.text=caption;
  }
  $('batchSelect').value=batches.selected;
}
function clearRows() {
  closeMenu();
  receiptKey='';
  $('items').replaceChildren();
  $('finishedRows').replaceChildren();
  $('queue').scrollTop=$('finishedList').scrollTop=0;
}
function refreshBatch() {
  clearRows();
  showBatchIndex();
  displayFolder();
  lockControls();
  renderTransfers(model.state);
  const job=batches.current;
  if (job) {
    $('queue').scrollTop=job.top;
    $('finishedList').scrollTop=job.savedTop;
    if (model.view==='transfers') job.tile.scrollIntoView({block:'nearest'});
  }
}
function rememberScroll() {
  if (!batches.current) return;
  batches.current.top=$('queue').scrollTop;
  batches.current.savedTop=$('finishedList').scrollTop;
}
function switchBatch(id) {
  if (model.pending) return;
  if (localDownloads.active() || liveUI.active() || searches.active()) {
    liveUI.leave();localDownloads.leave();searches.leave();
    if (id===batches.selected) {refreshBatch();return;}
  } else if (id===batches.selected) return;
  rememberScroll();
  if (batches.select(id)) refreshBatch();
}
$('batchSelect').onchange=e=>switchBatch(e.target.value);

function selectQueue(finished) {
  liveUI.leave();localDownloads.leave();searches.leave();
  closeMenu();
  model.finished=finished;
  showBatchIndex();
  renderTransfers(model.state);
}
function renderTransfers(s) {
  const k=s.status, done=k==='done', clean=k==='cleanup', waiting=k==='paused'||k==='failed';
  const stopping=k==='cancelling'||k==='pausing';
  const total=Math.max(0,(s.links||0)-(s.removed||0));
  const active=s.items?.filter(x=>!['paused','queued','pausing','failed','reconnecting'].includes(x.status)).length || 0;
  const remaining=VideoBatch.remainingItems(s);
  const count=renderCompleted(s);
  const finished=model.finished, idle=k==='idle';
  const empty=finished?!count:idle||done;
  const canStart=done||idle;
  const downloads=!localDownloads.active() && !liveUI.active() && !searches.active();
  $('activeTab').setAttribute('aria-pressed',String(!finished && downloads));
  $('finishedTab').setAttribute('aria-pressed',String(finished && downloads));
  text('activeCount',remaining);
  text('finishedCount',count);
  show('queue',!empty&&!finished);
  renderPages(s,!empty&&!finished&&!stopping&&!clean);
  show('finishedList',!empty&&finished);
  show('emptyQueue',empty);
  text('emptyQueueTitle',finished?(s.completed?'已清空本批完成记录':'本批暂无已完成的项目'):'暂无下载任务');
  text('emptyAction',canStart?model.catalog?'返回检索':'新建下载':'查看下载中任务');
  show('emptyAction',!done||!finished);
  show('batchActions',!empty||done&&finished);
  const showBatch=!!s.id && !!s.folder;
  show('openBatch',showBatch);
  show('stage',!empty || showBatch);
  show('summary',!empty);
  show('speed',!empty&&!finished);
  text('stage',(s.id?batchName(s)+' · ':'')+(finished && count && !done?'已完成':downloadStage(s)));
  $('stage').classList.toggle('success',done || !!(finished && count));
  const counts=[`已保存 ${s.completed||0} / ${total}`,s.failed>0?s.failed+(partialResult(s)?' 项待重试':' 项失败'):'',
    s.paused>0?s.paused+' 项已暂停':'',active>1?active+' 项进行中':''];
  const mode=s.extraAudio?'视频和独立音频':s.mode==='audio'?(s.saveImages?'独立音频和图文':'仅音频'):
    s.mode==='extras'?(s.saveImages?'图文原图':'仅附件'):'';
  const progress=finished?`已保存 ${s.completed||0} 项`:counts.filter(Boolean).join('  ·  ');
  text('summary',[mode,progress].filter(Boolean).join(' · '));
  $('summary').title=VideoBatch.outputLabel(s)+' · '+progress;
  text('speed',s.speed && !waiting && !stopping?size(s.speed)+'/s':'');
  const reason={unknown:'有项目大小未知',paused:'有项目已暂停',failed:'有项目待重试',merging:'正在处理文件',sampling:'估算中'};
  const left=k==='downloading'?(s.eta?'本批约剩 '+time(s.eta):reason[s.timeState]||labels[s.timeState]||''):'';
  text('batchTime',left);
  show('batchTime',!finished&&!empty&&!!left);
  show('downloadError',!finished&&s.message&&(waiting||clean)&&
    !s.items?.some(item=>item.status==='failed' && item.message===s.message));
  text('downloadError',s.message);
  const schedule={'slow-storage':'保存盘写入较慢，正在错开写入。','memory-pressure':'可用内存偏低，已减少新任务。',
    'cpu-pressure':'处理器持续繁忙，已减少新任务。','retry-pressure':'来源反复重试，已减少新任务。',
    'eco-limit':'低占用模式下，最多同时下载 2 项。'}[s.schedule];
  show('scheduleHint',!empty && !finished && !stopping && !!schedule);
  text('scheduleHint',schedule||'');
  show('inspectBatch',!$('downloadError').hidden && !!s.id);
  show('clearDone',finished&&(count||done));
  text('clearDone',done&&!count?'清除本批记录':'清空已完成列表');
  show('toggle',!finished&&!done);show('cancel',!finished&&!done&&!clean);show('again',done);
  const retryOnly=waiting && s.failed>0 && (s.paused>0 || s.failed>1);
  show('retryFailed',!finished && retryOnly);
  $('retryFailed').disabled=!!model.pending;
  $('toggle').disabled=$('cancel').disabled=stopping||!!model.pending;
  const toggle=clean?'重试清理':waiting?retryOnly?'继续本批':partialResult(s)?'重试缺项':k==='failed'?'重试下载':total>1?'继续本批':'继续下载':
    stopping?labels[k]:total>1?'暂停本批':'暂停下载';
  button($('toggle'),toggle,clean?'delete':waiting?'play':'pause');
  $('toggle').classList.toggle('primary',waiting||clean);
  button($('cancel'),'取消本批','close');
  if (model.confirm?.type==='cancel' && (done||stopping||clean)) $('confirm').close();
  if (model.confirm?.type==='closing' && !batches.running) $('confirm').close();
  renderQueue(s);
}
function receive(s) {
  if (s.status==='diagnostic' || s.status==='player') {diagnostics.receive(s);return;}
  if (s.id && model.side) diagnostics.observe(s);
  if (s.status==='searchClosing') {searchExit.receive(s);return;}
  if (s.status==='searchQueue') {searches.receive(s);return;}
  if (dyTabs.receive(s)) return;
  if (s.status?.startsWith('follow')) {space.follow.receive(s);return;}
  if (liveUI.receive(s)) {
    if (s.status==='live') space.follow.live(s);
    return;
  }
  if (douyin.receive(s)) return;
  if (s.status==='historyResult') {localDownloads.receive(s);return;}
  if (s.id && s.completed && s.completed!==batches.jobs.get(s.id)?.state.completed) localDownloads.changed();
  if (s.status==='episodeStatus') {
    const c=model.catalog;
    if (!c || s.id!==c.id || s.ticket!==fileRequest || s.episodes?.length!==c.items.length) return;
    c.local=s.episodes;
    for (const [index,entry] of c.local.entries()) showFileState($('videos').children[index],entry);
    button($('verifyFiles'),'刷新文件状态','scan');
    return;
  }
  if (s.status==='plan' && s.ticket<0) {settings.receivePreview(s);return;}
  if (s.status==='plan') {receivePlan(s);return;}
  if (s.status==='folderChoice') {receiveFolderChoice(s);return;}
  if (s.status==='update') {receiveUpdate(s);return;}
  if (s.status==='uninstall') {receiveUninstall(s);return;}
  if (s.status==='guide') {showGuide(s.text);return;}
  if (s.status==='biliQR') {qrEvent(s);return;}
  if (s.status==='biliSpace' || s.status==='spaceSaved') {space.receive(s);return;}
  if (s.id && (space.visible || model.catalog) && !['catalog','note'].includes(s.status)) {
    const old=batches.jobs.get(s.id)?.state;
    if (s.reply || s.status!==old?.status || s.completed!==old?.completed ||
        s.items?.some((item,i)=>{
          const prev=old?.items?.[i];
          return item.status!==(prev?.link===item.link?prev:old?.items?.find(p=>p.link===item.link))?.status;
        })) refreshLocalStatus();
  }
  if (s.status==='biliUidCopied') {if (space.visible) note('已复制 UID',true);return;}
  if (s.status==='biliLogout') {
    model.loggingOut=false;
    $('biliSession').disabled=$('biliLogout').disabled=$('spaceLogout').disabled=false;
    if (s.cleared) {
      showBiliSession('checking');
      const cleared=space.clearVisits();
      accountChanged();
      note(cleared?'已退出 bilibili 登录':'已退出 bilibili 登录，最近访问记录未能清除。',cleared);
    }
    else note('暂时无法退出登录，请重试。');
    return;
  }
  if (s.status==='biliSession') {
    if (s.enabled===prefs.biliSession) showBiliSession(s.access,s.account);
    return;
  }
  if (s.status==='folderError' || s.status==='douyinNotice') {note(s.message);return;}
  if (s.status==='clipboard') {addText(s.value);return;}
  if (s.status==='closing') {
    if (s.busy===false && !batches.running) post('exit');
    else confirmExit();
    return;
  }
  // Only the acknowledgement of the pending action can unlock it. A progress
  // packet from a different batch may arrive in the middle of any interaction.
  if (s.status==='note') {
    if ((!s.reply && !s.id && !model.pending) || (s.reply===model.pending && (!s.id || s.id===model.pendingID))) {
      if (model.pending==='resolve' || model.pending==='stopResolve') {
        audioReview=null;
        if (destination) destination.confirmingAudio=false;
        if (model.catalog) model.catalog.autoRunning=false;
      }
      model.pending='';
      model.previews=[];
      if (destination) {
        destination.warning=s.message;
        lockControls(false);
        if (!$('destinationDialog').open && !$('repeatDialog').open) $('destinationDialog').showModal();
        return;
      }
      lockControls();
      if (model.view==='transfers') renderTransfers(model.state);
    }
    note(s.message);
    return;
  }
  if (s.status==='catalog') {
    if (!searches.accepts(s)) return;
    if (model.pending==='searchOpen' && model.pendingID===s.searchID && model.catalog?.id!==s.id ||
        (['resolve','stopResolve'].includes(model.pending) || model.pending==='edit' && s.phase==='closed') &&
          model.pendingID===s.id) model.pending='';
    catalogEvent(s);
    return;
  }
  if (s.status==='blocked'||s.status==='offline'||s.status==='idle') {
    localDownloads.reset();
    space.reset();
    model.managerFromSpace=model.fromSpace=false;
    model.managerBack='compose';
    audioReview=null;
    clearTimeout(resolutionTimer);
    closeDestination();
    if ($('confirm').open) $('confirm').close();
    model.pending='';
    model.previews=[];
    model.catalog=null;
    model.filter=[];
    model.reveal=0;
    model.emptyFinished=false;
    model.home=s;
    searches.reset(s.status==='idle');
    batches.clear();
    $('batchList').replaceChildren();
    $('batchSelect').replaceChildren();
    showCollection(null);
    $('videos').replaceChildren();
    clearRows();
    showBatchIndex();
    if (s.status==='idle') {
      post('limit',{concurrency:prefs.concurrency,rateKiB:prefs.rateKiB||0,performanceMode:prefs.performanceMode});
      screen('compose');
      if (s.warning) note(s.warning);
    } else {
      screen('setup');
      text('setupTitle','下载引擎暂不可用');
      text('setupMessage',s.message || '请确保已完整解压桌面版，并保留 runtime 文件夹。');
      show('reconnect',true);$('reconnect').disabled=false;
      show('offlineAbout',true);
      show('offlineDiagnostic',true);
    }
    if (model.side && s.status!=='idle') note('下载引擎已断开。可继续编辑设置，返回后重新连接。');
    return;
  }
  if (s.status==='preferences') {
    if (s.reply===model.pending) model.pending='';
    model.home={...s,status:'idle'};
    displayFolder();
    lockControls();
    if (model.side && ['choose','defaultFolder'].includes(s.reply)) {
      $('choose').focus({preventScroll:true});
      settings.update();
    }
    if (s.warning) note(s.warning);
    return;
  }
  const creating=s.reply==='startSelected'||s.reply==='start';
  if (creating) closeDestination();
  if (s.reply && s.reply===model.pending && (creating||s.id===model.pendingID)) {
    model.pending='';
    lockControls();
  }
  const selected=batches.selected;
  if (s.status==='removed') {
    const job=batches.jobs.get(s.id);
    if (!job) return;
    job.tile?.remove();
    job.option?.remove();
    batches.remove(s.id);
    if (selected!==batches.selected) {
      model.emptyFinished=false;
      refreshBatch();
      if (!batches.size && model.view==='transfers' && !localDownloads.active() && !liveUI.active() && !searches.active()) navigate(model.managerBack);
    } else showBatchIndex();
    if (s.message) note(s.message,true);
    return;
  }
  if (creating) {
    rememberScroll();
    if (s.skipped?.length) {
      const skipped=new Set(s.skipped);
      model.previews=model.previews.filter(item=>!skipped.has(item.original));
    }
  }
  if (!batches.update(s,creating?model.previews:[])) return;
  if (creating) {
    const ownsDraft=model.catalog?.ownsDraft($('links').value,model.draftRevision);
    const keep=model.catalog?.items.some(i=>i.liveID && !i.readOnly);
    if (!keep) {
      if (ownsDraft) {
        $('links').value=VideoBatch.remainingDraft($('links').value,model.catalog.urls);
        model.draftRevision++;
      }
      model.catalog=null;model.filter=[];model.reveal=0;
      showCollection(null);
      $('videos').replaceChildren();
    } else {
      model.catalog.selected.clear();
      model.catalog.anchor=0;
      for(const pick of $('videos').querySelectorAll('.result:not(.liveResult) .pick')) pick.checked=false;
      updateSelection();
    }
    model.previews=[];
    model.managerFromSpace=model.fromSpace;
    model.fromSpace=false;
    liveUI.leave();searches.leave();
    screen('transfers');
    if (s.warning) note(s.warning);
    else if (s.skipped?.length) note('已跳过 '+s.skipped.length+' 项，其余项目已加入下载队列。',true);
  } else if (s.reply==='restore' && !selected) screen('transfers');
  if (selected!==batches.selected) refreshBatch();
  else {
    showBatchIndex(s.id);
    if (batches.selected===s.id) {
      renderTransfers(s);
      if (s.reply==='page'||s.reply==='prioritize') $('queue').scrollTop=0;
    }
  }
  if (model.confirm?.type==='closing' && !batches.running) $('confirm').close();
}

function ask(type,title,message,accept,callback,link=0) {
  closeMenu();
  const dialog=$('confirm');
  if (dialog.open) dialog.close();
  model.confirm={type,id:model.state.id,link,callback};
  text('confirmTitle',title);text('confirmText',message);text('accept',accept);
  show('other',type==='closing');
  text('other','暂停并退出');
  dialog.showModal();
}
function confirmExit() {
  ask('closing','下载尚未结束','收起到系统托盘后，各批次会继续下载。选择「暂停并退出」后，下次打开程序可分别继续各批次。','转到托盘',()=>post('tray'));
}
function closeMenu(focus=false) {
  const button=model.menu;
  if (button) {
    button.setAttribute('aria-expanded','false');
    if (focus && button.isConnected) button.focus({preventScroll:true});
  }
  model.menu=null;
  show('menu',false);
}
function openMenu(anchor) {
  if (anchor===model.menu) return closeMenu(true);
  closeMenu();
  const menu=$('menu'),row=anchor.closest('.video');
  show('prioritize',row.dataset.state==='queued');
  $('details').querySelector('span').textContent=row.querySelector('.itemDetails').hidden?'下载详情':'收起详情';
  model.menu=anchor;
  anchor.setAttribute('aria-expanded','true');
  show('menu',true);
  const rect=anchor.getBoundingClientRect();
  menu.style.left=Math.max(8,Math.min(rect.right-menu.offsetWidth,innerWidth-menu.offsetWidth-8))+'px';
  menu.style.top=Math.max(6,rect.bottom+menu.offsetHeight+10>innerHeight?rect.top-menu.offsetHeight-5:rect.bottom+5)+'px';
  $('details').focus({preventScroll:true});
}
$('prioritize').onclick=()=>{
  const row=model.menu?.closest('.video');
  closeMenu(true);
  if (row?.dataset.state==='queued') post('prioritize',{id:model.state.id,link:Number(row.dataset.link)});
};
function inspectTask(anchor) {
  const link=Number(anchor.closest('.transfer')?.dataset.link)||model.state.link||1;
  const item=model.state.items?.find(x=>x.link===link)||{link,message:model.state.message,status:model.state.status};
  diagnostics.open(anchor,item);
}
$('inspectBatch').onclick=e=>inspectTask(e.currentTarget);
$('itemDiagnose').onclick=()=>{
  const anchor=model.menu;
  closeMenu();
  if (anchor) inspectTask(anchor);
};
$('details').onclick=()=>{
  const row=model.menu?.closest('.video');
  closeMenu(true);
  if (!row) return;
  const detail=row.querySelector('.itemDetails');
  detail.hidden=!detail.hidden;
  if (!detail.hidden) row.scrollIntoView({block:'nearest'});
};
$('remove').onclick=()=>{
  const row=model.menu?.closest('.video');
  if (!row) return;
  const link=Number(row.dataset.link);
  const message=String(link).padStart(2,'0')+'  '+row.querySelector('.title').textContent+
    '\n\n将停止这项下载并清理它的未完成文件。其他任务和已保存的文件会保留。';
  ask('remove','删除这项下载？',message,'确认删除',()=>post('removeItem',{id:model.state.id,link,confirmed:true}),link);
};
$('keep').onclick=()=>$('confirm').close();
$('confirm').onclose=()=>{if (!$('confirm').open) model.confirm=null;};
$('other').onclick=()=>{
  const confirm=model.confirm;
  if (confirm?.type==='closing') post('exit');
  else if (confirm?.type==='douyin' && confirm.skip) {
    $('confirm').close();confirm.skip();
  }
};
$('accept').onclick=()=>{
  const confirm=model.confirm;
  $('confirm').close();
  if (confirm && (!['remove','cancel'].includes(confirm.type) || confirm.id===model.state.id)) confirm.callback();
};
$('retryFailed').onclick=()=>run('retryFailed',{id:model.state.id});
$('toggle').onclick=()=>{
  const k=model.state.status;
  run(k==='cleanup'?'clean':k==='paused'||k==='failed'?'resume':'pause');
  $('toggle').disabled=true;
};
$('cancel').onclick=()=>{
  const {id}=model.state;
  ask('cancel','取消'+batchName(model.state)+' 的下载？','将清理本批未完成的任务和临时文件。已保存的文件和其他批次会保留。','确认取消',()=>run('cancel',{id,confirmed:true}));
};
$('again').onclick=$('newBatch').onclick=$('backHome').onclick=e=>{
  rememberScroll();
  const restore=model.managerFromSpace && e.currentTarget===$('backHome');
  model.managerFromSpace=false;
  const view=e.currentTarget===$('backHome')?model.managerBack:model.catalog?'results':'compose';
  navigate(view==='results' && !model.catalog?'compose':view);
  if (restore) space.resume();
  else if (!model.fromSpace && searches.backTarget()!=='space') space.reset();
};
$('manager').onclick=$('batchNotice').onclick=$('resultsManager').onclick=e=>{
  const liveRooms=e.currentTarget===$('resultsManager') && model.catalog?.items.some(i=>i.liveID && !i.readOnly);
  if (model.view==='search' || e.currentTarget===$('resultsManager') && !batches.size &&
      !liveUI.state.jobs.size && searches.available && !liveRooms) {
    searches.enter();return;
  }
  if(e.currentTarget!==$('batchNotice') && (liveUI.state.running ||
    (!batches.size && (liveUI.state.jobs.size || liveRooms)))) {
    liveUI.enter();return;
  }
  navigate('transfers');
  selectQueue(model.state.status==='done');
  batches.current?.tile?.scrollIntoView({block:'nearest'});
};
$('activeTab').onclick=()=>selectQueue(false);
$('finishedTab').onclick=()=>selectQueue(true);
$('emptyAction').onclick=()=>{
  if (['done','idle'].includes(model.state.status)) $('newBatch').click();
  else selectQueue(false);
};
$('clearDone').onclick=()=>{
  const s=model.state;
  if (s.status==='done') {run('reset'); return;}
  for (const n of s.finished || []) {
    model.cleared.add(n);
    model.submitted[n-1]=null;
  }
  renderTransfers(s);
};
$('items').onclick=e=>{
  const row=e.target.closest('.transfer');
  if (!row) return;
  const inspect=e.target.closest('.inspectIssue');
  if (inspect) {inspectTask(inspect);return;}
  const menu=e.target.closest('.itemMenu');
  if (menu) {openMenu(menu);return;}
  const retry=e.target.closest('.retryPicture');
  if (retry) {
    const picture=Number(row.querySelector('.imageRetry select').value);
    retry.disabled=true;
    post('resumeItem',{id:model.state.id,link:Number(row.dataset.link),picture});
    return;
  }
  const button=e.target.closest('.itemToggle');
  if (!button) return;
  const paused=['paused','failed'].includes(row.dataset.state);
  button.disabled=true;
  post(paused?'resumeItem':'pauseItem',{id:model.state.id,link:Number(row.dataset.link)});
};
const rangeClicks=new WeakSet();
$('videos').onclick=e=>{
  if (e.target.matches('.pick') && e.shiftKey) rangeClicks.add(e.target);
  const row=e.target.closest('.result');
  if (!row || e.target.closest('input,select,option,.fixedFormat,.rowDetails') || model.pending) return;
  const toggle=e.target.closest('.rowToggle');
  if (toggle) {
    const detail=row.querySelector('.rowDetails');
    detail.hidden=!detail.hidden;
    toggle.setAttribute('aria-expanded',String(!detail.hidden));
    if (!detail.hidden) {
      fillResult(row,model.catalog.items[Number(row.dataset.link)-1]);
      row.scrollIntoView({block:'nearest'});
    }
    return;
  }
  const pick=row.querySelector('.pick');
  if (e.shiftKey && !pick.disabled) rangeClicks.add(pick);
  pick.click();
};
$('videos').onchange=e=>{
  const c=model.catalog, row=e.target.closest('.result');
  if (!c || !row) return;
  c.edited=true;
  const link=Number(row.dataset.link);
  if (row.classList.contains('liveResult')) {
    if (e.target.matches('.pick')) {
      liveUI.state.pick(model.filter,c.items[link-1],e.target.checked,rangeClicks.delete(e.target));
      for(const i of model.filter)if(i.liveID)$('videos').children[i.link-1].querySelector('.pick').checked=liveUI.state.selected.has(liveUI.state.key(i));
      updateSelection(false);
    }
    return;
  }
  if (e.target.matches('.pick')) {
    audioReview=null;
    const rows=c.pickRange(model.filter,link,e.target.checked,rangeClicks.delete(e.target));
    for (const item of rows) $('videos').children[item.link-1].querySelector('.pick').checked=c.selected.has(item.link);
    e.target.checked=c.selected.has(link);
    searches.saveSelection(c);
    updateSelection();
    scheduleAutomatic();
  } else if (e.target.matches('select')) {
    const choice=Number(e.target.value);
    if (!choice) return;
    const choices=e.target.closest('.audioTrack')?c.audioChoices:c.choices;
    choices.set(link,choice);
    searches.saveSelection(c);
    fillResult(row,c.items[link-1]);
    verifyEpisodes();
    schedulePlan();
  }
};
$('all').onchange=()=>{
  audioReview=null;
  model.catalog.edited=true;
  const checked=$('all').checked;
  model.catalog.anchor=0;
  model.catalog.setVisible(model.filter,checked);
  searches.saveSelection(model.catalog);
  liveUI.state.anchor=0;
  liveUI.state.setVisible(model.filter,checked);
  for (const row of model.filter) $('videos').children[row.link-1].querySelector('.pick').checked=
    row.liveID?liveUI.state.selected.has(liveUI.state.key(row)):model.catalog.selected.has(row.link);
  updateSelection();
  scheduleAutomatic();
};
$('filter').oninput=()=>{filterResults(false); $('videos').scrollTop=0;};
function resolveSelection(manual=true) {
  const prefs=selectionOptions();
  const c=model.catalog;
  if (!c || model.pending) return;
  if (manual) c.edited=true;
  audioReview=null;
  clearTimeout(resolutionTimer);
  if (c.phase==='resolving') {
    c.stopAutomatic();
    run('stopResolve',{id:c.id});
    if (prefs.autoResolve && !c.restored) note('已暂停本列表的自动解析，仍可手动解析。',true);
    return;
  }
  if (manual && requestSelectionAccess(c,resolveSelection)) return;
  const request=manual?c.manualResolution(prefs):c.resolution(prefs);
  if (request) run('resolve',request);
}
$('resolve').onclick=()=>resolveSelection();
$('download').onclick=askDestination;
$('edit').onclick=$('revise').onclick=()=>searches.back();
$('links').oninput=()=>{model.draftRevision++;preview();note();};
$('links').onpaste=e=>{
  const el=$('links'), paste=e.clipboardData?.getData('text/plain') || '';
  if (paste.length+el.value.length-(el.selectionEnd-el.selectionStart)>el.maxLength) {
    e.preventDefault(); note('粘贴内容过长，请分批添加链接。');
  }
};
$('clear').onclick=()=>{ $('links').value='';model.draftRevision++;preview();note();$('links').focus(); };
$('paste').onclick=()=>post('clipboard');
function setDouyinAccess(enabled) {
  const changed=enabled!==prefs.douyinAccess;
  saveOption('douyinAccess',enabled);
  if (changed && model.catalog?.restored) accountChanged();
  if (!enabled) {dyTabs.reset();douyin.reset();}
  post('douyinSession',{enabled});
  if (editing()) preview();
}
function withDouyinAccess(action,skip=null) {
  if (prefs.douyinAccess) {action();return;}
  ask('douyin','允许读取抖音网页？',
    'YQ 可读取指定的视频、图文和文案。点击「投稿与合集」后，会在后台逐批读取当前账号可见的列表。登录资料独立保存，可在设置中关闭读取。',
    skip?'允许并检索':'允许',()=>{setDouyinAccess(true);action();});
  if (skip) {
    model.confirm.skip=skip;
    text('other','仅检索其余链接');
    show('other',true);
  }
}
function requestSelectionAccess(c,next) {
  if (!c.restored || prefs.douyinAccess ||
      !c.items.some(item=>item.source==='抖音' && c.selected.has(item.link))) return false;
  // Only a foreground, explicit action may prompt for access to old works.
  withDouyinAccess(()=>{if (canInspect(c)) next();});
  return true;
}
function openDouyin(event) {
  const retry=event.currentTarget===$('openDouyinError') || event.currentTarget===$('openDouyinWarning');
  if (retry) {
    const target=model.catalog?.retryDouyin;
    if (target) withDouyinAccess(()=>dyTabs.open({...target,retry:true}));
    return;
  }
  const current=parse($('links').value).urls?.find(u=>/^https:\/\/(?:www\.douyin\.com\/(?:video|note)|live\.douyin\.com)\//.test(u));
  const id=current?.split('/').pop()||'';
  const kind=current?.includes('/note/')?'note':douyin.roomID(current)?'live':'video';
  withDouyinAccess(()=>dyTabs.open({id:dyTabs.exists?'':id,kind}));
}
$('homeDouyin').onclick=$('openDouyin').onclick=$('openDouyinWarning').onclick=$('openDouyinError').onclick=openDouyin;
$('douyinAccess').onchange=e=>setDouyinAccess(e.target.checked);
function searchLinks(urls,initialText) {
  const draftRevision=initialText===undefined?undefined:++model.draftRevision;
  searches.add({urls},{initialText,draftRevision});
}
function replayHistory(row,reuseSpec) {
  if (row.type==='live') {liveUI.search(row.platform,row.number);return;}
  const open=()=>{
    const extras=VideoBatch.replayFields(row,reuseSpec);
    const replay={record:row.record,reuseSpec:reuseSpec && row.type!=='note',mode:['video','note'].includes(row.type)?'':row.type,extras};
    searches.add({record:replay.record,reuseSpec:replay.reuseSpec},{replay});
  };
  if (row.platform==='抖音') withDouyinAccess(open);
  else open();
}
function openSpaceWorks(urls) {
  if (!space.visible || model.pending || !urls.length || model.biliAccess!=='login') return;
  searches.add({urls,fromSpace:true});
}
$('start').onclick=()=>{
  const p=preview(true);
  if (p.error) {$('links').focus();return;}
  if (p.warning) note(p.warning+'正在检索其他有效输入。');
  const other=p.urls.filter(url=>!url.startsWith('https://www.douyin.com/'));
  const value=$('links').value;
  if (other.length===p.urls.length) {searchLinks(p.urls,value);return;}
  withDouyinAccess(()=>searchLinks(p.urls,value),other.length?()=>searchLinks(other,value):null);
};
document.addEventListener('dragover',e=>{
  e.preventDefault();
  const ok=editing() && !model.pending && !model.confirm && !$('updateDialog').open;
  if (ok) $('editor').classList.add('drag');
  e.dataTransfer.dropEffect=ok?'copy':'none';
});
document.addEventListener('dragleave',e=>{if (!e.relatedTarget) $('editor').classList.remove('drag');});
document.addEventListener('drop',e=>{
  e.preventDefault();
  $('editor').classList.remove('drag');
  if (!editing() || model.pending || model.confirm || $('updateDialog').open) return;
  const input=droppedLinks(e.dataTransfer);
  const files=e.dataTransfer.files;
  if (input) addText(input);
  else if (files.length>1) note('每次请拖入一个文件。');
  else if (files.length===1) readFile(files[0]);
  else note('请拖入网页链接或 TXT 文本文件。');
});
$('reconnect').onclick=()=>{
  $('reconnect').disabled=true;
  text('setupTitle','正在连接下载引擎');text('setupMessage','');
  post('reconnect');
};
$('offlineAbout').onclick=()=>side(true,$('offlineAbout'));
for (const id of ['resultsFolder','directory']) $(id).onclick=()=>post('open');
$('openBatch').onclick=()=>{if (batches.current) post('open',{id:batches.selected});};
$('settings').onclick=$('toolbarSettings').onclick=e=>side(true,e.currentTarget);
$('account').onclick=e=>{
  if (model.biliAccess==='login') space.open(e.currentTarget);
  else if (model.biliAccess!=='checking') startLogin(e.currentTarget);
};
$('closeSide').onclick=()=>side(false);
for (const tab of settingsTabs) $(tab+'Tab').onclick=e=>tab==='diagnostic'?diagnostics.open(e.currentTarget):settingsTab(tab);
$('dismiss').onclick=()=>note();
$('biliSession').onchange=e=>{
  saveOption('biliSession',e.target.checked);
  syncBiliSession();
  accountChanged();
};
$('biliLogin').onclick=e=>startLogin(e.currentTarget);
$('qrRetry').onclick=()=>startLogin(model.login.anchor);
$('backLogin').onclick=()=>stopLogin();
$('spaceLogout').onclick=$('biliLogout').onclick=()=>ask('logout','退出 bilibili 登录？',
  '将清除本桌面版保留的 bilibili 登录状态。浏览器中的账号不受影响。','退出登录',()=>{
    model.loggingOut=true;
    $('biliSession').disabled=$('biliLogout').disabled=$('spaceLogout').disabled=true;
    post('biliLogout',{confirmed:true});
  });
document.addEventListener('pointerdown',e=>{
  if (model.menu && !$('menu').contains(e.target) && !model.menu.contains(e.target)) closeMenu();
});
document.addEventListener('keydown',e=>{
  if (dyTabs.active) return;
  // Esc belongs to the open WebView picker, not the page below it.
  if (document.querySelector('dialog[open]') || e.isComposing || e.target.matches?.('option') ||
      CSS.supports('selector(select:open)') && document.querySelector('select:open')) return;
  if (space.visible) {space.keydown(e);return;}
  if (localDownloads.keydown(e)) return;
  if (model.login) {
    if (e.key==='Escape') {e.preventDefault();stopLogin();}
    return;
  }
  if (model.menu) {
    if (e.key==='Escape' || e.key==='Tab') {e.preventDefault();closeMenu(true);}
    else if (['ArrowUp','ArrowDown','Home','End'].includes(e.key)) {
      e.preventDefault();
      const choices=[...$('menu').querySelectorAll('button:not([hidden])')], n=choices.length;
      const i=choices.indexOf(document.activeElement)+(e.key==='ArrowDown'?1:-1);
      choices[e.key==='Home'?0:e.key==='End'?n-1:(i+n)%n].focus();
    }
    return;
  }
  if (e.key==='Escape') {
    if (e.target===$('filter') && $('filter').value) {
      $('filter').value='';$('filter').oninput();e.preventDefault();return;
    }
    if (model.side) side(false);
    else if (model.view==='results'||model.view==='search') $('edit').click();
    else if (model.view==='transfers') $('backHome').click();
  }
  if (e.ctrlKey && e.key==='Enter' && editing()) {
    e.preventDefault();$('start').click();
  }
  if (e.ctrlKey && e.key.toLowerCase()==='f' && !$('filterBox').hidden) {
    e.preventDefault();$('filter').focus();$('filter').select();
  }
  if (e.ctrlKey && e.key===',') {
    e.preventDefault();
    if (model.side) side(false);
    else if (model.view==='transfers') {
      if (!model.pending) side(true,$('pageTitle'));
    } else $(editing()?'settings':'toolbarSettings').click();
  }
});
$('queue').addEventListener('scroll',()=>closeMenu(),{passive:true});
window.addEventListener('resize',()=>{closeMenu();closeDestinationList();fitLinks();});
light.addEventListener('change',syncTheme);
try {
  // Honor a legacy opt-out even if the rest of the saved settings is damaged.
  let saved;
  try {saved=JSON.parse(localStorage.getItem('preferences'));} catch {}
  if (Array.isArray(saved?.profiles)) legacyProfiles=saved.profiles;
  const disabled=(localStorage.getItem(offKey)||'').split(',');
  prefs=preferences(saved,localStorage.getItem('autoUpdate'));
  for (const key of optOutKeys) {
    if (!disabled.includes(key)) continue;
    prefs[key]=false;
    pendingOff.add(key);
  }
  settingsPending=pendingOff.size>0;
} catch {}
const localDownloads=initLocalHistory();
const liveUI=initLiveRecordings();
const dyTabs=initDouyinTabs();
const douyin=initDouyin();
const space=initBiliSpace({openWorks:openSpaceWorks,openManager(recordings){
  if (model.pending || model.loggingOut) return;
  model.managerFromSpace=true;
  space.suspend();
  if (recordings) liveUI.enter();
  else $('manager').click();
}});
const searches=initSearches();
showPreferences();
showStorageWarning();
const diagnostics=initDiagnostics();
const settings=initSettings();
initBandwidth();
const receiveUninstall=initUninstall();
initUpdates();
bridge.addEventListener('message',e=>receive(e.data));
post('ready',{closeAction:prefs.closeAction});
post('playerInfo');
post('douyinSession',{enabled:prefs.douyinAccess});
syncBiliSession();
syncTheme();
