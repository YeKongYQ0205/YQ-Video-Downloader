'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const {parse,Catalog,preferences} = require('../web/model.js');

test('推荐页、关注页和直链检索同一直播间，拒绝把直播弹窗误作视频',()=>{
  const root='https://www.douyin.com/root/live/';
  const room='https://live.douyin.com/123456789012';
  const result=parse(root+'123456789012?anchor_id=987\n'+room+'\nhttps://www.douyin.com/follow/live/123456789012/');
  assert.deepEqual(result.urls,[room]);
  assert.equal(result.duplicates,2);
  for(const tail of ['?anchor_id=123','0','42/other','42?modal_id=99','42?modal%5Fid=99','42/extra?modal_id=123'])
    assert.ok(parse(root+tail).error,tail);
});

test('跨平台同号直播间互不合并，分享参数、移动版和重复房间被规范化',()=>{
  const r=parse('分享 https://live.bilibili.com/h5/123?from=link ， https://live.bilibili.com/123/ \nhttps://live.douyin.com/123?foo=123\nhttps://www.douyin.com/live/123\nhttps://b23.tv/abc9?share_medium=android\nBV1xx411c7mD');
  assert.deepEqual(r.urls,['https://live.bilibili.com/123','https://live.douyin.com/123','https://b23.tv/abc9','https://www.bilibili.com/video/BV1xx411c7mD']);
  assert.equal(r.duplicates,2);
  assert.equal(parse('https://live.bilibili.com/123').hasLive,true);
  assert.ok(parse('https://live.bilibili.com/0').error);
  assert.ok(parse('https://live.bilibili.com:99/123').error);
  assert.ok(parse('https://live.bilibili.com/123/vip').error);
  assert.equal(parse('https://live.bilibili.com.evil.org/123').hasLive,false);
});

test('关注直播只使用路径中的房间号，和同一主播的直链合并但不影响作品',()=>{
  const follow='https://www.douyin.com/follow/live/123456789012';
  const canonical='https://live.douyin.com/123456789012';
  const work='https://www.douyin.com/jingxuan?modal_id=7719846097094479154';
  const result=parse(work+'\n'+follow+'?anchor_id=9999999999999999\n'+canonical+'\n'+follow+'/');
  assert.deepEqual(result.urls,['https://www.douyin.com/video/7719846097094479154',canonical]);
  assert.equal(result.duplicates,2);
  assert.equal(parse(follow).hasLive,true);
  for (const url of [follow+'?modal_id=1',follow+'?modal%5Fid=1',follow+'/extra',follow+'/extra?modal_id=1',
    'https://www.douyin.com/follow/live/0','https://www.douyin.com/follow/live?anchor_id=1',
    'https://www.douyin.com/follow/video/123','https://v.douyin.com/follow/live/123']) {
    assert.ok(parse(url).error,url);
  }
  assert.equal(parse('https://www.douyin.com.invalid/follow/live/123').hasLive,false);
});

test('聊天中完全相同的抖音链接和链接文字只解析一次，保留其他网址原有的括号',()=>{
  const work='https://www.douyin.com/jingxuan?modal_id=7719846097094479154';
  const live='https://www.douyin.com/follow/live/123456789012?anchor_id=456';
  const linked=url=>'['+url+']('+url+')';
  const other='https://example.org/path(a)?text='+linked(live);
  const result=parse(linked(work)+' 。'+linked(live)+'\n'+other);
  assert.deepEqual(result.urls,['https://www.douyin.com/video/7719846097094479154',
    'https://live.douyin.com/123456789012',other]);
  assert.equal(result.duplicates,0);
  assert.ok(parse('['+work+']('+live+')').error);
  assert.ok(parse('['+live+']('+work+')').error);
  assert.ok(parse('[https://v.douyin.com/AbC/](https://v.douyin.com/abc/)').error);
  assert.ok(parse(linked(work+'&from='+'x'.repeat(8192))).error);
});

