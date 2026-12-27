'use strict';

// Basket entries are public identifiers and short display labels for this
// session. All actual media and permissions are resolved again on submission.
function initDouyin() {
  const roomID=url=>/^https:\/\/live\.douyin\.com\/([1-9]\d{0,19})$/.exec(url)?.[1]||'';
  const valid=id=>typeof id==='string' && /^[1-9]\d{0,19}$/.test(id);
  const library=$('dyLibrary'), basket=new Map();
  const tabs={author:'dyAuthorTab',mix:'dyMixTab',favorite:'dyFavoritesTab',like:'dyLikesTab'};
  let groups=[], tab='basket', group=0, page=0, selected=new Set();
  const pageSize=12;
  let reading=0, resultTab='', reason='', overflowScope=null;
  let groupOffset=0,moreGroups=false;
  const overflow=new Map();
  const reasons={
    stopped:'已停止读取',changed:'后台网页或列表已切换',unmatched:'后台未能打开同一列表，请在网页中确认后重试',verify:'请先在网页中完成登录或验证',
    account:'账号已变化或无法确认列表归属，请确认当前账号后重新读取',
    limited:'请在抖音网页登录后查看更多作品',private:'当前列表不可公开查看',stalled:'网页未继续加载',error:'读取中断，请检查网页或网络'
  };
  function progress(count) {
    show('dyReadStatus',!!reading||!!resultTab);
    show('dyStop',!!reading);
    show('dyViewResults',!!resultTab);
    const label=reading?'后台读取':reason==='stopped'?'已停止':reason?'未读完':moreGroups||groupOffset?'分批读取':'已读取';
    const empty=reading?'正在后台读取…':reason==='private'?'列表不可见':reason==='empty'?'未找到列表':
      reason==='verify'?'需登录或验证':reason==='stopped'?'已停止':reason?'读取中断':'暂无作品';
    text('dyProgress',reading||resultTab?count?label+' · '+count+' 部':empty:'');
    $('dyProgress').title=[groups[0]?.name,reasons[reason]].filter(Boolean).join(' · ');
    dyTabs.controls();
  }
  function cancelRead() {
    reading=0;groups=[];reason='';resultTab='';overflow.clear();overflowScope=null;
    groupOffset=0;moreGroups=false;
    if (tab!=='basket') {
      selected.clear();
      $('dyRows').replaceChildren();$('dyGroup').replaceChildren();text('dyHint','');
    }
    progress(0);
  }
  function syncBasket(message='',added=0) {
    dyTabs.basket(basket.size,message,added>0);
  }
  function include(rows,fromSelection=false) {
    let added=0, repeated=0, remaining=0;
    for (const row of rows) {
      if (!valid(row.id) || row.disabled) continue;
      if (basket.has(row.id)) repeated++;
      else {
        if (basket.size>=1000) {remaining++;continue;}
        basket.set(row.id,{id:row.id,kind:row.kind==='note'?'note':'video',title:row.title,author:row.author,count:row.count});
        added++;
      }
      for (const ids of overflow.values()) ids.delete(row.id);
    }
    const full='暂存篮已满（1000 部），'+(fromSelection?'剩余 '+remaining+' 部仍已选中。':'请先腾出位置再加入。');
    const message=[added?'已加入 '+added+' 部作品':'',repeated?'已跳过 '+repeated+' 部重复作品':'',
      remaining?full:'暂存篮共 '+basket.size+' 部'].filter(Boolean).join('，');
    syncBasket(library.open?'':message,added);
    return message;
  }
  const groupList=()=>groups.filter(g=>g.type===tab);
  const rows=()=>tab==='basket'?[...basket.values()]:(groupList()[group]?.rows||[]);
  function remaining(current) {
    return current && current.scope===overflowScope?overflow.get(groupOffset+current.index):null;
  }
  function check() {
    const current=groupList()[group];
    if (current) current.selection=selected;
    const usable=rows().filter(row=>!row.disabled).length;
    const count=selected.size;
    $('dyAll').checked=!!count && count===usable;
    $('dyAll').indeterminate=count>0 && count<usable;
    $('dyAll').disabled=!usable;
    text('dyCount','已选 '+count+' / '+usable);
    for (const id of ['dyInclude','dySearch','dyRemove']) $(id).disabled=!count;
    text('dySearch','检索选中项'+(count?' ('+count+')':''));
  }
  function renderList(reset=true) {
    const items=rows(), sets=groupList(), n=items.length, inBasket=tab==='basket';
    const total=Math.max(1,Math.ceil(n/pageSize));
    page=Math.max(0,Math.min(total-1,page));
    for (const [key,id] of Object.entries(tabs)) $(id).setAttribute('aria-pressed',String(tab===key));
    show('dySources',!inBasket);
    text('dyLibraryTitle',inBasket?'暂存篮':'投稿与合集');
    library.querySelector('.dyHeading use').setAttribute('href',inBasket?'#i-basket':'#i-dy-list');
    const options=sets.map((g,i)=>new Option(g.name||'列表 '+(groupOffset+g.index+1),i,false,i===group));
    if (sets.length && dyTabs.active) {
      if (groupOffset) options.push(new Option('读取上一批列表','libraryPrev'));
      if (moreGroups) options.push(new Option('读取下一批列表','libraryNext'));
    }
    show('dyGroup',options.length>1);
    $('dyGroup').replaceChildren(...options);
    const unavailable=items.filter(r=>r.disabled).length, expected=sets[group]?.total;
    let hint;
    if (inBasket) hint=n?'按首次加入的顺序检索，相同作品只保留一项。检索时会确认作品是否仍可查看。':'暂存篮为空。打开抖音网页，点击「加入暂存篮」可连续添加视频和图文。';
    else if (n) hint=[sets[group]?.name,sets[group]?.complete?'共 '+n+' 项':'已读取 '+n+(expected>n?' / '+expected:'')+' 项，列表可能不完整',
      sets[group]?.complete?'':reasons[reason],unavailable?unavailable+' 项已失效或不可用':''].filter(Boolean).join(' · ');
    else if (sets[group]?.complete) hint='该列表暂无作品。';
    else hint=(sets.length || !groups.length) && reasons[reason]?reasons[reason]+'。':
      '请在抖音网页打开'+({author:'作者主页的作品',mix:'要保存的合集',favorite:'可见的收藏列表',like:'本人或其他用户公开的喜欢列表'})[tab]+'，再点「投稿与合集」。';
    show('dyRetry',dyTabs.active && !inBasket && !sets[group]?.complete && (!!sets.length || !groups.length) && reason!=='private');
    if (sets.length && (groupOffset || moreGroups)) {
      const action=moreGroups?'还有未读取的分组':'已到最后一批';
      const where=dyTabs.active?'可在上方切换批次':'返回抖音网页可切换批次';
      hint='第 '+(groupOffset+1)+'–'+(groupOffset+groups.length)+' 组，'+action+'，'+where+'。'+hint;
    }
    text('dyHint',hint);
    show('dyTools',!!n);show('dyPages',total>1);
    show('dyRemove',inBasket && !!n);show('dyInclude',!inBasket && !!n);show('dySearch',inBasket && !!n);
    show('dyFirst',total>3);show('dyLast',total>3);
    $('dyFirst').disabled=$('dyPrev').disabled=!page;
    $('dyLast').disabled=$('dyNext').disabled=page===total-1;
    text('dyPage',(page+1)+' / '+total);
    const list=$('dyRows');
    list.replaceChildren();
    const span=(name,value)=>{const el=document.createElement('span');el.className=name;el.textContent=value;return el;};
    for (const [i,row] of items.slice(page*pageSize,(page+1)*pageSize).entries()) {
      const line=document.createElement('div'), label=document.createElement('label'), box=document.createElement('input');
      line.className='dyWork';line.setAttribute('role','listitem');
      box.type='checkbox';box.disabled=!!row.disabled;box.checked=selected.has(row.id) && !row.disabled;
      box.onchange=()=>{
        if (box.checked) selected.add(row.id);
        else {selected.delete(row.id);remaining(groupList()[group])?.delete(row.id);}
        check();
      };
      const detail=span('dyDetail',''), title=document.createElement('strong'), sub=document.createElement('small');
      title.dir='auto';title.title=title.textContent=row.title||'抖音作品 '+row.id;
      sub.textContent=[row.kind==='note'?row.count?'图文 '+row.count+' 张':'图文':'视频',row.author,row.id].filter(Boolean).join(' · ');
      detail.append(title,sub);
      label.append(box,span('dyNumber',row.position||page*pageSize+i+1),detail);line.append(label);
      if (inBasket) {
        const remove=document.createElement('button');
        remove.className='quiet';remove.textContent='移除';remove.setAttribute('aria-label','移除 '+title.textContent);
        remove.onclick=()=>{basket.delete(row.id);selected.delete(row.id);syncBasket();renderList(false);};
        line.append(remove);
      } else if (row.disabled) line.append(span('dyDenied','不可用'));
      else if (basket.has(row.id)) line.append(span('dyAdded','已加入'));
      list.append(line);
    }
    if (reset) list.scrollTop=0;
    check();
  }
  function switchTab(next,index=0) {
    tab=next;group=index;page=0;
    const current=groupList()[group];
    selected=current?.selection??new Set(tab==='basket'?basket.keys():[]);
    // A retry can stop before it reaches the pending works. Restore only
    // the visible subset and keep the remaining ids until they are staged.
    const pending=remaining(current);
    if (pending && !current.selection)
      selected=new Set(current.rows.filter(r=>!r.disabled && pending.has(r.id) && !basket.has(r.id)).map(r=>r.id));
    text('dyFeedback','');syncBasket();renderList();
  }
  function openList(next) {
    if (!prefs.douyinAccess && next!=='basket') return;
    if (model.pending || model.confirm || document.querySelector('dialog[open]:not(#dyLibrary)')) {note('请先完成当前操作，暂存篮已保留。');return;}
    switchTab(next);
    text('dyReturn',dyTabs.exists?'返回抖音网页':'打开抖音网页');
    if (!library.open) library.showModal();
  }
  for (const [key,id] of Object.entries(tabs)) $(id).onclick=()=>switchTab(key);
  $('dyGroup').onchange=()=>{
    const value=$('dyGroup').value;
    if (value==='libraryPrev' || value==='libraryNext') reread(value);
    else switchTab(tab,Number(value));
  };
  $('dyClose').onclick=()=>library.close();
  $('dyReturn').onclick=()=>{library.close();if (!dyTabs.active) withDouyinAccess(()=>dyTabs.open());};
  $('homeBasket').onclick=()=>openList('basket');
  $('dyWebBasket').onclick=()=>openList('basket');
  $('dyFirst').onclick=()=>{page=0;renderList();};
  $('dyLast').onclick=()=>{page=Math.ceil(rows().length/pageSize)-1;renderList();};
  $('dyViewResults').onclick=()=>{if (resultTab) openList(resultTab);};
  $('dyStop').onclick=()=>{
    if (!reading) return;
    $('dyStop').disabled=true;
    dyTabs.stopList();
  };
  function reread(action) {
    library.close();
    requestAnimationFrame(()=>{if (dyTabs.active && !library.open) dyTabs.readList(action);});
  }
  $('dyRetry').onclick=()=>reread(groupOffset?'libraryRetry':'library');
  $('dyPrev').onclick=()=>{page--;renderList();};
  $('dyNext').onclick=()=>{page++;renderList();};
  $('dyAll').onchange=()=>{
    const pending=remaining(groupList()[group]);
    if (pending && !$('dyAll').checked) for (const row of rows()) pending.delete(row.id);
    selected=new Set($('dyAll').checked?rows().filter(r=>!r.disabled).map(r=>r.id):[]);renderList(false);
  };
  $('dyRemove').onclick=()=>{
    for (const id of selected) basket.delete(id);
    selected.clear();syncBasket();renderList(false);
  };
  $('dyInclude').onclick=()=>{
    text('dyFeedback',include(rows().filter(r=>selected.has(r.id)),true));
    const current=groupList()[group];
    const ids=remaining(current)??new Set();
    for (const id of selected) {
      if (basket.has(id)) selected.delete(id);
      else ids.add(id);
    }
    if (ids.size) overflow.set(groupOffset+current.index,ids);
    else overflow.delete(groupOffset+current.index);
    renderList(false);
  };
  $('dySearch').onclick=()=>{
    const urls=[...basket.values()].filter(r=>selected.has(r.id)).map(r=>'https://www.douyin.com/'+r.kind+'/'+r.id);
    if (!urls.length || model.pending) return;
    if (space.visible || model.login) {text('dyFeedback','请先返回首页，再检索暂存篮。');return;}
    dyTabs.park();
    library.close();
    if (model.side) side(false);
    if (prefs.douyinAccess) searches.add({urls,fromBasket:true});
  };
  function reset() {
    basket.clear();cancelRead();selected.clear();syncBasket();
    library.close();$('dyRows').replaceChildren();$('dyGroup').replaceChildren();text('dyHint','');
  }
  function receive(s) {
    switch (s.status) {
      case 'douyinAdd':
        if (prefs.douyinAccess) {
          const message=include([s]);
          if (library.open) {text('dyFeedback',message);renderList(false);}
        }
        break;
      case 'douyinBasket':openList('basket');break;
      case 'douyinLibraryStart':
        if (!prefs.douyinAccess || !dyTabs.exists) break;
        groups=[];reason='';resultTab='';reading=s.serial;
        groupOffset=0;moreGroups=false;
        $('dyStop').disabled=false;
        progress(0);
        break;
      case 'douyinLibraryPage':
        if (reading!==s.serial || !prefs.douyinAccess || !dyTabs.exists) break;
        if (overflowScope!==s.scope) {overflow.clear();overflowScope=s.scope;}
        for (const [i,chunk] of s.groups.entries()) {
          groups[i]??={type:chunk.type,name:chunk.name,scope:s.scope,index:i,rows:[]};
          groups[i].total=chunk.total;
          groups[i].rows.push(...chunk.rows);
        }
        progress(s.count);
        break;
      case 'douyinLibrary':
        if (reading!==s.serial || !prefs.douyinAccess || !dyTabs.exists) break;
        reading=0;
        reason=s.reason;
        if (reason==='account') {
          groups=[];overflow.clear();overflowScope=null;
          if (tab!=='basket') {
            selected.clear();
            $('dyRows').replaceChildren();$('dyGroup').replaceChildren();text('dyHint','');
          }
        } else {
          groupOffset=s.groupOffset||0;
          moreGroups=!!s.moreGroups;
        }
        for (const [i,g] of groups.entries()) {
          g.complete=!!s.complete[i];
          if (g.rows.every(row=>row.position)) g.rows.sort((a,b)=>a.position-b.position);
        }
        resultTab=groups.find(g=>g.rows.length)?.type||groups[0]?.type||(tabs[s.type]?s.type:'author');
        progress(groups.reduce((n,g)=>n+g.rows.length,0));
        break;
      default:return false;
    }
    return true;
  }
  return {roomID,receive,reset,cancelRead};
}
