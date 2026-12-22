'use strict';

const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');

const id='7719846097094479154', other='7719846097094479155';
const page='https://www.douyin.com/video/'+id;
const note='https://www.douyin.com/note/'+id;
const play='https://v11.douyinvod.com/path/video.mp4?test=temporary';
const {parse, Catalog, preferences, qualityLabel}=require('../web/model.js');

test('粘贴完整分享文案、详情页和弹窗时提取原始十进制作品号，去掉追踪参数并保留其他站点',()=>{
  const result=parse('5.82 12/12 :6pm WZM:/ 分享文案 # 测试 https://v.douyin.com/RSjGGwrvWZQ/?from=copy 复制此链接，打开抖音！\n'+
    page+'?from=share。\nhttps://www.douyin.com/user/example?modal_id='+id+' https://www.iesdouyin.com/share/video/'+id+'/ https://example.org/video?a=1');
  assert.deepEqual([...result.urls],['https://v.douyin.com/RSjGGwrvWZQ/',page,'https://example.org/video?a=1']);
  assert.deepEqual([...parse('分享 https://v.douyin.com/AbC123/复制此链接').urls],['https://v.douyin.com/AbC123/']);
  assert.deepEqual(parse('https://www.douyin.com/note/'+id+'?from=copy').urls,['https://www.douyin.com/note/'+id]);
  assert.deepEqual(parse('https://live.douyin.com/123?from=room https://www.douyin.com/live/123').urls,['https://live.douyin.com/123']);
  assert.deepEqual(parse(page+' https://www.douyin.com/note/'+id).urls,[page]);
  assert.ok(parse('https://live.douyin.com/111/other').error);
  assert.ok(parse('https://live.douyin.com/111?modal_id=123').error);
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
  return {awemeId,desc:'测试标题',download:{allowDownload:true,url:'not-for-use'},video:{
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
    getBoundingClientRect:()=>({width:480,height:800,top,bottom:top+800,left:0,right:480}),closest:s=>s.includes('video-detail')?{}:null,
    parentElement:info?{'__reactFiber$player':{memoizedProps:{awemeInfo:info}}}:null};
}
function read(videos,expected=id,download=true,url=page,message='',gates=[],photos=[]){
  const env=vm.createContext({URL,TextEncoder,location:new URL(url),innerWidth:1000,innerHeight:800,
    document:{body:{innerText:message},title:'测试标题',querySelectorAll:s=>s==='video'?videos:s.startsWith('img')?photos:gates},
    getComputedStyle:()=>({display:'block',visibility:'visible',opacity:'1'})});
  vm.runInContext(fs.readFileSync(require.resolve('../host/douyin.js'),'utf8'),env);
  // 桌面版同样向独立页面传入作品号和用途。
  return env.queryDouyinPage(expected,download);
}

test('播放器加载前的登录入口不等于观看受限，明确的验证、遮罩与作品限制仍然优先',()=>{
  const text='首页\n精选\n请先登录\n验证码登录\n获取验证码';
  for(const extra of ['', '登录后继续评论', '登录后继续点赞'])
    assert.equal(read([],id,false,page,text+'\n'+extra).state,'loading');
  for(const prompt of ['安全验证','请完成下列验证后继续','登录后才能观看','登录后继续观看','请先登录后观看完整视频'])
    assert.equal(read([],id,false,page,text+'\n'+prompt).state,'verify');
  const item=entry();
  const player=video(item);
  assert.equal(read([player],id,false,page,text).state,'ok');
  for (const innerText of ['请先登录','请输入验证码','登录后观看']) {
    const mask={innerText,getBoundingClientRect:player.getBoundingClientRect};
    assert.equal(read([player],id,false,page,text,[mask]).state,'verify');
  }
  item.status={allow_play:false};
  for (const transfer of [false,true])
    assert.equal(read([player],id,transfer,page,text).state,'denied');
});

test('普通视频的下载菜单和评论弹窗不会提前结束读取，真实的登录和播放遮罩仍阻止读取',()=>{
  const player=video(entry());
  for (const text of ['暂不支持下载','此作品禁止下载','不允许下载','请先登录后发表评论','验证码登录','登录后继续评论']) {
    assert.equal(read([],id,false,page,text).state,'loading',text);
    const gate={innerText:text,getBoundingClientRect:player.getBoundingClientRect};
    assert.equal(read([player],id,true,page,text,[gate]).state,'ok',text);
  }
  for (const [innerText,state] of [['请先登录','verify'],['请输入验证码','verify'],['安全验证','verify'],
      ['登录后才能观看','verify'],['付费观看','denied'],['仅自己可见','denied'],['作品已删除','unavailable']]) {
    const mask={innerText,getBoundingClientRect:player.getBoundingClientRect};
    assert.equal(read([player],id,true,page,'',[mask]).state,state,innerText);
  }
  for (const selector of ['login-modal','verify-dialog']) {
    const mask={innerText:'验证码登录',getBoundingClientRect:player.getBoundingClientRect,matches:s=>s.includes(selector)};
    assert.equal(read([player],id,true,page,'',[mask]).state,'verify');
  }
});

test('普通视频只读取当前作品播放清单或已确认的当前媒体，不依赖网页下载菜单',()=>{
  const modal='https://www.douyin.com/jingxuan?modal_id='+id;
  for (const option of [{allowDownload:false},{allow_download:0}]) {
    const item=entry();
    item.download={...option,url:'https://another.douyinvod.com/ignored.mp4'};
    const player=video(item);
    for (const url of [page,modal]) {
      const meta=read([player],id,false,url);
      assert.equal(meta.state,'ok');
      assert.deepEqual(Array.from(meta.tracks,t=>t.width),[720,1080]);
      assert.doesNotMatch(JSON.stringify(meta),/douyinvod|ignored/);
      const media=read([player],id,true,url);
      assert.deepEqual(Array.from(media.tracks,t=>t.urls[0]),[play,play+'-large']);
      assert.equal(media.tracks[1].audio.urls[0],play+'-audio');
      assert.doesNotMatch(JSON.stringify(media),/ignored/);
    }
    for (const change of [x=>x.videoControl={allowPlay:false},x=>x.status={allow_play:false},x=>x.canPlay=false,
        x=>x.isPrivate=true,x=>x.isPaid=true,x=>x.video.isDrm=true,x=>x.isPreview=true]) {
      const restricted={...entry(),download:{...option}};
      change(restricted);
      assert.notEqual(read([video(restricted)],id,true,modal).state,'ok');
    }
    item.video={preventDownload:true};
    assert.equal(read([{...player,currentSrc:play}],id,true,modal).tracks[0].urls[0],play);
  }
});

test('下载按钮状态不影响当前视频的播放清单和配对音轨，仍然核对播放权限',()=>{
  const item=entry();
  item.allowDownload=false;
  item.download.preventDownload=true;
  item.download.can_download=false;
  item.status={allow_download:false};
  item.videoControl={disableDownload:true};
  item.video.preventDownload=true;
  item.video.bitRateList[0].allowDownload=false;
  item.video.bitRateAudioList[1].allow_download=false;
  const player={...video(item),closest:s=>s.includes('data-allow-download')?{}:null};
  const meta=read([player],id,false);
  assert.equal(meta.state,'ok');
  assert.deepEqual(Array.from(meta.tracks,t=>t.width),[720,1080]);
  assert.doesNotMatch(JSON.stringify(meta),/temporary|douyinvod/);
  assert.equal(read([player]).tracks[1].audio.urls[0],play+'-audio');
  item.status.allow_play=false;
  assert.equal(read([player]).state,'denied');
});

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

test('普通作品缺少下载选项且原生菜单隐藏时，仍能识别已有播放规格和配对音轨',()=>{
  const x=entry();
  delete x.download;
  const v={...video(x),controlsList:{contains:s=>s==='nodownload'}};
  const meta=read([v],id,false);
  assert.equal(meta.state,'ok');
  assert.deepEqual(Array.from(meta.tracks,t=>t.width),[720,1080]);
  assert.doesNotMatch(JSON.stringify(meta),/temporary|douyinvod/);
  const selected=read([v]);
  assert.equal(selected.tracks[0].urls[0],play);
  assert.equal(selected.tracks[1].audio.urls[0],play+'-audio');
  x.status={allow_play:false};
  assert.equal(read([v]).state,'denied');
  assert.equal(read([v],id,false).state,'denied');
});

test('数字和文本状态的含义一致，字符串零和 false 不误判成私密、试看或加密',()=>{
  const x=entry();
  x.download=null;
  const v=video(x);
  for (const value of [false,0,'0','false']) {
    x.status={isPrivate:value};
    x.isPrivate=value;x.isPreview=value;x.video.isDrm=value;x.isAds=value;
    assert.equal(read([v]).state,'ok');
  }
  x.isPrivate='1';
  assert.equal(read([v]).state,'denied');
  x.isPrivate=false;x.canPlay='0';
  assert.equal(read([v]).state,'denied');
  x.canPlay=true;x.video.isDrm='true';
  assert.equal(read([v]).state,'protected');
});

test('同一详情页的普通视频缺少画质列表时使用就绪的当前媒体，检索摘要不含媒体地址',()=>{
  const x={awemeId:id,desc:'来自原作品',video:{duration:160299}};
  const v={...video(x),currentSrc:play};
  const result=read([v],id,false);
  assert.equal(result.state,'ok');
  assert.equal(result.title,'来自原作品');
  assert.deepEqual(Array.from(result.tracks,t=>[t.width,t.height]),[[720,1280]]);
  assert.doesNotMatch(JSON.stringify(result),/temporary|douyinvod/);
  assert.equal(read([v]).tracks[0].urls[0],play);
  for(const change of [{currentSrc:'blob:'+page},{currentSrc:'https://untrusted.invalid/sample.mp4'},{readyState:0},{mediaKeys:{}}])
    assert.notEqual(read([{...v,...change}]).state,'ok');
  assert.notEqual(read([v,video(entry(other))]).state,'ok');
  assert.notEqual(read([v],id,true,'https://www.douyin.com/').state,'ok');
  x.video.bitRateList=[{isDrm:true,width:720,height:1280,playAddr:[play]}];
  assert.equal(read([v]).state,'protected');
  x.video.bitRateList=[{format:'dash',width:720,height:1280,playAddr:[play],audioFileId:'missing'}];
  assert.notEqual(read([v]).state,'ok');
  x.video.bitRateList=[{allowPlay:false,format:'mp4',width:720,height:1280,playAddr:[play]}];
  assert.notEqual(read([v]).state,'ok');
});

test('精选弹窗仅从作品号一致的详情播放器补齐当前视频，不把背景推荐当成作品',()=>{
  const modal='https://www.douyin.com/jingxuan?modal_id='+id;
  const item={awemeId:id,desc:'当前精选作品',video:{duration:160299}};
  const player={...video(item),currentSrc:play,paused:true};
  const background={...video(entry(other)),currentSrc:play+'-recommend'};
  const result=read([background,player],'',false,modal);
  assert.equal(result.state,'ok');
  assert.equal(result.id,id);
  assert.equal(result.title,'当前精选作品');
  assert.doesNotMatch(JSON.stringify(result),/temporary|douyinvod/);
  assert.deepEqual(Array.from(read([background,player],id,true,modal).tracks[0].urls),[play]);
  for (const players of [[background],[{...video(null),currentSrc:play}],[player,{...player,currentSrc:play+'-other'}],
        [{...player,closest:()=>null}],[{...player,mediaKeys:{}}],[{...player,currentSrc:'blob:'+page}]])
    assert.notEqual(read(players,id,true,modal).state,'ok');
  item.status={allow_play:false};
  assert.equal(read([player],id,true,modal).state,'denied');
  item.status={};
  item.video.bitRateList=[{format:'dash',audioFileId:'missing',playAddr:[play]}];
  assert.notEqual(read([player],id,true,modal).state,'ok');
});

test('关注及推荐直播间即使带有推荐作品或弹窗参数，也不会被作为普通视频读取',()=>{
  for(const route of ['follow','root']){
    const live='https://www.douyin.com/'+route+'/live/123?anchor_id=456';
    for(const url of [live,live+'&modal_id='+id])
      assert.equal(read([video(entry())],'',false,url).state,'unavailable');
  }
});

test('后台播放器推迟加载时，按已识别的当前作品尺寸检索，不使用网页布局宽高',()=>{
  const item={awemeId:id,video:{width:720,height:1280,duration:2000}};
  const player={...video(item),currentSrc:play,readyState:0,videoWidth:0,videoHeight:0};
  const info=read([player],id,false);
  assert.equal(info.state,'ok');
  assert.deepEqual(Array.from(info.tracks,t=>[t.width,t.height]),[[720,1280]]);
  assert.equal(read([player]).tracks[0].urls[0],play);
  assert.notEqual(read([{...player,error:{code:4}}]).state,'ok');
  assert.notEqual(read([{...player,currentSrc:'blob:'+page}]).state,'ok');
  item.video.width=0;
  assert.notEqual(read([player]).state,'ok');
});

test('没有画质清单的单一媒体保留已声明的编码，未知编码或不匹配的尺寸不作猜测',()=>{
  const item={awemeId:id,video:{width:720,height:1280,codecType:'avc1',duration:2000}};
  const player={...video(item),currentSrc:play};
  assert.equal(read([player],id,false).tracks[0].codec,'h264');
  assert.equal(read([player]).tracks[0].codec,'h264');
  item.video.codecType='hevc';
  assert.equal(read([player]).tracks[0].codec,'h265');
  item.video.codecType='av01';
  assert.equal(read([player]).tracks[0].codec,'av1');
  item.video.width=1080;
  assert.equal(read([player]).tracks[0].codec,'unknown');
  item.video.width=720;
  delete item.video.codecType;
  assert.equal(read([player]).tracks[0].codec,'unknown');
});

test('媒体清单没有写宽高时只用同一播放源的实际尺寸补足',()=>{
  const item={awemeId:id,video:{duration:160299,playAddr:{urlList:[play]}}};
  const player={...video(item),currentSrc:play};
  const got=read([player]);
  assert.equal(got.state,'ok');
  assert.equal(got.tracks[0].width,720);
  assert.equal(got.tracks[0].height,1280);
  assert.equal(got.tracks[0].urls[0],play);
  assert.notEqual(read([{...player,currentSrc:play+'other'}]).state,'ok');
  item.video.playAddr.allowPlay=false;
  assert.notEqual(read([player]).state,'ok');
});

test('详情页只有作品标识和状态时仍核对访问、当前作品和媒体来源',()=>{
  const item={awemeId:id,desc:'单条详情',canPlay:false};
  const player={...video(item),currentSrc:play};
  assert.equal(read([player]).state,'denied');
  item.canPlay=true;
  assert.equal(read([player],id,false).title,'单条详情');
  item.awemeId=other;
  assert.equal(read([player]).state,'changed');
});

test('同页播放器有多个时，按详情页作品号匹配并保留暂停作品的画质',()=>{
  const matching={...video(entry()),paused:true};
  const otherItem=video(entry(other));
  const result=read([otherItem,matching]);
  assert.equal(result.state,'ok');
  assert.equal(result.id,id);
  assert.equal(result.tracks.length,2);
  assert.notEqual(read([otherItem,matching],id,true,'https://www.douyin.com/').state,'ok');
  matching.mediaKeys={};
  assert.equal(read([otherItem,matching]).state,'protected');
});

test('空字段不遮住同一播放器已提供的另一种画质和地址字段',()=>{
  const x=entry();
  x.video.bit_rate=x.video.bitRateList;
  x.video.bitRateList=[];
  x.video.bit_rate_audio_list=x.video.bitRateAudioList;
  x.video.bitRateAudioList=[];
  x.video.bit_rate[0].playAddr={urlList:[],url_list:[play]};
  const result=read([video(x)]);
  assert.equal(result.state,'ok');
  assert.equal(result.tracks[0].urls[0],play);
  assert.equal(result.tracks[1].audio.urls[0],play+'-audio');
});

test('播放清单的尺寸和大小可随本档地址提供，不能套用另一档地址的属性',()=>{
  const item={aweme_id:id,video:{bit_rate:[
    {is_h265:1,bit_rate:1600000,play_addr:{url_list:[play],width:1080,height:1920,data_size:8000,file_hash:'full'}},
    {isH265:0,playAddr:{urlList:[{src:play+'-low'}],width:'720',height:'1280',dataSize:'5000'},
      play_addr:{url_list:[play+'-other'],width:640,height:360,data_size:3000}}
  ]}};
  const v=video(item);
  const meta=read([v],id,false);
  assert.equal(meta.state,'ok');
  assert.deepEqual(Array.from(meta.tracks,t=>[t.width,t.height,t.size,t.codec]),
    [[1080,1920,8000,'h265'],[720,1280,5000,'h264']]);
  assert.doesNotMatch(JSON.stringify(meta),/douyinvod|temporary|full/);
  const download=read([v]);
  assert.equal(download.tracks[0].fileID,'full');
  assert.deepEqual(Array.from(download.tracks,t=>t.urls[0]),[play,play+'-low']);
  item.video.bit_rate[0].play_addr.allow_play=false;
  item.video.bit_rate[1].playAddr.isDrm=true;
  assert.notEqual(read([v]).state,'ok');
});

test('在同一播放器组件中跳过空的作品字段，优先遵守最近一层的作品号和权限',()=>{
  const player=video(null);
  const detail={memoizedProps:{awemeInfo:{},awemeDetail:entry()}};
  player.__reactFiber$test=detail;
  assert.equal(read([player]).state,'ok');
  player.__reactFiber$test={memoizedProps:{awemeInfo:{awemeId:id,canPlay:false}},return:detail};
  assert.equal(read([player]).state,'denied');
  player.__reactFiber$test.memoizedProps.awemeInfo={awemeId:other};
  assert.equal(read([player]).state,'changed');
});

test('播放器和外层清单指向不同作品时，详情与精选均不得借用当前媒体',()=>{
  const player={...video({awemeId:id}),currentSrc:play+'-other'};
  player.parentElement.__reactFiber$player.return={memoizedProps:{awemeInfo:entry(other)}};
  const conflicting=video({...entry(),aweme_id:other});
  for (const url of [page,'https://www.douyin.com/jingxuan?modal_id='+id]) {
    for (const transfer of [false,true]) {
      assert.equal(read([player],id,transfer,url).state,'changed');
      assert.equal(read([conflicting],id,transfer,url).state,'changed');
    }
  }
});

test('分享页路径与弹窗作品号冲突时拒绝读取，即使可见播放器恰好匹配弹窗号',()=>{
  for (const kind of ['video','note']) {
    const url='https://www.douyin.com/share/'+kind+'/'+other+'/?modal_id='+id;
    for (const transfer of [false,true])
      assert.equal(read([video(entry())],id,transfer,url).state,'changed');
  }
});

test('同一作品的空播放器不能遮住其他组件中的播放限制、完整清单或分轨要求',()=>{
  for (const sibling of [true,false]) {
    const player={...video({awemeId:id,video:{}}),currentSrc:play+'-native'};
    const node=player.parentElement.__reactFiber$player;
    const rich=entry();
    if (sibling) node.memoizedProps.awemeDetail=rich;
    else node.return={memoizedProps:{awemeInfo:rich}};
    const modal='https://www.douyin.com/jingxuan?modal_id='+id;
    for (const url of [page,modal]) {
      rich.status={allow_play:false};
      for (const transfer of [false,true])
        assert.equal(read([player],id,transfer,url).state,'denied');
      rich.status={allow_download:false};
      rich.video=entry().video;
      const result=read([player],id,true,url);
      assert.deepEqual(Array.from(result.tracks,t=>t.urls[0]),[play,play+'-large']);
      rich.video={bitRateList:[{format:'dash',width:720,height:1280,playAddr:[play],audioFileId:'missing'}]};
      assert.notEqual(read([player],id,true,url).state,'ok');
      rich.video={playAddr:{urlList:[],allowPlay:false}};
      assert.notEqual(read([player],id,true,url).state,'ok');
    }
  }
});

test('原始字段中的加密、试看和分轨约束与播放器字段等效，隐藏预加载作品不可选',()=>{
  const addr={url_list:[play],width:720,height:1280};
  for (const change of [{is_encrypted:true},{drm_type:1},{player_access_key:'protected'},
      {video_format:'dash'},{play_addr:{...addr,player_access_key:'protected'}}]) {
    const item={aweme_id:id,video:{bit_rate:[{play_addr:addr,...change}]}};
    assert.notEqual(read([video(item)]).state,'ok');
  }
  const item={aweme_id:id,video:{play_addr:addr,is_preview:true}};
  assert.equal(read([video(item)]).state,'preview');
  const hidden={...video(entry(other)),closest:s=>s.includes('aria-hidden')?{}:null};
  const front={...video(entry()),paused:true};
  assert.equal(read([hidden,front],'',false,'https://www.douyin.com/').id,id);
});

test('普通视频接受明确的十进制尺寸和有效备用字段，拒绝不完整或异常尺寸',()=>{
  const r={width:'720',height:'1280',playAddr:[],play_addr:{url_list:[play]}};
  const v=video({awemeId:id,video:{bitRateList:[r]}});
  const response=read([v]);
  assert.equal(response.state,'ok');
  assert.equal(response.tracks[0].width,720);
  assert.equal(response.tracks[0].height,1280);
  assert.equal(response.tracks[0].urls[0],play);
  for(const width of ['0','720p','-720','7.2e2','9999999',{},'720.5',true]) {
    r.width=width;
    assert.notEqual(read([v]).state,'ok');
  }
  r.width='720';
  r.play_addr.allow_play=false;
  assert.notEqual(read([v]).state,'ok');
});

test('空的媒体地址列表允许使用同一详情的就绪视频，非空且无效的清单不能替换',()=>{
  const x={awemeId:id,video:{playAddr:{urlList:[]}}};
  const v={...video(x),currentSrc:play};
  assert.equal(read([v]).state,'ok');
  x.video.playAddr.urlList=['https://bad.invalid/clip.mp4'];
  assert.notEqual(read([v]).state,'ok');
  x.video.playAddr={isDrm:true,urlList:[]};
  assert.equal(read([v]).state,'protected');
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
    x=>x.isPrivate=true,x=>x.isPreview=true,x=>x.video.isDrm=true,x=>x.isPaid=true,
    x=>x.status={allow_play:false},x=>x.video.canPlay=false,
    x=>{x.video.bitRateList=x.video.bitRateList.slice(1);x.video.bitRateAudioList=[];},
    x=>{x.video.bitRateList=x.video.bitRateList.slice(1);x.video.bitRateAudioList[1].allow_play=false;},
    x=>{for(const r of x.video.bitRateList)r.playAddr=[{src:'https://v.douyinvod.com.invalid/a'}];},
    x=>{for(const r of x.video.bitRateList)r.playerAccessKey='protected';}
  ]){
    const x=entry();change(x);
    assert.notEqual(read([video(x)]).state,'ok');
  }
  assert.notEqual(read([{...video(entry()),mediaKeys:{}}]).state,'ok');
  assert.equal(read([{...video(entry()),closest:s=>s.includes('data-private')?{}:null}]).state,'denied');
  assert.equal(read([{...video(entry()),closest:s=>s.includes('data-drm')?{}:null}]).state,'protected');
  assert.notEqual(read([]).state,'ok');
  assert.equal(read([],id,true,page,'请完成下列验证后继续').state,'verify');
});

