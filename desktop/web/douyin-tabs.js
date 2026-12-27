'use strict';

// Navigation is independent of the download model. Keep the existing app
// mounted under the web surface, including any draft, selection and scroll.
function initDouyinTabs() {
  const root=document.body, frame=$('dyFrame'), image=$('dyResumeImage'), flight=$('dyFlight');
  const page=$('dyPageTab'), home=$('dyHomeTab'), card=$('dyResume');
  const motion=matchMedia('(prefers-reduced-motion: reduce)');
  let exists=false, active=false, leaving=false, opening=false, covered=false;
  let timer, addTimer, animation, previewID=0;
  let returnHome=false, state={loading:true}, notice='';
  const top=()=>Math.ceil(frame.getBoundingClientRect().top*devicePixelRatio);
  const command=command=>post('douyinPage',{command,top:top()});
  const clock=n=>[...(n>=3600?[Math.floor(n/3600)]:[]),Math.floor(n%3600/60),n%60]
    .map(v=>String(v).padStart(2,'0')).join(':');
  const rect=el=>el.getBoundingClientRect();

  function controls() {
    const locked=state.loading||state.busy||opening||leaving;
    $('dyWebHome').disabled=!!(opening||leaving||model.pending);
    for(const id of ['dyWebAdd','dyWebLibrary','dyWebLive']) $(id).disabled=!!(locked||state.failed);
    if (!$('dyStop').hidden) $('dyWebLibrary').disabled=true;
    $('dyWebBack').disabled=!!(opening||leaving||state.busy||!state.back);
    $('dyWebReload').disabled=!!(opening||leaving||state.busy);
    $('dyCloseTab').disabled=leaving;
    $('dyWebBasket').disabled=opening||leaving||!!state.busy;
    home.disabled=leaving;
    const status=notice || (state.failed?'加载失败，请刷新网页':state.loading?'正在加载…':state.busy?'正在读取作品…':'');
    text('dyNotice',status);
    $('dyNotice').title=status;
    text('dyPlaceholder',covered?'网页已暂停':state.loading?'正在打开抖音网页…':state.failed?'页面加载失败':'抖音网页');
  }
  function notify(message) {
    clearTimeout(timer);
    notice=message;
    controls();
    if (message) timer=setTimeout(()=>{notice='';controls();},4400);
  }
  function basket(count,message,added) {
    text('dyWebCount',count);
    text('dyBasketShortcut',count);
    show('dyBasketShortcut',count>0);
    $('dyWebCount').classList.toggle('hasItems',!!count);
    for(const id of ['dyWebBasket','homeBasket']) $(id).setAttribute('aria-label','暂存篮，'+count+' 部作品');
    if (!active || !message) return;
    notify(message);
    clearAdded();
    if (added) {
      $('dyWebAdd').classList.add('added');
      button($('dyWebAdd'),'已加入','check');
      addTimer=setTimeout(clearAdded,1800);
    }
  }
  function clearAdded() {
    clearTimeout(addTimer);
    $('dyWebAdd').classList.remove('added');
    button($('dyWebAdd'),'加入暂存篮','add');
  }
  function setActive(value) {
    active=value;
    if (active) $('dyTabs').append($('dyReadStatus'));
    else $('statusBar').querySelector('.signature').before($('dyReadStatus'));
    root.classList.toggle('dyActive',active);
    show('dyBrowser',active);
    show('dyCloseTab',exists);
    show('dyParked',exists&&!active);
    show('dyResume',exists&&!active);
    (active?page:home).setAttribute('aria-current','page');
    (active?home:page).removeAttribute('aria-current');
    home.querySelector('span').textContent=active&&model.side?'设置':active&&model.view==='results'?'检索结果':active&&model.view==='search'?'检索进度':'首页';
    clearAdded();
    notify('');
    if (!active && editing()) fitLinks();
  }
  function stopMotion() {
    if (animation) animation.cancel();
    animation=null;
    flight.hidden=true;
    flight.removeAttribute('src');
  }
  function animate(from,to,expand,done) {
    stopMotion();
    if (!from?.width || !to.width || image.hidden || motion.matches || document.hidden) {done();return;}
    flight.src=image.src;
    flight.hidden=false;
    const large=expand?to:from, small=expand?from:to;
    Object.assign(flight.style,{left:large.x+'px',top:large.y+'px',width:large.width+'px',height:large.height+'px'});
    const full={transform:'none',borderRadius:'0px'};
    const thumb={transform:'translate('+(small.x-large.x)+'px,'+(small.y-large.y)+'px) scale('+
      small.width/large.width+','+small.height/large.height+')',borderRadius:'42px'};
    animation=flight.animate(expand?[thumb,full]:[full,thumb],{duration:340,easing:'cubic-bezier(.2,.8,.25,1)',fill:'both'});
    animation.onfinish=()=>{stopMotion();done();};
  }
  function syncDialogs() {
    const next=active && !!document.querySelector('dialog[open]');
    if(next===covered)return;
    covered=next;
    if(active&&!opening&&!leaving) command(next?'cover':'uncover');
    controls();
  }
  const dialogs=new MutationObserver(syncDialogs);
  document.querySelectorAll('dialog').forEach(d=>dialogs.observe(d,{attributes:true,attributeFilter:['open']}));
  new ResizeObserver(()=>{
    if(active&&!opening) command('layout');
  }).observe(frame);

  function open({id='',retry=false,kind='video',resume=false}={}) {
    if (active || leaving || model.pending || !prefs.douyinAccess) return;
    const from=exists && !id && !retry ? rect($('dyThumb')) : null;
    closeMenu();
    note();
    opening=exists=true;
    setActive(true);
    if (document.activeElement?.matches(':focus-visible') && document.activeElement.matches('button'))
      page.focus({preventScroll:true});
    animate(from,rect(frame),true,()=>{
      if(!active || !prefs.douyinAccess)return;
      opening=false;
      post('douyinOpen',{id,kind,retry,resume,top:top()});
      covered=false;
      syncDialogs();
      controls();
    });
  }
  function park() {
    if (!active || leaving) return;
    if (opening) {
      stopMotion();
      opening=covered=false;
      setActive(false);
      return;
    }
    leaving=true;
    controls();
    command('home');
  }
  function parked(s) {
    const from=rect(frame);
    leaving=opening=covered=false;
    if (!exists || !prefs.douyinAccess) return;
    const title=s.title|| (s.live?'抖音直播':s.video?'抖音作品':'抖音网页');
    text('dyResumeTitle',title);
    $('dyResumeTitle').title=title;
    const info=s.live?'返回当前直播间':s.video?'抖音　已看到 '+clock(s.at)+(s.duration?' / '+clock(s.duration):''):'抖音　保留上次浏览位置';
    text('dyResumeTime',info);
    text('dyParked',s.video?'已暂停':'已保留');
    $('dyThumb').style.setProperty('--dy-progress',(s.duration?Math.min(100,s.at*100/s.duration):0)+'%');
    image.hidden=!s.preview;
    if (s.preview) image.src='douyin-preview.jpg?frame='+(++previewID);
    else image.removeAttribute('src');
    setActive(false);
    if (returnHome) {
      returnHome=false;
      if (model.side) side(false);
      if (model.view!=='compose' && !model.pending) navigate('compose');
    }
    if (editing() && !document.querySelector('dialog[open]'))
      animate(from,rect($('dyThumb')),false,()=>{});
  }
  function reset() {
    stopMotion();
    douyin.cancelRead();
    returnHome=exists=opening=leaving=covered=false;
    state={loading:true};
    image.hidden=true;
    image.removeAttribute('src');
    text('dyResumeTime','');text('dyResumeTitle','');$('dyResumeTitle').title='';
    setActive(false);
  }
  function receive(s) {
    if (s.status==='douyinPageClosed') {reset();return true;}
    if (s.status==='douyinParked') {parked(s);return true;}
    if (s.status==='douyinParkFailed') {
      if (!leaving) return true;
      leaving=returnHome=false;
      notify('返回首页失败，请重试或关闭抖音网页。');
      return true;
    }
    if (s.status==='douyinPageState') {
      if(!exists)return true;
      state=s;
      if(s.loading){clearAdded();notify('');}else controls();
      return true;
    }
    if (s.status==='douyinPageNotice') {
      if(active)notify(s.message);else note(s.message);
      return true;
    }
    return false;
  }
  home.onclick=park;
  $('dyWebHome').onclick=()=>{
    if (!active || opening || leaving || model.pending) return;
    returnHome=true;
    park();
  };
  page.onclick=()=>{if(!active&&!model.pending)withDouyinAccess(()=>open());};
  card.onclick=()=>open({resume:true});
  $('dyCloseTab').onclick=()=>{
    if (model.confirm || leaving || !exists) return;
    ask('closeDouyin','关闭抖音网页？','关闭会停止后台读取，清除列表结果、播放进度和浏览位置。首页输入和暂存篮会保留。',
      '关闭页面',()=>{stopMotion();post('douyinClose',{confirmed:true});reset();});
  };
  for(const [id,action] of Object.entries({dyWebBack:'back',dyWebReload:'reload',dyWebAdd:'add',dyWebLibrary:'library',dyWebLive:'live'})) {
    $(id).onclick=()=>{if(active&&!opening&&!leaving){notify('');command(action);}};
  }
  image.onerror=()=>{image.hidden=true;};
  return {open,park,reset,receive,basket,controls,readList:(action='library')=>command(action),stopList:()=>command('stopLibrary'),get active(){return active;},get exists(){return exists;}};
}
