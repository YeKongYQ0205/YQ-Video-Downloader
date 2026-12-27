'use strict';

// Keep the exit prompt independent of the active result, download confirmation
// and recording dialogs. Only the host can acknowledge a completed shutdown.
const searchExit=(()=>{
  const el=id=>document.getElementById(id);
  const dialog=el('searchExitDialog'), title=el('searchExitTitle'), body=el('searchExitText');
  const back=el('searchExitBack'), stop=el('searchExitStop'), proceed=el('searchExitContinue');
  const discard=el('searchExitDiscard');
  let state, waiting=false;

  function send(choice) {
    if(waiting || !state || !dialog.open)return;
    waiting=true;
    back.disabled=stop.disabled=proceed.disabled=discard.disabled=true;
    post('searchExitChoice',{ticket:state.ticket,choice});
  }
  back.onclick=()=>{
    if (!discard.hidden) receive(state);
    else send(state.phase==='failed'?'stay':'cancel');
  };
  stop.onclick=e=>{
    if (state.phase!=='failed') return send('confirm');
    // A double click on "save and exit" must never discard an unsaved batch.
    if (e.detail>1 || waiting) return;
    title.textContent='放弃未保存的检索结果？';
    body.textContent='这批结果尚未写入本机。放弃后将无法找回，已保存的其他批次会保留。';
    stop.hidden=proceed.hidden=true;
    discard.hidden=false;
    back.textContent='返回重试';
    back.focus();
  };
  discard.onclick=e=>{
    if (state?.phase==='failed' && !discard.hidden && e.detail<=1) send('discard');
  };
  proceed.onclick=()=>send(state.phase==='failed'?'retry':'tray');
  dialog.oncancel=e=>{
    e.preventDefault();
    if(!waiting)back.click();
  };

  function receive(s) {
    if(s.phase==='closed'){
      state=null;
      if(dialog.open)dialog.close();
      return;
    }
    state=s;
    const failed=s.phase==='failed';
    waiting=!failed && s.phase!=='ask';
    back.disabled=stop.disabled=proceed.disabled=discard.disabled=waiting;
    stop.hidden=proceed.hidden=false;
    discard.hidden=true;
    back.parentElement.hidden=waiting;
    back.textContent=failed?'返回':'取消';
    stop.textContent=failed?'放弃未保存结果并退出':'保存并退出';
    proceed.textContent=failed?'重试保存':'转到托盘继续';
    if(waiting){
      const live=s.phase==='finishing';
      title.textContent=live?'正在结束录制':'正在保存检索结果';
      body.textContent=live?'正在保存最后的录制分段，完成后将自动退出。':'请稍候，保存完成后将继续退出。';
    }else if(failed){
      title.textContent='检索结果尚未保存';
      body.textContent=(s.message||'写入本机失败。')+'\n可以返回查看结果或重试保存。放弃后将无法找回未保存的结果。';
    }else{
      title.textContent=s.running||s.queued?'保存检索进度并退出？':'退出下载器？';
      const lines=[];
      if(s.running)lines.push('将保存检索进度，下次打开时自动继续。');
      if(s.queued)lines.push('另有 '+s.queued+' 批排队任务，下次打开时按原顺序继续。');
      if(s.failed)lines.push('有一批检索结果保存失败，退出前可以重试或放弃保存。');
      else if(s.saving)lines.push('正在写入的检索结果会先保存完成。');
      if(s.downloads)lines.push('下载会暂停，下次打开可继续。');
      if(s.live)lines.push('直播录制将停止并保存最后的分段。');
      if(s.message)lines.push(s.message);
      body.textContent=lines.join('\n')||'检索已结束，已保存的结果可在检索记录中查看。';
      if(!s.running&&!s.queued)stop.textContent='退出';
    }
    if(!dialog.open)dialog.showModal();
    if(failed)proceed.focus();
  }
  return {receive};
})();