test('标准详情页可降级到明确对应的普通视频，信息流不能拿不明作品的直链',()=>{
  const v={...video(null),currentSrc:play};
  assert.equal(read([v]).tracks[0].urls[0],play);
  assert.notEqual(read([v],'',true,'https://www.douyin.com/').state,'ok');
  assert.notEqual(read([v],other).state,'ok');
});

test('图文没有视频元素也能按作者原序列出，展示摘要不含临时图片地址',()=>{
  const info={aweme_id:id,desc:'第一行\n\n第二行 🎉',author:{nickname:'山谷'},
    images:[3,1,2].map(n=>({uri:'image-'+n,url_list:['https://p3.douyinpic.com/image-'+n+'.jpg?temporary=1']}))};
  const pageRead=download=>read([],id,download,note,'',[],[video(info)]);
  const summary=pageRead(false);
  assert.equal(summary.kind,'note');
  assert.equal(summary.author,'山谷');
  assert.equal(summary.imageCount,3);
  assert.equal(summary.caption,info.desc);
  assert.equal(summary.cover,info.images[0].url_list[0]);
  assert.equal(summary.images[0].urls,undefined);
  assert.deepEqual([...pageRead(true).images].map(x=>x.key),['image-3','image-1','image-2']);
  assert.ok(pageRead(true).images[1].urls[0].includes('image-1'));
  info.images[1].displayImage={urlList:[]};
  assert.equal(pageRead(true).state,'ok');
  assert.ok(pageRead(true).images[1].urls[0].includes('image-1'));
  info.images[1].displayImage={allowDownload:false};
  assert.equal(pageRead(true).state,'ok');
  assert.equal(pageRead(true).images[1].urls[0],info.images[1].url_list[0]);
  info.images[1].displayImage={isDrm:true};
  assert.equal(pageRead(true).state,'protected');
  info.images[1].displayImage={uri:'another-image'};
  assert.equal(pageRead(true).state,'unavailable');
  info.images[1].displayImage={urlList:['https://untrusted.invalid/image.png']};
  assert.equal(pageRead(true).state,'unavailable');
  delete info.images[1].displayImage;
  info.images[1].is_drm=true;assert.equal(pageRead(true).state,'protected');
  info.images[1].is_drm=false;info.images[1].url_list=['https://p3.douyinpic.com.invalid/image.jpg'];
  assert.notEqual(pageRead(true).state,'ok');
});

