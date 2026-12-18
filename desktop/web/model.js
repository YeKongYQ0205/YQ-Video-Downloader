'use strict';

// The desktop view owns the selection. It only sends one-based catalog
// positions and option numbers to the engine, never downloader arguments.
const VideoBatch = (() => {
  const defaults = {concurrency:5,quality:'best',theme:'dark',closeAction:'tray',notify:false,biliSession:false,douyinAccess:false,
    audioQuality:'best',autoResolve:false,resolveScope:'selected',autoUpdate:true};
  const subtitleNames={auto:'自动', 'zh-Hans':'简体中文', 'zh-Hant':'繁体中文', en:'英语',ja:'日语',ko:'韩语'};
  function outputFields(value) {
    const mode=['audio','extras'].includes(value.mode)?value.mode:'';
    const cover=value.cover===true;
    const codec=!mode && ['H.264','H.265','AV1'].includes(value.codec)?value.codec:'';
    const subs=Array.isArray(value.subtitles)?value.subtitles:[];
    const subtitles=subs.includes('auto')?['auto']:Object.keys(subtitleNames).filter(k=>subs.includes(k));
    return {mode,cover,codec,subtitles};
  }
  // Presets describe output only. Never copy a folder, login, naming template
  // or download policy into a saved profile.
  const mediaPresets={standard:{name:'默认预设'}};
  const rates=['192','128','64'];
  function mediaConfig(value={}) {
    const quality=['1080','720'].includes(value.quality)?value.quality:'best';
    const audioQuality=rates.includes(value.audioQuality)?value.audioQuality:'best';
    return {...outputFields(value),quality,audioQuality};
  }
  function validProfileName(name) {
    return typeof name==='string' && name.trim().length>0 && name.trim()!=='自定义' &&
      name.length<=24 && !/[\p{Cc}\p{Cf}]/u.test(name);
  }
  function storedProfiles(profiles) {
    // A personal preset saved by an older build can share the new default's name.
    const names=new Set(), result=[];
    if (!Array.isArray(profiles)) return result;
    for (const raw of profiles) {
      if (!validProfileName(raw?.name)) continue;
      const name=raw.name.trim(), value=mediaConfig(raw);
      if (names.has(name) || value.mode==='extras' && !value.cover && !value.subtitles.length) continue;
      names.add(name);
      result.push({name,...value});
    }
    return result;
  }
  function outputLabel(value,compact=false) {
    const {mode,cover,codec,subtitles}=outputFields(value);
    const main=mode==='audio'?(compact?'仅音频':'仅音频 M4A'):mode==='extras'?'仅附件':compact?'视频':'视频含声音';
    const video=mode?'':codec||(compact?'':'自动编码');
    const captions=compact?'字幕':'字幕 '+subtitles.map(k=>subtitleNames[k]).join('、');
    const audio=mode!=='extras' && rates.includes(value.audioQuality)?'优先 '+value.audioQuality+' kbps':'';
    return [main,video,audio,cover?'封面':'',subtitles.length?captions:''].filter(Boolean).join(' · ');
  }
  const namePresets={standard:'',episode:'{剧名} - 第{集号}集 - {标题}',course:'{序号} - {标题}',archive:'{标题} [{画质} {编码}]'};
  const namingExamples={剧名:'星河',集号:'12',标题:'夏日',画质:'1080P',编码:'H.264',序号:'01',
    作者:'小林',发布日期:'2026-06-12',来源:'bilibili',音质:'AAC 192 kbps'};
  const nameKeys=Object.keys(namingExamples);
  const nameField=new RegExp('\\{('+nameKeys.join('|')+')\\}','g');
  function nameParts(value) {
    const parts=[];
    let offset=0;
    for (const match of value.matchAll(nameField)) {
      if (match.index>offset) parts.push(value.slice(offset,match.index));
      parts.push(match[0]);
      offset=match.index+match[0].length;
    }
    if (offset<value.length) parts.push(value.slice(offset));
    return parts;
  }
  function validNaming(value) {
    if (value==='') return true;
    if (typeof value!=='string' || value.length>80) return false;
    const rest=value.replace(nameField,'');
    return rest!==value && !/[{}\\/:*?"<>|%\p{Cc}\p{Cf}]/u.test(rest);
  }
  function namingPreview(value,settings={}) {
    const {mode,quality,codec,audioQuality}=typeof settings==='string'?{mode:settings}:settings;
    const ext=mode==='audio'?'.m4a':mode==='extras'?'':'.mp4';
    const samples=mode==='audio'?{...namingExamples,画质:'音频',编码:'AAC'}:
      mode==='extras'?{...namingExamples,画质:'附件',编码:'附件',音质:'附件'}:
      {...namingExamples,画质:quality && quality!=='best'?quality+'P':namingExamples.画质,编码:codec||namingExamples.编码};
    if (mode!=='extras' && rates.includes(audioQuality)) samples.音质='AAC '+audioQuality+' kbps';
    return value.replace(nameField,(_,key)=>samples[key])+ext;
  }
  function preferences(value,legacyUpdate) {
    if (!value || typeof value!=='object') value={};
    const p={...defaults,...mediaConfig(value),profiles:storedProfiles(value.profiles)};
    if (p.mode==='extras' && !p.cover && !p.subtitles.length) p.mode='';
    if (Number.isInteger(value.concurrency) && value.concurrency>=1 && value.concurrency<=8) p.concurrency=value.concurrency;
    p.autoResolve=value.autoResolve===true;
    p.resolveScope=value.resolveScope==='all'?'all':'selected';
    p.autoUpdate=typeof value.autoUpdate==='boolean'?value.autoUpdate:legacyUpdate!=='off';
    if (['system','dark','light'].includes(value.theme)) p.theme=value.theme;
    if (value.closeAction==='exit') p.closeAction='exit';
    const naming=typeof value.naming==='string'?value.naming.trim():'';
    if (naming && validNaming(naming)) p.naming=naming;
    if (['match','copy'].includes(value.repeatPolicy)) p.repeatPolicy=value.repeatPolicy;
    p.notify=value.notify===true;
    p.biliSession=value.biliSession===true;
    p.douyinAccess=value.douyinAccess===true;
    return p;
  }
  function biliPage(u) {
    return !u.port && /^(?:(?:www|m)\.)?bilibili\.com$/.test(u.hostname) &&
      /^\/(?:bangumi\/play\/(?:ss|ep)[1-9]\d{0,14}|video\/(?:BV[A-Za-z0-9]{10}|av[1-9]\d{0,15}))\/?$/.test(u.pathname);
  }
  // A Windows browser drag can offer the same URL as text and a virtual file.
  // Pick just one representation and let parse() enforce the normal limits.
  function droppedLinks(transfer) {
    const list=transfer.getData('text/uri-list');
    if (list.length>100000) return list;
    const urls=list.split(/[\r\n]+/).map(line=>line.trim()).filter(line=>/^https?:\/\//i.test(line));
    if (urls.length) return urls.join('\n');
    const plain=transfer.getData('text/plain');
    return /https?:\/\//i.test(plain) ? plain : '';
  }
  function shortcutUrl(input) {
    let inShortcut=false;
    for (const row of input.split(/[\r\n]+/)) {
      const line=row.trim();
      if (line.startsWith('[')) inShortcut=/^\[InternetShortcut\]$/i.test(line);
      else if (inShortcut && /^URL\s*=/i.test(line))
        return line.match(/^URL\s*=\s*(https?:\/\/\S+)$/i)?.[1] || '';
    }
    return '';
  }
  const douyinOrigin='https://www.douyin.com';
  const douyinBase=douyinOrigin+'/video/';
  const douyinID=id=>typeof id==='string' && /^[1-9]\d{0,19}$/.test(id);

  // null 表示其他网站。抖音链接仅保留短码或作品号，避免把分享者参数带到检索、续传记录中。
  function douyinLink(u) {
    if (!/^(?:(?:www|m|v|live)\.)?douyin\.com$|^(?:www\.)?iesdouyin\.com$/.test(u.hostname)) return null;
    const invalid={error:'请粘贴抖音单条视频的分享链接，或在「抖音网页」中点「选中当前作品」。'};
    if (u.port || u.username || u.password || !/^https?:$/.test(u.protocol) || u.hostname==='live.douyin.com') return invalid;
    if (u.hostname==='v.douyin.com') {
      const code=u.pathname.match(/^\/([A-Za-z0-9_-]{1,64})\/?$/)?.[1];
      return code ? {url:'https://v.douyin.com/'+code+'/'} : invalid;
    }
    const path=u.pathname.match(/^\/(?:share\/)?video\/([1-9]\d{0,19})\/?$/)?.[1];
    const modal=u.searchParams.get('modal_id');
    if (/^\/(?:share\/)?(?:note|live)(?:\/|$)/.test(u.pathname) ||
        u.searchParams.getAll('modal_id').some(value=>value!==modal) || path && modal && path!==modal) return invalid;
    const id=path||modal;
    return douyinID(id) ? {url:douyinBase+id,id} : invalid;
  }

  function parse(input) {
    if (input.length>100000) return {error:'输入过长，请分批添加链接。'};
    const found=input.match(/https?:\/\/[^\s<>"'“”‘’【】。，；、！？）]+/ig) || [];
    const urls=new Set();
    let duplicates=0, lists=0, hasBili=false, hasDouyin=false;
    for (let link of found) {
      // 仅在抖音短链后剥离紧贴的分享文案。
      link=link.replace(/^(https?:\/\/v\.douyin\.com\/[a-z\d_-]{1,64}\/?)(?:复制|打开|长按|点击)[\s\S]*$/i,'$1');
      link=link.replace(/[\].,;]+$/, '');
      if (link.endsWith(')') && !link.includes('(')) link=link.slice(0,-1);
      if (link.includes('\\')) return {error:'链接格式不正确，请检查后重试。'};
      let u;
      try { u=new URL(link); } catch { return {error:'链接格式不正确，请检查后重试。'}; }
      if (u.username || u.password || !u.hostname || u.href.length>8192)
        return {error:'请使用不含账号密码且长度不超过 8192 的链接。'};
      const dy=douyinLink(u);
      if (dy?.error) return dy;
      if (dy) {hasDouyin=true;u=new URL(dy.url);}
      if (urls.has(u.href)) {duplicates++; continue;}
      urls.add(u.href);
      if (urls.size>50) return {error:'一次最多检索 50 个链接，请分批添加。'};
      if (biliPage(u)) hasBili=true;
      if (!/^[1-9]\d{0,6}$/.test(u.searchParams.get('page')) &&
          (u.searchParams.has('list') || /\/(?:channels?|users?|model|pornstar|playlists?|collections?|albums?)(?:\/|$)|\/@[^/]+/i.test(u.pathname))) lists++;
    }
    if (!urls.size) return {error:'请添加以 http:// 或 https:// 开头的链接。'};
    const page=urls.size===1 && new URL([...urls][0]).searchParams.get('page');
    const hint=`已识别 ${urls.size} 个链接` +
      (duplicates ? `，已合并 ${duplicates} 个重复链接` : /^[1-9]\d{0,6}$/.test(page) ? `，将检索第 ${page} 页` : '');
    return {urls:[...urls], duplicates, hasBili, hasDouyin, hint:lists ? hint+' · 含 '+lists+' 个列表' : hint};
  }
  function size(n) {
    if (!Number.isFinite(n) || n<=0) return '0 B';
    const units=['B','KB','MB','GB','TB'];
    let i=0;
    while (n>=1024 && i<4) {n/=1024; i++;}
    return `${+n.toFixed(n<10?2:1)} ${units[i]}`;
  }
  function time(seconds) {
    const parts=[Math.floor(seconds/60)%60,seconds%60];
    if (seconds>=3600) parts.unshift(Math.floor(seconds/3600));
    return parts.map(n=>String(n).padStart(2,'0')).join(':');
  }
  const formatSize=f=>f.size ? (f.estimated?'≈ ':'')+size(f.size) : '大小未知';
  function formatRate(n) {
    return n>=1000 ? `${+(n/1000).toFixed(2)} Mbps` : n ? `${n} kbps` : '';
  }
  const qualityLabel=f=>(f.edge||f.height) ? (f.edge||f.height)+'p' : '';
  const codecLabel=f=>f.codec||'编码未知';
  function audioLabel(f) {
    return [f.audioCodec,formatRate(f.audioRate),f.language].filter(Boolean).join(' ');
  }
  function audioMenu(tracks) {
    const labels=tracks.map(audioLabel);
    return labels.map((label,i)=>({
      number:i+1,
      label:!label?'音轨 '+(i+1):labels.indexOf(label)===labels.lastIndexOf(label)?label:label+' · 音轨 '+(i+1)
    }));
  }
  // Tracks are already ranked by the engine, with lossless first. Keep that
  // ranking for ties at the same bitrate or when no bitrate is known.
  function preferredAudio(tracks,target) {
    if (!tracks?.length) return 0;
    if (!rates.includes(target)) return 1;
    let choice=1, distance=Infinity;
    tracks.forEach(({audioRate},i)=>{
      if (!Number.isFinite(audioRate) || audioRate<=0) return;
      const delta=Math.abs(audioRate-Number(target));
      if (delta<distance || delta===distance && audioRate<tracks[choice-1].audioRate) {
        choice=i+1;
        distance=delta;
      }
    });
    return choice;
  }
  function describe(f) {
    const dimensions=f.width && f.height ? `${f.width} × ${f.height}` : f.height ? f.height+'p' : '';
    const audio=audioLabel(f);
    return [dimensions,codecLabel(f),f.fps?f.fps+' fps':'',formatSize(f),formatRate(f.bitrate),
      audio?'音频 '+audio:''].filter(Boolean).join(' · ');
  }
  function describePlan(p) {
    const saved=p.duplicates?.length;
    const free=p.same?Math.min(p.outputFree,p.tempFree):p.outputFree;
    const need=p.same?p.sharedNeed:p.outputNeed;
    const estimate=(bytes,label)=>p.unknown && !bytes?'占用未知':(p.unknown?'已知项':'')+label+size(bytes);
    const duplicates=p.skipped?.length?'将跳过 '+p.skipped.length+' 项':saved?'已保存 '+saved+' 项':'';
    if (p.allSkipped) return {brief:duplicates,summary:duplicates+'，本次无需下载',destination:'本次无需下载',
      total:'所选项目均已保存',output:'无需新增空间',temp:'无需新增空间'};
    const unknown=p.unknown?p.unknown+' 项大小未知':'';
    const usage=estimate(need,'预计占用 ');
    const available=p.outputUnavailable?'可用空间未知':'可用 '+size(free);
    const destination=[p.outputUnavailable?'剩余空间未知':'剩余空间 '+size(free),!p.unknown||need?usage:'',unknown].filter(Boolean).join(' · ');
    const summary=[duplicates,p.block||p.warning,unknown,usage,
      p.same?'共用盘'+available:'成品盘'+available+' · 临时盘可用 '+size(p.tempFree)];
    return {
      brief:p.block||p.warning||duplicates||unknown||usage,
      summary:summary.filter(Boolean).join(' · '),destination,
      total:p.same?'共用磁盘 · '+usage+' · 可用 '+size(free):'成品与临时文件分盘保存',
      output:estimate(p.outputNeed,'成品约 ')+' · '+(p.outputUnavailable?'可用空间未知':'可用 '+size(p.outputFree)),
      temp:estimate(p.tempNeed,'临时峰值约 ')+' · 可用 '+size(p.tempFree)
    };
  }
  function qualityNumbers(options) {
    if (!options?.length) return [];
    const numbers=options.map((f,i)=>{
      if (f.size || !f.height) return i+1;
      const match=options.findIndex(other=>other.size && other.ext===f.ext && other.height===f.height &&
        other.codec===f.codec && other.fps===f.fps && other.audioCodec===f.audioCodec && other.audioRate===f.audioRate &&
        other.bitrate===f.bitrate && !!other.video===!!f.video &&
        (!f.width || !other.width || other.width===f.width));
      return match<0 ? i+1 : match+1;
    });
    // 同档有已识别的编码时，菜单和下载都指向它的原始编号。
    // 整档都缺少编码时保留原规格，避免为了识别编码而切换画质。
    const known=new Map();
    options.forEach((f,i)=>{
      const key=qualityLabel(f);
      if (f.codec && !known.has(key)) known.set(key,numbers[i]);
    });
    return numbers.map((n,i)=>options[i].codec?n:known.get(qualityLabel(options[i]))||n);
  }
  // 两个菜单始终指向引擎给出的同一组选项。切换分辨率时优先保留当前
  // 编码与帧率，必须换编码时提前标出。没有首选编码时由用户明确改选。
  function formatMenus(options=[],picked,codec='') {
    const numbers=qualityNumbers(options);
    picked=numbers[picked-1]||0;
    const current=options[picked-1];
    const wanted=current?.codec||codec;
    const resolution=f=>qualityLabel(f)||'原画';
    const groups=new Map(), entries=[];
    numbers.forEach((number,i)=>{
      if (number!==i+1) return;
      const f=options[i], key=resolution(f);
      if (!groups.has(key)) groups.set(key,[]);
      const entry={number:i+1,f};
      groups.get(key).push(entry);
      entries.push(entry);
    });
    const qualities=[];
    for (const [key,group] of groups) {
      const {number,f}=group.find(e=>e.number===picked) ||
        group.find(e=>e.f.codec===wanted && e.f.fps===current?.fps) ||
        group.find(e=>e.f.codec===wanted) || group[0];
      const changed=wanted && f.codec && wanted!==f.codec;
      qualities.push({number,label:changed?key+' · '+f.codec:key});
    }
    const available=(current?groups.get(resolution(current)):entries).filter(e=>e.f.codec);
    const variants=available.map(({number,f})=>{
      const label=[f.codec,!current?resolution(f):'',f.fps?f.fps+' fps':''];
      const peers=available.filter(e=>e.number!==number && e.f.codec===f.codec && e.f.fps===f.fps &&
        resolution(e.f)===resolution(f));
      if (peers.length) {
        const distinguish=[x=>x.width && x.height?x.width+' × '+x.height:'',x=>x.video?'独立音轨':'固定音轨',
          audioLabel,x=>formatRate(x.bitrate),formatSize];
        for (const field of distinguish) {
          const value=field(f);
          if (peers.some(e=>field(e.f)!==value)) label.push(value);
        }
      }
      return {number,label:label.filter(Boolean).join(' · ')};
    });
    // 两个来源只有封装不同也保留原编号，容器名仅在展开详情中显示。
    const labels=variants.map(v=>v.label);
    for (const entry of variants) {
      if (labels.indexOf(entry.label)!==labels.lastIndexOf(entry.label)) entry.label+=' · 规格 '+entry.number;
    }
    return {qualities,variants};
  }
  const canSelect=item=>item.status!=='preview' && item.status!=='protected';
  function destinationOptions(folder,recentFolders=[],picked='') {
    const options=[{folder}];
    const seen=new Set([folder?.toLowerCase()]);
    recentFolders.forEach((path,index)=>{
      if (!path || seen.has(path.toLowerCase())) return;
      seen.add(path.toLowerCase());
      options.push({folder:path,recentFolder:index+1});
    });
    if (picked && !seen.has(picked.toLowerCase())) options.splice(1,0,{folder:picked,usePickedFolder:true});
    return options;
  }

  class Catalog {
    constructor(id) {
      this.id=id;
      this.items=[];
      this.collection=null;
      this.commonSource='';
      this.selected=new Set();
      this.resolving=new Set();
      this.choices=new Map();
      this.audioChoices=new Map();
      this.phase='';
      this.sessionChanged=false;
      this.resetAutomatic();
    }
    resetAutomatic() {
      this.autoPaused=false;
      this.autoRunning=false;
      this.attempted=new Set();
    }
    stopAutomatic() { this.autoPaused=true; }
    autoResolution(prefs) {
      if (!prefs.autoResolve || this.autoPaused || this.sessionChanged) return null;
      const req=this.resolution(prefs,prefs.resolveScope==='all',
        item=>item.status==='pending' && !this.attempted.has(item.link));
      if (req) for (const n of req.selected) this.attempted.add(n);
      return req;
    }
    audioResolution(prefs) {
      if (prefs.mode==='extras' || !rates.includes(prefs.audioQuality)) return null;
      return this.resolution(prefs,false,item=>item.status==='pending');
    }
    resolution({quality,concurrency},all=false,include=()=>true) {
      if (!['results','resolved'].includes(this.phase)) return null;
      const selected=this.items.filter(item=>canSelect(item) && (all||this.selected.has(item.link)) && include(item)).map(item=>item.link);
      if (!selected.length) return null;
      // Keep this run independent of checkbox changes while the engine is busy.
      this.resolving=new Set(selected);
      return {id:this.id,selected,quality,concurrency};
    }
    update(s) {
      if (s.id!==this.id) return false;
      const starting=s.phase==='resolving' && this.phase!==s.phase;
      const initial=s.phase==='results' && (!this.phase || this.phase==='searching');
      if (starting) {
        this.sessionChanged=false;
        for (const link of this.resolving) {
          const item=this.items[link-1];
          this.choices.delete(link);
          this.audioChoices.delete(link);
          Object.assign(item,{status:'pending',message:'',size:0,height:0,estimated:false});
          delete item.biliAccess;
          delete item.options;
          delete item.audioTracks;
          delete item.preferred;
          delete item.resolvedQuality;
        }
      }
      const {phase,quality,total,completed,warning}=s;
      if (phase!=='resolving') {
        this.resolving.clear();
        this.autoRunning=false;
      }
      Object.assign(this,{phase,total,completed,warning});
      for (const item of s.items || []) {
        if (item.preferred) item.resolvedQuality=quality;
        this.items[item.link-1]=item;
        if (!canSelect(item)) {
          this.selected.delete(item.link);
          this.choices.delete(item.link);
          this.audioChoices.delete(item.link);
        }
      }
      // The search streams multiple chunks. A stopped resolution also returns
      // to results, but must never reapply the original episode selections.
      if (initial) {
        this.collection=s.collection||null;
        const first=this.items[0]?.source;
        this.commonSource=first && (this.collection || this.items.length>1) &&
          this.items.every(item=>item.source===first)?first:'';
        this.setVisible(this.items.filter(item=>item.preselected),true);
      }
      return true;
    }
    rowLabel(item) {
      const {link,episode,title}=item;
      const fallback={index:String(link).padStart(2,'0'),title:title||'项目 '+link};
      if (!this.collection || this.collection.kind==='playlist' || !/^\d{1,4}$/.test(episode)) return fallback;
      const parts=this.collection.kind==='parts';
      const index=parts?'P'+episode:episode.padStart(2,'0');
      const prefix=parts?this.collection.title+' '+index:episode;
      const short=title?.startsWith(prefix+' ')?title.slice(prefix.length).trim():'';
      return {index,title:short||(!parts && title===episode?'第 '+episode+' 集':fallback.title)};
    }
    biliSummary() {
      const previews=this.items.filter(item=>item.status==='preview').length;
      const protectedCount=this.items.filter(item=>item.status==='protected').length;
      const access=['mismatch','guest','public','unknown','login'].find(a=>this.items.some(item=>item.biliAccess===a));
      const modes={mismatch:'未识别到登录状态',guest:'游客画质',public:'游客画质',unknown:'登录状态未确认'};
      const changed=this.sessionChanged && (access || previews);
      const brief=[changed?'账号状态可能已变化':modes[access],previews?previews+' 项仅可试看':'',
        protectedCount?protectedCount+' 项受保护':''].filter(Boolean).join(' · ');
      const guidance=[];
      if (previews) guidance.push('如已获得正片权限，请重新检索后勾选');
      if (protectedCount) guidance.push('受保护的项目无法下载');
      if (previews+protectedCount<this.items.length) {
        if (changed) guidance.push('请重新解析以更新勾选项的画质');
        else if (access==='guest' || access==='public') guidance.push('可在右上角登录后重新解析');
        else if (access==='mismatch') guidance.push('请确认账号观看权限后重新解析');
        else if (access==='unknown') guidance.push('请确认登录状态后重新解析');
      }
      const advice=guidance.map(line=>line+'。').join('');
      return {previews,protectedCount,brief,advice,message:[brief,advice].filter(Boolean).join(' · '),limited:!!brief};
    }
    choice(item,quality,codec='') {
      const {link,options,preferred}=item;
      const numbers=qualityNumbers(options);
      if (!numbers.length) return 0;
      const custom=this.choices.get(link);
      if (numbers[custom-1]) return numbers[custom-1];
      if (item.resolvedQuality===quality && numbers[preferred-1] &&
          (!codec || options[preferred-1].codec===codec)) return numbers[preferred-1];
      const limit=quality==='best' ? Infinity : Number(quality);
      let lowest=0;
      for (const [i,f] of options.entries()) {
        if (codec && f.codec!==codec) continue;
        lowest=numbers[i];
        if (!f.height || (f.edge||f.height)<=limit) return lowest;
      }
      return lowest;
    }
    audioChoice(item,number,mode,audioQuality='best') {
      if (!item.audioTracks?.length || mode==='extras' || (!mode && !item.options?.[number-1]?.video)) return 0;
      const custom=this.audioChoices.get(item.link);
      return item.audioTracks[custom-1]?custom:preferredAudio(item.audioTracks,audioQuality);
    }
    picked(item,quality,codec='',mode='',number=this.choice(item,quality,codec),audioQuality='best') {
      const option=item.options?.[number-1]||item;
      const audio=this.audioChoice(item,number,mode,audioQuality);
      if (!audio) {
        if (mode!=='audio') return option;
        return (item.options||[]).reduce((best,f)=>{
          const diff=(f.audioRate||0)-(best.audioRate||0);
          return diff>0 || !diff && (f.audioSize||0)>(best.audioSize||0)?f:best;
        },item);
      }
      const track=item.audioTracks[audio-1];
      if (mode==='audio') return track;
      if (audio===1) return option;
      const {video}=option;
      return {...option,audioCodec:track.audioCodec,audioRate:track.audioRate,audioSize:track.audioSize,language:track.language,
        size:video.size && track.audioSize?video.size+track.audioSize:0,
        bitrate:video.bitrate && track.audioRate?video.bitrate+track.audioRate:0,
        estimated:!!(video.estimated || track.estimated)};
    }
    setVisible(rows,checked) {
      for (const item of rows) {
        if (checked && canSelect(item)) this.selected.add(item.link);
        else this.selected.delete(item.link);
      }
    }
    filter(text) {
      const term=text.trim().toLowerCase();
      return term ? this.items.filter(item=>[item.title,item.series,item.source,item.format].some(s=>s?.toLowerCase().includes(term))) : this.items;
    }
    submission(options,{action='startSelected',repeat,duplicates,revision,skip,repeatPolicy=options.repeatPolicy,usePickedFolder,recentFolder,rememberFolder}={}) {
      if (!this.selected.size || !['results','resolved'].includes(this.phase)) return null;
      const {quality,concurrency,notify,naming}=options;
      const output=outputFields(options);
      if (output.mode==='extras' && !output.cover && !output.subtitles.length) return null;
      const selected=[], formats={}, audioTracks={}, previews=[];
      // Only reindex the previews. The engine must see every original row and
      // check the current receipt before applying the user's skip decision.
      if (repeat==='partial' && (!revision || !Array.isArray(skip))) return null;
      const skipped=repeat==='skip'?new Set(duplicates):repeat==='partial'?new Set(skip):null;
      for (const item of this.items) {
        const {link,title,thumbnail,duration,format}=item;
        if (!canSelect(item) || !this.selected.has(link)) continue;
        const chosen=output.mode?0:this.choice(item,quality,output.codec);
        if (chosen) formats[link]=chosen;
        const audio=this.audioChoice(item,chosen,output.mode,options.audioQuality);
        if (audio) audioTracks[link]=audio;
        selected.push(link);
        if (action==='startSelected' && !skipped?.has(link)) {
          const media=output.mode==='audio'?'M4A':output.mode==='extras'?'附件':chosen?item.options[chosen-1].ext:format;
          previews.push({original:link,title,thumbnail,duration,format:media});
        }
      }
      if (!selected.length) return null;
      const request={action,id:this.id,selected,quality,concurrency,notify,...output};
      if (recentFolder!==undefined) {
        if (!Number.isSafeInteger(recentFolder) || recentFolder<1 || usePickedFolder) return null;
        request.recentFolder=recentFolder;
      } else if (usePickedFolder) request.usePickedFolder=true;
      if (action==='startSelected' && rememberFolder && (usePickedFolder || recentFolder)) request.rememberFolder=true;
      if (!output.mode) request.formats=formats;
      if (Object.keys(audioTracks).length) request.audioTracks=audioTracks;
      if (naming) request.naming=naming;
      if (['ask','match','copy'].includes(repeatPolicy)) request.repeatPolicy=repeatPolicy;
      if (repeat) Object.assign(request,{repeat,duplicates});
      if (repeat && revision) request.revision=revision;
      if (repeat==='partial') request.skip=skip;
      return {request,previews};
    }
  }
  const runningBatch=state=>['queued','preparing','downloading','merging','retrying','pausing','cancelling'].includes(state.status);
  const remainingItems=state=>state.status==='done'?0:Math.max(0,(state.links||0)-(state.removed||0)-(state.finished?.length??state.completed??0));

  // The selected batch controls only the details view. Other batches keep
  // receiving progress without replacing the catalog, form or queue selection.
  class Batches {
    constructor() { this.jobs=new Map();this.selected=''; }
    get size() { return this.jobs.size; }
    get current() { return this.jobs.get(this.selected); }
    get counts() {
      let running=0, queued=0, failed=0, remaining=0;
      for (const {state} of this.jobs.values()) {
        if (runningBatch(state)) running++;
        if (state.status==='queued') queued++;
        if (state.status==='failed'||state.status==='cleanup') failed++;
        remaining+=remainingItems(state);
      }
      return {running,queued,failed,remaining};
    }
    get running() { return this.counts.running; }
    get remaining() { return this.counts.remaining; }
    select(id) {
      if (!this.jobs.has(id)) return false;
      this.selected=id;
      return true;
    }
    update(s,previews=[]) {
      if (!s.id) return false;
      const starting=s.reply==='startSelected'||s.reply==='start';
      let job=this.jobs.get(s.id);
      if (!job) {
        if (!starting && s.reply!=='restore') return false;
        job={previews,cleared:new Set(),finished:false,top:0,savedTop:0};
        this.jobs.set(s.id,job);
        if (starting || !this.selected) this.select(s.id);
      }
      if (s.status==='done' && job.state?.status!=='done') job.finished=true;
      job.state=s;
      // After restart the engine knows the title but the original catalog
      // is gone. Retain labels only in this window, not in local storage.
      for (const item of s.items||[]) {
        if (item.link>0 && item.title && !job.cleared.has(item.link) && !job.previews[item.link-1]?.title) {
          job.previews[item.link-1]={title:item.title,format:item.format,duration:item.duration};
        }
      }
      return true;
    }
    remove(id) {
      if (!this.jobs.delete(id)) return false;
      if (this.selected===id) {
        const jobs=[...this.jobs.values()];
        const next=jobs.find(j=>runningBatch(j.state))||jobs.find(j=>j.state.status!=='done')||jobs[0];
        this.selected=next?.state.id||'';
      }
      return true;
    }
    clear() { this.jobs.clear();this.selected=''; }
  }
  return {preferences,mediaConfig,mediaPresets,validProfileName,preferredAudio,outputLabel,audioLabel,audioMenu,validNaming,namingPreview,namePresets,nameParts,nameKeys,describePlan,parse,droppedLinks,shortcutUrl,size,time,formatSize,describe,qualityLabel,codecLabel,qualityNumbers,formatMenus,canSelect,destinationOptions,Catalog,Batches,runningBatch,remainingItems};
})();
if (typeof module!=='undefined') module.exports=VideoBatch;
