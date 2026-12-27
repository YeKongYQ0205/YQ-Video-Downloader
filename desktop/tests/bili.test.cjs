'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const script=['bili-space.js','bili.js'].map(name=>fs.readFileSync(require.resolve('../host/'+name),'utf8')).join('\n');

const api='https://api.bilibili.com';
const nav=api+'/x/web-interface/nav';
const profile={code:0,data:{isLogin:true,uname:'private',mid:12345}};
const part={bvid:'BV1GJ411x7h7',cid:137649199};
const download={ep:34489,download:true};
const video={id:80,width:1920,height:1080,codecid:7,codecs:'avc1',bandwidth:2600000};
const media='https://v.bilivideo.com/segment.m4s?example=1';
const stream={...video,base_url:media,extra:'private'};
const response=body=>({ok:true,json:async()=>body});
const episode=(video_info,extra={})=>({code:0,result:{video_info,...extra}});

// Exercise the embedded script through its WebView2 message boundary. The
// request view exists only in the enabled session. All fetches are fixtures.
function start(respond) {
  let onMessage, counter=0;
  const calls=[], replies=[];
  const webview={
    addEventListener(type,handler) {
      assert.equal(type,'message');
      onMessage=handler;
    },
    postMessage(data) {replies.push(JSON.parse(JSON.stringify(data)));}
  };
  vm.runInNewContext(script,{
    window:{chrome:{webview}},URL,AbortSignal,TextEncoder,
    async fetch(url,options) {calls.push({url,options});return respond(url);}
  });
  const send=(id,query)=>onMessage({data:{id,query}});
  async function request(query) {
    const id=(++counter).toString(16).padStart(32,'0');
    await send(id,query);
    const matches=replies.filter(reply=>reply.id===id);
    assert.equal(matches.length,1);
    assert.deepEqual(Object.keys(matches[0]).sort(),['id','result']);
    return matches[0].result;
  }
  return {request,send,calls,replies};
}
const session=(play,status=profile)=>start(url=>response(url===nav?status:play));

test('only the status is returned, concurrent checks share a request and later checks are fresh',async()=>{
  let status=profile;
  const app=start(()=>response(status));
  assert.equal(app.calls.length,0);
  assert.deepEqual(await Promise.all([app.request(null),app.request(null)]),[{access:'login'},{access:'login'}]);
  assert.deepEqual(app.calls.map(c=>c.url),[nav]);
  for (const [body,access] of [[{code:-101},'guest'],[{data:{isLogin:false}},'guest'],[{code:1},'unknown']]) {
    status=body;
    assert.deepEqual(await app.request(null),{access});
  }
  assert.equal(app.calls.length,4);
});

test('episode resolution excludes URLs and profile fields, download and retry fetch fresh streams',async()=>{
  let attempt=0;
  const app=start(()=>response(episode({
    timelength:120000,quality:80,accept_quality:[120,80],dash:{
      video:[{...stream,base_url:media+(++attempt)}],
      audio:[{id:30216,codecs:'mp4a',baseUrl:'https://a.bilivideo.cn/audio.m4s',extra:'private'}]
    }
  },{play_view_business_info:{user_status:{is_login:1,mid:12345},episode_info:{title:'2',long_title:'测试',extra:'private'}}})));
  assert.deepEqual(await app.request({ep:34489}),{
    access:'login',title:'2 测试',info:{timelength:120000,quality:80,dash:{video:[video],audio:[{id:30216,codecs:'mp4a'}]}}
  });
  for (const n of [2,3]) {
    const result=await app.request(download);
    assert.deepEqual(result.info.dash.video,[{...video,base_url:media+n}]);
    assert.deepEqual(result.info.dash.audio,[{id:30216,codecs:'mp4a',base_url:'https://a.bilivideo.cn/audio.m4s'}]);
  }
  assert.doesNotMatch(JSON.stringify(app.replies),/private|12345|accept_quality/);
  assert.equal(app.calls.length,3);
  for (const {url,options} of app.calls) {
    assert.equal(url,api+'/pgc/player/web/v2/playurl?fnval=12240&ep_id=34489');
    assert.equal(options.credentials,'include');
    assert.equal(options.cache,'no-store');
    assert.equal(options.redirect,'error');
    assert.equal(options.method || 'GET','GET');
    assert.equal(options.headers,undefined);
    assert.ok(options.signal instanceof AbortSignal);
  }
});

