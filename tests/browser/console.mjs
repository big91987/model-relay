import assert from 'node:assert/strict';
import {mkdir,readFile,writeFile} from 'node:fs/promises';
import {createHash} from 'node:crypto';
import zlib from 'node:zlib';
import {chromium} from 'playwright';
import {consoleFaults,upstreamDispatches} from './console-faults.mjs';
const origin=process.env.RELAY_CONSOLE_ORIGIN;
const selectedWidth=Number(process.env.RELAY_CONSOLE_WIDTH||0);
// 受控语音产物：与 tests/browser/console.go 的 speechAudioPayload 同一字节。
const speechAudioPayload='ID3\x04\x00\x00\x00\x00\x00\x00controlled-speech-mp3-bytes';
const consoleWidths=[1280,1440,390];
if(selectedWidth&&!consoleWidths.includes(selectedWidth))throw new Error('unsupported console viewport');
const browser=await chromium.launch({headless:true,args:['--autoplay-policy=no-user-gesture-required','--mute-audio']});

// 受控首帧图：确定性 PNG（zlib deflate + 手写 CRC），尺寸可参数化用于
// 合法（320×300）与非法（100×100）两条路径；字节不含任何敏感内容。
function crc32(buffer) {
  let table=crc32.table;
  if(!table) {
    table=crc32.table=[...Array(256)].map((_,n)=>{let c=n;for(let k=0;k<8;k++)c=c&1?0xedb88320^(c>>>1):c>>>1;return c>>>0;});
  }
  let crc=0xffffffff;
  for(const byte of buffer)crc=table[(crc^byte)&0xff]^(crc>>>8);
  return (crc^0xffffffff)>>>0;
}
function pngChunk(type,data) {
  const length=Buffer.alloc(4);length.writeUInt32BE(data.length);
  const body=Buffer.concat([Buffer.from(type),data]);
  const crc=Buffer.alloc(4);crc.writeUInt32BE(crc32(body));
  return Buffer.concat([length,body,crc]);
}
function makePng(width,height) {
  const ihdr=Buffer.alloc(13);
  ihdr.writeUInt32BE(width,0);ihdr.writeUInt32BE(height,4);
  ihdr[8]=8;ihdr[9]=2;ihdr[10]=0;ihdr[11]=0;ihdr[12]=0;
  const row=Buffer.alloc(1+width*3);
  const raw=[];
  for(let y=0;y<height;y++) {
    for(let x=0;x<width;x++){row[1+x*3]=(x*7)%256;row[2+x*3]=(y*11)%256;row[3+x*3]=((x+y)*13)%256;}
    raw.push(Buffer.from(row));
  }
  return Buffer.concat([
    Buffer.from([0x89,0x50,0x4e,0x47,0x0d,0x0a,0x1a,0x0a]),
    pngChunk('IHDR',ihdr),
    pngChunk('IDAT',zlib.deflateSync(Buffer.concat(raw))),
    pngChunk('IEND',Buffer.alloc(0)),
  ]);
}
let stage='start';
let diagnostics={};
let activePage;
async function keyboardSnapshot(page) {
  return page.evaluate(()=>{
    const editor=document.getElementById('editor'),active=document.activeElement;
    return {
      keyboard_editor_open:editor?.open===true,
      keyboard_focus_inside:!!active&&!!editor?.contains(active),
      keyboard_focus_body:!!active&&active===document.body,
      keyboard_focus_root:!!active&&active===document.documentElement,
      keyboard_document_focused:document.hasFocus()
    };
  });
}
async function keyboardJourney(page,width) {
  diagnostics.keyboard_focus_trace=[];
  const observe=async(phase,tabCount)=>diagnostics.keyboard_focus_trace.push({phase,tab_count:tabCount,...await keyboardSnapshot(page)});
  stage=`keyboard-dialog-${width}`;
  await page.getByRole('button',{name:'创建Key',exact:true}).click();
  stage=`keyboard-dialog-ready-${width}`;
  await page.locator('#editor').waitFor({state:'visible'});
  await observe('open',0);
  stage=`keyboard-first-tab-${width}`;
  await page.keyboard.press('Tab');
  await observe('tab',1);
  assert.ok(await page.evaluate(()=>document.getElementById('editor').contains(document.activeElement)));
  for(let index=0;index<12;index++) {
    stage=`keyboard-tab-cycle-${index+2}-${width}`;
    await page.keyboard.press('Tab');
    await observe('tab',index+2);
  }
  assert.ok(await page.evaluate(()=>document.getElementById('editor').contains(document.activeElement)));
  stage=`keyboard-escape-${width}`;
  await page.keyboard.press('Escape');
  await observe('escape',13);
  assert.equal(await page.locator('#editor').isVisible(),false);
  stage=`keyboard-return-focus-${width}`;
  await observe('return',13);
  assert.ok(await page.evaluate(()=>document.activeElement.textContent==='创建Key'));
}
async function consoleSnapshot(page) {
  return page.evaluate(()=>{
    const editor=document.getElementById('editor'),save=document.getElementById('editor-save'),callKey=document.getElementById('call-key');
    const selected=document.querySelector('#navigation [aria-current="page"]')?.dataset.page;
    const allowedPages=['overview','models','services','playground','videos','speech','keys','tenants','limits','usage','billing','records'];
    const notice=document.getElementById('notice')?.textContent??'',editorError=document.getElementById('editor-error')?.textContent??'';
    const modelSelect=document.getElementById('field-models');
    return {
      active_page:allowedPages.includes(selected)?selected:'unknown',editor_open:editor?.open===true,
      save_hidden:save?.hidden===true,save_disabled:save?.disabled===true,
      editor_invalid_controls:editor?.querySelectorAll('input:invalid,select:invalid,textarea:invalid').length??0,
      model_option_count:modelSelect?.options.length??0,model_selected_count:modelSelect?.selectedOptions.length??0,
      secret_control_count:document.querySelectorAll('[aria-label="一次性API Key"]').length,
      call_key_present:!!callKey,call_key_nonempty:!!callKey?.value,call_key_disabled:callKey?.disabled===true,
      call_invalid_controls:document.getElementById('call-form')?.querySelectorAll('input:invalid,textarea:invalid').length??0,
      call_output_text:document.getElementById('call-output')?.textContent??'',call_round_count:document.querySelectorAll('#call-output .round').length,call_model_value:document.getElementById('call-model')?.value??'',
      video_model_value:document.getElementById('video-model')?.value??null,video_prompt_length:(document.getElementById('video-prompt')?.value??'').length,video_duration:document.getElementById('video-duration')?.value??null,
      video_submit_disabled:document.querySelector('[data-video-submit]')?.disabled??null,video_busy:document.querySelector('[data-video-submit]')?.getAttribute('data-video-busy')??null,video_image_busy:document.querySelector('[data-video-submit]')?.getAttribute('data-video-image-busy')??null,
      video_form_error:document.querySelector('[data-video-form-error]')?.textContent??'',video_task_count:document.querySelectorAll('[data-video-task-id]').length,
      detail_open:document.getElementById('detail')?.open===true,
      dependency_failure:notice.startsWith('读取编辑依赖失败：'),action_failure:notice.startsWith('操作失败：'),
      write_failure:editorError.startsWith('操作失败：'),write_unknown:editorError.startsWith('写入结果未知，')
    };
  });
}
async function themeState(page) {
  return page.evaluate(()=>({
    theme:document.documentElement.getAttribute('data-theme'),
    mode:document.documentElement.getAttribute('data-theme-mode'),
    colorScheme:getComputedStyle(document.documentElement).colorScheme,
    storage:(()=>{try{return localStorage.getItem('model-relay.theme');}catch{return 'unavailable';}})()
  }));
}
async function expectTheme(page,theme,mode,label) {
  const state=await themeState(page);
  assert.deepEqual({theme:state.theme,mode:state.mode},{theme,mode},label);
  assert.equal(state.colorScheme,theme,`${label}: color-scheme`);
  return state;
}
// WCAG relative-luminance contrast over the effective opaque background chain.
async function contrastSamples(page,samples) {
  return page.evaluate(entries=>{
    const parse=value=>{
      const match=String(value).match(/rgba?\(([^)]+)\)/);
      if(!match)return null;
      const parts=match[1].split(/[ ,/]+/).filter(Boolean).map(Number);
      return {r:parts[0],g:parts[1],b:parts[2],a:parts.length>3?parts[3]:1};
    };
    const luminance=color=>{
      const channel=value=>{const v=value/255;return v<=0.03928?v/12.92:Math.pow((v+0.055)/1.055,2.4);};
      return 0.2126*channel(color.r)+0.7152*channel(color.g)+0.0722*channel(color.b);
    };
    const ratio=(a,b)=>{
      const first=luminance(a),second=luminance(b);
      const high=Math.max(first,second),low=Math.min(first,second);
      return Number(((high+0.05)/(low+0.05)).toFixed(2));
    };
    return entries.map(({name,selector,property='color'})=>{
      const element=document.querySelector(selector);
      if(!element)return {name,selector,missing:true};
      const style=getComputedStyle(element);
      const foreground=parse(style[property]);
      let background=null,node=element;
      while(node&&!background){
        const candidate=parse(getComputedStyle(node).backgroundColor);
        if(candidate&&candidate.a===1)background=candidate;
        node=node.parentElement;
      }
      if(!background)background={r:255,g:255,b:255,a:1};
      return {
        name,selector,foreground:style[property],
        background:`rgb(${background.r}, ${background.g}, ${background.b})`,
        ratio:foreground&&foreground.a===1?ratio(foreground,background):null
      };
    });
  },samples);
}
async function themeJourney(width) {
  const evidence={suite:'console-theme',width,result:'passed',provider:'controlled_http_not_supplier',checks:{},first_frame:[]};
  const viewport={width,height:900};
  const pageErrors=[];
  stage=`theme-login-${width}`;
  const context=await browser.newContext({viewport,colorScheme:'light'});
  const page=await context.newPage();
  page.on('pageerror',error=>pageErrors.push(String(error)));
  await page.goto(origin+'/admin/');
  await page.locator('#login-panel').waitFor({state:'visible'});
  assert.equal(await page.getByRole('radiogroup',{name:'主题'}).count(),1,'login page exposes exactly one theme group');
  for(const label of ['浅色','深色','跟随系统'])assert.equal(await page.getByRole('radio',{name:label}).count(),1);
  let state=await expectTheme(page,'light','system','login default follows light OS');
  assert.equal(state.storage,null,'loading must not persist a default');
  assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'theme picker must not overflow');
  evidence.checks.default_system_light=true;
  stage=`theme-switch-${width}`;
  await page.getByRole('radio',{name:'深色'}).check();
  state=await expectTheme(page,'dark','dark','explicit dark applies immediately');
  assert.equal(state.storage,'dark');
  assert.equal(await page.getByRole('radio',{name:'深色'}).isChecked(),true);
  evidence.checks.explicit_dark=true;
  stage=`theme-reload-${width}`;
  await page.reload();
  await page.locator('#login-panel').waitFor({state:'visible'});
  await expectTheme(page,'dark','dark','reload keeps dark');
  const second=await context.newPage();
  await second.goto(origin+'/admin/');
  await second.locator('#login-panel').waitFor({state:'visible'});
  await expectTheme(second,'dark','dark','same-origin new tab inherits dark');
  await second.close();
  evidence.checks.reload_and_reopen=true;
  stage=`theme-fresh-context-${width}`;
  const fresh=await browser.newContext({viewport,colorScheme:'dark'});
  const freshPage=await fresh.newPage();
  freshPage.on('pageerror',error=>pageErrors.push(String(error)));
  await freshPage.goto(origin+'/admin/');
  await freshPage.locator('#login-panel').waitFor({state:'visible'});
  await expectTheme(freshPage,'dark','system','fresh context follows dark OS');
  assert.equal(await freshPage.evaluate(()=>localStorage.getItem('model-relay.theme')),null);
  await freshPage.emulateMedia({colorScheme:'light'});
  await freshPage.waitForFunction(()=>document.documentElement.getAttribute('data-theme')==='light');
  await expectTheme(freshPage,'light','system','system mode follows live OS change');
  evidence.checks.system_listener_live=true;
  await freshPage.getByRole('radio',{name:'深色'}).check();
  await expectTheme(freshPage,'dark','dark','fixed dark selected');
  await freshPage.emulateMedia({colorScheme:'light'});
  await freshPage.waitForTimeout(100);
  await expectTheme(freshPage,'dark','dark','fixed mode ignores OS change');
  evidence.checks.fixed_mode_isolated=true;
  await fresh.close();
  stage=`theme-invalid-${width}`;
  const invalid=await browser.newContext({viewport,colorScheme:'light'});
  const invalidPage=await invalid.newPage();
  await invalidPage.addInitScript(()=>{try{localStorage.setItem('model-relay.theme','sepia');}catch{}});
  invalidPage.on('pageerror',error=>pageErrors.push(String(error)));
  await invalidPage.goto(origin+'/admin/');
  await invalidPage.locator('#login-panel').waitFor({state:'visible'});
  await expectTheme(invalidPage,'light','system','invalid stored value falls back to system');
  assert.equal(await invalidPage.evaluate(()=>localStorage.getItem('model-relay.theme')),'sepia','load must not rewrite an invalid value');
  evidence.checks.invalid_value=true;
  await invalid.close();
  stage=`theme-storage-failure-${width}`;
  const blocked=await browser.newContext({viewport,colorScheme:'light'});
  const blockedPage=await blocked.newPage();
  await blockedPage.addInitScript(()=>{
    Storage.prototype.getItem=function(){throw new Error('storage blocked');};
    Storage.prototype.setItem=function(){throw new Error('storage blocked');};
  });
  blockedPage.on('pageerror',error=>pageErrors.push(String(error)));
  await blockedPage.goto(origin+'/admin/');
  await blockedPage.locator('#login-panel').waitFor({state:'visible'});
  await expectTheme(blockedPage,'light','system','blocked storage defaults to system');
  await blockedPage.getByRole('radio',{name:'深色'}).check();
  await expectTheme(blockedPage,'dark','dark','blocked storage keeps the session choice');
  await blockedPage.reload();
  await blockedPage.locator('#login-panel').waitFor({state:'visible'});
  await expectTheme(blockedPage,'light','system','blocked storage does not persist');
  evidence.checks.storage_failure=true;
  await blocked.close();
  stage=`theme-first-frame-${width}`;
  const frames=[
    {name:'stored_dark_os_light',storage:'dark',os:'light',theme:'dark',mode:'dark'},
    {name:'stored_light_os_dark',storage:'light',os:'dark',theme:'light',mode:'light'},
    {name:'system_os_dark',storage:null,os:'dark',theme:'dark',mode:'system'},
    {name:'system_os_light',storage:null,os:'light',theme:'light',mode:'system'}
  ];
  for(const frame of frames){
    const frameContext=await browser.newContext({viewport,colorScheme:frame.os});
    const framePage=await frameContext.newPage();
    framePage.on('pageerror',error=>pageErrors.push(String(error)));
    await framePage.addInitScript(value=>{
      try{if(value===null)localStorage.removeItem('model-relay.theme');else localStorage.setItem('model-relay.theme',value);}catch{}
    },frame.storage);
    // Hold the module entry so the sample proves the pre-paint script alone
    // produced the root attributes while React had not mounted yet.
    let releaseEntry;
    const gate=new Promise(resolve=>{releaseEntry=resolve;});
    await framePage.route(/\/admin\/assets\/index-[^/]+\.js/,async route=>{await gate;await route.continue();});
    const response=await framePage.goto(origin+'/admin/',{waitUntil:'commit'});
    assert.equal(response.status(),200);
    await framePage.waitForFunction(()=>document.documentElement.getAttribute('data-theme-mode')!==null);
    const observed=await framePage.evaluate(()=>({
      theme:document.documentElement.getAttribute('data-theme'),
      mode:document.documentElement.getAttribute('data-theme-mode'),
      colorScheme:getComputedStyle(document.documentElement).colorScheme,
      root_children:document.getElementById('root')?.childElementCount??-1
    }));
    assert.deepEqual(
      {theme:observed.theme,mode:observed.mode,colorScheme:observed.colorScheme},
      {theme:frame.theme,mode:frame.mode,colorScheme:frame.theme},
      `first frame ${frame.name}`
    );
    assert.equal(observed.root_children,0,`React must not be mounted at first frame ${frame.name}`);
    evidence.first_frame.push({name:frame.name,expected:{theme:frame.theme,mode:frame.mode},observed,sampled_at:'goto commit, theme-init executed, module entry held',react_mounted:false});
    releaseEntry();
    await framePage.locator('#login-panel').waitFor({state:'visible'});
    await expectTheme(framePage,frame.theme,frame.mode,`after release ${frame.name}`);
    await frameContext.close();
  }
  evidence.checks.first_frame=true;
  await context.close();
  assert.deepEqual(pageErrors,[],'theme journey must not raise page errors');
  await writeFile(`test-results/theme-${width}.json`,JSON.stringify(evidence,null,2)+'\n');
  console.log(JSON.stringify({suite:'console-theme',width,result:'passed'}));
}
async function save(page,path,method='POST',status=201) {
  assert.equal(await page.locator('#editor-save').isEnabled(),true);
  const [acknowledgement]=await Promise.all([
    page.waitForResponse(response=>new URL(response.url()).pathname===path && response.request().method()===method),
    page.getByRole('button',{name:'保存',exact:true}).click()
  ]);
  diagnostics.write_status=acknowledgement.status();
  assert.equal(diagnostics.write_status,status);
  return acknowledgement;
}
async function navigate(page,title) { await page.locator('#navigation').getByRole('button',{name:title,exact:true}).click(); await page.locator('#page-title').filter({hasText:title}).waitFor(); await page.locator('#content').getByText('正在读取当前范围…').waitFor({state:'hidden'}); }
// 真实浏览器下载：等 Playwright download 事件并读取落盘字节，避免只靠
// 页面状态推断文件内容。
async function downloadMarkdown(page) {
  const [download]=await Promise.all([
    page.waitForEvent('download',{timeout:15000}),
    page.getByRole('button',{name:'导出 Markdown',exact:true}).click()
  ]);
  const file=await download.path();
  assert.ok(file,'markdown download must have a local path');
  const bytes=await readFile(file);
  return {name:download.suggestedFilename(),bytes,text:bytes.toString('utf8')};
}
// 空态与受控失败都不应产生下载事件；等待窗口后返回 true 表示确无文件。
async function noDownload(page,action) {
  const settled=page.waitForEvent('download',{timeout:750}).then(()=>false).catch(()=>true);
  await action();
  return settled;
}
// 读取服务端权威的在途计数。先校验响应形状，使服务端返回错误体或字段丢失时
// 抛出可归因的受控错误，而不是深层的 TypeError 丢掉最后观察值。
async function keyConcurrencyLimits(page,tenant,keyID) {
  return page.evaluate(async({tenant,keyID})=>{
    const response=await fetch(`/admin/api/tenants/${encodeURIComponent(tenant)}/keys/${encodeURIComponent(keyID)}/limits`,{credentials:'same-origin'});
    if(!response.ok)throw new Error('controlled key limits '+response.status);
    const value=await response.json();
    if(!value||typeof value.limits!=='object'||value.limits===null||typeof value.usage!=='object'||value.usage===null||typeof value.usage.concurrency!=='number')throw new Error('controlled key limits payload shape');
    return value;
  },{tenant,keyID});
}
async function waitForKeyConcurrency(page,tenant,keyID,want) {
  const deadline=Date.now()+5000;
  for(;;){const value=await keyConcurrencyLimits(page,tenant,keyID);if(value.usage.concurrency===want)return value;if(Date.now()>deadline)throw new Error('controlled key concurrency '+want+' not reached; last '+value.usage.concurrency);await new Promise(resolve=>setTimeout(resolve,50));}
}
// Both the public Bearer route and the console-authenticated selected-key route
// enter the same gateway; match either when waiting for or counting a call.
const gatewayPath=value=>{const path=new URL(value.url()).pathname;return path==='/v1/chat/completions'||path==='/admin/api/workspace/playground/chat/completions';};
async function interruptedEditorJourney(page,pressNav,write,width) {
  const pattern=/\/admin\/api\/tenants(?:\?[^#]*)?$/;
  let releaseReadback,readbackStarted,timeout;
  let held=false,writes=0,response;
  const onRequest=request=>{if(request.method()==='POST'&&new URL(request.url()).pathname==='/admin/api/upstreams')writes++;};
  const barrier=new Promise(resolve=>{releaseReadback=resolve;});
  const started=new Promise(resolve=>{readbackStarted=resolve;});
  let continuation=Promise.resolve();
  const handler=route=>{
    if(route.request().method()!=='GET'||held)return route.continue();
    held=true;diagnostics.readback_checkpoint_reached=true;readbackStarted();continuation=barrier.then(()=>route.continue());return continuation;
  };
  await page.route(pattern,handler);
  page.on('request',onRequest);
  try {
    response=await write();
    stage=`editor-held-readback-${width}`;
    diagnostics.readback_checkpoint_reached=held;
    await Promise.race([started,new Promise((resolve,reject)=>{timeout=setTimeout(()=>reject(new Error('controlled readback checkpoint not reached')),5000);})]);
    clearTimeout(timeout);
    stage=`editor-interrupted-navigation-${width}`;
    await pressNav('供应商与服务');
    await page.getByRole('button',{name:'接入服务',exact:true}).click();
    diagnostics.interrupted_editor_save_enabled=await page.locator('#editor-save').isEnabled();
    assert.equal(diagnostics.interrupted_editor_save_enabled,true);
    await page.getByRole('button',{name:'取消',exact:true}).click();
    assert.equal(writes,1);
  } finally {
    clearTimeout(timeout);releaseReadback();page.off('request',onRequest);
    try { await continuation; } finally { await page.unroute(pattern,handler); }
  }
  const evidence={suite:'console-editor-interruption',width,result:'passed',controlled_get_hold:true,new_editor_save_enabled:true,service_posts:writes,canceled_editor_posts:0};
  await writeFile(`test-results/editor-interruption-${width}.json`,JSON.stringify(evidence)+'\n');
  console.log(JSON.stringify(evidence));
  return response;
}
// Real playback sampling for the shared video preview. It starts playback with
// a pointer gesture on the player and then requires the media clock to move;
// element presence, a non-empty src or HTTP 200 never count as success.
async function expectVideoPlayback(page,{provider,taskId,width}){
  const artifactPath=`/admin/api/video-tasks/${taskId}/artifact`;
  const player=page.locator('#video-artifact-player');
  const artifactResponse=page.waitForResponse(response=>{
    const url=new URL(response.url());
    return url.origin===origin&&url.pathname===artifactPath&&response.request().method()==='GET';
  });
  await page.getByRole('button',{name:'预览',exact:true}).click();
  const response=await artifactResponse;
  assert.equal(response.status(),200,`${provider} artifact request succeeds`);
  await player.waitFor({state:'visible'});
  const source=await player.getAttribute('src');
  assert.ok(source,`${provider} preview assigns a media source`);
  const sourceURL=new URL(source,origin);
  assert.equal(sourceURL.origin,origin,`${provider} preview stays same-origin`);
  assert.equal(sourceURL.pathname,artifactPath,`${provider} preview uses only the authorized artifact endpoint`);
  await page.waitForFunction(()=>{
    const video=document.getElementById('video-artifact-player');
    return !!video&&video.readyState>=2&&video.videoWidth>0&&video.videoHeight>0&&Number.isFinite(video.duration)&&video.duration>0;
  },{timeout:20000});
  const loaded=await page.evaluate(()=>{
    const video=document.getElementById('video-artifact-player');
    return {readyState:video.readyState,width:video.videoWidth,height:video.videoHeight,duration:video.duration,error:video.error?{code:video.error.code,message:video.error.message}:null};
  });
  assert.equal(loaded.error,null,`${provider} media decodes without an element error`);
  assert.equal(loaded.width,160,`${provider} decodes the controlled width`);
  assert.equal(loaded.height,120,`${provider} decodes the controlled height`);
  assert.ok(loaded.duration>=3.5&&loaded.duration<=4.5,`${provider} reports the controlled duration`);
  // Click inside the picture, away from the native control bar, as a real user
  // gesture. No scripted play() fallback: a broken control path must surface.
  await player.click({position:{x:20,y:20}});
  await page.waitForFunction(()=>{
    const video=document.getElementById('video-artifact-player');
    return !!video&&!video.paused&&video.currentTime>0;
  },{timeout:10000});
  const t0=await page.evaluate(()=>{
    const video=document.getElementById('video-artifact-player');
    return {currentTime:video.currentTime,paused:video.paused,readyState:video.readyState};
  });
  await page.waitForTimeout(1600);
  const t1=await page.evaluate(()=>{
    const video=document.getElementById('video-artifact-player');
    return {currentTime:video.currentTime,paused:video.paused,readyState:video.readyState,error:video.error?{code:video.error.code,message:video.error.message}:null};
  });
  const delta=Number((t1.currentTime-t0.currentTime).toFixed(3));
  assert.ok(delta>=0.5,`${provider} playback advances at least 0.5 s (observed ${delta})`);
  assert.ok(t1.currentTime>=t0.currentTime,`${provider} playback never resets`);
  assert.equal(t1.paused,false,`${provider} keeps playing during sampling`);
  assert.ok(t1.readyState>=2,`${provider} keeps playable data during sampling`);
  assert.equal(t1.error,null,`${provider} reports no media error during playback`);
  const screenshot=`test-results/videos-preview-${provider}-${width}.png`;
  // Capture the playing element itself so the decoded frame (not just a
  // visible player box) is part of the evidence.
  await player.screenshot({path:screenshot});
  return {provider,task_id:taskId,artifact_path:artifactPath,artifact_status:response.status(),src_path:sourceURL.pathname,loaded,playback:{t0,t1,delta_seconds:delta},screenshot};
}

try {
  await mkdir('test-results',{recursive:true});
  for(const width of selectedWidth?[selectedWidth]:consoleWidths) {
    diagnostics={};
    const context=await browser.newContext({viewport:{width,height:900},acceptDownloads:true,colorScheme:'light'}),page=await context.newPage();
    activePage=page;
    // Collect the browser's own CSP violation reports: a preview that the
    // production policy blocks must fail the journey rather than pass on
    // element presence alone.
    await page.addInitScript(()=>{
      window.__mediaCspViolations=[];
      document.addEventListener('securitypolicyviolation',event=>{
        window.__mediaCspViolations.push({violated_directive:event.violatedDirective,effective_directive:event.effectiveDirective,blocked_uri:event.blockedURI,disposition:event.disposition});
      });
    });
    const cspViolations=async()=>page.evaluate(()=>window.__mediaCspViolations??[]);
    const clearCspViolations=async()=>page.evaluate(()=>{window.__mediaCspViolations=[];});
    const currentDiagnostics=diagnostics;
    currentDiagnostics.page_error_count=0;currentDiagnostics.request_failed_count=0;
    page.on('pageerror',()=>{currentDiagnostics.page_error_count++;});
    page.on('requestfailed',()=>{currentDiagnostics.request_failed_count++;});
    page.on('response',response=>{
      const path=new URL(response.url()).pathname,method=response.request().method();
      if(method==='GET'&&path==='/admin/api/catalog')currentDiagnostics.catalog_status=response.status();
      if(method==='GET'&&/^\/admin\/api\/tenants\/[^/]+\/members$/.test(path))currentDiagnostics.members_status=response.status();
      if(method==='POST'&&/^\/admin\/api\/tenants\/[^/]+\/keys$/.test(path))currentDiagnostics.key_create_status=response.status();
      if(method==='POST'&&path==='/v1/chat/completions')currentDiagnostics.call_status=response.status();
      if(method==='GET'&&/^\/admin\/api\/workspace\/requests\/[^/]+$/.test(path))currentDiagnostics.request_detail_status=response.status();
      if(path==='/admin/api/model-favorites'||path.startsWith('/admin/api/model-favorites/'))currentDiagnostics['favorites_'+method.toLowerCase()+'_status']=response.status();
    });
    const pressNav=async title=>{if(width===390&&await page.locator('#sidebar').evaluate(element=>!element.classList.contains('open')))await page.getByRole('button',{name:'菜单',exact:true}).click();await navigate(page,title);};
    stage=`login-${width}`;const bootstrap=await page.goto(origin+'/admin/');const cspHeader=bootstrap?.headers()['content-security-policy']??'';for(const directive of ["default-src 'self'","script-src 'self'","style-src 'self'","connect-src 'self'","frame-ancestors 'none'","object-src 'none'","base-uri 'none'","form-action 'self'"])assert.ok(cspHeader.includes(directive),`console CSP keeps ${directive}`);assert.ok(!/unsafe-inline|unsafe-eval|media-src\s+\*/.test(cspHeader),'console CSP does not widen script or media sources');assert.ok(!/data:|blob:/.test(cspHeader),'console CSP does not allow data/blob sources');await page.locator('#login-panel').waitFor({state:'visible'});await page.screenshot({path:`test-results/login-${width}.png`,fullPage:true});await page.getByLabel('账号',{exact:true}).fill('admin');await page.getByLabel('密码',{exact:true}).fill(process.env.RELAY_CONSOLE_PASSWORD);await page.getByRole('button',{name:'登录',exact:true}).click();await page.locator('#workspace').waitFor({state:'visible'});
    const videoPlaybackEvidence={suite:'console-video-playback',width,result:'pending',provider:'controlled_http_not_supplier',csp_header:cspHeader,sample:{},samples:[],screenshots:[],csp_violations:[],authorization:{}};
    stage=`overview-nav-${width}`;await page.screenshot({path:`test-results/overview-nav-${width}.png`,fullPage:true});
    stage=`logout-style-${width}`;
    const logoutButton=page.locator('#logout');
    assert.deepEqual(await logoutButton.evaluate(element=>{const style=getComputedStyle(element);return {background:style.backgroundColor,color:style.color};}),{background:'rgb(255, 241, 242)',color:'rgb(159, 18, 57)'});
    await logoutButton.hover();
    assert.equal(await logoutButton.evaluate(element=>getComputedStyle(element).backgroundColor),'rgb(255, 228, 230)');
    await page.mouse.move(0,0);
    assert.equal(await logoutButton.evaluate(element=>getComputedStyle(element).backgroundColor),'rgb(255, 241, 242)');
    await page.keyboard.press('Tab');
    await logoutButton.evaluate(element=>element.focus());
    assert.deepEqual(await logoutButton.evaluate(element=>({focus_visible:element.matches(':focus-visible'),outline:getComputedStyle(element).outlineStyle,background:getComputedStyle(element).backgroundColor})),{focus_visible:true,outline:'solid',background:'rgb(255, 241, 242)'});
    await logoutButton.evaluate(element=>element.blur());
    assert.deepEqual(await page.locator('#nav-toggle').evaluate(element=>{const style=getComputedStyle(element);return {background:style.backgroundColor,color:style.color};}),{background:'rgb(255, 255, 255)',color:'rgb(51, 71, 102)'});
    stage=`nav-toggle-${width}`;
    const navToggle=page.locator('#nav-toggle');
    if(width===390) {
      await navToggle.click();
      assert.deepEqual(await navToggle.evaluate(element=>({expanded:element.getAttribute('aria-expanded'),background:getComputedStyle(element).backgroundColor})),{expanded:'true',background:'rgb(234, 240, 251)'});
      await navToggle.hover();
      assert.equal(await navToggle.evaluate(element=>getComputedStyle(element).backgroundColor),'rgb(234, 240, 251)');
      await page.mouse.move(0,0);
      await page.keyboard.press('Tab');
      await navToggle.evaluate(element=>element.focus());
      assert.deepEqual(await navToggle.evaluate(element=>({focus_visible:element.matches(':focus-visible'),outline:getComputedStyle(element).outlineStyle,background:getComputedStyle(element).backgroundColor})),{focus_visible:true,outline:'solid',background:'rgb(234, 240, 251)'});
      await navToggle.evaluate(element=>element.blur());
      await navToggle.click();
      await page.mouse.move(0,0);
      assert.deepEqual(await navToggle.evaluate(element=>({expanded:element.getAttribute('aria-expanded'),background:getComputedStyle(element).backgroundColor})),{expanded:'false',background:'rgb(255, 255, 255)'});
      await navToggle.click();
      assert.equal(await navToggle.evaluate(element=>element.getAttribute('aria-expanded')),'true');
      await page.mouse.move(0,0);
      await pressNav('工作台');
      assert.deepEqual(await navToggle.evaluate(element=>({expanded:element.getAttribute('aria-expanded'),background:getComputedStyle(element).backgroundColor})),{expanded:'false',background:'rgb(255, 255, 255)'});
    } else {
      assert.equal(await navToggle.evaluate(element=>getComputedStyle(element).display),'none');
    }
    stage=`refresh-style-${width}`;
    const refreshButton=page.locator('#refresh');
    assert.equal(await refreshButton.evaluate(element=>getComputedStyle(element).backgroundColor),'rgb(255, 255, 255)');
    await refreshButton.hover();
    assert.equal(await refreshButton.evaluate(element=>getComputedStyle(element).backgroundColor),'rgb(231, 239, 255)');
    await page.mouse.move(0,0);
    assert.equal(await refreshButton.evaluate(element=>getComputedStyle(element).backgroundColor),'rgb(255, 255, 255)');
    await page.keyboard.press('Tab');
    await refreshButton.evaluate(element=>element.focus());
    assert.deepEqual(await refreshButton.evaluate(element=>({focus_visible:element.matches(':focus-visible'),outline:getComputedStyle(element).outlineStyle,background:getComputedStyle(element).backgroundColor})),{focus_visible:true,outline:'solid',background:'rgb(255, 255, 255)'});
    await refreshButton.evaluate(element=>element.blur());
    stage=`refresh-click-${width}`;
    const beforeRefresh=page.url();
    const refreshRead=page.waitForResponse(response=>response.request().method()==='GET'&&new URL(response.url()).pathname==='/admin/api/tenants');
    await refreshButton.click();
    assert.equal((await refreshRead).status(),200);
    assert.equal(page.url(),beforeRefresh);
    await page.locator('#content').getByText('正在读取当前范围…').waitFor({state:'hidden'});
    stage=`nav-marker-${width}`;
    const navMarker=async()=>{
      if(width===390)await page.getByRole('button',{name:'菜单',exact:true}).click();
      return page.evaluate(()=>[...document.querySelectorAll('#navigation button')].map(button=>{const marker=getComputedStyle(button,'::before'),rect=button.getBoundingClientRect();return {page:button.dataset.page,current:button.getAttribute('aria-current'),content:marker.content,background:marker.backgroundColor,width:marker.width,box:{x:rect.x,width:rect.width}};}));
    };
    const overview=await navMarker();
    assert.equal(overview.filter(item=>item.current==='page').length,1);
    const active=overview.find(item=>item.current==='page');
    assert.equal(active.page,'overview');
    assert.deepEqual({content:active.content,background:active.background,width:active.width},{content:'""',background:'rgb(62, 103, 178)',width:'3px'});
    for(const item of overview.filter(item=>item.current!=='page'))assert.equal(item.content,'none');
    await page.keyboard.press('Tab');
    const overviewButton=page.locator('#navigation').getByRole('button',{name:'工作台',exact:true});
    await overviewButton.evaluate(element=>element.focus());
    assert.deepEqual(await overviewButton.evaluate(element=>({focus_visible:element.matches(':focus-visible'),outline:getComputedStyle(element).outlineStyle})),{focus_visible:true,outline:'solid'});
    await overviewButton.evaluate(element=>element.blur());
    stage=`nav-marker-switch-${width}`;
    await pressNav('租户与成员');
    const switched=await navMarker();
    assert.equal(switched.filter(item=>item.current==='page').length,1);
    const moved=switched.find(item=>item.current==='page');
    assert.equal(moved.page,'tenants');
    assert.deepEqual({content:moved.content,background:moved.background,width:moved.width},{content:'""',background:'rgb(62, 103, 178)',width:'3px'});
    assert.equal(switched.find(item=>item.page==='overview').content,'none');
    for(const item of switched.filter(item=>item.current!=='page'))assert.equal(item.content,'none');
    assert.deepEqual(switched.map(item=>({x:item.box.x,width:item.box.width})),overview.map(item=>({x:item.box.x,width:item.box.width})));
    stage=`tenant-${width}`;await pressNav('租户与成员');await page.getByRole('button',{name:'创建租户',exact:true}).click();await page.getByLabel('租户名称').fill('Team '+width);const created=await save(page,'/admin/api/tenants');const tenant=(await created.json()).id;await page.getByLabel('当前租户').selectOption(tenant);
    stage=`service-create-${width}`;await pressNav('供应商与服务');await page.getByRole('button',{name:'接入服务',exact:true}).click();await page.getByLabel('服务名称').fill('Controlled '+width);await page.getByLabel('兼容API基础地址').fill(process.env.RELAY_CONSOLE_UPSTREAM);await page.getByLabel('上游凭据（编辑留空保留同地址原值）').fill('controlled-console-upstream');const upstreamResponse=await interruptedEditorJourney(page,pressNav,()=>save(page,'/admin/api/upstreams'),width);const upstream=(await upstreamResponse.json()).id;
    stage=`service-check-http-${width}`;
    const row=page.getByRole('row').filter({hasText:'Controlled '+width});const checked=page.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/upstreams/${upstream}/check`);await row.getByRole('button',{name:'核验',exact:true}).click();
    const checkResponse=await checked,checkInput=checkResponse.request().postDataJSON();
    diagnostics.check_status=checkResponse.status();
    diagnostics.check_revision_present=Number.isSafeInteger(checkInput?.expected_execution_revision)&&checkInput.expected_execution_revision>0;
    assert.equal(diagnostics.check_status,200);
    stage=`service-check-contract-${width}`;
    const checkResult=await checkResponse.json();
    diagnostics.check_success=checkResult.state==='success';
    diagnostics.check_applicable=checkResult.applicable===true;
    diagnostics.check_revision_matches=checkResult.execution_revision===checkInput.expected_execution_revision;
    assert.equal(diagnostics.check_revision_present,true);assert.equal(diagnostics.check_success,true);assert.equal(diagnostics.check_applicable,true);assert.equal(diagnostics.check_revision_matches,true);
    stage=`detail-close-style-${width}`;
    const detailClose=page.locator('#detail-close');
    assert.equal(await detailClose.evaluate(element=>getComputedStyle(element).backgroundColor),'rgb(255, 255, 255)');
    await detailClose.hover();
    assert.equal(await detailClose.evaluate(element=>getComputedStyle(element).backgroundColor),'rgb(231, 239, 255)');
    await page.mouse.move(0,0);
    assert.equal(await detailClose.evaluate(element=>getComputedStyle(element).backgroundColor),'rgb(255, 255, 255)');
    await page.keyboard.press('Tab');
    await detailClose.evaluate(element=>element.focus());
    assert.deepEqual(await detailClose.evaluate(element=>({focus_visible:element.matches(':focus-visible'),outline:getComputedStyle(element).outlineStyle,background:getComputedStyle(element).backgroundColor})),{focus_visible:true,outline:'solid',background:'rgb(255, 255, 255)'});
    await detailClose.evaluate(element=>element.blur());
    stage=`service-check-dialog-${width}`;await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    stage=`model-dialog-${width}`;await pressNav('模型托管');await page.getByRole('button',{name:'接入模型',exact:true}).click();
    stage=`model-fields-${width}`;await page.getByLabel('能力类型',{exact:true}).waitFor();assert.equal(await page.getByLabel('能力类型',{exact:true}).inputValue(),'chat');await page.getByLabel('公共模型名',{exact:true}).fill('model-'+width);await page.getByLabel('服务',{exact:true}).selectOption(String(upstream));
    diagnostics.remote_label_matches=await page.getByLabel('远端模型名',{exact:true}).count();assert.equal(diagnostics.remote_label_matches,1);
    await page.getByLabel('远端模型名',{exact:true}).fill('controlled-model');
    stage=`model-create-http-${width}`;await save(page,'/admin/api/models');
    // 从服务导入：先以错误凭据读取并确认零写入，再通过正式服务编辑修正
    // 凭据后重试成功；覆盖勾选、改别名、选能力类型、重复导入 skip、长模型名，
    // 以及非法默认别名由服务端逐项拒绝后再修正重试（面板不复述命名规则）。
    const importLong='controlled-embedding-very-long-name-abcdefghijklmnopqrstuvwxyz-0123456789-ABCDEFGHIJKLMNOPQRSTUVWXYZ';
    stage=`model-import-fail-service-${width}`;await pressNav('供应商与服务');await page.getByRole('button',{name:'接入服务',exact:true}).click();await page.getByLabel('服务名称').fill('Import fail '+width);await page.getByLabel('兼容API基础地址').fill(process.env.RELAY_CONSOLE_UPSTREAM);await page.getByLabel('上游凭据（编辑留空保留同地址原值）').fill('wrong-import-credential');const failServiceResponse=await save(page,'/admin/api/upstreams');const failUpstream=(await failServiceResponse.json()).id;
    stage=`model-import-read-rejected-${width}`;await pressNav('模型托管');const modelsBeforeFailure=(await (await page.request.get(origin+'/admin/api/models')).json()).data.length;await page.getByRole('button',{name:'从服务导入',exact:true}).click();await page.getByLabel('服务',{exact:true}).selectOption({label:'Import fail '+width});await page.getByRole('button',{name:'读取模型列表',exact:true}).click();await page.locator('#content').getByText(/读取失败：/).waitFor();assert.ok((await page.locator('#content').textContent()).includes('上游拒绝请求'),'rejected read keeps the Chinese error code meaning');assert.equal((await (await page.request.get(origin+'/admin/api/models')).json()).data.length,modelsBeforeFailure,'failed read must not write models');assert.equal(await page.getByRole('button',{name:'读取模型列表',exact:true}).isEnabled(),true,'failed read stays retryable');await page.getByRole('button',{name:'关闭导入面板',exact:true}).click();
    stage=`model-import-fix-service-${width}`;await pressNav('供应商与服务');const failRow=page.getByRole('row').filter({hasText:'Import fail '+width});await failRow.getByRole('button',{name:'编辑',exact:true}).click();await page.getByLabel('上游凭据（编辑留空保留同地址原值）').fill('controlled-console-upstream');await save(page,`/admin/api/upstreams/${failUpstream}`,'PATCH',200);
    stage=`model-import-read-${width}`;await pressNav('模型托管');await page.getByRole('button',{name:'从服务导入',exact:true}).click();await page.getByLabel('服务',{exact:true}).selectOption({label:'Import fail '+width});await page.getByRole('radio',{name:/文本向量（embeddings）/}).check();const listingResponse=page.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/upstreams/${failUpstream}/models`&&response.request().method()==='POST');await page.getByRole('button',{name:'读取模型列表',exact:true}).click();const listing=await (await listingResponse).json();assert.equal(listing.data.length,4,'controlled upstream must expose the full listing');assert.ok(listing.data.includes(importLong));assert.ok(listing.data.includes('vendor/model:beta-1'));
    stage=`model-import-select-${width}`;const importTable=page.locator('section[aria-label="从服务导入模型"] table').first();const longRow=importTable.getByRole('row').filter({hasText:importLong});await longRow.waitFor();assert.equal(await longRow.getByLabel(`别名 ${importLong}`,{exact:true}).inputValue(),importLong);const invalidAliasRow=importTable.getByRole('row').filter({hasText:'vendor/model:beta-1'});assert.equal(await invalidAliasRow.getByLabel('选择 vendor/model:beta-1',{exact:true}).isEnabled(),true,'the panel must not pre-block server-owned naming rules');for(const remote of [importLong,'controlled.embedding_v2-alpha','vendor/model:beta-1','controlled-model'])await page.getByLabel('选择 '+remote,{exact:true}).click();await page.screenshot({path:`test-results/model-import-panel-${width}.png`,fullPage:true});
    stage=`model-import-submit-${width}`;const importResponse=page.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/upstreams/${failUpstream}/import-models`&&response.request().method()==='POST');await page.getByRole('button',{name:'导入所选模型',exact:true}).click();const importedBatch=await (await importResponse).json();assert.equal(importedBatch.kind,'embeddings');assert.equal(importedBatch.imported,3,'valid selections import without rolling back on a failed item');assert.equal(importedBatch.failed,1);assert.equal(importedBatch.results.find(result=>result.remote_model==='vendor/model:beta-1').code,'invalid_model','the server owns alias validation');await page.getByText('导入结果 · 文本向量（embeddings）',{exact:true}).waitFor();assert.equal(await page.getByText('已创建公共模型与单候选',{exact:true}).count(),3,'every imported item has a result row');await page.getByText(/公共模型别名不合法/).waitFor();await page.locator('section[aria-label="从服务导入模型"]').screenshot({path:`test-results/model-import-results-${width}.png`});
    stage=`model-import-fix-alias-${width}`;await invalidAliasRow.getByLabel('别名 vendor/model:beta-1',{exact:true}).fill('vendor-model-beta-1');await page.getByLabel('选择 vendor/model:beta-1',{exact:true}).click();const retryImportResponse=page.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/upstreams/${failUpstream}/import-models`&&response.request().method()==='POST');await page.getByRole('button',{name:'导入所选模型',exact:true}).click();const retriedBatch=await (await retryImportResponse).json();assert.equal(retriedBatch.imported,1,'a corrected alias imports on retry');assert.equal(retriedBatch.failed,0);
    stage=`model-import-protocol-${width}`;await page.waitForFunction(alias=>{const table=document.querySelector('#content table');return !!table&&table.textContent.includes(alias)&&table.textContent.includes('Embeddings 文本向量');},importLong);const modelsTable=page.locator('#content table').first();const importedRow=modelsTable.getByRole('row').filter({hasText:importLong});assert.ok((await importedRow.textContent()).includes('Embeddings 文本向量'),'imported embeddings must not display Chat Completions');assert.ok((await modelsTable.getByRole('row').filter({hasText:'vendor-model-beta-1'}).textContent()).includes('Embeddings 文本向量'));
    stage=`model-import-replay-${width}`;await page.getByLabel('选择 '+importLong,{exact:true}).click();const replayResponse=page.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/upstreams/${failUpstream}/import-models`&&response.request().method()==='POST');await page.getByRole('button',{name:'导入所选模型',exact:true}).click();const replayedBatch=await (await replayResponse).json();assert.equal(replayedBatch.skipped,1,'repeat import must converge to a skip');assert.equal(replayedBatch.imported,0);await page.getByText(`已通过别名 ${importLong} 导入`,{exact:true}).waitFor();await page.getByRole('button',{name:'关闭导入面板',exact:true}).click();
    stage=`model-grants-dialog-${width}`;const modelRow=page.getByRole('row').filter({hasText:'model-'+width});await modelRow.getByRole('button',{name:'租户授权',exact:true}).click();await page.getByLabel('允许使用此模型的租户',{exact:true}).selectOption([tenant]);
    stage=`model-grants-http-${width}`;await save(page,`/admin/api/models/model-${width}/tenant-grants`,'PUT',200);
    stage=`price-${width}`;await pressNav('定价与账单');const priceRow=page.getByRole('row').filter({hasText:'model-'+width});await priceRow.getByRole('button',{name:'发布新价',exact:true}).click();await page.getByLabel('服务ID',{exact:true}).fill(String(upstream));for(const label of ['供应商输入成本','供应商输出成本','租户输入价格','租户输出价格'])await page.getByLabel(label+'（微美元 / 百万Token）').fill('1000000');await save(page,`/admin/api/models/model-${width}/prices`);
    stage=`key-navigation-${width}`;await pressNav('API Keys');
    stage=`key-dialog-${width}`;await page.getByRole('button',{name:'创建Key',exact:true}).click();
    stage=`key-fields-${width}`;await page.getByLabel('名称',{exact:true}).fill('Application '+width);await page.getByLabel('应用',{exact:true}).fill('Controlled browser');
    stage=`key-model-selection-${width}`;await page.getByLabel('模型授权（可多选）').selectOption(['model-'+width]);
    const issuance=page.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/tenants/${tenant}/keys`&&response.request().method()==='POST');
    stage=`key-create-http-${width}`;await save(page,`/admin/api/tenants/${tenant}/keys`);const issued=await (await issuance).json();
    diagnostics.issuance_has_secret=typeof issued.key==='string'&&issued.key.length>0;diagnostics.issuance_has_id=typeof issued.id==='string'&&issued.id.length>0;
    stage=`key-secret-dialog-${width}`;await page.getByLabel('一次性API Key').waitFor();assert.equal(await page.getByLabel('一次性API Key').getAttribute('type'),'password');
    stage=`key-secret-transfer-${width}`;await page.getByRole('button',{name:'显式用于调用测试'}).click();await page.locator('#call-key').waitFor();
    stage=`key-call-fields-${width}`;await page.getByLabel('公共模型名',{exact:true}).selectOption('model-'+width);await page.getByLabel('消息',{exact:true}).fill('controlled browser input');
    stage=`key-secret-transfer-value-${width}`;await page.waitForFunction(()=>!!document.getElementById('call-key')?.value);assert.equal(await page.evaluate(secret=>document.getElementById('call-key')?.value===secret,issued.key),true);
    const generation=page.waitForResponse(response=>new URL(response.url()).pathname==='/v1/chat/completions');
    stage=`key-call-http-${width}`;await page.getByRole('button',{name:'发送',exact:true}).click();const response=await generation;diagnostics.call_status=response.status();assert.equal(diagnostics.call_status,200);const requestID=response.headers()['x-request-id'];assert.ok(requestID);
    stage=`key-request-detail-action-${width}`;await page.getByRole('button',{name:'查看同Request ID日志'}).click();
    stage=`key-request-detail-visible-${width}`;await page.locator('#detail-title').filter({hasText:requestID}).waitFor();await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    stage=`sse-${width}`;await pressNav('调用测试');await page.getByLabel('应用API Key（不会保存）').fill(issued.key);await page.getByLabel('公共模型名',{exact:true}).selectOption('model-'+width);await page.getByLabel('消息',{exact:true}).fill('controlled stream input');await page.getByLabel('SSE流式',{exact:true}).check();await page.screenshot({path:`test-results/playground-form-${width}.png`,fullPage:true});const streamed=page.waitForResponse(response=>new URL(response.url()).pathname==='/v1/chat/completions');await page.getByRole('button',{name:'发送',exact:true}).click();assert.equal((await streamed).status(),200);await page.locator('#call-output').filter({hasText:'controlled SSE response'}).waitFor();await page.screenshot({path:`test-results/playground-called-${width}.png`,fullPage:true});await page.getByRole('button',{name:'查看同Request ID日志'}).click();await page.locator('#detail-title').waitFor();await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    stage=`cancel-${width}`;await pressNav('调用测试');
    await page.getByLabel('应用API Key（不会保存）').fill(issued.key);
    await page.getByLabel('公共模型名',{exact:true}).selectOption('model-'+width);
    await page.getByLabel('消息',{exact:true}).fill('controlled cancel input');
    await page.getByLabel('SSE流式',{exact:true}).check();
    await page.getByRole('button',{name:'发送',exact:true}).click();
    await page.locator('#call-output').filter({hasText:'controlled SSE response'}).waitFor();
    // 首个增量可见且流未结束：导出应标注真实生成中状态，不写后续内容或占位。
    stage=`playground-export-pending-${width}`;
    const pendingExport=await downloadMarkdown(page);
    assert.ok(pendingExport.text.includes('**模型**\n\ncontrolled SSE response'));
    assert.ok(pendingExport.text.includes('> 状态：生成中'));
    assert.ok(!pendingExport.text.includes('> 状态：已停止'));
    assert.ok(!pendingExport.text.includes('正在调用'));
    assert.ok(!pendingExport.text.includes('（无文本输出）'));
    assert.ok(!pendingExport.text.includes('tokens'));
    diagnostics.playground_export_pending=true;
    await page.getByRole('button',{name:'停止本地接收（费用可能待确认）',exact:true}).click();
    await page.locator('#call-output').filter({hasText:'已停止本地接收'}).waitFor();
    stage=`playground-export-stopped-${width}`;
    const stoppedExport=await downloadMarkdown(page);
    assert.ok(stoppedExport.text.includes('**模型**\n\ncontrolled SSE response'));
    assert.ok(stoppedExport.text.includes('> 状态：已停止（费用可能待确认）'));
    assert.ok(!stoppedExport.text.includes('生成中'));
    assert.ok(!stoppedExport.text.includes('tokens'));
    diagnostics.playground_export_stopped=true;
    await page.getByRole('button',{name:'查看同Request ID日志'}).click();await page.locator('#detail-title').waitFor();await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    stage=`key-concurrency-limits-${width}`;
    await pressNav('配额与预算');
    const keyCard=()=>page.locator('.card').filter({hasText:'Application '+width});
    await keyCard().getByRole('button',{name:'调整Key限额',exact:true}).click();
    await page.getByLabel('在途请求上限',{exact:true}).fill('2');
    // The canceled SSE above releases its slot only when the server-side
    // handler observes the disconnect. Poll the authoritative count to zero
    // before saving: the edit() success path snapshots the rendered summary
    // from a single one-shot GET, so that render must run after the slot is
    // actually free, otherwise the card would keep showing a stale held slot.
    await waitForKeyConcurrency(page,tenant,issued.id,0);
    await save(page,`/admin/api/tenants/${tenant}/keys/${issued.id}/limits`,'PUT',200);
    await keyCard().getByText('在途请求上限 2 / 当前在途 0').first().waitFor();
    await pressNav('API Keys');
    const keyRow=()=>page.getByRole('row').filter({hasText:'Application '+width});
    await keyRow().getByRole('cell',{name:'0 / 2',exact:true}).waitFor();
    stage=`key-concurrency-zero-${width}`;
    await pressNav('配额与预算');
    await keyCard().getByRole('button',{name:'调整Key限额',exact:true}).click();
    await page.getByLabel('在途请求上限',{exact:true}).fill('0');
    await save(page,`/admin/api/tenants/${tenant}/keys/${issued.id}/limits`,'PUT',200);
    await keyCard().getByText('在途请求上限 0 / 当前在途 0').first().waitFor();
    await pressNav('API Keys');
    await keyRow().getByRole('cell',{name:'0 / 0',exact:true}).waitFor();
    // Count the gateway calls this page actually issues: one denied action must
    // send exactly one request and never retry behind the user's back.
    let gatewayRequests=0;
    page.on('request',request=>{if(gatewayPath(request))gatewayRequests++;});
    stage=`key-concurrency-denied-${width}`;
    await pressNav('调用测试');
    await page.getByLabel('应用API Key（不会保存）').fill(issued.key);
    await page.getByLabel('公共模型名',{exact:true}).selectOption('model-'+width);
    await page.getByLabel('消息',{exact:true}).fill('controlled concurrency input');
    const streaming=page.getByLabel('SSE流式',{exact:true});
    const beforeDenied=await upstreamDispatches(page);
    // Resolve the response wait and the click together so a click failure
    // surfaces immediately instead of leaving a dangling waitForResponse.
    const beforeManualRequests=gatewayRequests;
    let keyDeniedCall=(await Promise.all([page.waitForResponse(gatewayPath),page.getByRole('button',{name:'发送',exact:true}).click()]))[0];
    assert.equal(gatewayRequests-beforeManualRequests,1,'a denied manual call must send exactly one gateway request');
    assert.equal(keyDeniedCall.status(),429);
    const keyDeniedID=keyDeniedCall.headers()['x-request-id'];assert.ok(keyDeniedID);
    await page.locator('#call-output').filter({hasText:'在途请求已达上限（该 API Key）。'}).waitFor();
    let keyDeniedText=await page.locator('#call-output').textContent();assert.ok(keyDeniedText.includes('错误码：key_concurrency_exceeded'));assert.ok(keyDeniedText.includes('Request ID：'+keyDeniedID));
    assert.equal(await upstreamDispatches(page),beforeDenied);
    await page.getByRole('button',{name:'查看同Request ID日志'}).click();
    await page.locator('#detail-title').filter({hasText:keyDeniedID}).waitFor();
    await page.locator('#detail-content').getByText('已拒绝',{exact:true}).first().waitFor();
    await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    // The selected-key SSE source resolves to the same application key, so it
    // must hit the same slot instead of bypassing the cap.
    stage=`key-concurrency-denied-sse-${width}`;
    await page.getByRole('radio',{name:'选择已有 Key'}).click();
    await page.locator('#call-key-select option[value="'+issued.id+'"]').waitFor({state:'attached'});
    await page.getByLabel('已有 Key',{exact:true}).selectOption(issued.id);
    await page.locator('#call-model option[value="model-'+width+'"]').waitFor({state:'attached'});
    await page.getByLabel('公共模型名',{exact:true}).selectOption('model-'+width);
    await streaming.check();
    // send() clears the message after every attempt, and the message field is
    // required: refill it so the selected-key SSE attempt is a real gateway
    // call rather than a browser-local validation stop (which would leave
    // waitForResponse dangling and falsely blame the server).
    await page.getByLabel('消息',{exact:true}).fill('controlled concurrency input');
    const beforeSelectedRequests=gatewayRequests;
    keyDeniedCall=(await Promise.all([page.waitForResponse(gatewayPath),page.getByRole('button',{name:'发送',exact:true}).click()]))[0];
    assert.equal(gatewayRequests-beforeSelectedRequests,1,'a denied selected-key SSE call must send exactly one gateway request');
    assert.equal(keyDeniedCall.status(),429);
    // Scope to the round this attempt appended and to the response's own
    // Request ID: the earlier manual round rendered the same reason text, so a
    // container-wide match could pass without the selected-key path producing
    // anything (or while rejected as tenant_concurrency_exceeded).
    const selectedDeniedID=keyDeniedCall.headers()['x-request-id'];assert.ok(selectedDeniedID,'selected-key 429 must carry a Request ID');
    const selectedRound=page.locator('#call-output .round').last();
    await selectedRound.filter({hasText:'在途请求已达上限（该 API Key）。'}).waitFor();
    keyDeniedText=await selectedRound.textContent();
    assert.ok(keyDeniedText.includes('错误码：key_concurrency_exceeded'));
    assert.ok(keyDeniedText.includes('Request ID：'+selectedDeniedID));
    assert.equal(await upstreamDispatches(page),beforeDenied);
    await streaming.uncheck();
    await page.getByRole('radio',{name:'手工输入 Key'}).click();
    stage=`key-concurrency-inflight-${width}`;
    await pressNav('配额与预算');
    await keyCard().getByRole('button',{name:'调整Key限额',exact:true}).click();
    await page.getByLabel('在途请求上限',{exact:true}).fill('1');
    await save(page,`/admin/api/tenants/${tenant}/keys/${issued.id}/limits`,'PUT',200);
    await keyCard().getByText('在途请求上限 1 / 当前在途 0').first().waitFor();
    await pressNav('API Keys');
    await keyRow().getByRole('cell',{name:'0 / 1',exact:true}).waitFor();
    const external=new AbortController();
    const externalResponse=await fetch(origin+'/v1/chat/completions',{method:'POST',signal:external.signal,headers:{'Content-Type':'application/json','Authorization':'Bearer '+issued.key},body:JSON.stringify({model:'model-'+width,messages:[{role:'user',content:'controlled cancel input'}],stream:true})});
    assert.equal(externalResponse.status,200);
    const externalReader=externalResponse.body.getReader();
    const firstChunk=await externalReader.read();
    assert.ok(new TextDecoder().decode(firstChunk.value).includes('controlled SSE response'));
    await waitForKeyConcurrency(page,tenant,issued.id,1);
    await pressNav('API Keys');
    await keyRow().getByRole('cell',{name:'1 / 1',exact:true}).waitFor();
    stage=`key-concurrency-release-${width}`;
    await pressNav('调用测试');
    await page.getByLabel('应用API Key（不会保存）').fill(issued.key);
    await page.getByLabel('公共模型名',{exact:true}).selectOption('model-'+width);
    await page.getByLabel('消息',{exact:true}).fill('controlled concurrency input');
    keyDeniedCall=(await Promise.all([page.waitForResponse(gatewayPath),page.getByRole('button',{name:'发送',exact:true}).click()]))[0];
    assert.equal(keyDeniedCall.status(),429);
    await page.locator('#call-output').filter({hasText:'在途请求已达上限（该 API Key）。'}).waitFor();
    external.abort();
    try{await externalReader.read();}catch{}
    await waitForKeyConcurrency(page,tenant,issued.id,0);
    // send() clears the message after each attempt; refill before the allowed
    // retry so a local validation error cannot masquerade as the release.
    await page.getByLabel('消息',{exact:true}).fill('controlled concurrency input');
    const allowed=(await Promise.all([page.waitForResponse(gatewayPath),page.getByRole('button',{name:'发送',exact:true}).click()]))[0];
    assert.equal(allowed.status(),200);
    await page.locator('#call-output').filter({hasText:'controlled upstream response'}).waitFor();
    stage=`key-concurrency-clear-${width}`;
    await pressNav('配额与预算');
    await keyCard().getByRole('button',{name:'调整Key限额',exact:true}).click();
    await page.getByLabel('在途请求上限',{exact:true}).fill('');
    await save(page,`/admin/api/tenants/${tenant}/keys/${issued.id}/limits`,'PUT',200);
    // Scope to the edited key's card: the tenant summary above the cards always
    // reads "在途请求上限 不限", so an unscoped first() match could pass even if
    // the PUT left the key capped. Confirm the cleared cap from the server's
    // authoritative readback as well, not only the rendered DOM.
    await keyCard().getByText('在途请求上限 不限 / 当前在途 0').first().waitFor();
    const cleared=await keyConcurrencyLimits(page,tenant,issued.id);
    // The limits payload declares concurrency without omitempty, so a genuine
    // clear reads back an explicit "concurrency":null; a missing limits object
    // or dropped field means the response shape changed and must fail here
    // instead of passing through optional chaining.
    diagnostics.key_cap_cleared=typeof cleared.limits==='object'&&cleared.limits!==null&&Object.hasOwn(cleared.limits,'concurrency')&&cleared.limits.concurrency===null;
    assert.equal(diagnostics.key_cap_cleared,true,'server must read back the cleared key cap as explicit concurrency:null');
    assert.equal(cleared.usage.concurrency,0);
    // The cleared key row must render "不限", not a literal null or a stale
    // cap, and the assertion stays scoped to the key this stage edited.
    await pressNav('API Keys');
    await keyRow().getByRole('cell',{name:'0 / 不限',exact:true}).waitFor();
    stage=`records-request-id-${width}`;await pressNav('调用日志');
    const recordFilter=page.getByLabel('Request ID');
    const recordClear=page.getByRole('button',{name:'清除筛选',exact:true});
    const recordRequests=[];
    const recordListener=request=>{const url=new URL(request.url());if(request.method()==='GET'&&url.pathname==='/admin/api/workspace/requests')recordRequests.push(url.searchParams);};
    page.on('request',recordListener);
    const recordResponse=()=>page.waitForResponse(response=>{const url=new URL(response.url());return response.request().method()==='GET'&&url.pathname==='/admin/api/workspace/requests';});
    const recordShot=async name=>{assert.ok(await page.evaluate(()=>[...document.querySelectorAll('.secret,input[type=password]')].every(input=>input.value==='')));await page.screenshot({path:`test-results/records-${name}-${width}.png`,fullPage:true});};
    const recordSubmit=async value=>{await recordFilter.fill(value);await page.getByRole('button',{name:'筛选',exact:true}).click();};
    assert.equal(await recordClear.count(),0,'records page without applied filters exposes no clear action');
    await recordFilter.fill(requestID);
    assert.equal(await recordClear.count(),0,'unsubmitted filter draft exposes no clear action');
    await page.getByRole('button',{name:'筛选',exact:true}).click();
    const recordRow=page.locator('#content tbody tr').filter({hasText:requestID});
    await recordRow.waitFor();await recordShot('full-id');
    await recordClear.waitFor();
    const recordClearBox=await recordClear.boundingBox();
    assert.ok(recordClearBox&&recordClearBox.x>=0&&recordClearBox.x+recordClearBox.width<=width,'records clear action is reachable without horizontal scrolling');
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'records clear action adds no horizontal overflow');
    // The exact chat Request ID must not be projected as a speech operation.
    assert.equal(await recordRow.getByRole('cell',{name:'Token 请求',exact:true}).count(),1,'chat row shows the non-speech operation type');
    await recordSubmit(' '+requestID+' ');
    await recordRow.waitFor();await recordShot('padded');
    assert.equal(await page.locator('#content tbody tr').count(),1);
    stage=`records-invalid-time-${width}`;
    await page.getByLabel('起始UTC时间').fill('not-a-time');
    await page.getByRole('button',{name:'筛选',exact:true}).click();
    await page.locator('#content').getByText(/读取失败：时间筛选无效/).waitFor();
    await recordShot('invalid-time');
    assert.equal(await page.locator('#content tbody tr').count(),0);
    // The failed read must stay recoverable: the form keeps the rejected value
    // editable so the user can correct it instead of only retrying it.
    assert.equal(await page.getByLabel('起始UTC时间').inputValue(),'not-a-time');
    await page.getByLabel('起始UTC时间').fill('');
    await page.getByRole('button',{name:'筛选',exact:true}).click();
    await recordRow.waitFor();
    assert.equal(await page.locator('#content tbody tr').count(),1);
    await recordRow.getByRole('button',{name:'详情 / 核对',exact:true}).click();
    await page.locator('#detail-title').filter({hasText:requestID}).waitFor();
    // Keep the operation-type fact inside the captured drawer viewport. The
    // fixed projection labels it 操作类型; the pre-fix tree shows the raw
    // operation_type key, so the screenshot follows whichever exists.
    await page.locator('#detail-content').evaluate(element=>{
      const target=[...element.querySelectorAll('dt')].find(node=>node.textContent==='操作类型'||node.textContent==='operation_type');
      target?.scrollIntoView({block:'center'});
    });
    await recordShot('detail');
    assert.ok((await page.locator('#detail-title').textContent()).includes(requestID));
    assert.equal(await page.locator('#detail-content').getByText('操作类型',{exact:true}).first().evaluate(element=>element.nextElementSibling.textContent),'Token 请求','detail shows the non-speech operation type');
    for(const speechField of ['voice_id','voice_source','audio_state','speech_params'])assert.equal(await page.locator('#detail-content').getByText(speechField,{exact:true}).count(),0,`chat detail must not show ${speechField}`);
    await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    await recordSubmit(requestID.slice(0,8));
    await page.locator('#content .empty').first().waitFor();await recordShot('prefix-empty');
    await page.locator('#content').getByText('未找到该 Request ID 对应的请求，请确认 ID 完整无误').waitFor();
    assert.equal(await page.locator('#content tbody tr').count(),0);
    // 零结果状态仍有已应用筛选：一次清除回到当前租户的无筛选第 1 页。
    stage=`records-clear-zero-${width}`;
    assert.equal(await recordClear.isEnabled(),true,'clear action is clickable on a zero-result filtered list');
    await recordShot('clear-zero');
    const zeroClearResponses=await Promise.all([recordResponse(),recordClear.click()]);
    assert.equal(zeroClearResponses[0].status(),200);
    const zeroClearQuery=recordRequests[recordRequests.length-1];
    assert.equal(zeroClearQuery.get('page'),'1','clearing zero-result filters resets page to 1');
    assert.equal(zeroClearQuery.get('tenant'),tenant,'clearing zero-result filters keeps the current tenant');
    for(const name of ['model','key','state','request_id','from','to'])assert.equal(zeroClearQuery.get(name),null,`clearing zero-result filters drops ${name}`);
    assert.equal(await page.getByLabel('Request ID').inputValue(),'');
    assert.equal(await page.locator('#content').getByText('未找到该 Request ID 对应的请求，请确认 ID 完整无误').count(),0);
    await recordRow.waitFor();
    assert.equal(await recordClear.count(),0,'clear action is not offered after clearing');
    assert.equal(await page.locator('#page-title').textContent(),'调用日志');
    assert.equal(await page.getByLabel('当前租户').inputValue(),tenant);
    // 非法时间报错时清除操作不受结果区错误影响，清除后旧错误消失并恢复无筛选列表。
    stage=`records-clear-invalid-time-${width}`;
    await page.getByLabel('起始UTC时间').fill('not-a-time');
    await page.getByRole('button',{name:'筛选',exact:true}).click();
    await page.locator('#content').getByText(/读取失败：时间筛选无效/).waitFor();
    assert.equal(await recordClear.isEnabled(),true,'clear action stays clickable while an invalid-time error is shown');
    assert.equal(await page.locator('#content tbody tr').count(),0);
    await recordShot('clear-invalid-time');
    const invalidClearResponses=await Promise.all([recordResponse(),recordClear.click()]);
    assert.equal(invalidClearResponses[0].status(),200);
    const invalidClearQuery=recordRequests[recordRequests.length-1];
    assert.equal(invalidClearQuery.get('page'),'1','clearing an invalid-time error resets page to 1');
    assert.equal(invalidClearQuery.get('tenant'),tenant,'clearing an invalid-time error keeps the current tenant');
    for(const name of ['model','key','state','request_id','from','to'])assert.equal(invalidClearQuery.get(name),null,`clearing an invalid-time error drops ${name}`);
    await page.locator('#content').getByText(/读取失败：/).waitFor({state:'hidden'});
    assert.equal(await page.locator('#content .error').count(),0);
    assert.equal(await page.getByLabel('起始UTC时间').inputValue(),'');
    await recordRow.waitFor();
    assert.equal(await recordClear.count(),0,'clear action disappears after recovering from the invalid time');
    assert.equal(await page.locator('#page-title').textContent(),'调用日志');
    assert.equal(await page.getByLabel('当前租户').inputValue(),tenant);
    // 清除后的导出不再携带旧条件，仍限定当前租户。
    stage=`records-clear-export-${width}`;
    const clearedExportRead=page.waitForResponse(response=>{const url=new URL(response.url());return response.request().method()==='GET'&&url.pathname==='/admin/api/workspace/requests/export';});
    await page.getByRole('button',{name:'导出筛选',exact:true}).click();
    const clearedExport=await clearedExportRead;
    assert.equal(clearedExport.status(),200);
    const clearedExportParams=new URL(clearedExport.request().url()).searchParams;
    assert.equal(clearedExportParams.get('tenant'),tenant,'cleared export keeps the current tenant');
    for(const name of ['model','key','state','request_id','from','to'])assert.equal(clearedExportParams.get(name),null,`cleared export drops ${name}`);
    page.off('request',recordListener);
    stage=`rotate-${width}`;await pressNav('API Keys');const rotatingRow=page.getByRole('row').filter({hasText:'Application '+width});await rotatingRow.getByRole('button',{name:'轮换',exact:true}).click();const rotatedResponse=page.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/tenants/${tenant}/keys/${issued.id}/rotations`&&response.request().method()==='POST');await save(page,`/admin/api/tenants/${tenant}/keys/${issued.id}/rotations`,'POST',200);const rotated=await (await rotatedResponse).json();await page.getByLabel('一次性API Key').waitFor();await page.getByRole('button',{name:'关闭编辑'}).click();assert.equal((await page.request.get(origin+'/v1/models',{headers:{Authorization:'Bearer '+issued.key}})).status(),401);assert.equal((await page.request.get(origin+'/v1/models',{headers:{Authorization:'Bearer '+rotated.key}})).status(),200);issued.key=rotated.key;
    stage=`key-search-${width}`;const keySearch=page.getByLabel('搜索当前列表');await keySearch.fill('没有此Key');await page.locator('#content').getByText('当前范围暂无数据').waitFor();assert.equal(await page.locator('#content tbody tr').count(),0);await keySearch.fill('Application '+width);assert.equal(await page.locator('#content tbody tr').count(),1);assert.equal(await page.getByRole('row').filter({hasText:'Controlled browser'}).count(),1);await keySearch.fill('');await page.locator('#content tbody tr').filter({hasText:'Application '+width}).waitFor();
    stage=`invitation-${width}`;await pressNav('租户与成员');await page.getByRole('button',{name:'邀请成员',exact:true}).click();const account=`owner${width}@controlled.example`;await page.getByLabel('邮箱账号').fill(account);await page.getByLabel('角色',{exact:true}).selectOption('administrator');const invitationResponse=page.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/tenants/${tenant}/invitations`&&response.request().method()==='POST');await save(page,`/admin/api/tenants/${tenant}/invitations`);const invitation=await (await invitationResponse).json();await page.getByRole('button',{name:'关闭编辑'}).click();const memberContext=await browser.newContext({viewport:{width,height:900},colorScheme:'light'}),member=await memberContext.newPage();await member.goto(origin+'/admin/accept#'+invitation.acceptance_token);await member.locator('#invite-panel').waitFor({state:'visible'});assert.equal(await member.getByRole('radiogroup',{name:'主题'}).count(),1,'invite page exposes the theme group');await member.getByLabel('新账户密码（至少12字符）').fill('controlled-member-password');await member.getByRole('button',{name:'接受邀请',exact:true}).click();await member.locator('#login-panel').waitFor({state:'visible'});await member.getByLabel('账号',{exact:true}).fill(account);await member.getByLabel('密码',{exact:true}).fill('controlled-member-password');await member.getByRole('button',{name:'登录',exact:true}).click();await member.locator('#workspace').waitFor({state:'visible'});assert.equal(await member.getByLabel('当前租户').inputValue(),tenant);if(width===390)await member.getByRole('button',{name:'菜单',exact:true}).click();await navigate(member,'供应商与服务');assert.equal(await member.getByRole('button',{name:'接入服务',exact:true}).count(),0);await member.getByRole('button',{name:'退出',exact:true}).click();await member.locator('#login-panel').waitFor({state:'visible'});assert.equal((await member.request.get(origin+'/admin/api/session')).status(),401);await memberContext.close();
    stage=`favorites-read-${width}`;
    const favoritesRead=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/model-favorites'&&response.request().method()==='GET');
    await pressNav('模型托管');
    assert.equal((await favoritesRead).status(),200);
    stage=`favorites-empty-${width}`;
    await page.getByRole('button',{name:'仅看收藏'}).click();
    await page.locator('#content').getByText('暂无收藏模型').waitFor();
    await page.getByRole('button',{name:'查看全部模型',exact:true}).click();
    const favoriteRow=page.getByRole('row').filter({hasText:'model-'+width});
    await favoriteRow.waitFor();
    stage=`favorites-inflight-${width}`;
    const favoritePattern=/\/admin\/api\/model-favorites\/model-/;
    let releaseFavorite;
    await page.route(favoritePattern,route=>new Promise(resolve=>{releaseFavorite=()=>resolve(route.continue());}));
    const favoriteButton=favoriteRow.getByRole('button',{name:'收藏',exact:true});
    const favoriteWrite=page.waitForResponse(response=>favoritePattern.test(response.url())&&response.request().method()==='PUT');
    await favoriteButton.click();
    assert.equal(await favoriteButton.isDisabled(),true);
    releaseFavorite();
    assert.equal((await favoriteWrite).status(),200);
    await page.unroute(favoritePattern);
    const favoritedButton=favoriteRow.getByRole('button',{name:'已收藏',exact:true});
    await favoritedButton.waitFor();
    assert.equal(await favoritedButton.getAttribute('aria-pressed'),'true');
    assert.equal(await favoritedButton.isDisabled(),false);
    stage=`favorites-hover-${width}`;
    await page.mouse.move(0,0);
    assert.equal(await favoritedButton.evaluate(element=>getComputedStyle(element).backgroundColor),'rgb(234, 240, 251)');
    await favoritedButton.hover();
    assert.deepEqual(await favoritedButton.evaluate(element=>{const style=getComputedStyle(element);return {background:style.backgroundColor,border:style.borderColor};}),{background:'rgb(221, 232, 249)',border:'rgb(162, 185, 227)'});
    await page.mouse.move(0,0);
    assert.equal(await favoritedButton.evaluate(element=>getComputedStyle(element).backgroundColor),'rgb(234, 240, 251)');
    await page.keyboard.press('Tab');
    await favoritedButton.evaluate(element=>element.focus());
    assert.deepEqual(await favoritedButton.evaluate(element=>({focus_visible:element.matches(':focus-visible'),outline:getComputedStyle(element).outlineStyle,background:getComputedStyle(element).backgroundColor})),{focus_visible:true,outline:'solid',background:'rgb(234, 240, 251)'});
    await favoritedButton.evaluate(element=>element.blur());
    stage=`favorites-filter-${width}`;
    await page.getByRole('button',{name:'仅看收藏'}).click();
    await page.getByRole('button',{name:'仅看收藏：开',exact:true}).waitFor();
    assert.equal(await page.locator('#content tbody tr').count(),1);
    const favoriteSearch=page.getByPlaceholder('搜索当前列表');
    await favoriteSearch.fill('没有此模型');
    await page.locator('#content').getByText('当前范围暂无数据').waitFor();
    assert.equal(await page.locator('#content tbody tr').count(),0);
    await favoriteSearch.fill('model-'+width);
    assert.equal(await page.locator('#content tbody tr').count(),1);
    stage=`favorites-persist-${width}`;
    await page.reload();
    await page.locator('#workspace').waitFor({state:'visible'});
    await pressNav('模型托管');
    await page.getByRole('button',{name:'仅看收藏',exact:true}).waitFor();
    const persistedFavorite=page.getByRole('row').filter({hasText:'model-'+width}).getByRole('button',{name:'已收藏',exact:true});
    await persistedFavorite.waitFor();
    stage=`favorites-isolation-${width}`;
    const observerContext=await browser.newContext({viewport:{width,height:900},colorScheme:'light'}),observer=await observerContext.newPage();
    const observerNav=async title=>{if(width===390&&await observer.locator('#sidebar').evaluate(element=>!element.classList.contains('open')))await observer.getByRole('button',{name:'菜单',exact:true}).click();await navigate(observer,title);};
    await observer.goto(origin+'/admin/');
    await observer.getByLabel('账号',{exact:true}).fill(`owner${width}@controlled.example`);
    await observer.getByLabel('密码',{exact:true}).fill('controlled-member-password');
    await observer.getByRole('button',{name:'登录',exact:true}).click();
    await observer.locator('#workspace').waitFor({state:'visible'});
    await observerNav('模型托管');
    const observerRow=observer.getByRole('row').filter({hasText:'model-'+width});
    await observerRow.getByRole('button',{name:'收藏',exact:true}).waitFor();
    assert.equal(await observerRow.getByRole('button',{name:'已收藏',exact:true}).count(),0);
    const observerWrite=observer.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/model-favorites/model-${width}`&&response.request().method()==='PUT');
    await observerRow.getByRole('button',{name:'收藏',exact:true}).click();
    assert.equal((await observerWrite).status(),200);
    await observerRow.getByRole('button',{name:'已收藏',exact:true}).waitFor();
    stage=`favorites-revoke-${width}`;
    await favoriteRow.getByRole('button',{name:'租户授权',exact:true}).click();
    await page.getByLabel('允许使用此模型的租户').selectOption([]);
    await save(page,`/admin/api/models/model-${width}/tenant-grants`,'PUT',200);
    await observer.reload();
    await observer.locator('#workspace').waitFor({state:'visible'});
    await observerNav('模型托管');
    assert.equal(await observer.getByRole('row').filter({hasText:'model-'+width}).count(),0);
    await observer.getByRole('button',{name:'仅看收藏'}).click();
    await observer.locator('#content').getByText('暂无收藏模型').waitFor();
    await observer.getByRole('button',{name:'查看全部模型',exact:true}).click();
    await observer.locator('#content').getByText('当前范围暂无数据').waitFor();
    stage=`favorites-restore-${width}`;
    await page.getByRole('row').filter({hasText:'model-'+width}).getByRole('button',{name:'租户授权',exact:true}).click();
    await page.getByLabel('允许使用此模型的租户').selectOption([tenant]);
    await save(page,`/admin/api/models/model-${width}/tenant-grants`,'PUT',200);
    await observer.reload();
    await observer.locator('#workspace').waitFor({state:'visible'});
    await observerNav('模型托管');
    const restoredFavorite=observer.getByRole('row').filter({hasText:'model-'+width}).getByRole('button',{name:'已收藏',exact:true});
    await restoredFavorite.waitFor();
    const observerDelete=observer.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/model-favorites/model-${width}`&&response.request().method()==='DELETE');
    await restoredFavorite.click();
    assert.equal((await observerDelete).status(),200);
    await observer.getByRole('row').filter({hasText:'model-'+width}).getByRole('button',{name:'收藏',exact:true}).waitFor();
    await observerContext.close();
    await pressNav('模型托管');
    const adminKept=page.getByRole('row').filter({hasText:'model-'+width}).getByRole('button',{name:'已收藏',exact:true});
    await adminKept.waitFor();
    stage=`favorites-cleanup-${width}`;
    const cleanupWrite=page.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/model-favorites/model-${width}`&&response.request().method()==='DELETE');
    await adminKept.click();
    assert.equal((await cleanupWrite).status(),200);
    await page.getByRole('row').filter({hasText:'model-'+width}).getByRole('button',{name:'收藏',exact:true}).waitFor();
    stage=`native-faults-${width}`;await consoleFaults(page,{origin,tenant,width,issued,requestID,nav:pressNav,step:phase=>{stage=`fault-${phase}-${width}`;}});
    stage=`playground-catalog-${width}`;
    // AC-1.1：目录只读响应携带 kind；用管理 API 建一个 embeddings 模型，
    // 断言下拉只含启用的 chat 模型。
    const sessionFacts=await (await page.request.get(origin+'/admin/api/session')).json();
    const upstreams=await (await page.request.get(origin+'/admin/api/upstreams')).json();
    const embeddingsCreation=await page.request.post(origin+'/admin/api/models',{headers:{'X-CSRF-Token':sessionFacts.csrf,Origin:origin},data:{alias:'embeddings-'+width,kind:'embeddings',enabled:true,candidates:[{upstream_id:upstreams.data[0].id,remote_model:'controlled-model',enabled:true,priority:0,weight:1}]}});
    assert.equal(embeddingsCreation.status(),201);
    // Paired visual evidence: the same single-row scope is captured on the
    // current candidate and on the fixed baseline by the evidence run.
    stage=`evidence-model-protocol-${width}`;await pressNav('模型托管');await page.getByLabel('搜索当前列表').fill('embeddings-'+width);await page.getByRole('row').filter({hasText:'embeddings-'+width}).waitFor();await page.screenshot({path:`test-results/after-model-protocol-${width}.png`,fullPage:true});await page.getByLabel('搜索当前列表').fill('');
    stage=`playground-two-turns-${width}`;await pressNav('调用测试');
    // 空会话导出只给提示，不产生文件，也不改变页面。
    const exportButton=page.getByRole('button',{name:'导出 Markdown',exact:true});
    assert.equal(await exportButton.isVisible(),true);
    assert.equal(await noDownload(page,()=>exportButton.click()),true);
    await page.locator('#notice').filter({hasText:'当前会话没有可导出的对话'}).waitFor();
    assert.equal(await page.locator('#call-output').textContent(),'尚未调用');
    diagnostics.playground_export_empty_notice=true;
    const chatOptions=await page.locator('#call-model option').evaluateAll(values=>values.map(value=>value.value));
    diagnostics.playground_chat_options=chatOptions;
    assert.ok(chatOptions.includes('model-'+width));assert.ok(!chatOptions.includes('embeddings-'+width));
    await page.locator('#call-model').selectOption('model-'+width);
    await page.getByLabel('应用API Key（不会保存）').fill(issued.key);
    await page.getByLabel('SSE流式',{exact:true}).check();
    await page.getByLabel('系统提示词').fill('controlled system prompt');
    await page.getByLabel('消息',{exact:true}).fill('controlled playground turn one');
    const firstCall=page.waitForResponse(response=>new URL(response.url()).pathname==='/v1/chat/completions');
    await page.getByRole('button',{name:'发送',exact:true}).click();
    const firstResponse=await firstCall;assert.equal(firstResponse.status(),200);
    const firstID=firstResponse.headers()['x-request-id'];assert.ok(firstID);
    await page.locator('#call-output').filter({hasText:'controlled SSE response'}).waitFor();
    await page.locator('#call-output').getByText('输入 3 · 输出 4 · 共 7 tokens').first().waitFor();
    diagnostics.playground_first_turn_usage=true;
    await page.getByLabel('消息',{exact:true}).fill('controlled playground turn two');
    const secondCall=page.waitForResponse(response=>new URL(response.url()).pathname==='/v1/chat/completions');
    await page.getByRole('button',{name:'发送',exact:true}).click();
    const secondResponse=await secondCall;assert.equal(secondResponse.status(),200);
    const secondID=secondResponse.headers()['x-request-id'];assert.ok(secondID&&secondID!==firstID);
    await page.waitForFunction(()=>{const round=document.querySelector('#call-output [data-round-id]:last-of-type');return !!round&&round.dataset.status==='complete'&&!!round.dataset.requestId;});
    const upstreamFacts=async()=>JSON.parse(await (await page.request.get(new URL(process.env.RELAY_CONSOLE_UPSTREAM).origin+'/test/facts',{headers:{Authorization:'Bearer controlled-console-upstream'}})).text());
    const turnFacts=await upstreamFacts();
    const secondTurn=turnFacts.turns[turnFacts.turns.length-1];
    assert.deepEqual(secondTurn,[
      {role:'system',content:'controlled system prompt'},
      {role:'user',content:'controlled playground turn one'},
      {role:'assistant',content:'controlled SSE response'},
      {role:'user',content:'controlled playground turn two'}]);
    diagnostics.playground_second_turn_context=true;
    await page.screenshot({path:`test-results/playground-two-turns-${width}.png`,fullPage:true});
    stage=`playground-export-two-turns-${width}`;
    // 导出必须纯本地：点击前后不得新增网关或管理 API 请求，也不得触发上游派发。
    const exportRequests=[];
    const trackExport=request=>{const path=new URL(request.url()).pathname;if(path==='/v1/chat/completions'||path.startsWith('/admin/api/'))exportRequests.push(request.method()+' '+path);};
    const dispatchesBeforeExport=(await upstreamFacts()).dispatches;
    page.on('request',trackExport);
    let exported;
    try {
      exported=await downloadMarkdown(page);
    } finally {
      page.off('request',trackExport);
    }
    assert.deepEqual(exportRequests,[]);
    assert.equal((await upstreamFacts()).dispatches,dispatchesBeforeExport);
    assert.match(exported.name,/^playground-\d{8}-\d{6}\.md$/);
    assert.ok(exported.text.startsWith('# Playground 对话\n'));
    const firstTurnAt=exported.text.indexOf('controlled playground turn one');
    const secondTurnAt=exported.text.indexOf('controlled playground turn two');
    assert.ok(firstTurnAt>=0&&secondTurnAt>firstTurnAt,'turns must keep the on-page order');
    assert.ok(exported.text.indexOf('controlled SSE response')>firstTurnAt,'model reply follows its user message');
    assert.ok(exported.text.includes('**用户**\n\ncontrolled playground turn one'));
    assert.ok(exported.text.includes('**模型**\n\ncontrolled SSE response'));
    assert.ok(exported.text.includes('## 第 2 轮'));
    assert.ok(exported.text.endsWith('\n'));
    for(const value of [issued.key,'controlled system prompt','model-'+width,firstID,secondID,'tokens','请求 ','耗时','正在调用','（无文本输出）']) {
      assert.ok(!exported.text.includes(value),'export must only contain visible conversation content');
    }
    diagnostics.playground_export_privacy=true;
    const repeatedExport=await downloadMarkdown(page);
    assert.equal(repeatedExport.text,exported.text,'repeated export of the same conversation is identical');
    diagnostics.playground_export_two_turns=true;
    stage=`playground-export-failure-${width}`;
    // 受控下载失败：仅提示，不产生文件，会话/Key/轮次保留；恢复后重试成功。
    await page.evaluate(()=>{window.__playgroundCreateObjectURL=URL.createObjectURL;URL.createObjectURL=()=>{throw new Error('controlled export failure');};});
    assert.equal(await noDownload(page,()=>page.getByRole('button',{name:'导出 Markdown',exact:true}).click()),true);
    await page.locator('#notice').filter({hasText:'导出失败，请重试'}).waitFor();
    assert.equal(await page.locator('#call-output .round').count(),2);
    assert.equal(await page.locator('#call-key').inputValue(),issued.key);
    await page.evaluate(()=>{URL.createObjectURL=window.__playgroundCreateObjectURL;});
    const recoveredExport=await downloadMarkdown(page);
    assert.equal(recoveredExport.text,exported.text,'retry after the controlled failure exports the same conversation');
    diagnostics.playground_export_failure_recovery=true;
    const detailReceipt=page.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/workspace/requests/${secondID}`);
    await page.getByRole('button',{name:'查看同Request ID日志'}).click();
    const detailResponse=await detailReceipt;assert.equal(detailResponse.status(),200);
    const detail=await detailResponse.json();
    assert.equal(detail.total_tokens,7);assert.equal(Number(detail.confirmed_input_tokens),3);assert.equal(Number(detail.confirmed_output_tokens),4);
    await page.locator('#detail-title').filter({hasText:secondID}).waitFor();
    await page.screenshot({path:`test-results/playground-detail-${width}.png`,fullPage:true});
    await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    stage=`playground-invalid-key-${width}`;
    await page.getByLabel('应用API Key（不会保存）').fill('controlled-invalid-key');
    await page.getByLabel('消息',{exact:true}).fill('controlled playground turn three');
    const deniedCall=page.waitForResponse(response=>new URL(response.url()).pathname==='/v1/chat/completions');
    await page.getByRole('button',{name:'发送',exact:true}).click();
    const deniedResponse=await deniedCall;assert.equal(deniedResponse.status(),401);
    const deniedID=deniedResponse.headers()['x-request-id'];assert.ok(deniedID);
    await page.locator('#call-output').getByText('应用API Key 无效或已停用').waitFor();
    diagnostics.playground_invalid_key_reason=true;
    await page.getByLabel('应用API Key（不会保存）').fill(issued.key);
    const retryCall=page.waitForResponse(response=>new URL(response.url()).pathname==='/v1/chat/completions');
    await page.getByRole('button',{name:'重发最后一轮',exact:true}).click();
    const retryResponse=await retryCall;assert.equal(retryResponse.status(),200);
    const retryID=retryResponse.headers()['x-request-id'];assert.ok(retryID&&retryID!==deniedID);
    await page.waitForFunction(()=>{const round=document.querySelector('#call-output [data-round-id]:last-of-type');return !!round&&round.dataset.status==='complete';});
    const retryFacts=await upstreamFacts();
    const retryTurn=retryFacts.turns[retryFacts.turns.length-1];
    assert.deepEqual(retryTurn,[
      {role:'system',content:'controlled system prompt'},
      {role:'user',content:'controlled playground turn one'},
      {role:'assistant',content:'controlled SSE response'},
      {role:'user',content:'controlled playground turn two'},
      {role:'assistant',content:'controlled SSE response'},
      {role:'user',content:'controlled playground turn three'}]);
    diagnostics.playground_context_survives_key_fix=true;
    stage=`playground-interrupt-${width}`;
    await page.getByRole('button',{name:'清空对话',exact:true}).click();
    await page.getByLabel('系统提示词').fill('');
    await page.getByLabel('消息',{exact:true}).fill('controlled interrupt input');
    const interruptCall=page.waitForResponse(response=>new URL(response.url()).pathname==='/v1/chat/completions');
    await page.getByRole('button',{name:'发送',exact:true}).click();
    const interruptResponse=await interruptCall;assert.equal(interruptResponse.status(),200);
    const interruptID=interruptResponse.headers()['x-request-id'];assert.ok(interruptID);
    // 网关把上游无 [DONE] 终止按 stream_interrupted 状态记账，错误帧携带
    // upstream_protocol_error 码；页面显示词典原因与费用待确认提示。
    await page.locator('#call-output').getByText('上游响应不符合协议').first().waitFor();
    await page.locator('#call-output').getByText('费用可能待确认').first().waitFor();
    diagnostics.playground_interrupt_reason=true;
    stage=`playground-export-failed-${width}`;
    const failedExport=await downloadMarkdown(page);
    assert.ok(failedExport.text.includes('**模型**\n\ncontrolled SSE response'));
    // 200 流已开始的失败导出必须保留真实中断语义：说明流已开始、费用可能待确认，
    // 且不得出现入站并发拒绝专属的“未触达上游 / 不计入 RPM”声明。
    assert.ok(failedExport.text.includes('> 状态：失败（上游响应不符合协议；流已开始，费用可能待确认；本页不会自动重试。）'));
    for(const claim of ['未触达上游','不计入 RPM','不计入RPM'])assert.ok(!failedExport.text.includes(claim),'mid-stream failure export must not claim an inbound rejection');
    assert.ok(!failedExport.text.includes('生成中'));
    for(const value of [interruptID,'tokens','请求 ','耗时'])assert.ok(!failedExport.text.includes(value),'failed export must stay free of request metadata');
    diagnostics.playground_export_failed=true;
    await page.getByRole('button',{name:'重发最后一轮',exact:true}).click();
    const resumeCall=page.waitForResponse(response=>new URL(response.url()).pathname==='/v1/chat/completions');
    const resumeResponse=await resumeCall;assert.equal(resumeResponse.status(),200);
    const resumeID=resumeResponse.headers()['x-request-id'];assert.ok(resumeID&&resumeID!==interruptID);
    await page.waitForFunction(()=>{const round=document.querySelector('#call-output [data-round-id]:last-of-type');return !!round&&round.dataset.status==='complete';});
    const interruptFacts=await upstreamFacts();
    const interruptTurn=interruptFacts.turns[interruptFacts.turns.length-2];
    const resumeTurn=interruptFacts.turns[interruptFacts.turns.length-1];
    assert.deepEqual(interruptTurn,[{role:'user',content:'controlled interrupt input'}]);
    assert.deepEqual(resumeTurn,[{role:'user',content:'controlled interrupt input'}]);
    diagnostics.playground_interrupt_resend=true;
    await page.screenshot({path:`test-results/playground-interrupt-${width}.png`,fullPage:true});
    await writeFile(`test-results/playground-${width}.json`,JSON.stringify({suite:'console-playground',width,result:'passed',provider:'controlled_http_not_supplier',request_ids:{turn_one:firstID,turn_two:secondID,denied_key:deniedID,resent:retryID,interrupted:interruptID,resent_after_interrupt:resumeID},usage:{prompt_tokens:3,completion_tokens:4,total_tokens:7},second_turn_messages:secondTurn,retry_turn_messages:retryTurn,interrupt_turn_messages:interruptTurn,export:{empty_notice:diagnostics.playground_export_empty_notice,two_turns:diagnostics.playground_export_two_turns,privacy:diagnostics.playground_export_privacy,pending:diagnostics.playground_export_pending,stopped:diagnostics.playground_export_stopped,failed:diagnostics.playground_export_failed,failure_recovery:diagnostics.playground_export_failure_recovery}},null,2)+'\n');
    stage=`playground-refresh-${width}`;
    await page.reload();
    await page.locator('#workspace').waitFor({state:'visible'});
    // 整页加载后 #/playground 回退 overview；重新进入调用测试必须是空会话。
    await pressNav('调用测试');
    assert.equal(await page.locator('#call-key').inputValue(),'');
    assert.equal(await page.locator('#call-output').textContent(),'尚未调用');
    assert.equal(await page.getByRole('button',{name:'查看同Request ID日志'}).isDisabled(),true);
    diagnostics.playground_refresh_clears=true;
    await page.screenshot({path:`test-results/playground-refreshed-${width}.png`,fullPage:true});
    stage=`playground-select-key-setup-${width}`;
    // 专用 Key 与第二模型经管理 API 建立，不触碰后续阶段依赖的 issued Key。
    // 另一个租户的 Key C 只用于跨租户伪造负例。
    const selectedModelTwo=`model2-${width}`;
    const managementHeaders={'X-CSRF-Token':sessionFacts.csrf,Origin:origin};
    const writeHeaders=operation=>({...managementHeaders,'Idempotency-Key':operation});
    const modelTwoCreation=await page.request.post(origin+'/admin/api/models',{headers:managementHeaders,data:{alias:selectedModelTwo,kind:'chat',enabled:true,candidates:[{upstream_id:upstreams.data[0].id,remote_model:'controlled-model',enabled:true,priority:0,weight:1}]}});
    assert.equal(modelTwoCreation.status(),201);
    assert.equal((await page.request.put(origin+`/admin/api/models/${selectedModelTwo}/tenant-grants`,{headers:managementHeaders,data:{tenants:[tenant]}})).status(),200);
    assert.equal((await page.request.post(origin+`/admin/api/models/${selectedModelTwo}/prices`,{headers:writeHeaders(`selected-price-${width}`),data:{prices:[{upstream_id:upstreams.data[0].id,cost_input_rate:1000000,cost_output_rate:1000000,tenant_input_rate:1000000,tenant_output_rate:1000000}]}})).status(),201);
    const keyACreation=await page.request.post(origin+`/admin/api/tenants/${tenant}/keys`,{headers:writeHeaders(`selected-key-a-${width}`),data:{name:`Selected A ${width}`,application:'Controlled browser',enabled:true,models:[`model-${width}`],diagnostic_members:[]}});
    assert.equal(keyACreation.status(),201);
    const selectedKeyA=await keyACreation.json();
    const keyBCreation=await page.request.post(origin+`/admin/api/tenants/${tenant}/keys`,{headers:writeHeaders(`selected-key-b-${width}`),data:{name:`Selected B ${width}`,application:'Controlled browser',enabled:true,models:[`model-${width}`,selectedModelTwo],diagnostic_members:[]}});
    assert.equal(keyBCreation.status(),201);
    const selectedKeyB=await keyBCreation.json();
    const otherTenantCreation=await page.request.post(origin+'/admin/api/tenants',{headers:managementHeaders,data:{name:`Other team ${width}`}});
    assert.equal(otherTenantCreation.status(),201);
    const otherTenant=(await otherTenantCreation.json()).id;
    assert.equal((await page.request.put(origin+`/admin/api/models/model-${width}/tenant-grants`,{headers:managementHeaders,data:{tenants:[tenant,otherTenant]}})).status(),200);
    const keyCCreation=await page.request.post(origin+`/admin/api/tenants/${otherTenant}/keys`,{headers:writeHeaders(`selected-key-c-${width}`),data:{name:`Selected C ${width}`,application:'Controlled browser',enabled:true,models:[`model-${width}`],diagnostic_members:[]}});
    assert.equal(keyCCreation.status(),201);
    const selectedKeyC=await keyCCreation.json();
    stage=`playground-select-key-source-${width}`;
    await pressNav('调用测试');
    assert.equal(await page.getByRole('radio',{name:'手工输入 Key'}).isChecked(),true);
    await page.getByRole('radio',{name:'选择已有 Key'}).check();
    await page.waitForFunction(id=>[...document.querySelectorAll('#call-key-select option')].some(option=>option.value===id),selectedKeyA.id);
    const keyChoices=await page.locator('#call-key-select option').evaluateAll(options=>options.map(option=>option.value));
    assert.ok(keyChoices.includes(selectedKeyA.id));
    assert.ok(keyChoices.includes(selectedKeyB.id));
    assert.ok(!keyChoices.includes(selectedKeyC.id),'cross-tenant key must not be offered');
    const selectedPageText=await page.locator('#content').textContent();
    assert.ok(!selectedPageText.includes(selectedKeyA.key)&&!selectedPageText.includes(selectedKeyB.key),'secrets never render');
    const selectedPrivacy=await page.evaluate(secrets=>({
      url:location.href,local:JSON.stringify(localStorage),session:JSON.stringify(sessionStorage),cookie:document.cookie,
      visible:document.getElementById('call-key-select')?.textContent??''
    }),[]);
    for(const secret of [selectedKeyA.key,selectedKeyB.key,selectedKeyC.key]) {
      assert.ok(!selectedPrivacy.url.includes(secret),'URL must not contain a key');
      assert.ok(!selectedPrivacy.local.includes(secret),'localStorage must not contain a key');
      assert.ok(!selectedPrivacy.session.includes(secret),'sessionStorage must not contain a key');
      assert.ok(!selectedPrivacy.cookie.includes(secret),'cookie must not contain a key');
      assert.ok(!selectedPrivacy.visible.includes(secret),'list must not expose a secret');
    }
    stage=`playground-select-key-authorization-${width}`;
    await page.locator('#call-key-select').selectOption(selectedKeyA.id);
    await page.waitForFunction(alias=>[...document.querySelectorAll('#call-model option')].some(option=>option.value===alias),`model-${width}`);
    assert.equal([...await page.locator('#call-model option').evaluateAll(options=>options.map(option=>option.value))].includes(selectedModelTwo),false,'Key A must not offer model two');
    const forgedBefore=(await upstreamFacts()).dispatches;
    const forged=await page.request.post(origin+`/admin/api/workspace/playground/chat/completions?tenant=${tenant}`,{headers:{...managementHeaders,'X-Console-Key-ID':selectedKeyA.id},data:{model:selectedModelTwo,messages:[{role:'user',content:'controlled forged model'}],max_tokens:100}});
    assert.equal(forged.status(),403);
    assert.ok((await forged.text()).includes('model_forbidden'));
    assert.equal((await upstreamFacts()).dispatches,forgedBefore,'forbidden model must not reach upstream');
    stage=`playground-select-key-stream-${width}`;
    await page.locator('#call-key-select').selectOption(selectedKeyB.id);
    await page.waitForFunction(alias=>[...document.querySelectorAll('#call-model option')].some(option=>option.value===alias),selectedModelTwo);
    await page.locator('#call-model').selectOption(selectedModelTwo);
    await page.getByLabel('SSE流式',{exact:true}).check();
    await page.getByLabel('消息',{exact:true}).fill('controlled selected key stream');
    await page.screenshot({path:`test-results/playground-select-key-${width}.png`,fullPage:true});
    const selectedRequestPromise=page.waitForRequest(request=>new URL(request.url()).pathname==='/admin/api/workspace/playground/chat/completions'&&request.method()==='POST');
    const selectedResponsePromise=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/workspace/playground/chat/completions'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'发送',exact:true}).click();
    const selectedRequest=await selectedRequestPromise;
    const selectedResponse=await selectedResponsePromise;
    assert.equal(selectedResponse.status(),200);
    const selectedRequestID=selectedResponse.headers()['x-request-id'];assert.ok(selectedRequestID);
    const selectedHeaders=await selectedRequest.allHeaders();
    assert.equal(selectedHeaders.authorization,undefined,'selected path must not send Authorization');
    assert.equal(selectedHeaders['x-console-key-id'],selectedKeyB.id);
    assert.ok(selectedHeaders['x-csrf-token'],'selected path carries the console CSRF token');
    assert.equal(selectedRequest.postDataJSON().model,selectedModelTwo);
    assert.ok(!JSON.stringify({headers:selectedHeaders,body:selectedRequest.postDataJSON()}).includes(selectedKeyB.key),'request must not contain the secret');
    await page.locator('#call-output').filter({hasText:'controlled SSE response'}).waitFor();
    await page.locator('#call-output').getByText('输入 3 · 输出 4 · 共 7 tokens').first().waitFor();
    const selectedDetailPromise=page.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/workspace/requests/${selectedRequestID}`);
    await page.getByRole('button',{name:'查看同Request ID日志'}).click();
    const selectedDetail=await (await selectedDetailPromise).json();
    assert.equal(selectedDetail.key_id,selectedKeyB.id,'log attribution follows the selected key');
    assert.equal(selectedDetail.total_tokens,7);
    await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    diagnostics.playground_selected_key_stream=true;
    stage=`playground-select-key-revoke-${width}`;
    await page.locator('#call-key-select').selectOption(selectedKeyA.id);
    await page.waitForFunction(alias=>[...document.querySelectorAll('#call-model option')].some(option=>option.value===alias),`model-${width}`);
    await page.locator('#call-model').selectOption(`model-${width}`);
    await page.getByLabel('消息',{exact:true}).fill('controlled selected key before revoke');
    const beforeRevoke=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/workspace/playground/chat/completions');
    await page.getByRole('button',{name:'发送',exact:true}).click();
    assert.equal((await beforeRevoke).status(),200);
    await page.waitForFunction(()=>{const round=document.querySelector('#call-output [data-round-id]:last-of-type');return !!round&&round.dataset.status==='complete';});
    const keyAFacts=await (await page.request.get(origin+`/admin/api/tenants/${tenant}/keys/${selectedKeyA.id}`)).json();
    const revocation=await page.request.post(origin+`/admin/api/tenants/${tenant}/keys/${selectedKeyA.id}/revoke`,{headers:writeHeaders(`selected-revoke-a-${width}`),data:{transition_hours:0,expected_revision:keyAFacts.revision}});
    assert.equal(revocation.status(),200);
    await page.getByLabel('消息',{exact:true}).fill('controlled selected key after revoke');
    const revokedCall=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/workspace/playground/chat/completions');
    await page.getByRole('button',{name:'发送',exact:true}).click();
    assert.equal((await revokedCall).status(),401);
    await page.locator('#call-output').getByText('所选 Key 已失效，请重新选择').waitFor();
    diagnostics.playground_selected_key_revoked=true;
    stage=`playground-select-key-recovery-${width}`;
    await page.getByRole('button',{name:'重新读取 Key 与模型'}).click();
    await page.waitForFunction(id=>![...document.querySelectorAll('#call-key-select option')].some(option=>option.value===id),selectedKeyA.id);
    await page.locator('#call-key-select').selectOption(selectedKeyB.id);
    await page.waitForFunction(alias=>[...document.querySelectorAll('#call-model option')].some(option=>option.value===alias),selectedModelTwo);
    await page.locator('#call-model').selectOption(selectedModelTwo);
    const recoveredCall=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/workspace/playground/chat/completions');
    await page.getByRole('button',{name:'重发最后一轮',exact:true}).click();
    assert.equal((await recoveredCall).status(),200);
    await page.waitForFunction(()=>{const round=document.querySelector('#call-output [data-round-id]:last-of-type');return !!round&&round.dataset.status==='complete';});
    assert.ok(await page.locator('#call-output').getByText('controlled SSE response').count()>0,'completed turns stay visible after recovery');
    diagnostics.playground_selected_key_recovery=true;
    stage=`playground-select-key-cross-tenant-${width}`;
    const crossBefore=(await upstreamFacts()).dispatches;
    const crossTenant=await page.request.post(origin+`/admin/api/workspace/playground/chat/completions?tenant=${tenant}`,{headers:{...managementHeaders,'X-Console-Key-ID':selectedKeyC.id},data:{model:`model-${width}`,messages:[{role:'user',content:'controlled cross tenant'}],max_tokens:100}});
    assert.equal(crossTenant.status(),401);
    assert.equal((await upstreamFacts()).dispatches,crossBefore,'cross-tenant rejection must not reach upstream');
    const crossText=await crossTenant.text();
    assert.ok(!crossText.includes(selectedKeyC.hint)&&!crossText.includes(selectedKeyC.name)&&!crossText.includes(selectedKeyC.id),'rejection must not leak the foreign key');
    diagnostics.playground_selected_key_cross_tenant=true;
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'selected-key controls must not overflow');
    await writeFile(`test-results/playground-select-key-${width}.json`,JSON.stringify({suite:'console-playground-selected-key',width,result:'passed',provider:'controlled_http_not_supplier',key_ids:{a:selectedKeyA.id,b:selectedKeyB.id},request_ids:{selected:selectedRequestID},usage:{prompt_tokens:3,completion_tokens:4,total_tokens:7},forged_model_status:403,cross_tenant_status:401,revoked_status:401,recovered:true,no_secret_in_url_or_storage:true},null,2)+'\n');
    stage=`playground-select-key-all-tenants-${width}`;
    await page.getByLabel('当前租户',{exact:true}).selectOption('');
    await page.locator('#workspace').waitFor({state:'visible'});
    await pressNav('调用测试');
    await page.getByRole('radio',{name:'选择已有 Key'}).check();
    await page.getByText('请先选择租户后再选择 Key。').waitFor();
    assert.equal(await page.locator('#call-key-select').isDisabled(),true);
    diagnostics.playground_selected_key_tenant_required=true;
    await page.getByLabel('当前租户',{exact:true}).selectOption(tenant);
    await page.locator('#workspace').waitFor({state:'visible'});
    stage=`video-model-setup-${width}`;
    // 受控视频模型经管理 API 建立并授权当前租户（模型编辑器的 kind 选项由
    // 旅程的编辑器断言覆盖；此处聚焦视频任务页旅程）。
    const videoAlias=`video-${width}`;
    const videoCreation=await page.request.post(origin+'/admin/api/models',{headers:{'X-CSRF-Token':sessionFacts.csrf,Origin:origin},data:{alias:videoAlias,kind:'video',enabled:true,candidates:[{upstream_id:upstreams.data[0].id,remote_model:'MiniMax-H3-Controlled',enabled:true,priority:0,weight:1}]}});
    assert.equal(videoCreation.status(),201);
    assert.equal((await page.request.put(origin+`/admin/api/models/${videoAlias}/tenant-grants`,{headers:{'X-CSRF-Token':sessionFacts.csrf,Origin:origin},data:{tenants:[tenant]}})).status(),200);
    const videoFacts=async()=>JSON.parse(await (await page.request.get(new URL(process.env.RELAY_CONSOLE_UPSTREAM).origin+'/test/facts',{headers:{Authorization:'Bearer controlled-console-upstream'}})).text());
    // The controlled sample is read once from the isolated fixture so the
    // JavaScript side never duplicates the MP4 constant; downloaded artifacts
    // must hash to exactly these bytes.
    const videoSampleResponse=await page.request.get(new URL(process.env.RELAY_CONSOLE_UPSTREAM).origin+'/test/video-artifact',{headers:{Authorization:'Bearer controlled-console-upstream'}});
    assert.equal(videoSampleResponse.status(),200,'controlled video sample is available');
    const videoSampleBytes=Buffer.from(await videoSampleResponse.body());
    const videoHash=createHash('sha256').update(videoSampleBytes).digest('hex');
    videoPlaybackEvidence.sample={bytes:videoSampleBytes.length,sha256:videoHash,origin:'controlled_test_upstream'};
    stage=`video-page-empty-${width}`;await pressNav('视频任务');
    await page.locator('#content').getByText('当前范围暂无数据').waitFor();
    assert.equal(await page.getByLabel('视频模型').isEnabled(),true);
    const videoOptions=await page.locator('#video-model option').evaluateAll(values=>values.map(value=>value.value));
    assert.ok(videoOptions.includes(videoAlias));
    diagnostics.video_page_ready=true;
    stage=`video-submit-text-${width}`;
    await page.locator('#video-prompt').fill('controlled video prompt');
    await page.getByLabel('时长秒（4–15，可留空）').fill('6');
    await page.locator('#video-resolution').selectOption('768P');
    const videoSubmitted=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/video-tasks'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'提交视频任务',exact:true}).click();
    assert.equal((await videoSubmitted).status(),200);
    const firstVideoRow=page.locator('[data-video-task-id]').first();
    await firstVideoRow.waitFor();
    // 排队/处理中可见且与终态措辞区分（AC-6.1）。
    await page.locator('[data-video-state="queued"],[data-video-state="running"],[data-video-state="succeeded"]').first().waitFor();
    const firstTaskId=await firstVideoRow.getAttribute('data-video-task-id');
    diagnostics.video_first_task=firstTaskId;
    stage=`video-duplicate-${width}`;
    // 同内容再次提交复用同一操作标识：至多一个厂商任务（AC-4.1/4.3）。
    await page.getByRole('button',{name:'提交视频任务',exact:true}).click();
    await page.waitForTimeout(600);
    assert.equal(await page.locator('[data-video-task-id]').count(),1);
    assert.equal((await videoFacts()).video_creates,1);
    stage=`video-fee-unknown-${width}`;
    assert.equal(await firstVideoRow.locator('[data-video-fee]').textContent(),'未知');
    await page.screenshot({path:`test-results/videos-queued-${width}.png`,fullPage:true});
    stage=`video-success-${width}`;
    await page.locator(`[data-video-task-id="${firstTaskId}"] [data-video-state="succeeded"]`).waitFor({timeout:60000});
    diagnostics.video_first_succeeded=true;
    stage=`video-preview-download-${width}`;
    await firstVideoRow.getByRole('button',{name:'查看',exact:true}).click();
    await page.locator('#detail[open]').waitFor({state:'visible'});
    assert.ok((await page.locator('#detail-content').textContent()).includes('厂商任务 ID'));
    await page.locator('#detail-content [data-video-fee]').first().waitFor();
    assert.equal(await page.locator('#detail-content [data-video-fee]').first().textContent(),'未知');
    await clearCspViolations();
    const minimaxPlayback=await expectVideoPlayback(page,{provider:'minimax',taskId:firstTaskId,width});
    const minimaxViolations=await cspViolations();
    assert.deepEqual(minimaxViolations,[],'minimax preview creates no CSP violation');
    minimaxPlayback.csp_violations=minimaxViolations;
    videoPlaybackEvidence.samples.push(minimaxPlayback);
    videoPlaybackEvidence.screenshots.push(minimaxPlayback.screenshot);
    videoPlaybackEvidence.csp_violations.push(...minimaxViolations);
    const [videoDownload]=await Promise.all([page.waitForEvent('download'),page.getByRole('button',{name:'下载视频',exact:true}).click()]);
    assert.equal(videoDownload.suggestedFilename(),`${videoAlias}-${firstTaskId.slice(0,8)}.mp4`);
    const downloadBytes=await (await import('node:fs/promises')).readFile(await videoDownload.path());
    assert.equal(createHash('sha256').update(downloadBytes).digest('hex'),videoHash);
    diagnostics.video_artifact_byte_identity=true;
    // Authorization matrix inside the fixed entry: a session-less request and
    // an unknown task are rejected without any artifact bytes.
    const anonymousContext=await browser.newContext({viewport:{width,height:900},colorScheme:'light'});
    const artifactQuery=`?tenant=${encodeURIComponent(tenant)}`;
    const anonymousArtifact=await anonymousContext.request.get(origin+`/admin/api/video-tasks/${firstTaskId}/artifact`+artifactQuery);
    assert.equal(anonymousArtifact.status(),401,'artifact endpoint rejects a session without cookies');
    const anonymousBytes=Buffer.from(await anonymousArtifact.body());
    assert.ok(!anonymousBytes.includes(Buffer.from('ftyp')),'anonymous rejection returns no artifact bytes');
    await anonymousContext.close();
    const missingArtifact=await page.request.get(origin+'/admin/api/video-tasks/no-such-video-task/artifact'+artifactQuery);
    assert.equal(missingArtifact.status(),404,'unknown artifact is rejected');
    const missingBytes=Buffer.from(await missingArtifact.body());
    assert.ok(!missingBytes.includes(Buffer.from('ftyp')),'unknown artifact returns no artifact bytes');
    videoPlaybackEvidence.authorization={anonymous_status:anonymousArtifact.status(),anonymous_bytes:anonymousBytes.length,unknown_status:missingArtifact.status(),unknown_bytes:missingBytes.length};
    await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    await page.locator('#detail').waitFor({state:'hidden'});
    stage=`video-first-frame-${width}`;
    await page.locator('#video-image').setInputFiles({name:'first-frame.png',mimeType:'image/png',buffer:makePng(320,300)});
    await page.locator('#content').getByText('已上传首帧').waitFor();
    await page.screenshot({path:`test-results/videos-first-frame-form-${width}.png`,fullPage:true});
    await page.locator('#video-prompt').fill('controlled first frame prompt');
    const frameSubmitted=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/video-tasks'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'提交视频任务',exact:true}).click();
    assert.equal((await frameSubmitted).status(),200);
    // 提交后的 readList 需要一次往返才把新任务并入列表；在那之前旧的
    // 文生视频行仍是首行且已 succeeded，直接取 first 会把旧任务当成首帧
    // 任务（详情自然没有「首帧图生视频」，属页面就绪竞态，不是产品行为）。
    // 就绪条件按任务身份判定：首行已不是提交前的旧任务，再断言数量与类型。
    await page.waitForFunction(previous => {
      const rows = [...document.querySelectorAll('[data-video-task-id]')];
      return rows.length > 1 && rows[0].getAttribute('data-video-task-id') !== previous;
    }, firstTaskId);
    assert.equal(await page.locator('[data-video-task-id]').count(),2,'the first-frame submission adds exactly one task row');
    // 列表新→旧：首帧任务是最新行（first）。
    await page.locator('[data-video-task-id]').first().locator('[data-video-state="succeeded"]').waitFor({timeout:60000});
    const frameTaskId=await page.locator('[data-video-task-id]').first().getAttribute('data-video-task-id');
    await page.locator(`[data-video-task-id="${frameTaskId}"]`).getByRole('button',{name:'查看',exact:true}).click();
    await page.locator('#detail[open]').waitFor({state:'visible'});
    const frameDetailText=await page.locator('#detail-content').textContent();
    assert.ok(frameDetailText.includes('首帧图生视频'),'input type visible in detail');
    // 详情抽屉由列表行渲染；「刷新详情」重新经授权 GET 拉取最新事实。
    const frameDetailReceipt=page.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/video-tasks/${frameTaskId}`&&response.request().method()==='GET');
    await page.getByRole('button',{name:'刷新详情',exact:true}).click();
    assert.equal((await frameDetailReceipt).status(),200);
    await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    diagnostics.video_first_frame_journey=true;
    stage=`video-invalid-image-${width}`;
    await page.locator('#video-image').setInputFiles({name:'tiny.png',mimeType:'image/png',buffer:makePng(100,100)});
    await page.locator('[data-video-form-error]').waitFor();
    assert.ok((await page.locator('[data-video-form-error]').textContent()).includes('图片尺寸无效'));
    assert.equal((await videoFacts()).video_creates,2);
    diagnostics.video_invalid_image_rejected=true;
    stage=`video-failure-${width}`;
    await page.locator('#video-prompt').fill('controlled rejected prompt');
    const rejectedSubmitted=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/video-tasks'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'提交视频任务',exact:true}).click();
    assert.equal((await rejectedSubmitted).status(),200);
    const rejectedRow=page.locator('[data-video-state="failed"]').first();
    await rejectedRow.waitFor();
    const rejectedTaskId=await page.locator('[data-video-task-id]').filter({has:rejectedRow}).getAttribute('data-video-task-id');
    await page.locator(`[data-video-task-id="${rejectedTaskId}"]`).getByRole('button',{name:'查看',exact:true}).click();
    await page.locator('#detail[open]').waitFor({state:'visible'});
    const failureText=await page.locator('#detail-content').textContent();
    assert.ok(failureText.includes('供应商判定内容敏感'),'failure reason mapped');
    assert.ok(failureText.includes('修改提示词或更换图片'),'correction path shown');
    stage=`video-correction-${width}`;
    const refillReceipt=page.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/video-tasks/${rejectedTaskId}`&&response.request().method()==='GET');
    await page.getByRole('button',{name:'按此任务重新填写',exact:true}).click();
    assert.equal((await refillReceipt).status(),200);
    await page.locator('#detail').waitFor({state:'hidden'});
    await page.waitForFunction(()=>document.getElementById('video-prompt')?.value==='controlled rejected prompt');
    await page.locator('#video-prompt').fill('controlled corrected prompt');
    const correctedSubmitted=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/video-tasks'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'提交视频任务',exact:true}).click();
    assert.equal((await correctedSubmitted).status(),200);
    await page.locator('[data-video-task-id]').nth(3).waitFor();
    // 四次厂商创建：文生、首帧、被拒提交、纠正后重提；同操作重放不重复计数。
    assert.equal((await videoFacts()).video_creates,4);
    diagnostics.video_correction_new_operation=true;
    stage=`video-refresh-readback-${width}`;
    await page.reload();
    await page.locator('#workspace').waitFor({state:'visible'});
    await pressNav('视频任务');
    await page.locator(`[data-video-task-id="${firstTaskId}"]`).waitFor();
    assert.equal(await page.locator('[data-video-task-id]').count(),4);
    diagnostics.video_refresh_readback=true;
    await page.screenshot({path:`test-results/videos-${width}.png`,fullPage:true});
    stage=`speech-model-${width}`;
    await pressNav('模型托管');
    await page.getByRole('button',{name:'接入模型',exact:true}).click();
    await page.getByLabel('公共模型名',{exact:true}).fill('voice-'+width);
    await page.getByLabel('能力类型',{exact:true}).selectOption('speech');
    await page.getByLabel('服务',{exact:true}).selectOption(String(upstream));
    await page.getByLabel('远端模型名',{exact:true}).fill('speech-2.8-hd');
    await save(page,'/admin/api/models');
    stage=`speech-grant-${width}`;
    const speechModelRow=page.getByRole('row').filter({hasText:'voice-'+width});
    await speechModelRow.getByRole('button',{name:'租户授权',exact:true}).click();
    await page.getByLabel('允许使用此模型的租户',{exact:true}).selectOption([tenant]);
    await save(page,`/admin/api/models/voice-${width}/tenant-grants`,'PUT',200);
    stage=`speech-price-${width}`;
    await pressNav('定价与账单');
    const speechPriceRow=page.getByRole('row').filter({hasText:'voice-'+width});
    await speechPriceRow.getByRole('button',{name:'发布新价',exact:true}).click();
    await page.getByLabel('服务ID',{exact:true}).fill(String(upstream));
    await page.getByLabel('供应商成本（微美元 / 百万字符）').fill('500000');
    await page.getByLabel('租户价格（微美元 / 百万字符）').fill('1000000');
    await save(page,`/admin/api/models/voice-${width}/prices`);
    stage=`speech-key-grant-${width}`;
    await pressNav('API Keys');
    const speechKeyRow=page.getByRole('row').filter({hasText:'Application '+width});
    await speechKeyRow.getByRole('button',{name:'编辑',exact:true}).click();
    await page.getByLabel('模型授权（可多选）').selectOption(['model-'+width,'voice-'+width]);
    await save(page,`/admin/api/tenants/${tenant}/keys/${issued.id}`,'PATCH',200);
    // 语音合成（流式）：kind=speech 模型、字符定价、Key 授权、真实服务端音色
    // 查询、边生成边播放、停止后立即续接、失败恢复与自动播放拒绝。受控 SSE
    // 夹具显式标注为测试上游，不是真实供应商；无头 Chromium 没有声卡，
    // playing/currentTime 只是首播代理指标。
    stage=`speech-voices-${width}`;
    await pressNav('语音合成');
    await page.locator('#speech-form').waitFor({state:'attached'});
    await page.locator('#speech-model option[value="voice-'+width+'"]').waitFor({state:'attached',timeout:20000});
    await page.getByLabel('语音模型').selectOption('voice-'+width);
    await page.locator('#speech-voice option[value="male-qn-qingse"]').waitFor({state:'attached',timeout:20000});
    assert.ok((await page.locator('#speech-voice').textContent()).includes('青涩青年音色'),'server voice list must render voice_name');
    diagnostics.speech_fetched_at=(await page.locator('text=音色获取时间：').first().textContent()).includes('T');
    await page.getByLabel('文本',{exact:true}).fill('你好，这是一段受控语音合成文本。');
    assert.equal(await page.locator('[data-speech-char-count]').textContent(),'16');
    await page.screenshot({path:`test-results/speech-form-${width}.png`,fullPage:true});
    const upstreamOrigin=new URL(process.env.RELAY_CONSOLE_UPSTREAM).origin;
    const setStreamMode=async mode=>{
      const response=await page.request.post(upstreamOrigin+'/test/speech-stream-mode',{headers:{Authorization:'Bearer controlled-console-upstream','Content-Type':'application/json'},data:{mode}});
      assert.equal(response.status(),200,'controlled stream mode '+mode);
    };
    const speechFacts=async()=>await videoFacts();
    const submitSpeech=async label=>{
      await page.getByLabel('文本',{exact:true}).fill(label);
      const accepted=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/speech/syntheses'&&response.request().method()==='POST');
      await page.getByRole('button',{name:'生成并朗读',exact:true}).click();
      const response=await accepted;
      assert.equal(response.status(),200,'speech stream acceptance');
      const projection=await response.json();
      await page.locator('[data-speech-request-id]').filter({hasText:projection.request_id}).waitFor();
      return projection;
    };
    const releaseSpeechTerminal=async ()=>{
      const response=await page.request.post(upstreamOrigin+'/test/speech-stream-release',{headers:{Authorization:'Bearer controlled-console-upstream','Content-Type':'application/json'},data:{}});
      assert.equal(response.status(),200,'release controlled speech terminal');
      return (await response.json()).released;
    };
    // One in-page probe for the product HTTP -> media pipeline: it records when
    // decodable bytes reached the element (readyState>=2 or a non-empty buffered
    // range) and when playback actually started (playing event with decoded data
    // or non-zero currentTime). Both are page-side timestamps on the same audio
    // element as the upstream first-chunk / release / terminal timestamps.
    const waitDecodableAndPlayback=async ()=>await page.evaluate(()=>new Promise((resolve,reject)=>{
      const audio=document.querySelector('[data-speech-audio]');
      if(!audio)return reject(new Error('audio element missing'));
      const probe={install_at:Date.now(),buffered_at:0,play_at:0,ready_state:0,buffered_end:0,current_time:0};
      let timer,timeout,settled=false;
      const cleanup=()=>{clearInterval(timer);clearTimeout(timeout);audio.removeEventListener('playing',onPlaying);};
      const snapshot=()=>{
        probe.ready_state=audio.readyState;
        probe.buffered_end=audio.buffered.length?audio.buffered.end(0):0;
        probe.current_time=audio.currentTime;
        if(!probe.buffered_at&&(audio.readyState>=2||probe.buffered_end>0))probe.buffered_at=Date.now();
      };
      const finish=()=>{
        if(settled)return;
        settled=true;
        snapshot();
        probe.play_at=Date.now();
        cleanup();
        resolve(probe);
      };
      function onPlaying(){if(audio.readyState>=3||audio.currentTime>0)finish();}
      const tick=()=>{
        snapshot();
        if(audio.currentTime>0)finish();
      };
      audio.addEventListener('playing',onPlaying);
      timer=setInterval(tick,20);
      timeout=setTimeout(()=>{cleanup();reject(new Error('actual playback timeout'))},20000);
      tick();
    }));
    stage=`speech-stream-${width}`;
    await setStreamMode('normal');
    const speechResult=await submitSpeech('你好，这是一段受控语音合成文本。');
    assert.equal(speechResult.state,'started','acceptance returns a started request');
    assert.equal(speechResult.usage_characters,null,'acceptance does not invent usage');
    assert.equal(speechResult.fee_status,'pending','acceptance does not claim a final fee');
    assert.equal(speechResult.stream_url,`speech/syntheses/${speechResult.request_id}/stream`,'acceptance returns the one-shot stream url');
    await page.locator('[data-speech-audio][data-speech-stream="1"]').waitFor();
    const playback=await waitDecodableAndPlayback();
    assert.ok(playback.buffered_at>0,'decodable audio reached the media element');
    assert.ok(playback.buffered_at<=playback.play_at,'decodable bytes precede actual playback');
    // Sample the media clock shortly after the playing event: a non-zero
    // currentTime proves the element is actually advancing, not merely loaded.
    const progress=await page.evaluate(()=>new Promise(resolve=>setTimeout(()=>{
      const audio=document.querySelector('[data-speech-audio]');
      resolve({at:Date.now(),current_time:audio?.currentTime??0,ready_state:audio?.readyState??0,paused:audio?.paused??true});
    },150)));
    assert.ok(progress.current_time>0,'playback progress advances after the playing event');
    const statusAtFirstPlay=(await page.locator('[data-speech-status-text]').textContent()).trim();
    assert.ok(!statusAtFirstPlay.includes('已完成'),'page must still be generating at first playback: '+statusAtFirstPlay);
    // The controlled upstream withholds the remaining frames and the terminal
    // until this release, so the terminal cannot arrive before playback.
    const beforeRelease=await speechFacts();
    assert.ok(beforeRelease.speech_stream_first_chunk_ms>0,'controlled upstream first chunk recorded');
    assert.ok(beforeRelease.speech_stream_first_chunk_ms<=playback.buffered_at,'upstream first chunk precedes the browser decodable checkpoint');
    assert.equal(beforeRelease.speech_stream_terminal_ms,0,'upstream terminal is withheld until playback is confirmed');
    assert.equal(beforeRelease.speech_stream_release_ms,0,'no release was sent before playback');
    await page.screenshot({path:`test-results/speech-stream-${width}.png`,fullPage:true});
    assert.equal(await releaseSpeechTerminal(),true,'a gated stream was waiting for release');
    const releaseAt=Date.now();
    assert.ok(playback.play_at<=releaseAt,'release requested only after actual playback');
    let terminalAt=0;
    for(let attempt=0;attempt<120;attempt+=1){
      const facts=await speechFacts();
      if(facts.speech_stream_terminal_ms>0){terminalAt=facts.speech_stream_terminal_ms;break;}
      await page.waitForTimeout(100);
    }
    assert.ok(terminalAt>0,'controlled upstream terminal timestamp recorded after release');
    assert.ok(releaseAt<=terminalAt,'upstream terminal follows the test release');
    assert.ok(playback.play_at<terminalAt,'first playback must precede the upstream terminal event');
    diagnostics.speech_first_chunk_ms=beforeRelease.speech_stream_first_chunk_ms;
    diagnostics.speech_first_chunk_bytes=beforeRelease.speech_stream_first_chunk_bytes;
    diagnostics.speech_first_buffer_ms=playback.buffered_at;
    diagnostics.speech_first_play_ms=playback.play_at;
    diagnostics.speech_release_ms=releaseAt;
    diagnostics.speech_terminal_ms=terminalAt;
    diagnostics.speech_first_play_before_terminal=true;
    console.log(JSON.stringify({suite:'speech-stream-timeline',width,request_id:speechResult.request_id,first_chunk_ms:beforeRelease.speech_stream_first_chunk_ms,first_chunk_bytes:beforeRelease.speech_stream_first_chunk_bytes,first_buffered_ms:playback.buffered_at,first_play_ms:playback.play_at,release_ms:releaseAt,terminal_ms:terminalAt,ready_state_at_play:playback.ready_state,buffered_end_at_play:playback.buffered_end,current_time_at_play:playback.current_time,progress_ms:progress.at,progress_current_time:progress.current_time,first_play_before_terminal:true}));
    await page.locator('[data-speech-state="completed"]').waitFor({timeout:20000});
    assert.equal(await page.locator('[data-speech-usage]').textContent(),'16','completed receipt shows provider characters');
    assert.equal(await page.locator('[data-speech-fee]').textContent(),'0.000016 USD','completed receipt shows the confirmed fee');
    const downloadPromise=page.waitForEvent('download');
    await page.getByRole('button',{name:'下载 MP3',exact:true}).click();
    const speechDownload=await downloadPromise;
    assert.ok(speechDownload.suggestedFilename().endsWith('.mp3'),'download name must identify MP3');
    await page.screenshot({path:`test-results/speech-result-${width}.png`,fullPage:true});
    stage=`speech-ledger-${width}`;
    await page.getByRole('button',{name:'在调用日志核对',exact:true}).click();
    await page.locator('#page-title').filter({hasText:'调用日志'}).waitFor();
    await page.waitForFunction(id=>document.body.textContent.includes(id),speechResult.request_id);
    const speechLedgerRow=page.getByRole('row').filter({hasText:speechResult.request_id});
    assert.ok((await speechLedgerRow.textContent()).includes('male-qn-qingse'),'ledger row must show the voice id');
    assert.ok((await speechLedgerRow.textContent()).includes('不适用'),'speech token columns must read not applicable');
    const speechLedgerResponse=await page.request.get(origin+'/admin/api/workspace/requests/'+encodeURIComponent(speechResult.request_id)+'?tenant='+encodeURIComponent(tenant));
    assert.equal(speechLedgerResponse.status(),200,'speech ledger detail');
    const speechLedger=await speechLedgerResponse.json();
    assert.equal(speechLedger.usage_characters,16,'ledger usage characters equal the streamed receipt');
    assert.equal(speechLedger.confirmed_characters,16,'confirmed characters equal the streamed receipt');
    const speechCharge=speechLedger.charge_entries?.[0];
    assert.ok(speechCharge,'speech ledger must carry the charge entry');
    assert.equal(speechCharge.characters,16,'charge entry characters equal usage');
    assert.equal(String(speechCharge.fee),'16','charge entry fee equals the confirmed fee');
    assert.equal(String(speechCharge.cost),'8','charge entry cost equals the confirmed cost');
    await speechLedgerRow.getByRole('button',{name:'详情 / 核对',exact:true}).click();
    await page.locator('#detail-content').getByText('追加计费明细').waitFor();
    const speechDetailText=await page.locator('#detail-content').textContent();
    assert.ok(speechDetailText.includes('租户费用（微美元）'),'ledger detail renders the fee label');
    assert.ok(speechDetailText.includes('16'),'ledger detail renders the same fee');
    await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    diagnostics.speech_ledger_fee_match=true;
    // 停止：长延迟夹具保证终止事件尚未发送；页面立即断流并调用幂等停止端点，
    // 上游请求被取消，随后同一页面可立即开始下一次朗读。
    stage=`speech-stop-${width}`;
    await pressNav('语音合成');
    await page.locator('#speech-model option[value="voice-'+width+'"]').waitFor({state:'attached',timeout:20000});
    await page.getByLabel('语音模型').selectOption('voice-'+width);
    await page.waitForFunction(()=>Boolean(document.getElementById('speech-key')?.value));
    await page.locator('#speech-voice option[value="male-qn-qingse"]').waitFor({state:'attached',timeout:20000});
    await setStreamMode('stop');
    const cancelsBefore=(await speechFacts()).speech_stream_cancels;
    const stopSubmission=await submitSpeech('你好，这是一段用于停止的流式朗读文本。');
    await page.locator('[data-speech-audio][data-speech-stream="1"]').waitFor();
    const stopPlayback=await waitDecodableAndPlayback();
    assert.ok(stopPlayback.play_at>0,'stop path reached actual playback before stopping');
    await page.getByRole('button',{name:'停止朗读',exact:true}).click();
    await page.locator('[data-speech-state="stopped"]').waitFor({timeout:15000});
    assert.equal(await page.locator('[data-speech-audio]').count(),0,'stop must detach the media element');
    assert.ok((await page.locator('[data-speech-usage]').textContent()).includes('未知'),'stopped fee stays unknown without a receipt');
    assert.ok((await page.locator('[data-speech-fee]').textContent()).includes('未知'),'stopped fee is not shown as zero');
    let cancelSeen=false;
    for(let attempt=0;attempt<50;attempt+=1){
      if((await speechFacts()).speech_stream_cancels>cancelsBefore){cancelSeen=true;break;}
      await page.waitForTimeout(100);
    }
    assert.ok(cancelSeen,'stop must cancel the upstream request');
    await setStreamMode('normal');
    const restarted=await submitSpeech('停止后立即开始的第二段流式朗读文本。');
    assert.notEqual(restarted.request_id,stopSubmission.request_id,'a new generation uses a new request');
    await page.locator('[data-speech-audio][data-speech-stream="1"]').waitFor();
    await waitDecodableAndPlayback();
    assert.equal(await releaseSpeechTerminal(),true,'restart stream was gated');
    await page.locator('[data-speech-state="completed"]').waitFor({timeout:20000});
    diagnostics.speech_stop_and_restart=true;
    stage=`speech-double-${width}`;
    await page.getByLabel('文本',{exact:true}).fill('双击提交只应产生一次上游合成的文本。');
    const beforeDouble=(await speechFacts()).speech_syntheses;
    const doubleAccepted=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/speech/syntheses'&&response.request().method()==='POST');
    // Two synchronous clicks: Playwright's sequential click() would wait for
    // the disabled button to re-enable after the first generation, which is a
    // second user action rather than a double click.
    await page.evaluate(()=>{const button=document.querySelector('[data-speech-submit]');button.click();button.click();});
    assert.equal((await doubleAccepted).status(),200);
    await page.locator('[data-speech-audio][data-speech-stream="1"]').waitFor();
    assert.equal(await releaseSpeechTerminal(),true,'double-submit stream was gated');
    await page.locator('[data-speech-state="completed"]').waitFor({timeout:20000});
    assert.equal((await speechFacts()).speech_syntheses,beforeDouble+1,'double click opens exactly one upstream synthesis');
    diagnostics.speech_double_submit_once=true;
    stage=`speech-truncated-${width}`;
    await setStreamMode('truncated');
    await submitSpeech('上游截断的受控语音文本。');
    await page.locator('[data-speech-audio]').waitFor();
    await page.locator('[data-speech-state="failed"]').waitFor({timeout:20000});
    assert.ok((await page.locator('[data-speech-form-error]').textContent()).length>0,'truncated stream shows a readable reason');
    await setStreamMode('normal');
    await submitSpeech('失败后恢复的受控语音文本。');
    await page.locator('[data-speech-audio][data-speech-stream="1"]').waitFor();
    assert.equal(await releaseSpeechTerminal(),true,'recovered stream was gated');
    await page.locator('[data-speech-state="completed"]').waitFor({timeout:20000});
    diagnostics.speech_failure_recovery=true;
    stage=`speech-autoplay-${width}`;
    await page.evaluate(()=>{
      window.__speechOriginalPlay=HTMLMediaElement.prototype.play;
      let denied=false;
      HTMLMediaElement.prototype.play=function(){
        if(!denied){denied=true;return Promise.reject(new DOMException('blocked','NotAllowedError'));}
        return window.__speechOriginalPlay.apply(this,arguments);
      };
    });
    await setStreamMode('normal');
    const synthesesBeforeAutoplay=(await speechFacts()).speech_syntheses;
    await submitSpeech('浏览器阻止自动播放的受控文本。');
    await page.locator('[data-speech-autoplay]').waitFor({timeout:15000});
    assert.ok((await page.locator('[data-speech-autoplay-hint]').textContent()).includes('浏览器已阻止自动播放'),'autoplay rejection is explained');
    // The blocked state already opened the one stream fetch; the explicit play
    // click must reuse it and never create another upstream request. The
    // controlled upstream counts the request asynchronously, so wait for the
    // autoplay submission's own receipt before taking the baseline (otherwise
    // a late receipt reads as a second request).
    let autoplayReceiptSeen=false;
    for(let attempt=0;attempt<100;attempt+=1){
      if((await speechFacts()).speech_syntheses>=synthesesBeforeAutoplay+1){autoplayReceiptSeen=true;break;}
      await page.waitForTimeout(50);
    }
    assert.ok(autoplayReceiptSeen,'the autoplay stream reached the controlled upstream');
    const beforeExplicitPlay=(await speechFacts()).speech_syntheses;
    await page.getByRole('button',{name:'开始播放',exact:true}).click();
    await waitDecodableAndPlayback();
    assert.equal(await releaseSpeechTerminal(),true,'autoplay stream was gated');
    await page.locator('[data-speech-state="completed"]').waitFor({timeout:20000});
    assert.equal((await speechFacts()).speech_syntheses,beforeExplicitPlay,'explicit play must not create a second upstream request');
    await page.evaluate(()=>{HTMLMediaElement.prototype.play=window.__speechOriginalPlay;});
    diagnostics.speech_autoplay_recovery=true;
    // AC-2: the controlled upstream toggles an empty catalogue, a business
    // rejection and success so the page's empty state, readable failure and
    // retry are exercised against the real handler.
    stage=`speech-voice-recovery-${width}`;
    const setVoiceMode=async mode=>{
      const response=await page.request.post(upstreamOrigin+'/test/speech-voice-mode',{headers:{Authorization:'Bearer controlled-console-upstream','Content-Type':'application/json'},data:{mode}});
      assert.equal(response.status(),200,'controlled voice mode '+mode);
    };
    await setVoiceMode('empty');
    await pressNav('语音合成');
    await page.locator('#speech-model option[value="voice-'+width+'"]').waitFor({state:'attached',timeout:20000});
    await page.getByLabel('语音模型').selectOption('voice-'+width);
    await page.waitForFunction(()=>Boolean(document.getElementById('speech-key')?.value));
    // refresh=1 bypasses the five-minute catalogue cache populated earlier.
    await page.getByRole('button',{name:'重新查询音色',exact:true}).click();
    await page.locator('#speech-voice option').filter({hasText:'上游未返回系统音色'}).waitFor({state:'attached'});
    assert.equal(await page.locator('[data-speech-audio]').count(),0);
    await setVoiceMode('rejected');
    await page.getByRole('button',{name:'重新查询音色',exact:true}).click();
    await page.locator('[data-speech-voice-error]').waitFor();
    assert.ok((await page.locator('[data-speech-voice-error]').textContent()).includes('上游鉴权失败'),'voice authorization failure is readable');
    await setVoiceMode('ok');
    await page.getByRole('button',{name:'重新查询音色',exact:true}).click();
    await page.locator('#speech-voice option[value="male-qn-qingse"]').waitFor({state:'attached',timeout:20000});
    diagnostics.speech_voice_recovery=true;
    stage=`speech-failure-${width}`;
    await pressNav('语音合成');
    await page.locator('#speech-model option[value="voice-'+width+'"]').waitFor({state:'attached',timeout:20000});
    await page.getByLabel('语音模型').selectOption('voice-'+width);
    await page.locator('#speech-voice option[value="male-qn-qingse"]').waitFor({state:'attached',timeout:20000});
    const beforeRejected=(await speechFacts()).speech_syntheses;
    await page.getByLabel('文本',{exact:true}).fill('controlled speech rejected');
    await page.getByRole('button',{name:'生成并朗读',exact:true}).click();
    await page.locator('[data-speech-form-error]').waitFor();
    const speechFailure=await page.locator('[data-speech-form-error]').textContent();
    assert.ok(speechFailure.includes('上游拒绝了当前文本'),'upstream rejection must be readable');
    assert.equal(await page.locator('[data-speech-audio]').count(),0,'failed response must not become audio');
    assert.equal((await speechFacts()).speech_syntheses,beforeRejected+1,'one rejected submission reaches the upstream once');
    assert.ok((await speechFacts()).speech_voices>=1);
    diagnostics.speech_journey=true;

    // ---- 专属音色（受控复刻夹具；显式标注测试上游，非真实供应商） ----
    // 真实账号/授权样音的 Blocked 结论由 real-speech-clone-private 私有组
    // 记录；这里只证明产品 handler、状态推进、产品音频端点与页面路径。
    stage=`speech-clone-config-${width}`;
    // AC-1: the platform administrator enables the capability through the
    // shipped model-hosting dialog, not only through the admin API.
    await pressNav('模型托管');
    const cloneModelRow=page.getByRole('row').filter({hasText:'voice-'+width});
    await cloneModelRow.getByRole('button',{name:'音色复刻配置',exact:true}).click();
    await page.getByLabel('开启声音复刻',{exact:true}).check();
    const cloneCandidateSelect=page.getByLabel('已用真实账号/合同核对支持复刻的候选',{exact:true});
    const cloneCandidateValues=await cloneCandidateSelect.locator('option').evaluateAll(options=>options.map(option=>option.value));
    assert.ok(cloneCandidateValues.length>=1,'clone dialog lists route candidates');
    await cloneCandidateSelect.selectOption(cloneCandidateValues[0]);
    await save(page,`/admin/api/models/voice-${width}/speech-clone`,'PUT',200);
    const cloneConfig=await (await page.request.get(origin+`/admin/api/models/voice-${width}/speech-clone`)).json();
    assert.equal(cloneConfig.enabled,true,'the model dialog stored the capability');
    assert.ok((cloneConfig.candidates??[]).some(candidate=>candidate.enabled),'the model dialog stored a candidate');
    diagnostics.speech_clone_config=true;

    stage=`speech-design-config-${width}`;
    // AC-1: the platform administrator enables voice design through the shipped
    // model-hosting dialog, independently from the clone capability.
    const designModelRow=page.getByRole('row').filter({hasText:'voice-'+width});
    await designModelRow.getByRole('button',{name:'文字设计配置',exact:true}).click();
    await page.getByLabel('开启文字设计音色',{exact:true}).check();
    const designCandidateSelect=page.getByLabel('已用真实账号/合同核对支持文字设计的候选',{exact:true});
    const designCandidateValues=await designCandidateSelect.locator('option').evaluateAll(options=>options.map(option=>option.value));
    assert.ok(designCandidateValues.length>=1,'design dialog lists route candidates');
    await designCandidateSelect.selectOption(designCandidateValues[0]);
    await save(page,`/admin/api/models/voice-${width}/speech-design`,'PUT',200);
    const designConfig=await (await page.request.get(origin+`/admin/api/models/voice-${width}/speech-design`)).json();
    assert.equal(designConfig.enabled,true,'the model dialog stored the design capability');
    assert.ok((designConfig.candidates??[]).some(candidate=>candidate.enabled),'the model dialog stored a design candidate');
    diagnostics.speech_design_config=true;

    // A deterministic 10 s mono 8 kHz PCM WAV, generated in memory. The sample
    // bytes and filename are never written to the repository or a screenshot.
    const cloneWav=(()=>{
      const milliseconds=10000,rate=8000,dataBytes=rate*milliseconds/1000;
      const buffer=Buffer.alloc(44+dataBytes);
      buffer.write('RIFF',0);buffer.writeUInt32LE(36+dataBytes,4);buffer.write('WAVE',8);
      buffer.write('fmt ',12);buffer.writeUInt32LE(16,16);buffer.writeUInt16LE(1,20);buffer.writeUInt16LE(1,22);
      buffer.writeUInt32LE(rate,24);buffer.writeUInt32LE(rate,28);buffer.writeUInt16LE(1,32);buffer.writeUInt16LE(8,34);
      buffer.write('data',36);buffer.writeUInt32LE(dataBytes,40);buffer.fill(0x80,44);
      return buffer;
    })();

    stage=`speech-clone-create-${width}`;
    await pressNav('语音合成');
    await page.locator('#speech-model option[value="voice-'+width+'"]').waitFor({state:'attached',timeout:20000});
    await page.getByLabel('语音模型').selectOption('voice-'+width);
    await page.locator('[data-speech-clone-section]').waitFor();
    await page.waitForFunction(()=>{const button=[...document.querySelectorAll('button')].find(value=>value.textContent==='创建专属音色');return button&&!button.disabled;},null,{timeout:20000});
    await page.getByRole('button',{name:'创建专属音色',exact:true}).click();
    await page.locator('[data-speech-clone-name]').fill('受控专属音色');
    await page.locator('[data-speech-clone-file]').setInputFiles({name:'sample.wav',mimeType:'audio/wav',buffer:cloneWav});
    await page.locator('[data-speech-clone-sample-meta]').waitFor({timeout:10000});
    assert.ok((await page.locator('[data-speech-clone-sample-meta]').textContent()).includes('10.000 秒'),'local probe reports the real duration');
    await page.locator('[data-speech-clone-demo-text]').fill('这是受控试听文本。');
    await page.locator('[data-speech-clone-consent]').check();
    const cloneAccepted=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/speech/clones'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'提交创建',exact:true}).click();
    const cloneResponse=await cloneAccepted;
    assert.equal(cloneResponse.status(),202,'creation is accepted before any provider call');
    const cloneCreated=await cloneResponse.json();
    assert.equal(cloneCreated.state,'accepted');
    assert.ok(cloneCreated.voice_id.startsWith('mrvc')&&cloneCreated.voice_id.length===28,'server generated the private voice id');
    const cloneRow=page.locator(`[data-speech-clone-record][data-speech-clone-id="${cloneCreated.request_id}"]`);
    await cloneRow.waitFor({timeout:10000});
    await cloneRow.and(page.locator('[data-speech-clone-state="ready"]')).waitFor({timeout:40000});
    await page.screenshot({path:`test-results/speech-clone-${width}.png`,fullPage:true});
    assert.equal((await speechFacts()).speech_clone_uploads,1,'one sample upload per creation');
    assert.equal((await speechFacts()).speech_clone_creates,1,'one clone call per creation');
    assert.equal((await speechFacts()).speech_clone_demos,1,'the preview is fetched server-side once');
    diagnostics.speech_clone_create=true;

    stage=`speech-clone-demo-${width}`;
    await cloneRow.getByRole('button',{name:'试听',exact:true}).click();
    await page.locator('[data-speech-clone-demo-player]').waitFor();
    assert.equal((await speechFacts()).speech_clone_creates,1,'preview playback never re-clones');
    diagnostics.speech_clone_demo=true;

    stage=`speech-clone-synthesize-${width}`;
    await page.getByRole('radio',{name:/我的专属音色/}).check();
    await page.locator(`[data-speech-clone-voice-select] option[value="${cloneCreated.voice_id}"]`).waitFor({state:'attached',timeout:20000});
    await page.getByLabel('文本',{exact:true}).fill('另一段完全不同的受控朗读文本。');
    const cloneSynthesis=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/speech/syntheses'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'生成并朗读',exact:true}).click();
    const cloneSynthesisResponse=await cloneSynthesis;
    assert.equal(cloneSynthesisResponse.status(),200,'synchronous cloned synthesis succeeds');
    const cloneSynthesisProjection=await cloneSynthesisResponse.json();
    assert.equal(cloneSynthesisProjection.voice_id,cloneCreated.voice_id,'the same voice id is used');
    assert.notEqual(cloneSynthesisProjection.request_id,cloneCreated.request_id,'creation and synthesis are separate requests');
    assert.equal(cloneSynthesisProjection.state,'success');
    await page.locator('[data-speech-request-id]').filter({hasText:cloneSynthesisProjection.request_id}).waitFor();
    const cloneSynthesisRow=page.locator(`[data-speech-clone-voice-select] option[value="${cloneCreated.voice_id}"]`);
    assert.equal(await cloneSynthesisRow.count(),1,'the created voice is selectable for new text');
    diagnostics.speech_clone_synthesis=true;

    stage=`speech-clone-system-voice-failure-${width}`;
    // AC-4/QA-3: a failed system-voice catalogue must not hide or disable the
    // private voice that the same account already created.
    await page.getByRole('radio',{name:/系统音色/}).check();
    await setVoiceMode('rejected');
    await page.getByRole('button',{name:'重新查询音色',exact:true}).click();
    await page.locator('[data-speech-voice-error]').waitFor();
    assert.ok((await page.locator('[data-speech-voice-error]').textContent()).includes('上游鉴权失败'),'system voice failure stays readable');
    await page.getByRole('radio',{name:/我的专属音色/}).check();
    await page.locator(`[data-speech-clone-voice-select] option[value="${cloneCreated.voice_id}"]`).waitFor({state:'attached',timeout:20000});
    await page.getByLabel('文本',{exact:true}).fill('系统音色查询失败时仍可朗读的文本。');
    const recoveredSynthesis=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/speech/syntheses'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'生成并朗读',exact:true}).click();
    const recoveredResponse=await recoveredSynthesis;
    assert.equal(recoveredResponse.status(),200,'the private voice synthesizes while the system catalogue fails');
    assert.equal((await recoveredResponse.json()).voice_id,cloneCreated.voice_id,'recovery keeps the same private voice id');
    diagnostics.speech_clone_system_voice_failure=true;
    await page.getByRole('radio',{name:/系统音色/}).check();
    await setVoiceMode('ok');
    await page.getByRole('button',{name:'重新查询音色',exact:true}).click();
    await page.locator('#speech-voice option[value="male-qn-qingse"]').waitFor({state:'attached',timeout:20000});

    stage=`speech-clone-delete-${width}`;
    page.once('dialog',dialog=>dialog.accept());
    await cloneRow.getByRole('button',{name:'删除',exact:true}).click();
    await page.locator(`[data-speech-clone-record][data-speech-clone-id="${cloneCreated.request_id}"][data-speech-clone-state="deleted"]`).waitFor({timeout:20000});
    assert.equal((await speechFacts()).speech_clone_deletes,1,'one delete call');
    diagnostics.speech_clone_delete=true;
    if(width===390){
      const region=page.locator('[role="region"][aria-label="专属音色创建记录"]');
      assert.equal(await region.count(),1,'390px clone records stay in a labelled scroll region');
    }

    stage=`speech-clone-demo-unavailable-${width}`;
    // AC-3/R12: a failed preview download must keep the created voice and show
    // the explicit recovery entry. The controlled upstream fails only the
    // preview URL; the clone call itself is a controlled success.
    const setDemoMode=async mode=>{
      const response=await page.request.post(upstreamOrigin+'/test/speech-clone-demo-mode',{headers:{Authorization:'Bearer controlled-console-upstream','Content-Type':'application/json'},data:{mode}});
      assert.equal(response.status(),200,'controlled demo mode '+mode);
    };
    await setDemoMode('fail');
    await page.getByRole('button',{name:'创建专属音色',exact:true}).click();
    await page.locator('[data-speech-clone-name]').fill('受控试听不可用音色');
    await page.locator('[data-speech-clone-file]').setInputFiles({name:'sample.wav',mimeType:'audio/wav',buffer:cloneWav});
    await page.locator('[data-speech-clone-sample-meta]').waitFor({timeout:10000});
    await page.locator('[data-speech-clone-demo-text]').fill('试听取回会失败的受控文本。');
    await page.locator('[data-speech-clone-consent]').check();
    const unavailableAccepted=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/speech/clones'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'提交创建',exact:true}).click();
    const unavailableResponse=await unavailableAccepted;
    assert.equal(unavailableResponse.status(),202);
    const unavailableCreated=await unavailableResponse.json();
    const unavailableRow=page.locator(`[data-speech-clone-record][data-speech-clone-id="${unavailableCreated.request_id}"]`);
    try {
      await unavailableRow.and(page.locator('[data-speech-clone-state="ready"][data-speech-clone-demo-state="unavailable"]')).waitFor({timeout:40000});
    } catch (error) {
      const detail=await page.request.get(origin+`/admin/api/speech/clones/${encodeURIComponent(unavailableCreated.request_id)}?tenant=${encodeURIComponent(tenant)}`);
      const value=await detail.json();
      console.log(JSON.stringify({suite:'demo-unavailable-debug',state:value.state,demo_state:value.demo_state,demo_error:value.demo_error,row_count:await unavailableRow.count(),row_state:await unavailableRow.getAttribute('data-speech-clone-state'),row_demo:await unavailableRow.getAttribute('data-speech-clone-demo-state')}));
      throw new Error('demo-unavailable row did not settle');
    }
    assert.ok((await unavailableRow.locator('[data-speech-clone-demo-hint]').textContent()).includes('音色已创建，试听暂不可用'),'the page explains the created voice and unavailable preview');
    assert.equal((await speechFacts()).speech_clone_creates,2,'the failed preview never triggers a second clone');
    await page.screenshot({path:`test-results/speech-clone-demo-unavailable-${width}.png`,fullPage:true});
    await unavailableRow.getByRole('button',{name:'用此音色同步朗读',exact:true}).click();
    await page.locator(`[data-speech-clone-voice-select] option[value="${unavailableCreated.voice_id}"]`).waitFor({state:'attached',timeout:20000});
    await page.getByLabel('文本',{exact:true}).fill('试听不可用时改用同一音色同步朗读的文本。');
    const demoRecoveredSynthesis=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/speech/syntheses'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'生成并朗读',exact:true}).click();
    const demoRecovered=await demoRecoveredSynthesis;
    assert.equal(demoRecovered.status(),200,'the created voice reads a different text without a preview');
    assert.equal((await demoRecovered.json()).voice_id,unavailableCreated.voice_id);
    await setDemoMode('ok');
    diagnostics.speech_clone_demo_unavailable=true;

    await page.getByRole('radio',{name:/系统音色/}).check();

    // ---- 文字设计音色（受控设计夹具；显式标注测试上游，非真实供应商） ----
    // 真实账号/模型权限与试听容器由 real-speech-design-private 私有组记录；
    // 这里只证明产品 handler、状态推进、试听解码、显式选定、不同文本合成与删除。
    stage=`speech-design-${width}`;
    await pressNav('语音合成');
    await page.locator('#speech-model option[value="voice-'+width+'"]').waitFor({state:'attached',timeout:20000});
    await page.getByLabel('语音模型').selectOption('voice-'+width);
    await page.locator('[data-speech-design-section]').waitFor();
    await page.waitForFunction(()=>{const button=document.querySelector('[data-speech-design-submit]');return button&&!button.disabled;},null,{timeout:20000});
    await page.locator('[data-speech-design-prompt]').fill('低沉温柔的成年男声，语速平缓。');
    await page.locator('[data-speech-design-preview]').fill('这是受控设计试听文本。');
    const designAccepted=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/speech/designs'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'提交设计',exact:true}).click();
    const designResponse=await designAccepted;
    assert.equal(designResponse.status(),202,'design is accepted before any provider call');
    const designCreated=await designResponse.json();
    assert.equal(designCreated.state,'accepted');
    assert.equal(designCreated.voice_id,null,'the vendor id is not invented at admission');
    const designRow=page.locator(`[data-speech-design-record][data-speech-design-id="${designCreated.request_id}"]`);
    await designRow.and(page.locator('[data-speech-design-state="ready"]')).waitFor({timeout:40000});
    assert.equal((await speechFacts()).speech_design_creates,1,'one design call per design');
    const designedDetail=await (await page.request.get(origin+`/admin/api/speech/designs/${encodeURIComponent(designCreated.request_id)}?tenant=${encodeURIComponent(tenant)}`)).json();
    assert.ok(designedDetail.voice_id,'the vendor generated voice id is stored');
    assert.equal(designedDetail.demo_state,'ready','the controlled trial decoded to a playable WAV');
    await page.screenshot({path:`test-results/speech-design-${width}.png`,fullPage:true});
    diagnostics.speech_design_create=true;

    stage=`speech-design-trial-${width}`;
    await designRow.getByRole('button',{name:'试听',exact:true}).click();
    await page.locator('[data-speech-design-demo-player]').waitFor();
    assert.equal((await speechFacts()).speech_design_creates,1,'trial playback never redesigns');
    diagnostics.speech_design_trial=true;

    stage=`speech-design-select-${width}`;
    const designAvailableRow=page.locator(`[data-speech-design-available-item][data-speech-design-id="${designCreated.request_id}"]`);
    await designAvailableRow.waitFor({timeout:20000});
    const synthBeforeDesign=(await speechFacts()).speech_syntheses;
    await designAvailableRow.getByRole('button',{name:'选定',exact:true}).click();
    await designAvailableRow.and(page.locator('[data-speech-design-selected="1"]')).waitFor({timeout:20000});
    assert.equal((await speechFacts()).speech_syntheses,synthBeforeDesign,'selection never calls a provider');
    diagnostics.speech_design_select=true;

    stage=`speech-design-synthesize-${width}`;
    await page.getByRole('radio',{name:/我的设计音色/}).check();
    await page.locator('[data-speech-design-voice-select]').filter({hasText:designedDetail.voice_id}).waitFor({timeout:20000});
    await page.getByLabel('文本',{exact:true}).fill('用设计音色朗读另一段完全不同的受控文本。');
    const designSynthesis=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/speech/syntheses'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'生成并朗读',exact:true}).click();
    const designSynthesisResponse=await designSynthesis;
    assert.equal(designSynthesisResponse.status(),200,'synchronous design synthesis succeeds');
    const designSynthesisProjection=await designSynthesisResponse.json();
    assert.equal(designSynthesisProjection.voice_id,designedDetail.voice_id,'the selected design voice is used');
    assert.notEqual(designSynthesisProjection.request_id,designCreated.request_id,'design and synthesis are separate requests');
    assert.equal((await speechFacts()).speech_design_creates,1,'synthesis never redesigns');
    diagnostics.speech_design_synthesis=true;

    stage=`speech-design-delete-${width}`;
    page.once('dialog',dialog=>dialog.accept());
    await designAvailableRow.getByRole('button',{name:'删除',exact:true}).click();
    await page.locator(`[data-speech-design-record][data-speech-design-id="${designCreated.request_id}"][data-speech-design-state="deleted"]`).waitFor({timeout:20000});
    assert.equal((await speechFacts()).speech_design_deletes,1,'one delete call');
    diagnostics.speech_design_delete=true;
    if(width===390){
      assert.equal(await page.locator('[role="region"][aria-label="文字设计记录"]').count(),1,'390px design records stay in a labelled scroll region');
    }
    await page.getByRole('radio',{name:/系统音色/}).check();

    // ---- 后台长文本配音（受控异步上游；显式标注测试夹具） ----
    // 服务端持久任务、按上游任务标识查询、产品自存音频与刷新恢复都在真实
    // Go 处理器 + SQLite 上验证；受控夹具不是真实供应商能力证据。
    stage=`speech-async-config-${width}`;
    await pressNav('模型托管');
    const asyncModelRow=page.getByRole('row').filter({hasText:'voice-'+width});
    await asyncModelRow.getByRole('button',{name:'长文本配置',exact:true}).click();
    await page.getByLabel('开启后台长文本配音',{exact:true}).check();
    await page.getByLabel('计数字符上限（汉字计 2，其他计 1）',{exact:true}).fill('100');
    await save(page,`/admin/api/models/voice-${width}/speech-async`,'PUT',200);
    const asyncProfileResponse=await page.request.get(origin+`/admin/api/models/voice-${width}/speech-async`);
    assert.equal(asyncProfileResponse.status(),200);
    const asyncProfile=await asyncProfileResponse.json();
    assert.equal(asyncProfile.enabled,true,'capability switch is stored');
    assert.equal(asyncProfile.character_limit,100,'explicit counted limit is stored');
    diagnostics.speech_async_config=true;

    stage=`speech-async-limit-${width}`;
    await pressNav('语音合成');
    await page.locator('#speech-model option[value="voice-'+width+'"]').waitFor({state:'attached',timeout:20000});
    await page.getByLabel('语音模型').selectOption('voice-'+width);
    await page.locator('#speech-voice option[value="male-qn-qingse"]').waitFor({state:'attached',timeout:20000});
    await page.getByLabel('后台长文本配音',{exact:true}).check();
    await page.locator('[data-speech-mode="async"]').waitFor();
    const asyncFacts=async()=>await speechFacts();
    const asyncSubmitsBefore=(await asyncFacts()).speech_async_submits;
    const overLimitText='汉'.repeat(51);
    await page.getByLabel('文本',{exact:true}).fill(overLimitText);
    assert.equal(await page.locator('[data-speech-async-char-count]').textContent(),'102','Han counts two counted characters');
    await page.locator('[data-speech-async-limit-warning]').waitFor();
    await page.getByRole('button',{name:'提交后台长文本配音',exact:true}).click();
    await page.waitForTimeout(300);
    assert.equal((await asyncFacts()).speech_async_submits,asyncSubmitsBefore,'over-limit text never reaches the upstream');
    assert.equal(await page.getByLabel('文本',{exact:true}).inputValue(),overLimitText,'the over-limit input is kept, not truncated');
    diagnostics.speech_async_limit=true;

    stage=`speech-async-submit-${width}`;
    await page.getByLabel('文本',{exact:true}).fill('汉'.repeat(50));
    assert.equal(await page.locator('[data-speech-async-char-count]').textContent(),'100','the boundary equals the stored limit');
    const asyncAccepted=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/speech/async-syntheses'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'提交后台长文本配音',exact:true}).click();
    const asyncResponse=await asyncAccepted;
    assert.equal(asyncResponse.status(),200,'background submission is accepted');
    const asyncProjection=await asyncResponse.json();
    assert.equal(asyncProjection.state,'queued','confirmed provider task id moves to queued');
    assert.equal(asyncProjection.text_characters,100,'the counted snapshot is stored');
    assert.equal(asyncProjection.usage_characters,null,'acceptance does not invent usage');
    // The immediate result card and the durable task-list row intentionally show
    // the same request id; assert each surface with its own selector so the
    // journey never relies on an ambiguous match.
    const asyncResultCard=page.locator(`[data-speech-async-result][data-speech-async-task-id="${asyncProjection.request_id}"]`);
    await asyncResultCard.waitFor();
    assert.equal(await asyncResultCard.getAttribute('data-speech-async-state'),'queued','the immediate result card shows the durable queued state');
    await page.locator(`[data-speech-async-tasks] tr[data-speech-async-task-id="${asyncProjection.request_id}"]`).waitFor({timeout:20000});
    assert.equal((await asyncFacts()).speech_async_submits,asyncSubmitsBefore+1,'one upstream submission per accepted task');
    await page.screenshot({path:`test-results/speech-async-${width}.png`,fullPage:true});
    diagnostics.speech_async_submit=true;

    // Leave the page immediately: the task must survive a real browser reload.
    stage=`speech-async-refresh-${width}`;
    await page.reload();
    await page.locator('#workspace').waitFor({state:'visible'});
    await pressNav('语音合成');
    await page.getByLabel('后台长文本配音',{exact:true}).check();
    await page.locator(`[data-speech-async-tasks] tr[data-speech-async-task-id="${asyncProjection.request_id}"]`).waitFor({timeout:20000});
    assert.equal((await asyncFacts()).speech_async_submits,asyncSubmitsBefore+1,'refresh never resubmits');
    diagnostics.speech_async_refresh=true;

    stage=`speech-async-success-${width}`;
    const setAsyncMode=async mode=>{
      const response=await page.request.post(upstreamOrigin+'/test/speech-async-mode',{headers:{Authorization:'Bearer controlled-console-upstream','Content-Type':'application/json'},data:{mode}});
      assert.equal(response.status(),200,'controlled async mode '+mode);
    };
    await setAsyncMode('success');
    await page.locator(`[data-speech-async-tasks] tr[data-speech-async-task-id="${asyncProjection.request_id}"][data-speech-async-state="succeeded"]`).waitFor({timeout:25000});
    const asyncQueriesAfter=(await asyncFacts()).speech_async_queries;
    assert.ok(asyncQueriesAfter>=1,'the worker queried the provider task status');
    assert.ok((await asyncFacts()).speech_async_retrieves>=1,'the product retrieved its own audio copy');
    if(width===390){
      const region=page.locator('[role="region"][aria-label*="后台配音任务"]');
      assert.equal(await region.count(),1,'390px task list stays in a labelled scroll region');
    }
    diagnostics.speech_async_worker=true;

    stage=`speech-async-detail-${width}`;
    const asyncRow=page.locator(`[data-speech-async-tasks] tr[data-speech-async-task-id="${asyncProjection.request_id}"]`);
    await asyncRow.getByRole('button',{name:'详情',exact:true}).click();
    await page.locator('#detail[open]').waitFor({state:'visible'});
    const asyncDetailText=await page.locator('#detail-content').textContent();
    assert.ok(asyncDetailText.includes('controlled-async-task'),'detail shows the confirmed provider task id');
    assert.ok(asyncDetailText.includes('字符用量'),'detail shows the character usage');
    assert.ok(asyncDetailText.includes('provider_receipt'),'detail shows the receipt-based fee source');
    const asyncAudio=await page.request.get(origin+'/admin/api/speech/async-syntheses/'+encodeURIComponent(asyncProjection.request_id)+'/audio?download=1');
    assert.equal(asyncAudio.status(),200,'successful audio is downloadable inside the retention period');
    assert.equal((await asyncAudio.body()).toString('utf8'),speechAudioPayload,'download bytes equal the product-owned copy');
    const asyncDownloadPromise=page.waitForEvent('download');
    await page.locator('#detail-content').getByRole('button',{name:'下载 MP3',exact:true}).click();
    const asyncDownload=await asyncDownloadPromise;
    assert.ok(asyncDownload.suggestedFilename().endsWith('.mp3'),'background audio download name identifies MP3');
    diagnostics.speech_async_download=true;

    stage=`speech-async-ledger-${width}`;
    await page.locator('#detail-content').getByRole('button',{name:'在调用日志中核对',exact:true}).click();
    await page.locator('#page-title').filter({hasText:'调用日志'}).waitFor();
    await page.waitForFunction(id=>document.body.textContent.includes(id),asyncProjection.request_id);
    const asyncLedgerResponse=await page.request.get(origin+'/admin/api/workspace/requests/'+encodeURIComponent(asyncProjection.request_id)+'?tenant='+encodeURIComponent(tenant));
    assert.equal(asyncLedgerResponse.status(),200,'background request is in the call ledger');
    const asyncLedger=await asyncLedgerResponse.json();
    assert.equal(asyncLedger.audio_path,`speech/async-syntheses/${asyncProjection.request_id}/audio`,'ledger links the capability-owned audio path');
    assert.equal(asyncLedger.usage_characters,4,'ledger usage equals the provider receipt');
    await page.screenshot({path:`test-results/speech-async-ledger-${width}.png`,fullPage:true});
    assert.equal(asyncLedger.confirmed_characters,4,'confirming characters aggregate the charge entry, not zero');
    assert.equal(asyncLedger.confirmed_characters,asyncLedger.usage_characters,'call log agrees with the task detail character count');
    const asyncLedgerRow=page.getByRole('row').filter({hasText:asyncProjection.request_id});
    assert.ok((await asyncLedgerRow.textContent()).includes('4 / 4'),'ledger row renders usage / confirmed characters');
    diagnostics.speech_async_ledger=true;

    // ---- Seedance 2.0 controlled journey (explicitly labelled test upstream) ----
    stage=`seedance-setup-${width}`;
    const seedanceToken='controlled-seedance-upstream';
    const arkOrigin=new URL(process.env.RELAY_CONSOLE_UPSTREAM).origin;
    const arkUpstreamResponse=await page.request.post(origin+'/admin/api/upstreams',{headers:{'X-CSRF-Token':sessionFacts.csrf,Origin:origin},data:{name:'Seedance controlled '+width,url:arkOrigin+'/ark/api/v3',token:seedanceToken,enabled:true,provider:'seedance'}});
    assert.equal(arkUpstreamResponse.status(),201,'seedance upstream is declared with provider=seedance');
    const arkUpstream=await arkUpstreamResponse.json();
    assert.equal(arkUpstream.provider,'seedance');
    const seedanceAlias=`seedance-${width}`;
    const seedanceModelId='doubao-seedance-2-0-260128';
    const seedanceCreation=await page.request.post(origin+'/admin/api/models',{headers:{'X-CSRF-Token':sessionFacts.csrf,Origin:origin},data:{alias:seedanceAlias,kind:'video',enabled:true,candidates:[{upstream_id:arkUpstream.id,remote_model:seedanceModelId,enabled:true,priority:0,weight:1}]}});
    assert.equal(seedanceCreation.status(),201,'seedance video model accepts the fixed remote model');
    assert.equal((await page.request.put(origin+`/admin/api/models/${seedanceAlias}/tenant-grants`,{headers:{'X-CSRF-Token':sessionFacts.csrf,Origin:origin},data:{tenants:[tenant]}})).status(),200);
    const seedanceFacts=async()=>await videoFacts();
    stage=`seedance-provider-${width}`;await pressNav('视频任务');
    await page.getByLabel('厂商').selectOption('seedance');
    await page.waitForFunction(alias=>document.getElementById('video-model')?.value===alias,seedanceAlias);
    const seedanceResolutionOptions=await page.locator('#video-resolution option').evaluateAll(values=>values.map(value=>value.value));
    assert.ok(seedanceResolutionOptions.includes('4k'),'seedance exposes its own resolution domain');
    assert.ok(!seedanceResolutionOptions.includes('768P'),'minimax resolutions are not offered to seedance');
    const seedanceRatioOptions=await page.locator('#video-ratio option').evaluateAll(values=>values.map(value=>value.value));
    assert.ok(seedanceRatioOptions.includes('adaptive'),'seedance exposes the documented ratio enum');
    assert.ok((await page.locator('#content').textContent()).includes('300–6000'),'seedance image bounds are shown');
    await page.screenshot({path:`test-results/videos-seedance-form-${width}.png`,fullPage:true});
    diagnostics.video_provider_selection=true;
    stage=`seedance-text-submit-${width}`;
    await page.locator('#video-prompt').fill('controlled seedance prompt');
    await page.getByLabel('时长秒（4–15，可留空）').fill('5');
    await page.locator('#video-resolution').selectOption('720p');
    await page.locator('#video-ratio').selectOption('16:9');
    const seedanceBefore=(await seedanceFacts()).seedance_creates;
    const seedanceSubmitted=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/video-tasks'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'提交视频任务',exact:true}).click();
    // 提交响应先于页面 readList 返回：直接取首行会在旧任务仍在首行时
    // 拿到旧标识（随后 waitFor succeeded 立即通过，详情却是别的厂商）。
    // 任务标识以提交回执为准，再等待该行并入列表（同首帧旅程的就绪条件）。
    const seedanceSubmitResponse=await seedanceSubmitted;
    assert.equal(seedanceSubmitResponse.status(),200);
    const seedanceCreatedTask=await seedanceSubmitResponse.json();
    const seedanceTaskId=String(seedanceCreatedTask.id);
    const seedanceRow=page.locator(`[data-video-task-id="${seedanceTaskId}"]`);
    await seedanceRow.waitFor();
    assert.ok((await seedanceRow.textContent()).includes('Seedance'),'the task row shows the bound provider');
    const seedanceFactsAfter=await seedanceFacts();
    assert.equal(seedanceFactsAfter.seedance_creates,seedanceBefore+1,'one create per submission');
    assert.equal(seedanceFactsAfter.seedance_last.model,seedanceModelId,'create uses the fixed Seedance model');
    assert.deepEqual(seedanceFactsAfter.seedance_last.types,['text']);
    assert.equal(seedanceFactsAfter.seedance_last.resolution,'720p');
    assert.equal(seedanceFactsAfter.seedance_last.ratio,'16:9');
    assert.equal(seedanceFactsAfter.seedance_last.duration,5);
    stage=`seedance-duplicate-${width}`;
    await page.getByRole('button',{name:'提交视频任务',exact:true}).click();
    await page.waitForTimeout(700);
    assert.equal((await seedanceFacts()).seedance_creates,seedanceBefore+1,'same-operation replay never creates a second provider task');
    stage=`seedance-success-${width}`;
    await page.locator(`[data-video-task-id="${seedanceTaskId}"] [data-video-state="succeeded"]`).waitFor({timeout:60000});
    await page.locator(`[data-video-task-id="${seedanceTaskId}"]`).getByRole('button',{name:'查看',exact:true}).click();
    await page.locator('#detail[open]').waitFor({state:'visible'});
    await page.locator('#detail-title').filter({hasText:seedanceTaskId}).waitFor();
    const seedanceDetailText=await page.locator('#detail-content').textContent();
    assert.ok(seedanceDetailText.includes('Seedance（方舟）'),'detail shows the provider');
    assert.ok(seedanceDetailText.includes(seedanceModelId),'detail shows the actual remote model');
    assert.ok(seedanceDetailText.includes('4321 token'),'detail shows provider-native token usage');
    assert.equal(await page.locator('#detail-content [data-video-fee]').first().textContent(),'未知');
    await clearCspViolations();
    const seedancePlayback=await expectVideoPlayback(page,{provider:'seedance',taskId:seedanceTaskId,width});
    const seedanceViolations=await cspViolations();
    assert.deepEqual(seedanceViolations,[],'seedance preview creates no CSP violation');
    seedancePlayback.csp_violations=seedanceViolations;
    videoPlaybackEvidence.samples.push(seedancePlayback);
    videoPlaybackEvidence.screenshots.push(seedancePlayback.screenshot);
    videoPlaybackEvidence.csp_violations.push(...seedanceViolations);
    const [seedanceDownload]=await Promise.all([page.waitForEvent('download'),page.getByRole('button',{name:'下载视频',exact:true}).click()]);
    assert.equal(seedanceDownload.suggestedFilename(),`${seedanceAlias}-${seedanceTaskId.slice(0,8)}.mp4`);
    const seedanceBytes=await (await import('node:fs/promises')).readFile(await seedanceDownload.path());
    assert.equal(createHash('sha256').update(seedanceBytes).digest('hex'),videoHash,'seedance artifact bytes match the stored copy');
    await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    await page.locator('#detail').waitFor({state:'hidden'});
    diagnostics.video_seedance_text=true;
    videoPlaybackEvidence.result=videoPlaybackEvidence.samples.length===2?'passed':'failed';
    assert.deepEqual(videoPlaybackEvidence.csp_violations,[],'neither provider preview triggers a CSP violation');
    await writeFile(`test-results/video-playback-${width}.json`,JSON.stringify(videoPlaybackEvidence,null,2)+'\n');
    stage=`seedance-first-frame-${width}`;
    await page.locator('#video-image').setInputFiles({name:'seedance-frame.png',mimeType:'image/png',buffer:makePng(320,300)});
    await page.locator('#content').getByText('已上传首帧').waitFor();
    await page.locator('#video-prompt').fill('controlled seedance first frame');
    const seedanceFrameSubmitted=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/video-tasks'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'提交视频任务',exact:true}).click();
    const seedanceFrameResponse=await seedanceFrameSubmitted;
    assert.equal(seedanceFrameResponse.status(),200);
    const seedanceFrameFacts=await seedanceFacts();
    assert.deepEqual(seedanceFrameFacts.seedance_last.roles,['first_frame'],'first frame is sent with an explicit role');
    assert.equal(seedanceFrameFacts.seedance_last.has_image,true);
    assert.ok(seedanceFrameFacts.seedance_last.image_prefix.startsWith('data:image/png;base64,'),'image travels as a data URL, never a link');
    const seedanceFrameCreatedTask=await seedanceFrameResponse.json();
    const seedanceFrameId=String(seedanceFrameCreatedTask.id);
    await page.locator(`[data-video-task-id="${seedanceFrameId}"]`).waitFor({timeout:15000});
    await page.locator(`[data-video-task-id="${seedanceFrameId}"] [data-video-state="succeeded"]`).waitFor({timeout:60000});
    await page.locator(`[data-video-task-id="${seedanceFrameId}"]`).getByRole('button',{name:'查看',exact:true}).click();
    await page.locator('#detail[open]').waitFor({state:'visible'});
    await page.locator('#detail-title').filter({hasText:seedanceFrameId}).waitFor();
    assert.ok((await page.locator('#detail-content').textContent()).includes('首帧图生视频'));
    await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    diagnostics.video_seedance_first_frame=true;
    stage=`seedance-image-bounds-${width}`;
    const seedanceCreatesBeforeBounds=(await seedanceFacts()).seedance_creates;
    await page.locator('#video-image').setInputFiles({name:'too-small-for-seedance.png',mimeType:'image/png',buffer:makePng(280,280)});
    await page.locator('[data-video-form-error]').waitFor();
    assert.ok((await page.locator('[data-video-form-error]').textContent()).includes('图片尺寸无效'),'the server enforces the Seedance 300px lower bound');
    assert.equal((await seedanceFacts()).seedance_creates,seedanceCreatesBeforeBounds,'rejected upload never reaches the provider');
    await page.getByRole('button',{name:'移除首帧图片'}).click();
    diagnostics.video_seedance_image_bounds=true;
    stage=`seedance-failure-${width}`;
    await page.locator('#video-prompt').fill('controlled seedance rejected');
    const seedanceRejectedSubmit=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/video-tasks'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'提交视频任务',exact:true}).click();
    const seedanceRejectedResponse=await seedanceRejectedSubmit;
    assert.equal(seedanceRejectedResponse.status(),200);
    const seedanceFailedId=(await seedanceRejectedResponse.json()).id;
    await page.locator(`[data-video-task-id="${seedanceFailedId}"] [data-video-state="failed"]`).waitFor();
    await page.locator(`[data-video-task-id="${seedanceFailedId}"]`).getByRole('button',{name:'查看',exact:true}).click();
    await page.locator('#detail[open]').waitFor({state:'visible'});
    assert.ok((await page.locator('#detail-content').textContent()).includes('供应商判定内容敏感'));
    await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    stage=`seedance-denied-${width}`;
    await page.locator('#video-prompt').fill('controlled seedance denied');
    const seedanceDeniedSubmit=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/video-tasks'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'提交视频任务',exact:true}).click();
    const seedanceDeniedResponse=await seedanceDeniedSubmit;
    assert.equal(seedanceDeniedResponse.status(),200);
    const seedanceDeniedId=(await seedanceDeniedResponse.json()).id;
    await page.locator(`[data-video-task-id="${seedanceDeniedId}"] [data-video-state="failed"]`).waitFor();
    await page.locator(`[data-video-task-id="${seedanceDeniedId}"]`).getByRole('button',{name:'查看',exact:true}).click();
    await page.locator('#detail[open]').waitFor({state:'visible'});
    assert.ok((await page.locator('#detail-content').textContent()).includes('供应商模型不可用'),'model permission failure maps to a Chinese reason');
    await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    stage=`seedance-expired-${width}`;
    await page.locator('#video-prompt').fill('controlled seedance expired');
    const seedanceExpiredSubmit=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/video-tasks'&&response.request().method()==='POST');
    await page.getByRole('button',{name:'提交视频任务',exact:true}).click();
    const seedanceExpiredResponse=await seedanceExpiredSubmit;
    assert.equal(seedanceExpiredResponse.status(),200);
    const seedanceExpiredId=(await seedanceExpiredResponse.json()).id;
    await page.locator(`[data-video-task-id="${seedanceExpiredId}"] [data-video-state="failed"]`).waitFor();
    await page.locator(`[data-video-task-id="${seedanceExpiredId}"]`).getByRole('button',{name:'查看',exact:true}).click();
    await page.locator('#detail[open]').waitFor({state:'visible'});
    const seedanceExpiredText=await page.locator('#detail-content').textContent();
    assert.ok(seedanceExpiredText.includes('供应商任务已超时'),'expired maps to a terminal failure with a correction path');
    assert.ok(seedanceExpiredText.includes('expired'),'the provider raw state stays visible');
    await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    diagnostics.video_seedance_expired=true;
    stage=`seedance-refresh-${width}`;
    await page.reload();
    await page.locator('#workspace').waitFor({state:'visible'});
    await pressNav('视频任务');
    await page.locator(`[data-video-task-id="${seedanceTaskId}"]`).waitFor();
    assert.ok((await page.locator(`[data-video-task-id="${seedanceTaskId}"]`).textContent()).includes('Seedance'));
    diagnostics.video_seedance_refresh=true;
    await page.screenshot({path:`test-results/videos-seedance-${width}.png`,fullPage:true});
    stage=`quota-${width}`;await pressNav('配额与预算');await page.getByRole('button',{name:'调整租户限额'}).click();await page.getByLabel('本周期次数').fill('3');await save(page,`/admin/api/tenants/${tenant}/limits`,'PUT',200);await pressNav('调用测试');await page.getByLabel('应用API Key（不会保存）').fill(issued.key);await page.locator('#call-model').selectOption('model-'+width);await page.getByLabel('消息',{exact:true}).fill('second controlled input');const denied=page.waitForResponse(response=>new URL(response.url()).pathname==='/v1/chat/completions');await page.getByRole('button',{name:'发送',exact:true}).click();assert.equal((await denied).status(),429);await page.locator('#call-output').getByText('本周期调用次数已用尽').waitFor();diagnostics.playground_limit_reason=true;
    stage=`usage-summary-${width}`;
    // Harness-only fixture preparation: one isolated tenant with 26 alias
    // groups, an inclusive 2026-09-01 window, every fee state and a >2^53 fee.
    // The route lives only in tests/browser and needs the per-run capability.
    const usageSeeded=await page.request.post(origin+'/test/seed-usage',{headers:{'X-Test-Seed-Token':process.env.RELAY_CONSOLE_SEED_TOKEN||''}});
    assert.equal(usageSeeded.status(),200,'usage fixture seed');
    const usageFixture=await usageSeeded.json();
    await page.reload();
    await page.locator('#workspace').waitFor({state:'visible'});
    await page.locator(`#tenant option[value="${usageFixture.tenant}"]`).waitFor({state:'attached'});
    await page.locator('#tenant').selectOption(usageFixture.tenant);
    await page.waitForFunction(id=>new URLSearchParams(location.hash.split('?')[1]||'').get('tenant')===id,usageFixture.tenant);
    await pressNav('用量分析');
    const usageSummary=page.locator('[aria-label="筛选范围费用合计"]');
    await usageSummary.getByText('共 27 条请求').waitFor();
    const seededTotals=await usageSummary.textContent();
    assert.ok(seededTotals.includes('已确认租户费合计 9007199254.762203 USD'),'scope fee above 2^53 must stay exact');
    assert.ok(seededTotals.includes('已确认供应商成本合计 0.002311 USD'),'scope cost total');
    assert.ok(seededTotals.includes('保守预留（非实际费用）0.000777 USD'),'reserved is not a charged fee');
    assert.ok(seededTotals.includes('已定稿 24 · 待确认/未知 1 · 未计费 2'),'three fee states are distinguishable');
    assert.ok(seededTotals.includes('其中真实零费用 4 条'),'real zero excludes pending');
    await usageSummary.getByText('存在待确认记录：上述已确认合计不是最终总额。').waitFor();
    // The explicit unknown identity group is explained outside the 25-row
    // table paging, and its zero amount is already inside the scope total.
    await usageSummary.getByText('模型身份未知：1 条请求，已确认租户费 0.000000 USD（已计入上方合计）').waitFor();
    stage=`usage-model-identity-${width}`;
    // Stable identities: a renamed/re-aliased model keeps one row and its
    // history, two distinct models share a display name, and deleted,
    // disabled and unknown identities stay separately explainable.
    const historyRow=page.getByRole('row').filter({hasText:'显示模型 01'}).first();
    await historyRow.waitFor();
    assert.ok((await historyRow.textContent()).includes('历史名称：显示模型 01 旧名'),'request-time name history is shown');
    assert.equal(await page.getByRole('row').filter({hasText:'显示模型 21'}).count(),2,'same display name stays two rows');
    await page.getByRole('row').filter({hasText:'停用模型'}).waitFor();
    assert.ok((await page.getByRole('row').filter({hasText:'停用模型'}).textContent()).includes('已停用'),'disabled identity status');
    assert.ok((await page.getByRole('row').filter({hasText:'已删除模型'}).textContent()).includes('记录缺失（已删除）'),'deleted identity status');
    const stableID=(await historyRow.locator('.technical-value').textContent())||'';
    assert.ok(/^mdl_[0-9a-f]{24}$/.test(stableID),'stable model identity is shown in full');
    await page.screenshot({path:`test-results/after-usage-summary-${width}.png`,fullPage:true});
    stage=`usage-summary-paging-${width}`;
    await page.getByRole('button',{name:'下一组',exact:true}).click();
    await page.locator('#content').getByText('第2组 · 共26项').waitFor();
    assert.equal(await usageSummary.textContent(),seededTotals,'paging must not change the scope total');
    // The list searches the whole row JSON, so the request-time alias reaches
    // the group even though the visible identity column shows the display name.
    await page.getByLabel('搜索当前列表').fill('usage-alias-26');
    const largeRow=page.getByRole('row').filter({hasText:'大额模型'});
    await largeRow.waitFor();
    assert.ok((await largeRow.textContent()).includes('mdl_'),'stable identity row keeps its stable id');
    assert.equal(await usageSummary.textContent(),seededTotals,'client search must not change the scope total');
    // Search also matches the request-time history name and the stable id.
    await page.getByLabel('搜索当前列表').fill('显示模型 01 旧名');
    await page.getByRole('row').filter({hasText:'历史名称：显示模型 01 旧名'}).waitFor();
    assert.equal(await usageSummary.textContent(),seededTotals,'history-name search must not change the scope total');
    await page.getByLabel('搜索当前列表').fill(stableID);
    await page.getByRole('row').filter({hasText:stableID}).waitFor();
    assert.equal(await page.locator('#content tbody tr').count(),1,'stable id search filters visible rows only');
    assert.equal(await usageSummary.textContent(),seededTotals,'stable id search must not change the scope total');
    await page.getByLabel('搜索当前列表').fill('');
    stage=`usage-summary-window-${width}`;
    const windowResponse=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/usage');
    await page.getByLabel('起始UTC时间').fill('2026-09-01T00:00:00Z');
    await page.getByLabel('截止UTC时间').fill('2026-09-01T23:59:59Z');
    await page.getByRole('button',{name:'筛选',exact:true}).click();
    assert.equal((await windowResponse).status(),200);
    await usageSummary.getByText('共 26 条请求').waitFor();
    const windowTotals=await usageSummary.textContent();
    assert.ok(windowTotals.includes('起始 2026-09-01T00:00:00Z · 截止 2026-09-01T23:59:59Z'),'applied UTC window is echoed');
    assert.ok(windowTotals.includes('已确认租户费合计 0.021210 USD'),'window total excludes the row after 23:59:59');
    assert.ok(!windowTotals.includes('9007199254.762203 USD'),'out-of-window amount leaves the total');
    stage=`usage-summary-open-end-${width}`;
    const openResponse=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/usage');
    await page.getByLabel('截止UTC时间').fill('');
    await page.getByRole('button',{name:'筛选',exact:true}).click();
    assert.equal((await openResponse).status(),200);
    await usageSummary.getByText('共 27 条请求').waitFor();
    assert.ok((await usageSummary.textContent()).includes('截止 未设置'),'one open end is shown explicitly');
    stage=`usage-summary-recovery-${width}`;
    await page.getByLabel('起始UTC时间').fill('not-a-time');
    const invalidResponse=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/usage');
    await page.getByRole('button',{name:'筛选',exact:true}).click();
    assert.equal((await invalidResponse).status(),400);
    await page.getByText(/读取失败：时间筛选无效/).waitFor();
    assert.equal(await page.getByLabel('起始UTC时间').inputValue(),'not-a-time','failed filter stays editable');
    const recoverResponse=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/usage');
    await page.getByLabel('起始UTC时间').fill('2026-09-01T00:00:00Z');
    await page.getByRole('button',{name:'筛选',exact:true}).click();
    assert.equal((await recoverResponse).status(),200);
    await usageSummary.getByText('共 27 条请求').waitFor();
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'usage summary must not overflow');
    if(width===390)assert.ok(await usageSummary.isVisible(),'390px summary stays readable');
    diagnostics.usage_scope_totals=true;
    stage=`recent-range-${width}`;
    const rangeUsageRequests=[],rangeRecordRequests=[];
    const rangeListener=request=>{const url=new URL(request.url());if(request.method()==='GET'&&url.pathname==='/admin/api/usage')rangeUsageRequests.push(url.searchParams);if(request.method()==='GET'&&url.pathname==='/admin/api/workspace/requests')rangeRecordRequests.push(url.searchParams);};
    page.on('request',rangeListener);
    const rangeQuickOne=page.getByRole('button',{name:'最近 1 小时',exact:true});
    const rangeQuickDay=page.getByRole('button',{name:'最近 24 小时',exact:true});
    const rangeFrom=page.getByLabel('起始UTC时间'),rangeTo=page.getByLabel('截止UTC时间');
    const utcSecond=/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/;
    await rangeQuickOne.waitFor();
    assert.equal(await page.getByRole('group',{name:'最近时间范围'}).count(),1,'shared filter exposes the quick range group');
    for(const quick of [rangeQuickOne,rangeQuickDay]){
      assert.equal(await quick.getAttribute('type'),'button','quick range is type=button');
      const box=await quick.boundingBox();
      assert.ok(box&&box.x>=0&&box.x+box.width<=width,'quick range is reachable without horizontal scrolling');
    }
    const usageQueriesBeforeQuick=rangeUsageRequests.length;
    await page.getByLabel('公共模型').fill('draft-model-preserved');
    await rangeQuickOne.click();
    assert.equal(rangeUsageRequests.length,usageQueriesBeforeQuick,'quick fill must not query usage');
    assert.equal(await page.getByLabel('公共模型').inputValue(),'draft-model-preserved','quick fill keeps other usage draft fields');
    let rangeFromValue=await rangeFrom.inputValue(),rangeToValue=await rangeTo.inputValue();
    assert.match(rangeFromValue,utcSecond,'usage quick start is UTC second precision');
    assert.match(rangeToValue,utcSecond,'usage quick end is UTC second precision');
    assert.equal((Date.parse(rangeToValue)-Date.parse(rangeFromValue))/1000,3600,'usage quick 1h range differs by exactly 3600s');
    assert.ok(Math.abs(Date.parse(rangeToValue)-Date.now())<120000,'usage quick end is the click time');
    await rangeQuickDay.click();
    assert.equal(rangeUsageRequests.length,usageQueriesBeforeQuick,'quick 24h fill must not query usage');
    rangeFromValue=await rangeFrom.inputValue();rangeToValue=await rangeTo.inputValue();
    assert.equal((Date.parse(rangeToValue)-Date.parse(rangeFromValue))/1000,86400,'usage quick 24h range differs by exactly 86400s');
    assert.equal(await page.getByLabel('公共模型').inputValue(),'draft-model-preserved','24h fill keeps other usage draft fields');
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'quick ranges add no horizontal overflow');
    await page.screenshot({path:`test-results/recent-range-usage-${width}.png`,fullPage:true});
    // Editing the filled values and submitting uses the actual (trimmed) input.
    await rangeFrom.fill(' 2026-09-01T00:00:00Z ');
    await rangeTo.fill(' 2026-09-02T00:00:00Z ');
    const manualUsageWindow=page.waitForResponse(response=>new URL(response.url()).pathname==='/admin/api/usage');
    await page.getByRole('button',{name:'筛选',exact:true}).click();
    assert.equal((await manualUsageWindow).status(),200);
    assert.equal(rangeUsageRequests[rangeUsageRequests.length-1].get('from'),'2026-09-01T00:00:00Z','usage query uses the manually edited from');
    assert.equal(rangeUsageRequests[rangeUsageRequests.length-1].get('to'),'2026-09-02T00:00:00Z','usage query uses the manually edited to');
    // Records page shared quick ranges, draft isolation, invalid-time recovery
    // and applied-range export (a new draft must not leak into the export).
    const rangeRecordsReady=page.waitForResponse(response=>{const url=new URL(response.url());return response.request().method()==='GET'&&url.pathname==='/admin/api/workspace/requests';});
    await pressNav('调用日志');
    await rangeRecordsReady.catch(()=>{});
    const rangeClear=page.getByRole('button',{name:'清除筛选',exact:true});
    await rangeClear.waitFor();
    const resetRecords=page.waitForResponse(response=>{const url=new URL(response.url());return response.request().method()==='GET'&&url.pathname==='/admin/api/workspace/requests';});
    await rangeClear.click();
    await resetRecords;
    await rangeClear.waitFor({state:'detached'});
    assert.equal(await rangeFrom.inputValue(),'','clearing applied filters empties the time draft');
    const recordQueriesBeforeQuick=rangeRecordRequests.length;
    await page.getByLabel('Request ID').fill('draft-record-keep');
    await rangeQuickOne.click();
    assert.equal(rangeRecordRequests.length,recordQueriesBeforeQuick,'quick fill must not query records');
    assert.equal(await page.getByLabel('Request ID').inputValue(),'draft-record-keep','quick fill keeps other records draft fields');
    rangeFromValue=await rangeFrom.inputValue();rangeToValue=await rangeTo.inputValue();
    assert.match(rangeFromValue,utcSecond,'records quick start is UTC second precision');
    assert.match(rangeToValue,utcSecond,'records quick end is UTC second precision');
    assert.equal((Date.parse(rangeToValue)-Date.parse(rangeFromValue))/1000,3600,'records quick 1h range differs by exactly 3600s');
    assert.equal(await rangeClear.count(),0,'unsubmitted quick draft offers no clear action');
    await rangeFrom.fill('not-a-time');
    const rangeInvalid=page.waitForResponse(response=>{const url=new URL(response.url());return response.request().method()==='GET'&&url.pathname==='/admin/api/workspace/requests';});
    await page.getByRole('button',{name:'筛选',exact:true}).click();
    assert.equal((await rangeInvalid).status(),400);
    await page.locator('#content').getByText(/读取失败：时间筛选无效/).waitFor();
    assert.equal(await rangeFrom.isEnabled(),true,'invalid-time error keeps the form editable');
    await rangeQuickOne.click();
    const rangeRecover=page.waitForResponse(response=>{const url=new URL(response.url());return response.request().method()==='GET'&&url.pathname==='/admin/api/workspace/requests';});
    await page.getByRole('button',{name:'筛选',exact:true}).click();
    assert.equal((await rangeRecover).status(),200);
    await page.locator('#content').getByText(/读取失败：/).waitFor({state:'hidden'});
    const appliedFrom=await rangeFrom.inputValue(),appliedTo=await rangeTo.inputValue();
    assert.match(appliedFrom,utcSecond,'recovered quick start is UTC second precision');
    assert.match(appliedTo,utcSecond,'recovered quick end is UTC second precision');
    assert.equal((Date.parse(appliedTo)-Date.parse(appliedFrom))/1000,3600,'recovered quick range is exactly 3600s');
    const appliedQuery=rangeRecordRequests[rangeRecordRequests.length-1];
    assert.equal(appliedQuery.get('from'),appliedFrom,'records query applies the quick from');
    assert.equal(appliedQuery.get('to'),appliedTo,'records query applies the quick to');
    assert.equal(appliedQuery.get('request_id'),'draft-record-keep','records query keeps other submitted draft fields');
    await rangeClear.waitFor();
    await rangeQuickDay.click();
    assert.equal(rangeRecordRequests.length,recordQueriesBeforeQuick+2,'quick draft after submit still sends no query');
    const draftExport=page.waitForResponse(response=>{const url=new URL(response.url());return response.request().method()==='GET'&&url.pathname==='/admin/api/workspace/requests/export';});
    await page.getByRole('button',{name:'导出筛选',exact:true}).click();
    const draftExportResponse=await draftExport;
    assert.equal(draftExportResponse.status(),200);
    const draftExportQuery=new URL(draftExportResponse.request().url()).searchParams;
    assert.equal(draftExportQuery.get('from'),appliedFrom,'unsubmitted 24h draft must not change the export from');
    assert.equal(draftExportQuery.get('to'),appliedTo,'unsubmitted 24h draft must not change the export to');
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'records quick ranges add no horizontal overflow');
    await page.screenshot({path:`test-results/recent-range-records-${width}.png`,fullPage:true});
    page.off('request',rangeListener);
    diagnostics.recent_range_quick=true;
    // Return to the journey's own tenant for the remaining stages.
    await page.locator('#tenant').selectOption(tenant);
    await page.waitForFunction(id=>new URLSearchParams(location.hash.split('?')[1]||'').get('tenant')===id,tenant);
    stage=`all-pages-${width}`;for(const title of ['工作台','模型托管','供应商与服务','调用测试','视频任务','API Keys','租户与成员','配额与预算','用量分析','定价与账单','调用日志']){await pressNav(title);assert.equal(await page.locator('h1:visible').count(),1);assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));}
    stage=`theme-surfaces-${width}`;
    const themePicker=page.getByRole('radiogroup',{name:'主题'});
    assert.equal(await themePicker.count(),1,'workspace header exposes exactly one theme group');
    await themePicker.getByRole('radio',{name:'深色'}).check();
    await expectTheme(page,'dark','dark','workspace dark applies immediately');
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'dark theme must not overflow');
    const themeEvidence={suite:'console-theme-surfaces',width,result:'passed',provider:'controlled_http_not_supplier',surfaces:{}};
    stage=`theme-table-${width}`;
    await pressNav('API Keys');
    await page.getByRole('row').filter({hasText:'Application '+width}).waitFor();
    const tableSamples=await contrastSamples(page,[
      {name:'page_text',selector:'#page-description'},
      {name:'table_head',selector:'#content th'},
      {name:'table_cell',selector:'#content td'}
    ]);
    for(const sample of tableSamples){
      assert.equal(sample.missing??false,false,`${sample.name} surface present`);
      assert.ok(sample.ratio>=4.5,`dark ${sample.name} contrast ${sample.ratio}`);
    }
    const tableSurface=await page.evaluate(()=>{const wrap=document.querySelector('#content .table-wrap');const style=getComputedStyle(wrap);return {background:style.backgroundColor,border:style.borderTopColor,root_color_scheme:getComputedStyle(document.documentElement).colorScheme};});
    assert.notEqual(tableSurface.background,'rgb(255, 255, 255)');
    themeEvidence.surfaces.table={samples:tableSamples,surface:tableSurface};
    await page.screenshot({path:`test-results/theme-dark-table-${width}.png`,fullPage:true});
    stage=`theme-dialog-${width}`;
    await page.getByRole('button',{name:'创建Key',exact:true}).click();
    await page.locator('#editor[open]').waitFor({state:'visible'});
    const dialogSamples=await contrastSamples(page,[
      {name:'dialog_title',selector:'#editor-title'},
      {name:'dialog_label',selector:'#editor label'}
    ]);
    for(const sample of dialogSamples){
      assert.equal(sample.missing??false,false,`${sample.name} surface present`);
      assert.ok(sample.ratio>=4.5,`dark ${sample.name} contrast ${sample.ratio}`);
    }
    const dialogSurface=await page.evaluate(()=>{const dialog=document.getElementById('editor');const style=getComputedStyle(dialog);return {background:style.backgroundColor,color:style.color,backdrop:getComputedStyle(dialog,'::backdrop').backgroundColor,root_color_scheme:getComputedStyle(document.documentElement).colorScheme};});
    assert.notEqual(dialogSurface.background,'rgb(255, 255, 255)');
    const cancelButton=page.getByRole('button',{name:'取消',exact:true});
    // Enter keyboard modality so :focus-visible applies to the focus sample.
    await page.keyboard.press('Tab');
    await cancelButton.focus();
    const dialogFocus=await cancelButton.evaluate(element=>{const style=getComputedStyle(element);return {outline:style.outlineStyle,color:style.outlineColor};});
    assert.equal(dialogFocus.outline,'solid');
    assert.equal(dialogFocus.color,'rgb(156, 192, 255)');
    themeEvidence.surfaces.dialog={samples:dialogSamples,surface:dialogSurface,focus:dialogFocus};
    await page.screenshot({path:`test-results/theme-dark-dialog-${width}.png`,fullPage:true});
    await cancelButton.click();
    await page.locator('#editor').waitFor({state:'hidden'});
    stage=`theme-playground-error-${width}`;
    await pressNav('调用测试');
    await page.getByLabel('应用API Key（不会保存）').fill(issued.key);
    await page.locator('#call-model').selectOption('model-'+width);
    await page.getByLabel('消息',{exact:true}).fill('controlled theme quota input');
    const quotaCall=page.waitForResponse(response=>new URL(response.url()).pathname==='/v1/chat/completions');
    await page.getByRole('button',{name:'发送',exact:true}).click();
    assert.equal((await quotaCall).status(),429);
    await page.locator('#call-output .error').first().waitFor();
    const errorSamples=await contrastSamples(page,[
      {name:'error_block',selector:'#call-output .error'},
      {name:'code_block',selector:'#call-output pre'}
    ]);
    for(const sample of errorSamples){
      assert.equal(sample.missing??false,false,`${sample.name} surface present`);
      assert.ok(sample.ratio>=4.5,`dark ${sample.name} contrast ${sample.ratio}`);
    }
    themeEvidence.surfaces.error={samples:errorSamples};
    await page.screenshot({path:`test-results/theme-dark-playground-error-${width}.png`,fullPage:true});
    stage=`theme-video-${width}`;
    await pressNav('视频任务');
    await page.locator(`[data-video-task-id="${firstTaskId}"]`).waitFor();
    await page.locator(`[data-video-task-id="${firstTaskId}"]`).getByRole('button',{name:'查看',exact:true}).click();
    await page.locator('#detail[open]').waitFor({state:'visible'});
    const detailSurface=await page.evaluate(()=>{const style=getComputedStyle(document.getElementById('detail'));return {background:style.backgroundColor,color:style.color};});
    assert.notEqual(detailSurface.background,'rgb(255, 255, 255)');
    await page.getByRole('button',{name:'预览',exact:true}).click();
    await page.locator('#video-artifact-player:not([hidden])').waitFor();
    const playerSurface=await page.evaluate(()=>{const style=getComputedStyle(document.getElementById('video-artifact-player'));return {colorScheme:style.colorScheme,background:style.backgroundColor};});
    assert.equal(playerSurface.colorScheme,'dark');
    themeEvidence.surfaces.video={detail:detailSurface,player:playerSurface};
    await page.screenshot({path:`test-results/theme-dark-video-${width}.png`,fullPage:true});
    await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    await page.locator('#detail').waitFor({state:'hidden'});
    stage=`theme-restore-${width}`;
    await themePicker.getByRole('radio',{name:'跟随系统'}).check();
    await page.evaluate(()=>{try{localStorage.removeItem('model-relay.theme');}catch{}});
    await expectTheme(page,'light','system','restore light baseline');
    await writeFile(`test-results/theme-surfaces-${width}.json`,JSON.stringify(themeEvidence,null,2)+'\n');
    stage=`keyboard-navigation-${width}`;await pressNav('API Keys');await keyboardJourney(page,width);
    stage=`secret-free-screenshot-${width}`;assert.ok(await page.evaluate(()=>[...document.querySelectorAll('.secret,input[type=password]')].every(input=>input.value==='')));await page.screenshot({path:`test-results/console-${width}.png`,fullPage:true});await page.getByRole('button',{name:'退出',exact:true}).click();await page.locator('#login-panel').waitFor({state:'visible'});assert.equal(await page.getByRole('radiogroup',{name:'主题'}).count(),1,'login page keeps the theme group after logout');assert.ok(await page.evaluate(()=>[...document.querySelectorAll('.secret,input[type=password]')].every(input=>input.value==='')));await context.close();
    await themeJourney(width);
    console.log(JSON.stringify({suite:'console-real-go-ui',width,result:'passed',provider:'controlled_http_not_supplier',coverage:'twelve-pages + video text/first-frame submit idempotent-success-preview-download-failure-correction-refresh + keys list search filter and clear recovery + scoped issuance/call/ledger/limit rejection + dialog keyboard + secret cleanup + playground multi-turn streaming context usage refresh-clear and recovery + markdown export order/privacy/pending-stopped-failed states and empty-failure-recovery + speech instant/streaming playback download stop and voice recovery + background long-text config limit submit refresh-success download recovery and call-log character reconciliation + speech text-design description create trial select synthesise delete and recovery + records request-id exact query with empty state and invalid-time recovery'}));
  }
} catch(error) {const errorKind=error.message?.includes('strict mode violation')?'ambiguous_locator':error.name==='TimeoutError'?'timeout':error.name==='AssertionError'?'assertion':'other';const errorName=['TimeoutError','AssertionError','Error'].includes(error.name)?error.name:'Other';let snapshot={snapshot_available:false};if(activePage)try{snapshot={snapshot_available:true,...await consoleSnapshot(activePage)};}catch{}console.error(JSON.stringify({suite:'console-real-go-ui',stage,result:'failed',error_name:errorName,error_kind:errorKind,error_text:String(error.message??'').slice(0,400),...diagnostics,...snapshot}));process.exitCode=1;} finally {await browser.close();}