test('图文下载菜单和评论提示不打断加载，真实观看遮罩优先',()=>{
  const img=video({awemeId:id,imageList:[{urlList:['https://p3.douyinpic.com/p.jpeg']}]});
  for(const message of ['暂不支持下载','禁止下载','此图文不允许下载','作者设置了权限，不允许下载','作者设置了权限，作品暂不支持下载。',
      '作者设置了权限，暂不支持下载此作品','登录后继续评论','登录后查看评论','验证码登录']) {
    const mask={innerText:message,getBoundingClientRect:img.getBoundingClientRect};
    assert.equal(read([],id,false,note,message,[mask]).state,'loading',message);
    assert.equal(read([],id,true,note,message,[mask],[img]).state,'ok',message);
  }
  for(const [innerText,state] of [['登录后观看','verify'],['登录后即可查看图文','verify'],['请先登录查看完整作品','verify'],
      ['请完成安全验证','verify'],['私密作品','denied'],['付费观看','denied'],['付费查看','denied'],['作品已删除','unavailable'],
      ['作者设置了权限','denied'],['作者设置了权限，不允许下载。无权查看','denied'],['作者设置了权限，不允许下载和观看','denied'],
      ['作者设置了权限，不允许下载，您没有权限查看本作品','denied'],['作者设置了权限，禁止下载。登录后查看图文','verify']]) {
    const mask={innerText:'禁止下载\n'+innerText,getBoundingClientRect:img.getBoundingClientRect};
    assert.equal(read([],id,true,note,'',[mask],[img]).state,state,innerText);
  }
});

