'use strict';

// The desktop view owns the selection. It only sends one-based catalog
// positions and option numbers to the engine, never downloader arguments.
const VideoBatch = (() => {
  const defaults = {concurrency:5,performanceMode:'balanced',quality:'best',theme:'dark',closeAction:'tray',notify:false,biliSession:false,douyinAccess:false,
    audioQuality:'best',autoResolve:false,resolveScope:'selected',autoUpdate:true};
  const subtitleNames={auto:'自动', 'zh-Hans':'简体中文', 'zh-Hant':'繁体中文', en:'英语',ja:'日语',ko:'韩语'};
  const rates=['192','128','64'];
  // Large retry sets use one bit per original picture. Bit zero is 001.
  function missingPictures(item) {
    if (Array.isArray(item.missing)) return item.missing;
    const mask=item.missingMask, count=item.imageCount;
    if (typeof mask!=='string' || !Number.isSafeInteger(count) || count<1 ||
        mask.length!==Math.ceil(count/8)*2 || !/^[0-9a-f]+$/.test(mask)) return [];
    const ids=[];
    for (let i=0;i<mask.length;i+=2) {
      const value=Number.parseInt(mask.slice(i,i+2),16);
      for (let bit=0;bit<8 && i*4+bit<count;bit++) if (value & (1<<bit)) ids.push(i*4+bit+1);
    }
    return ids;
  }
  function subtitleSelection(values) {
    if (!Array.isArray(values)) return [];
    return values.includes('auto')?['auto']:Object.keys(subtitleNames).filter(k=>values.includes(k));
  }
  const dmFormats=['ass','xml','json'];
  const dmSelection=values=>Array.isArray(values)?dmFormats.filter(k=>values.includes(k)):[];
  const audioFormats={m4a:'M4A',mp3:'MP3',flac:'FLAC',wav:'WAV',original:'保留原音轨'};
  const audioFormatLabel=value=>Object.hasOwn(audioFormats,value)?audioFormats[value]:'M4A';
  const hasBiliMedia=item=>!!item.biliAccess || /^(?:bilibili|(?:[\w-]+\.)*bilibili\.com|b23\.tv|哔哩哔哩)$/i.test(item.source||item.platform||'');
  function attachmentLabels(item,p) {
    const dy=item.source==='抖音';
    return [p.cover?'封面':'',dy && p.caption?'文案':'',!dy && p.subtitles?.length?'字幕':'',
      hasBiliMedia(item) && p.danmaku?.length?'弹幕':''].filter(Boolean);
  }
  // Old preferences and unfinished tasks use the primary media type. An
  // explicit image choice overrides its old "video / gallery" default.
  function contentChoices(p) {
    return {video:!p.mode,audio:p.mode==='audio' || !p.mode && p.extraAudio===true,
      images:typeof p.saveImages==='boolean'?p.saveImages:!p.mode};
  }
  // Availability is the union of the selected works, even before resolution.
  // Submission still checks each individual work with applicable().
  function availableContent(items) {
    const works=items.filter(canSelect);
    const video=works.some(i=>!i.imageCount);
    return {video,audio:video,cover:works.length>0,subtitles:works.some(i=>i.source!=='抖音'),
      images:works.some(i=>i.imageCount>0),caption:works.some(i=>i.source==='抖音'),danmaku:works.some(hasBiliMedia)};
  }
  function checkedContent(p) {
    return {...contentChoices(p),cover:p.cover,subtitles:!!p.subtitles?.length,caption:p.caption,danmaku:!!p.danmaku?.length};
  }
  // Retain the language and format presets even with the corresponding box off.
  function withContent(p,checked) {
    const {video,audio,images,cover,subtitles,caption,danmaku}=checked;
    return {...p,mode:video?'':audio?'audio':'extras',extraAudio:video && audio,saveImages:images,
      cover,caption,subtitles:subtitles?p.subtitleLanguages:[],danmaku:danmaku?p.danmakuFormats:[],
      danmakuExternal:danmaku && p.danmakuExternal};
  }
  function applicable(item,p) {
    const main=contentChoices(p);
    return (item.imageCount?main.images:main.video || main.audio) || attachmentLabels(item,p).length>0;
  }
  function hasContent(p) {
    const {video,audio,images}=contentChoices(p);
    return !!(video || audio || images || p.cover || p.caption || p.subtitles?.length || p.danmaku?.length);
  }
  function mp4Conflict(p) {
    return !p.mode && p.videoFormat==='mp4' && ['embed','both'].includes(p.saveMode) &&
      !!p.danmaku?.length && !p.danmakuExternal;
  }
  function videoContainer(p,item) {
    if (p.videoFormat==='mkv' || p.videoFormat==='mp4') return p.videoFormat.toUpperCase();
    if (p.danmaku?.length && (p.saveMode==='embed' || p.saveMode==='both') && (!item || hasBiliMedia(item))) return 'MKV';
    return '';
  }
  function mediaConfig(value={}) {
    const mode=['audio','extras'].includes(value.mode)?value.mode:'';
    const cover=value.cover===true;
    const codec=['H.264','H.265','AV1'].includes(value.codec)?value.codec:'';
    const quality=['1080','720'].includes(value.quality)?value.quality:'best';
    const audioQuality=rates.includes(value.audioQuality)?value.audioQuality:'best';
    // 旧版只保存实际下载的字幕。关闭下载时仍记住语言，不把预选当作启用。
    const subtitles=subtitleSelection(value.subtitles);
    const languages=subtitles.length?subtitles:subtitleSelection(value.subtitleLanguages);
    const videoFormat=['mp4','mkv'].includes(value.videoFormat)?value.videoFormat:'auto';
    const audioFormat=typeof value.audioFormat==='string' && Object.hasOwn(audioFormats,value.audioFormat)?value.audioFormat:'m4a';
    const saveMode=['embed','both'].includes(value.saveMode)?value.saveMode:'separate';
    const danmaku=dmSelection(value.danmaku);
    const formats=danmaku.length?danmaku:dmSelection(value.danmakuFormats);
    const danmakuExternal=value.danmakuExternal===true && videoFormat==='mp4' && saveMode!=='separate' && danmaku.length>0;
    return {mode,extraAudio:!mode && value.extraAudio===true,saveImages:typeof value.saveImages==='boolean'?value.saveImages:null,
      cover,caption:value.caption===true,codec,subtitles,quality,audioQuality,subtitleLanguages:languages.length?languages:['auto'],
      videoFormat,audioFormat,saveMode,danmaku,danmakuFormats:formats.length?formats:['ass'],danmakuExternal,chapters:value.chapters===true};
  }
  function outputFields(value) {
    const {mode,extraAudio,saveImages,cover,caption,codec,subtitles,videoFormat,audioFormat,saveMode,danmaku,danmakuExternal,chapters}=mediaConfig(value);
    const output={mode,cover,...(caption?{caption}:{}),codec:mode?'':codec,subtitles};
    if (saveImages!==null) output.saveImages=saveImages;
    if (extraAudio) output.extraAudio=true;
    if (danmaku.length) output.danmaku=!mode && saveMode==='embed' && !danmakuExternal?['ass']:danmaku;
    if (mode==='audio' || extraAudio) output.audioFormat=audioFormat;
    if (!mode) {
      Object.assign(output,{videoFormat,saveMode});
      if (danmakuExternal) output.danmakuExternal=true;
      if (chapters) output.chapters=true;
    }
    return output;
  }
  function replayFields(row,reuseSpec) {
    if (row.type!=='extras' && (!reuseSpec || (!row.saveMode && !row.audioFormat && !row.videoFormat))) return null;
    const kinds=row.extras||[];
    const subtitles=subtitleSelection(row.subtitles||kinds);
    const danmaku=dmSelection(row.danmaku||kinds.map(k=>k.startsWith('danmaku-')?k.slice(8):''));
    return {cover:row.cover || kinds.includes('cover'),caption:row.caption || kinds.includes('caption'),subtitles,
      danmaku,danmakuExternal:!!row.danmakuExternal,videoFormat:row.videoFormat||'auto',saveMode:row.saveMode||'separate',
      audioFormat:row.audioFormat||'m4a',chapters:!!row.chapters};
  }
  function outputLabel(value,compact=false) {
    const {mode,extraAudio,saveImages,cover,caption,codec,subtitles,audioFormat,saveMode,danmaku,danmakuExternal,chapters}=outputFields(value);
    if (!hasContent(value)) return '未选择下载内容';
    const main=mode==='audio'?(saveImages?'独立音频 ':'仅音频 ')+audioFormatLabel(audioFormat):
      mode==='extras'?(saveImages?'图文原图':'仅附件'):compact?'视频':'视频含声音';
    const video=mode?'':codec||(compact?'':'自动编码');
    const captions=compact?'字幕':'字幕 '+subtitles.map(k=>subtitleNames[k]).join('、');
    const audio=mode!=='extras' && rates.includes(value.audioQuality)?'优先 '+value.audioQuality+' kbps':'';
    const container=mode?'':videoContainer(value);
    const storage=!mode && (cover || subtitles.length || danmaku?.length && !danmakuExternal)?
      saveMode==='embed'?'内嵌':saveMode==='both'?'内嵌并另存':'独立保存':'';
    const comments=danmaku?.length?(danmakuExternal?'弹幕另存':'弹幕')+
      (compact || saveMode==='embed' && !danmakuExternal?'':' '+danmaku.join('/').toUpperCase()):'';
    return [main,container,video,audio,extraAudio?'独立音频 '+audioFormatLabel(audioFormat):'',
      saveImages && mode!=='extras'?'图文原图':'',storage,cover?'封面':'',subtitles.length?captions:'',comments,chapters?'章节':'',
      caption?'抖音文案':''].filter(Boolean).join(' · ');
  }
  const namingExamples={剧名:'星河',集号:'12',标题:'夏日',画质:'1080P',编码:'H.264',序号:'01',
    作者:'小林',发布日期:'2026-06-12',来源:'bilibili',音质:'AAC 192 kbps'};
  const nameKeys=Object.keys(namingExamples);
  const nameField=new RegExp('\\{('+nameKeys.join('|')+')\\}','g');
  function nameParts(value) {
    // split 在奇数位保留捕获的字段名，偶数位是原来的分隔文字。
    const parts=value.split(nameField);
    for (let i=1;i<parts.length;i+=2) parts[i]='{'+parts[i]+'}';
    return parts.filter(Boolean);
  }
  function validNaming(value) {
    if (value==='') return true;
    if (typeof value!=='string' || value.length>80) return false;
    const rest=value.replace(nameField,'');
    return rest!==value && !/[{}\\/:*?"<>|%\p{Cc}\p{Cf}]/u.test(rest);
  }
  function namingPreview(value,settings={},batch=false) {
    const {mode,quality,codec,audioQuality}=typeof settings==='string'?{mode:settings}:settings;
    const prefix=batch && settings.autoNumber && !value.includes('{序号}')?'01 - ':'';
    const audio=audioFormatLabel(settings.audioFormat);
    const ext=mode==='audio'?audio==='保留原音轨'?'.m4a':'.'+audio.toLowerCase():mode==='extras'?'':'.'+(videoContainer(settings)||'MP4').toLowerCase();
    const samples=mode==='audio'?{...namingExamples,画质:'音频',编码:['M4A','保留原音轨'].includes(audio)?'AAC':audio==='WAV'?'PCM':audio}:
      mode==='extras'?{...namingExamples,画质:'附件',编码:'附件',音质:'附件'}:
      {...namingExamples,画质:quality && quality!=='best'?quality+'P':namingExamples.画质,编码:codec||namingExamples.编码};
    if (mode!=='extras' && rates.includes(audioQuality)) samples.音质='AAC '+audioQuality+' kbps';
    if (mode==='extras' && !hasContent(settings)) return '请选择下载内容';
    if (mode==='extras' && settings.saveImages) return prefix+'夏日 / 001.jpg';
    if (!value && mode==='extras') {
      const language=settings.subtitles?.[0];
      return prefix+samples.标题+(settings.cover?'.cover.jpg':settings.caption?'.txt':!language && settings.danmaku?.length?
        '.danmaku.'+settings.danmaku[0]:'.'+(language && language!=='auto'?language:'zh-Hans')+'.srt');
    }
    const stem=prefix+(value||'{标题}').replace(nameField,(_,key)=>samples[key]);
    return stem+ext+(!mode && settings.extraAudio?'、'+stem+(settings.audioFormat==='original'?'（原音轨）':'.'+audio.toLowerCase()):'');
  }
  function preferences(value,legacyUpdate) {
    if (!value || typeof value!=='object') value={};
    const p={...defaults,...mediaConfig(value)};
    if (p.saveImages===null && !hasContent(p)) p.mode='';
    if (['balanced','performance','eco'].includes(value.performanceMode)) p.performanceMode=value.performanceMode;
    if (Number.isInteger(value.concurrency) && value.concurrency>=1 && value.concurrency<=8) p.concurrency=value.concurrency;
    if (Number.isInteger(value.rateKiB) && value.rateKiB>=1 && value.rateKiB<=1048576) p.rateKiB=value.rateKiB;
    p.autoResolve=value.autoResolve===true;
    p.resolveScope=value.resolveScope==='all'?'all':'selected';
    p.autoUpdate=typeof value.autoUpdate==='boolean'?value.autoUpdate:legacyUpdate!=='off';
    if (['system','dark','light'].includes(value.theme)) p.theme=value.theme;
    if (value.closeAction==='exit') p.closeAction='exit';
    const naming=typeof value.naming==='string'?value.naming.trim():'';
    if (naming && validNaming(naming)) p.naming=naming;
    // 升级前的自定义模板不会自动加前缀。保留原有结果，默认命名仍开启。
    p.autoNumber=typeof value.autoNumber==='boolean'?value.autoNumber:!p.naming;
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
    if (!/^(?:(?:www|m|v|live)\.)?douyin\.com$|^(?:www\.)?iesdouyin\.com$|^webcast\.amemv\.com$/.test(u.hostname)) return null;
    const invalid={error:'请粘贴抖音作品或直播间链接，或在「抖音网页」中选取。'};
    if (u.port || u.username || u.password || !/^https?:$/.test(u.protocol)) return invalid;
    if (u.hostname==='webcast.amemv.com') {
      const room=u.pathname.match(/^\/(?:douyin\/)?webcast\/reflow\/([1-9]\d{0,19})\/?$/)?.[1];
      return room && !u.searchParams.has('modal_id') ? {url:'https://webcast.amemv.com/douyin/webcast/reflow/'+room,room} : invalid;
    }
    if (u.hostname==='v.douyin.com') {
      const code=u.pathname.match(/^\/([A-Za-z0-9_-]{1,64})\/?$/)?.[1];
      return code ? {url:'https://v.douyin.com/'+code+'/'} : invalid;
    }
    // 关注和推荐页的 anchor_id 是主播标识。检索和去重只使用路径里的房间号。
    const room=u.hostname==='live.douyin.com' ? u.pathname.match(/^\/([1-9]\d{0,19})\/?$/)?.[1] :
      u.pathname.match(/^\/(?:(?:share|follow|root)\/)?live\/([1-9]\d{0,19})\/?$/)?.[1];
    if (room && !u.searchParams.has('modal_id')) return {url:'https://live.douyin.com/'+room,room};
    if (u.hostname==='live.douyin.com') return invalid;
    const work=u.pathname.match(/^\/(?:share\/)?(video|note)\/([1-9]\d{0,19})\/?$/),path=work?.[2];
    const modal=u.searchParams.get('modal_id');
    if (!path && /^\/(?:(?:share\/)?(?:note|video|live)|(?:follow|root)\/live)(?:\/|$)/.test(u.pathname) ||
        u.searchParams.getAll('modal_id').some(value=>value!==modal) || path && modal!==null && path!==modal) return invalid;
    const id=path||modal;
    return douyinID(id) ? {url:(work?.[1]==='note'?douyinOrigin+'/note/':douyinBase)+id,id} : invalid;
  }

  // Keep the part selector, never the share/tracking parameters. The API
  // resolves av aliases to a BV and CID before the final catalog merge.
  function workPage(id,params) {
    if (!/^(?:BV[A-Za-z0-9]{10}|av[1-9]\d{0,15})$/i.test(id)) return null;
    const parts=params.getAll('p');
    if (parts.length>1 || parts.length && !/^[1-9]\d{0,8}$/.test(parts[0])) return null;
    const prefix=id[0].toLowerCase()==='b'?'BV':'av';
    return new URL('https://www.bilibili.com/video/'+prefix+id.slice(2)+(parts.length?'?p='+parts[0]:''));
  }
  function parse(input,onLink) {
    if (input.length>100000) return {error:'输入过长，请分批添加链接。'};
    const invalidLines=[], lines=input.split(/\r\n?|\n/);
    const urls=new Set(),works=new Map();
    let duplicates=0, lists=0, hasBili=false, hasDouyin=false, hasLive=false;
    for (const [index,line] of lines.entries()) {
      // Consume whole web addresses first so IDs in a URL never produce
      // an extra search. Accept share text and punctuation around IDs.
      const found=line.matchAll(/https?:\/\/[^\s<>"'“”‘’【】。，；、！？）]+|(?<![a-z0-9_/.])(?:bv|av)[a-z0-9_?&=#%+-]*/ig);
      const bad=()=>{if (invalidLines.at(-1)!==index+1) invalidLines.push(index+1);};
      for (const match of found) {
        let link=match[0];
        if (!/^https?:/i.test(link)) {
          if (/^av[a-z]{4,}$/i.test(link) && line.trim()!==link) continue;
          const [id,query]=link.split(/\?(.*)/s);
          const page=workPage(id,new URLSearchParams(query));
          if (!page || query!==undefined && !/^p=\d+$/.test(query)) {bad();continue;}
          link=page.href;
        }
        // 仅在抖音短链后剥离紧贴的分享文案。
        link=link.replace(/^(https?:\/\/v\.douyin\.com\/[a-z\d_-]{1,64}\/?)(?:复制|打开|长按|点击)[\s\S]*$/i,'$1');
        link=link.replace(/[\].,;]+$/, '');
        // 聊天应用可能复制出 [网址](网址)。仅合并完全相同的抖音网址。
        if (line[match.index-1]==='[' && /^https?:\/\/(?:(?:www|m|v|live)\.)?douyin\.com\//i.test(link)) {
          const end=link.indexOf('](');
          if (end>0) {
            if (end>8192 || link.slice(end+2)!==link.slice(0,end)+')') return {error:'请直接粘贴抖音作品或直播间的网址。'};
            link=link.slice(0,end);
          }
        }
        if (link.endsWith(')') && !link.includes('(')) link=link.slice(0,-1);
        if (link.includes('\\')) return {error:'链接格式不正确，请检查后重试。'};
        let u;
        try { u=new URL(link); } catch { return {error:'链接格式不正确，请检查后重试。'}; }
        if (u.username || u.password || !u.hostname || u.href.length>8192)
          return {error:'请使用不含账号密码且长度不超过 8192 的链接。'};
        if (!u.port && /^(?:(?:www|m)\.)?bilibili\.com$/.test(u.hostname) && /^\/video\/(?:bv|av)/i.test(u.pathname)) {
          u=workPage(u.pathname.slice(7).replace(/\/$/,''),u.searchParams);
          if (!u) {bad();continue;}
        }
        if (u.hostname==='live.bilibili.com') {
          const id=u.pathname.match(/^\/(?:h5\/|blanc\/)?([1-9]\d{0,18})\/?$/)?.[1];
          if (!id || u.port) return {error:'请粘贴完整的 bilibili 直播间链接。'};
          u=new URL('https://live.bilibili.com/'+id);
          hasLive=true;
        } else if (u.hostname==='b23.tv' && !u.port && /^\/[\w-]{1,64}\/?$/.test(u.pathname)) {
          u=new URL('https://b23.tv'+u.pathname.replace(/\/$/,''));
        }
        const dy=douyinLink(u);
        if (dy?.error) return dy;
        if (dy) {
          hasDouyin=true;u=new URL(dy.url);
          if (dy.room) hasLive=true;
          if (dy.id && !works.has(dy.id)) works.set(dy.id,u.href);
        }
        const href=works.get(dy?.id)||u.href;
        onLink?.(index,match,href);
        if (urls.has(href)) {duplicates++; continue;}
        urls.add(u.href);
        if (urls.size>50) return {error:'一次最多检索 50 个链接，请分批添加。'};
        if (biliPage(u)) hasBili=true;
        if (!/^[1-9]\d{0,6}$/.test(u.searchParams.get('page')) &&
            (u.searchParams.has('list') || /\/(?:channels?|users?|model|pornstar|playlists?|collections?|albums?)(?:\/|$)|\/@[^/]+/i.test(u.pathname))) lists++;
      }
    }
    const warning=invalidLines.length?'第 '+invalidLines.join('、')+' 行的 BV、av 号或分 P 编号无效。':'';
    if (!urls.size) return {error:warning||'请添加 BV、av 号或以 http:// 或 https:// 开头的链接。',invalidLines,hasBili:false};
    const page=urls.size===1 && new URL([...urls][0]).searchParams.get('page');
    const hint=`已识别 ${urls.size} 个链接` +
      (duplicates ? `，已合并 ${duplicates} 个重复链接` : /^[1-9]\d{0,6}$/.test(page) ? `，将检索第 ${page} 页` : '');
    return {urls:[...urls], duplicates, hasBili, hasDouyin, hasLive, warning, invalidLines, hint:lists ? hint+' · 含 '+lists+' 个列表' : hint};
  }
  // The catalog holds normalized URLs. Match them with the original tokens,
  // including duplicates, without rewriting a skipped share or invalid ID.
  function remainingDraft(input,submitted) {
    if (!submitted?.length) return input;
    const urls=new Set(submitted),keep=new Set(),cuts=new Map();
    const parsed=parse(input,(i,match,href)=>{
      if (!urls.has(href)) {keep.add(i);return;}
      if (!cuts.has(i)) cuts.set(i,[]);
      cuts.get(i).push([match.index,match.index+match[0].length]);
    });
    if (parsed.error) return input;
    for (const n of parsed.invalidLines) keep.add(n-1);
    const remaining=[];
    for (const [i,line] of input.split(/\r\n?|\n/).entries()) {
      if (!keep.has(i)) continue;
      if (!cuts.has(i)) {remaining.push(line);continue;}
      let offset=0,rest='';
      for (const [start,end] of cuts.get(i)) {
        rest+=line.slice(offset,start);
        offset=end;
      }
      remaining.push((rest+line.slice(offset)).trim());
    }
    return remaining.join('\n');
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
  function numberedLabels(entries,kind) {
    const counts=new Map();
    entries.forEach(({label})=>counts.set(label,(counts.get(label)||0)+1));
    entries.forEach(entry=>{
      if (!entry.label) entry.label=kind+' '+entry.number;
      else if (counts.get(entry.label)>1) entry.label+=' · '+kind+' '+entry.number;
    });
    return entries;
  }
  function audioMenu(tracks) {
    return numberedLabels(tracks.map((f,i)=>({number:i+1,label:audioLabel(f)})),'音轨');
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
    const partial=p.matches?.some(m=>m.savedPart==='video'||m.savedPart==='audio');
    const duplicates=p.skipped?.length?'将跳过 '+p.skipped.length+' 项':saved?(partial?'有 '+saved+' 项存在已保存的文件':'已保存 '+saved+' 项'):'';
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
  // 预检和提交只需归一化选中的一档。菜单使用同一规则，始终返回引擎的原编号。
  function qualityNumber(options,i,known) {
    if (!options[i].codec) {
      const label=qualityLabel(options[i]);
      const index=known?known.get(label):options.findIndex(f=>f?.codec && qualityLabel(f)===label);
      if (index>=0) i=index;
    }
    const f=options[i];
    if (f.size || !f.height) return i+1;
    const match=options.findIndex(other=>other?.size && other.ext===f.ext && other.height===f.height &&
      other.codec===f.codec && other.fps===f.fps && other.audioCodec===f.audioCodec && other.audioRate===f.audioRate &&
      other.bitrate===f.bitrate && !!other.video===!!f.video &&
      (!f.width || !other.width || other.width===f.width));
    return match<0 ? i+1 : match+1;
  }
  function qualityNumbers(options) {
    if (!options?.length) return [];
    // 菜单需要所有档位。倒序填表，保留每个分辨率下第一个能识别编码的选项。
    let known;
    if (options.some(f=>!f.codec)) {
      known=new Map();
      for (let i=options.length-1;i>=0;i--) {
        if (options[i]?.codec) known.set(qualityLabel(options[i]),i);
      }
    }
    return options.map((_,i)=>qualityNumber(options,i,known));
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
      const entry={number,key,f};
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
    const variants=available.map(({number,key,f})=>{
      const label=[f.codec,!current?key:'',f.fps?f.fps+' fps':''];
      const peers=available.filter(e=>e.number!==number && e.f.codec===f.codec && e.f.fps===f.fps && e.key===key);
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
    return {qualities,variants:numberedLabels(variants,'规格')};
  }
  const canSelect=item=>!item.readOnly && item.status!=='preview' && item.status!=='protected' && item.status!=='live' && !item.liveID;
  function coverLabel({count=0,total=0,pending=0,active=''}={}) {
    const running={queued:'排队中',downloading:'下载中',paused:'已暂停',reconnecting:'等待网络'}[active];
    const progress=count?'已下载 '+count+(total>=count?'/'+total:''):'';
    const complete=!!(count && count===total && !pending && !running);
    const label=running || (complete?'已下载':progress) || (pending?'待核实':'');
    if (!label) return null;
    const description=[running,progress,pending?'有文件暂时无法核实，请连接原磁盘后刷新。':''].filter(Boolean).join(' · ');
    return {label,complete,description};
  }
  function destinationOptions(folder,recentFolders=[],picked='') {
    const options=[{folder}];
    const seen=new Set([folder?.toLowerCase()]);
    recentFolders.forEach((path,index)=>{
      if (!path || seen.has(path.toLowerCase())) return;
      seen.add(path.toLowerCase());
      options.push({folder:path,recentFolder:index+1});
    });
    if (picked && picked.toLowerCase()===folder?.toLowerCase()) options[0].usePickedFolder=true;
    else if (picked && !seen.has(picked.toLowerCase())) options.splice(1,0,{folder:picked,usePickedFolder:true});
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
      this.searchID='';
      this.restored=false;
      this.selectionSaved=false;
      this.edited=false;
      this.stale=new Set();
      this.sessionChanged=false;
      this.resetAutomatic();
    }
    resetAutomatic() {
      this.autoPaused=false;
      this.autoRunning=false;
      this.attempted=new Set();
    }
    stopAutomatic() { this.autoPaused=true; }
    // A manual retry must not wipe the quality or audio track of a successful
    // neighbour. After an account change, explicitly refresh the full selection.
    retryTargets() {
      if (this.sessionChanged || this.phase==='resolving') return null;
      const remaining=this.items.filter(i=>this.selected.has(i.link) && canSelect(i) &&
        (i.status!=='resolved' || this.stale.has(i.link)));
      return remaining.some(i=>this.interrupted || i.status==='error') ? remaining : null;
    }
    manualResolution(prefs) {
      const retry=this.retryTargets();
      if (!retry) return this.resolution(prefs);
      const links=new Set(retry.map(i=>i.link));
      return this.resolution(prefs,false,i=>links.has(i.link));
    }
    ownsDraft(value,revision) {
      return !this.restored && this.initialText!==undefined && this.initialText===value && this.draftRevision===revision;
    }
    autoResolution(prefs) {
      if (this.restored || !prefs.autoResolve || this.autoPaused || this.sessionChanged) return null;
      const req=this.resolution(prefs,prefs.resolveScope==='all',
        item=>item.status==='pending' && !this.attempted.has(item.link));
      if (req) for (const n of req.selected) this.attempted.add(n);
      return req;
    }
    audioResolution(prefs) {
      if (prefs.mode==='extras' || !rates.includes(prefs.audioQuality)) return null;
      return this.resolution(prefs,false,item=>!item.imageCount && item.status==='pending');
    }
    downloadResolution(prefs) {
      if (!this.restored) return this.audioResolution(prefs);
      return this.resolution(prefs,false,item=>item.status!=='resolved' || this.stale.has(item.link));
    }
    needsVerification() {
      return this.restored && this.items.some(i=>this.selected.has(i.link) && (i.status!=='resolved' || this.stale.has(i.link)));
    }
    accountChanged() {
      this.sessionChanged=true;
      // A later single-row verification cannot validate any of the other
      // formats that were obtained under a different account.
      if (this.restored) for (const item of this.items) {
        if (item.status==='resolved' || this.resolving.has(item.link)) this.stale.add(item.link);
      }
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
      if (s.searchID) this.searchID=s.searchID;
      if (s.restored) this.restored=true;
      if (s.selectionSaved) this.selectionSaved=true;
      const starting=s.phase==='resolving' && this.phase!==s.phase;
      const initial=s.phase==='results' && (!this.phase || this.phase==='searching');
      if (starting) {
        this.sessionChanged=false;
        const fields=['biliAccess','options','audioTracks','preferred','resolvedQuality','pickChanged','originalFormat','originalAudio'];
        for (const link of this.resolving) {
          this.stale.delete(link);
          const item=this.items[link-1];
          this.choices.delete(link);
          this.audioChoices.delete(link);
          Object.assign(item,{status:'pending',message:'',size:0,height:0,estimated:false,attempt:0});
          for (const key of fields) delete item[key];
        }
      }
      const {phase,quality,total,completed,warning}=s;
      this.interrupted=phase==='results' && this.phase==='resolving';
      this.retryRound=phase==='resolving' ? Math.max(0,(s.attempt||1)-1) : 0;
      if (phase!=='resolving') {
        this.resolving.clear();
        this.autoRunning=false;
      }
      Object.assign(this,{phase,total,completed,warning});
      for (const item of s.items || []) {
        if (item.preferred) item.resolvedQuality=quality;
        this.items[item.link-1]=item;
        if (item.originalFormat && item.options?.[item.originalFormat-1]) this.choices.set(item.link,item.originalFormat);
        if (item.originalAudio && item.audioTracks?.[item.originalAudio-1]) this.audioChoices.set(item.link,item.originalAudio);
        if (!canSelect(item)) {
          this.selected.delete(item.link);
          this.choices.delete(item.link);
          this.audioChoices.delete(item.link);
        }
      }
      // The search streams multiple chunks. A stopped resolution also returns
      // to results, but must never reapply the original episode selections.
      if (initial) {
        if (!this.restored) {
          // The current batch supplies the redirect target for short links.
          // A lone direct URL is also unambiguous on older engine versions.
          const direct=this.urls?.length===1 && /^https:\/\/www\.douyin\.com\/(video|note)\/(\d+)$/.exec(this.urls[0]);
          const target=s.retryDouyin||(direct?{kind:direct[1],id:direct[2]}:null);
          if (target && ['note','video'].includes(target.kind) && /^\d{1,20}$/.test(target.id))
            this.retryDouyin={kind:target.kind,id:target.id};
        }
        this.collection=s.collection||null;
        const first=this.items[0]?.source;
        this.commonSource=first && (this.collection || this.items.length>1) &&
          this.items.every(item=>item.source===first)?first:'';
        if (!this.restored || this.selectionSaved) this.setVisible(this.items.filter(item=>item.preselected),true);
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
      let previews=0,protectedCount=0;
      const seen=new Set();
      this.items.forEach(({status,readOnly,biliAccess})=>{
        if (status==='preview') previews++;
        if (status==='protected' && !readOnly) protectedCount++;
        if (biliAccess) seen.add(biliAccess);
      });
      const access=['mismatch','guest','public','unknown','login'].find(a=>seen.has(a));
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
      if (!options?.length) return 0;
      const custom=this.choices.get(link)-1;
      if (options[custom]) return qualityNumber(options,custom);
      if (item.resolvedQuality===quality && options[preferred-1] &&
          (!codec || options[preferred-1].codec===codec)) return qualityNumber(options,preferred-1);
      const limit=quality==='best' ? Infinity : Number(quality);
      let index=-1;
      for (let i=0;i<options.length;i++) {
        const f=options[i];
        if (!f || codec && f.codec!==codec) continue;
        index=i;
        if (!f.height || (f.edge||f.height)<=limit) break;
      }
      return index<0?0:qualityNumber(options,index);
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
    selectionRequest() {
      // Filters never limit what is saved. An empty array explicitly clears all.
      return {id:this.id,selected:[...this.selected],formats:Object.fromEntries(this.choices),
        audioTracks:Object.fromEntries(this.audioChoices)};
    }
    setVisible(rows,checked) {
      for (const item of rows) {
        if (checked && canSelect(item)) this.selected.add(item.link);
        else this.selected.delete(item.link);
      }
    }
    statusRequest(prefs,ticket) {
      const {quality,audioQuality}=prefs;
      const request={...outputFields(prefs),id:this.id,ticket,quality,formats:{},audioTracks:{}};
      if (request.mode==='extras') return request;
      for (const item of this.items) {
        if (!canSelect(item) || item.status!=='resolved' || item.imageCount) continue;
        const n=request.mode?0:this.choice(item,quality,request.codec);
        if (n) request.formats[item.link]=n;
        const track=this.audioChoice(item,n,request.mode,audioQuality);
        if (track) request.audioTracks[item.link]=track;
      }
      return request;
    }
    pickRange(visible,link,checked,shift) {
      const end=visible.findIndex(row=>row.link===link);
      if (end<0 || !canSelect(visible[end])) return [];
      const start=shift && this.selected.has(this.anchor)?
        visible.findIndex(row=>row.link===this.anchor && canSelect(row)):-1;
      const rows=start<0?[visible[end]]:visible.slice(Math.min(start,end),Math.max(start,end)+1).filter(canSelect);
      this.setVisible(rows,start>=0 || checked);
      if (start<0) this.anchor=checked?link:0;
      return rows;
    }
    filter(text) {
      const term=text.trim().toLowerCase();
      if (term && this.collection?.title.toLowerCase().includes(term)) {
        // Prefer the actual part titles if the same word occurs in the
        // shared heading. Searching just for a series still finds its rows.
        const episodes=this.items.filter(item=>this.rowLabel(item).title.toLowerCase().includes(term));
        if (episodes.length) return episodes;
      }
      return term ? this.items.filter(item=>[item.title,item.author,item.series,item.source,item.format,item.liveID].some(s=>s?.toLowerCase().includes(term))) : this.items;
    }
    submission(options,{action='startSelected',repeat,duplicates,matches,revision,skip,repeatPolicy=options.repeatPolicy,usePickedFolder,recentFolder,rememberFolder,pinDefault}={}) {
      if (!this.selected.size || !['results','resolved'].includes(this.phase) || this.needsVerification()) return null;
      const {quality,concurrency,notify,naming}=options;
      const output=outputFields(options);
      if (mp4Conflict(output)) return null;
      const selected=[], formats={}, audioTracks={}, previews=[];
      // Only reindex the previews. The engine must see every original row and
      // check the current receipt before applying the user's skip decision.
      if (repeat==='partial' && (!revision || !Array.isArray(skip))) return null;
      const skipped=repeat==='skip'?new Set(duplicates):repeat==='partial'?new Set(skip):null;
      const partial=new Map();
      for (const m of matches||[]) {
        if ((skipped?.has(m.link) || !repeat && repeatPolicy==='match' && m.status==='same') &&
            (m.savedPart==='video' || m.savedPart==='audio')) partial.set(m.link,m.savedPart);
      }
      for (const item of this.items) {
        const {link,title,thumbnail,duration,format}=item;
        if (!canSelect(item) || !this.selected.has(link)) continue;
        if (!applicable(item,output)) continue;
        const chosen=output.mode || item.imageCount?0:this.choice(item,quality,output.codec);
        if (chosen) formats[link]=chosen;
        const audio=item.imageCount?0:this.audioChoice(item,chosen,output.mode,options.audioQuality);
        if (audio) audioTracks[link]=audio;
        selected.push(link);
        if (action==='startSelected' && (!skipped?.has(link) || partial.has(link))) {
          const album=item.imageCount && contentChoices(output).images;
          const media=item.imageCount?(album?'图文':'附件'):output.mode==='audio'||partial.get(link)==='video'?audioFormatLabel(output.audioFormat):output.mode==='extras'?'附件':
            videoContainer(output,item)||(chosen?item.options[chosen-1].ext:format);
          previews.push({original:link,title,thumbnail,duration,format:media,...(album?{imageCount:item.imageCount}:{})});
        }
      }
      if (!selected.length) return null;
      const request={action,id:this.id,selected,quality,concurrency,notify,...output};
      if (recentFolder!==undefined) {
        if (!Number.isSafeInteger(recentFolder) || recentFolder<1 || usePickedFolder) return null;
        request.recentFolder=recentFolder;
      } else if (usePickedFolder) request.usePickedFolder=true;
      if (action==='startSelected' && rememberFolder && (usePickedFolder || recentFolder || pinDefault)) request.rememberFolder=true;
      if (!output.mode) request.formats=formats;
      if (Object.keys(audioTracks).length) request.audioTracks=audioTracks;
      if (naming) request.naming=naming;
      if (selected.length>1 && typeof options.autoNumber==='boolean') request.autoNumber=options.autoNumber;
      if (['ask','match','copy'].includes(repeatPolicy)) request.repeatPolicy=repeatPolicy;
      if (repeat) Object.assign(request,{repeat,duplicates});
      if (repeat && revision) request.revision=revision;
      if (repeat==='partial') request.skip=skip;
      return {request,previews};
    }
  }
  const runningBatch=state=>['queued','preparing','downloading','merging','retrying','reconnecting','pausing','cancelling'].includes(state.status);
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
  return {preferences,mediaConfig,contentChoices,availableContent,checkedContent,withContent,hasContent,applicable,outputFields,mp4Conflict,hasBiliMedia,attachmentLabels,audioFormatLabel,videoContainer,replayFields,
    preferredAudio,outputLabel,audioLabel,audioMenu,validNaming,namingPreview,nameParts,nameKeys,describePlan,parse,remainingDraft,droppedLinks,shortcutUrl,size,time,formatSize,describe,qualityLabel,codecLabel,qualityNumbers,formatMenus,canSelect,coverLabel,destinationOptions,Catalog,Batches,runningBatch,remainingItems,missingPictures};
})();
if (typeof module!=='undefined') module.exports=VideoBatch;
