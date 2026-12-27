'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const {parse,droppedLinks,shortcutUrl,preferences,Catalog,size,formatSize,describe,time,qualityNumbers}=require('../web/model.js');

test('保存逐项勾选和手动规格，重开仍需核验，不重复套用或自动联网',()=>{
  const c=new Catalog('session');
  c.update({id:c.id,phase:'searching',searchID:'saved',restored:true,selectionSaved:true,items:[
    {link:1,status:'pending'}, {link:2,status:'pending',preselected:true}, {link:3,status:'live',liveID:'7',readOnly:true,preselected:true}
  ]});
  c.update({id:c.id,phase:'results',restored:true,selectionSaved:true});
  assert.deepEqual([...c.selected],[2]);
  assert.equal(c.autoResolution(preferences({autoResolve:true})),null);
  assert.equal(c.needsVerification(),true);
  assert.deepEqual(c.selectionRequest(),{id:'session',selected:[2],formats:{},audioTracks:{}});
  c.update({id:c.id,phase:'resolving'});
  c.update({id:c.id,phase:'resolved',items:[{link:2,status:'resolved',options:[{},{}],originalFormat:2,audioTracks:[{}],originalAudio:1}]});
  c.selected.clear();
  assert.deepEqual(c.selectionRequest(),{id:'session',selected:[],formats:{2:2},audioTracks:{2:1}});
  c.update({id:c.id,phase:'results',restored:true,selectionSaved:true});
  assert.equal(c.selected.size,0);
});
test('大图集补图编号保持一一对应，兼容旧的缺图数组',()=>{
  const {missingPictures}=require('../web/model.js');
  assert.deepEqual(missingPictures({imageCount:4,missing:[2,4]}),[2,4]);
  assert.deepEqual(missingPictures({imageCount:10,missingMask:'8203'}),[2,8,9,10]);
  const count=5000,mask='fe'+'ff'.repeat(623)+'80';
  const numbers=missingPictures({imageCount:count,missingMask:mask});
  assert.deepEqual(numbers.slice(0,2),[2,3]);
  assert.deepEqual(numbers.slice(-2),[4992,5000]);
  assert.equal(numbers.length,4992);
  for(const value of [null,'','ff','z003','ffff00'])assert.deepEqual(missingPictures({imageCount:10,missingMask:value}),[]);
});

test('图文和视频混合提交，文案可单独保存，直播间不能作为普通作品提交',()=>{
  const {outputLabel,namingPreview,mediaConfig}=require('../web/model.js');
  const c=new Catalog('works');
  c.update({id:c.id,phase:'results',items:[
    {link:1,title:'日落',source:'抖音',author:'小海',format:'图文',imageCount:4,status:'resolved',preselected:true},
    {link:2,title:'晚霞',source:'抖音',format:'MP4',status:'resolved',preselected:true},
    {link:3,title:'傍晚',source:'抖音',format:'直播',status:'live',preselected:true}
  ]});
  const p=preferences({caption:true});
  const {request,previews}=c.submission(p);
  assert.deepEqual(request.selected,[1,2]);
  assert.equal(previews[0].imageCount,4);
  assert.equal(request.caption,true);
  assert.equal(c.filter('小海').length,1);
  const text=preferences({...p,mode:'extras'});
  assert.equal(c.submission(text).request.mode,'extras');
  assert.equal(namingPreview('',text),'夏日.txt');
  assert.match(outputLabel(text),/抖音文案/);
  assert.equal(preferences({...text,...mediaConfig()}).caption,false);
});

test('media bandwidth survives preferences, zero disables the limit',()=>{
  assert.equal(preferences({rateKiB:2048,concurrency:3}).rateKiB,2048);
  for (const rateKiB of [0,-1,1.5,1048577,NaN,'1024',true]) {
    assert.equal(preferences({rateKiB}).rateKiB,undefined);
  }
});