test('同一图文的菜单开关不影响可见图集、封面和文案，只采用原序展示地址',()=>{
  const first='https://p3.douyinpic.com/2.jpg',second='https://p3.douyinpic.com/1.jpg';
  const gallery={aweme_id:id,desc:'图集\n文案',video:{cover:'https://p3.douyinpic.com/cover.jpg',preventDownload:true},
    image_post_info:{can_download:false,images:[
      {uri:'2',prevent_download:true,urlList:['https://p3.douyinpic.com/unused.jpg'],display_image:{download_disabled:true,url_list:[first]}},
      {uri:'1',allowDownload:false,urlList:[second]}]}};
  const current={awemeId:id,download:{allowDownload:false,url:'https://p3.douyinpic.com/unused.jpg'},
    status:{allow_download:false},videoControl:{disableDownload:true}};
  const img={...video(current),closest:s=>s.includes('data-allow-download')?{}:null};
  img.parentElement.__reactFiber$player.return={memoizedProps:{awemeDetail:gallery}};
  for(const url of [note,'https://www.douyin.com/jingxuan?modal_id='+id]) {
    const summary=read([],id,false,url,'',[],[img]);
    assert.equal(summary.state,'ok');
    assert.equal(summary.caption,gallery.desc);
    assert.equal(summary.cover,gallery.video.cover);
    assert.deepEqual(Array.from(summary.images,x=>x.key),['2','1']);
    assert.doesNotMatch(JSON.stringify(summary.images),/douyinpic/);
    const media=read([],id,true,url,'',[],[img]);
    assert.deepEqual(Array.from(media.images,x=>[x.key,x.urls[0]]),[['2',first],['1',second]]);
    assert.doesNotMatch(JSON.stringify(media),/unused/);
  }
  current.status.allow_play=false;
  assert.equal(read([],id,true,note,'',[],[img]).state,'denied');
  current.status.allow_play=true;
  current.imagePostInfo={isPreview:true};
  assert.equal(read([],id,true,note,'',[],[img]).state,'preview');
  current.imagePostInfo={images:[{uri:'2',displayImage:{isDrm:true}},{uri:'1',urlList:[second]}]};
  assert.equal(read([],id,true,note,'',[],[img]).state,'protected');
  current.imagePostInfo={};
  gallery.aweme_id=other;
  assert.notEqual(read([],id,true,note,'',[],[img]).state,'ok');
});

