'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const code=fs.readFileSync(require.resolve('../host/douyin-playback.js'),'utf8');

function page(path='/video/42',initial={}) {
  const listeners={};
  const events={addEventListener:(type,callback)=>listeners[type]=callback};
  const window={...events};
  class Media {
    constructor(left,top,width,height,paused=false) {
      Object.assign(this,{currentTime:65.35,duration:223,readyState:4,currentSrc:'blob:fixture',isConnected:true,paused,
        getBoundingClientRect:()=>({left,top,right:left+width,bottom:top+height,width,height})});
    }
    closest(){return null;}
    pause(){this.paused=true;}
    async play(){this.paused=false;listeners.play?.({target:this});}
  }
  const main=new Media(100,60,600,400), next=new Media(0,700,800,450), audio=new Media(0,0,0,0);
  next.currentTime=5;
  const document={...events,hidden:false,title:'山间日落 - 抖音',
    querySelectorAll(selector){
      if (selector==='video') return [next,main];
      if (selector==='video,audio') return [main,next,audio];
      return initial.dialog?[initial.dialog]:[];
    }};
  vm.runInNewContext(code,{window,self:window,top:initial.frame?{}:window,document,
    location:new URL(path,'https://www.douyin.com/'),innerWidth:800,innerHeight:550,
    HTMLMediaElement:Media,getComputedStyle:el=>({visibility:'visible',opacity:'1',display:'block',...el.css})});
  return {main,next,audio,document,listeners,switchView:window.__yqPlayback};
}

test('a parked tab silences all players, locks its time and resumes only the visible video',async()=>{
  const {main,next,audio,switchView,document,listeners}=page();
  const card=switchView('park');
  assert.equal(card.title,'山间日落');assert.equal(card.at,65);assert.equal(card.duration,223);
  assert.ok(main.paused&&next.paused&&audio.paused);
  document.hidden=true;
  listeners.pointerdown({isTrusted:true});
  main.currentTime=0;await main.play();
  assert.ok(main.paused);assert.equal(main.currentTime,65.35);
  document.hidden=false;
  switchView('hold');
  await main.play();assert.ok(main.paused);
  switchView('resume');
  assert.ok(!main.paused&&next.paused&&audio.paused);
  switchView('park');switchView('hold');
  listeners.pointerdown({isTrusted:true});await main.play();
  assert.ok(!main.paused);
});

test('never seek a replaced stream or a live room to the old player position',()=>{
  for(const path of ['/video/42','/follow/live/123','/root/live/123','https://live.douyin.com/123']){
    const {main,switchView}=page(path);
    const info=switchView('park');
    assert.equal(info.live,path!=='/video/42');
    if(!info.live)main.currentSrc='blob:another';
    main.currentTime=1.25;switchView('resume');
    assert.equal(main.currentTime,1.25);
  }
});

test('skip embedded frames and unrelated origins',()=>{
  assert.equal(page('/video/42',{frame:true}).switchView,undefined);
  assert.equal(page('https://example.invalid/').switchView,undefined);
});

test('an authentication overlay must not become the resume thumbnail',()=>{
  const {main,switchView}=page('/video/42',{dialog:{getClientRects:()=>[{}]}});
  const info=switchView('park');
  assert.ok(main.paused);
  assert.equal(info.preview,false);
});

test('a transparent preload is not the selected video',()=>{
  const {main,switchView}=page();
  main.css={opacity:'0'};
  assert.equal(switchView('park').video,false);
});