test('搜索房间号可精确筛选直播间，普通下载不能选中直播',()=>{
  const c=new Catalog('mixed');
  c.update({id:c.id,phase:'results',items:[
    {link:1,title:'直播',source:'哔哩哔哩',status:'live',liveID:'7788912'},
    {link:2,title:'短视频',status:'resolved'}
  ]});
  assert.deepEqual(c.filter('7788912').map(x=>x.link),[1]);
  assert.deepEqual(c.filter('直播').map(x=>x.link),[1]);
});

test('混合检索全选时仅提交可录制直播，普通下载仍然只提交视频',()=>{
  const {LiveSelection}=require('../web/live.js');
  const c=new Catalog('results');
  const rows=[
    {link:1,source:'bilibili',liveID:'22',liveState:'online',status:'live'},
    {link:2,source:'抖音',liveID:'22',liveState:'online',status:'live'},
    {link:3,source:'抖音',liveID:'23',liveState:'offline',status:'live'},
    {link:4,source:'抖音',liveID:'24',liveState:'denied',status:'live'},
    {link:5,title:'普通视频',status:'resolved'}];
  c.update({id:c.id,phase:'results',items:rows});
  c.setVisible(c.items,true);
  const live=new LiveSelection();
  live.setVisible(c.items,true);
  assert.deepEqual(c.submission(preferences({})).request.selected,[5]);
  assert.deepEqual(live.payload(c.items).map(x=>x.link),[1,2]);
  live.draft(rows[0]).segment=60;
  live.draft(rows[1]).segment=1800;
  live.draft(rows[1]).ticket=9;
  live.draft(rows[0]).until='duration';
  live.draft(rows[0]).minutes=35;
  const entries=live.payload(c.items);
  assert.deepEqual(entries.map(x=>[x.segment,x.ticket,x.stopAfter||0]),[[60,0,2100],[1800,9,0]]);
  live.update({id:'job1',liveID:'22',livePlatform:'bilibili',phase:'recording'});
  assert.deepEqual(live.payload(c.items).map(x=>x.link),[2]);
  live.update({id:'job2',liveID:'22',livePlatform:'抖音',phase:'recording'});
  live.update({id:'job1',liveID:'22',livePlatform:'bilibili',phase:'done'});
  assert.equal(live.running,1);
  assert.equal(live.canPick(rows[1]),false);
  assert.equal(live.canPick(rows[0]),true);
  assert.deepEqual(live.payload(c.items),[]);
});
test('定时跨日、重新检索隔离草稿、旧进度不会取消新任务',()=>{
  const {LiveSelection}=require('../web/live.js');
  const live=new LiveSelection(),row={link:1,source:'抖音',liveID:'23',liveState:'online'};
  live.setVisible([row],true);
  Object.assign(live.draft(row),{until:'clock',clock:'01:00',ticket:42});
  const start=new Date(2026,10,14,21,30);
  assert.equal(live.payload([row],start)[0].stopAt,+new Date(2026,10,15,1,0));
  live.draft(row).until='duration';live.draft(row).minutes=0;
  assert.throws(()=>live.payload([row]),/分钟/);
  const event={liveID:'23',livePlatform:'抖音'};
  live.update({...event,id:'old',phase:'done'});
  live.update({...event,id:'new',phase:'starting'});
  live.update({...event,id:'old',phase:'failed'});
  live.resetCatalog();
  assert.equal(live.canPick(row),false);
  assert.equal(live.draft(row).ticket,0);
  assert.equal(live.selected.size,0);
});

test('保留抖音移动分享的场次号，去掉多余的跳转参数',()=>{
  const r=parse('分享直播 https://webcast.amemv.com/douyin/webcast/reflow/7234567890123456789?share=123 https://webcast.amemv.com/webcast/reflow/7234567890123456789/');
  assert.deepEqual(r.urls,['https://webcast.amemv.com/douyin/webcast/reflow/7234567890123456789']);
  assert.ok(r.hasLive);
  assert.ok(parse('https://webcast.amemv.com/douyin/webcast/reflow/0').error);
});
