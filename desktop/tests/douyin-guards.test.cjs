'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const vm=require('node:vm');
const fs=require('node:fs');

const scripts=new Map();
function fixture(name,url,document,extra={}) {
  const env=vm.createContext({URL,TextEncoder,location:new URL(url),document,window:{},innerWidth:900,innerHeight:700,
    getComputedStyle:el=>({display:el.hidden?'none':'block',opacity:'1',visibility:'visible'}),...extra});
  if (!scripts.has(name)) scripts.set(name,fs.readFileSync(require.resolve('../host/'+name+'.js'),'utf8'));
  vm.runInContext(scripts.get(name),env);
  return env;
}
const room='https://live.douyin.com/123';
const detail='https://www.douyin.com/video/100';
const box=()=>({left:0,top:0,right:400,bottom:300,width:400,height:300});
const overlay=innerText=>({innerText,getBoundingClientRect:box,getClientRects:()=>[box()]});

test('推荐页进房只跟随当前路径中的房间号，忽略主播参数和相邻卡片',()=>{
  const root='https://www.douyin.com/root/live/';
  const env=fixture('douyin-live',root+'901?anchor_id=123',{querySelectorAll:()=>[]});
  assert.deepEqual({...env.queryDouyinLive()},{state:'ok',id:'901'});
  env.location=new URL(root+'902/');
  assert.deepEqual({...env.queryDouyinLive()},{state:'ok',id:'902'});
  for(const path of ['','0','902/other','902?modal_id=544','902?modal%5Fid=544']) {
    env.location=new URL(root+path);
    assert.equal(env.queryDouyinLive().state,'changed',path);
  }
});

test('读取观看提示时发生同页切房，不提交前一间直播',()=>{
  const base='https://www.douyin.com/root/live/';
  const env=fixture('douyin-live',base+'901',{querySelectorAll:s=>{
    if (s.includes('[role="dialog"]')) env.location=new URL(base+'902');
    return [];
  }});
  assert.equal(env.queryDouyinLive().state,'changed');
  assert.deepEqual({...env.queryDouyinLive()},{id:'902',state:'ok'});
});

test('直播快捷入口仅传递房间号，不要求存在播放器或持续播放',()=>{
  const document={querySelectorAll:()=>[]};
  const followed='https://www.douyin.com/follow/live/123';
  for(const url of [room,room+'?from=share','https://www.douyin.com/live/123',
    followed+'?anchor_id=456',followed+'/','https://www.douyin.com/share/live/123']){
    const env=fixture('douyin-live',url,document);
    const r=env.queryDouyinLive();
    assert.deepEqual({...r},{state:'ok',id:'123'});
  }
  for(const url of [detail,'https://live.douyin.com.evil.org/123',room+'/extra',followed+'/extra',
    followed+'?modal_id=123',followed+'?modal%5Fid=777',room+'?modal_id=321']){
    assert.equal(fixture('douyin-live',url,document).queryDouyinLive().state,'changed');
  }
});

