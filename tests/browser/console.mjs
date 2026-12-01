import assert from 'node:assert/strict';
import {mkdir,writeFile} from 'node:fs/promises';
import {createHash} from 'node:crypto';
import zlib from 'node:zlib';
import {chromium} from 'playwright';
import {consoleFaults} from './console-faults.mjs';
const origin=process.env.RELAY_CONSOLE_ORIGIN;
const selectedWidth=Number(process.env.RELAY_CONSOLE_WIDTH||0);
const consoleWidths=[1280,1440,390];
if(selectedWidth&&!consoleWidths.includes(selectedWidth))throw new Error('unsupported console viewport');
const browser=await chromium.launch({headless:true});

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
    const allowedPages=['overview','models','services','playground','videos','keys','tenants','limits','usage','billing','records'];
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
try {
  await mkdir('test-results',{recursive:true});
  for(const width of selectedWidth?[selectedWidth]:consoleWidths) {
    diagnostics={};
    const context=await browser.newContext({viewport:{width,height:900},acceptDownloads:true}),page=await context.newPage();
    activePage=page;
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
    stage=`login-${width}`;await page.goto(origin+'/admin/');await page.getByLabel('账号',{exact:true}).fill('admin');await page.getByLabel('密码',{exact:true}).fill(process.env.RELAY_CONSOLE_PASSWORD);await page.getByRole('button',{name:'登录',exact:true}).click();await page.locator('#workspace').waitFor({state:'visible'});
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
    stage=`cancel-${width}`;await pressNav('调用测试');await page.getByLabel('应用API Key（不会保存）').fill(issued.key);await page.getByLabel('公共模型名',{exact:true}).selectOption('model-'+width);await page.getByLabel('消息',{exact:true}).fill('controlled cancel input');await page.getByLabel('SSE流式',{exact:true}).check();await page.getByRole('button',{name:'发送',exact:true}).click();await page.locator('#call-output').filter({hasText:'controlled SSE response'}).waitFor();await page.getByRole('button',{name:'停止本地接收（费用可能待确认）',exact:true}).click();await page.locator('#call-output').filter({hasText:'已停止本地接收'}).waitFor();await page.getByRole('button',{name:'查看同Request ID日志'}).click();await page.locator('#detail-title').waitFor();await page.getByRole('button',{name:'关闭详情',exact:true}).click();
    stage=`rotate-${width}`;await pressNav('API Keys');const rotatingRow=page.getByRole('row').filter({hasText:'Application '+width});await rotatingRow.getByRole('button',{name:'轮换',exact:true}).click();const rotatedResponse=page.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/tenants/${tenant}/keys/${issued.id}/rotations`&&response.request().method()==='POST');await save(page,`/admin/api/tenants/${tenant}/keys/${issued.id}/rotations`,'POST',200);const rotated=await (await rotatedResponse).json();await page.getByLabel('一次性API Key').waitFor();await page.getByRole('button',{name:'关闭编辑'}).click();assert.equal((await page.request.get(origin+'/v1/models',{headers:{Authorization:'Bearer '+issued.key}})).status(),401);assert.equal((await page.request.get(origin+'/v1/models',{headers:{Authorization:'Bearer '+rotated.key}})).status(),200);issued.key=rotated.key;
    stage=`key-search-${width}`;const keySearch=page.getByLabel('搜索当前列表');await keySearch.fill('没有此Key');await page.locator('#content').getByText('当前范围暂无数据').waitFor();assert.equal(await page.locator('#content tbody tr').count(),0);await keySearch.fill('Application '+width);assert.equal(await page.locator('#content tbody tr').count(),1);assert.equal(await page.getByRole('row').filter({hasText:'Controlled browser'}).count(),1);await keySearch.fill('');await page.locator('#content tbody tr').filter({hasText:'Application '+width}).waitFor();
    stage=`invitation-${width}`;await pressNav('租户与成员');await page.getByRole('button',{name:'邀请成员',exact:true}).click();const account=`owner${width}@controlled.example`;await page.getByLabel('邮箱账号').fill(account);await page.getByLabel('角色',{exact:true}).selectOption('administrator');const invitationResponse=page.waitForResponse(response=>new URL(response.url()).pathname===`/admin/api/tenants/${tenant}/invitations`&&response.request().method()==='POST');await save(page,`/admin/api/tenants/${tenant}/invitations`);const invitation=await (await invitationResponse).json();await page.getByRole('button',{name:'关闭编辑'}).click();const memberContext=await browser.newContext({viewport:{width,height:900}}),member=await memberContext.newPage();await member.goto(origin+'/admin/accept#'+invitation.acceptance_token);await member.getByLabel('新账户密码（至少12字符）').fill('controlled-member-password');await member.getByRole('button',{name:'接受邀请',exact:true}).click();await member.locator('#login-panel').waitFor({state:'visible'});await member.getByLabel('账号',{exact:true}).fill(account);await member.getByLabel('密码',{exact:true}).fill('controlled-member-password');await member.getByRole('button',{name:'登录',exact:true}).click();await member.locator('#workspace').waitFor({state:'visible'});assert.equal(await member.getByLabel('当前租户').inputValue(),tenant);if(width===390)await member.getByRole('button',{name:'菜单',exact:true}).click();await navigate(member,'供应商与服务');assert.equal(await member.getByRole('button',{name:'接入服务',exact:true}).count(),0);await member.getByRole('button',{name:'退出',exact:true}).click();await member.locator('#login-panel').waitFor({state:'visible'});assert.equal((await member.request.get(origin+'/admin/api/session')).status(),401);await memberContext.close();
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
    const observerContext=await browser.newContext({viewport:{width,height:900}}),observer=await observerContext.newPage();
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
    stage=`playground-two-turns-${width}`;await pressNav('调用测试');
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
    await writeFile(`test-results/playground-${width}.json`,JSON.stringify({suite:'console-playground',width,result:'passed',provider:'controlled_http_not_supplier',request_ids:{turn_one:firstID,turn_two:secondID,denied_key:deniedID,resent:retryID,interrupted:interruptID,resent_after_interrupt:resumeID},usage:{prompt_tokens:3,completion_tokens:4,total_tokens:7},second_turn_messages:secondTurn,retry_turn_messages:retryTurn,interrupt_turn_messages:interruptTurn},null,2)+'\n');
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
    stage=`video-model-setup-${width}`;
    // 受控视频模型经管理 API 建立并授权当前租户（模型编辑器的 kind 选项由
    // 旅程的编辑器断言覆盖；此处聚焦视频任务页旅程）。
    const videoAlias=`video-${width}`;
    const videoCreation=await page.request.post(origin+'/admin/api/models',{headers:{'X-CSRF-Token':sessionFacts.csrf,Origin:origin},data:{alias:videoAlias,kind:'video',enabled:true,candidates:[{upstream_id:upstreams.data[0].id,remote_model:'MiniMax-H3-Controlled',enabled:true,priority:0,weight:1}]}});
    assert.equal(videoCreation.status(),201);
    assert.equal((await page.request.put(origin+`/admin/api/models/${videoAlias}/tenant-grants`,{headers:{'X-CSRF-Token':sessionFacts.csrf,Origin:origin},data:{tenants:[tenant]}})).status(),200);
    const videoFacts=async()=>JSON.parse(await (await page.request.get(new URL(process.env.RELAY_CONSOLE_UPSTREAM).origin+'/test/facts',{headers:{Authorization:'Bearer controlled-console-upstream'}})).text());
    const videoHash=createHash('sha256').update('controlled-video-artifact-mp4-bytes-for-journey').digest('hex');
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
    await page.getByRole('button',{name:'预览',exact:true}).click();
    await page.locator('#video-artifact-player:not([hidden])').waitFor();
    const previewSrc=await page.locator('#video-artifact-player').getAttribute('src');
    assert.ok(previewSrc&&previewSrc.startsWith('blob:'),'preview uses an in-memory blob source');
    // 预览仅断言内存 blob 源与元素可见；字节一致性（AC-7.3）由下载字节
    // 重算 sha256 断言——两者同源同一产物端点。
    assert.equal(await page.locator('#video-artifact-player').isVisible(),true);
    const [videoDownload]=await Promise.all([page.waitForEvent('download'),page.getByRole('button',{name:'下载视频',exact:true}).click()]);
    assert.equal(videoDownload.suggestedFilename(),`${videoAlias}-${firstTaskId.slice(0,8)}.mp4`);
    const downloadBytes=await (await import('node:fs/promises')).readFile(await videoDownload.path());
    assert.equal(createHash('sha256').update(downloadBytes).digest('hex'),videoHash);
    diagnostics.video_artifact_byte_identity=true;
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
    stage=`quota-${width}`;await pressNav('配额与预算');await page.getByRole('button',{name:'调整租户限额'}).click();await page.getByLabel('本周期次数').fill('3');await save(page,`/admin/api/tenants/${tenant}/limits`,'PUT',200);await pressNav('调用测试');await page.getByLabel('应用API Key（不会保存）').fill(issued.key);await page.locator('#call-model').selectOption('model-'+width);await page.getByLabel('消息',{exact:true}).fill('second controlled input');const denied=page.waitForResponse(response=>new URL(response.url()).pathname==='/v1/chat/completions');await page.getByRole('button',{name:'发送',exact:true}).click();assert.equal((await denied).status(),429);await page.locator('#call-output').getByText('本周期调用次数已用尽').waitFor();diagnostics.playground_limit_reason=true;
    stage=`all-pages-${width}`;for(const title of ['工作台','模型托管','供应商与服务','调用测试','视频任务','API Keys','租户与成员','配额与预算','用量分析','定价与账单','调用日志']){await pressNav(title);assert.equal(await page.locator('h1:visible').count(),1);assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));}
    stage=`keyboard-navigation-${width}`;await pressNav('API Keys');await keyboardJourney(page,width);
    stage=`secret-free-screenshot-${width}`;assert.ok(await page.evaluate(()=>[...document.querySelectorAll('.secret,input[type=password]')].every(input=>input.value==='')));await page.screenshot({path:`test-results/console-${width}.png`,fullPage:true});await page.getByRole('button',{name:'退出',exact:true}).click();await page.locator('#login-panel').waitFor({state:'visible'});assert.ok(await page.evaluate(()=>[...document.querySelectorAll('.secret,input[type=password]')].every(input=>input.value==='')));await context.close();console.log(JSON.stringify({suite:'console-real-go-ui',width,result:'passed',provider:'controlled_http_not_supplier',coverage:'eleven-pages + video text/first-frame submit idempotent-success-preview-download-failure-correction-refresh + keys list search filter and clear recovery + scoped issuance/call/ledger/limit rejection + dialog keyboard + secret cleanup + playground multi-turn streaming context usage refresh-clear and recovery'}));
  }
} catch(error) {const errorKind=error.message?.includes('strict mode violation')?'ambiguous_locator':error.name==='TimeoutError'?'timeout':error.name==='AssertionError'?'assertion':'other';const errorName=['TimeoutError','AssertionError','Error'].includes(error.name)?error.name:'Other';let snapshot={snapshot_available:false};if(activePage)try{snapshot={snapshot_available:true,...await consoleSnapshot(activePage)};}catch{}console.error(JSON.stringify({suite:'console-real-go-ui',stage,result:'failed',error_name:errorName,error_kind:errorKind,error_text:String(error.message??'').slice(0,400),...diagnostics,...snapshot}));process.exitCode=1;} finally {await browser.close();}