test('ordinary BV parts use the fixed endpoint and expose only available tracks',async()=>{
  const app=session({code:0,data:{accept_quality:[120,80],dash:{video:[stream]}}},{code:-101});
  const result=await app.request({...part,url:'https://elsewhere.invalid/',method:'POST'});
  assert.deepEqual(result,{access:'guest',info:{dash:{video:[video],audio:[]}}});
  assert.deepEqual(app.calls.map(c=>c.url),[api+'/x/player/wbi/playurl?bvid=BV1GJ411x7h7&cid=137649199&fnval=4048&fourk=1',nav]);
  assert.equal(app.calls[0].options.method || 'GET','GET');
});

test('DASH frame rates survive the bridge and audio-only mode never forwards video URLs',async()=>{
  const audio={id:30280,codecs:'mp4a.40.2',bandwidth:192000,baseUrl:'https://a.bilivideo.cn/test-a.m4s'};
  const app=session(episode({dash:{video:[
    {...stream,frame_rate:'24000/1001'},{...stream,frameRate:60},{...stream,frame_rate:'0/0'}
  ],audio:[audio]},durl:[{url:media,length:120000}]}));
  const {info}=await app.request({...download,audioOnly:true});
  assert.deepEqual(info.dash.video,[{...video,frame_rate:24000/1001},{...video,frame_rate:60},video]);
  assert.equal(info.dash.audio[0].base_url,audio.baseUrl);
  assert.ok(!JSON.stringify(info).includes(media));
  const muxed=await session(episode({durl:[{url:media,length:120000}]})).request({...download,audioOnly:true});
  assert.equal(muxed.info.durl[0].url,media);
});

test('optional audio groups follow the same access, host and playback URL checks as ordinary audio',async()=>{
  const a={id:30280,codecs:'mp4a.40.2',bandwidth:192000,baseUrl:media};
  const dolby={...a,id:30250,codecs:'ec-3',bandwidth:384000};
  const flac={...a,id:30251,codecs:'fLaC',bandwidth:960000};
  const dash={video:[stream],audio:[a],dolby:{audio:[dolby,{...a,id:7,is_drm:1},{...a,id:8,baseUrl:'https://example.test/bad'}]},
    flac:{audio:flac}};
  const app=session(episode({dash}));
  const preview=await app.request({ep:34489});
  assert.deepEqual(preview.info.dash.audio.map(x=>x.id),[30280,30250,30251]);
  assert.ok(!JSON.stringify(preview).includes(media));
  const got=await app.request({...download,audioOnly:true});
  assert.equal(got.info.dash.audio.length,3);
  assert.ok(got.info.dash.audio.every(t=>t.base_url===media));
  assert.ok(!got.info.dash.video[0].base_url);
  dash.dolby.is_drm=1;
  dash.flac.audio.content_protection={};
  assert.deepEqual((await app.request({ep:34489})).info.dash.audio.map(x=>x.id),[30280]);
  dash.audio=[];
  assert.deepEqual(await app.request(download),{access:'login',protected:true});
});

test('subtitle metadata route accepts only the selected CID and minimal trusted language URLs',async()=>{
  const query={...part,subtitles:true};
  const origin='https://aisubtitle.hdslb.com/sub.json';
  const sub={lan:'zh-Hans',subtitle_url:origin+'#ignore',extra:'private'};
  const data={...part,subtitle:{subtitles:[
    sub,{lan:'en',subtitle_url:'//i0.hdslb.com/EN.json'},
    {...sub,lan:'../invalid'},{...sub,is_drm:1},
    ...['http://i0.hdslb.com/1','https://i0.hdslb.com.example.test/1',
      'https://user@i0.hdslb.com/1','https://i0.hdslb.com:8000/1'].map(subtitle_url=>({...sub,subtitle_url}))
  ]}};
  const app=session({code:0,data});
  assert.deepEqual(await app.request(query),{access:'login',subtitles:[
    {lan:'zh-hans',subtitle_url:origin},{lan:'en',subtitle_url:'https://i0.hdslb.com/EN.json'}
  ]});
  assert.deepEqual(app.calls.map(c=>c.url),[api+'/x/player/wbi/v2?bvid='+part.bvid+'&cid='+part.cid,nav]);
  for (const delta of [{cid:1234},{bvid:'BV1zz411x7h7'},{is_drm:1},{is_preview:true}]) {
    const reply=await session({code:0,data:{...data,...delta}}).request(query);
    assert.equal(reply.subtitles,undefined);
    assert.ok(reply.unavailable || reply.protected || reply.preview);
  }
});

