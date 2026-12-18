'use strict';

const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');

const id='7719846097094479154', other='7719846097094479155';
const page='https://www.douyin.com/video/'+id;
const play='https://v11.douyinvod.com/path/video.mp4?test=temporary';
const {parse, Catalog, preferences, qualityLabel}=require('../web/model.js');

test('粘贴完整分享文案、详情页和弹窗时提取原始十进制作品号，去掉追踪参数并保留其他站点',()=>{
  const result=parse('5.82 12/12 :6pm WZM:/ 分享文案 # 测试 https://v.douyin.com/RSjGGwrvWZQ/?from=copy 复制此链接，打开抖音！\n'+
    page+'?from=share。\nhttps://www.douyin.com/user/example?modal_id='+id+' https://www.iesdouyin.com/share/video/'+id+'/ https://example.org/video?a=1');
  assert.deepEqual([...result.urls],['https://v.douyin.com/RSjGGwrvWZQ/',page,'https://example.org/video?a=1']);
  assert.deepEqual([...parse('分享 https://v.douyin.com/AbC123/复制此链接').urls],['https://v.douyin.com/AbC123/']);
  assert.ok(parse('https://www.douyin.com/note/'+id).error);
  assert.ok(parse('https://www.douyin.com/user/abc').error);
  assert.ok(parse('https://v.douyin.com/a/b/c').error);
  assert.ok(parse(page+'?modal_id='+other).error);
  assert.ok(parse(page+'?modal_id='+id+'&modal_id='+other).error);
  assert.ok(parse('https://www.douyin.com/live/123?modal_id='+id).error);
  assert.equal(parse('https://www.douyin.com.invalid/video/'+id).urls[0],'https://www.douyin.com.invalid/video/'+id);
});

test('竖屏使用短边标注与选择画质，其他站点保持限高逻辑',()=>{
  const catalog=new Catalog('search');
  const options=[{width:1080,height:1920,edge:1080},{width:720,height:1280,edge:720},{width:540,height:960,edge:540}];
  const item={link:1,status:'resolved',options};
  assert.equal(catalog.choice(item,'720'),2);
  assert.equal(catalog.choice(item,'1080'),1);
  assert.equal(catalog.choice({...item,options:options.map(({height,width})=>({height,width}))},'720'),3);
  assert.equal(qualityLabel(options[1]),'720p');
  assert.equal(qualityLabel({height:1280}),'1280p');
  catalog.update({id:'search',phase:'results',items:[item]});
  catalog.setVisible([item],true);
  assert.equal(catalog.submission(preferences({quality:'720'})).request.formats[1],2);
  catalog.choices.set(1,1);
  assert.equal(catalog.choice(item,'720'),1);
});

test('读取授权默认关闭，混合输入能分别识别两个站点，保留其他网站的中文路径',()=>{
  assert.equal(preferences({}).douyinAccess,false);
  assert.equal(preferences({douyinAccess:'true'}).douyinAccess,false);
  assert.equal(preferences({douyinAccess:true}).douyinAccess,true);
  const result=parse('https://www.bilibili.com/video/BV1GJ411x7h7 '+page+' https://example.com/打开链接');
  assert.equal(result.hasDouyin,true);
  assert.equal(result.hasBili,true);
  assert.equal(decodeURI(result.urls[2]),'https://example.com/打开链接');
  assert.equal(parse('https://www.douyin.com.invalid/video/1').hasDouyin,false);
});

// 使用纯测试数据模拟不同播放器，不从外部网页读取凭证或测试数据。
function entry(awemeId=id){
  return {awemeId,desc:'测试标题',download:{allowDownload:false,url:'not-for-use'},video:{
    width:720,height:1280,duration:160299,cover:'https://p3.douyinpic.com/cover.jpeg',
    bitRateList:[
      {fileId:'full',width:720,height:1280,format:'mp4',isH265:0,dataSize:5000,bitRate:650000,playAddr:[{src:play},{src:'http://bad.invalid'}]},
      {fileId:'separate',width:1080,height:1920,format:'dash',audioFileId:'pair',isH265:1,dataSize:8000,bitRate:900000,playAddr:[{src:play+'-large'}]}
    ],bitRateAudioList:[
      {fileId:'wrong',size:222,urlList:[{src:play+'-wrong'}]},
      {fileId:'pair',size:500,urlList:[{src:play+'-audio'}]}
    ]
  }};
}
function video(info,top=0){
  return {currentSrc:'blob:https://www.douyin.com/local',videoWidth:720,videoHeight:1280,readyState:4,duration:160.299,paused:false,
    getBoundingClientRect:()=>({width:480,height:800,top,bottom:top+800,left:0,right:480}),closest:()=>({}),
    parentElement:info?{'__reactFiber$player':{memoizedProps:{awemeInfo:info}}}:null};
}
function read(videos,expected=id,download=true,url=page,message=''){
  const env=vm.createContext({URL,TextEncoder,location:new URL(url),innerWidth:1000,innerHeight:800,
    document:{body:{innerText:message},title:'测试标题',querySelectorAll:()=>videos,querySelector:()=>null},
    getComputedStyle:()=>({display:'block',visibility:'visible',opacity:'1'})});
  vm.runInContext(fs.readFileSync(require.resolve('../host/douyin.js'),'utf8'),env);
  // 桌面版同样向独立页面传入作品号和用途。
  return env.queryDouyinPage(expected,download);
}

