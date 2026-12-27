'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const {Catalog,preferences}=require('../web/model.js');
const {SearchSession}=require('../web/search.js');
const {LiveSelection}=require('../web/live.js');

test('已保存的记录仅核验所选作品，自动解析全部和默认预选均不生效',()=>{
  const c=new Catalog('review');
  c.update({id:c.id,phase:'searching',searchID:'batch-b',restored:true,items:[
    {link:1,title:'原始分集',status:'pending',preselected:true},
    {link:2,title:'已失效',status:'protected'},
    {link:3,title:'直播',status:'live',liveID:'5',liveState:'changed'},
    {link:4,title:'目标分集',status:'pending'}
  ]});
  c.update({id:c.id,phase:'results'});
  const prefs=preferences({autoResolve:true,resolveScope:'all'});
  assert.equal(c.searchID,'batch-b');
  assert.equal(c.restored,true);
  assert.equal(c.selected.size,0);
  assert.equal(c.autoResolution(prefs),null);
  c.setVisible(c.items.slice(1),true);
  assert.deepEqual([...c.selected],[4]);
  assert.equal(c.autoResolution(prefs),null);
  assert.equal(c.submission(prefs),null);
  assert.equal(c.submission(prefs,{action:'plan'}),null);
  assert.deepEqual(c.downloadResolution(prefs).selected,[4]);
  c.update({id:c.id,phase:'resolving'});
  c.update({id:c.id,phase:'resolved',items:[{link:4,title:'目标分集',status:'error'}]});
  assert.equal(c.submission(prefs),null);
  assert.deepEqual(c.downloadResolution(prefs).selected,[4]);
  c.update({id:c.id,phase:'resolving'});
  c.update({id:c.id,phase:'resolved',items:[{link:4,title:'目标分集',status:'resolved'}]});
  assert.equal(c.downloadResolution(prefs),null);
  assert.deepEqual(c.submission(prefs).request.selected,[4]);
  c.setVisible([c.items[0]],true);
  assert.deepEqual(c.downloadResolution(prefs).selected,[1]);
  assert.equal(c.submission(prefs),null);
});

test('新检索保持原有自动解析和预选规则，重开记录不受偏好及停止解析影响',()=>{
  const c=new Catalog('fresh');
  const prefs=preferences({autoResolve:true,resolveScope:'all'});
  c.update({id:c.id,phase:'results',searchID:'batch-a',items:[
    {link:1,title:'一',status:'pending',preselected:true},
    {link:2,title:'二',status:'pending'}
  ]});
  assert.deepEqual([...c.selected],[1]);
  assert.deepEqual(c.autoResolution(prefs).selected,[1,2]);
  assert.equal(c.downloadResolution(prefs),null);
  const old=new Catalog('restored');
  old.update({id:old.id,phase:'results',restored:true,items:c.items.map(item=>({...item}))});
  old.setVisible([old.items[0]],true);
  old.resolution(prefs);
  old.update({id:old.id,phase:'resolving'});
  old.stopAutomatic();
  old.update({id:old.id,phase:'results'});
  old.resetAutomatic();
  assert.equal(old.autoResolution(prefs),null);
  assert.deepEqual(old.downloadResolution(prefs).selected,[1]);
});

test('历史临时地址和直播为只读摘要，不会因当前直播间重新上线而变为可录制',()=>{
  const c=new Catalog('old');
  const live={link:2,source:'测试',liveID:'22',status:'live',liveState:'online',readOnly:true};
  c.update({id:c.id,restored:true,phase:'results',items:[
    {link:1,status:'protected',readOnly:true},live,{link:3,status:'protected'}
  ]});
  c.setVisible(c.items,true);
  assert.equal(c.selected.size,0);
  assert.equal(c.biliSummary().protectedCount,1);
  assert.equal(new LiveSelection().canPick(live),false);
});