test('chapter projection is bound to the selected part and carries only timing and title',async()=>{
  const query={...part,subtitles:true};
  const data={...part,view_points:[
    {from:0,to:10,content:'开篇',extra:'ignored'},
    {from:10,content:'正文'},null,{from:-1,content:'bad'}, {from:5,content:{}}
  ]};
  const app=session({code:0,data});
  assert.deepEqual(await app.request(query),{access:'login',subtitles:[],view_points:[
    {from:0,to:10,content:'开篇'},{from:10,content:'正文'}
  ]});
  for (const change of [{cid:1234},{is_drm:1},{is_preview:true}]) {
    assert.equal((await session({code:0,data:{...data,...change}}).request(query)).view_points,undefined);
  }
});

test('malformed correlation IDs are ignored and unusable queries cannot initiate requests',async()=>{
  const app=session({});
  for (const id of [1,'x','z'.repeat(32),'a'.repeat(31),'a'.repeat(33)]) await app.send(id,download);
  assert.equal(app.replies.length,0);
  for (const query of [{},{url:nav},{ep:0},{ep:'1&x=y'},{ep:-1},{ep:1.5},{ep:Number.MAX_SAFE_INTEGER+1},
    {bvid:'BV1/../attack',cid:37},{...part,cid:'1'},{...part,cid:0},{ep:1,...part},{ep:1,cid:1},
    {ep:1,download:'false'},{...part,download:1},{ep:1,download:null},
    {...part,subtitles:1},{...part,subtitles:true,download:true},{ep:1,subtitles:true},
    {...part,audioOnly:true},{...part,audioOnly:'true'}])
    assert.deepEqual(await app.request(query),{access:'invalid'});
  assert.equal(app.calls.length,0);
});

test('trial markers and short progressive clips never return a stream',async()=>{
  const full={timelength:120000,dash:{video:[stream]}};
  for (const body of [
    episode(full,{play_check:{play_detail:'PLAY_PREVIEW'}}),episode(full,{play_video_type:'preview'}),
    episode(full,{play_view_business_info:{is_preview:true}}),episode(full,{is_preview:1}),
    episode({...full,is_preview:'1'}),episode({...full,isPreview:true}),
    episode({...full,durl:[{url:media,length:30000}]}),
    episode({...full,durl:[{url:media,length:'30000'}]})
  ]) assert.deepEqual(await session(body).request(download),{access:'login',preview:true});
});

test('closed access and an unrecognized session cannot masquerade as an authorized stream',async()=>{
  const full={dash:{video:[stream]}};
  for (const body of [{code:-10403},episode(full,{play_video_type:'none'}),
    episode(full,{play_check:{play_detail:'PLAY_NONE'}}),episode(null)])
    assert.deepEqual(await session(body).request(download),{access:'login',unavailable:true});
  const status={play_view_business_info:{user_status:{is_login:0}}};
  assert.deepEqual(await session(episode(full,status)).request(download),{access:'mismatch'});
  assert.deepEqual(await session(episode({...full,is_preview:true},status)).request(download),{access:'mismatch',preview:true});
});

test('protected media is blocked at the episode, video, direct clip and individual track levels',async()=>{
  for (const marker of [{is_drm:1},{drm_type:'protected'},{content_protection:true}]) {
    for (const body of [episode({dash:{video:[stream]}},marker),episode({...marker,dash:{video:[stream]}}),
      episode({durl:[{...marker,url:media}]})])
      assert.deepEqual(await session(body).request(download),{access:'login',protected:true});
    const locked={...stream,...marker};
    const blocked=await session(episode({dash:{video:[locked,stream],audio:[locked]}})).request(download);
    assert.deepEqual(blocked,{access:'login',protected:true});
    const result=await session(episode({dash:{video:[locked,stream],audio:[locked,stream]}})).request(download);
    assert.deepEqual(result.info.dash,{video:[{...video,base_url:media}],audio:[{...video,base_url:media}]});
  }
});