test('直播入口独立判断观看权限、加密和播放器的录制下载选项',()=>{
  for(const [message,expected] of [
    ['请先登录','verify'],['安全验证','verify'],['私密直播','denied'],['无权观看','denied'],
    ['当前账号不可观看','denied'],['不允许观看该直播','denied'],
    ['仅限粉丝观看','denied'],['试看已结束','denied'],['仅可试看','denied'],['禁止录屏，付费观看','denied'],
    ['不允许录制，登录后观看','verify'],['禁止录屏','ok'],['不允许录制','ok'],['禁止录制或下载','ok'],
    ['直播仅限在线观看，禁止录屏','ok'],['禁止下载','ok'],['','ok'],
    ['请先登录后发表评论','ok'],['发送弹幕请先登录','ok'],['请先登录后下载','ok'],['录制前请先登录','ok'],
    ['禁止录制，付费后观看','denied'],['您没有权限观看','denied'],['试看中','denied'],
    ['登录后才可以继续观看','verify'],['请输入验证码','verify'],['请先登录后评论，登录后观看直播','verify'],
    ['登录后可观看直播','verify'],['登录后可继续观看直播','verify'],['登录后，继续观看','verify'],
    ['登录后可下载','ok'],['登录后，继续发弹幕','ok']
  ]){
    const player={getBoundingClientRect:box,closest:()=>null,readyState:4,videoWidth:360,videoHeight:640,isConnected:true,
      captureStream(){throw new Error('不得采集网页音画')}};
    const document={body:{innerText:'无权观看'},querySelectorAll:s=>s==='video'?[player]:[overlay(message),{...overlay('登录后观看'),hidden:true}]};
    const env=fixture('douyin-live',room,document);
    assert.equal(env.queryDouyinLive().state,expected,message);
    player.mediaKeys={};
    assert.equal(env.queryDouyinLive().state,'protected');
    player.mediaKeys=null;player.controlsList={contains:k=>k==='nodownload'};
    assert.equal(env.queryDouyinLive().state,expected);
    for(const field of ['data-allow-download','data-allow-record']) {
      player.closest=s=>s.includes(field)?{}:null;
      assert.equal(env.queryDouyinLive().state,expected,message || field);
    }
    for(const field of ['data-allow-play','data-can-play','data-private','data-paid','data-trial']) {
      player.closest=s=>s.includes(field)?{}:null;
      assert.equal(env.queryDouyinLive().state,'denied');
    }
    for(const field of ['data-protected','data-drm']) {
      player.closest=s=>s.includes(field)?{}:null;
      assert.equal(env.queryDouyinLive().state,'protected');
    }
  }
});

test('直播入口区分专用遮罩和不影响播放的交互提示，兼容数字状态',()=>{
  const player={getBoundingClientRect:box,closest:()=>null};
  const gate=overlay('请先登录');
  let kind='login-modal';
  const doc={querySelectorAll:s=>s==='video'?[player]:s.includes(kind)?[gate]:[]};
  const env=fixture('douyin-live',room,doc);
  assert.equal(env.queryDouyinLive().state,'verify');
  kind='verify-dialog';
  gate.innerText='请完成安全验证';
  assert.equal(env.queryDouyinLive().state,'verify');
  gate.hidden=true;
  assert.equal(env.queryDouyinLive().state,'ok');
  for(const [attr,expect] of [
    ['allow-record="0"','ok'],['allow-download="0"','ok'],['allow-play="0"','denied'],['can-play="0"','denied'],
    ['trial="1"','denied'],['private="1"','denied'],['paid="1"','denied'],['protected="1"','protected'],['drm="1"','protected']
  ]){
    player.closest=s=>s.includes('[data-'+attr+']')?{}:null;
    assert.equal(env.queryDouyinLive().state,expect,attr);
  }
});

test('会员互动权益和回放提示不限制当前直播，同一弹窗中的真实观看限制仍生效',()=>{
  const player={getBoundingClientRect:box,closest:()=>null,readyState:4,videoWidth:1280,paused:false};
  const gate=overlay('');
  const masks=[gate];
  const env=fixture('douyin-live','https://www.douyin.com/follow/live/123?anchor_id=456',
    {querySelectorAll:s=>s==='video'?[player]:masks});
  for(const [text,state] of [
    ['会员专享表情','ok'],['领取会员专享表情包','ok'],['会员专享礼物','ok'],['开通会员专享头像框','ok'],
    ['登录后可观看直播回放','ok'],['请先登录观看回放','ok'],['登录后继续播放本场直播回放','ok'],
    ['付费观看直播回放','ok'],['仅限会员观看直播回放','ok'],['会员专享直播回放','ok'],
    ['会员专享表情，登录后可观看直播回放','ok'],
    ['仅限会员观看直播回放，观看本场直播免费','ok'],['仅限粉丝观看直播回放，观看直播无需会员','ok'],
    ['本场直播会员专享','denied'],['会员专享直播','denied'],['登录后可观看直播回放和本场直播','verify'],
    ['仅限会员观看直播回放，当前直播也仅限粉丝观看','denied'],
    ['会员专享礼物，本场直播仅限会员观看','denied'],['会员专享表情，直播需付费观看','denied'],
    ['登录后可观看直播回放，当前账号无权观看','denied'],['登录后可观看直播回放。请先登录观看直播','verify'],
    ['登录后可观看直播回放\n试看已结束','denied'],['开通会员专享头像框，请完成安全验证','verify'],
    ['会员专享表情包\n'.repeat(30)+'登录后可观看直播','verify']
  ]) {
    gate.innerText=text;
    assert.deepEqual({...env.queryDouyinLive()},{id:'123',state},text);
  }
  gate.innerText='登录后可观看直播回放';
  masks.push(overlay('本场直播会员专享'));
  assert.equal(env.queryDouyinLive().state,'denied');
  masks[1].hidden=true;
  player.mediaKeys={};
  assert.equal(env.queryDouyinLive().state,'protected');
  player.mediaKeys=null;
  player.closest=s=>s.includes('data-allow-play')?{}:null;
  assert.equal(env.queryDouyinLive().state,'denied');
  env.location=new URL(room+'?modal_id=456');
  assert.equal(env.queryDouyinLive().state,'changed');
});

