'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const spaceUI=fs.readFileSync(require.resolve('../web/space.js'),'utf8');
const script=['bili-space.js','bili.js'].map(name=>fs.readFileSync(require.resolve('../host/'+name),'utf8')).join('\n');
const host='https://api.bilibili.com';
const path='/x/relation/stat?vmid=100';
const validImage='https://i0.hdslb.com/bfs/face/portrait.jpg';
const video='https://www.bilibili.com/video/BV1GJ411x7h7';
const actor={mid:12345,uname:'山间小路',face:'//i0.hdslb.com/bfs/face/portrait.jpg?x=private',sign:'旅行记录'};
async function read(space,body,options={},status=200) {
  let sent,listener,request;
  const webview={
    addEventListener(type,callback) {listener=callback;},
    postMessage({result}) {sent=JSON.parse(JSON.stringify(result));}
  };
  vm.runInNewContext(script,{
    window:{chrome:{webview}},URL,AbortSignal,TextEncoder,
    async fetch(url,init) {
      request={url,init};
      if (!status) throw Error('private');
      return {ok:status===200,status,json:async()=>body};
    }
  });
  await listener({data:{id:'a'.repeat(32),query:{space,path,page:1,...options}}});
  assert.equal(request.url,host+(space==='identity'?'/x/web-interface/nav':options.path||path));
  assert.equal(request.init.credentials,'include');
  assert.equal(request.init.redirect,'error');
  assert.equal(request.init.cache,'no-store');
  assert.equal(request.init.method||'GET','GET');
  assert.ok(!JSON.stringify(sent).includes('private'));
  return sent;
}
const ok=(key,data,options)=>read(key,{code:0,data},options).then(r=>{
  assert.equal(r.access,'login');
  return r.page;
});

test('only safe display fields and the two public image names leave the navigation response',async()=>{
  const nav={...actor,isLogin:true,email:'private',phone:'private',wallet:{mid:9,secret:'private'},money:35.75,
    level_info:{current_level:4,current_exp:5200,next_exp:10800},vipStatus:1,vipType:2,
    wbi_img:{img_url:'https://i0.hdslb.com/bfs/wbi/'+ 'a'.repeat(32)+'.png',
      sub_url:'https://i0.hdslb.com/bfs/wbi/'+ 'b'.repeat(32)+'.png'}};
  const {account,images}=await read('identity',{code:0,data:nav});
  assert.equal(account.mid,'12345');
  assert.equal(account.name,'山间小路');
  assert.equal(account.face,validImage);
  assert.equal(account.level,4);
  for (const key of ['exp','next','coins','moral','banned']) assert.ok(!(key in account));
  assert.equal(images,'a'.repeat(32)+'b'.repeat(32));
  assert.deepEqual(await read('identity',{code:0,data:{isLogin:true,mid:'unknown'}}),{access:'unknown'});
  for(const response of [{code:-101,data:nav},{code:0,data:{...nav,isLogin:false}}])
    assert.deepEqual(await read('identity',response),{access:'guest'});
});

test('follow live pages preserve 50 creators, suppress private fields and reject incomplete rosters',async()=>{
  const list=Array.from({length:50},(_,n)=>({...actor,mid:n+1,email:'private',sign:'private'}));
  const page=await ok('liveFollowing',{list,total:70});
  assert.equal(page.items.length,50);
  assert.equal(page.total,70);
  assert.equal(page.more,true);
  assert.deepEqual(page.items[49],{mid:'50',name:actor.uname,face:validImage});
  assert.deepEqual(await ok('liveFollowing',{list:null,total:0}),{items:[],total:0,more:false});
  for(const data of [{},{list:[{mid:'1/a'}],total:1},{list:null,total:22}]) {
    assert.equal((await read('liveFollowing',{code:0,data})).access,'error');
  }
});

