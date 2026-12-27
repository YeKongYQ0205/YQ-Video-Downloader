'use strict';

const DiagnosticModel=(()=>{
  const groups=[
    ['系统与界面',[['system','Windows 与界面'],['profile','应用资料目录']]],
    ['引擎与工具',[['engine','下载引擎'],['downloader','下载工具'],['muxer','封装工具'],['probe','媒体探测工具']]],
    ['网络与来源',[['network','网络与来源']]],
    ['存储与进度',[['storage','保存位置与临时盘'],['progress','下载进度']]],
    ['媒体与播放',[['media','媒体与附件'],['player','播放器']]],
    ['性能与队列',[['queue','性能与队列']]]
  ];
  function waitLabel(code) {
    if (code==='output-busy') return '等待文件释放';
    if (code==='share-busy') return '等待存储检查';
    if (code==='share-offline') return '等待网络存储';
    if (code==='output-offline') return '等待存储';
    if (code==='output-full'||code==='temp-full') return '等待释放空间';
    return '等待网络';
  }
  function category(code='') {
    if (['progress-write','fragment-conflict'].includes(code)) return 'progress';
    if (/^(output-|temp-|share-|file-limit|destination-|size-)/.test(code)) return 'storage';
    if (['partial','media-invalid','format-changed'].includes(code)) return 'media';
    if (['network','denied','timeout','login','limited','missing','later','server','protected','source-changed','resume-unsupported'].includes(code)) return 'network';
    if (['cpu-pressure','memory-pressure','retry-pressure','slow-storage','rate-limited'].includes(code)) return 'queue';
    return '';
  }
  function advice(r) {
    const ext=(r.path||'').match(/\.(\w+)$/)?.[1]?.toUpperCase()||'格式待核对';
    const audio=r.type==='audio', tracks=[ext,!audio&&r.codec,r.audio].filter(Boolean);
    const tips=[tracks.join(' · ')];
    if (r.state && r.state!=='saved') tips.push('请先检查原文件，移动后可用“重新关联文件”核对内容。');
    if (audio) tips.push('若没有声音，请检查音量、输出设备和播放器对当前音频格式的支持。可用“用其他播放器打开”试播。');
    else {
      tips.push('黑屏时请确认播放器支持'+(r.codec||'当前视频编码')+'。无声时请检查音轨选择、音频解码和输出设备。');
      if (r.codec!=='H.264' || !String(r.audio||'').includes('AAC'))
        tips.push('重新检索时，若来源提供 H.264 和 AAC，可手动选择这组规格。更换封装不会改变原视频编码。');
      if (r.subtitles?.length || r.saveMode==='embed' || r.saveMode==='both')
        tips.push('在播放器的字幕菜单中切换所需轨道，独立字幕需手动加载或与成品放在相同目录。');
      if (r.danmaku?.length || r.extras?.some(k=>k.startsWith('danmaku-'))) {
        if (ext==='MKV' && !r.danmakuExternal && ['embed','both'].includes(r.saveMode))
          tips.push('MKV 可在字幕菜单中切换内嵌 ASS 弹幕或组合轨，请使用支持 ASS 样式和动画的播放器。');
        else tips.push('外置弹幕请手动加载同目录的 ASS 文件。保留 MP4 时弹幕外置，XML 和 JSON 需要相应的弹幕工具。');
      }
    }
    return tips.join('\n\n');
  }
  return {groups,waitLabel,category,advice};
})();
if (typeof module!=='undefined') module.exports=DiagnosticModel;