test('only secure media hosts are accepted, including validated fallback and progressive URLs',async()=>{
  const rejected=['http://a.bilivideo.com/','https://a.bilivideo.com.example.test/',
    'https://a.bilivideo.com:8443/','https://example.test@a.bilivideo.com/','https://bilivideo.com/',
    'https://example.test/','invalid',media+'x'.repeat(8192)];
  const tracks=rejected.map(base_url=>({...video,base_url}));
  tracks.push({...video,base_url:rejected[0],backupUrl:[...rejected,media]});
  const app=session(episode({dash:{video:tracks}}));
  assert.deepEqual((await app.request(download)).info.dash.video,[{...video,base_url:media}]);
  const clip={size:345000,length:40000};
  const direct=session(episode({timelength:40000,durl:[{...clip,url:rejected[1],backup_url:[media]}]}));
  assert.deepEqual((await direct.request({ep:1})).info.durl,[clip]);
  assert.deepEqual((await direct.request(download)).info.durl,[{...clip,url:media}]);
});

test('DASH and direct downloads keep up to two validated backups per track, never during resolution',async()=>{
  const first='https://a.bilivideo.cn/1', second='https://b.bilivideo.com/2';
  const urls={backup_url:[media+'#ignored','http://invalid.test/',first,first],
    backupUrl:['https://x.bilivideo.cn:8080/2',second,'https://c.bilivideo.cn/unused']};
  const app=session(episode({
    dash:{video:[{...stream,...urls}],audio:[{...stream,backup_url:'invalid',backupUrl:[first]}]},
    durl:[{url:media,length:3000,...urls}]
  }));
  assert.deepEqual((await app.request({ep:1})).info,{
    dash:{video:[video],audio:[video]},durl:[{length:3000}]
  });
  const {info}=await app.request(download);
  assert.deepEqual(info.dash.video,[{...video,base_url:media,backup_url:[first,second]}]);
  assert.deepEqual(info.dash.audio,[{...video,base_url:media,backup_url:[first]}]);
  assert.deepEqual(info.durl,[{length:3000,url:media,backup_url:[first,second]}]);
});

test('oversize messages shed backups evenly before rejecting a primary-only result',async()=>{
  const base=media+'x'.repeat(6930), backups=[base+'1',base+'2'];
  const track={...stream,base_url:base,backup_url:backups};
  for (const [count,keep] of [[10,2],[16,1],[22,0],[36,-1]]) {
    const tracks=Array(count).fill(track);
    const app=session(episode({dash:{video:tracks,audio:tracks},durl:[{url:base,backup_url:backups}]}));
    const result=await app.request(download);
    assert.ok(Buffer.byteLength(JSON.stringify(result))<=480*1024);
    if (keep<0) {
      assert.deepEqual(result,{access:'error'});
      continue;
    }
    const {dash,durl}=result.info;
    assert.equal(dash.video.length,count);
    assert.equal(dash.audio.length,count);
    for (const row of [...dash.video,...dash.audio,...durl]) {
      assert.ok((row.base_url || row.url)===base);
      assert.equal(row.backup_url?.length || 0,keep);
      assert.ok(!keep || row.backup_url.every((raw,i)=>raw===backups[i]));
    }
  }
});

test('failed requests do not fall back to public mode or reveal diagnostics, oversize messages fail closed',async()=>{
  for (const fail of [()=>{throw Error('private');},()=>({ok:false}),()=>({ok:true,json(){throw Error('private');}})]) {
    const app=start(fail);
    assert.deepEqual(await app.request(download),{access:'error'});
    assert.deepEqual(await app.request(null),{access:'unknown'});
  }
  const large=session(episode({dash:{video:Array(7000).fill(stream)}}));
  assert.deepEqual(await large.request(download),{access:'error'});
});