test('同一图文选择完整列表后，保留其他层的封面、作者、日期与原文案',()=>{
  const images=['x','y','z'].map(uri=>({uri,urlList:['https://p3.douyinpic.com/'+uri+'.jpg']}));
  const cover='https://p3.douyinpic.com/cover.jpg';
  const slide={awemeId:id,desc:'图文 🌲\n第二行',video:{cover},images:[images[1]],allowDownload:false};
  const detail={aweme_id:id,author:{nickname:'画廊'},create_time:'1720000000'};
  const gallery={awemeId:id,desc:'',image_post_info:{images}};
  const img=video(slide);
  img.parentElement.__reactFiber$player.return={memoizedProps:{awemeDetail:detail},
    return:{memoizedProps:{awemeInfo:gallery}}};
  for(const url of [note,'https://www.douyin.com/jingxuan?modal_id='+id]) {
    const summary=read([],id,false,url,'',[],[img]);
    assert.equal(summary.caption,slide.desc);
    assert.equal(summary.title,slide.desc);
    assert.equal(summary.cover,cover);
    assert.equal(summary.author,'画廊');
    assert.equal(summary.published,1720000000);
    assert.deepEqual(Array.from(summary.images,x=>x.key),['x','y','z']);
    const saved=read([],id,true,url,'',[],[img]);
    assert.equal(saved.cover,cover);
    assert.equal(saved.caption,undefined);
    assert.deepEqual(Array.from(saved.images,x=>x.urls[0]),images.map(x=>x.urlList[0]));
  }
  gallery.desc='完整图集的文案';
  assert.equal(read([],id,false,note,'',[],[img]).caption,gallery.desc);
  detail.aweme_id=other;
  assert.notEqual(read([],id,false,note,'',[],[img]).state,'ok');
});