function initDiagnostics(){
  const entries=new Map(), results=new Map(), running=new Set();
  const states={ok:'通过',error:'异常',warn:'提醒',unknown:'未检查',busy:'检查中'};
  let target=null, reportTicket=0, lastTime='', returnPoint=null;
  const node=(name,content,cls)=>{
    const el=document.createElement(name);
    if (content) el.textContent=content;
    if (cls) el.className=cls;
    return el;
  };
  function check(mode) {
    if (mode==='all') running.clear();
    const scope=target?{id:target.id,link:target.link}:{};
    post('diagnose',{mode,...scope});
  }
  for (const [name,items] of DiagnosticModel.groups){
    const group=node('div','','checkGroup');
    group.append(node('h3',name));
    for (const [key,label] of items){
      const row=node('div','','checkRow'), title=node('b',label), badge=node('span',states.unknown,'checkState');
      const body=node('div','','checkBody'), detail=node('p'), summary=node('span','','checkResult');
      const action=node('button','检查','link'), expand=node('button','','quiet checkExplain');
      row.id='check-'+key;
      detail.id=row.id+'-detail';
      detail.hidden=true;
      expand.disabled=true;
      expand.setAttribute('aria-controls',detail.id);
      expand.setAttribute('aria-expanded','false');
      action.setAttribute('aria-label','检查'+label);
      action.onclick=()=>check(key);
      expand.onclick=()=>{
        detail.hidden=!detail.hidden;
        expand.setAttribute('aria-expanded',String(!detail.hidden));
      };
      expand.append(title,summary);
      body.append(expand,detail);
      row.append(badge,body,action);
      group.append(row);
      entries.set(key,{row,badge,expand,summary,detail,action,label});
    }
    $('checkGroups').append(group);
  }
  function render(key,state,result) {
    const r=entries.get(key);
    r.row.dataset.state=state;
    r.badge.textContent=states[state];
    r.action.disabled=state==='busy';
    r.action.textContent=state==='busy'?'检查中':result?'重查':'检查';
    r.action.setAttribute('aria-label',r.action.textContent+r.label);
    r.expand.disabled=!result;
    r.detail.textContent=result?.detail||'';
    r.summary.textContent=result?.title||'';
    r.detail.hidden=!result || !['error','warn'].includes(state);
    r.expand.setAttribute('aria-expanded',String(!r.detail.hidden));
  }
  function summary(){
    const list=[...results.values()], problems=list.filter(r=>['error','warn'].includes(r.state));
    const done=list.length, count=entries.size, busy=running.size>0;
    const unknown=list.filter(r=>r.state==='unknown').length+count-done;
    const passed=list.filter(r=>r.state==='ok').length;
    $('startChecks').hidden=busy;
    $('startChecks').querySelector('span').textContent=done?'重新检查':'全面自检';
    $('stopChecks').hidden=!busy;
    text('checkSummary',busy?'正在检查，剩余 '+running.size+' 项':!done?'尚未检查':
      problems.length?problems.length+' 项需要留意':unknown?'已检查 '+passed+' 项':'全部检查通过');
    text('checkTime',lastTime?'最近检查 '+lastTime:'');
    text('checkHint',done?['通过 '+passed,'提醒 '+list.filter(r=>r.state==='warn').length,
      '异常 '+list.filter(r=>r.state==='error').length,'未检查 '+unknown].join('　'):
      '按需检查本机环境和下载状态，报告只保存在本机。');
    const attention=$('checkAttention');
    attention.hidden=!problems.length;
    attention.replaceChildren();
    for (const r of problems.sort((a,b)=>Number(b.state==='error')-Number(a.state==='error'))){
      const el=node('button',r.name+'　'+r.title,'link');
      el.onclick=()=>{
        const e=entries.get(r.key);
        e.detail.hidden=false;
        e.expand.setAttribute('aria-expanded','true');
        e.expand.focus();
        e.row.scrollIntoView({block:'nearest'});
      };
      attention.append(el);
    }
  }
  function reset(){
    results.clear();
    running.clear();
    lastTime='';
    for (const key of entries.keys()) render(key,'unknown');
    summary();
  }
  function receive(s){
    if (s.status==='player'){
      text('playerName',s.name);
      show('playerReset',s.custom);
      text('playerSelect',s.custom?'重新选择':'选择播放器');
      if (s.message) note(s.message);
      return;
    }
    if (s.phase==='reset') return reset();
    if (s.phase==='checking' && entries.has(s.key)){
      running.add(s.key);
      results.delete(s.key);
      render(s.key,'busy');
      summary();
    } else if (s.phase==='result' && entries.has(s.result?.key)){
      const r=s.result;
      running.delete(r.key);
      results.set(r.key,r);
      lastTime=new Date().toLocaleTimeString('zh-CN',{hour12:false});
      render(r.key,r.state,r);
      summary();
    } else if (s.phase==='preview'){
      reportTicket=s.ticket;
      $('reportPreview').value=s.text;
      text('reportOutcome','');
      $('reportSave').disabled=false;
      if (!$('diagnosticReport').open) $('diagnosticReport').showModal();
      $('reportPreview').scrollTop=0;
      $('reportClose').focus();
    } else if (s.ticket===reportTicket && $('diagnosticReport').open){
      $('reportSave').disabled=false;
      text('reportOutcome',s.phase==='saved'?'已保存脱敏报告。':s.phase==='save-cancelled'?'已取消保存。':'保存失败。请选择可写位置和未使用的 .txt 文件名。');
    }
  }
  function open(anchor,item){
    if (!item && target) {target=null;reset();post('diagnosticReset');}
    if (item) {
      returnPoint={top:$('queue').scrollTop,anchor,id:model.state.id};
      target={id:model.state.id,link:item.link};
      text('checkTargetLabel',batchName(model.state)+' · 下载项 '+item.link);
      text('checkTargetMessage',item.message||downloadStage(item));
    }
    show('diagnosticTarget',target);
    if (!model.side) side(true,anchor);
    settingsTab('diagnostic');
    $('diagnosticTitle').focus({preventScroll:true});
    if (item) check('all');
  }
  function restore(){
    if (!returnPoint) return;
    const {top,id,anchor}=returnPoint;
    returnPoint=null;
    if (model.state.id===id){
      $('queue').scrollTop=top;
      if (anchor?.isConnected && anchor.getClientRects().length) anchor.focus({preventScroll:true});
      else $('pageTitle').focus({preventScroll:true});
    }
  }
  function observe(s){
    if (!target || s.id!==target.id || !model.side) return;
    const item=s.items?.find(x=>x.link===target.link);
    if (item) text('checkTargetMessage',item.message||downloadStage(item));
    else if (s.status==='removed'||s.status==='done'||s.finished?.includes(target.link))
      text('checkTargetMessage',s.status==='removed'?'任务已移除':'本项已完成，检查结果为上次快照。');
  }
  $('startChecks').onclick=()=>check('all');
  $('stopChecks').onclick=()=>post('diagnosticCancel');
  $('previewChecks').onclick=()=>post('diagnosticPreview');
  $('reportClose').onclick=()=>$('diagnosticReport').close();
  $('reportSave').onclick=()=>{
    $('reportSave').disabled=true;
    post('diagnosticSave',{ticket:reportTicket});
  };
  $('backToTask').onclick=()=>side(false);
  $('offlineDiagnostic').onclick=e=>open(e.currentTarget);
  $('playerSelect').onclick=()=>post('playerSelect');
  $('playerReset').onclick=()=>post('playerReset');
  $('playbackClose').onclick=()=>$('playbackAdvice').close();
  $('playbackSettings').onclick=()=>{
    $('playbackAdvice').close();
    side(true,document.activeElement);
    settingsTab('general');
    $('playerSelect').focus();
  };
  return {receive,open,observe,restore};
}