test('直播间忽略广告、聊天和推荐卡片里的播放器及权限文案',()=>{
  const nested=(field,text)=>({...overlay(text),closest:s=>s.includes(field)?{}:null});
  const other=['live-ad','live-chat','recommend','live-card'].map(field=>nested(field,'付费观看，请先登录'));
  const players=other.map(el=>({...el,mediaKeys:{}}));
  const mask=overlay('禁止录屏');
  const doc={querySelectorAll:s=>s==='video'?players:[...other,mask]};
  const env=fixture('douyin-live',room,doc);
  assert.equal(env.queryDouyinLive().state,'ok');
  mask.innerText='仅限会员观看';
  assert.equal(env.queryDouyinLive().state,'denied');
  mask.innerText='请完成安全验证';
  assert.equal(env.queryDouyinLive().state,'verify');
  Object.assign(mask,nested('preview','试看已结束'));
  assert.equal(env.queryDouyinLive().state,'denied');
});

test('有作品播放器时，登录、验证与权限遮罩仍然阻止读取',()=>{
  const info={awemeId:'100',images:[],imagePostInfo:{images:[{urlList:['https://p3.douyinpic.com/image.png']}]}};
  const el={getBoundingClientRect:box,__reactFiber$test:{memoizedProps:{awemeInfo:info}}};
  let message='';
  const document={body:{},title:'作品',querySelectorAll:selector=>selector==='video'?[]:selector.startsWith('img')?[el]:[overlay(message)]};
  const env=fixture('douyin',detail,document);
  const read=()=>env.queryDouyinPage('100',false);
  assert.equal(read().imageCount,1);
  for(const [text,state] of [['登录后观看','verify'],['请完成安全验证','verify'],['作者设置了权限','denied'],['作品已删除','unavailable']]){
    message=text;
    assert.equal(read().state,state);
  }
});

test('图文和合集区分登录互动、实际查看验证和可见图片的播放状态',()=>{
  const gate={...overlay('请先登录后发表评论'),matches:s=>s.includes('login-modal')};
  const info={awemeId:'100',images:[{urlList:['https://p3.douyinpic.com/story.png']}]};
  const img={getBoundingClientRect:box,__reactFiber$test:{memoizedProps:{awemeInfo:info}}};
  const doc={body:{},title:'图文',querySelectorAll:s=>s==='video'?[]:s.startsWith('img')?[img]:[gate]};
  const work=fixture('douyin','https://www.douyin.com/note/100',doc);
  const list=fixture('douyin-library','https://www.douyin.com/mix/123',{querySelectorAll:s=>s.includes('dialog')?[gate]:[]});
  for (const text of ['请先登录后发表评论','请先登录后下载图片','点赞请先登录']) {
    gate.innerText=text;
    assert.equal(work.queryDouyinPage('100',true).state,'ok',text);
    assert.equal(list.readDouyinLibrary().state,'empty',text);
  }
  for (const text of ['登录后才可以继续查看图文','登录后可查看图文','登录后，继续查看作品','验证码登录','请先登录']) {
    gate.innerText=text;
    assert.equal(work.queryDouyinPage('100',true).state,'verify',text);
    assert.equal(list.readDouyinLibrary().state,'verify',text);
  }
  gate.innerText='';
  for(const [attr,expect] of [
    ['allow-download="0"','ok'],['allow-play="0"','denied'],['can-play="false"','denied'],
    ['private="1"','denied'],['paid="1"','denied'],['protected="1"','protected'],['drm="1"','protected']
  ]){
    img.closest=s=>s.includes('[data-'+attr+']')?{}:null;
    assert.equal(work.queryDouyinPage('100',true).state,expect,attr);
  }
});