test('同一图文另一层的单图观看限制不能被当前图片地址掩盖',()=>{
  const photo={uri:'p',urlList:['https://p3.douyinpic.com/p.jpg']};
  const img=video({awemeId:id,images:[photo]});
  const outer={aweme_id:id,image_post_info:{images:[{...photo,display_image:{can_play:false}}]}};
  img.parentElement.__reactFiber$player.return={memoizedProps:{awemeDetail:outer}};
  for(const download of [false,true]) assert.equal(read([],id,download,note,'',[],[img]).state,'denied');
});

test('轮播的当前单图、局部列表和其他媒体层不能截断本作品的完整图集',()=>{
  const images=['C','A','B'].map(uri=>({uri,urlList:['https://p3.douyinpic.com/'+uri+'.jpg']}));
  for(const [inner,outer] of [
    [{images:[images[1]]},{imagePostInfo:{images}}],
    [{images:images.slice(1),image_post_info:{images}},{}],
    [{imagePostInfo:{images:[images[2]]},imageList:images},{}],
    [{video:{playAddr:[play]}},{images}],
    [{images},{images:[images[0]]}]
  ]) {
    const img=video({awemeId:id,...inner});
    img.parentElement.__reactFiber$player.return={memoizedProps:{awemeDetail:{aweme_id:id,...outer}}};
    for(const url of [note,'https://www.douyin.com/jingxuan?modal_id='+id]) {
      for(const download of [false,true]) {
        const result=read([],id,download,url,'',[],[img]);
        assert.equal(result.state,'ok');
        assert.equal(result.imageCount,3);
        assert.deepEqual(Array.from(result.images,x=>x.key),['C','A','B']);
        if (download) assert.deepEqual(Array.from(result.images,x=>x.urls[0]),images.map(x=>x.urlList[0]));
        else assert.doesNotMatch(JSON.stringify(result.images),/douyinpic/);
      }
    }
  }
});

