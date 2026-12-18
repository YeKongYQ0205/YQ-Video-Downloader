'use strict';

const $=id=>document.getElementById(id);
const show=(id,on)=>{$(id).hidden=!on;};
const text=(id,value)=>{$(id).textContent=value ?? '';};
const {Catalog,preferences,parse,droppedLinks,shortcutUrl,size,time,formatSize,describe,qualityLabel,formatMenus,canSelect}=VideoBatch;
const bridge=window.chrome.webview;
const labels={
  preparing:'正在准备',downloading:'正在下载',merging:'正在处理文件',retrying:'正在重试',
  queued:'排队中',paused:'已暂停',failed:'下载未完成',pausing:'正在暂停',cancelling:'正在取消',
  cleanup:'等待清理',done:'下载已完成'
};
const light=matchMedia('(prefers-color-scheme: light)');
const batches=new VideoBatch.Batches();
const folderShortcuts=['homeFolder','openFolder','resultsFolder'];
const model={
  home:{status:'connecting'},catalog:null,previews:[],biliAccess:'public',
  get state(){return batches.current?.state||this.home;},
  get submitted(){return batches.current?.previews||[];},
  get cleared(){return batches.current?.cleared||new Set();},
  get finished(){return batches.current?.finished??this.emptyFinished;},
  set finished(value){if(batches.current)batches.current.finished=value;else this.emptyFinished=value;},
  screen:'setup',view:'setup',pending:'',side:false,returnTo:null,emptyFinished:false,
  pendingID:'',douyinDraft:null,reveal:0,login:null,loggingOut:false,filter:[],menu:null,confirm:null
};
let prefs=preferences(), noteTimer, receiptKey='';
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
  const theme=model.side?document.querySelector('input[name=theme]:checked')?.value||prefs.theme:prefs.theme;
  const dark=theme==='system' ? !light.matches : theme==='dark';
  document.documentElement.dataset.theme=dark?'dark':'light';
  post('theme',{dark});
}
function showPreferences() {
  const summary=VideoBatch.outputLabel(prefs,true);
  const quality=prefs.quality==='best'?'最高画质':prefs.quality+'p';
  const withExtras=prefs.cover || prefs.subtitles.length;
  const mode=prefs.mode==='audio'?'仅音频':prefs.mode==='extras'?'仅附件':'视频';
  const bundle=prefs.mode==='audio'?'音频＋附件':'视频＋附件';
  text('outputLabel',withExtras && prefs.mode!=='extras'?bundle:mode);
  if (!model.side) text('outputSummary',prefs.mode?summary:summary+' · '+quality);
  $('outputOptions').classList.toggle('custom',!!(prefs.mode || prefs.codec || prefs.quality!=='best' || prefs.audioQuality!=='best' || withExtras));
  $('outputOptions').title=$('outputSettings').title=(prefs.mode?'':quality+' · ')+VideoBatch.outputLabel(prefs);
  for (const id of ['outputOptions','outputSettings']) $(id).setAttribute('aria-label','下载内容，'+$(id).title);
  $('biliSession').checked=prefs.biliSession;
  $('douyinAccess').checked=prefs.douyinAccess;
  text('douyinStatus',prefs.douyinAccess?'已允许读取作品':'网页读取已关闭');
  $('douyinStatus').classList.toggle('active',prefs.douyinAccess);
}
function showBiliSession(access) {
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
  text('accountLabel',signedIn?'bilibili 已登录':access==='checking'?'确认登录中':'登录 bilibili');
  $('account').classList.toggle('active',signedIn);
  $('account').title=signedIn?'bilibili 账号设置':'扫码登录 bilibili';
  $('account').setAttribute('aria-controls',signedIn?'side':'login');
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
  model.catalog.sessionChanged=true;
  updateSelection();
}
function saveOption(key,value) {
  saveOptions({[key]:value});
}
function persistOptions(value) {
  try {localStorage.setItem('preferences',JSON.stringify(value));return true;}
  catch {note('设置保存失败，请检查本地存储后重试。');return false;}
}
function commitOptions(value) {
  const previous=prefs;
  prefs=value;
  showPreferences();
  if (prefs.theme!==previous.theme) syncTheme();
  if (prefs.closeAction!==previous.closeAction) post('closeAction',{value:prefs.closeAction});
  if (prefs.concurrency!==previous.concurrency) post('limit',{concurrency:prefs.concurrency});
  if (prefs.autoUpdate!==previous.autoUpdate) $('autoUpdate').checked=prefs.autoUpdate;
  if (model.catalog && (prefs.autoResolve!==previous.autoResolve || prefs.resolveScope!==previous.resolveScope))
    model.catalog.resetAutomatic();
  if (model.catalog && (prefs.mode!==previous.mode || prefs.quality!==previous.quality || prefs.codec!==previous.codec ||
      prefs.audioQuality!==previous.audioQuality || prefs.cover!==previous.cover ||
      prefs.subtitles.join()!==previous.subtitles.join())) refreshResults();
}
function saveOptions(changes,strict=false) {
  const value=preferences({...prefs,...changes});
  const saved=persistOptions(value);
  if (!saved && strict) return false;
  commitOptions(value);
  if (!saved) note('无法保存设置，本次打开期间仍然有效。');
  return saved;
}
// Engine status and the visible page can differ while the user prepares the next batch.
function paintPage() {
  const page=model.login?'login':model.side?'settings':model.view;
  const home=page==='compose', results=page==='results', manager=page==='transfers';
  document.body.dataset.page=page;
  $('toolbar').classList.toggle('homeBar',home || page==='setup');
  show('edit',results);
  show('backHome',manager);
  const backTo=model.catalog?'返回检索':'返回首页';
  $('backHome').title=backTo+' (Esc)';
  $('backHome').setAttribute('aria-label',backTo);
  show('resultsManager',results && batches.size>0);
  show('openFolder',manager);
  const createLabel=model.catalog?'返回检索':'新建下载';
  for (const id of ['again','newBatch']) {
    $(id).title=createLabel;
    $(id).querySelector('span').textContent=createLabel;
  }
  show('backLogin',model.login);
  show('closeSide',page==='settings');
  show('pageTitle',!home && page!=='setup');
  text('pageTitle',model.login?'登录 bilibili':model.side?'设置':results?'检索结果':'下载管理');
  show('resultCount',results);
  show('filterBox',results && model.catalog?.phase!=='searching' && model.catalog?.items.length);
  show('account',home||results);
  show('toolbarSettings',results);
  show('tray',page==='login');
  show('main',!model.side&&!model.login);
  show('side',page==='settings');
  show('login',model.login);
  show('statusBar',!model.login);
  show('resultsFolder',results);
  for (const id of ['setup','compose','results','transfers']) show(id,model.view===id);
  if (home) preview();
  if (results) revealEpisode();
  else audioReview=null;
  scheduleAutomatic();
  schedulePlan();
}
const settingsTabs=['download','media','account','douyin','general','about'];
function settingsTab(tab) {
  for (const id of settingsTabs) {
    $(id+'Tab').setAttribute('aria-pressed',String(id===tab));
    show(id+'Options',id===tab);
  }
  $(tab+'Options').scrollTop=0;
  if (tab==='media') document.querySelector('.mediaScroll').scrollTop=0;
  settings.refreshActions();
}
function side(open,anchor) {
  if (model.login || open && model.screen==='setup' && anchor!==$('offlineAbout') || $('side').inert) return;
  if (!open && settings.dirty) return settings.guard(()=>side(false));
  closeMenu();
  model.side=open;
  displayFolder();
  if (open) {
    note();
    const output=anchor===$('outputOptions');
    model.returnTo=!output && document.activeElement?.matches('input,textarea,select') ? document.activeElement : anchor;
    settings.load();
    text('applyOutput',output?'保存并返回':'保存设置');
  }
  paintPage();
  if (open) {
    settingsTab(anchor===$('offlineAbout')?'about':anchor===$('outputOptions')?'media':anchor===$('account')?'account':'download');
    $('pageTitle').focus();
  } else {
    model.returnTo?.focus({preventScroll:true});
    model.returnTo=null;
  }
}
function navigate(view) {
  stopLogin(false);
  closeMenu();
  note();
  model.returnTo=null;
  model.screen=model.view=view;
  // A reconnect or restored batch can change the underlying page while the
  // user is still editing. Only an explicit exit may abandon that draft.
  if (model.side && settings.dirty) {
    paintPage();
    displayFolder();
    settings.update();
    return;
  }
  model.side=false;
  paintPage();
  displayFolder();
  if (view==='compose') $('links').focus({preventScroll:true});
  if (view==='results'||view==='transfers') $('pageTitle').focus();
}
function lockControls(refreshPlan=true) {
  const s=model.state;
  const locked=!!model.pending;
  const choosing=['choose','chooseBatch','defaultFolder','applyFolder'].includes(model.pending);
  for (const id of ['paste','links','clear','edit','revise','stopSearch','again','manager','backHome','clearDone','batchNotice','homeDouyin','newBatch','resultsManager']) $(id).disabled=locked;
  $('start').disabled=locked;
  $('start').title='开始检索 (Ctrl+Enter)';
  $('choose').disabled=$('defaultFolder').disabled=locked;
  for (const id of folderShortcuts) $(id).disabled=!model.home.folder || choosing;
  $('directory').disabled=!model.home.folder || choosing || !!settings.folder;
  $('openBatch').disabled=!s.folder || choosing;
  $('batchSelect').disabled=locked;
  $('queuePages').inert=locked;
  $('retryFailed').disabled=locked;
  $('videos').inert=model.pending==='startSelected';
  $('filter').disabled=model.pending==='startSelected';
  $('outputSettings').disabled=$('outputOptions').disabled=locked;
  for (const job of batches.jobs.values()) if (job.tile) job.tile.disabled=locked;
  $('toggle').disabled=$('cancel').disabled=locked||['pausing','cancelling'].includes(s.status);
  $('settings').disabled=$('toolbarSettings').disabled=$('account').disabled=model.screen==='setup'||locked;
  $('tray').disabled=$('closeSide').disabled=choosing;
  $('side').inert=choosing;
  if (model.catalog) updateSelection(refreshPlan);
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
  const s=model.home, draft=model.side && settings.folder, path=draft?.folder||s.folder||'', visible=visibleFolder()||'';
  text('path',shortPath(path));
  text('footText',shortPath(visible));
  $('footText').title=visible;
  $('directory').title=path||'打开保存位置';
  $('directory').setAttribute('aria-label','打开保存位置 '+path);
  for (const id of folderShortcuts) $(id).title=s.folder?'打开文件夹\n'+s.folder:'打开保存位置';
  $('openBatch').title=model.state.folder||'打开本批文件夹';
  show('locked',batches.size>0);
  show('choose',s.canChoose);
  show('defaultFolder',s.canChoose && (draft?draft.custom:s.custom));
  $('directory').disabled=!s.folder || !!draft || $('side').inert;
  text('folderHint',draft?'保存设置后，新批次将使用此位置':'每批创建独立文件夹');
}
function screen(name) {
  const online=name!=='setup';
  $('connection').className=online?'ok':'off';
  text('connection',online?'下载引擎已就绪':'未连接');
  if (model.view!==name) navigate(name);
  else displayFolder();
  lockControls();
}
function editing() {
  return model.view==='compose' && !model.side && !model.login;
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
  const value=$('links').value.trim(), parsed=parse(value);
  const invalid=!!parsed.error && (!!value || submitting);
  const guest=parsed.hasBili && ['public','guest'].includes(model.biliAccess);
  const extra=parsed.hasDouyin ? prefs.douyinAccess?'含抖音作品':'首次检索需允许读取抖音视频' :
    guest?'bilibili 游客画质，可在右上角登录':'';
  const hint=[parsed.hint || '每次最多 50 个链接，自动去重',extra].filter(Boolean).join(' · ');
  text('hint',invalid?parsed.error:hint);
  $('hint').classList.toggle('invalid',invalid);
  $('links').setAttribute('aria-invalid',String(invalid));
  show('clear',$('links').value.length>0);
  fitLinks();
  return parsed;
}
function addText(input) {
  if (!editing() || model.pending) return;
  const incoming=parse(input);
  if (incoming.error) { note(incoming.error); return; }
  const old=$('links').value.trim();
  const next=[old,incoming.urls.join('\n')].filter(Boolean).join('\n');
  const result=parse(next);
  if (result.error) {note(result.error);return;}
  note();
  $('links').value=result.urls.join('\n');
  $('links').focus();
  preview();
  $('links').scrollTop=$('links').scrollHeight;
  const duplicates=result.duplicates+incoming.duplicates;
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
  const dur=item.duration||'';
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
  const cover=info?.thumbnail || (info && c.items.find(item=>item.thumbnail)?.thumbnail);
  const source=c?.commonSource;
  const site=/^(?:(?:www|m)\.)?bilibili\.com$/.test(source)?'bilibili':source;
  text('indexHeading',parts?'分 P':season?'集数':'序号');
  text('titleHeading',parts?'分段标题':season?'分集标题':'视频标题');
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
function resultDetails(row,item,option,audio,reason) {
  const panel=row.querySelector('.rowDetails');
  if (panel.hidden) return;
  const fields=[['标题',item.title],['来源',item.source]];
  if (reason) fields.push(['说明',reason]);
  else if (item.status==='pending') fields.push(['状态',row.dataset.state==='resolving'?'解析中':'待解析']);
  if (item.status==='resolved' && !reason) {
    if (!prefs.mode) {
      fields.push(['格式',option.ext||item.format],['分辨率',option.width && option.height?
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
function fillResult(row,item) {
  const c=model.catalog, link=item.link;
  const title=fillVideo(row,item,!c.collection), caption=c.rowLabel(item);
  row.querySelector('.title').textContent=caption.title;
  row.querySelector('.index').textContent=caption.index;
  const status=item.status==='pending' && c.phase==='resolving' && c.resolving.has(link)?'resolving':item.status;
  const label=({pending:'待解析',error:'解析失败',resolving:'解析中',preview:'仅可试看',protected:'受保护'})[status] || '';
  row.dataset.state=status;
  const checkbox=row.querySelector('.pick');
  checkbox.disabled=!canSelect(item);
  checkbox.setAttribute('aria-label',`选择视频 ${link}，${title}`+(checkbox.disabled?'，'+label:''));
  checkbox.checked=!checkbox.disabled && c.selected.has(link);
  const toggle=row.querySelector('.rowToggle');
  row.querySelector('.rowDetails').id='resultDetails'+link;
  toggle.setAttribute('aria-controls','resultDetails'+link);
  toggle.setAttribute('aria-label','视频 '+link+' 的详情，'+title);
  const fileSize=row.querySelector('.fileSize');
  const video=!prefs.mode && status==='resolved';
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
  if (prefs.mode && (status==='resolved'||status==='pending')) {
    const sound=prefs.mode==='audio';
    quality=sound?'M4A':[prefs.cover?'封面':'',prefs.subtitles.length?'字幕':''].filter(Boolean).join('、');
    tip=VideoBatch.outputLabel(prefs);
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
  const showFrame=status==='resolved' && !mismatch && prefs.mode!=='extras';
  fillPicker(row.querySelector('.audioTrack'),'视频 '+link+' 的音轨',audio,tracks,track,audio,showFrame);
  fileSize.textContent=bytes;
  fileSize.title=tip;
  const meta=row.querySelector('.meta');
  const series=!c.collection && item.series && !title.includes(item.series)?item.series:'';
  meta.title=meta.textContent=[series,c.commonSource===item.source?'':item.source].filter(Boolean).join(' · ');
  fillPicker(row.querySelector('.quality'),'视频 '+link+' 的画质',quality,qualities,picked,tip,showFrame);
  fillPicker(row.querySelector('.encoding'),'视频 '+link+' 的编码',codec,variants,picked,tip,showFrame || mismatch && !known);
  toggle.title=reason||'查看详情';
  resultDetails(row,item,option,audio,reason);
}
function updateSelection(refreshPlan=true) {
  const c=model.catalog;
  if (!c) return;
  const busy=c.phase==='resolving', locked=!!model.pending;
  const n=c.selected.size, total=c.items.length, shown=model.filter.length;
  const summary=c.biliSummary();
  const available=total-summary.previews-summary.protectedCount;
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
  $('selectedCount').title=`已选 ${n} 个视频，可选 ${available} 个`+hiddenHint;
  $('download').disabled=!n || busy || locked;
  $('download').title=n?`下载选中的 ${n} 项`+hiddenHint+' · '+VideoBatch.outputLabel(prefs):'请先勾选视频';
  $('resolve').disabled=locked || (!busy && !n);
  show('resolveAll',!busy && n<available);
  $('resolveAll').disabled=locked;
  $('resolveAll').title='解析全部 '+available+' 个可选视频，保留当前勾选和筛选';
  const repeat=c.phase==='resolved' && c.items.some(item=>c.selected.has(item.link) && item.status!=='pending');
  button($('resolve'),busy?'停止解析':n?(repeat?'重新解析 ':'解析已选 ')+n+' 项':'解析已选',busy?'close':'scan');
  $('resolve').title=busy?'停止并保留已解析的信息':n?`仅解析选中的 ${n} 个视频`+hiddenHint:'请先勾选视频';
  const failed=c.phase==='resolved'?c.items.filter(item=>item.status==='error').length:0;
  if (refreshPlan) schedulePlan();
  const unit=c.collection?.kind==='season'?'集':c.collection?.kind==='parts'?'个分 P':'个视频';
  const activity=audioReview===c?'确认音轨':c.autoRunning?'自动解析':'解析中';
  text('resultCount',c.phase==='searching'?'':busy?`${activity} ${c.completed} / ${c.total}`:
    failed?`共 ${total} 个，${failed} 个解析失败`:shown!==total?`显示 ${shown} / ${total}`:`共 ${total} ${unit}`);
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
  const c=model.catalog;
  if (!c) return;
  const searching=c.phase==='searching', ready=!searching&&c.items.length>0;
  show('searching',searching);
  show('empty',!searching&&!ready);
  show('filterBox',ready&&model.view==='results'&&!model.side&&!model.login);
  show('columns',ready);
  show('selection',ready);
  show('searchWarning',ready&&c.warning);
  show('openDouyinError',!searching && !ready && /抖音网页/.test(c.warning||''));
  if (!ready) {
    show('videos',false);
    show('noMatches',false);
    if (searching) {
      text('searchStatus',c.total>1?`正在检索链接 ${c.completed} / ${c.total}`:'正在检索视频');
      if (c.completed>0) $('searchProgress').value=c.completed/c.total;
      else $('searchProgress').removeAttribute('value');
    } else text('emptyText',c.warning || '请检查链接后重试。');
    updateSelection();
    return;
  }
  text('searchWarning',c.warning);
  const list=$('videos');
  const firstRender=list.dataset.id!==c.id;
  // Keep the columns steady during re-analysis. On the first search there
  // are no tracks to compare until the source supplies a resolved item.
  const pending=!prefs.mode && !c.items.some(item=>item.status==='resolved' || item.size) &&
    (firstRender || c.phase!=='resolving' || $('results').dataset.mode==='pending');
  $('results').dataset.mode=pending?'pending':prefs.mode;
  text('formatHeading',pending?'状态':prefs.mode==='audio'?'音频':prefs.mode==='extras'?'附件':'画质');
  if (firstRender) {
    showCollection(c);
    list.dataset.id=c.id;
    list.replaceChildren(...c.items.map(item=>video('resultRow',item.link)));
    changed=null;
  }
  for (const item of changed||c.items) fillResult(list.children[item.link-1],item);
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
  if (!model.reveal || model.side || model.login || model.view!=='results') return;
  $('videos').children[model.reveal-1]?.scrollIntoView({block:'center'});
  model.reveal=0;
}
function catalogEvent(s) {
  if (destination && (s.id!==destination.catalog.id || s.phase==='closed')) closeDestination();
  if (s.phase==='closed') {
    audioReview=null;
    model.catalog=null;model.filter=[];model.reveal=0;
    showCollection(null);
    delete $('videos').dataset.id;
    $('videos').replaceChildren();
    screen('compose');
    if (model.douyinDraft) {
      const draft=model.douyinDraft;model.douyinDraft=null;
      addText(draft);
    }
    return;
  }
  const first=model.catalog?.id!==s.id;
  if (first) {
    $('filter').value='';
    $('videos').scrollTop=0;
    model.catalog=new Catalog(s.id);
    model.reveal=0;
    model.filter=[];
  }
  const resolving=model.catalog.phase==='resolving';
  model.catalog.update(s);
  if (first || model.view==='results') screen('results');
  else lockControls();
  refreshResults(resolving && s.items ? s.items : null);
  if (model.side) settings.update();
  if (s.phase==='resolved' && audioReview===model.catalog) {
    audioReview=null;
    if (canInspect(model.catalog)) openDestination();
  }
  if (s.phase==='results' || s.phase==='resolved') scheduleAutomatic();
}

function canInspect(c) {
  return c && model.catalog===c && ['results','resolved'].includes(c.phase) && model.view==='results' &&
    !model.pending && !model.side && !model.login && !destination && !document.querySelector('dialog[open]');
}
// Wait for streamed rows and rapid checkbox clicks to settle. An old timer
// must never inspect rows in a new catalog or act behind a modal.
function scheduleAutomatic() {
  clearTimeout(resolutionTimer);
  const c=model.catalog;
  if (!prefs.autoResolve || !canInspect(c) || c.autoPaused || c.sessionChanged) return;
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
function selectionContent(c) {
  const custom=prefs.mode==='extras'?0:[...c.selected].filter(n=>{
    if (!prefs.mode && c.choices.has(n)) return true;
    const item=c.items[n-1];
    return c.audioChoices.has(n) && c.audioChoice(item,c.choice(item,prefs.quality,prefs.codec),prefs.mode,prefs.audioQuality);
  }).length;
  return VideoBatch.outputLabel(prefs)+(custom?'（'+custom+' 项按手选规格保存）':'');
}
function paintDestination() {
  const busy=!!model.pending, submitting=model.pending==='startSelected';
  const path=destination.folder, picked=destination.index!==0;
  text('destinationPath',path||'请选择文件夹');
  $('destinationPath').title=path||'';
  show('useDefaultFolder',picked);
  text('destinationSpace',review?.tempFolder || review?.allSkipped?VideoBatch.describePlan(review).destination:
    model.home.canPlan && !review?'正在检查剩余空间…':'暂时无法获取剩余空间');
  const warning=destination.warning || review?.block || review?.warning || '';
  text('destinationWarning',warning);
  show('destinationWarning',warning);
  if (review) destination.saved=review.duplicates?.length||0;
  show('batchRepeat',destination.saved>0);
  text('batchPolicyLabel','已保存 '+destination.saved+' 项 · 本批处理方式');
  $('batchPolicy').disabled=busy;
  show('destinationExample',!!review?.example);
  text('destinationExample',review?.example?'首项命名　'+review.example:'');
  $('closeDestination').disabled=$('cancelDestination').disabled=$('useDefaultFolder').disabled=busy;
  destinationSelect.disabled=busy;
  $('browseDestination').disabled=$('rememberFolder').disabled=busy || !model.home.canChooseBatch;
  $('confirmDestination').disabled=busy || !path;
  $('confirmDestination').querySelector('span').textContent=submitting?'正在确认…':review?.allSkipped?'全部跳过':
    review?.skipped?.length?'下载其余 '+(destination.catalog.selected.size-review.skipped.length)+' 项':'开始下载';
  if (!destinationList.hidden) positionDestinationList();
}
function askDestination() {
  const c=model.catalog;
  if (!canInspect(c)) return;
  // Only an explicit Download click continues on to the destination dialog.
  // A bitrate preference needs real tracks. Preserve every resolved row.
  const req=c.audioResolution(prefs);
  if (req) {
    audioReview=c;
    run('resolve',req);
    return;
  }
  openDestination();
}
function openDestination() {
  const c=model.catalog;
  if (model.pending || destination || !c?.selected.size || !['results','resolved'].includes(c.phase)) return;
  note();
  destination={catalog:c,index:0,warning:'',policy:prefs.repeatPolicy||'ask',saved:review?.duplicates?.length||0,
    options:VideoBatch.destinationOptions(model.home.folder,model.home.recentFolders),
    get folder(){return this.options[this.index].folder;}};
  $('batchPolicy').value=destination.policy;
  $('rememberFolder').checked=false;
  const unknown=prefs.mode!=='extras' && prefs.audioQuality!=='best'?
    c.items.filter(i=>c.selected.has(i.link) && i.status==='error').length:0;
  text('destinationSummary','已选 '+c.selected.size+' 项 · '+selectionContent(c)+
    (unknown?'。'+unknown+' 项未能确认音轨，将尝试使用来源默认音轨。':''));
  paintDestination();
  $('destinationDialog').showModal();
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
  // A background batch refresh must not dismiss an open confirmation or
  // replace the duplicate list. Directory changes request an explicit check.
  if (model.pending==='startSelected' || model.pending==='chooseBatch' || (destination && !immediate)) return;
  clearPlan();
  const c=model.catalog;
  if (!model.home.canPlan || model.side || model.login || model.view!=='results' || model.pending ||
      !c?.selected.size || !['results','resolved'].includes(c.phase)) return;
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
  if (model.pending || !destination || destination.catalog!==model.catalog) return;
  if (repeat ? !review?.confirm || !$('repeatDialog').open : !$('destinationDialog').open) return;
  if (prefs.naming && !model.home.canPlan) {
    destination.warning='请使用配套的下载引擎，再尝试自定义命名。';
    return paintDestination();
  }
  const batch=model.catalog.submission(prefs,{repeat,duplicates:review?.duplicates,revision:review?.revision,
    skip:repeat==='partial'?repeatChoices().skip:undefined,
    ...destinationRequest(),rememberFolder:$('rememberFolder').checked});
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
    prefs.cover||prefs.subtitles.length?'封面和字幕大小以实际保存的文件为准。':'',
    prefs.mode==='audio'?'混合音视频需要先下载再提取音频，可能占用更多临时空间。':'',
    '估算考虑并发、合并和运行中批次的已知用量。下载时实际占用可能变化。'].filter(Boolean).join('\n'));
  if (!submitted) return;
  if (p.confirm && p.duplicates?.length) showDuplicates(p,c);
  else if (p.block) $('spaceDialog').showModal();
}
function repeatChoices() {
  const skip=[];
  let pending=0;
  for (const el of $('repeatList').querySelectorAll('select')) {
    if (el.value==='skip') skip.push(Number(el.dataset.link));
    else if (!el.value) pending++;
  }
  return {skip,pending};
}
function repeatSummary() {
  const {skip,pending}=repeatChoices(), count=model.catalog.selected.size-skip.length;
  if (pending) return '还有 '+pending+' 项待确认。另存会保留原文件。';
  if (!count) return '本批全部跳过，保留当前列表和原文件。';
  return (skip.length?'跳过 '+skip.length+' 项，':'')+'共下载 '+count+' 项，保留原文件。';
}
function refreshRepeat() {
  const {skip,pending}=repeatChoices();
  const ticket=++planTicket;
  clearTimeout(planTimer);
  $('applyRepeat').disabled=!!pending;
  text('applyRepeat',skip.length===model.catalog.selected.size?'确认跳过':'按选择下载');
  text('repeatHelp',repeatSummary());
  if (pending || !review?.revision || skip.length===model.catalog.selected.size) return;
  planTimer=setTimeout(()=>{
    if (ticket!==planTicket || !$('repeatDialog').open || !destination) return;
    const batch=model.catalog.submission(prefs,{...destinationRequest(),action:'plan',repeat:'partial',
      duplicates:review.duplicates,revision:review.revision,skip});
    if (batch) post('plan',{...batch.request,ticket});
  },120);
}
function showDuplicates(p,c) {
  if ($('destinationDialog').open) $('destinationDialog').close();
  const saved=p.duplicates.length, matches=new Map((p.matches||[]).map(m=>[m.link,m]));
  const spec=(height,codec)=>[height?height+'P':'',codec].filter(Boolean).join(' ')||'规格未知';
  text('repeatTitle',saved+' 项已保存');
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
    detail.textContent=[comparison,prefs.mode?VideoBatch.outputLabel(prefs,true):difference].filter(Boolean).join(' · ');
    info.append(title,detail);
    const choose=document.createElement('select');
    choose.setAttribute('aria-label',label+' 的处理方式');
    choose.dataset.link=n;
    choose.append(new Option('待确认',''),new Option('跳过','skip'),new Option('另存一份','copy'));
    if (destination.policy==='match' && m.status==='same') choose.value='skip';
    choose.onchange=refreshRepeat;
    li.append(info,choose);
    return li;
  }));
  text('skipSaved',c.selected.size===saved?'全部跳过':'跳过已保存项');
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

function transferItem(item) {
  const preview=model.submitted[item.link-1];
  const data={...preview,...item};
  if (preview?.title && !item.size && !item.format) data.title=preview.title;
  if (model.state.mode) data.format=VideoBatch.outputLabel(model.state,true);
  return data;
}
function updateItem(row,item,stopping) {
  const title=fillVideo(row,item);
  row.dataset.state=item.status;
  const toggle=row.querySelector('.itemToggle'), more=row.querySelector('.itemMenu');
  const paused=['paused','failed'].includes(item.status);
  const label=paused?(item.status==='failed'?'重试':'恢复'):'暂停';
  button(toggle,label,paused?'play':'pause');
  toggle.disabled=stopping || item.status==='pausing';
  more.disabled=stopping;
  more.setAttribute('aria-label',`下载项 ${item.link} 更多操作`);
  toggle.setAttribute('aria-label',`${label}下载项 ${item.link}`);
  const progress=row.querySelector('progress');
  const known=item.size>0 && (item.status==='downloading'||paused);
  const pct=known?Math.min(99,Math.floor((item.bytes||0)*100/item.size)):0;
  if (known || paused || item.status==='queued') progress.value=pct;
  else progress.removeAttribute('value');
  progress.setAttribute('aria-label',`下载项 ${item.link} 当前分段传输进度`);
  const current=labels[item.status]||'正在准备';
  row.querySelector('.percent').textContent=known?pct+'%':current;
  const stats=[String(item.link).padStart(2,'0'),known?current:'',item.format==='MP4'?'':item.format,
    known?size(item.bytes)+' / '+size(item.size):item.bytes?size(item.bytes):'',
    item.speed&&!paused?size(item.speed)+'/s':'',item.eta&&!paused?'剩余 '+time(item.eta):''].filter(Boolean);
  if (stats.length===1) stats.push(item.status==='failed'?'可单独重试此项':paused?'等待继续下载':
    item.status==='queued'?'等待空闲下载位置':'正在获取媒体信息');
  row.querySelector('.meta').title=row.querySelector('.meta').textContent=stats.join('  ·  ');
  const issue=row.querySelector('.itemIssue');
  issue.hidden=!item.message||!['failed','retrying'].includes(item.status);
  issue.textContent=issue.hidden?'':item.message;
  row.querySelector('.itemDetails').textContent=[title,stats.join('  ·  '),item.format==='MP4'?'格式　MP4':'',
    item.attempt>1?`第 ${item.attempt} 轮尝试`:'',item.message].filter(Boolean).join('\n');
}
function renderQueue(s) {
  const items=$('items');
  const old=new Map([...items.children].map(el=>[Number(el.dataset.link),el]));
  const stopping=['pausing','cancelling','cleanup'].includes(s.status);
  const rows=s.items||[];
  rows.forEach((raw,i)=>{
    const item=transferItem(raw);
    let row=old.get(item.link);
    if (!row) row=video('transferRow',item.link);
    old.delete(item.link);
    if (items.children[i]!==row) items.insertBefore(row,items.children[i]||null);
    updateItem(row,item,stopping);
  });
  for (const row of old.values()) row.remove();
  if (model.menu && (!model.menu.isConnected || stopping)) closeMenu();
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
  const key=(s.id||'done')+':'+finished.join(',');
  if (key!==receiptKey) {
    receiptKey=key;
    const list=$('finishedRows');
    const old=new Map([...list.children].map(el=>[Number(el.dataset.link),el]));
    finished.forEach((n,i)=>{
      const row=old.get(n) || video('finishedRow',n);
      if (list.children[i]!==row) list.insertBefore(row,list.children[i]||null);
      if (old.delete(n)) return;
      const item=model.submitted[n-1] || {};
      fillVideo(row,{...item,link:n});
      row.querySelector('.index').textContent=String(n).padStart(2,'0');
      const details=row.querySelector('.meta');
      details.title=details.textContent=s.mode || s.cover || s.subtitles?.length?VideoBatch.outputLabel(s):item.format==='MP4'?'视频':item.format||'';
    });
    for (const row of old.values()) row.remove();
  }
  return finished.length;
}
function batchName(s) {
  return '批次 '+String(s.batch||1).padStart(2,'0');
}
function showBatchIndex(changedID) {
  const {remaining,running,queued,failed}=batches.counts, n=batches.size;
  show('batchCount',remaining);
  text('batchCount',remaining);
  show('batchNotice',n);
  const overview=n>1?['共 '+n+' 批', running>queued?'下载中 '+(running-queued):'',
    queued?'排队 '+queued:'', failed?'待重试 '+failed:'', !running&&!failed&&remaining?'已暂停':'']:[labels[model.state.status]];
  overview.push(remaining?'剩余 '+remaining+' 项':failed?'查看详情':'查看已完成的下载');
  text('batchNotice',overview.filter(Boolean).join(' · '));
  show('batchBrowser',n);
  text('batchTotal',n);
  show('newBatch',n && model.state.status!=='done');
  show('resultsManager',model.view==='results' && !model.side && !model.login && n);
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
    const stage=labels[s.status]||'正在准备';
    const speed=s.speed && s.status==='downloading'?' · '+size(s.speed)+'/s':'';
    const info=stage+speed, active=id===batches.selected;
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
  if (model.pending || id===batches.selected) return;
  rememberScroll();
  if (batches.select(id)) refreshBatch();
}
$('batchSelect').onchange=e=>switchBatch(e.target.value);

function selectQueue(finished) {
  closeMenu();
  model.finished=finished;
  renderTransfers(model.state);
}
function renderTransfers(s) {
  const k=s.status, done=k==='done', clean=k==='cleanup', waiting=k==='paused'||k==='failed';
  const stopping=k==='cancelling'||k==='pausing';
  const total=Math.max(0,(s.links||0)-(s.removed||0));
  const active=s.items?.filter(x=>!['paused','queued','pausing','failed'].includes(x.status)).length || 0;
  const remaining=VideoBatch.remainingItems(s);
  const count=renderCompleted(s);
  const finished=model.finished, idle=k==='idle';
  const empty=finished?!count:idle||done;
  const canStart=done||idle;
  $('activeTab').setAttribute('aria-pressed',String(!finished));
  $('finishedTab').setAttribute('aria-pressed',String(finished));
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
  show('stage',!empty);
  show('summary',!empty);
  show('speed',!empty&&!finished);
  text('stage',(s.id?batchName(s)+' · ':'')+(finished?done?'下载已完成':'已完成':labels[k]));
  $('stage').classList.toggle('success',finished);
  const counts=[`已保存 ${s.completed||0} / ${total}`,s.failed>0?s.failed+' 项失败':'',
    s.paused>0?s.paused+' 项已暂停':'',active>1?active+' 项进行中':''];
  const mode=s.mode==='audio'?'仅音频':s.mode==='extras'?'仅附件':'';
  const progress=finished?`已保存 ${s.completed||0} 项`:counts.filter(Boolean).join('  ·  ');
  text('summary',[mode,progress].filter(Boolean).join(' · '));
  $('summary').title=VideoBatch.outputLabel(s)+' · '+progress;
  text('speed',s.speed && !waiting && !stopping?size(s.speed)+'/s':'');
  show('downloadError',!finished&&s.message&&(waiting||clean)&&
    !s.items?.some(item=>item.status==='failed' && item.message===s.message));
  text('downloadError',s.message);
  show('clearDone',finished&&(count||done));
  text('clearDone',done&&!count?'清除本批记录':'清空已完成列表');
  show('toggle',!finished&&!done);show('cancel',!finished&&!done&&!clean);show('again',done);
  const retryOnly=waiting && s.failed>0 && (s.paused>0 || s.failed>1);
  show('retryFailed',!finished && retryOnly);
  $('retryFailed').disabled=!!model.pending;
  $('toggle').disabled=$('cancel').disabled=stopping||!!model.pending;
  const toggle=clean?'重试清理':waiting?retryOnly?'继续本批':k==='failed'?'重试下载':total>1?'继续本批':'继续下载':
    stopping?labels[k]:total>1?'暂停本批':'暂停下载';
  button($('toggle'),toggle,clean?'delete':waiting?'play':'pause');
  $('toggle').classList.toggle('primary',waiting||clean);
  button($('cancel'),'取消本批','close');
  if (model.confirm?.type==='cancel' && (done||stopping||clean)) $('confirm').close();
  if (model.confirm?.type==='closing' && !batches.running) $('confirm').close();
  renderQueue(s);
}
function receive(s) {
  if (s.status==='plan' && s.ticket<0) {settings.receivePreview(s);return;}
  if (s.status==='plan') {receivePlan(s);return;}
  if (s.status==='folderDraft') {settings.receiveFolder(s);return;}
  if (s.status==='folderChoice') {receiveFolderChoice(s);return;}
  if (s.status==='update') {receiveUpdate(s);return;}
  if (s.status==='uninstall') {receiveUninstall(s);return;}
  if (s.status==='guide') {showGuide(s.text);return;}
  if (s.status==='biliQR') {qrEvent(s);return;}
  if (s.status==='biliLogout') {
    model.loggingOut=false;
    $('biliSession').disabled=$('biliLogout').disabled=false;
    if (s.cleared) {accountChanged();note('已退出 bilibili 登录',true);}
    else note('暂时无法退出登录，请重试。');
    return;
  }
  if (s.status==='biliSession') {
    if (s.enabled===prefs.biliSession) showBiliSession(s.access);
    return;
  }
  if (s.status==='folderError' || s.status==='douyinNotice') {note(s.message);return;}
  if (s.status==='douyinCurrent') {
    if (!prefs.douyinAccess || !/^[1-9]\d{0,19}$/.test(s.id)) return;
    if (model.pending || model.login || model.confirm || document.querySelector('dialog[open]')) {
      note('请先完成当前操作，再添加作品。');return;
    }
    if (model.side && settings.dirty) return settings.guard(()=>receive(s));
    if (model.side) side(false);
    const url='https://www.douyin.com/video/'+s.id;
    if (model.catalog) {
      const id=model.catalog.id;
      const append=()=>{
        if (model.pending || model.catalog?.id!==id) return;
        model.douyinDraft=url;
        run('edit',{id});
      };
      const combined=parse($('links').value+'\n'+url);
      if (combined.error) {note(combined.error);return;}
      if (model.catalog.items.length || model.catalog.phase==='searching') {
        ask('douyinAdd','返回首页添加作品？',
          '原链接会保留。返回后需要重新检索、勾选视频和选择画质。','返回并添加',append);
      } else append();
      return;
    }
    if (model.view==='transfers') navigate('compose');
    if (!editing()) return;
    const previous=$('links').value;
    if (previous.trim() && parse(previous).error) {
      ask('douyinAdd','使用当前作品替换输入？',
        '现有内容无法检索。替换后，输入框中只保留刚选中的抖音作品。','替换输入',()=>{
          if (!editing() || model.pending || $('links').value!==previous) return;
          $('links').value='';addText(url);
        });
    } else addText(url);
    return;
  }
  if (s.status==='clipboard') {addText(s.value);return;}
  if (s.status==='closing') {
    if (settings.dirty) {
      if (model.login) stopLogin();
      settings.guard(()=>batches.running || s.busy && model.pending?confirmExit():post('exit'),true);
    } else if (s.busy===false && !batches.running) post('exit');
    else confirmExit();
    return;
  }
  // Only the acknowledgement of the pending action can unlock it. A progress
  // packet from a different batch may arrive in the middle of any interaction.
  if (s.status==='note') {
    if ((!s.reply && !s.id) || (s.reply===model.pending && (!s.id || s.id===model.pendingID))) {
      model.douyinDraft=null;
      if (model.pending==='resolve' || model.pending==='stopResolve') {
        audioReview=null;
        if (model.catalog) model.catalog.autoRunning=false;
      }
      if (model.pending==='applyFolder') settings.finishFolder(false);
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
    if (['search','resolve','stopResolve'].includes(model.pending) ||
        (model.pending==='edit' && s.phase==='closed')) model.pending='';
    catalogEvent(s);
    return;
  }
  if (s.status==='blocked'||s.status==='offline'||s.status==='idle') {
    audioReview=null;
    clearTimeout(resolutionTimer);
    closeDestination();
    const lostFolder=settings.resetEngine();
    if ($('confirm').open) $('confirm').close();
    model.pending='';
    model.previews=[];
    model.douyinDraft=null;
    model.catalog=null;
    model.filter=[];
    model.reveal=0;
    model.emptyFinished=false;
    model.home=s;
    batches.clear();
    $('batchList').replaceChildren();
    $('batchSelect').replaceChildren();
    showCollection(null);
    $('videos').replaceChildren();
    clearRows();
    showBatchIndex();
    if (s.status==='idle') {
      post('limit',{concurrency:prefs.concurrency});
      screen('compose');
      if (s.warning) note(s.warning);
    } else {
      screen('setup');
      text('setupTitle','下载引擎暂不可用');
      text('setupMessage',s.message || '请确保已完整解压桌面版，并保留 runtime 文件夹。');
      show('reconnect',true);$('reconnect').disabled=false;
      show('offlineAbout',true);
    }
    if (lostFolder) note('下载引擎已断开，请在重新连接后再次选择保存位置。其他设置已保留。');
    else if (model.side && s.status!=='idle') note('下载引擎已断开。可继续编辑设置，返回后重新连接。');
    return;
  }
  if (s.status==='preferences') {
    if (s.reply===model.pending) model.pending='';
    model.home={...s,status:'idle'};
    displayFolder();
    lockControls();
    if (s.reply==='applyFolder') settings.finishFolder(true);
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
      if (!batches.size && model.view==='transfers') navigate(model.catalog?'results':'compose');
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
    model.catalog=null;model.filter=[];model.reveal=0;
    showCollection(null);
    model.previews=[];
    $('videos').replaceChildren();
    $('links').value='';
    screen('transfers');
    if (s.warning) note(s.warning);
    else if (s.skipped?.length) note('已跳过 '+s.skipped.length+' 项，其余项目已加入下载队列。',true);
  } else if (s.reply==='restore' && !selected) screen('transfers');
  if (selected!==batches.selected) refreshBatch();
  else {
    showBatchIndex(s.id);
    if (batches.selected===s.id) {
      renderTransfers(s);
      if (s.reply==='page') $('queue').scrollTop=0;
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
  $('details').querySelector('span').textContent=row.querySelector('.itemDetails').hidden?'下载详情':'收起详情';
  model.menu=anchor;
  anchor.setAttribute('aria-expanded','true');
  show('menu',true);
  const rect=anchor.getBoundingClientRect();
  menu.style.left=Math.max(8,Math.min(rect.right-menu.offsetWidth,innerWidth-menu.offsetWidth-8))+'px';
  menu.style.top=(rect.bottom+menu.offsetHeight+10>innerHeight?rect.top-menu.offsetHeight-5:rect.bottom+5)+'px';
  $('details').focus({preventScroll:true});
}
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
  ask('cancel','取消'+batchName(model.state)+' 的下载？','只清理本批未完成的临时文件。已保存的文件和其他批次会保留。','确认取消',()=>run('cancel',{id,confirmed:true}));
};
$('again').onclick=$('newBatch').onclick=$('backHome').onclick=()=>{
  rememberScroll();
  navigate(model.catalog?'results':'compose');
};
$('manager').onclick=$('batchNotice').onclick=$('resultsManager').onclick=()=>{
  navigate('transfers');
  selectQueue(model.state.status==='done');
  batches.current?.tile?.scrollIntoView({block:'nearest'});
};
$('activeTab').onclick=()=>selectQueue(false);
$('finishedTab').onclick=()=>selectQueue(true);
$('emptyAction').onclick=()=>{
  if (['done','idle'].includes(model.state.status)) navigate(model.catalog?'results':'compose');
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
  const menu=e.target.closest('.itemMenu');
  if (menu) {openMenu(menu);return;}
  const button=e.target.closest('.itemToggle');
  if (!button) return;
  const paused=['paused','failed'].includes(row.dataset.state);
  button.disabled=true;
  post(paused?'resumeItem':'pauseItem',{id:model.state.id,link:Number(row.dataset.link)});
};
$('videos').onclick=e=>{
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
  row.querySelector('.pick').click();
};
$('videos').onchange=e=>{
  const c=model.catalog, row=e.target.closest('.result');
  if (!c || !row) return;
  const link=Number(row.dataset.link);
  if (e.target.matches('.pick')) {
    audioReview=null;
    c.setVisible([c.items[link-1]],e.target.checked);
    e.target.checked=c.selected.has(link);
    updateSelection();
    scheduleAutomatic();
  } else if (e.target.matches('select')) {
    const choice=Number(e.target.value);
    if (!choice) return;
    const choices=e.target.closest('.audioTrack')?c.audioChoices:c.choices;
    choices.set(link,choice);
    fillResult(row,c.items[link-1]);
    schedulePlan();
  }
};
$('all').onchange=()=>{
  audioReview=null;
  const checked=$('all').checked;
  model.catalog.setVisible(model.filter,checked);
  for (const row of model.filter) $('videos').children[row.link-1].querySelector('.pick').checked=model.catalog.selected.has(row.link);
  updateSelection();
  scheduleAutomatic();
};
$('filter').oninput=()=>{filterResults(false); $('videos').scrollTop=0;};
function resolveSelection(all) {
  const c=model.catalog;
  if (!c || model.pending) return;
  audioReview=null;
  clearTimeout(resolutionTimer);
  if (c.phase==='resolving') {
    c.stopAutomatic();
    run('stopResolve',{id:c.id});
    if (prefs.autoResolve) note('已暂停本列表的自动解析，仍可手动解析。',true);
    return;
  }
  const request=c.resolution(prefs,all);
  if (request) run('resolve',request);
}
$('resolve').onclick=()=>resolveSelection(false);
$('resolveAll').onclick=()=>resolveSelection(true);
$('download').onclick=askDestination;
$('edit').onclick=$('revise').onclick=$('stopSearch').onclick=()=>run('edit',{id:model.catalog.id});
$('links').oninput=()=>{preview();note();};
$('links').onpaste=e=>{
  const el=$('links'), paste=e.clipboardData?.getData('text/plain') || '';
  if (paste.length+el.value.length-(el.selectionEnd-el.selectionStart)>el.maxLength) {
    e.preventDefault(); note('粘贴内容过长，请分批添加链接。');
  }
};
$('clear').onclick=()=>{ $('links').value='';preview();note();$('links').focus(); };
$('paste').onclick=()=>post('clipboard');
function setDouyinAccess(enabled) {
  saveOption('douyinAccess',enabled);
  post('douyinSession',{enabled});
  if (editing()) preview();
}
function withDouyinAccess(action,skip=null) {
  if (prefs.douyinAccess) {action();return;}
  ask('douyin','允许读取抖音视频？',
    'YQ 将在独立的抖音网页中读取指定作品的标题、画质和播放信息，用于检索、下载和续传。不会读取外部浏览器的登录状态。可在设置中关闭。',
    skip?'允许并检索':'允许',()=>{setDouyinAccess(true);action();});
  if (skip) {
    model.confirm.skip=skip;
    text('other','仅检索其他网站');
    show('other',true);
  }
}
function openDouyin(event) {
  const current=parse($('links').value).urls?.find(u=>u.startsWith('https://www.douyin.com/video/'));
  const id=current?.split('/').pop()||'';
  const retry=event.currentTarget===$('openDouyinError');
  withDouyinAccess(()=>post('douyinOpen',{id,retry}));
}
$('homeDouyin').onclick=$('openDouyin').onclick=$('openDouyinError').onclick=openDouyin;
$('douyinAccess').onchange=e=>setDouyinAccess(e.target.checked);
function searchLinks(urls) {
  const request={urls,concurrency:prefs.concurrency};
  run('search',request);
}
$('start').onclick=()=>{
  const p=preview(true);
  if (p.error) {$('links').focus();return;}
  if (!p.hasDouyin) {searchLinks(p.urls);return;}
  const other=p.urls.filter(url=>!url.startsWith('https://www.douyin.com/video/') && !url.startsWith('https://v.douyin.com/'));
  withDouyinAccess(()=>searchLinks(p.urls),other.length?()=>searchLinks(other):null);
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
$('tray').onclick=()=>post('tray');
$('offlineAbout').onclick=()=>side(true,$('offlineAbout'));
for (const id of [...folderShortcuts,'directory']) $(id).onclick=()=>post('open');
$('openBatch').onclick=()=>{if (batches.current) post('open',{id:batches.selected});};
$('settings').onclick=$('toolbarSettings').onclick=e=>side(true,e.currentTarget);
$('account').onclick=e=>{
  if (model.biliAccess==='login' || model.biliAccess==='checking') side(true,e.currentTarget);
  else startLogin(e.currentTarget);
};
$('closeSide').onclick=()=>side(false);
for (const tab of settingsTabs) $(tab+'Tab').onclick=()=>settingsTab(tab);
$('dismiss').onclick=()=>note();
$('biliSession').onchange=e=>{
  saveOption('biliSession',e.target.checked);
  syncBiliSession();
  accountChanged();
};
$('biliLogin').onclick=e=>startLogin(e.currentTarget);
$('qrRetry').onclick=()=>startLogin(model.login.anchor);
$('backLogin').onclick=()=>stopLogin();
$('biliLogout').onclick=()=>ask('logout','退出 bilibili 登录？',
  '将清除本桌面版保留的 bilibili 登录状态。浏览器中的账号不受影响。','退出登录',()=>{
    model.loggingOut=true;
    $('biliSession').disabled=$('biliLogout').disabled=true;
    post('biliLogout',{confirmed:true});
  });
document.addEventListener('pointerdown',e=>{
  if (model.menu && !$('menu').contains(e.target) && !model.menu.contains(e.target)) closeMenu();
});
document.addEventListener('keydown',e=>{
  // Esc belongs to the open WebView picker, not the page below it.
  if (document.querySelector('dialog[open]') || e.isComposing || e.target.matches?.('option') ||
      CSS.supports('selector(select:open)') && document.querySelector('select:open')) return;
  if (model.login) {
    if (e.key==='Escape') {e.preventDefault();stopLogin();}
    return;
  }
  if (model.menu) {
    if (e.key==='Escape' || e.key==='Tab') {e.preventDefault();closeMenu(true);}
    else if (['ArrowUp','ArrowDown','Home','End'].includes(e.key)) {
      e.preventDefault();
      const first=e.key==='Home' || (e.key!=='End' && document.activeElement===$('remove'));
      $(first?'details':'remove').focus();
    }
    return;
  }
  if (e.key==='Escape') {
    if (e.target===$('filter') && $('filter').value) {
      $('filter').value='';$('filter').oninput();e.preventDefault();return;
    }
    if (model.side) side(false);
    else if (model.view==='results') $('edit').click();
    else if (model.view==='transfers') $('backHome').click();
  }
  if (e.ctrlKey && e.key.toLowerCase()==='s' && model.side) {
    e.preventDefault();
    if (!model.pending && !$('settingsActions').hidden) $('applyOutput').click();
    return;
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
  prefs=preferences(saved,localStorage.getItem('autoUpdate'));
} catch {}
showPreferences();
const settings=initSettings();
const receiveUninstall=initUninstall();
initUpdates();
bridge.addEventListener('message',e=>receive(e.data));
post('ready',{closeAction:prefs.closeAction});
post('douyinSession',{enabled:prefs.douyinAccess});
syncBiliSession();
syncTheme();