test('card and relationships normalize IDs and never send arbitrary links to the interface',async()=>{
  const card=await ok('card',{card:{...actor,name:actor.uname},following:true,archive_count:145,
    space:{l_img:'http://i1.hdslb.com/cover.jpg?private'},like_num:167,follower:11},{id:'12345'});
  assert.equal(card.mid,'12345');
  assert.equal(card.banner,'https://i1.hdslb.com/cover.jpg');
  assert.equal(card.uploads,145);
  assert.equal(card.likes,167);
  const stats=await ok('stats',{mid:12345,following:344,follower:57,whisper:0,black:9});
  assert.deepEqual(stats,{following:344,fans:57,black:9});
  for (const kind of ['fans','following','black','group']) {
    const list=[actor,{mid:0,uname:'bad'},{...actor,mid:'222',face:'https://x.hdslb.com.example.test/private.jpg'}];
    const page=await ok(kind,kind==='group'?list:{list,total:105});
    assert.equal(page.items[0].name,'山间小路');
    assert.equal(page.items[0].face,validImage);
    assert.equal(page.items[1].face,'');
    assert.equal(page.items.length,2);
    if (kind!=='group') assert.equal(page.total,105);
  }
  const tags=await ok('tags',[{tagid:-10,name:'特别关注',count:1},{tagid:0,name:'默认分组',count:3},
    {tagid:9,name:' 悄悄关注 ',count:4},{tagid:8,name:'音乐',count:2}]);
  assert.deepEqual(tags.groups.map(x=>x.id),['-10','0','8']);
});

test('favorite folders, invalidated items and video identities',async()=>{
  const folders=await ok('folders',{list:[{id:10,title:'默认收藏夹',media_count:22},{id:'bad'}]});
  assert.deepEqual(folders.groups,[{id:'10',name:'默认收藏夹',count:22}]);
  const fav=await ok('favorites',{info:{media_count:21},has_more:true,medias:[
    {type:2,id:55,bvid:'BV1GJ411x7h7',title:'海岸',upper:actor,cover:validImage,link:'https://private',fav_time:123,duration:365},
    {type:2,id:15,title:'无 BV 号'},{type:2,id:16,title:'已失效视频',attr:9},
    {type:12,id:90,title:'其他类型'}, {type:2,id:'123&x',bvid:'malicious',title:'异常'}]});
  assert.equal(fav.total,21);
  assert.equal(fav.items[0].url,video);
  assert.equal(fav.items[0].author.mid,'12345');
  assert.equal(fav.items[1].url,'https://www.bilibili.com/video/av15');
  assert.ok(fav.items.slice(2).every(item=>!item.url));
  assert.deepEqual((await ok('favorites',{medias:null,info:{media_count:0}})).items,[]);
});

test('subscriptions keep season identities, watch progress, next episode and poster shapes',async()=>{
  for (const kind of ['anime','drama']) {
    const p=await ok(kind,{total:35,list:[{season_id:990000,title:'海岸来信',cover:validImage,
      areas:[{name:'中国大陆'}],season_type_name:'国创',evaluate:'简介',new_ep:{index_show:'全 3 话'},
      progress:'看到第2话',url:'https://private',total_count:3}]});
    assert.equal(p.items[0].url,'https://www.bilibili.com/bangumi/play/ss990000');
    assert.equal(p.items[0].progress,'看到第2话');
    assert.equal(p.items[0].detail,'简介');
    assert.equal(p.size,15);
  }
});

test('history preserves the cursor, episode target and ordinary video links without opening foreign pages',async()=>{
  const cursor={max:43,view_at:1722222222,business:'pgc'};
  const p=await ok('history',{cursor,list:[
    {title:'番剧',uri:'https://www.bilibili.com/bangumi/play/ss990000',history:{business:'pgc',epid:990002},progress:-1},
    {title:'投稿',author_name:'作者',author_mid:123,history:{business:'archive',bvid:'BV1GJ411x7h7',page:2},progress:90},
    {title:'旧番',uri:'https://www.bilibili.com/bangumi/play/ss12?x=private',history:{business:'pgc'}},
    {title:'网页',uri:'https://private/bangumi/play/ss999',history:{business:'pgc'}},
    {title:'直播',history:{business:'live',oid:9}}
  ]});
  assert.equal(p.cursor,'43:1722222222:pgc');
  assert.equal(p.items[0].url,'https://www.bilibili.com/bangumi/play/ep990002');
  assert.equal(p.items[1].url,video);
  assert.equal(p.items[2].url,'https://www.bilibili.com/bangumi/play/ss12');
  assert.ok(p.items.slice(3).every(item=>!item.url));
});