test('抖音重试目标绑定本批真实作品，不误用其他链接或历史记录',()=>{
  const c=new Catalog('fresh');
  c.urls=['https://www.douyin.com/video/11','https://v.douyin.com/abc/'];
  const result={phase:'results',retryDouyin:{id:'22',kind:'note'}};
  c.update({id:c.id,...result});
  assert.deepEqual(c.retryDouyin,{id:'22',kind:'note'});
  const old=new Catalog('old');
  old.update({id:old.id,...result,restored:true});
  assert.equal(old.retryDouyin,undefined);
  const unknown=new Catalog('unknown');
  unknown.urls=c.urls;
  unknown.update({id:unknown.id,phase:'results'});
  assert.equal(unknown.retryDouyin,undefined);
});

test('列表翻页、旧会话回执、错误批号和过期解析帧不能覆盖新批次',()=>{
  const q=new SearchSession();
  const first=q.request('searchList',{page:1}), second=q.request('searchList',{page:2});
  const list={reply:'searchList',phase:'ok',searchTotal:21,searchLimit:50};
  q.receive({...list,...second,searchRows:[{id:'B'}],searchPage:2});
  assert.equal(q.receive({...list,...first,searchRows:[{id:'A'}],searchPage:1}),null);
  assert.equal(q.page,2);
  assert.equal(q.rows[0].id,'B');
  const open=q.request('searchOpen',{id:'B'});
  assert.equal(q.receive({...open,id:'A',reply:'searchOpen',phase:'ok'}),null);
  assert.equal(q.accepts({id:'catalog',phase:'results',searchID:'B'}),false);
  q.receive({...open,reply:'searchOpen',phase:'ok'});
  assert.equal(q.accepts({id:'catalog',phase:'searching',searchID:'B'}),true);
  assert.equal(q.accepts({id:'catalog',phase:'resolved',searchID:'B'}),false);
  assert.equal(q.accepts({id:'catalog',phase:'results',searchID:'A'}),false);
  const current={id:'current',searchID:'B'};
  assert.equal(q.accepts({id:'current',phase:'results',searchID:'A'},current),false);
  assert.equal(q.accepts({id:'current',phase:'resolved',searchID:'B'},current),true);
  assert.equal(q.accepts({id:'current',phase:'resolved'},current),false);
  q.reset();
  assert.equal(q.accepts({id:'legacy',phase:'results'},current),false);
  const third=q.request('searchList',{page:1});
  assert.notEqual(first.ticket,third.ticket);
  assert.equal(q.receive({...list,...first}),null);
  assert.equal(q.loaded,false);
});