function libraryFixture(path,selector,size,options={}) {
  const rows=Array.from({length:size},(_,i)=>({
    href:'/'+(i%2?'note':'video')+'/'+(10000+i),innerText:'公开作品 '+(i+1),
    getAttribute:()=>null,querySelector:()=>null,
    closest:s=>s==='[aria-posinset]'?{getAttribute:()=>String(i+1)}:null,
    getClientRects:()=>[box()]
  }));
  const root={...overlay(''),hidden:options.hidden,closest:()=>null,querySelector:()=>null,
    getAttribute:k=>({'aria-label':'示例列表','aria-setsize':String(size),'data-e2e':selector})[k]||null,
    querySelectorAll:s=>s.includes('a[href]')?rows:[]};
  const tab=overlay(options.label||'');
  const doc={querySelector:()=>null,querySelectorAll:sel=>sel.includes('[role="tab"]')&&options.label?[tab]:
    sel.includes('"'+selector+'"')?[root]:[]};
  return {reader:fixture('douyin-library','https://www.douyin.com'+path,doc),root,rows,tab};
}

test('收藏和喜欢只读取当前打开且可见的作品，拒绝私密、历史和来源不清的内容',()=>{
  for (const [path,selector,label,type] of [
    ['/user/self?showTab=like','user-like-list','喜欢','like'],
    ['/user/sample?showTab=like','user-like-list','喜欢 2','like'],
    ['/user/self?showTab=collection','user-collect-list','我的收藏','favorite'],
    ['/user/self?showTab=favorite','user-favorite-list','收藏','favorite'],
    ['/user/self','user-post-list','作品','author'],
    ['/user/sample?showTab=like','user-post-list','喜欢','like']
  ]) {
    const group=libraryFixture(path,selector,2,{label}).reader.readDouyinLibrary().groups[0];
    assert.equal(group.type,type);
    assert.deepEqual(Array.from(group.rows,r=>r.kind),['video','note']);
    assert.ok(group.complete);
    const hidden=libraryFixture(path,selector,2,{label,hidden:true}).reader.readDouyinLibrary();
    assert.ok(!hidden.groups?.length);
  }
  for (const [path,selector,label] of [
    ['/history','user-post-list','作品'],['/user/self?showTab=private','user-post-list','私密'],
    ['/user/self?showTab=like','user-post-list','作品'],['/user/sample','user-like-list','投稿'],
    ['/user/sample','user-post-list','稍后再看'],['/user/self','user-post-list',''],
    ['/user/self?showTab=collect','user-post-list',''],['/favorite','user-post-list','']
  ]) assert.ok(!libraryFixture(path,selector,5,{label}).reader.readDouyinLibrary().groups?.length,path);
});

test('喜欢页明确拒绝查看时，不把同页推荐的作品当成喜欢',()=>{
  const {reader,root}=libraryFixture('/user/sample?showTab=like','user-like-list',2,{label:'喜欢'});
  const blocked=overlay('对方已将喜欢列表设为私密');
  root.querySelector=sel=>sel.includes('[role="status"]')?blocked:null;
  assert.equal(reader.readDouyinLibrary().state,'private');
  blocked.innerText='没有更多作品了';
  assert.equal(reader.readDouyinLibrary().groups[0].rows.length,2);
});