test('later and uploads report page counts, dates and categories in order',async()=>{
  const entries=Array.from({length:24},(_,i)=>({aid:i+1,owner:actor,pic:validImage,title:'作品 '+i}));
  const p=await ok('later',{list:entries,count:24},{page:2});
  assert.equal(p.total,24);
  assert.equal(p.items.length,4);
  assert.equal(p.items[0].url,'https://www.bilibili.com/video/av21');
  assert.equal(p.all.length,24);
  const later=await ok('later',{list:[entries[0],{aid:9,title:'已失效视频'},{title:'无编号',link:'https://private'}]});
  assert.deepEqual(later.all,['https://www.bilibili.com/video/av1']);
  const a=await ok('uploads',{list:{tlist:{5:{tid:5,name:'音乐',count:7}},vlist:[
    {mid:2,author:'示例',bvid:'BV1GJ411x7h7',length:'01:32',title:'<em class="keyword">示例</em>视频',play:3000,created:123}
  ]},page:{count:41}});
  assert.equal(a.total,41);
  assert.deepEqual(a.groups,[{id:'5',name:'音乐',count:7}]);
  assert.equal(a.items[0].url,video);
  assert.equal(a.items[0].duration,'01:32');
  assert.equal(a.items[0].views,3000);
  assert.equal(a.items[0].title,'示例视频');
});

test('following feed keeps video works, large cursors and safe creator links',async()=>{
  const entry=major=>({modules:{module_author:{...actor,pub_ts:111},module_dynamic:{major}}});
  const data={has_more:true,offset:'1123456789999999999',items:[
    entry({archive:{aid:'111',title:'视频',bvid:'BV1GJ411x7h7',duration_text:'01:23',cover:validImage,jump_url:'https://private'}}),
    entry({archive:{title:'视频',bvid:'BV1GJ411x7h7'}}),
    entry({draw:{item:'private'}}),entry({pgc:{title:'剧集',epid:3}}),
    entry({archive:{title:'无效',aid:'1&x'}}),
    entry({ugc_season:{title:'合集更新',aid:99,cover:validImage}})]};
  const page=await ok('feed',data);
  assert.deepEqual(page.items.map(w=>w.url),[video,'https://www.bilibili.com/video/av99']);
  assert.equal(page.items[0].author.mid,'12345');
  assert.equal(page.items[0].duration,'01:23');
  assert.equal(page.items[0].date,111);
  assert.equal(page.cursor,'1123456789999999999');
  for (const offset of ['23&extra=1','0','1'.repeat(65),1e18]) {
    assert.equal((await ok('feed',{...data,offset})).cursor,'');
  }
  assert.equal((await ok('feed',{...data,has_more:false})).cursor,'');
});

test('episode updates target the new episode and never interpret a season author as an UP',async()=>{
  const entry=pgc=>({modules:{module_author:{mid:301,name:'海岸',pub_ts:777},module_dynamic:{major:{pgc}}}});
  const p=await ok('updates',{items:[entry({epid:990002,season_id:990000,title:'海岸 第2集',cover:validImage}),
      entry({season_id:8900,title:'新作'}),entry({title:'缺少编号'}),{}]});
  assert.deepEqual(p.items.map(i=>i.url),['https://www.bilibili.com/bangumi/play/ep990002','https://www.bilibili.com/bangumi/play/ss8900']);
  assert.equal(p.items[0].date,777);
  assert.equal(p.items[0].author,undefined);
  assert.equal(p.items[0].cover,validImage);
  assert.equal((await read('feed',{code:0,data:{}})).access,'error');
});

test('failed requests report login expiry, permission and service limits without exposing response details',async()=>{
  assert.deepEqual(await read('favorites',{code:-101,message:'private'}),{access:'guest'});
  for(const [code,error] of [[-352,'limited'],[-412,'limited'],[-403,'denied'],[-400,'unavailable']]) {
    const r=await read('favorites',{code,data:{message:'private'},message:'private'});
    assert.equal(r.error,error);
    assert.equal(r.page,undefined);
  }
});

test('non-JSON space responses distinguish HTTP limits, denied access and connection failures',async()=>{
  for (const [status,error] of [[412,'limited'],[429,'limited'],[403,'denied'],[503,'network'],[0,'network']]) {
    assert.deepEqual(await read('uploads','private',{},status),{access:'error',error});
  }
  assert.deepEqual(await read('uploads',{code:0,data:{is_risk:'1'}}),{access:'error',error:'limited'});
});