// Run the real request handlers with a small bridge and focus surface. The
// desktop integration tests exercise row rendering, layout and disk writes.
function fixture() {
  const nodes=new Map(), sent=[], dialogs=[], pages=[];
  function element() {
    return {hidden:false,dataset:{},children:[],validity:{valid:true},classList:{toggle(){}},
      setAttribute(key,value){this[key]=value;},removeAttribute(key){delete this[key];},
      get valueAsNumber(){return Number(this.value);},
      append(...children){for (const child of children) this.insertBefore(child,null);},
      insertBefore(child,ref){
        child.remove();
        child.parentNode=this;
        this.children.splice(ref?this.children.indexOf(ref):this.children.length,0,child);
      },
      remove(){
        if (!this.parentNode) return;
        this.parentNode.children.splice(this.parentNode.children.indexOf(this),1);
        this.parentNode=null;
      },
      querySelectorAll(){return this.children.flatMap(c=>c.dataset.searchAction==='open'?[c]:c.querySelectorAll());},
      closest(){return this;},scrollIntoView(){},focus(){env.document.activeElement=this;}};
  }
  function $(id) {
    if (!nodes.has(id)) {const node=element();node.hidden=true;nodes.set(id,node);}
    return nodes.get(id);
  }
  const model={view:'compose',pending:''};
  const post=(action,data)=>sent.push({action,...data});
  const env={$,model,post,TextEncoder,prefs:preferences(),space:{suspend(){this.visible=false;},resume(){this.visible=true;}},
    dyTabs:{},liveUI:{leave(){}},localDownloads:{leave(){}},editing:()=>model.view==='compose',preview(){},
    document:{querySelector:()=>null,createElement:element},text:(id,s)=>$(id).textContent=s,show:(id,b)=>$(id).hidden=!b,
    lockControls(){},closeMenu(){},rememberScroll(){},showBatchIndex(){},refreshResults(){},updateManagerBack(){},
    navigate(view){
      if (view==='transfers' && model.view!=='transfers') model.managerBack=ui.managerTarget();
      if (view!=='transfers') ui.leave();
      pages.push(view);model.view=view;
    },
    note:s=>dialogs.push({message:s}),ask:(type,title,message,accept,callback)=>dialogs.push({type,message,callback}),
    run:(action,data)=>{model.pending=action;post(action,data);}};
  const ui=vm.runInNewContext(fs.readFileSync(require.resolve('../web/search.js'),'utf8')+'\ninitSearches()',env);
  function reply(req,data={}) {
    ui.receive({reply:req.action,ticket:req.ticket,id:req.id,phase:'ok',...data});
  }
  function add(id,job={phase:'searching'},context={}) {
    ui.add({urls:['https://example.invalid/'+id]},context);
    reply(sent.at(-1),{id,phase:'accepted',searchJobs:[{id,...job}]});
  }
  function click(id,action,index=0) {
    const target=$(id).children[index].children[1].children.find(b=>b.dataset.searchAction===action);
    assert.ok(target);
    $('searchList').onclick({target});
  }
  return {ui,add,reply,click,sent,env,model,dialogs,pages,$};
}

test('首页查看刚完成的检索取本次原始结果，记录页始终独立打开已保存摘要',()=>{
  for (const home of [true,false]) {
    const {ui,add,reply,click,sent,model,$}=fixture();
    add('A');
    ui.back();
    ui.receive({phase:'saved',count:1,id:'A'});
    reply(sent.at(-1),{searchRows:[{id:'A',status:'complete',title:'已存作品',count:1}],searchTotal:1});
    if (home) $('searchResume').onclick();
    else {ui.enter();click('searchRows','open');}
    const open=sent.at(-1);
    assert.equal(open.id,'A');
    assert.equal(open.fresh,home);
    reply(open);
    const frame={searchID:'A',id:'instance',restored:!home,phase:'results',items:[{link:1,preselected:true}]};
    const c=model.catalog=new Catalog(frame.id);
    ui.attach(c,frame);
    c.update(frame);
    assert.equal(c.selected.has(1),home);
    model.pending='';
    model.view='results';
    ui.back();
    assert.equal(model.view,home?'compose':'transfers');
    if (!home) assert.equal(model.managerBack,'compose');
  }
});

test('下一批运行时，首页仍可单独查看上一批刚完成的原始结果',()=>{
  const {ui,add,sent,$}=fixture();
  add('A');
  ui.back();
  ui.receive({phase:'saved',count:1,id:'A',searchJobs:[{id:'B',phase:'searching'}]});
  assert.equal($('searchLatest').hidden,false);
  $('searchLatest').onclick();
  assert.equal(sent.at(-1).id,'A');
  assert.equal(sent.at(-1).fresh,true);
});

test('只允许同一份未编辑的原始首页输入在下载后清空，即使后来又输入相同内容也保留',()=>{
  const c=new Catalog('current');
  c.initialText='same';c.draftRevision=4;
  assert.equal(c.ownsDraft('same',4),true);
  assert.equal(c.ownsDraft('different',4),false);
  assert.equal(c.ownsDraft('same',5),false);
  c.restored=true;
  assert.equal(c.ownsDraft('same',4),false);
});

