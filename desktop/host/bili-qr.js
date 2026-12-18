'use strict';

// Runs only in the isolated passport origin. The QR key, response URL and
// any cookies stay there. Only the black/white modules and UI state leave it.
(async function scanLogin() {
  const emit=message=>window.chrome.webview.postMessage(message);
  const base='https://passport.bilibili.com/x/passport-login/web/qrcode/';
  async function get(path) {
    const response=await fetch(base+path,{
      credentials:'include',cache:'no-store',redirect:'error',signal:AbortSignal.timeout(10000)
    });
    if (!response.ok) throw new Error();
    const body=await response.json();
    if (body.code!==0 || !body.data) throw new Error();
    return body.data;
  }
  try {
    const {url,qrcode_key:key}=await get('generate');
    if (typeof url!=='string' || url.length>1024 || typeof key!=='string' || !/^[a-zA-Z0-9_-]{16,128}$/.test(key)) throw new Error();
    const scan=new URL(url);
    const allowed=['https://account.bilibili.com/h5/account-h5/auth/scan-web',
      'https://passport.bilibili.com/h5-app/passport/login/scan'];
    if (!allowed.includes(scan.origin+scan.pathname) || scan.username || scan.password || scan.hash ||
        scan.searchParams.getAll('qrcode_key').length!==1 || scan.searchParams.get('qrcode_key')!==key) throw new Error();
    const qr=qrcodegen.QrCode.encodeText(url,qrcodegen.QrCode.Ecc.MEDIUM);
    let pixels='';
    for (let y=0;y<qr.size;y++)
      for (let x=0;x<qr.size;x++) pixels+=qr.getModule(x,y)?'1':'0';
    emit({phase:'ready',pixels});
    let scanned=false;
    const expires=Date.now()+180000;
    while (Date.now()<expires) {
      await new Promise(resolve=>setTimeout(resolve,2000));
      const {code}=await get('poll?qrcode_key='+encodeURIComponent(key));
      if (code===0) { emit({phase:'confirmed'}); return; }
      if (code===86038) break;
      if (code===86090) {
        if (!scanned) emit({phase:'scanned'});
        scanned=true;
      } else if (code!==86101) throw new Error();
    }
    emit({phase:'expired'});
  } catch { emit({phase:'error'}); }
})();
