'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs'),path=require('node:path');
const d=require('../web/diagnostics.js');
const read=name=>fs.readFileSync(path.resolve(__dirname,name),'utf8');

test('Media types match native playback, picker and history',()=>{
  const engine=read('../../source/outputs.go').split('var mediaTypes')[1].split('func videoFile')[0];
  const expected=[...engine.matchAll(/"(\.[a-z0-9]+)":/g)].map(m=>m[1]).sort();
  const host=read('../host/HistoryFiles.cs');
  const play=host.split('MediaExtensions =')[1].split('};')[0];
  const filter=host.split('picker.Filter = "视频和音频|')[1].split('"')[0];
  assert.deepEqual([...play.matchAll(/"(\.[a-z0-9]+)"/g)].map(m=>m[1]).sort(),expected);
  assert.deepEqual(filter.split(';').map(name=>name.slice(1)).sort(),expected);
  assert.equal(expected.length,23);
});

test('Waiting causes and stale task changes have distinct labels',()=>{
  assert.equal(d.waitLabel('network'),'等待网络');
  assert.equal(d.waitLabel('share-offline'),'等待网络存储');
  assert.equal(d.waitLabel('output-offline'),'等待存储');
  assert.equal(d.waitLabel('output-busy'),'等待文件释放');
  assert.equal(d.waitLabel('temp-full'),'等待释放空间');
  assert.equal(d.category('progress-write'),'progress');
  assert.equal(d.category('denied'),'network');
  assert.equal(d.category('destination-changed'),'storage');
  assert.equal(d.category('unknown'),'');
});
test('Playback advice respects container, codecs and external subtitles',()=>{
  const file={type:'video',path:'E:\\目录\\name.mp4',codec:'AV1',audio:'AAC',danmaku:['ass'],danmakuExternal:true};
  const mp4=d.advice(file);
  assert.match(mp4,/AV1/);
  assert.match(mp4,/外置/);
  assert.match(mp4,/H.264/);
  assert.doesNotMatch(mp4,/name\.mp4/);
  const mkv=d.advice({...file,path:'a.mkv',codec:'H.265',danmakuExternal:false,saveMode:'embed',subtitles:['zh']});
  assert.match(mkv,/切换/);
  assert.match(mkv,/ASS/);
  assert.doesNotMatch(mkv,/外置弹幕/);
  assert.doesNotMatch(d.advice({type:'audio',audio:'FLAC',path:'a.flac'}),/画面|视频/);
});
test('Desktop registers every new resource and check ID',()=>{
  const h=read('../host/DesktopWindow.cs'), files=read('../client-files.ps1'), html=read('../web/index.html');
  for(const file of ['diagnostics.js','diagnostics.css']){
    assert.ok(h.includes('case "'+file+'"')&&files.includes("'"+file+"'")&&html.includes('"'+file+'"'));
  }
  const names=read('../host/DiagnosticBook.cs').split('string[] Keys = {')[1].split('};')[0];
  assert.deepEqual([...names.matchAll(/"(\w+)"/g)].map(m=>m[1]),d.groups.flatMap(g=>g[1].map(r=>r[0])));
});