test('已编辑 A 后新检索 B 正常排队，只有手动查看并确认才替换 A',()=>{
  const {ui,add,sent,$,model,dialogs}=fixture();
  const c=model.catalog=new Catalog('workA');
  c.edited=true;
  c.selected.add(4);
  add('B');
  ui.receive({id:'B',phase:'saved',count:2});
  assert.equal(dialogs.length,0);
  assert.equal(sent.some(m=>m.action==='searchOpen'),false);
  $('stopSearch').onclick();
  assert.equal(dialogs.at(-1).type,'searchReplace');
  assert.equal(model.catalog,c);
  assert.equal(c.selected.has(4),true);
  dialogs.at(-1).callback();
  assert.equal(sent.at(-1).action,'searchOpen');
  assert.equal(sent.at(-1).id,'B');
  assert.equal(sent.at(-1).confirmed,true);
});

test('空间检索经下载管理返回进度后，仍回到空间作品列表',()=>{
  const {ui,reply,sent,model,env}=fixture();
  env.space.visible=true;
  ui.add({urls:['https://example.invalid/work'],fromSpace:true});
  reply(sent.at(-1),{id:'A',phase:'accepted',searchJobs:[{id:'A',phase:'searching'}]});
  assert.equal(env.space.visible,false);
  ui.enter();
  assert.equal(model.managerBack,'search');
  env.navigate(model.managerBack);
  assert.equal(ui.backTarget(),'space');
  ui.back();
  assert.equal(env.space.visible,true);
  assert.equal(sent.some(m=>m.action==='searchStop'),false);
});

test('记录页后台进度更新保留同一行和按钮，撤销队列不会把返回指向已撤销批次',()=>{
  const {ui,add,click,reply,sent,model,$}=fixture();
  add('B',{phase:'queued'});
  ui.enter();
  const button=$('searchJobs').children[0].children[1].children[0];
  reply(sent.at(-1),{searchJobs:[{id:'B',phase:'queued'}]});
  assert.equal($('searchJobs').children[0].children[1].children[0],button);
  click('searchJobs','cancel');
  reply(sent.at(-1));
  ui.receive({id:'B',phase:'cancelled'});
  assert.equal(model.managerBack,'compose');
  assert.equal(model.view,'transfers');
  assert.equal($('searchJobs').children.length,0);
});

test('确认退出后因写入失败而返回，撤销的等待批次不再悬停在进度页',()=>{
  const q=new SearchSession();
  const a={id:'A',phase:'searching'}, b={id:'B',phase:'queued'};
  for(const job of [a,b]) {
    const add=q.request('searchAdd',{}, {initialText:job.id});
    q.receive({...add,reply:'searchAdd',id:job.id,phase:'accepted',searchJobs:job===a?[a]:[a,b]});
  }
  q.progress={id:b.id,back:'compose'};
  q.receive({phase:'resumed',searchJobs:[a,b]});
  assert.equal(q.progress.done,undefined);
  assert.equal(q.contexts.size,2);
  const failed={...a,phase:'failed'};
  q.receive({phase:'failed',id:a.id,searchFrozen:true,searchJobs:[failed]});
  q.receive({phase:'resumed',searchJobs:[failed]});
  assert.equal(q.progress.done?.phase,'cancelled');
  assert.equal(q.progress.done?.id,b.id);
  assert.deepEqual([...q.contexts.keys()],[a.id]);
  assert.equal(q.busy,true);
  assert.equal(q.frozen,false);
});

test('退出询问期间自然保存的记录，取消退出后原来的按钮立即可用',()=>{
  const {ui,add,reply,sent,$}=fixture();
  add('A');
  ui.enter();
  reply(sent.at(-1),{searchJobs:[{id:'A',phase:'searching'}]});
  ui.receive({id:'A',phase:'saved',count:1,searchFrozen:true});
  reply(sent.at(-1),{searchFrozen:true,searchRows:[{id:'A',status:'complete',count:1}],searchTotal:1});
  const actions=$('searchRows').children[0].children[1];
  const [open,forget]=actions.children;
  assert.ok(open.disabled && forget.disabled);
  ui.receive({phase:'resumed',searchJobs:[]});
  assert.equal(actions.children[0],open);
  assert.equal(open.disabled,false);
  assert.equal(forget.disabled,false);
});