test('upload relevance requires a literal complete title substring and only uses sort to break ties',()=>{
  const {matchingUploads}=vm.runInNewContext(spaceUI+'\n({matchingUploads})');
  const items=[
    {title:'不相关',detail:'无限制',tags:['无限制']},
    {title:'无任何限制'}, {title:'无限 制'}, {title:'无限'},
    {title:'导出无限制',date:30,views:8}, {title:'无限制出图',date:20,views:2},
    {title:'无限制'}, {title:'新无限制',date:50}, {title:'无限制下载',date:10,views:80},
    {title:'AI [x].* !'}, {title:'ai x'}
  ];
  const titles=(term,sort)=>Array.from(matchingUploads(items,term,sort),item=>item.title);
  assert.deepEqual(titles('无限制','latest'),['无限制','无限制出图','无限制下载','新无限制','导出无限制']);
  for (const sort of ['popular','oldest']) {
    assert.deepEqual(titles('无限制',sort),['无限制','无限制下载','无限制出图','新无限制','导出无限制']);
  }
  assert.deepEqual(titles('[x].* !'),['AI [x].* !']);
  assert.deepEqual(titles('AI'),['AI [x].* !']);
});

function titleCache(read) {
  let now=0;
  const timers=new Map(),expired=[];
  const create=vm.runInNewContext(spaceUI+'\ncreateUploadCache',{
    Date:{now:()=>now},
    setTimeout(fn,delay){timers.set(fn,now+delay);return fn;},
    clearTimeout(fn){timers.delete(fn);}
  });
  const cache=create(read,id=>expired.push(id));
  function tick(ms,throttled=false) {
    now+=ms;
    if (!throttled) for (const [fn,time] of timers) if (time<=now) fn();
  }
  return {cache,expired,tick,timers};
}
const head={items:[{title:'第一条'},{title:'第二条'}],size:2,total:3};
const tail={items:[{title:'第三条'}],size:2,total:3};
const keep=()=>true;
test('preview and submission share a single page read, with separate partitions and creators',async()=>{
  const reads=[];
  const {cache}=titleCache(async(id,filter,page)=>{
    reads.push([id,filter,page]);
    return page===1?head:tail;
  });
  cache.enter('123');
  cache.prime('0',head);
  const [preview,submitted]=await Promise.all([cache.fill('0',keep),cache.fill('0',keep)]);
  assert.equal(preview,submitted);
  assert.equal(preview.items.length,3);
  await cache.fill('2',keep);
  cache.enter('654');
  await cache.fill('0',keep);
  cache.enter('123');
  assert.equal(await cache.fill('0',keep),preview);
  assert.deepEqual(reads,[['123','0',2],['123','2',1],['123','2',2],['654','0',1],['654','0',2]]);
});

test('ten minutes start on leaving, returning cancels expiry, and tray timer delays cannot extend it',()=>{
  const {cache,expired,tick,timers}=titleCache();
  const ttl=600000;
  cache.enter('1');
  cache.prime('0',head);
  tick(ttl*2);
  assert.equal(timers.size,0);
  cache.enter();
  tick(ttl-1);
  cache.enter('1');
  tick(2);
  assert.equal(cache.section('0').items.length,2);
  cache.enter('2');
  cache.prime('0',head);
  tick(ttl);
  assert.deepEqual(expired,['1']);
  assert.equal(cache.section('0').items.length,2);
  cache.enter();
  tick(ttl+1,true);
  cache.enter('2');
  assert.deepEqual(expired,['1','2']);
  assert.equal(cache.section('0').items.length,0);
});

test('refresh and session changes discard in-flight work and all associated timers',async()=>{
  let release;
  const {cache,timers}=titleCache(()=>new Promise(resolve=>{release=resolve;}));
  cache.enter('1');
  cache.prime('0',head);
  const pending=cache.fill('0',keep);
  cache.remove('1');
  cache.prime('0',{size:2,total:0,items:[]});
  release(tail);
  await assert.rejects(pending,error=>error==='cancelled');
  assert.equal((await cache.fill('0',keep)).items.length,0);
  cache.enter('2');
  cache.prime('2',head);
  assert.equal(timers.size,1);
  cache.clear();
  assert.equal(timers.size,0);
  for (const [id,filter] of [['2','2'],['1','0']]) {
    cache.enter(id);
    assert.equal(cache.section(filter).total,undefined);
  }
});

test('a changed or incomplete page never becomes a successful partial result',async()=>{
  const {cache}=titleCache(async()=>({...tail,total:4}));
  cache.enter('1');
  cache.prime('0',head);
  await assert.rejects(cache.fill('0',keep),error=>error==='invalid');
  assert.equal(cache.section('0').items.length,2);
});