test('虚拟列表更换首个作品标题不改变来源名称，喜欢总数不采用缩写',()=>{
  const {reader,root}=libraryFixture('/user/sample?showTab=like','user-like-list',2,{label:'喜欢'});
  const first=overlay('第一部作品'),badge=overlay('50');
  badge.parentElement=overlay('喜欢 50');
  const query=reader.document.querySelectorAll;
  reader.document.querySelectorAll=s=>s.includes('user-tab-count')?[badge]:query(s);
  reader.document.querySelector=()=>overlay('作者主页');
  root.getAttribute=()=>null;
  root.querySelector=s=>s.includes('h3')?first:null;
  const group=reader.readDouyinLibrary().groups[0];
  first.innerText='第二十一部作品';
  assert.equal(reader.readDouyinLibrary().groups[0].name,group.name);
  assert.equal(group.total,50);
  badge.innerText='1.2万';badge.parentElement.innerText='喜欢 1.2万';
  const incomplete=reader.readDouyinLibrary().groups[0];
  assert.equal(incomplete.total,0);
  assert.equal(incomplete.complete,false);
});

test('长列表拆分成有界消息，跨过第 1000 条仍保留编号与顺序',()=>{
  const {reader}=libraryFixture('/user/sample','user-post-list',1200);
  let offset=0;
  const ids=[];
  do {
    const result=reader.readDouyinLibrary({offset});
    const {rows}=result.groups[0];
    assert.ok(rows.length<=240 && rows.length>0);
    assert.ok(Buffer.byteLength(JSON.stringify(result))<512*1024);
    ids.push(...rows.map(r=>r.id));
    assert.ok(!result.next || result.next>offset);
    offset=result.next;
  } while(offset);
  assert.deepEqual(ids,Array.from({length:1200},(_,i)=>String(10000+i)));
});

test('前台只读快照不会调整滚动位置或切换标签，后台只恢复明确的列表标签',()=>{
  const {reader,root,tab}=libraryFixture('/user/self','user-post-list',50,{label:'作品'});
  let moves=0,clicks=0;
  Object.defineProperty(root,'scrollTop',{get:()=>180,set:()=>{moves++;}});
  Object.assign(root,{clientHeight:260,scrollHeight:900});
  reader.getComputedStyle=()=>({overflowY:'auto'});
  const like={...overlay('喜欢 52'),getAttribute:()=>null,click(){clicks++;}};
  const query=reader.document.querySelectorAll;
  reader.document.querySelectorAll=s=>s.startsWith('[role="tab"],')?[like]:query(s);
  const restore={type:'like',name:'示例列表',key:''};
  const snapshot=reader.readDouyinLibrary({start:true,restore});
  assert.equal(snapshot.groups[0].type,'author');
  assert.equal(moves,0);
  assert.equal(clicks,0);
  assert.equal(reader.readDouyinLibrary({advance:true,start:true,restore}).state,'tab');
  assert.equal(clicks,1);
  tab.innerText='私密';
  assert.equal(reader.readDouyinLibrary({advance:true,start:true,restore}).state,'private');
  assert.equal(clicks,1);
});

test('后台禁止误点喜欢操作、站外链接和不匹配的收藏夹',()=>{
  const {reader,root}=libraryFixture('/user/self','user-collect-list',8,{label:'收藏'});
  const attr=root.getAttribute;
  root.getAttribute=k=>k==='data-folder-id'?'45':attr(k);
  let clicked=0;
  const alternate={...overlay('其他收藏'),getAttribute:k=>k==='data-folder-id'?'91':null,click(){clicked++;}};
  const query=reader.document.querySelectorAll;
  reader.document.querySelectorAll=s=>s.includes('[data-folder-id]')?[alternate]:query(s);
  reader.readDouyinLibrary({advance:true,start:true,restore:{type:'favorite',key:'92'}});
  assert.equal(clicked,0);
  alternate.href='https://external.invalid/';
  reader.readDouyinLibrary({advance:true,start:true,restore:{type:'favorite',key:'91'}});
  assert.equal(clicked,0);
  delete alternate.href;
  assert.equal(reader.readDouyinLibrary({advance:true,start:true,restore:{type:'favorite',key:'91'}}).state,'folder');
  assert.equal(clicked,1);
  alternate.innerText='取消喜欢';
  reader.document.querySelectorAll=s=>s.startsWith('[role="tab"],')?[alternate]:query(s);
  reader.readDouyinLibrary({advance:true,start:true,restore:{type:'like'}});
  assert.equal(clicked,1);
});