test('未开启下载时使用实际播放的 MP4 和严格配对的 DASH，解析消息没有临时播放地址',()=>{
  const v=video(entry());
  const info=read([v],id,false);
  assert.equal(info.id,id);
  assert.equal(info.duration,160299);
  assert.equal(info.tracks.length,2);
  assert.equal(info.tracks[1].audio.fileID,'pair');
  assert.equal(info.tracks[0].fileID,undefined);
  assert.doesNotMatch(JSON.stringify(info),/temporary|not-for-use|douyinvod/);
  const got=read([v]);
  assert.equal(got.state,'ok');
  assert.equal(got.tracks[0].codec,'h264');
  assert.equal(got.tracks[0].needAudio,true);
  assert.deepEqual([...got.tracks[0].urls],[play]);
  assert.equal(got.tracks[1].split,true);
  assert.equal(got.tracks[1].audio.urls[0],play+'-audio');
  assert.doesNotMatch(JSON.stringify(got),/wrong|not-for-use|bad\.invalid/);
});

test('命名只读取当前作品公开昵称和发布时间，不转发作者对象',()=>{
  const v=video({...entry(),author:{nickname:'山海',uid:'private-field'},createTime:1735660800});
  const result=read([v],id,false);
  assert.equal(result.author,'山海');
  assert.equal(result.published,1735660800);
  assert.doesNotMatch(JSON.stringify(result),/private-field|uid/);
  assert.equal(read([v],id,true).author,undefined);
  const missing=read([video({...entry(),author:{nickname:{}},createTime:'unknown'})],id,false);
  assert.equal(missing.state,'ok');
  assert.ok(!missing.author && !missing.published);
});

test('当前页只选可见作品，排除预加载、广告和已切换作品',()=>{
  const front=video(entry()),next=video(entry(other),900);
  const feed='https://www.douyin.com/';
  assert.equal(read([next,front],'',false,feed).id,id);
  assert.notEqual(read([next,front],other,true,feed).state,'ok');
  assert.notEqual(read([video(entry(other))],id).state,'ok');
  assert.notEqual(read([video({...entry(),isAds:true})]).state,'ok');
  assert.notEqual(read([front],id,true,'https://evil.invalid/video/'+id).state,'ok');
  assert.equal(read([front],'',false,page+'?modal_id='+id+'&modal_id='+other).state,'changed');
  assert.equal(read([front],'',false,'https://www.douyin.com/video/'+other+'?modal_id='+id).state,'changed');
  assert.notEqual(read([video(entry(Number(id)))],'',false,feed).state,'ok');
});

test('受保护、试看、私密、缺音轨、陌生来源、未播放的页面不能生成有效下载项',()=>{
  for (const change of [
    x=>x.isPrivate=true,x=>x.isPreview=true,x=>x.video.isDrm=true,
    x=>{x.video.bitRateList=x.video.bitRateList.slice(1);x.video.bitRateAudioList=[];},
    x=>{for(const r of x.video.bitRateList)r.playAddr=[{src:'https://v.douyinvod.com.invalid/a'}];},
    x=>{for(const r of x.video.bitRateList)r.playerAccessKey='protected';}
  ]){
    const x=entry();change(x);
    assert.notEqual(read([video(x)]).state,'ok');
  }
  assert.notEqual(read([{...video(entry()),mediaKeys:{}}]).state,'ok');
  assert.notEqual(read([]).state,'ok');
  assert.equal(read([],id,true,page,'请完成下列验证后继续').state,'verify');
});

test('标准详情页可降级到明确对应的普通视频，信息流不能拿不明作品的直链',()=>{
  const v={...video(null),currentSrc:play};
  assert.equal(read([v]).tracks[0].urls[0],play);
  assert.notEqual(read([v],'',true,'https://www.douyin.com/').state,'ok');
  assert.notEqual(read([v],other).state,'ok');
});