test('小尺寸单图图文可以识别，隐藏图集和缩小的图标不替代它',()=>{
  function image(uri,size) {
    const player=video({awemeId:id,images:[{uri,urlList:['https://p3.douyinpic.com/'+uri+'.jpg']}]});
    player.getBoundingClientRect=()=>({top:0,left:0,right:size,bottom:size});
    return player;
  }
  const icon=image('icon',32),small=image('small',100),hidden=image('hidden',400);
  hidden.closest=s=>s.includes('aria-hidden')?{}:null;
  assert.equal(read([],id,true,note,'',[],[hidden,icon]).state,'loading');
  const r=read([],id,true,note,'',[],[hidden,icon,small]);
  assert.equal(r.imageCount,1);
  assert.equal(r.images[0].key,'small');
});

test('同一作品所有图集字段都需检查观看权限，局部列表也不能隐藏单张限制',()=>{
  const a={uri:'a',urlList:['https://p3.douyinpic.com/a.jpg']};
  const b={uri:'b',urlList:['https://p3.douyinpic.com/b.jpg']};
  for(const [extra,state] of [
    [{imagePostInfo:{images:[a,{...b,displayImage:{isDrm:true}}]}},'protected'],
    [{image_post_info:{images:[{...b,can_play:false}]}},'denied'],
    [{imageList:[{...a,isPreview:true}]},'preview']
  ]) {
    const img=video({awemeId:id,images:[a,b],...extra});
    for(const download of [false,true]) assert.equal(read([],id,download,note,'',[],[img]).state,state);
  }
});

test('图文只选一套完整地址，空壳、无标识展示列表和顺序冲突分别处理',()=>{
  const a={uri:'a',urlList:['https://p3.douyinpic.com/a.jpg']};
  const b={uri:'b',urlList:['https://p3.douyinpic.com/b.jpg']};
  const noA={uri:'a'},badB={uri:'b',urlList:['https://untrusted.invalid/b.jpg']};
  const gallery=(images,other,download=true)=>read([],id,download,note,'',[],[video({awemeId:id,images,imagePostInfo:{images:other}})]);
  for(const download of [false,true]) {
    const complete=gallery([noA,badB],[a,b],download);
    assert.equal(complete.state,'ok');
    assert.deepEqual(Array.from(complete.images,x=>x.key),['a','b']);
    assert.equal(gallery([a,badB],[noA,b],download).state,'unavailable');
    assert.equal(gallery([a],[a,badB],download).state,'unavailable');
    assert.equal(gallery([a,b],[b,a],download).state,'changed');
    assert.equal(gallery([a,{uri:'b'}],[b,a],download).state,'changed');
    assert.equal(gallery([noA,{uri:'b'}],[b,a],download).state,'changed');
    assert.equal(gallery([b,a],[{},badB],download).state,'changed');
    const unnamed=gallery([b],[{urlList:a.urlList},{urlList:b.urlList}],download);
    assert.equal(unnamed.state,'ok');
    assert.deepEqual(Array.from(unnamed.images,x=>x.key),['/a.jpg','/b.jpg']);
    const single=gallery([a],[],download);
    assert.equal(single.imageCount,1);
  }
});

test('200 张图集计入桌面宿主转义后的消息大小，必要时只舍弃备用线路',()=>{
  function album(count,size,params) {
    const images=Array.from({length:count},(_,i)=>({uri:'pic-'+i,displayImage:{allowDownload:false,
      urlList:[1,2,3].map(n=>('https://p'+n+'.douyinpic.com/'+i+'.jpg?q=a'+params).padEnd(size,'x'))}}));
    return read([],id,true,note,'',[],[video({awemeId:id,images})]);
  }
  const small=album(200,790,'');
  assert.equal(small.state,'ok');
  assert.ok(small.images.every(x=>x.urls.length===3));
  const result=album(200,790,'&sample=a'.repeat(18));
  assert.equal(result.state,'ok');
  assert.equal(result.imageCount,200);
  assert.ok(result.images.every((x,i)=>x.key==='pic-'+i && x.urls.length===1 &&
    x.urls[0].startsWith('https://p1.douyinpic.com/'+i+'.jpg?q=a&sample=a')));
  assert.ok(Buffer.byteLength(JSON.stringify(result).replaceAll('&','\\u0026'))<=480*1024);
  assert.equal(album(201,50,'').imageCount,201);
  assert.equal(album(200,2550,'').imageCount,200);
});

test('图文按整个图集实际消息容量传递，保持顺序并为过长的主地址选择同图备用线路',()=>{
  const gallery=(count,size,backup=false,download=true)=>{
    const images=Array.from({length:count},(_,i)=>({uri:'pic-'+i,displayImage:{allowDownload:false,
      urlList:[('https://p1.douyinpic.com/'+i+'.jpg?q=a').padEnd(size,'x'),...(backup?['https://p2.douyinpic.com/'+i+'.jpg']:[])]}}));
    return read([],id,download,note,'',[],[video({awemeId:id,images})]);
  };
  const compact=gallery(5000,50);
  assert.equal(compact.imageCount,5000);
  assert.equal(compact.images[4999].key,'pic-4999');
  const long=gallery(301,2750);
  assert.equal(long.state,'ok');
  assert.equal(long.images.length,301);
  assert.ok(Buffer.byteLength(JSON.stringify(long))>512*1024);
  assert.ok(long.images.every((x,i)=>x.key==='pic-'+i && x.urls[0].endsWith('x')));
  const back=gallery(410,6000,true);
  assert.equal(back.imageCount,410);
  assert.ok(back.images.every((x,i)=>x.key==='pic-'+i && x.urls.includes('https://p2.douyinpic.com/'+i+'.jpg')));
  assert.equal(back.cover,'https://p2.douyinpic.com/0.jpg');
  const summary=gallery(410,6000,true,false);
  assert.equal(summary.cover,'https://p2.douyinpic.com/0.jpg');
  assert.equal(summary.images.length,410);
  assert.ok(summary.images.every(x=>!x.urls));
  assert.equal(gallery(410,6000).state,'unavailable');
});

