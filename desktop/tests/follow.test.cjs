'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const {followBadge,followElapsed,followList}=require('../web/follow.js');

const online={mid:'123456',room:'11',start:17,state:'online',name:'星空观测站',rule:{}};
const booked={mid:'55',name:'松风画室',state:'offline',rule:{plan:'once'}};
const starred={...online,mid:'66',name:'ABC生活',rule:{star:true}};
const roster=[booked,online,starred];
test('follow cards filter the complete roster and pin stars without changing any plan',()=>{
  assert.deepEqual(followList(roster,'all',''),[starred,online,booked]);
  assert.deepEqual(followList(roster,'online',''),[starred,online]);
  assert.deepEqual(followList(roster,'plans',''),[booked]);
  assert.deepEqual(followList(roster,'online',' 1234 '),[online]);
  assert.deepEqual(followList(roster,'all','abc'),[starred]);
  assert.deepEqual(followList(roster,'all','画室'),[booked]);
  assert.deepEqual(roster,[booked,online,starred]);
});
test('follow labels distinguish a pending reservation, a locked session, an active task and an explicit stop',()=>{
  assert.equal(followBadge(booked),'已预约');
  const current={...online,rule:{plan:'once',bound:'11@17'}};
  assert.equal(followBadge(current,{phase:'recording'}),'预约录制中');
  assert.equal(followBadge({...current,rule:{plan:'always'}},{phase:'recording'}),'自动录制中');
  assert.equal(followBadge({...current,rule:{plan:'always',stopped:'11@17'}}),'本场已停止');
  assert.equal(followBadge(online,{phase:'saving'}),'保存中');
  assert.equal(followBadge(online,{phase:'recording'}),'录制中');
  assert.equal(followBadge({...online,message:'本场没有符合设置的可用画质，已跳过。'}),'无匹配画质，已跳过');
});
test('successful booking warning uses a rolling 24-hour interval, including after restart',()=>{
  const {followReminderDue}=require('../web/follow.js');
  assert.equal(typeof followReminderDue,'function','missing booking warning decision');
  const now=1700000000000;
  assert.equal(followReminderDue(false,null,now),true);
  assert.equal(followReminderDue(false,String(now),now+86400000-1),false);
  assert.equal(followReminderDue(false,String(now),now+86400000),true);
  assert.equal(followReminderDue(true,null,now),false);
  assert.equal(followReminderDue(true,String(now),now+86400001),false);
  assert.equal(followReminderDue(false,'bad',now),true);
  assert.equal(followReminderDue(false,String(now+300000),now),true);
});
test('live elapsed time starts at broadcast start, clamps clock skew and can exceed one day',()=>{
  assert.equal(followElapsed(100,100+27*3600+14*60+8),'27:14:08');
  assert.equal(followElapsed(100,38),'00:00:00');
});

test('confirmation previews and submits only temporary overrides for the reviewed broadcasts',()=>{
  const {followBatchRequest,followPreview}=require('../web/follow.js');
  const settings={priority:[{id:'250',enabled:false},{id:'150',enabled:true}],segment:300,folder:'D:/全局'};
  const first={...online,rule:{quality:'250',segment:60,folder:'D:/单独'}};
  const second={...online,mid:'888',room:'77',start:78};
  const overrides={quality:'',segment:900,folder:''};
  assert.equal(typeof followPreview,'function');
  assert.deepEqual(followPreview(first,settings,overrides,'D:/默认'),{quality:'250',segment:900,folder:'D:/单独'});
  assert.deepEqual(followPreview(second,settings,overrides,'D:/默认'),{quality:'150',segment:900,folder:'D:/全局'});
  assert.equal(followPreview(first,settings,{quality:'80'},'').quality,'80');
  assert.equal(followPreview(second,{...settings,priority:[]},overrides,'').quality,'');
  const payload=followBatchRequest([first,second],{...overrides,folder:'D:/临时',ticket:5});
  assert.deepEqual(payload.records,['123456','888']);
  assert.deepEqual(payload.followSessions,{'123456':'11@17','888':'77@78'});
  assert.deepEqual(payload.followEdit,{quality:'',segment:900,ticket:5});
  assert.ok(!JSON.stringify(payload).includes('D:/'));
  assert.equal(first.rule.segment,60);
  assert.equal(settings.segment,300);
});