test('解析区分临时异常、平台限流和权限限制，不把原始错误或重试请求传给界面',async()=>{
  for (const [status,issue] of [[503,'server'],[429,'limited'],[403,'denied'],[401,'login'],[404,'missing']]) {
    const app=start(()=>({ok:false,status}));
    assert.deepEqual(await app.request(part),{access:'error',issue});
    assert.equal(app.calls.length,1);
  }
  const slow=start(()=>{throw Object.assign(Error('private'),{name:'TimeoutError'});});
  assert.deepEqual(await slow.request(part),{access:'error',issue:'timeout'});
  const offline=start(()=>{throw new TypeError('private');});
  assert.deepEqual(await offline.request(part),{access:'error',issue:'network'});
  const invalid=session({code:0,data:{durl:[null]}});
  assert.deepEqual(await invalid.request(part),{access:'error'});
  const wait=start(()=>({ok:false,status:503,headers:{get:()=> '120'}}));
  assert.deepEqual(await wait.request(part),{access:'error',issue:'later'});
  const limited=session({code:-412});
  assert.deepEqual(await limited.request(part),{access:'error',issue:'limited'});
});

test('parallel lookups keep their correlation IDs even when the first reply arrives last',async()=>{
  let finish;
  const delayed=new Promise(resolve=>{finish=resolve;});
  const app=start(url=>url===nav ? response(profile) : url.endsWith('ep_id=1') ? delayed : response(episode({quality:80})));
  const first=app.request({ep:1});
  const second=await app.request({ep:2});
  finish(response(episode({quality:64})));
  assert.equal((await first).info.quality,64);
  assert.equal(second.info.quality,80);
  assert.deepEqual(app.replies.map(reply=>reply.result.info.quality),[80,64]);
});

// The account view only sends presentation states and rendered QR modules.
// Browser-managed login cookies must not cross into the main application.
const key='0123456789abcdef0123456789abcdef';
const scanUrl='https://account.bilibili.com/h5/account-h5/auth/scan-web?qrcode_key='+key;
const passport='https://passport.bilibili.com/x/passport-login/web/qrcode/';
async function scan(codes,url=scanUrl) {
  const calls=[], messages=[];
  const webview={postMessage(msg){messages.push(JSON.parse(JSON.stringify(msg)));}};
  const source=fs.readFileSync(require.resolve('../vendor/qrcodegen.js'),'utf8')+'\n'+
    fs.readFileSync(require.resolve('../host/bili-qr.js'),'utf8');
  await vm.runInNewContext(source,{
    window:{chrome:{webview}}, URL, AbortSignal, TextEncoder,
    setTimeout:fn=>fn(),
    async fetch(path,options) {
      calls.push({path,options});
      if (calls.length===1) return response({code:0,data:{url,qrcode_key:key}});
      if (!codes.length) throw new Error('network');
      return response({code:0,data:{code:codes.shift(),url:'private-cookie-url',refresh_token:'private-token'}});
    }
  });
  return {calls,messages};
}
test('QR session stays on passport, handles scan + confirmation and filters the response',async()=>{
  const {calls,messages}=await scan([86101,86090,86090,0]);
  assert.equal(calls[0].path,passport+'generate');
  assert.ok(calls.slice(1).every(c=>c.path===passport+'poll?qrcode_key='+key));
  assert.ok(calls.every(c=>c.options.credentials==='include' && c.options.redirect==='error' && c.options.cache==='no-store'));
  assert.deepEqual(messages.map(m=>m.phase),['ready','scanned','confirmed']);
  const pixels=messages[0].pixels;
  assert.match(pixels,/^[01]+$/);
  assert.ok(Math.sqrt(pixels.length)>=21 && Math.sqrt(pixels.length)%4===1);
  for (const secret of [key,'private-token','private-cookie-url','https://']) assert.ok(!JSON.stringify(messages).includes(secret));
});
test('QR expiry and network errors stop polling without automatic regeneration',async()=>{
  for (const [codes,expected] of [[[86038],'expired'],[[],'error'],[[123],'error']]) {
    const {calls,messages}=await scan(codes);
    assert.equal(messages.at(-1).phase,expected);
    assert.equal(calls.length,2);
  }
});
test('QR generation rejects unrelated domains, credentials, untrusted routes and mismatched keys',async()=>{
  for(const url of [scanUrl.replace('https:','http:'),scanUrl.replace('account.','user@account.'),
    scanUrl.replace('bilibili.com','bilibili.com.example.test'),scanUrl.replace('scan-web','other'),
    scanUrl.replace(key,'mismatch'),scanUrl+'&qrcode_key=duplicate']) {
    const {calls,messages}=await scan([],url);
    assert.deepEqual(messages,[{phase:'error'}]);
    assert.equal(calls.length,1);
  }
});
