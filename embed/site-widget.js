(() => {
  const script = document.currentScript;
  const chatURL = new URL(script.dataset.shelleyChat || '/', script.src);
  if (!/^https?:$/.test(chatURL.protocol)) return;
  const match = script.dataset.shelleyChat && chatURL.pathname.match(/^\/c\/([^/]+)\/?$/);
  const chatID = match && match[1];
  const host = document.createElement('div');
  host.style.cssText = 'all:initial;position:fixed;inset:0;z-index:2147483647;pointer-events:none';
  const root = host.attachShadow({mode: 'closed'});
  root.innerHTML = `<style>
    :host{font:14px system-ui,sans-serif;color:#24342d} *{box-sizing:border-box} button{font:inherit;cursor:pointer} [hidden]{display:none!important}
    .bar{position:fixed;top:8px;right:10px;pointer-events:auto;background:Canvas;color:CanvasText;border:1px solid #8885;border-radius:14px;padding:3px;font:500 13px/1.2 system-ui,sans-serif;box-shadow:0 2px 8px #24282014}
    .grip{height:24px;display:flex;align-items:center;border-radius:10px 10px 0 0;background:color-mix(in srgb,CanvasText 5%,Canvas);border-bottom:1px solid #8883;cursor:grab;touch-action:none;user-select:none;padding-left:9px;color:GrayText;font:18px/1 system-ui}.grip:active{cursor:grabbing}
    .actions{display:flex;gap:1px}.actions button,.close{border:0;border-radius:10px;padding:8px 10px;min-height:36px;font:550 13px/20px system-ui}.actions .select{background:CanvasText;color:Canvas}.actions .chat{width:102px;background:transparent;color:CanvasText;display:flex;align-items:center;gap:6px;justify-content:center}.actions .chat::after{content:'';width:8px;height:8px;border-radius:50%;background:#929690}.actions .select.active{background:#405c50;color:white}@media(pointer:coarse){.actions button{min-height:44px}}
    .drawer{position:fixed;right:0;top:0;bottom:0;width:min(480px,100vw);background:white;box-shadow:0 0 25px #0003;pointer-events:auto;display:flex;flex-direction:column}
    .drawer header{display:flex;align-items:center;justify-content:space-between;padding:8px 12px;border-bottom:1px solid #ddd}.drawer iframe{border:0;width:100%;flex:1;min-height:0}
    .composer{position:fixed;left:12px;bottom:12px;width:min(360px,calc(100vw - 24px));height:200px;background:white;border:1px solid #ccd7cf;border-radius:14px;box-shadow:0 4px 20px #0002;overflow:hidden;pointer-events:auto}.composer iframe{border:0;width:100%;height:100%}
    .hint{position:fixed;left:12px;top:12px;background:#344e40;color:white;padding:8px 12px;border-radius:10px;pointer-events:none;font-size:12px}
    .mark{position:fixed;pointer-events:none;outline:2px solid #547868;outline-offset:1px;background:#6b907a18;border-radius:3px}.tag{position:absolute;right:0;top:-13px;display:flex;align-items:center;background:#405d4e;color:white;border-radius:12px;padding-left:7px;font:600 11px/24px system-ui;white-space:nowrap;pointer-events:auto}.tag button{border:0;background:none;color:inherit;font:inherit;padding:0 6px;cursor:pointer}
    @media(max-width:700px){.drawer{top:auto;height:55dvh;width:100%}.composer{bottom:12px}.bar{top:auto;bottom:12px}.drawer:not([hidden])~.bar{bottom:calc(55dvh + 8px)}} @media print{:host{display:none}}
  </style><div class="marks"></div><div class="hint" hidden>Tap an element to pin it. Tap elsewhere to add another.</div><section class="drawer" hidden><header><strong>Shelley</strong><button class="close" aria-label="Close chat">×</button></header><iframe title="Shelley chat"></iframe></section><div class="bar"><div class="grip" title="Drag toolbar">⠿</div><div class="actions"><button class="select" hidden>Select</button><button class="chat">Open chat</button></div></div><section class="composer" hidden><iframe title="Note for Shelley" allow="microphone"></iframe></section>`;
  document.body.append(host);
  const $ = s => root.querySelector(s);
  const bar = $('.bar'), select = $('.select'), drawer = $('.drawer'), composer = $('.composer');
  bar.append($('.hint'), composer);
  const clusterStyle = document.createElement('style');
  clusterStyle.textContent = `
    .bar .hint{display:none}
    .bar .composer{position:absolute;left:auto;right:0;top:calc(100% + 8px);bottom:auto;width:min(320px,calc(100vw - 24px));height:118px;border:1px solid #8884;border-radius:14px;background:Canvas;box-shadow:0 4px 18px #0002}

  `;
  root.append(clusterStyle);
  new ResizeObserver(() => {
    if (!bar.style.left) return;
    const r = bar.getBoundingClientRect();
    bar.style.left = Math.max(0, Math.min(r.left, innerWidth-r.width))+'px';
    bar.style.top = Math.max(0, Math.min(r.top, innerHeight-r.height))+'px';
  }).observe(bar);
  const chatFrame = drawer.querySelector('iframe'), frame = composer.querySelector('iframe');
  chatFrame.src = chatURL.href;
  let pins = [], picking = false, last = null;
  const pickCursor=document.createElement('style');pickCursor.textContent='html,body,body *{cursor:crosshair!important}';
  function focusNote(){frame.focus({preventScroll:true});frame.contentWindow.postMessage({type:'focus-note'},chatURL.origin)}
  let viewer; const session=crypto.randomUUID();
  const draftMode=()=>viewer?.contentWindow.postMessage({type:"live-pick",active:picking,page:location.pathname},chatURL.origin);
  if (chatID) {
    const live = document.createElement('button');
    live.textContent='Live changes: Off'; live.setAttribute('role','switch');live.setAttribute('aria-checked','false');
    $('.actions').prepend(live);

    const scrollLock=document.createElement('style');
    scrollLock.textContent='html,body{overflow:hidden!important}';
    const sendStyles=()=>{
      const styles={};
      for(const sheet of document.styleSheets){
        if(!sheet.href || new URL(sheet.href).origin!==location.origin)continue;
        try{styles[sheet.href]=Array.from(sheet.cssRules,r=>r.cssText).join('\n')}catch{}
      }
      viewer?.contentWindow.postMessage({type:'live-styles',base:document.baseURI,styles},chatURL.origin);
    };
    addEventListener('message',e=>{
      if(!viewer||e.source!==viewer.contentWindow||e.origin!==chatURL.origin)return;
      if(e.data==='live-ready')sendStyles();
      if(e.data?.type==='live-count' && picking){composer.hidden=!e.data.count;const r=bar.getBoundingClientRect();Object.assign(composer.style,{right:r.right<320?'auto':'0',left:r.right<320?'0':'auto',top:r.top<innerHeight/2?'calc(100% + 8px)':'auto',bottom:r.top<innerHeight/2?'auto':'calc(100% + 8px)'})}
      if(e.data==='pin-picked' && picking && !composer.hidden)focusNote();
      if(e.data==='live-painted'){draftMode();viewer.style.visibility='visible';if(!scrollLock.isConnected)document.head.append(scrollLock)}
    });
    function closeLive(){scrollLock.remove();viewer?.remove();viewer=null;live.textContent='Live changes: Off';live.setAttribute('aria-checked','false')}
    live.onclick=()=>{
      if(viewer){stopPicking(true);closeLive();return}
      stopPicking(true);
      viewer=document.createElement('iframe');viewer.title='Private draft preview';
      viewer.src=new URL('/edit-site/live.html?chat='+encodeURIComponent(chatID)+"&session="+session,chatURL.origin).href;
      viewer.style.cssText='position:fixed;inset:0;width:100%;height:100%;border:0;background:Canvas;pointer-events:auto;visibility:hidden';
      root.insertBefore(viewer,$('.marks'));live.textContent='Live changes: On';live.setAttribute('aria-checked','true');
    };

    queueMicrotask(()=>live.click());
    select.hidden = false;
    const url = new URL('/edit-site/composer.html', chatURL.origin);
    url.searchParams.set('chat', chatID);url.searchParams.set('session',session);
    url.searchParams.set('parent', location.origin);
    frame.src = url.href;
  }
  function selector(el) {
    const parts = [];
    while (el && el.nodeType === 1) {
      if (el.id) { parts.unshift('#' + CSS.escape(el.id)); break; }
      let part = el.localName;
      if (el.parentElement) part += ':nth-child(' + (Array.prototype.indexOf.call(el.parentElement.children, el) + 1) + ')';
      parts.unshift(part); el = el.parentElement;
    }
    return parts.join(' > ');
  }
  function data() {
    return pins.map((el, i) => {
      const r = el.getBoundingClientRect();
      return {pin:i + 1, selector:selector(el), tag:el.localName, id:el.id, text:(el.innerText || el.textContent || '').slice(0, 500), bounds:{x:r.x,y:r.y,width:r.width,height:r.height}};
    });
  }
  function sendPins() { if (chatID) frame.contentWindow.postMessage({type:'site-pins', page:location.pathname, viewport:{width:innerWidth,height:innerHeight}, pins:data()}, chatURL.origin); }
  function paint() {
    const marks = $('.marks'); marks.replaceChildren();
    pins = pins.filter(el => el.isConnected);
    if (!pins.length && !viewer) composer.hidden = true;
    pins.forEach((el, i) => {
      const r = el.getBoundingClientRect(), mark = document.createElement('div');
      mark.className = 'mark'; Object.assign(mark.style, {left:r.left+'px', top:r.top+'px', width:r.width+'px', height:r.height+'px'});
      const tag = document.createElement('div'); tag.className = 'tag'; tag.append(String(i + 1));
      const parent = el.parentElement;
      if (parent && parent !== document.documentElement && parent !== document.body && !pins.includes(parent)) {
        const expand = document.createElement('button'); expand.textContent = '↑ Expand'; expand.setAttribute('aria-label', `Expand pin ${i+1}`);
        expand.onclick = () => { pins[i] = parent; paint(); sendPins(); }; tag.append(expand);
      }
      const remove = document.createElement('button'); remove.textContent = '×'; remove.setAttribute('aria-label', `Remove pin ${i+1}`);
      remove.onclick = () => { pins.splice(i, 1); paint(); sendPins(); }; tag.append(remove); mark.append(tag); marks.append(mark);
    });
  }
  function stopPicking(clear) {
    picking = false; pickCursor.remove(); draftMode(); select.classList.remove('active'); select.setAttribute('aria-pressed','false'); $('.hint').hidden = true; composer.hidden = true;
    if (clear) { pins = []; paint(); sendPins(); }
  }
  select.onclick = () => {
    if (picking) { stopPicking(true); return; }
    picking = true; document.head.append(pickCursor); draftMode(); select.classList.add('active'); select.setAttribute('aria-pressed','true'); $('.hint').hidden = false; setChatOpen(false); composer.hidden = !pins.length; sendPins();
  };
  const chatButton = $('.chat');
  function focusChat(){chatFrame.focus({preventScroll:true});chatFrame.contentWindow.postMessage('site-focus-chat',chatURL.origin)}
  addEventListener('message',e=>{
    if(!drawer.hidden && e.origin===chatURL.origin && e.source===chatFrame.contentWindow && e.data==='site-chat-ready')focusChat();
  });
  function clearDrawer() {
    bar.style.translate='';
    if(drawer.hidden)return;
    const b=bar.getBoundingClientRect(), d=drawer.getBoundingClientRect();
    if(b.right<=d.left || b.left>=d.right || b.bottom<=d.top || b.top>=d.bottom)return;
    if(d.top>0 && d.top>=b.height+8)bar.style.translate=`0 ${d.top-8-b.bottom}px`;
    else bar.style.translate=`${Math.max(0,d.left-8-b.width)-b.left}px 0`;
  }
  addEventListener('resize',clearDrawer);
  function setChatOpen(open) {
    drawer.hidden = !open;
    chatButton.textContent = open ? 'Close chat' : 'Open chat';
    chatButton.setAttribute('aria-expanded', String(open));
    clearDrawer();
    if(open)focusChat();
  }
  setChatOpen(false);
  chatButton.onclick = () => { if (picking) stopPicking(false); setChatOpen(drawer.hidden); };
  $('.close').onclick = () => setChatOpen(false);
  document.addEventListener('click', e => {
    if (!picking || e.composedPath().includes(host)) return;
    const hit = e.target;
    if (!(hit instanceof Element) || hit === document.body || hit === document.documentElement) return;
    e.preventDefault(); e.stopImmediatePropagation();
    const now = performance.now(), i = last ? pins.indexOf(last.pin) : -1;
    let pin = hit;
    if (i >= 0 && last.hit === hit && now - last.time < 1200) {
      const parent = pins[i].parentElement;
      if (parent && parent !== document.body && parent !== document.documentElement && !pins.includes(parent)) pins[i] = parent;
      pin = pins[i];
    } else if (!pins.includes(hit) && pins.length < 9) pins.push(hit);
    composer.hidden=false; const r=bar.getBoundingClientRect();Object.assign(composer.style,{right:r.right<Math.min(320,innerWidth-24)?'auto':'0',left:r.right<Math.min(320,innerWidth-24)?'0':'auto',top:r.top<innerHeight/2?'calc(100% + 8px)':'auto',bottom:r.top<innerHeight/2?'auto':'calc(100% + 8px)'});last = {hit, pin, time:now}; paint(); sendPins();focusNote();
  }, true);
  document.addEventListener('keydown', e => { if (picking && e.key === 'Escape') { stopPicking(true); select.focus(); } });
  document.addEventListener('scroll', paint, true); addEventListener('resize', paint);
  frame.addEventListener('load', sendPins);
  addEventListener('message', e => {
    if (e.origin !== chatURL.origin || e.source !== frame.contentWindow) return;
    if (e.data?.type === 'composer-height' && Number.isFinite(e.data.height))
      composer.style.height = Math.max(48,Math.min(innerHeight-16,e.data.height+2))+'px';
    if (e.data?.type === 'site-ready') sendPins();
    if (['site-sent','site-cancel'].includes(e.data?.type)) stopPicking(true);
  });
  let drag;
  const grip = $('.grip');
  grip.onpointerdown = e => { if (e.button !== 0) return; const r = bar.getBoundingClientRect(); drag = [e.clientX-r.left,e.clientY-r.top]; grip.setPointerCapture(e.pointerId); };
  grip.onpointermove = e => { if (!drag) return; Object.assign(bar.style, {left:Math.max(0,Math.min(innerWidth-bar.offsetWidth,e.clientX-drag[0]))+'px',top:Math.max(0,Math.min(innerHeight-bar.offsetHeight,e.clientY-drag[1]))+'px',right:'auto',bottom:'auto'}); };
  grip.onlostpointercapture = () => { drag = null;clearDrawer(); };
})();