test('停止无结果和明确放弃未保存结果分别提示',()=>{
  for (const [count,message] of [[0,'已停止检索，本批没有可保存的结果。'],[2,'已放弃保存这批结果。']]) {
    const {ui,add,$}=fixture();
    add('A');
    ui.enter();
    ui.receive({id:'A',phase:'cancelled',searchStatus:'stopped',count});
    assert.equal($('searchFeedback').textContent,message);
  }
});

test('调低上限后不再提供已被自动清理的旧批次进度入口',()=>{
  const {ui,add,reply,sent,model,$}=fixture();
  add('A');
  ui.enter();
  ui.receive({id:'A',phase:'saved'});
  reply(sent.at(-1),{searchRows:[{id:'A',status:'complete'}],searchTotal:1,searchLimit:20});
  model.side=true;
  ui.loadSettings();
  const input=$('searchLimit');
  input.value='1';input.oninput();
  $('applySearchLimit').onclick();
  reply(sent.at(-1),{searchRows:[{id:'B',status:'complete'}],searchTotal:1,searchLimit:1});
  assert.equal(model.managerBack,'compose');
  assert.equal($('searchResume').hidden,true);
});

test('删除当前记录提示同步关闭，收到对应关闭消息后仍能查看其他检索的进度',()=>{
  const {ui,add,reply,sent,model,click,dialogs,$}=fixture();
  add('A');
  ui.back();
  const jobs=[{id:'B',phase:'searching'}];
  ui.receive({id:'A',phase:'saved',searchJobs:jobs});
  reply(sent.at(-1),{searchRows:[{id:'A',title:'旧记录'}],searchTotal:1,searchJobs:jobs});
  const c=model.catalog=new Catalog('front');
  c.searchID='A';c.edited=true;c.selected.add(1);
  ui.enter();
  click('searchRows','forget');
  assert.equal(dialogs.at(-1).type,'searchForget');
  assert.match(dialogs.at(-1).message,/同时关闭结果并清空选集/);
  assert.equal(sent.some(m=>m.action==='searchForget'),false);
  dialogs.at(-1).callback();
  const request=sent.at(-1);
  assert.equal(request.id,'A');
  assert.equal(request.confirmed,true);
  assert.equal(ui.accepts({id:'old',searchID:'A',phase:'closed'}),false);
  assert.equal(ui.accepts({id:'front',searchID:'A',phase:'closed'}),true);
  ui.closed(c);
  model.catalog=null;
  reply(request,{searchRemoved:['A'],searchJobs:jobs});
  reply(sent.at(-1),{searchTotal:0,searchJobs:jobs});
  assert.equal($('searchCurrent').hidden,true);
  assert.equal($('currentSearch').hidden,true);
  assert.equal($('searchActivity').hidden,false);
  assert.equal($('searchJobs').children[0].dataset.id,'B');
  assert.equal($('searchRows').children.length,0);
  assert.equal($('searchLatest').hidden,true);
});

test('首页关闭当前列表只发出该次打开的关闭请求，不删记录也不显示替代条',()=>{
  const {ui,reply,sent,model,$}=fixture();
  ui.reset(true);
  reply(sent.at(-1),{searchRows:[{id:'A'}],searchTotal:1});
  const c=model.catalog=new Catalog('front');
  c.searchID='A';
  c.phase='resolving';
  ui.paint();
  assert.equal($('currentSearch').hidden,false);
  $('closeResults').onclick();
  assert.deepEqual(sent.at(-1),{action:'edit',id:'front'});
  ui.closed(c);
  model.catalog=null;
  model.pending='';
  ui.paint();
  assert.equal($('searchNotice').hidden,true);
  assert.equal(ui.available,true);
  assert.equal(sent.some(req=>req.action==='searchForget'),false);
});