test('后台从空壳切换到真实网格时不提前绑定、滚动或误报读完',()=>{
  const {reader,root,rows}=libraryFixture('/user/owner','user-post-list',50,{label:'作品'});
  let mounted=[];
  root.querySelectorAll=s=>s.includes('a[href]')?mounted:[];
  Object.assign(root,{scrollTop:0,clientHeight:300,scrollHeight:1000});
  reader.getComputedStyle=()=>({overflowY:'auto'});
  const options={advance:true,start:true,restore:{type:'author',key:'',hasRows:true}};
  reader.document.readyState='interactive';
  assert.equal(reader.readDouyinLibrary(options).state,'pending');
  assert.equal(root.scrollTop,0);
  root.lastElementChild=overlay('没有更多作品了');
  assert.equal(reader.readDouyinLibrary(options).state,'pending');
  root.hidden=true;
  assert.equal(reader.readDouyinLibrary(options).state,'empty');
  root.hidden=false;
  root.lastElementChild=null;
  mounted=rows.slice(0,21);
  const result=reader.readDouyinLibrary(options);
  assert.equal(result.state,'ok');
  assert.equal(result.groups[0].rows.length,21);
  assert.equal(result.moved,true);
});

test('后台只按唯一明确的收藏夹名称恢复，无标识的同名项与禁用项均不点击',()=>{
  const {reader}=libraryFixture('/user/self','user-collect-list',2,{label:'收藏'});
  const query=reader.document.querySelectorAll;
  let clicks=0,disabled=false;
  const album={...overlay('旅行笔记'),getAttribute:k=>k==='aria-disabled'?String(disabled):null,click:()=>clicks++};
  const items=[album,{...album}];
  reader.document.querySelectorAll=s=>s.includes('[data-e2e="favorite-folder"]')?items:query(s);
  const options={advance:true,start:true,restore:{type:'favorite',key:'',folder:'旅行笔记'}};
  assert.equal(reader.readDouyinLibrary(options).state,'ambiguous');
  items.pop();
  disabled=true;
  reader.readDouyinLibrary(options);
  assert.equal(clicks,0);
  disabled=false;
  assert.equal(reader.readDouyinLibrary(options).state,'folder');
  assert.equal(clicks,1);
  options.restore.folderTried=true;
  reader.readDouyinLibrary(options);
  assert.equal(clicks,1);
});

test('后台仅在明确的合集开关上展开目标合集，拒绝猜测其他同页合集',()=>{
  const {reader}=libraryFixture('/video/9899','mix-list',2,{hidden:true});
  const query=reader.document.querySelectorAll;
  let clicks=0;
  const tab={...overlay('山川'),getAttribute:k=>({'data-mix-id':'88','aria-expanded':'false'})[k]||null,click:()=>clicks++};
  reader.document.querySelectorAll=s=>s.includes('[data-e2e="mix-tab"]')?[tab]:query(s);
  const options={advance:true,start:true,restore:{type:'mix',key:'89'}};
  reader.readDouyinLibrary(options);
  assert.equal(clicks,0);
  options.restore.key='88';
  assert.equal(reader.readDouyinLibrary(options).state,'folder');
  assert.equal(clicks,1);
});

test('滚动虚拟作品区收集 1–21、17–37、30–50，不能把中间批次标为完整',()=>{
  const {reader,root,rows}=libraryFixture('/user/sample','user-post-list',50);
  Object.assign(root,{scrollTop:0,clientHeight:300,scrollHeight:770});
  root.querySelectorAll=s=>{
    const start=root.scrollTop===0?0:root.scrollTop<470?16:29;
    return s.includes('a[href]')?rows.slice(start,start+21):[];
  };
  reader.getComputedStyle=()=>({overflowY:'auto'});
  const all=new Map();
  for (let i=0;i<3;i++){
    const result=reader.readDouyinLibrary({advance:true,start:i===0});
    const group=result.groups[0];
    assert.equal(group.total,50);
    assert.equal(group.complete,false);
    for (const row of group.rows) all.set(row.id,row.position);
  }
  assert.deepEqual([...all.values()],Array.from({length:50},(_,i)=>i+1));
});