test('URL recognition, ordering, deduplication, page selection and input bounds',()=>{
  const p=parse('复制这个链接 https://test.invalid/list?page=4&x=1。https://test.invalid/list?page=4&x=1');
  assert.deepEqual(p.urls,['https://test.invalid/list?page=4&x=1']);
  assert.equal(p.duplicates,1);
  assert.match(parse('http://x.test/path?page=9').hint,/第 9 页/);
  assert.deepEqual(parse('http://t.test/a(b) https://t.test/视频)').urls,
    ['http://t.test/a(b)','https://t.test/%E8%A7%86%E9%A2%91']);
  for (const value of ['ftp://site.test','file:///tmp/video','something','https://x.test/a\\b','http://one:two@t.test/x',
    'https://a.test/'+'x'.repeat(8193),'x'.repeat(100001)]) assert.ok(parse(value).error);
  const urls=Array.from({length:51},(_,i)=>'https://example.test/'+i);
  assert.ok(parse(urls.join('\n')).error);
  assert.equal(parse(urls.slice(0,50).join('\n')).urls.length,50);
});
test('Web drops prefer the URI list, ignore comments and fall back to shared text',()=>{
  const url='https://www.bilibili.com/bangumi/play/ss1177?spm_id_from=333.1387.0.0';
  const other='https://example.test/2#t=1';
  const drop=(uris,plain)=>droppedLinks({getData:t=>({'text/uri-list':uris,'text/plain':plain})[t]||''});
  assert.equal(drop('# https://ignored.test/\r\n'+url+'\r\n',url),url);
  assert.deepEqual(parse(drop(url+'\nfile:///test\n'+other,url)).urls,[url,other]);
  assert.equal(drop('file:///tmp/name.url',url),url);
  assert.deepEqual(parse(drop('', '分享链接 '+url)).urls,[url]);
  assert.equal(drop('file:///tmp/links.txt','C:\\links.txt'),'');
  assert.ok(parse(drop(Array.from({length:51},(_,i)=>other+i).join('\n'),url)).error);
});
test('Internet shortcuts only contribute their HTTP(S) target, never metadata',()=>{
  const url='https://example.test/a?x=1&y=2#top';
  const prefix='[InternetShortcut]\r\nIconFile=https://ignored.test/\r\n';
  assert.equal(shortcutUrl(prefix+'URL='+url+'\r\n'),url);
  assert.equal(shortcutUrl('[Other]\nURL=file:///etc\n[internetshortcut]\nurl = '+url),url);
  for (const invalid of ['file:///test','javascript:open("https://example.test")','data:text/plain,https://test.invalid/','ftp://test','x https://test'])
    assert.equal(shortcutUrl(prefix+'URL='+invalid),'');
  assert.equal(shortcutUrl(prefix+'[Other]\nURL='+url),'');
  assert.equal(shortcutUrl('URL='+url),'');
  assert.ok(parse(shortcutUrl(prefix+'URL=https://user:pass@test.invalid/')).error);
});
test('Preferences reject invalid or untrusted values',()=>{
  const defaults={concurrency:5,performanceMode:'balanced',quality:'best',theme:'dark',closeAction:'tray',notify:false,biliSession:false,douyinAccess:false,mode:'',cover:false,caption:false,subtitles:[],codec:'',
    extraAudio:false,saveImages:null,subtitleLanguages:['auto'],audioQuality:'best',autoResolve:false,resolveScope:'selected',autoUpdate:true,autoNumber:true,
    videoFormat:'auto',audioFormat:'m4a',saveMode:'separate',chapters:false,danmaku:[],danmakuFormats:['ass'],danmakuExternal:false};
  assert.deepEqual(preferences(null),defaults);
  assert.deepEqual(preferences({concurrency:9,quality:'4K',theme:'alt',notify:'true',biliSession:'yes',extraAudio:'true',saveImages:1}),defaults);
  const set={...defaults,concurrency:8,quality:'1080',theme:'system',closeAction:'exit',notify:true,biliSession:true,douyinAccess:true,extraAudio:true,saveImages:false};
  assert.deepEqual(preferences(set),set);
  assert.deepEqual(preferences({...set,access:'login',account:'example'}),set);
});
test('批量编号即时保存，预检和提交一致，旧自定义模板沿用原命名',()=>{
  const {namingPreview}=require('../web/model.js');
  const c=new Catalog('numbering');
  c.update({id:c.id,phase:'results',items:[{link:1,title:'海边',preselected:true},{link:2,title:'天空',preselected:true}]});
  assert.equal(preferences({autoNumber:'false'}).autoNumber,true);
  assert.equal(preferences({naming:'{作者}-{标题}'}).autoNumber,false);
  for(const autoNumber of [true,false]) {
    const restored=preferences(JSON.parse(JSON.stringify(preferences({autoNumber}))));
    assert.equal(restored.autoNumber,autoNumber);
    for (const action of ['plan','startSelected']) {
      const {request}=c.submission(restored,{action});
      assert.equal(request.autoNumber,autoNumber);
      assert.deepEqual(request.selected,[1,2]);
    }
    assert.equal(namingPreview('',restored),'夏日.mp4');
    assert.equal(namingPreview('',restored,true),autoNumber?'01 - 夏日.mp4':'夏日.mp4');
    assert.equal(namingPreview('{标题}_{序号}',restored,true),'夏日_01.mp4');
    assert.equal(namingPreview('{标题} {画质}',restored,true),(autoNumber?'01 - ':'')+'夏日 1080P.mp4');
    assert.equal(namingPreview('',{...restored,mode:'audio'},true),(autoNumber?'01 - ':'')+'夏日.m4a');
    assert.equal(namingPreview('',{...restored,mode:'extras',cover:true},true),(autoNumber?'01 - ':'')+'夏日.cover.jpg');
  }
});
test('关闭行为仅接受显式退出，旧配置与无效值都隐藏到托盘',()=>{
  for (const closeAction of [undefined,null,0,true,'tray','EXIT','quit',['exit']])
    assert.equal(preferences({theme:'light',closeAction}).closeAction,'tray');
  const legacy=preferences({notify:true,theme:'light'});
  assert.equal(legacy.closeAction,'tray');
  assert.deepEqual(preferences({...legacy,closeAction:'exit'}),{...legacy,closeAction:'exit'});
});
test('下载内容偏好仅保留有效编码和字幕，自动模式与手选语言互斥',()=>{
  const {outputLabel}=require('../web/model.js');
  const original=preferences();
  assert.deepEqual(preferences({mode:'video',cover:'yes',subtitles:['de','__proto__'],codec:'H.266'}),original);
  assert.deepEqual(preferences({mode:'extras',subtitles:'auto'}),original);
  assert.deepEqual(preferences({mode:'extras',cover:true,codec:'AV1'}),{...original,mode:'extras',cover:true,codec:'AV1'});
  const audio=preferences({mode:'audio',subtitles:['zh-Hans','auto','en'],codec:'H.265'});
  assert.deepEqual(audio,{...original,mode:'audio',codec:'H.265',subtitles:['auto']});
  assert.match(outputLabel(audio),/仅音频.*M4A.*自动/);
  assert.doesNotMatch(outputLabel(audio),/H\.265/);
  const p=preferences({subtitles:['ja','ko','en','zh-Hant','zh-Hans','en'],cover:true,codec:'H.264'});
  assert.deepEqual(p.subtitles,['zh-Hans','zh-Hant','en','ja','ko']);
  assert.deepEqual(p.subtitleLanguages,['zh-Hans','zh-Hant','en','ja','ko']);
  assert.match(outputLabel(p),/H\.264.*封面.*简体中文.*繁体中文.*英语.*日语.*韩语/);
});
test('媒体格式仅接受白名单，未开启的弹幕记住格式但不发给引擎',()=>{
  const {outputFields,mediaConfig}=require('../web/model.js');
  const p=preferences({videoFormat:'mov',audioFormat:'toString',saveMode:'raw',chapters:1,danmaku:['__proto__','js']});
  assert.deepEqual(p,preferences());
  const formats=preferences({danmakuFormats:['json','xml','xml','x']});
  assert.deepEqual(formats.danmakuFormats,['xml','json']);
  assert.equal(outputFields(formats).danmaku,undefined);
  assert.deepEqual(preferences({...formats,...mediaConfig()}),preferences());
});
test('确认窗按可下载作品取并集，隐藏的默认勾选不会进入本批请求',()=>{
  const {availableContent,checkedContent,withContent,hasContent}=require('../web/model.js');
  const items=[{source:'www.bilibili.com'},{source:'抖音'},{source:'抖音',imageCount:3},{source:'example.org'}];
  const ignored=[{source:'抖音',readOnly:true,imageCount:1},{biliAccess:'public',liveID:'1'},{status:'protected'}];
  const keys=flags=>Object.keys(flags).filter(k=>flags[k]);
  assert.deepEqual(keys(availableContent(ignored)),[]);
  const all=availableContent(items);
  assert.equal(keys(all).length,7);
  const defaults=withContent(preferences({subtitleLanguages:['en'],danmakuFormats:['xml']}),all);
  const expected=[
    ['video','audio','cover','subtitles','danmaku'],['video','audio','cover','caption'],
    ['cover','images','caption'],['video','audio','cover','subtitles']
  ];
  for (const [i,item] of items.entries()) {
    const visible=availableContent([item,...ignored]);
    const batch=withContent(defaults,visible);
    assert.deepEqual(new Set(keys(checkedContent(batch))),new Set(expected[i]));
    assert.deepEqual(batch.subtitles,visible.subtitles?['en']:[]);
    assert.deepEqual(batch.danmaku,visible.danmaku?['xml']:[]);
    assert.equal(hasContent(withContent(batch,availableContent([]))),false);
  }
  assert.deepEqual(checkedContent(defaults),all);
});
test('本批调整应用到预检、重试与提交，保留默认值、原勾选和手选轨道',()=>{
  const {outputLabel,namingPreview,mp4Conflict}=require('../web/model.js');
  const c=new Catalog('media');
  c.update({id:c.id,phase:'results',items:[
    {link:1,source:'www.bilibili.com',status:'resolved',preselected:true,options:[{video:true},{video:true}],audioTracks:[{},{}]},
    {link:2,source:'抖音',status:'resolved',preselected:true}
  ]});
  c.choices.set(1,2);
  c.audioChoices.set(1,2);
  const global=preferences({videoFormat:'mp4',subtitles:['en']});
  const selected={...global,danmaku:['xml','json','ass'],saveMode:'both',chapters:true,subtitles:['en','zh-Hans']};
  assert.equal(mp4Conflict(selected),true);
  assert.equal(c.submission(selected),null);
  const keep=c.submission({...selected,danmakuExternal:true}).request;
  assert.equal(keep.videoFormat,'mp4');
  assert.equal(keep.danmakuExternal,true);
  const metadataOnly={...selected,danmaku:['xml','json'],saveMode:'embed'};
  assert.deepEqual(c.submission({...metadataOnly,danmakuExternal:true}).request.danmaku,['xml','json']);
  const automatic=c.submission({...metadataOnly,videoFormat:'auto'});
  assert.deepEqual(automatic.request.danmaku,['ass']);
  assert.equal(automatic.previews[0].format,'MKV');
  assert.notEqual(automatic.previews[1].format,'MKV');
  assert.equal(automatic.request.danmakuExternal,undefined);
  const batch=preferences({...selected,videoFormat:'mkv'});
  const {request,previews}=c.submission(batch);
  assert.deepEqual(c.submission(batch,{action:'plan'}).request,{...request,action:'plan'});
  assert.deepEqual(c.submission(batch,{repeat:'again'}).request,{...request,repeat:'again',duplicates:undefined});
  assert.deepEqual(request.danmaku,['ass','xml','json']);
  assert.equal(request.saveMode,'both');
  assert.equal(request.chapters,true);
  assert.equal(request.audioFormat,undefined);
  assert.equal(request.danmakuExternal,undefined);
  assert.equal(previews[0].format,'MKV');
  assert.equal(request.formats[1],2);
  assert.equal(request.audioTracks[1],2);
  assert.match(outputLabel(batch),/MKV.*内嵌.*字幕.*弹幕.*章节/);
  assert.match(namingPreview('{标题}',batch),/\.mkv$/);
  assert.equal(c.submission(global).request.videoFormat,'mp4');
  assert.equal(c.submission(global).request.danmaku,undefined);
  assert.deepEqual([...c.selected],[1,2]);
});
test('仅附件按来源过滤，五语字幕与三种弹幕共存，历史重下保留类型',()=>{
  const {replayFields}=require('../web/model.js');
  const c=new Catalog('mixed');
  c.update({id:c.id,phase:'results',items:['抖音','www.bilibili.com','other.test'].map((source,i)=>({
    link:i+1,source,status:'resolved',preselected:true
  }))});
  const p=preferences({mode:'extras',danmaku:['ass','json','xml'],videoFormat:'mkv',saveMode:'both',chapters:true});
  for (const action of ['plan','startSelected']) {
    const {request}=c.submission(p,{action});
    assert.deepEqual(request.selected,[2]);
    for (const key of ['videoFormat','saveMode','audioFormat','chapters','danmakuExternal']) assert.equal(request[key],undefined);
    assert.deepEqual(c.submission({...p,caption:true},{action}).request.selected,[1,2]);
    const translated=c.submission({...p,subtitles:['zh-Hans','zh-Hant','en','ja','ko']},{action}).request;
    assert.deepEqual(translated.selected,[2,3]);
    assert.equal(translated.subtitles.length,5);
    assert.equal(translated.danmaku.length,3);
  }
  assert.deepEqual([...c.selected],[1,2,3]);
  const duplicate=c.submission({...p,caption:true},{repeat:'partial',revision:'snapshot',duplicates:[1],skip:[1]});
  assert.deepEqual(duplicate.request.selected,[1,2]);
  assert.deepEqual(duplicate.request.skip,[1]);
  assert.deepEqual(duplicate.previews.map(i=>i.original),[2]);
  const replay=replayFields({type:'extras',extras:['danmaku-json','cover','en','danmaku-ass']},true);
  assert.deepEqual(replay.danmaku,['ass','json']);
  assert.deepEqual(replay.subtitles,['en']);
  assert.equal(replay.cover,true);
  c.selected.delete(2);
  assert.equal(c.submission(p),null);
});
test('五种音频输出保留所选格式，不携带视频封装、内嵌和章节选项',()=>{
  const {outputLabel,namingPreview}=require('../web/model.js');
  const c=new Catalog('formats');
  c.update({id:c.id,phase:'results',items:[{link:1,status:'resolved',preselected:true}]});
  for (const audioFormat of ['m4a','mp3','flac','wav','original']) {
    const p=preferences({mode:'audio',audioFormat,videoFormat:'mkv',chapters:true,saveMode:'embed'});
    const {request,previews}=c.submission(p);
    assert.equal(request.audioFormat,audioFormat);
    assert.equal(request.videoFormat,undefined);
    assert.equal(request.chapters,undefined);
    assert.equal(request.saveMode,undefined);
    assert.equal(previews[0].format,audioFormat==='original'?'保留原音轨':audioFormat.toUpperCase());
    assert.ok(outputLabel(p).includes(previews[0].format));
    if(audioFormat!=='original') assert.ok(namingPreview('{标题}',p).endsWith('.'+audioFormat));
  }
});
test('未启用字幕时保留语言偏好，预检与下载都不请求字幕',()=>{
  const {mediaConfig,outputLabel}=require('../web/model.js');
  const c=new Catalog('languages');
  c.update({id:c.id,phase:'results',items:[{link:1,preselected:true}]});
  const saved=preferences({subtitleLanguages:['en','xx','zh-Hans','en']});
  const restored=preferences(JSON.parse(JSON.stringify(saved)));
  assert.deepEqual(restored.subtitleLanguages,['zh-Hans','en']);
  assert.deepEqual(restored.subtitles,[]);
  assert.doesNotMatch(outputLabel(restored),/字幕/);
  for(const action of ['plan','startSelected']) {
    const {request}=c.submission(restored,{action});
    assert.deepEqual(request.subtitles,[]);
    assert.equal(Object.hasOwn(request,'subtitleLanguages'),false);
  }
  assert.equal(c.submission({...restored,mode:'extras'}),null);
  assert.deepEqual(preferences({subtitleLanguages:['xx']}),preferences());
  assert.deepEqual(preferences({subtitleLanguages:['en','auto']}),preferences());
  assert.deepEqual(preferences({...saved,...mediaConfig()}),preferences());
});
test('同尺寸规格保留编码、帧率与音频差异，选中指定编码后不回退到别的编码',()=>{
  const base={ext:'MP4',width:1920,height:1080,codec:'H.264',fps:30,audioRate:128,audioCodec:'AAC'};
  const options=[base,{...base,codec:'H.265',size:1024},{...base,fps:60,size:2048},
    {...base,audioRate:192,size:2048},{...base,width:1280,height:720,codec:'H.265',size:512}];
  assert.deepEqual(qualityNumbers(options),[1,2,3,4,5]);
  assert.match(describe(options[1]),/H\.265.*30 fps.*AAC.*128 kbps/);
  const c=new Catalog('video');
  c.update({id:c.id,phase:'results',quality:'best',items:[{link:1,options,preferred:1,preselected:true,status:'resolved'}]});
  const item=c.items[0];
  assert.equal(c.choice(item,'best','H.265'),2);
  assert.equal(c.choice(item,'720','H.265'),5);
  assert.equal(c.choice(item,'best','AV1'),0);
  const p=preferences({codec:'AV1'});
  assert.deepEqual(c.submission(p).request.formats,{});
  assert.equal(c.submission(p).request.codec,'AV1');
  c.choices.set(1,3);
  assert.equal(c.choice(item,'720','H.265'),3);
  assert.deepEqual(c.submission(p).request.formats,{1:3});
});
test('单项选档与菜单同步，补齐大小时保持原宽度和独立音轨',()=>{
  const c=new Catalog('variants');
  const base={ext:'MP4',height:1080,width:1920,codec:'H.264',fps:30,video:{}};
  const options=[{height:1080},base,{...base,width:1440,size:300},{...base,video:null,size:400},
    {...base,size:500},{height:720,codec:'AV1',size:100}];
  const item={link:1,status:'resolved',preferred:1,preselected:true,options};
  c.update({id:c.id,phase:'results',quality:'best',items:[item]});
  assert.deepEqual(qualityNumbers(options),[5,5,3,4,5,6]);
  assert.equal(c.choice(item,'best'),5);
  assert.equal(c.choice(item,'720'),6);
  assert.equal(c.choice(item,'best','H.265'),0);
  c.choices.set(1,2);
  assert.deepEqual(c.statusRequest(preferences(),1).formats,{1:5});
  assert.deepEqual(c.submission(preferences()).request.formats,{1:5});
  c.update({id:c.id,phase:'resolved',items:[{...item,options:[base,{...base,size:600}]}]});
  assert.deepEqual(c.submission(preferences()).request.formats,{1:2});
});
test('画质菜单保留原编码，编码菜单只列本档实际规格，提交仍用原选项号',()=>{
  const {formatMenus}=require('../web/model.js');
  const base={ext:'MP4',height:1080,codec:'H.264',fps:30,size:4000};
  const options=[base,{...base,codec:'H.265',fps:60},{...base,fps:60},
    {...base,height:720},{...base,height:720,codec:'H.265'}, {...base,height:480}];
  const c=new Catalog('example');
  c.update({id:c.id,phase:'results',items:[{link:1,options,preselected:true,status:'resolved'}]});
  c.choices.set(1,2);
  const menus=formatMenus(options,c.choice(c.items[0],'best'));
  assert.deepEqual(menus.qualities.map(q=>q.number),[2,5,6]);
  assert.match(menus.qualities[2].label,/480p.*H\.264/);
  assert.deepEqual(menus.variants.map(q=>q.number),[1,2,3]);
  assert.match(menus.variants[2].label,/H\.264.*60 fps/);
  c.choices.set(1,menus.qualities[1].number);
  assert.deepEqual(c.submission(preferences()).request.formats,{1:5});
  assert.deepEqual(formatMenus(options,5).variants.map(q=>q.number),[4,5]);
});
test('音轨和画质列表有空位时，菜单和单项选择仍保留原始编号',()=>{
  const {audioMenu,formatMenus}=require('../web/model.js');
  const tracks=[{audioCodec:'AAC'},,{audioCodec:'AAC'},,{}];
  assert.deepEqual(audioMenu(tracks).map(x=>x.label),['AAC · 音轨 1',,'AAC · 音轨 3',,'音轨 5']);
  const options=[,{height:1080,size:4096},,{height:1080,size:8192,codec:'AV1'}];
  assert.deepEqual(qualityNumbers(options),[,4,,4]);
  assert.deepEqual(formatMenus(options,2).qualities.map(q=>q.number),[4]);
  const c=new Catalog('sparse');
  c.choices.set(1,2);
  assert.equal(c.choice({link:1,options},'best'),4);
});
test('重复格式、竖屏和缺失的首选编码不会产生虚构的选项',()=>{
  const {formatMenus}=require('../web/model.js');
  const vertical={ext:'MP4',edge:720,width:720,height:1280,codec:'H.264'};
  const options=[vertical,{...vertical,size:300},{...vertical,edge:540,width:540,height:960,codec:'AV1'}];
  const missing=formatMenus(options,0,'H.265');
  assert.deepEqual(missing.qualities.map(q=>q.number),[2,3]);
  assert.deepEqual(missing.variants.map(q=>q.number),[2,3]);
  assert.match(missing.variants[0].label,/720p/);
  assert.match(missing.variants[1].label,/AV1/);
  assert.deepEqual(formatMenus(options,2).qualities.map(q=>q.label),['720p','540p · AV1']);
  assert.deepEqual(formatMenus(undefined,0),{qualities:[],variants:[]});
});
test('编码未知只在当前画质没有可识别编码时显示，不进入任何菜单',()=>{
  const {formatMenus}=require('../web/model.js');
  const options=[{ext:'MP4',height:1080,codec:'H.264',fps:50},{ext:'MP4',height:1080},
    {ext:'MP4'},{ext:'WEBM'}];
  const menus=formatMenus(options,1);
  assert.deepEqual(menus.variants,[{number:1,label:'H.264 · 50 fps'}]);
  assert.deepEqual(menus.qualities,[{number:1,label:'1080p'},{number:3,label:'原画'}]);
  assert.deepEqual(formatMenus(options,2),menus);
  for (const number of [0,1,2,3,4]) {
    const {qualities,variants}=formatMenus(options,number);
    assert.ok([...qualities,...variants].every(x=>!/MP4|WEBM|编码未知/i.test(x.label)));
    if (number>=3) assert.deepEqual(variants,[]);
  }
  assert.equal(describe(options[1]),'1080p · 编码未知 · 大小未知');
});
test('优先同档已识别的来源，画质、预检、提交和音轨沿用原选项号',()=>{
  const {formatMenus,codecLabel}=require('../web/model.js');
  const options=[{ext:'MP4',height:1080,size:777},
    {ext:'MP4',height:1080,codec:'H.264',fps:50,size:1040,video:{size:1000},audioRate:192,audioSize:40},
    {ext:'MP4',height:1080,codec:'H.265',fps:30,size:840,video:{size:800},audioRate:192,audioSize:40},
    {ext:'MP4',height:720,size:480},{ext:'MP4',height:720,size:420,fps:25},
    {ext:'MP4',height:480,size:200},{ext:'MP4',height:480,codec:'H.265',size:180}];
  const item={link:1,status:'resolved',preferred:1,preselected:true,options,
    audioTracks:[{audioRate:192,audioSize:40},{audioRate:64,audioSize:12}]};
  const c=new Catalog('mixed');
  c.update({id:c.id,phase:'results',quality:'best',items:[item]});
  const prefs=preferences();
  assert.equal(c.choice(item,'best'),2);
  assert.equal(c.choice(item,'1080'),2);
  assert.equal(c.choice(item,'720'),4);
  assert.equal(c.choice(item,'best','H.265'),3);
  assert.equal(c.choice(item,'best','AV1'),0);
  const missing=formatMenus(options,0,'AV1');
  assert.deepEqual(missing.variants.map(x=>x.number),[2,3,7]);
  assert.deepEqual(missing.qualities.map(x=>x.number),[2,4,7]);
  const menus=formatMenus(options,2);
  assert.deepEqual(menus.variants.map(x=>x.number),[2,3]);
  assert.deepEqual(menus.qualities.map(x=>x.label),['1080p','720p','480p · H.265']);
  c.audioChoices.set(1,2);
  for (const action of ['plan','startSelected']) {
    const {request}=c.submission(prefs,{action});
    assert.deepEqual(request.formats,{1:2});
    assert.deepEqual(request.audioTracks,{1:2});
  }
  assert.equal(c.picked(item,'best').size,1012);
  c.choices.set(1,menus.qualities[1].number);
  assert.deepEqual(formatMenus(options,4).variants,[]);
  assert.equal(codecLabel(c.picked(item,'best')),'编码未知');
  assert.deepEqual(c.submission(prefs).request.formats,{1:4});
  assert.equal(c.submission(prefs).request.audioTracks,undefined);
  c.choices.set(1,formatMenus(options,4).qualities[0].number);
  assert.equal(c.picked(item,'best').codec,'H.264');
  assert.deepEqual(c.submission(prefs).request.audioTracks,{1:2});
  c.choices.set(1,1);
  assert.deepEqual(c.submission(prefs).request.formats,{1:2});
});
test('只有未知编码的画质仍可用，按原始优先项下载且保留竖屏档位',()=>{
  const {formatMenus,codecLabel}=require('../web/model.js');
  const options=[{edge:1080,width:1080,height:1920,ext:'MP4',size:1400},
    {edge:1080,width:1080,height:1920,ext:'MP4',size:1200,codec:''},
    {edge:720,width:720,height:1280,ext:'MP4'}, {edge:720,width:720,height:1280,ext:'MP4',codec:'H.264'}];
  const item={link:1,preferred:2,status:'resolved',options,preselected:true};
  const c=new Catalog('portrait');
  c.update({id:c.id,phase:'results',quality:'best',items:[item]});
  assert.equal(c.choice(item,'best'),2);
  assert.deepEqual(formatMenus(options,2),{qualities:[{number:2,label:'1080p'},{number:4,label:'720p'}],variants:[]});
  assert.equal(codecLabel(c.picked(item,'best')),'编码未知');
  assert.deepEqual(c.submission(preferences()).request.formats,{1:2});
  assert.equal(c.choice(item,'720'),4);
  assert.equal(c.choice(item,'best','AV1'),0);
  assert.deepEqual(c.submission(preferences({codec:'AV1'})).request.formats,{});
});
test('同档同编码只补充有差异的规格，仍可区分不同宽度和音轨',()=>{
  const {formatMenus}=require('../web/model.js');
  const f={ext:'MP4',height:1080,width:1920,codec:'H.264',fps:30,audioCodec:'AAC',audioRate:128};
  const {variants}=formatMenus([f,{...f,width:1440},{...f,audioRate:192}],1);
  assert.match(variants[0].label,/1920.*AAC 128 kbps/);
  assert.match(variants[1].label,/1440/);
  assert.match(variants[2].label,/AAC 192 kbps/);
  assert.ok(variants.every(x=>!x.label.includes('大小未知') && !x.label.includes('MP4')));
});
test('切换到缺失元数据的音轨时不沿用上一条音轨的信息',()=>{
  const {audioLabel,audioMenu}=require('../web/model.js');
  const c=new Catalog('tracks');
  const track={audioCodec:'AAC',audioRate:192,audioSize:2400,language:'en'};
  const option={...track,codec:'AV1',size:12400,bitrate:992,video:{size:10000,bitrate:800}};
  const item={link:1,options:[option],audioTracks:[track,{audioCodec:'Opus'},{audioCodec:'Opus'},{}]};
  c.audioChoices.set(1,2);
  const selected=c.picked(item,'best');
  assert.equal(audioLabel(selected),'Opus');
  assert.equal(selected.size,0);
  assert.equal(selected.bitrate,0);
  assert.equal(selected.audioSize,undefined);
  assert.deepEqual(audioMenu(item.audioTracks).map(x=>x.label),['AAC 192 kbps en','Opus · 音轨 2','Opus · 音轨 3','音轨 4']);
  const mux={ext:'MP4',height:1080,codec:'H.264',size:1000};
  assert.deepEqual(qualityNumbers([{...mux,size:0,video:{}},mux]),[1,2]);
});
test('音轨按行独立选择，视频和仅音频提交相同编号，固定音轨及附件不提交',()=>{
  const c=new Catalog('tracks');
  const audioTracks=[{audioCodec:'AAC',audioRate:192,audioSize:2400},{audioCodec:'AAC',audioRate:64,audioSize:800}];
  const hi={ext:'MP4',codec:'H.264',height:1080,size:12400,bitrate:992,...audioTracks[0],video:{size:10000,bitrate:800}};
  const lo={...hi,codec:'H.265',height:720,size:6400,bitrate:512,video:{size:4000,bitrate:320,estimated:true},estimated:true};
  const fixed={ext:'MP4',height:480,codec:'H.264',size:3000,audioCodec:'AAC',audioRate:96};
  const item={link:1,status:'resolved',preselected:true,preferred:1,options:[hi,lo,fixed],audioTracks};
  c.update({id:c.id,phase:'results',quality:'best',items:[item,{...item,link:2}]});
  const prefs=preferences();
  assert.deepEqual(c.submission(prefs).request.audioTracks,{1:1,2:1});
  c.audioChoices.set(1,2);
  const selected=c.picked(item,'best');
  assert.equal(selected.size,10800);
  assert.equal(selected.bitrate,864);
  assert.equal(selected.audioRate,64);
  assert.equal(hi.size,12400);
  c.choices.set(1,2);
  assert.equal(c.picked(item,'best').size,4800);
  assert.ok(c.picked(item,'best').estimated);
  const plan=c.submission(prefs,{action:'plan'}).request;
  assert.deepEqual(plan.formats,{1:2,2:1});
  assert.deepEqual(plan.audioTracks,{1:2,2:1});
  c.choices.set(1,3);
  assert.deepEqual(c.submission(prefs).request.audioTracks,{2:1});
  assert.equal(c.picked(item,'best').audioRate,96);
  const audio=c.submission(preferences({mode:'audio'})).request;
  assert.deepEqual(audio.audioTracks,{1:2,2:1});
  assert.equal(audio.formats,undefined);
  assert.equal(c.submission(preferences({mode:'extras',cover:true})).request.audioTracks,undefined);
  c.selected.delete(2);
  c.resolution(prefs);
  c.update({id:c.id,phase:'resolving'});
  assert.equal(c.audioChoices.has(1),false);
  assert.equal(item.audioTracks,undefined);
});
test('分集标题仅在同一作品下简写，筛选和提交仍使用原文，停止解析不清空简介',()=>{
  const c=new Catalog('one');
  const part={link:1,title:'山海 P7 灯塔',episode:'7',series:'山海',preselected:true,source:'www.bilibili.com'};
  c.update({id:c.id,phase:'searching',items:[part]});
  c.update({id:c.id,phase:'results',collection:{kind:'parts',title:'山海',intro:'漫游记'}});
  c.update({id:c.id,phase:'resolving'});
  c.update({id:c.id,phase:'results'});
  assert.equal(c.collection?.intro,'漫游记');
  assert.deepEqual(c.rowLabel(part),{index:'P7',title:'灯塔'});
  assert.equal(c.filter('山海').length,1);
  assert.equal(c.submission(preferences()).previews[0].title,'山海 P7 灯塔');
  const mixed=new Catalog('mix');
  mixed.update({id:mixed.id,phase:'results',items:[part]});
  assert.deepEqual(mixed.rowLabel(part),{index:'01',title:'山海 P7 灯塔'});
  const series=new Catalog('season');
  series.update({id:series.id,phase:'results',collection:{kind:'season',title:'山海'}});
  assert.deepEqual(series.rowLabel({link:4,episode:'9',title:'9 再出发'}),{index:'09',title:'再出发'});
  assert.deepEqual(series.rowLabel({link:5,episode:'SP',title:'SP 番外'}),{index:'05',title:'SP 番外'});
});
test('仅音频及仅附件预检、提交均不携带视频格式，恢复视频模式保留手动规格',()=>{
  const c=new Catalog('modes');
  c.update({id:c.id,phase:'results',items:[{link:1,title:'片名',preselected:true,status:'resolved',
    options:[{ext:'MP4',height:1080,codec:'AV1'},{ext:'MP4',height:1080,codec:'H.265'}]}]});
  c.choices.set(1,2);
  for (const mode of ['audio','extras']) {
    const prefs=preferences({mode,codec:'H.264',quality:'720',audioQuality:'128',cover:true,subtitles:['zh-Hans','en']});
    const restored=preferences(JSON.parse(JSON.stringify(prefs)));
    assert.equal(restored.codec,'H.264');
    assert.equal(restored.quality,'720');
    assert.equal(restored.audioQuality,'128');
    assert.equal(c.submission(preferences({...restored,mode:''})).request.codec,'H.264');
    const {request,previews}=c.submission(prefs);
    assert.deepEqual(c.submission(prefs,{action:'plan'}).request,{...request,action:'plan'});
    assert.equal(Object.hasOwn(request,'formats'),false);
    assert.equal(request.mode,mode);
    assert.equal(request.cover,true);
    assert.equal(request.codec,'');
    assert.deepEqual(request.subtitles,['zh-Hans','en']);
    assert.equal(previews[0].format,mode==='audio'?'M4A':'附件');
  }
  assert.deepEqual(c.submission(preferences()).request.formats,{1:2});
  assert.equal(c.submission({...preferences(),mode:'extras'}),null);
});
test('指定视频编码时不将未知、缺失或未勾选行替换为其他格式',()=>{
  const c=new Catalog('codecs');
  const opts=[{height:1080,codec:'H.264'},{height:1080,codec:'AV1'}];
  c.update({id:c.id,phase:'results',quality:'best',items:[
    {link:1,preselected:true,preferred:1,options:opts},
    {link:2,preselected:true,preferred:1,options:[opts[0]]},
    {link:3,preselected:true,preferred:1,options:[{height:1080}]},
    {link:4,preselected:true,status:'pending'},
    {link:5,preferred:2,options:opts}
  ]});
  c.choices.set(5,1);
  for (const action of ['plan','startSelected']) {
    const {request}=c.submission(preferences({codec:'AV1'}),{action});
    assert.deepEqual(request.selected,[1,2,3,4]);
    assert.deepEqual(request.formats,{1:2});
    assert.equal(request.codec,'AV1');
  }
});
test('文件名模板只接受六个约定字段和安全的文件名文本，清空后沿用旧设置',()=>{
  const {validNaming,namingPreview}=require('../web/model.js');
  const naming='{剧名} - 第{集号}集 {标题} [{画质} {编码}] ({序号})';
  assert.equal(namingPreview('{画质} {编码}','audio'),'音频 AAC.m4a');
  assert.equal(namingPreview('{标题} {编码}','extras'),'夏日 附件');
  assert.equal(namingPreview(naming),'星河 - 第12集 夏日 [1080P H.264] (01).mp4');
  assert.equal(preferences({naming:' '+naming+' '}).naming,naming);
  assert.equal(validNaming('{标题}'+'a'.repeat(76)),true);
  assert.equal(validNaming(''),true);
  for (const bad of ['{标题}'+'a'.repeat(77),'常量','{未知}','{{标题}}','{标题}%','{标题}\n1',
    '{标题}\u200b','{标题}\\a','a/{标题}','{剧名}:{标题}','{集号}?','{标题}|','{标题}<网站>',{},42]) {
    assert.equal(validNaming(bad),false);
    assert.deepEqual(preferences({naming:bad}),preferences());
  }
  assert.deepEqual(preferences({naming:''}),preferences());
});
test('解析全部保留原勾选，忽略筛选并排除试看与受保护项',()=>{
  const c=new Catalog('all');
  c.update({id:c.id,phase:'results',items:[
    {link:1,status:'preview'},{link:2,title:'one'},{link:3,status:'protected'},{link:4,title:'two'}
  ]});
  assert.equal(c.resolution(preferences()),null);
  assert.deepEqual(c.resolution(preferences(),true).selected,[2,4]);
  c.setVisible(c.filter('two'),true);
  c.update({id:c.id,phase:'resolving'});
  assert.deepEqual([...c.resolving],[2,4]);
  assert.deepEqual([...c.selected],[4]);
  assert.equal(c.resolution(preferences(),true),null);
  c.update({id:c.id,phase:'results'});
  assert.deepEqual(c.resolution(preferences()).selected,[4]);
});
test('可视化命名保留分隔文字，示例随画质、编码和模式变化',()=>{
  const {validNaming,namingPreview,nameParts}=require('../web/model.js');
  const naming='{发布日期} - {作者}_{来源} {标题} [{画质} {编码}] ({音质})';
  assert.ok(validNaming(naming));
  assert.equal(namingPreview(''),'夏日.mp4');
  assert.equal(namingPreview('',{mode:'audio'}),'夏日.m4a');
  assert.equal(namingPreview('',{mode:'extras',cover:true}),'夏日.cover.jpg');
  assert.equal(namingPreview('',{mode:'extras',subtitles:['en']}),'夏日.en.srt');
  assert.deepEqual(nameParts('第{集号}集 - {标题}{作者}'),['第','{集号}','集 - ','{标题}','{作者}']);
  assert.deepEqual(nameParts(''),[]);
  assert.deepEqual(nameParts('{标题}{未知字段}{标题}'),['{标题}','{未知字段}','{标题}']);
  assert.equal(nameParts(naming).join(''),naming);
  assert.equal(namingPreview('{标题} [{画质} {编码}]',preferences({quality:'720',codec:'H.265'})),'夏日 [720P H.265].mp4');
  assert.equal(namingPreview('{画质} {编码} {音质}',preferences({mode:'extras',cover:true})),'附件 附件 附件');
  assert.doesNotMatch(namingPreview(naming,preferences()),/[{}]|undefined/);
  assert.equal(preferences({naming}).naming,naming);
});
test('重复策略可临时覆盖，部分跳过只改变预览，提交保留全部原始编号与核对信息',()=>{
  const c=new Catalog('dup');
  c.update({id:c.id,phase:'results',items:[1,2,3].map(link=>({link,title:'视频'+link}))});
  c.setVisible(c.items,true);
  const options=preferences({repeatPolicy:'match'});
  assert.equal(c.submission(options,{action:'plan'}).request.repeatPolicy,'match');
  assert.equal(c.submission(options,{repeatPolicy:'copy'}).request.repeatPolicy,'copy');
  assert.equal(options.repeatPolicy,'match');
  assert.deepEqual(preferences({repeatPolicy:'skip'}),preferences());
  const {request,previews}=c.submission(options,{repeat:'partial',duplicates:[1,3],revision:'check',skip:[1]});
  assert.deepEqual(request.selected,[1,2,3]);
  assert.deepEqual(request.duplicates,[1,3]);
  assert.equal(request.revision,'check');
  assert.deepEqual(request.skip,[1]);
  assert.deepEqual(previews.map(x=>x.original),[2,3]);
  assert.equal(c.submission(options,{repeat:'partial',duplicates:[1,3],skip:[1]}),null);
});
test('预检和提交共用勾选和画质，跳过已保存项后按实际批次重排预览',()=>{
  const c=new Catalog('batch');
  c.update({id:c.id,phase:'results',items:Array.from({length:5},(_,i)=>({
    link:i+1,title:'视频'+(i+1),options:[{height:1080},{height:720}]
  }))});
  c.setVisible([c.items[4],c.items[2],c.items[0]],true);
  c.choices.set(5,2);
  const prefs=preferences({naming:'{标题} [{编码}]'});
  const plain=c.submission(prefs);
  const plan=c.submission(prefs,{action:'plan'});
  assert.equal(plan.request.naming,prefs.naming);
  assert.deepEqual(plan.request,{...plain.request,action:'plan'});
  const skip=c.submission(prefs,{repeat:'skip',duplicates:[1,3]});
  assert.deepEqual(skip.request,{...plain.request,repeat:'skip',duplicates:[1,3]});
  assert.deepEqual(skip.previews.map(p=>p.title),['视频5']);
  assert.equal(skip.request.formats[5],2);
  assert.deepEqual(c.submission(prefs,{repeat:'again',duplicates:[1,3]}).previews,plain.previews);
  assert.deepEqual(c.submission(prefs,{repeat:'skip',duplicates:[1,3,5]}).previews,[]);
  assert.deepEqual([...c.selected],[5,3,1]);
  assert.deepEqual(c.submission(prefs),plain);
});
test('只有确认新批次时才可记住浏览过的位置，重试和预检沿用同一选择',()=>{
  const c=new Catalog('target');
  c.update({id:c.id,phase:'results',items:[{link:1,title:'视频',preselected:true}]});
  const options={usePickedFolder:true,rememberFolder:true};
  const plan=c.submission(preferences(),{action:'plan',...options}).request;
  assert.equal(plan.usePickedFolder,true);
  assert.equal(plan.rememberFolder,undefined);
  const once=c.submission(preferences(),{usePickedFolder:true}).request;
  assert.equal(once.usePickedFolder,true);
  assert.equal(once.rememberFolder,undefined);
  const retry=c.submission(preferences(),{...options,repeat:'again',duplicates:[1]}).request;
  assert.equal(retry.usePickedFolder,true);
  assert.equal(retry.rememberFolder,true);
  const reset=c.submission(preferences(),{rememberFolder:true}).request;
  assert.equal(reset.usePickedFolder,undefined);
  assert.equal(reset.rememberFolder,undefined);
});
test('下载位置固定默认项、保留最近目录的原始序号并去重',()=>{
  const {destinationOptions}=require('../web/model.js');
  const recent=['D:\\Video','F:\\课程','d:\\VIDEO','E:\\资料'];
  const options=destinationOptions('D:\\video',recent,'G:\\新位置');
  assert.deepEqual(options.map(x=>[x.folder,x.recentFolder,x.usePickedFolder]),[
    ['D:\\video',undefined,undefined],['G:\\新位置',undefined,true],
    ['F:\\课程',2,undefined],['E:\\资料',4,undefined]
  ]);
  assert.equal(destinationOptions('D:\\video',recent,'f:\\课程').length,3);
  assert.equal(destinationOptions('D:\\video').length,1);
});
test('最近位置只发送目录序号，预检、提交和重复确认沿用同一个目录',()=>{
  const c=new Catalog('target');
  c.update({id:c.id,phase:'results',items:[{link:1,title:'视频',preselected:true}]});
  const options={recentFolder:3,rememberFolder:true,folder:'D:\\secret'};
  for (const extra of [{action:'plan'},{},{repeat:'again',duplicates:[1]}]){
    const {request}=c.submission(preferences(),{...options,...extra});
    assert.equal(request.recentFolder,3);
    assert.equal(request.usePickedFolder,undefined);
    assert.equal(request.folder,undefined);
    assert.equal(request.rememberFolder,extra.action==='plan'?undefined:true);
  }
  assert.equal(c.submission(preferences(),{...options,usePickedFolder:true}),null);
  assert.equal(c.submission(preferences(),{recentFolder:-1}),null);
});
test('空间预算区分共用磁盘、分盘、大小未知和确实 0 B 可用',()=>{
  const {describePlan}=require('../web/model.js');
  const plan={outputFree:2048,tempFree:1024,outputNeed:1024,tempNeed:512,sharedNeed:1536,duplicates:[1,4]};
  const same=describePlan({...plan,same:true});
  assert.equal(same.destination,'剩余空间 1 KB · 预计占用 1.5 KB');
  assert.equal(describePlan({...plan,unknown:2,outputNeed:0}).destination,'剩余空间 2 KB · 2 项大小未知');
  assert.equal(describePlan({...plan,outputFree:0}).destination,'剩余空间 0 B · 预计占用 1 KB');
  const unavailable=describePlan({...plan,outputFree:0,outputUnavailable:true});
  assert.equal(unavailable.destination,'剩余空间未知 · 预计占用 1 KB');
  assert.doesNotMatch(unavailable.summary+unavailable.output,/可用 0 B/);
  assert.equal(same.brief,'已保存 2 项');
  assert.match(same.summary,/已保存 2 项.*1.5 KB.*可用 1 KB/);
  assert.match(same.total,/共用.*1.5 KB/);
  const split=describePlan({...plan,unknown:3});
  assert.equal(describePlan({...plan,duplicates:[]}).brief,'预计占用 1 KB');
  assert.equal(describePlan({...plan,duplicates:[],unknown:3}).brief,'3 项大小未知');
  assert.match(split.summary,/3 项大小未知/);
  assert.match(split.output,/已知项.*1 KB.*2 KB/);
  assert.match(split.temp,/已知项.*512 B.*1 KB/);
  const unknown=describePlan({...plan,outputNeed:0,tempNeed:0,tempFree:0,unknown:4,block:'空间不足'});
  assert.match(unknown.output,/占用未知/);
  assert.match(unknown.temp,/占用未知.*可用 0 B/);
  assert.match(unknown.summary,/空间不足/);
  assert.equal(unknown.brief,'空间不足');
});
test('Only supported Bilibili video links trigger the sign-in hint',()=>{
  for (const url of ['https://www.bilibili.com/bangumi/play/ep4?from=share',
    'https://m.bilibili.com/bangumi/play/ss12/', 'https://bilibili.com/video/av12',
    'https://www.bilibili.com/video/BV1xx411c7mD?p=2'])
    assert.ok(parse('https://test.invalid/1\n'+url).hasBili,url);
  for (const url of ['https://bilibili.com.example.org/video/av1','https://bilibili.com:8443/video/av1',
    'https://bilibili.com/bangumi/play/ss0','https://www.bilibili.com/video/BV123',
    'https://space.bilibili.com/video/av1','https://www.bilibili.com/'])
    assert.equal(parse(url).hasBili,false,url);
  assert.match(parse('https://test.invalid/playlist/pl1\nhttps://test.invalid/?list=2').hint,/含 2 个列表/);
});
test('Apply episode selections once at the end of a chunked search and preserve manual edits',()=>{
  const c=new Catalog('eps');
  c.update({id:'eps',phase:'searching',items:[{link:1},{link:2,preselected:true}]});
  c.update({id:'eps',phase:'searching',items:[{link:3,preselected:true},{link:4,preselected:true,status:'preview'}]});
  assert.equal(c.selected.size,0);
  c.update({id:'eps',phase:'results'});
  assert.deepEqual([...c.selected],[2,3]);
  c.setVisible([c.items[1]],false);
  c.setVisible([c.items[0]],true);
  c.update({id:'eps',phase:'results'});
  assert.deepEqual(c.resolution(preferences()).selected,[1,3]);
  c.update({id:'eps',phase:'resolving'});
  c.update({id:'eps',phase:'results'});
  assert.deepEqual(c.submission(preferences()).request.selected,[1,3]);
  const season=new Catalog('ss');
  season.update({id:'ss',phase:'results',items:[{link:1},{link:2}]});
  assert.equal(season.selected.size,0);
  assert.equal(season.resolution(preferences()),null);
});
test('Resolution uses the checked rows at click time, even after a filter or selection change',()=>{
  const c=new Catalog('batch');
  const options=[{height:1080},{height:720}];
  c.update({id:'batch',phase:'results',quality:'best',items:[
    {link:1,title:'one',status:'resolved',options,preferred:2,biliAccess:'login'},
    {link:2,title:'two',status:'resolved',options,preferred:1},
    {link:3,title:'three',status:'pending'},
    {link:4,title:'four',status:'error',message:'failed'}
  ]});
  c.choices.set(1,1);
  c.choices.set(2,2);
  c.setVisible(c.filter('two'),true);
  const prefs=preferences({quality:'720',concurrency:2});
  assert.deepEqual(c.resolution(prefs),{id:'batch',selected:[2],quality:'720',concurrency:2});
  c.setVisible(c.items,false);
  c.setVisible(c.filter('three'),true);
  c.update({id:'batch',phase:'resolving',total:1,completed:0,quality:'720'});
  assert.deepEqual([...c.resolving],[2]);
  assert.equal(c.resolution(prefs),null);
  assert.deepEqual([...c.choices],[[1,1]]);
  assert.equal(c.items[0].biliAccess,'login');
  assert.equal(c.items[0].options,options);
  assert.equal(c.items[1].options,undefined);
  assert.equal(c.items[3].message,'failed');
  c.update({id:'batch',phase:'resolved',total:1,completed:1,quality:'720',items:[{link:2,status:'resolved',options,preferred:2}]});
  assert.equal(c.resolving.size,0);
  assert.deepEqual([...c.selected],[3]);
  c.choices.delete(1);
  assert.equal(c.choice(c.items[0],'best'),2);
  assert.equal(c.choice(c.items[1],'best'),1);
});
test('Preview discoveries remove old choices and stay excluded under filters and later resolutions',()=>{
  const c=new Catalog('ss');
  c.update({id:'ss',phase:'results',items:[{link:1},{link:2},{link:3}]});
  c.setVisible(c.items,true);
  assert.deepEqual(c.resolution(preferences()).selected,[1,2,3]);
  c.update({id:'ss',phase:'resolving'});
  c.choices.set(1,2);
  c.update({id:'ss',phase:'resolving',items:[{link:1,title:'clip',status:'preview',biliAccess:'guest'}]});
  assert.deepEqual([...c.selected],[2,3]);
  assert.equal(c.choices.size,0);
  c.update({id:'ss',phase:'resolved',items:[{link:2,status:'resolved',biliAccess:'login'},{link:3,status:'error'}]});
  assert.equal(c.biliSummary().previews,1);
  assert.match(c.biliSummary().message,/游客画质.*1 项仅可试看/);
  c.sessionChanged=true;
  assert.match(c.biliSummary().message,/请重新解析/);
  c.setVisible(c.items,false);
  c.setVisible(c.filter('clip'),true);
  assert.equal(c.submission(preferences()),null);
  c.setVisible(c.items,true);
  assert.deepEqual([...c.selected],[2,3]);
  c.selected.add(1);
  assert.deepEqual(c.submission(preferences()).request.selected,[2,3]);
  assert.deepEqual(c.resolution(preferences()).selected,[2,3]);
  c.update({id:'ss',phase:'resolving'});
  assert.ok(c.items.slice(1).every(item=>!item.biliAccess && item.status==='pending'));
  assert.equal(c.items[0].status,'preview');
  assert.equal(c.biliSummary().previews,1);
});
test('Protected rows cannot be selected or submitted alongside previews and retryable errors',()=>{
  const c=new Catalog('locked');
  c.update({id:'locked',phase:'results',items:[
    {link:1,preselected:true},{link:2,preselected:true},{link:3},
    {link:4,status:'protected',preselected:true}
  ]});
  assert.deepEqual([...c.selected],[1,2]);
  assert.deepEqual(c.resolution(preferences()).selected,[1,2]);
  c.update({id:'locked',phase:'resolving'});
  c.choices.set(1,1);
  c.update({id:'locked',phase:'resolved',items:[
    {link:1,title:'restricted',status:'protected',biliAccess:'login'},
    {link:2,status:'preview'},{link:3,status:'error'},{link:4,status:'protected'}
  ]});
  assert.equal(c.selected.size,0);
  assert.equal(c.choices.size,0);
  const summary=c.biliSummary();
  assert.equal(summary.protectedCount,2);
  assert.equal(summary.previews,1);
  assert.ok(summary.limited);
  assert.match(summary.message,/1 项仅可试看.*2 项受保护/);
  assert.match(summary.brief,/1 项仅可试看.*2 项受保护/);
  assert.doesNotMatch(summary.brief,/重新检索|重新解析|已登录/);
  c.setVisible(c.filter('restricted'),true);
  assert.equal(c.submission(preferences()),null);
  c.setVisible(c.items,true);
  assert.deepEqual([...c.selected],[3]);
  c.selected.add(1);
  assert.deepEqual(c.submission(preferences()).request.selected,[3]);
});
test('无受限项目时不重复显示已登录提示，游客和限制指引按需展开',()=>{
  const c=new Catalog('access');
  c.update({id:c.id,phase:'results',items:[{link:1,biliAccess:'login'}]});
  assert.equal(c.biliSummary().brief,'');
  assert.equal(c.biliSummary().advice,'');
  c.items[0].biliAccess='guest';
  assert.equal(c.biliSummary().brief,'游客画质');
  assert.match(c.biliSummary().advice,/登录后重新解析/);
  c.items[0].status='preview';
  assert.match(c.biliSummary().advice,/重新检索/);
  assert.doesNotMatch(c.biliSummary().advice,/重新解析/);
});
test('A mismatch takes priority over successful account checks in a mixed result',()=>{
  const c=new Catalog('mix');
  c.update({id:'mix',phase:'resolved',items:[{link:1,biliAccess:'login'},
    {link:2,biliAccess:'guest'},{link:3,biliAccess:'mismatch',status:'preview'}]});
  const summary=c.biliSummary();
  assert.ok(summary.limited);
  assert.match(summary.message,/未识别.*1 项仅可试看/);
});
test('Partial updates keep format positions and selections in catalog order',()=>{
  const c=new Catalog('a');
  c.update({id:'a',phase:'searching',items:[{link:1,title:'A',source:'one.test'},{link:2,title:'B',source:'two.test'}]});
  c.update({id:'a',phase:'searching',items:[{link:3,title:'C',format:'WEBM'}]});
  c.update({id:'a',phase:'results',total:3});
  c.setVisible(c.filter('webm'),true);
  c.setVisible(c.filter('one.test'),true);
  const params=preferences({quality:'1080'});
  assert.deepEqual(c.submission(params).request.selected,[1,3]);
  assert.equal(c.update({id:'b',phase:'closed'}),false);
  assert.deepEqual(c.resolution(params).selected,[1,3]);
  c.update({id:'a',phase:'resolving',quality:'1080'});
  assert.equal(c.submission(params),null);
  const options=[{ext:'MP4',height:2160,size:900},{ext:'MP4',height:1080},{ext:'MP4',height:1080,size:500},{ext:'MP4',height:720,size:100}];
  c.update({id:'a',phase:'resolving',quality:'1080',items:[{link:3,title:'C',options,status:'resolved',preferred:2}]});
  c.update({id:'a',phase:'resolved',quality:'1080',items:[{link:1,title:'A',status:'error'}]});
  assert.deepEqual(qualityNumbers(options),[1,3,3,4]);
  assert.equal(c.choice(c.items[2],'1080'),3);
  assert.equal(c.choice(c.items[2],'720'),4);
  assert.equal(c.choice(c.items[2],'best'),1);
  c.choices.set(3,1);
  const sent=c.submission(params);
  assert.deepEqual(sent.request.formats,{'3':1});
  assert.deepEqual(sent.previews.map(x=>x.title),['A','C']);
  assert.deepEqual(c.resolution(params).selected,[1,3]);
  c.update({id:'a',phase:'resolving'});
  assert.equal(c.choices.size,0);
  assert.equal(c.items[2].options,undefined);
  c.update({id:'a',phase:'results'});
  assert.deepEqual(c.submission(params).request.selected,[1,3]);
  c.setVisible(c.items,false);
  assert.equal(c.submission(params),null);
});
test('All 1000 catalog entries fit the request, independent of poster length',()=>{
  const c=new Catalog('batch');
  for (let offset=0;offset<1000;offset+=24) {
    c.update({id:'batch',phase:'searching',items:Array.from({length:Math.min(24,1000-offset)},(_,i)=>({
      link:offset+i+1,title:'项目 '+(offset+i),thumbnail:'https://media.invalid/'+'x'.repeat(1980)
    }))});
  }
  c.update({id:'batch',phase:'results',total:1000});
  c.setVisible(c.items,true);
  const {request}=c.submission(preferences());
  assert.equal(request.selected.length,1000);
  assert.ok(Buffer.byteLength(JSON.stringify(request))<512*1024);
  assert.equal(JSON.stringify(request).includes('thumbnail'),false);
});
test('Presentation helpers distinguish uncertain size, bitrate and duration',()=>{
  assert.equal(size(1024),'1 KB');
  assert.equal(formatSize({size:0}),'大小未知');
  assert.equal(formatSize({size:1048576,estimated:true}),'≈ 1 MB');
  assert.equal(time(3661),'01:01:01');
  assert.equal(describe({ext:'MP4',width:1280,height:720,bitrate:2700,size:1024}),'1280 × 720 · 编码未知 · 1 KB · 2.7 Mbps');
});
test('Desktop markup, event bindings and SVG references agree',()=>{
  const read=name=>fs.readFileSync(path.join(__dirname,'../web',name),'utf8');
  const html=read('index.html'),js=read('app.js')+read('updates.js')+read('settings.js')+read('douyin.js')+read('douyin-tabs.js');
  const found=[...html.matchAll(/\bid="([^"]+)"/g)].map(m=>m[1]);
  const ids=new Set(found);
  assert.equal(found.length,ids.size);
  for (const [,id] of html.matchAll(/href="#([^"]+)"/g)) assert.ok(ids.has(id),id);
  for (const [,id] of js.matchAll(/(?:\$|\bshow|\btext)\('([\w-]+)'/g)) assert.ok(ids.has(id),id);
  assert.doesNotMatch(js,/chrome\.(runtime|tabs|windows|extension|storage|notifications)|\.innerHTML|eval\(/);
});
test('所有页面共用的页脚不含检查更新，手动入口只保留在关于软件',()=>{
  const html=fs.readFileSync(path.join(__dirname,'../web/index.html'),'utf8');
  const footer=html.match(/<footer id="statusBar"[\s\S]+?<\/footer>/)[0];
  assert.doesNotMatch(footer,/检查更新|checkUpdate|checkLabel|i-refresh/);
  assert.match(footer,/id="version"/);
  assert.doesNotMatch(html,/id="checkUpdate"/);
  assert.match(html.match(/<section id="aboutOptions"[\s\S]+?<\/section>/)[0],/id="aboutUpdate"[\s\S]+?检查更新/);
});
test('下载管理只在批次状态行显示本批文件夹，新建下载在分类栏，结果页保留页脚入口',()=>{
  const html=fs.readFileSync(path.join(__dirname,'../web/index.html'),'utf8');
  const toolbar=html.match(/<header id="toolbar"[\s\S]+?<\/header>/)[0];
  const rail=html.match(/<section id="transfers"[\s\S]+?<\/nav>/)[0];
  const footer=html.match(/<footer id="statusBar"[\s\S]+?<\/footer>/)[0];
  assert.doesNotMatch(toolbar,/id="openFolder"/);
  assert.doesNotMatch(toolbar,/id="(?:homeFolder|tray)"/);
  assert.match(html,/<div class="row stats">[^]*?id="stage"[^]*?id="openBatch"[^]*?打开本批文件夹<\/button>\s*<\/div>/);
  assert.doesNotMatch(toolbar,/id="newBatch"/);
  assert.match(rail,/id="newBatch"/);
  assert.match(footer,/id="resultsFolder"[^>]*>[\s\S]*打开保存位置/);
});
test('Home shortcuts, separate Douyin lists, history actions and QR-only login',()=>{
  const read=name=>fs.readFileSync(path.join(__dirname,'../web',name),'utf8');
  const html=read('index.html');
  const shortcuts=html.match(/<nav class="shortcuts"[\s\S]+?<\/nav>/)[0];
  assert.match(shortcuts,/id="homeBasket"[^>]*>[\s\S]*暂存篮/);
  assert.deepEqual([...shortcuts.matchAll(/<button id="(\w+)"/g)].map(m=>m[1]),['homeDouyin','homeBasket','manager','settings']);
  for (const id of ['homeDouyin','douyinTab','douyinOptions']) assert.match(html.split('id="'+id+'"')[1].split('</svg>')[0],/#i-dy-note/);
  const sources=html.match(/<nav [^>]*aria-label="作品来源"[^>]*>([^]*?)<\/nav>/)[1];
  assert.deepEqual([...sources.matchAll(/>([^<>]+)<\/button>/g)].map(m=>m[1]),['作者投稿','合集','收藏','喜欢']);
  assert.match(html,/id="dyWebHome"[^>]*>[^]*?回到首页<\/button>/);
  assert.doesNotMatch(html+read('app.js'),/带回首页|douyinCurrent|douyinDraft/);
  assert.match(html,/id="historyForget"[^>]*>删除选中项<\/button>/);
  assert.match(html,/data-act="Forget"[^>]*><svg>[^]*?<\/svg>删除<\/button>/);
  assert.doesNotMatch(read('history.js'),/移除/);
  assert.doesNotMatch(html,/导入文本|id="importFile"|type="file"/);
  const page=html.match(/<section id="login"[\s\S]+?<\/section>/)?.[0] || '';
  assert.match(page,/<canvas id="qrCode"/);
  assert.doesNotMatch(page,/<input|<iframe|密码|短信|其他方式|注册/);
  for (const file of ['app.js','model.js','index.html','updates.js']) assert.doesNotMatch(read(file),/B\s*站/i);
});

test('离线使用说明保留可切换的简短章节，按钮和实际行为一致',()=>{
  const guide=fs.readFileSync(path.join(__dirname,'../使用说明.txt'),'utf8').trim();
  const [title,...blocks]=guide.split(/\r?\n\s*\r?\n/);
  assert.match(title,/YQ视频下载器.*\{version\}/);
  const sections=new Map(blocks.map(block=>block.split(/\r?\n/)).map(([name,...body])=>[name,body.join('\n')]));
  assert.equal(sections.size,blocks.length);
  assert.match(sections.get('新建下载'),/Ctrl\+Enter/);
  assert.match(sections.get('选择下载内容'),/首选音质/);
  assert.match(sections.get('抖音网页与暂存篮'),/回到首页.*保留.*输入/);
  assert.match(sections.get('投稿与合集'),/收藏.*喜欢/);
  assert.match(sections.get('投稿与合集'),/后台.*回首页/);
  assert.match(sections.get('投稿与合集'),/停止.*查看结果.*已读/);
  assert.doesNotMatch(sections.get('投稿与合集'),/切换作者或收藏夹会中止/);
  assert.match(sections.get('本地下载历史'),/删除选中项.*磁盘文件/);
  assert.match(sections.get('bilibili 关注直播'),/画质优先级/);
  assert.match(sections.get('常见问题'),/验证/);
  assert.match(sections.get('安装、更新与退出'),/启动.*托盘图标.*退出/);
  assert.doesNotMatch(guide,/带回首页|移除记录|移除所选|首页右上角的「保存位置」|首选画质不可用时/);
});

test('补偿轮和手动重试保留已成功的规格和音轨，不重复提交或改动未选项',()=>{
  const c=new Catalog('repair'), p=preferences({quality:'720',autoResolve:true});
  c.update({id:c.id,phase:'results',items:[1,2,3].map(link=>({link,status:'pending',preselected:link!==3}))});
  assert.deepEqual(c.autoResolution(p).selected,[1,2]);
  c.update({id:c.id,phase:'resolving',total:2,completed:0,attempt:1});
  const good={link:1,status:'resolved',options:[{height:720},{height:480}],audioTracks:[{audioRate:128},{audioRate:64}]};
  c.update({id:c.id,phase:'resolving',total:2,completed:1,items:[good]});
  c.choices.set(1,2);
  c.audioChoices.set(1,2);
  c.update({id:c.id,phase:'resolving',total:2,completed:1,attempt:2});
  assert.equal(c.retryRound,1);
  assert.equal(c.items[0],good);
  const retry={link:2,status:'error',biliAccess:'guest',preferred:1,options:[{height:720}],audioTracks:[{audioRate:128}]};
  c.update({id:c.id,phase:'resolved',total:2,completed:2,quality:'720',items:[retry]});
  assert.equal(c.retryRound,0);
  assert.equal(c.autoResolution(p),null);
  assert.deepEqual(c.manualResolution(p).selected,[2]);
  c.update({id:c.id,phase:'resolving',total:1,completed:0,attempt:1});
  for (const key of ['biliAccess','options','audioTracks','preferred','resolvedQuality']) assert.equal(Object.hasOwn(retry,key),false);
  assert.equal(c.items[0].options[1].height,480);
  assert.equal(c.items[0].audioTracks[1].audioRate,64);
  c.update({id:c.id,phase:'resolved',total:1,completed:1,items:[{link:2,status:'resolved'}]});
  assert.equal(c.choices.get(1),2);
  assert.equal(c.audioChoices.get(1),2);
  assert.equal(c.items[0],good);
  assert.equal(c.items[2].status,'pending');
  assert.deepEqual(c.manualResolution(p).selected,[1,2]);
});

test('停止补偿后只继续未完成的项目，不会重新清空已成功的选项',()=>{
  const c=new Catalog('stopped'),p=preferences();
  c.update({id:c.id,phase:'results',items:[1,2].map(link=>({link,status:'pending',preselected:true}))});
  c.manualResolution(p);
  c.update({id:c.id,phase:'resolving',attempt:1});
  c.update({id:c.id,phase:'resolving',items:[{link:1,status:'resolved'}]});
  c.update({id:c.id,phase:'resolving',attempt:2});
  c.update({id:c.id,phase:'results'});
  assert.equal(c.retryRound,0);
  assert.deepEqual(c.manualResolution(p).selected,[2]);
  c.selected.delete(2);
  assert.deepEqual(c.manualResolution(p).selected,[1]);
});

test('手动重试也处理新勾选的待解析项，切换账号后可重新核验全部所选项',()=>{
  const c=new Catalog('mix'),p=preferences();
  c.update({id:c.id,phase:'results',items:['resolved','pending','error','error'].map((status,i)=>
    ({link:i+1,status,preselected:i<3}))});
  assert.deepEqual(c.manualResolution(p).selected,[2,3]);
  c.accountChanged();
  assert.deepEqual(c.manualResolution(p).selected,[1,2,3]);
});

test('自动解析只处理范围内的待解析项，保持勾选，失败和已解析项目不会反复请求',()=>{
  const c=new Catalog('auto'), p=preferences({autoResolve:true});
  const items=['pending','pending','resolved','error','preview','protected','pending'].map((status,i)=>
    ({status,link:i+1,preselected:[1,3,4,5].includes(i+1)}));
  c.update({id:c.id,phase:'searching',items});
  assert.equal(c.autoResolution(p),null);
  c.update({id:c.id,phase:'results'});
  c.choices.set(3,2);c.audioChoices.set(3,1);
  assert.equal(c.autoResolution(preferences()),null);
  assert.deepEqual(c.autoResolution(p),{id:'auto',selected:[1],quality:'best',concurrency:5});
  c.update({id:c.id,phase:'resolving'});
  c.setVisible([items[1]],true);
  assert.equal(c.autoResolution(p),null);
  c.update({id:c.id,phase:'resolved',items:[{link:1,status:'error'}]});
  assert.equal(c.choices.get(3),2);assert.equal(c.audioChoices.get(3),1);
  assert.deepEqual(c.autoResolution(p).selected,[2]);
  c.update({id:c.id,phase:'resolving'});
  c.update({id:c.id,phase:'resolved',items:[{link:2,status:'resolved'}]});
  assert.equal(c.autoResolution(p),null);
  assert.deepEqual(c.autoResolution({...p,resolveScope:'all'}).selected,[7]);
  assert.deepEqual([...c.selected],[1,3,4,2]);
});
test('停止自动解析后保持暂停，仍可手动解析或调整范围后恢复',()=>{
  const c=new Catalog('paused'), p=preferences({autoResolve:true,resolveScope:'all'});
  c.update({id:c.id,phase:'results',items:[{link:1,status:'pending',preselected:true},{link:2,status:'pending'}]});
  assert.deepEqual(c.autoResolution(p).selected,[1,2]);
  c.update({id:c.id,phase:'resolving'});
  c.stopAutomatic();
  c.update({id:c.id,phase:'results'});
  assert.equal(c.autoResolution(p),null);
  assert.deepEqual(c.resolution(p).selected,[1]);
  c.resetAutomatic();
  assert.deepEqual(c.autoResolution({...p,resolveScope:'selected'}).selected,[1]);
});
test('首选音质在可用独立音轨中取最接近的码率，手选优先，混流和附件不会指定音轨',()=>{
  const {preferredAudio}=require('../web/model.js');
  const tracks=[{audioCodec:'FLAC'},{audioRate:193},{audioRate:127},{audioRate:64}];
  assert.equal(preferredAudio(tracks,'best'),1);
  assert.equal(preferredAudio(tracks,'192'),2);
  assert.equal(preferredAudio(tracks,'128'),3);
  assert.equal(preferredAudio(tracks,'64'),4);
  assert.equal(preferredAudio([{audioRate:192},{audioRate:64}],'128'),2);
  assert.equal(preferredAudio([{},{}],'64'),1);
  assert.equal(preferredAudio([],'64'),0);
  assert.equal(preferredAudio(tracks,'4K'),1);
  const c=new Catalog('audio'),p=preferences({audioQuality:'64'});
  const split={height:720,video:{size:8000,bitrate:900},size:10000,codec:'H.264'};
  const item={link:1,status:'resolved',preselected:true,options:[split,{height:360}],audioTracks:[{audioRate:192},{audioRate:64,audioSize:300}]};
  c.update({id:c.id,phase:'results',items:[item,{link:2,status:'pending',preselected:true}]});
  assert.deepEqual(c.submission(p).request.audioTracks,{1:2});
  assert.equal(c.picked(item,'best','','',1,'64').size,8300);
  assert.equal(c.picked(item,'best','','',1,'64').bitrate,964);
  assert.equal(c.picked(item,'best','','audio',0,'64').audioSize,300);
  assert.deepEqual(c.submission({...p,mode:'audio'}).request.audioTracks,{1:2});
  assert.equal(c.submission({...p,mode:'extras',cover:true}).request.audioTracks,undefined);
  c.audioChoices.set(1,1);
  assert.deepEqual(c.submission(p).request.audioTracks,{1:1});
  c.choices.set(1,2);
  assert.equal(c.submission(p).request.audioTracks,undefined);
  assert.equal(c.audioResolution({...p,mode:'extras'}),null);
  assert.equal(c.audioResolution(preferences()),null);
  assert.deepEqual(c.audioResolution(p).selected,[2]);
});
test('升级时沿用旧版关闭更新的选择，新设置优先',()=>{
  assert.equal(preferences(null,'off').autoUpdate,false);
  assert.equal(preferences({quality:'720'},'off').autoUpdate,false);
  assert.equal(preferences({autoUpdate:true},'off').autoUpdate,true);
  assert.equal(preferences({autoUpdate:false},'on').autoUpdate,false);
});
test('恢复默认下载内容时不改变文件名、并发数和通用设置',()=>{
  const {mediaConfig}=require('../web/model.js');
  const old=preferences({naming:'{标题}',theme:'light',audioQuality:'64',quality:'720',mode:'audio',cover:true,subtitles:['auto']});
  assert.deepEqual(preferences({...old,...mediaConfig()}),preferences({naming:'{标题}',theme:'light'}));
});
test('升级保留当前下载内容，忽略旧版预设',()=>{
  const original={quality:'720',audioQuality:'128',subtitles:['auto'],profiles:[
    {name:'默认预设',mode:'audio',audioQuality:'64'},
    {name:'我的视频',quality:'1080',codec:'H.264',cover:true}
  ]};
  const saved=preferences(original);
  assert.equal(saved.quality,'720');
  assert.equal(saved.audioQuality,'128');
  assert.deepEqual(saved.subtitles,['auto']);
  assert.equal('profiles' in saved,false);
  assert.equal(saved.mode,'');
  assert.equal(saved.cover,false);
  assert.deepEqual(preferences(saved),saved);
});
test('忽略损坏的旧预设，保留自动解析、更新选项和音质',()=>{
  const {namingPreview}=require('../web/model.js');
  const defaults=preferences();
  assert.deepEqual(preferences({autoResolve:'true',resolveScope:'visible',audioQuality:'320',autoUpdate:'off',profiles:{}}),defaults);
  const p=preferences({audioQuality:'128',resolveScope:'all',autoResolve:true,autoUpdate:false,
    profiles:[null,{}, {name:'   '},{name:'标题\n入侵'},{name:'追剧',mode:'extras'}, {name:' 学习 ',quality:'720',cover:true,audioQuality:'64',subtitles:['en'],notify:true,theme:'light',folder:'ignore',naming:'{作者}'},{name:'学习',mode:'audio'}]});
  assert.equal('profiles' in p,false);
  assert.equal(p.theme,'dark');
  assert.equal(p.audioQuality,'128');
  assert.equal(p.autoUpdate,false);assert.equal(p.autoResolve,true);
  assert.deepEqual(preferences(p),p);
  assert.match(namingPreview('{标题} {音质}',p),/128 kbps/);
  assert.doesNotMatch(namingPreview('{音质}',{...p,mode:'extras'}),/kbps/);
});

const {Batches}=require('../web/model.js');
test('队列翻页按原编号保留标题、失败原因和暂停项，其他批次的进度不改变当前页',()=>{
  const q=new Batches();
  const state={id:'a',links:102,waiting:101,pages:3,page:1,pageSize:50,status:'downloading',failed:1,paused:1};
  const active={link:1,title:'进行中',status:'downloading'};
  const failed={link:52,title:'失败项',status:'failed',message:'读取失败'};
  q.update({...state,reply:'restore',items:[active,{link:2,title:'视频二',status:'queued'}]});
  q.update({id:'b',status:'paused',links:3,reply:'restore'});
  q.update({...state,page:2,reply:'page',items:[active,failed,{link:53,status:'paused'}]});
  q.update({id:'b',status:'downloading',links:3,page:1,items:[{link:1,title:'另一批'}]});
  assert.equal(q.current.state.id,'a');
  assert.equal(q.current.state.page,2);
  assert.equal(q.current.state.items[1].message,'读取失败');
  assert.equal(q.current.state.items[2].status,'paused');
  assert.equal(q.current.previews[0].title,'进行中');
  assert.equal(q.current.previews[1].title,'视频二');
  assert.equal(q.current.previews[51].title,'失败项');
  assert.equal(q.remaining,105);
  q.update({...state,page:2,reply:'retryFailed',failed:0,items:[{link:52,status:'retrying'},{link:53,status:'paused'}]});
  assert.equal(q.current.state.paused,1);
  assert.equal(q.current.previews[51].title,'失败项');
  assert.equal(q.current.state.items[0].message,undefined);
});
test('批次按 ID 隔离，同一序号的标题、完成记录、勾选页和目录不串批',()=>{
  const q=new Batches();
  q.update({id:'a',batch:1,status:'preparing',reply:'startSelected',links:2,folder:'a/'},[{title:'A1'},{title:'A2'}]);
  q.current.finished=true;
  q.current.cleared.add(1);
  q.update({id:'b',batch:2,status:'queued',reply:'startSelected',links:1,folder:'b/'},[{title:'B1'}]);
  assert.equal(q.current.state.id,'b');
  q.update({id:'a',batch:1,status:'paused',links:2,folder:'a/',finished:[1],completed:1});
  assert.equal(q.current.state.folder,'b/');
  assert.equal(q.current.previews[0].title,'B1');
  assert.equal(q.current.cleared.size,0);
  assert.equal(q.current.finished,false);
  assert.equal(q.running,1);
  assert.equal(q.remaining,2);
  assert.ok(q.select('a'));
  assert.equal(q.current.previews[1].title,'A2');
  assert.equal(q.current.finished,true);
  assert.ok(q.current.cleared.has(1));
  assert.ok(!q.select('unknown'));
  q.update({id:'b',batch:2,status:'done',links:1,finished:[1],completed:1,folder:'b/'});
  assert.equal(q.current.state.id,'a');
  assert.equal(q.running,0);
  assert.equal(q.remaining,1);
  q.remove('a');
  assert.equal(q.current.state.id,'b');
  assert.equal(q.current.finished,true);
  assert.ok(!q.update({id:'a',status:'downloading',links:2}));
  assert.equal(q.size,1);
  q.remove('b');
  assert.equal(q.size,0);
  assert.equal(q.current,undefined);
});

test('恢复多个暂停批次，清空一批只影响对应记录，聚合状态包含后台下载',()=>{
  const q=new Batches();
  for (const id of ['a','b','c']) q.update({id,status:'paused',reply:'restore',links:4,completed:1,removed:1});
  assert.equal(q.current.state.id,'a');
  assert.equal(q.remaining,6);
  q.update({id:'c',status:'retrying',links:4,completed:1,removed:1});
  assert.equal(q.running,1);
  q.update({id:'a',status:'done',links:4,completed:3});
  assert.equal(q.current.finished,true);
  q.remove('a');
  assert.equal(q.current.state.id,'c');
  assert.equal(q.size,2);
  assert.equal(q.running,1);
  q.clear();
  assert.equal(q.running,0);
  assert.equal(q.remaining,0);
});

test('首页区分排队、运行和失败，退出保护也覆盖排队任务',()=>{
  const q=new Batches();
  for (const [id,status] of Object.entries({a:'queued',b:'failed',c:'downloading',d:'paused',e:'done'}))
    q.update({id,status,reply:'restore',links:2});
  assert.deepEqual(q.counts,{running:2,queued:1,failed:1,remaining:8});
  q.update({id:'c',status:'done',links:2});
  assert.equal(q.running,1);
  q.remove('a');
  assert.equal(q.running,0);
  assert.deepEqual(q.counts,{running:0,queued:0,failed:1,remaining:4});
});

test('等待网络的批次仍受退出保护，手动暂停后停止自动重试',()=>{
  const {Batches,runningBatch}=require('../web/model.js');
  const q=new Batches();
  const s={id:'pending',status:'reconnecting',links:3,finished:[1]};
  q.update({...s,reply:'startSelected',status:'preparing'});
  q.update(s);
  assert.ok(runningBatch(s));
  assert.equal(q.running,1);
  assert.equal(q.remaining,2);
  q.update({...s,status:'paused'});
  assert.equal(q.running,0);
});

test('共享调度模式可升级旧偏好并独立于输出格式',()=>{
  const old={concurrency:7,rateKiB:4096,mode:'audio'};
  for (const raw of [undefined,'bad','speed',{},null,true,'eco','performance','balanced']) {
    const expected=['eco','performance','balanced'].includes(raw)?raw:'balanced';
    const got=preferences({...old,performanceMode:raw});
    assert.equal(got.performanceMode,expected);
    for (const key of Object.keys(old)) assert.equal(got[key],old[key]);
    assert.deepEqual(preferences(JSON.parse(JSON.stringify(got))),got);
  }
});