test('后台 A 完成、失败或需要授权都不会抢 B 的页面、解锁 B 的提交或弹窗',()=>{
  for (const phase of ['saved','failed','empty','cancelled']) {
    const {ui,add,sent,model,pages,dialogs}=fixture();
    add('A');
    ui.back();
    const b=new Catalog('B');
    b.selected.add(2);
    Object.assign(model,{view:'results',catalog:b,pending:'startSelected'});
    ui.receive({id:'A',phase,warning:'抖音网页',needDouyin:true,
      searchJobs:phase==='failed'?[{id:'A',phase,count:2}]:[]});
    assert.equal(model.catalog,b);
    assert.equal(model.pending,'startSelected');
    assert.equal(b.selected.has(2),true);
    assert.equal(model.view,'results');
    assert.equal(ui.busy,phase==='failed');
    assert.deepEqual(pages,['search','compose']);
    assert.equal(dialogs.length,0);
    assert.equal(sent.some(m=>m.action==='searchOpen'),false);
  }
});

test('超出宿主 UTF-8 上限时保留草稿，不提交或锁住界面',()=>{
  const {ui,sent,model,dialogs}=fixture();
  ui.add({urls:['https://example.invalid/'+'测'.repeat(180000)]});
  assert.equal(sent.length,0);
  assert.equal(model.pending,'');
  assert.match(dialogs[0].message,/过长/);
});

test('宿主拒绝时只释放对应票据，保留正在运行的队列和冻结状态',()=>{
  const q=new SearchSession();
  const job={id:'running',phase:'searching',completed:4};
  q.receive({searchFrozen:true,searchBusy:true,searchJobs:[job]});
  const {ticket}=q.request('searchAdd');
  const error={local:true,phase:'error',reply:'searchAdd',ticket};
  assert.equal(q.receive({...error,ticket:ticket+1}),null);
  assert.equal(q.pending('searchAdd'),true);
  assert.equal(q.receive(error).action,'searchAdd');
  assert.equal(q.pending('searchAdd'),false);
  assert.equal(q.frozen,true);
  assert.equal(q.busy,true);
  assert.deepEqual(q.jobs,[job]);
});

test('换账号后只重新核验了一项，其他作品的旧规格仍需按需复核',()=>{
  const c=new Catalog('saved'), prefs=preferences();
  c.update({id:c.id,phase:'results',restored:true,items:[{link:1,status:'resolved'},{link:2,status:'resolved'}]});
  c.accountChanged();
  c.setVisible([c.items[0]],true);
  assert.deepEqual(c.downloadResolution(prefs).selected,[1]);
  c.update({id:c.id,phase:'resolving'});
  c.update({id:c.id,phase:'resolved',items:[{link:1,status:'resolved'}]});
  assert.equal(c.needsVerification(),false);
  c.setVisible(c.items,true);
  assert.equal(c.needsVerification(),true);
  assert.equal(c.submission(prefs),null);
  assert.deepEqual(c.downloadResolution(prefs).selected,[2]);
});

test('只有正在看的批次可自动打开，历史重下草稿与短链按批次隔离',()=>{
  const {ui,add,reply,sent}=fixture();
  const replay={mode:'audio',reuseSpec:true};
  add('A');
  ui.back();
  add('B',{phase:'queued'},{replay});
  ui.receive({phase:'saved',id:'A',searchJobs:[{id:'B',phase:'searching'}]});
  assert.equal(sent.some(m=>m.action==='searchOpen'),false);
  ui.receive({phase:'saved',id:'B'});
  const open=sent.at(-1);
  assert.equal(open.action,'searchOpen');
  assert.equal(open.id,'B');
  assert.equal(open.fresh,true);
  reply(open);
  const c=new Catalog('new');
  ui.attach(c,{searchID:'B'});
  assert.equal(c.replay,replay);
  assert.equal(c.urls[0],'https://example.invalid/B');
});