test('投稿和合集里的视频和图文不依赖下载菜单，观看受限项仍然禁用',()=>{
  function row(path,flag,isPhoto=false) {
    return {href:path,innerText:'作品',getAttribute:()=>null,
      querySelector:s=>isPhoto && s.includes('image-post')?{}:null,
      closest:s=>s.includes(flag)?{}:null};
  }
  const nodes=[row('/video/100','data-allow-download'),row('/note/101','data-allow-download'),
    row('/video/102','data-allow-download',true),row('/video/103','data-private'),row('/video/104','data-protected'),
    row('/note/105','data-allow-play'),row('/note/106','data-paid'),row('/note/107','data-drm'),row('/note/108','aria-disabled')];
  const root={getClientRects:()=>[box()],getAttribute:attr=>attr==='aria-setsize'?String(nodes.length):null,
    closest:()=>null,querySelector:()=>null,querySelectorAll:()=>nodes};
  for(const [path,selector] of [['/user/sample','user-post-list'],['/mix/1','mix-list']]) {
    const env=fixture('douyin-library','https://www.douyin.com'+path,{querySelector:()=>null,
      querySelectorAll:s=>s.includes(selector)?[root]:[]});
    const rows=env.readDouyinLibrary().groups[0].rows;
    assert.deepEqual(Array.from(rows,r=>[r.kind,r.disabled]),[
      ['video',false],['note',false],['note',false],['video',true],['video',true],
      ['note',true],['note',true],['note',true],['note',true]]);
  }
});

test('图文列表不把评论或下载提示当成登录遮罩，查看验证仍阻止读取',()=>{
  const item={href:'/note/100',innerText:'图文',getAttribute:()=>null,querySelector:()=>null,closest:()=>null};
  const root={getClientRects:()=>[box()],getAttribute:()=>null,closest:()=>null,querySelector:()=>null,querySelectorAll:()=>[item]};
  const dialog=overlay('');
  const env=fixture('douyin-library','https://www.douyin.com/mix/1',{querySelectorAll:s=>
    s.includes('mix-list')?[root]:s.includes('dialog')?[dialog]:[]});
  for(const text of ['请先登录后发表评论','请先登录后下载','暂不支持下载','下载图片请先登录','请先登录才能下载','发表评论请先登录']) {
    dialog.innerText=text;
    assert.equal(env.readDouyinLibrary().state,'ok',text);
  }
  for(const text of ['请先登录','登录后查看图文','请先登录查看完整作品','请完成验证','安全验证','登录后才可以继续查看合集']) {
    dialog.innerText=text;
    assert.equal(env.readDouyinLibrary().state,'verify',text);
  }
});

test('合集不提取外站、隐藏、重复、禁用项或链接参数，标记缺失的起始位置',()=>{
  function row(path,num,attributes={}) {
    return {href:path,innerText:'作品 '+num,getAttribute:key=>attributes[key]||null,
      querySelector:()=>null,closest:sel=>sel==='[aria-posinset]'?{getAttribute:()=>String(num)}:null};
  }
  const nodes=[row('/note/100?share=discard',3),row('/video/100',3),row('https://example.org/video/2',5),
    row('/video/101',4,{'aria-disabled':'true'}),row('/video/102',5),row('/video/103',6)];
  nodes[4].hidden=true;
  const root={getClientRects:()=>[box()],getAttribute:attr=>attr==='aria-label'?'示例':attr==='aria-setsize'?'6':null,
    closest:()=>null,querySelector:()=>null,querySelectorAll:()=>nodes};
  const env=fixture('douyin-library','https://www.douyin.com/mix/1',{querySelectorAll:s=>s.includes('mix-list')?[root]:[]});
  const group=env.readDouyinLibrary().groups[0];
  assert.equal(group.complete,false);
  assert.deepEqual(Array.from(group.rows,r=>r.id),['100','101','103']);
  assert.equal(group.rows[0].position,3);
  assert.equal(group.rows[0].kind,'note');
  assert.ok(group.rows[1].disabled);
  assert.doesNotMatch(JSON.stringify(group),/discard|example.org/);
});
