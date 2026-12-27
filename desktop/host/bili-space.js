'use strict';

// This script runs inside the dedicated account view. Return only display
// fields and reconstructed work URLs. Never forward an API object to the UI.
const biliSpaceRead=(()=>{
  const clean=(s,n=180)=>typeof s==='string'?s.replace(/[\x00-\x1f\u202a-\u202e\u2066-\u2069]+/g,' ').trim().slice(0,n):'';
  const id=n=>(typeof n==='string' || Number.isSafeInteger(n)) && /^[1-9]\d{0,15}$/.test(n)?String(n):'';
  const count=n=>optionalNumber(n);
  const list=a=>Array.isArray(a)?a.filter(x=>x && typeof x==='object'):[];
  function image(value) {
    if (typeof value!=='string' || value.length>1600) return '';
    try {
      const u=new URL(value.startsWith('//')?'https:'+value:value);
      if (!/^https?:$/.test(u.protocol) || u.port || u.username || u.password ||
          !/^[a-z0-9-]+\.hdslb\.com$/.test(u.hostname) || u.pathname.length>800) return '';
      return 'https://'+u.hostname+u.pathname;
    } catch {return '';}
  }
  function person(row) {
    const mid=id(row?.mid);
    if (mid) return {mid,name:clean(row.uname || row.name,64)||'UID '+mid,face:image(row.face),bio:clean(row.sign,240)};
  }
  function rank(row) {
    const level=row.level_info || {};
    const vip=row.vip || {};
    const member=Number(row.vipStatus ?? vip.status ?? vip.vipStatus)===1;
    return {level:count(level.current_level ?? row.level),
      vip:member?(clean(vip.label?.text,20) || ((row.vipType ?? vip.type ?? vip.vipType)===2?'年度大会员':'大会员')):''};
  }
  async function identity() {
    const {access,data}=await biliNavigation(true);
    if (access!=='login') return {access};
    if (!id(data.mid)) return {access:'unknown'};
    const name=url=>image(url).match(/\/([0-9a-f]{32})\.[a-z]+$/i)?.[1] || '';
    const images=name(data.wbi_img?.img_url)+name(data.wbi_img?.sub_url);
    const account={...person(data),...rank(data)};
    return {access,account,images};
  }

  const home='https://www.bilibili.com/';
  const series=(prefix,n)=>id(n) && id(n).length<=15 ? home+'bangumi/play/'+prefix+id(n) : '';
  const video=(bv,aid)=>typeof bv==='string' && /^BV[0-9a-zA-Z]{10}$/.test(bv) ?
    home+'video/'+bv : id(aid) && home+'video/av'+id(aid);
  function available(title) {
    return !!title && !/^(已失效视频|视频已失效|已删除视频)$/.test(title);
  }
  function work(row,url,extra) {
    const title=clean(row.title,300);
    const total=count(url.includes('/play/ss')?row.total_count:row.videos ?? row.page_count);
    return {title:title || '已失效视频',url:available(title)?url:'',cover:image(row.cover || row.pic),
      ...(total>0 && total<=1000000?{parts:total}:{}),
      duration:count(row.duration),...extra};
  }
  function favorite(row) {
    const type=count(row.type);
    const url=(type===2 || type===undefined) && !(count(row.attr)&1) ?
      video(row.bvid || row.bv_id,row.id ?? row.aid):'';
    return work(row,url,{author:person(row.upper || row.owner),date:count(row.fav_time || row.pubtime),
      views:count(row.cnt_info?.play)});
  }
  function subscription(row) {
    const category=[clean(row.season_type_name,20),...list(row.areas).map(a=>clean(a.name,16))].filter(Boolean);
    return work(row,series('ss',row.season_id),{detail:clean(row.evaluate || row.subtitle,360),
      category:category.join(' / '),progress:clean(row.progress,64),update:clean(row.new_ep?.index_show,50)});
  }
  function history(row) {
    const entry=row.history || {};
    let url='';
    if (entry.business==='archive') url=video(entry.bvid,entry.oid);
    if (entry.business==='pgc') {
      const season=clean(row.uri,512).match(/^https?:\/\/www\.bilibili\.com\/bangumi\/play\/ss([1-9]\d{0,14})(?:[/?#]|$)/);
      url=series('ep',entry.epid) || series('ss',season?.[1]);
    }
    return work(row,url,{author:person({mid:row.author_mid,uname:row.author_name,face:row.author_face}),
      detail:clean(row.show_title || row.long_title || entry.part),date:count(row.view_at),
      position:row.progress===-1?-1:count(row.progress),update:clean(row.new_desc,50)});
  }
  function upload(row) {
    // Space search highlights matches with <em>. Keep only the plain title.
    const title=clean(row.title,600).replace(/<\/?em(?:\s+class=["']keyword["'])?>/gi,'');
    return work({...row,title},video(row.bvid,row.aid),{date:count(row.created),views:count(row.play),
      duration:duration(row.length,row.duration)});
  }
  function duration(text,seconds) {
    return typeof text==='string' && /^\d{1,4}:\d\d(:\d\d)?$/.test(text)?text:count(seconds);
  }
  function feed(body,episodes) {
    if (!Array.isArray(body.items)) return null;
    const items=[], seen=new Set();
    for (const row of list(body.items)) {
      const {module_author:by,module_dynamic:content}=row.modules || {};
      const major=content?.major;
      const entry=episodes?major?.pgc:(major?.archive || major?.ugc_season);
      if (!entry) continue;
      const url=episodes?series('ep',entry.epid) || series('ss',entry.season_id):video(entry.bvid,entry.aid);
      if (!url || seen.has(url)) continue;
      const item=work(entry,url,{date:count(by?.pub_ts),duration:duration(entry.duration_text,entry.duration),
        author:episodes?undefined:person(by),detail:episodes?clean(entry.sub_title,120):''});
      if (!item.url) continue;
      items.push(item);
      seen.add(url);
      if (items.length===50) break;
    }
    // Feed offsets can exceed Number.MAX_SAFE_INTEGER. Never round one.
    const offset=typeof body.offset==='string'?body.offset:id(body.offset);
    const cursor=biliFlag(body.has_more) && /^[1-9]\d{0,23}$/.test(offset)?offset:'';
    return {items,cursor};
  }
  function groups(rows,kind) {
    const seen=new Set(), result=[];
    for (const row of list(rows)) {
      const tag=String(row.tagid);
      const key=kind==='tags'?(/^(?:-10|0|[1-9]\d{0,9})$/.test(tag)?tag:''):
        kind==='uploads'?id(row.tid):id(row.id);
      const name=clean(row.name || row.title,96);
      if (kind==='tags' && (name==='悄悄关注' || name==='全部关注')) continue;
      if (!key || !name || seen.has(key)) continue;
      seen.add(key);
      const group={id:key,name,count:count(row.media_count ?? row.count)};
      if (kind==='collected' && Number(row.type)===21) group.season=true;
      result.push(group);
      if (result.length>=500) break;
    }
    return result;
  }
  function normalize(kind,data,page,expected) {
    const body=data || {};
    const rows=list(body.list);
    switch (kind) {
      case 'card': {
        const entry=person(body.card);
        if (!entry || entry.mid!==expected) return null;
        return {...entry,...rank(body.card),banner:image(body.space?.l_img || body.space?.s_img),
          following:count(body.card.attention),fans:count(body.follower ?? body.card.fans),
          follows:biliFlag(body.following),uploads:count(body.archive_count),likes:count(body.like_num)};
      }
      case 'stats':
        if (expected && id(body.mid) && id(body.mid)!==expected) return null;
        return {following:count(body.following),fans:count(body.follower),black:count(body.black)};
      case 'plays': return {views:count(body.archive?.view),reads:count(body.article?.view),likes:count(body.likes)};
      case 'tags': return {groups:groups(Array.isArray(body)?body:rows,kind)};
      case 'folders':
      case 'collected': return {groups:groups(rows,kind),more:biliFlag(body.has_more),total:count(body.count)};
      case 'favorites':
      case 'season':
        return {items:list(body.medias ?? body.list).slice(0,20).map(favorite),size:20,
          total:count(body.info?.media_count ?? body.page?.total ?? body.total),more:biliFlag(body.has_more)};
      case 'drama':
      case 'anime':return {items:rows.slice(0,15).map(subscription),size:15,total:count(body.total)};
      case 'later': {
        const offset=(page-1)*20;
        // This endpoint returns the whole list. A batch can reuse its safe
        // links without re-fetching the entire watchlist once per page.
        const all=rows.length<=1000?rows.filter(row=>available(clean(row.title,300)))
          .map(row=>video(row.bvid,row.aid)).filter(Boolean):undefined;
        return {items:rows.slice(offset,offset+20).map(row=>work(row,video(row.bvid,row.aid),
          {author:person(row.owner),date:count(row.add_at)})),size:20,total:rows.length,all};
      }
      case 'history': {
        const cursor=body.cursor || {}, next=count(cursor.max), time=count(cursor.view_at);
        const valid=rows.length && next>0 && time && ['archive','pgc'].includes(cursor.business);
        return {items:rows.slice(0,20).map(history),size:20,cursor:valid?[next,time,cursor.business].join(':'):''};
      }
      case 'feed':
      case 'updates': return feed(body,kind==='updates');
      case 'uploads':
        if (!body.list) return null;
        return {items:list(body.list.vlist).slice(0,20).map(upload),size:20,
          total:count(body.page?.count),groups:groups(Object.values(body.list.tlist || {}),kind)};
      case 'liveFollowing': {
        const total=Number(body.total);
        if (body.total===0 && body.list===null && page===1) return {items:[],total:0,more:false};
        if (!Array.isArray(body.list) || rows.length!==body.list.length || rows.length>50 ||
            body.total==null || !Number.isSafeInteger(total) || total<rows.length ||
            total>10000 || !rows.length && total>0) return null;
        const items=rows.map(person);
        if (items.some(x=>!x)) return null;
        return {items:items.map(({mid,name,face})=>({mid,name,face})),total,more:page*50<total};
      }
      case 'fans':
      case 'group':
      case 'following':
      case 'black': {
        const users=Array.isArray(body)?list(body):rows;
        return {items:users.slice(0,20).map(person).filter(Boolean),size:20,total:count(body.total),
          more:users.length>=20};
      }
    }
    return null;
  }
  return async ({space,path,page,id})=>{
    if (space==='identity') return identity();
    try {
      // The host constructs the path and permits that exact GET only while pending.
      const {code,data}=await biliGet(path);
      if (code===-101) return {access:'guest'};
      if (code!==0 || biliFlag(data?.is_risk)) {
        const error=[-352,-412,-429,-509,-799].includes(code)||code===0?'limited':
          [-4001,-403,-404,22007,22115].includes(code)?'denied':'unavailable';
        return {access:'error',error};
      }
      const result=normalize(space,data,page,id);
      return result?{access:'login',page:result}:{access:'error',error:'unavailable'};
    } catch (e) {
      const error=[412,429,509].includes(e?.status)?'limited':[401,403].includes(e?.status)?'denied':'network';
      return {access:'error',error};
    }
  };
})();