test('图文在作品、图集、单图或展示地址上声明观看限制时整组停止',()=>{
  for(const [data,state] of [[{canPlay:false},'denied'],[{allow_play:0},'denied'],[{is_private:true},'denied'],
      [{isPaid:true},'denied'],[{is_preview:true},'preview'],[{isDrm:true},'protected'],[{is_encrypted:true},'protected']]) {
    const display={urlList:['https://p3.douyinpic.com/b.jpg']};
    const image={displayImage:display};
    const gallery={images:[{urlList:['https://p3.douyinpic.com/a.jpg']},image]};
    const info={awemeId:id,imagePostInfo:gallery};
    for(const target of [info,gallery,image,display]) {
      Object.assign(target,data);
      for(const download of [false,true]) assert.equal(read([],id,download,note,'',[],[video(info)]).state,state);
      delete target[Object.keys(data)[0]];
    }
  }
});

test('同图展示地址的前几条无效时仍选可信备用地址，原顺序和标识保持一致',()=>{
  const invalid='https://p3.douyinpic.com.invalid/not-an-image.jpg';
  const good=['A','B','C','D','E'].map(x=>'https://p3.douyinpic.com/'+x+'.jpg');
  const images=[
    {uri:'A',urlList:[...Array(12).fill(invalid),good[0]]},
    {uri:'B',urlList:[invalid],url_list:[good[1]]},
    {uri:'C',displayImage:{uri:'C',urlList:[invalid]},display_image:{uri:'C',url_list:[good[2]]}},
    {displayImage:{uri:'D',urlList:[invalid]},display_image:{uri:'D',url_list:[{url:good[3]}]}},
    {uri:'E',urlList:[{uri:'E',src:invalid,url:good[4]}]}
  ];
  const player=video({awemeId:id,images});
  for(const download of [false,true]) {
    const result=read([],id,download,note,'',[],[player]);
    assert.equal(result.state,'ok');
    assert.deepEqual(Array.from(result.images,x=>x.key),['A','B','C','D','E']);
    assert.equal(result.cover,good[0]);
    if(download) assert.deepEqual(Array.from(result.images,x=>Array.from(x.urls)),good.map(x=>[x]));
    else assert.doesNotMatch(JSON.stringify(result.images),/douyinpic/);
  }
});

test('图文备用地址不能越过同图标识、观看限制和来源校验',()=>{
  const invalid='https://p3.douyinpic.com.invalid/not-an-image.jpg';
  const good='https://p3.douyinpic.com/allowed.jpg';
  const primary={uri:'A',urlList:[invalid]};
  const mirror={uri:'A',url_list:[good]};
  for(const [image,expected] of [
    [{uri:'A',urlList:[invalid],url_list:['http://p3.douyinpic.com/a.jpg']},'unavailable'],
    [{uri:'A',displayImage:primary,display_image:{...mirror,uri:'B'}},'unavailable'],
    [{uri:'A',displayImage:primary,display_image:{url_list:[good]}},'unavailable'],
    [{uri:'A',displayImage:primary,urlList:[good]},'unavailable'],
    [{uri:'A',displayImage:primary,display_image:{...mirror,can_play:false}},'denied'],
    [{uri:'A',displayImage:{...primary,isDrm:true},display_image:mirror},'protected'],
    [{uri:'A',displayImage:primary,display_image:{...mirror,is_preview:true}},'preview'],
    [{uri:'A',urlList:[invalid],url_list:[{uri:'B',url:good}]},'unavailable'],
    [{uri:'A',urlList:[{uri:'A',src:invalid,url:good,isDrm:true}]},'unavailable']
  ]) {
    const img=video({awemeId:id,images:[image]});
    for(const download of [false,true]) assert.equal(read([],id,download,note,'',[],[img]).state,expected);
  }
});

test('图文单个地址字段长度异常时读取工作量有界',()=>{
  const addresses=[];
  addresses.length=0xffffffff;
  let probes=0;
  const urlList=new Proxy(addresses,{get(target,key) {
    if (typeof key==='string' && /^\d+$/.test(key) && ++probes>1024) throw new Error('扫描了过多无效地址');
    return target[key];
  }});
  const img=video({awemeId:id,images:[{uri:'A',urlList}]});
  assert.equal(read([],id,true,note,'',[],[img]).state,'unavailable');
});

test('图文单独的禁止下载或保存文案不阻止读取，混合提示保留真实观看限制',()=>{
  const img=video({awemeId:id,images:[{uri:'A',urlList:['https://p3.douyinpic.com/a.jpg']}]});
  for(const [text,state] of [
    ['作者设置了权限，您无法下载该作品','ok'],['作者设置了权限，禁止下载 ','ok'],
    ['作者设置了权限，不允许保存图片','ok'],['作者设置了权限，暂时不能保存该图片到相册。','ok'],
    ['作者设置了权限','denied'],['作者设置了权限，不允许保存图片和观看','denied'],
    ['作者设置了权限，您无法下载该作品。仅自己可见','denied'],
    ['作者设置了权限，您无法下载该作品，无法观看','unavailable'],
    ['作者设置了权限，不允许保存图片，您没有权限查看本作品','denied'],
    ['作者设置了权限，禁止下载，登录后继续观看','verify'],['作者设置了权限，无法下载，安全验证','verify']
  ]) {
    const gate={innerText:text,getBoundingClientRect:img.getBoundingClientRect};
    assert.equal(read([],id,false,note,text,[gate]).state,state==='ok'?'loading':state,text);
    assert.equal(read([],id,true,note,text,[gate],[img]).state,state,text);
  }
});