test('设置页、登录、网页、其他弹窗、隐藏窗口和手动改过的选择都阻止自动切换',()=>{
  for (const hide of [
    env=>env.model.side=true,env=>env.model.login={},env=>env.dyTabs.active=true,env=>env.space.visible=true,
    env=>env.document.hidden=true,env=>env.document.querySelector=()=>({}),env=>env.model.catalog={edited:true}
  ]) {
    const {ui,add,env,sent,dialogs}=fixture();
    add('A');
    hide(env);
    ui.receive({id:'A',phase:'saved'});
    assert.equal(sent.some(m=>m.action==='searchOpen'),false);
    assert.equal(dialogs.length,0);
  }
});

test('停止运行中与撤销排队按批次和动作分别发送，保存失败后可重试',()=>{
  for (const [phase,mode] of [['queued','cancel'],['searching','stop']]) {
    const {ui,add,sent,$,reply}=fixture();
    add('A',{phase});
    $('stopSearch').onclick();
    const stop=sent.at(-1);
    assert.equal(stop.action,'searchStop');
    assert.equal(stop.id,'A');
    assert.equal(stop.mode,mode);
    reply(stop);
    if (mode==='cancel') continue;
    ui.receive({id:'A',phase:'failed',searchJobs:[{id:'A',phase:'failed',count:2}]});
    assert.equal($('stopSearch').textContent,'重试保存');
    $('stopSearch').onclick();
    assert.equal(sent.at(-1).action,'searchRetry');
    assert.equal(sent.at(-1).id,'A');
    reply(sent.at(-1),{searchJobs:[{id:'A',phase:'saving'}]});
    assert.equal($('stopSearch').disabled,true);
  }
});

test('上限输入不触发清理，确认只针对显示的数量和版本，后台刷新保留未应用输入',()=>{
  const {ui,model,reply,sent,dialogs,$}=fixture();
  ui.reset(true);
  reply(sent.at(-1),{searchTotal:15,searchLimit:20});
  model.side=true;
  $('generalOptions').hidden=false;
  ui.loadSettings();
  const input=$('searchLimit');
  input.value='8';input.oninput();
  assert.equal(sent.some(m=>m.action==='searchLimit'),false);
  ui.receive({id:'A',phase:'saved'});
  reply(sent.at(-1),{searchTotal:16,searchLimit:20});
  assert.equal(input.value,'8');
  $('applySearchLimit').onclick();
  assert.equal(sent.at(-1).confirmed,false);
  reply(sent.at(-1),{phase:'confirm',searchRemove:8,revision:'original'});
  assert.match(dialogs.at(-1).message,/8 批/);
  dialogs.at(-1).callback();
  assert.equal(sent.at(-1).confirmed,true);
  assert.equal(sent.at(-1).revision,'original');
  reply(sent.at(-1),{phase:'confirm',searchRemove:9,revision:'newer'});
  assert.match(dialogs.at(-1).message,/9 批/);
  input.value='12';input.oninput();
  const count=sent.length;
  dialogs.at(-1).callback();
  assert.equal(sent.length,count);
});

test('检索选片保存期间保持写入保护，直到每条回复均已收到',()=>{
  const {ui,model,sent,reply}=fixture();
  const c=model.catalog=new Catalog('results');
  c.searchID='saved';
  c.selected.add(1);
  ui.saveSelection(c);
  const first=sent.at(-1);
  c.selected.clear();
  ui.saveSelection(c);
  const second=sent.at(-1);
  assert.equal(first.action,'searchPick');
  assert.equal(ui.busy,true);
  reply(first);
  assert.equal(ui.busy,true);
  reply(second);
  assert.equal(ui.busy,false);
});
