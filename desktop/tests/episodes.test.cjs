'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const {parse,Catalog}=require('../web/model.js');
const base='https://www.bilibili.com/video/';
const bv='BV1GJ411x7h7';
test('a keyword in the common title can still narrow to named parts',()=>{
  const c=new Catalog('parts');
  c.collection={kind:'parts',title:'摄影与构图'};
  c.items=['构图','镜头','构图练习'].map((label,i)=>({link:i+1,episode:String(i+1),title:'摄影与构图 P'+(i+1)+' '+label}));
  assert.deepEqual(c.filter('构图').map(item=>item.link),[1,3]);
  assert.equal(c.filter('摄影与构图').length,3);
});
test('only complete known works get a checkmark and active downloads take precedence',()=>{
  const {coverLabel}=require('../web/model.js');
  assert.equal(coverLabel({total:12}),null);
  assert.equal(coverLabel({count:8,total:12}).label,'已下载 8/12');
  assert.equal(coverLabel({count:8}).label,'已下载 8');
  assert.equal(coverLabel({count:8}).complete,false);
  assert.equal(coverLabel({count:12,total:12}).complete,true);
  assert.equal(coverLabel({count:12,total:12,active:'downloading'}).label,'下载中');
  assert.equal(coverLabel({count:12,total:12,pending:1}).complete,false);
  assert.equal(coverLabel({pending:2}).label,'待核实');
});
test('mixed work IDs keep part numbers, case and input order',()=>{
  const result=parse('分享：'+bv+'，av42\nhttps://m.bilibili.com/video/'+bv+'/?p=2&spm_id_from=abc '+bv+'?p=3\n'+
    'https://bilibili.com/video/av42?from=search\n'+bv+'?p=2\nhttps://host.test/av42\nAV42');
  assert.deepEqual(result.urls,[base+bv,base+'av42',base+bv+'?p=2',base+bv+'?p=3','https://host.test/av42']);
  assert.equal(result.duplicates,3);
  assert.equal(result.hasBili,true);
  assert.equal(result.warning,'');
  assert.deepEqual(parse('bv1GJ411x7h7，'+bv.toLowerCase()).urls,[base+bv,base+bv.toLowerCase().replace('bv','BV')]);
});
test('bad IDs report physical lines without dropping neighboring links or leaking query text',()=>{
  const r=parse('\n BV123\r\nav0 '+bv+'\n\n'+base+'av10?p=-3&token=PRIVATE\nav22\nBVaa-bb\n'+base+'av8?p=1&p=2');
  assert.deepEqual(r.urls,[base+bv,base+'av22']);
  assert.deepEqual(r.invalidLines,[2,3,5,7,8]);
  assert.match(r.warning,/第 2、3、5、7、8 行/);
  assert.doesNotMatch(r.warning,/PRIVATE/);
  assert.match(parse('\n\nBV!!').error,/第 3 行/);
  assert.ok(parse('av000').error);
  assert.ok(parse(base+'BV123').error);
  assert.equal(parse(base+'BV123').hasBili,false);
  assert.equal(parse('available movies https://t.test/?v=av0').warning,'');
  assert.equal(parse('1.2 复制打开抖音 https://v.douyin.com/AB45/').hasDouyin,true);
  assert.equal(parse(Array.from({length:51},(_,i)=>'av'+(i+1)).join('\n')).urls,undefined);
});
test('shift range uses a visible checked anchor and skips hidden or restricted rows in either direction',()=>{
  const c=new Catalog('x');
  c.items=Array.from({length:8},(_,i)=>({link:i+1,status:['pending','resolved','protected','preview','pending','resolved','resolved','resolved'][i]}));
  const visible=c.items.filter(row=>row.link!==5);
  const selected=()=>[...c.selected].sort();
  c.pickRange(visible,7,true,false);
  c.pickRange(visible,2,true,true);
  assert.deepEqual(selected(),[2,6,7]);
  c.pickRange(visible,1,true,true);
  assert.deepEqual(selected(),[1,2,6,7]);
  c.pickRange(visible,7,false,false);
  c.pickRange(visible,8,true,true);
  assert.deepEqual(selected(),[1,2,6,8]);
  c.selected.clear();
  c.pickRange(visible,1,true,false);
  c.pickRange(visible,8,true,true);
  assert.deepEqual(selected(),[1,2,6,7,8]);
  c.selected.clear();
  c.pickRange(visible,1,true,false);
  c.pickRange(visible.slice(1),8,true,true);
  assert.deepEqual(selected(),[1,8]);
});
