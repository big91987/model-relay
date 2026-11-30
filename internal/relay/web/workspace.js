'use strict';
const byId = id => document.getElementById(id);
const pages = {
  overview: ['工作台', '真实调用、已确认费用与待确认风险。'],
  models: ['模型托管', '公共模型、路由候选、租户授权与能力边界。'],
  services: ['供应商与服务', '接入已有端点，核验当前配置；不部署GPU算力。'],
  playground: ['调用测试', '仅使用应用Key，普通与SSE调用均保留同一Request ID。'],
  keys: ['API Keys', '稳定应用身份、一次性秘密、诊断成员与共享额度。'],
  tenants: ['租户与成员', '真实邀请、人员角色、成员退出与租户暂停。'],
  limits: ['配额与预算', '次数、RPM、TPM、并发与费用独立生效；空值表示无限，0表示拒绝。'],
  usage: ['用量分析', '确认金额与未知用量分开，筛选和导出遵循相同权限。'],
  billing: ['定价与账单', 'USD测试计价；成本和租户费用独立，历史快照不回算。'],
  records: ['调用日志', '同Request ID追踪多尝试、价格快照、拒绝和费用核对。']
};
const state = {user:null,csrf:'',tenant:'',tenants:[],page:'overview',epoch:0,controllers:new Set(),busy:false,call:null,invitation:'',filters:{},pageNumber:1,favoritesOnly:false};
const node = (tag,text='',className='') => { const element=document.createElement(tag); element.textContent=text; if(className) element.className=className; return element; };
const button = (label,action) => { const element=node('button',label); element.type='button'; element.onclick=event=>runAction(action,event); return element; };
async function runAction(action,event) { const epoch=state.epoch;try {await action(event);}catch(error){if(epoch===state.epoch&&error.name!=='AbortError')notice('操作失败：'+error.message);} }
const money = value => { if(value==null)return '未知';const amount=BigInt(value),negative=amount<0n,absolute=negative?-amount:amount;return `${negative?'-':''}${absolute/1000000n}.${String(absolute%1000000n).padStart(6,'0')} USD`; };
const list = value => Array.isArray(value) ? value : value?.items ?? value?.data ?? [];
function keyStatus(key, now=Date.now()) {
  if(key.revoked===true)return '已撤销';
  if(key.enabled===false)return '已停用';
  if(key.enabled!==true||key.revoked!==false)return '未知';
  if(key.expires_at!=null){const expiry=Date.parse(key.expires_at);if(!Number.isFinite(expiry))return '未知';if(expiry<=now)return '已过期';}
  if(!Array.isArray(key.generations))return '未知';
  const grace=key.generations.some(generation=>!generation.retired&&generation.expires!=null&&Date.parse(generation.expires)>now);
  return grace?'过渡中':'已启用';
}
async function collection(path) {
  const values=[];let page=1,cursor='';
  while(true){const separator=path.includes('?')?'&':'?',response=await api(path+separator+new URLSearchParams({page:String(page),page_size:'100',limit:'100',...(cursor?{cursor}:{})}));const items=list(response);values.push(...items);if(values.length>10000)throw new Error('列表超过10000项，请缩小范围后读取');if(response.next_cursor){cursor=response.next_cursor;continue;}if(response.total!=null&&values.length<response.total){page++;continue;}return values;}
}
const scope = () => state.tenant ? `tenant=${encodeURIComponent(state.tenant)}` : '';
const scoped = path => path+(path.includes('?')?'&':'?')+scope();
const tenantPath = resource => `tenants/${encodeURIComponent(state.tenant)}/${resource}`;
function notice(text) { byId('notice').textContent=text; }
let modalScroll=null;
function releaseModalScroll() {
  if(!modalScroll||document.querySelector('dialog:modal'))return;
  const position=modalScroll;modalScroll=null;
  document.body.classList.remove('modal-scroll-locked');
  document.body.style.removeProperty('--modal-scroll-top');
  document.body.style.removeProperty('--modal-scroll-left');
  window.scrollTo(position.left,position.top);
}
function closeModal(dialog) {
  dialog.close();
  releaseModalScroll();
}
function openModal(dialog) {
  if(!modalScroll){
    modalScroll={left:window.scrollX,top:window.scrollY};
    document.body.style.setProperty('--modal-scroll-top',`${-modalScroll.top}px`);
    document.body.style.setProperty('--modal-scroll-left',`${-modalScroll.left}px`);
    document.body.classList.add('modal-scroll-locked');
  }
  try{dialog.showModal();}catch(error){releaseModalScroll();throw error;}
}
function clearSensitive() { for(const element of document.querySelectorAll('input[type=password],.secret,textarea[data-sensitive]')) element.value=''; byId('detail-content').replaceChildren(); if(byId('call-output')) byId('call-output').textContent=''; }
function invalidate() { state.epoch++; if(byId('editor-form').dataset.readback==='pending')byId('editor-form').dataset.readback='interrupted'; for(const controller of state.controllers) controller.abort(); state.controllers.clear(); if(state.call) state.call.abort(); state.call=null; state.busy=false; if(byId('editor').open) byId('editor').close(); if(byId('detail').open) byId('detail').close(); releaseModalScroll(); clearSensitive(); }
function signedOut() { invalidate(); state.user=null; state.csrf=''; state.tenant=''; state.tenants=[]; state.favoritesOnly=false; byId('content').replaceChildren(); byId('tenant').replaceChildren(); byId('identity').textContent=''; byId('workspace').hidden=true; byId('login-panel').hidden=false; }
async function syncTenants() {
  const epoch=state.epoch,tenants=await collection('tenants');if(epoch!==state.epoch)return;state.tenants=tenants;const select=byId('tenant');select.replaceChildren();
  if(state.user.platform){const option=node('option','全部租户');option.value='';select.append(option);}
  for(const tenant of tenants){const option=node('option',tenant.name+(tenant.active?'':' · 已暂停'));option.value=tenant.id;select.append(option);}
  if(state.tenant&&!tenants.some(tenant=>tenant.id===state.tenant))state.tenant='';
  if(!state.user.platform&&!state.tenant)state.tenant=tenants[0]?.id??'';select.value=state.tenant;
}
async function api(path,method='GET',body,operation) {
  const epoch=state.epoch, user=state.user?.id, controller=new AbortController(); state.controllers.add(controller);
  try {
    const response=await fetch('/admin/api/'+path,{method,credentials:'same-origin',signal:controller.signal,headers:{'Content-Type':'application/json','X-CSRF-Token':state.csrf,...(operation?{'Idempotency-Key':operation}:{})},...(body===undefined?{}:{body:JSON.stringify(body)})});
    const value=await response.json();
    if(epoch!==state.epoch || user!==state.user?.id) throw new DOMException('scope changed','AbortError');
    if(!response.ok) { const error=new Error(value.error?.code ?? '读取失败'); error.status=response.status; if(response.status===401 && path!=='login' && path!=='invitations/accept') signedOut();if(response.status===403)clearSensitive(); throw error; }
    return value;
  } finally { state.controllers.delete(controller); }
}
function table(columns,values,filtered=false) {
  if(!filtered&&values.length){const wrap=node('div'),search=node('input'),body=node('div');search.type='search';search.placeholder='搜索当前列表';search.setAttribute('aria-label','搜索当前列表');search.oninput=()=>{const query=search.value.trim().toLocaleLowerCase();body.replaceChildren(table(columns,values.filter(value=>JSON.stringify(value).toLocaleLowerCase().includes(query)),true));};wrap.append(search,body);body.append(table(columns,values,true));return wrap;}
  if(values.length>25){const wrap=node('div'),body=node('div'),controls=node('div','','toolbar');let page=1;const previous=button('上一组',()=>{page--;render();}),next=button('下一组',()=>{page++;render();}),count=node('span');const render=()=>{body.replaceChildren(table(columns,values.slice((page-1)*25,page*25),true));previous.disabled=page===1;next.disabled=page*25>=values.length;count.textContent=`第${page}组 · 共${values.length}项`;};controls.append(previous,count,next);wrap.append(body,controls);render();return wrap;}
  if(!values.length) return node('div','当前范围暂无数据','empty');
  const wrap=node('div','','table-wrap'), tableElement=node('table'), head=node('thead'), row=node('tr');
  wrap.tabIndex=0;wrap.setAttribute('role','region');wrap.setAttribute('aria-label','数据表，可横向滚动查看完整列');
  for(const column of columns) row.append(node('th',column.label)); head.append(row); tableElement.append(head);
  const body=node('tbody');
  for(const value of values) { const rowElement=node('tr'); for(const column of columns) { const cell=node('td'), output=column.render(value); if(output instanceof Node) cell.append(output); else cell.textContent=output==null?'未知':String(output); rowElement.append(cell); } body.append(rowElement); }
  tableElement.append(body); wrap.append(tableElement); return wrap;
}
const column = (label,field,format) => ({label,render:row=>format?format(row[field]):['url','alias','id','hint','account'].includes(field)?technicalValue(row[field]):enumLabel(field,row[field],row)});
const actions = handlers => { const group=node('div','','actions'); for(const [label,handler] of handlers) group.append(button(label,handler)); return group; };
function detail(title,value,extra=[]) { const dialog=byId('detail'); byId('detail-title').textContent=title; const content=byId('detail-content'); content.replaceChildren(limitSummary(value),...extra);if(title.startsWith('请求详情 · ')&&value?.id)content.append(button('在当前范围查看日志',()=>{state.filters={...state.filters,request_id:value.id};state.pageNumber=1;return navigate('records',true);})); openModal(dialog); byId('detail-close').focus(); }
byId('detail-close').onclick=()=>closeModal(byId('detail'));
byId('detail').addEventListener('close',()=>{releaseModalScroll();byId('detail-content').replaceChildren();});
function closeEditor() { if(state.busy) return; closeModal(byId('editor')); }
byId('editor-close').onclick=closeEditor; byId('editor-cancel').onclick=closeEditor;
byId('editor').addEventListener('cancel',event=>{if(state.busy) event.preventDefault();});
byId('editor').addEventListener('close',()=>{ if(byId('editor').open)return;releaseModalScroll();for(const element of byId('editor-fields').querySelectorAll('input[type=password],.secret,textarea[data-sensitive]')) element.value=''; byId('editor-fields').replaceChildren(); byId('editor-error').replaceChildren(); byId('editor-form').onsubmit=null; });
function edit(title,fields,submit) {
  if(state.busy)return;
  const dialog=byId('editor'), container=byId('editor-fields'); container.replaceChildren(); byId('editor-title').textContent=title; byId('editor-error').textContent=''; byId('editor-save').hidden=false; byId('editor-save').disabled=false;
  for(const field of fields) {
    const group=node('div','','field'), id='field-'+field.name, label=node('label',field.label); label.htmlFor=id;
    let input;
    if(field.options) { input=node('select'); input.multiple=!!field.multiple; for(const optionValue of field.options) { const option=node('option',optionValue.label); option.value=optionValue.value; option.selected=field.multiple?(field.value??[]).includes(optionValue.value):field.value===optionValue.value; input.append(option); } }
    else if(field.type==='textarea') { input=node('textarea'); input.value=field.value??''; }
    else { input=node('input'); input.type=field.type??'text'; if(input.type==='checkbox') input.checked=field.value??false; else input.value=field.value??''; }
    input.id=id; input.name=field.name; input.required=!!field.required; if(field.min!=null) input.min=field.min; if(field.max!=null) input.max=field.max;
    if(field.sensitive) { input.classList.add('secret'); input.autocomplete='off'; }
    group.append(label,input); if(field.help) group.append(node('small',field.help)); container.append(group);
  }
  const operation=crypto.randomUUID(), epoch=state.epoch;
  const form=byId('editor-form');form.dataset.operation=operation;form.dataset.readback='idle';
  let unknown=false;
  byId('editor-form').onsubmit=async event=>{
    event.preventDefault(); if(state.busy||unknown) return; state.busy=true; byId('editor-save').disabled=true; byId('editor-error').textContent='';
    const values={}; for(const field of fields) { const input=byId('field-'+field.name); values[field.name]=field.multiple?Array.from(input.selectedOptions,option=>option.value):field.type==='checkbox'?input.checked:input.value; }
    try {
      const result=await submit(values,operation); if(epoch!==state.epoch) return;
      closeModal(dialog);
      if(result?.key){state.busy=false;secretDialog(result);}
      else if(result?.acceptance_token){state.busy=false;invitationDialog(result);}
      else {
        form.dataset.readback='pending';notice('写入已确认；正在读取当前事实。');
        byId('content').replaceChildren(node('p','正在读取当前范围…'));byId('page-action').hidden=true;
        try {
          await syncTenants();if(epoch!==state.epoch)return;
          const committed=await renderPage();if(epoch!==state.epoch)return;
          form.dataset.readback=committed?'complete':'failed';
          notice(committed?'写入已确认；当前范围已更新。':'写入已确认，但读取失败；请重试读取，不要重复写入。');
        } catch(error) {
          if(epoch!==state.epoch)return;
          form.dataset.readback='failed';notice('写入已确认，但读取失败；请重试读取，不要重复写入。');
          byId('content').replaceChildren(node('div','读取失败：'+error.message+'。旧数据未作为当前事实展示。','error'),button('重试读取',async()=>{await syncTenants();if(epoch===state.epoch)await renderPage();}));
        }
      }
    }
    catch(error) {
      if(epoch!==state.epoch) return;
      state.busy=false; clearSensitive();
      const output=byId('editor-error');
      output.textContent=error.status?`操作失败：${error.message}。非敏感草稿仍保留。`:'写入结果未知，请先安全读回；不要重复签发或计费。';
      if(!error.status) {
        unknown=true; byId('editor-save').hidden=true;
        const reference=node('p','操作标识：'+operation), status=node('p','');
        const retry=button('安全读回',async()=>{
          if(retry.disabled||epoch!==state.epoch||!dialog.open) return;
          retry.disabled=true;
          try {
            const result=await api('operations/'+encodeURIComponent(operation));
            if(epoch===state.epoch&&dialog.open) detail('操作已提交，秘密不可恢复',result);
          } catch {
            if(epoch===state.epoch&&dialog.open) status.textContent='读回失败，结果仍未知。请保留操作标识并稍后重试读回。';
          } finally { retry.disabled=false; }
        });
        output.append(reference,status,retry);
      }
    }
    finally { if(epoch===state.epoch){state.busy=false;byId('editor-save').disabled=false;} }
  };
  openModal(dialog); container.querySelector('input,select,textarea')?.focus();
}
function secretDialog(result) {
  const dialog=byId('editor'); byId('editor-title').textContent='一次性 API Key'; byId('editor-fields').replaceChildren(node('p','只显示本次。关闭、切租户、退出或刷新后不可恢复；轮换保留应用额度与历史。'));
  const input=node('input'); input.className='secret'; input.type='password'; input.readOnly=true; input.value=result.key; input.setAttribute('aria-label','一次性API Key'); byId('editor-fields').append(input);
  byId('editor-fields').append(button('显示 / 隐藏',()=>{input.type=input.type==='password'?'text':'password';}),button('复制',async()=>{try{await navigator.clipboard.writeText(input.value); byId('editor-error').textContent='已复制';}catch{input.focus(); input.select(); byId('editor-error').textContent='无法自动复制，请手动复制。';}}),button('显式用于调用测试',async()=>{const secret=input.value; closeModal(dialog); const navigation=navigate('playground'),epoch=state.epoch; await navigation; if(epoch===state.epoch&&state.page==='playground'&&byId('call-key')) byId('call-key').value=secret;}));
  byId('editor-save').hidden=true; byId('editor-form').onsubmit=event=>event.preventDefault(); openModal(dialog); input.focus();
}
function invitationDialog(result) { const link=new URL('/admin/accept',location.origin); link.hash=result.acceptance_token; secretDialog({key:link.toString()}); byId('editor-title').textContent='邀请接受链接（手工交付）'; byId('editor-fields').querySelector('p').textContent='未发送邮件；请通过受信渠道交给受邀者。链接只显示一次，默认24小时有效。'; const buttons=byId('editor-fields').querySelectorAll('button'); buttons[buttons.length-1].remove(); }
function mainAction(label,handler) { const element=byId('page-action'); element.hidden=false; element.textContent=label; element.onclick=event=>runAction(handler,event); }
function needTenant() { if(state.tenant) return false; byId('content').replaceChildren(node('div','请先选择一个租户；跨租户全局数据仅平台管理员可读取。','empty')); return true; }
function enumLabel(field,value,record={}) {
  if(['routing_strategy','strategy','metric_name','sample_state','sample_acceptance','selection_reason'].includes(field)){const labels={weighted:'权重（默认）',low_latency:'低延迟优先',response_body_first_byte_ms:'响应体首字节（非首token）',first_output_delta_ms:'首个有效输出增量（非首token）',unknown:'无本进程样本 / 未知',expired:'测量已过期（完成不续期）',insufficient:'有效样本不足3次',ready:'近期有效样本',accepted:'有效成功观测',not_success:'非成功，不采样',no_output_delta:'无有效输出增量',configuration_changed:'配置已变化，不采纳',out_of_order:'旧序列 / 旧测量，不采纳',invalidated_by_failure:'故障前在途观测已失效，不采纳',clock_invalid:'时钟异常，不采纳',explore:'有界探索（正常请求）',lowest_latency:'近期最低延迟',weighted_fallback:'未知回退权重',not_selected:'未选中'};return labels[value]??value;}
  const roles={administrator:'租户管理员',developer:'开发者',finance:'财务观察者'};
  const sources={provider:'供应商API',self_hosted:'已有自托管',unspecified:'待确认'};
  const calls={started:'处理中',dispatching:'正在调用上游',success:'成功',rejected:'已拒绝',upstream_failed:'上游失败',upstream_rejected:'上游拒绝',stream_interrupted:'流式中断',timeout:'超时',canceled:'已取消',process_interrupted:'进程中断'};
  const checks={checking:'核验中',success:'核验通过',failed:'核验失败',canceled:'已取消',unknown:'未知'};
  const invitations={pending:'待接受',accepted:'已接受',revoked:'已撤销',expired:'已过期'};
  const labels=field==='role'?roles:field==='source_kind'?sources:field==='state'?(Object.hasOwn(record,'execution_revision')?checks:Object.hasOwn(record,'account')?invitations:calls):null;
  return labels?(Object.hasOwn(labels,value)?labels[value]:value==null?'未知':'未知（'+String(value)+'）'):value;
}
function technicalValue(value) {
  if(value==='')return node('span','—');
  const element=node('span',value==null?'未知':String(value),'technical-value');
  element.tabIndex=0;element.setAttribute('role','region');element.setAttribute('aria-label',element.textContent);element.setAttribute('aria-description','完整值，可横向滚动查看');return element;
}
const sourceKind = value => enumLabel('source_kind',value);
function modelSources(model) {return list(model.summary?.sources).map(source=>source.name+' · '+sourceKind(source.source_kind)).join('；')||'无候选服务';}
function modelPrices(model) {return list(model.summary?.sources).map(source=>source.name+'：输入 '+money(source.tenant_input_rate)+' / 输出 '+money(source.tenant_output_rate)+' / 百万Token').join('；')||'未定价';}
function modelLatency(model) {const value=model.summary?.average_duration_ms;return value==null?'未测（当前范围无已结束调用）':value.toFixed(0)+' ms（当前范围已结束调用均值）';}
function tenantDestination(tenant,page) {state.tenant=tenant.id;byId('tenant').value=tenant.id;state.filters={};state.pageNumber=1;return navigate(page);}
async function modelCall(alias) {const navigation=navigate('playground'),epoch=state.epoch;await navigation;if(epoch===state.epoch&&byId('call-model'))byId('call-model').value=alias;}
function toggleModel(model) {edit('确认模型启停 · '+model.alias,[{name:'enabled',label:'启用',type:'checkbox',value:!model.enabled}],values=>api('models/'+encodeURIComponent(model.alias),'PATCH',{expected_revision:model.revision,enabled:values.enabled,candidates:model.candidates.map(({upstream_id,remote_model,enabled,priority,weight})=>({upstream_id,remote_model,enabled,priority,weight}))}));}
function tenantBudget(summary) {if(!summary)return '需租户管理员权限';return `${summary.period} · 已确认 ${money(summary.usage.fee_micro_usd)} / 预留 ${money(summary.usage.reserved_micro_usd)} / 上限 ${summary.limits.budget_micro_usd==null?'无限':money(summary.limits.budget_micro_usd)} · ${summary.limits.hard?'硬预算':'软预算'} · 待确认 ${summary.usage.pending} · 平台上界 ${summary.platform_limits?.budget_micro_usd==null?'未设置':money(summary.platform_limits.budget_micro_usd)}`;}
function role() { return state.user?.platform?'administrator':state.tenants.find(tenant=>tenant.id===state.tenant)?.role; }
function keyEditor(key) {
  Promise.all([collection(scoped('catalog')),role()==='administrator'?collection(tenantPath('members')):Promise.resolve([])]).then(([models,members])=>edit(key?'编辑应用Key':'创建应用Key',[
    {name:'name',label:'名称',value:key?.name,required:true},{name:'application',label:'应用',value:key?.application,required:true},
    {name:'models',label:'模型授权（可多选）',options:list(models).map(model=>({value:model.alias,label:model.alias})),multiple:true,value:key?.models??[]},
    {name:'diagnostics',label:'诊断开发者（可多选）',options:list(members).filter(member=>member.role==='developer'&&member.active).map(member=>({value:member.id,label:member.account})),multiple:true,value:key?.diagnostic_members??[]},
    {name:'expires',label:'UTC到期时间（留空为无限）',value:key?.expires_at??'',help:'ISO 8601，例如2027-01-01T00:00:00Z'},
    {name:'enabled',label:'启用',type:'checkbox',value:key?.enabled??true}
  ],(values,operation)=>api(tenantPath('keys')+(key?'/'+key.id:''),key?'PATCH':'POST',{name:values.name,application:values.application,models:values.models,diagnostic_members:values.diagnostics,expires_at:values.expires||null,enabled:values.enabled,expected_revision:key?.revision??0},operation))).catch(error=>notice('读取编辑依赖失败：'+error.message));
}
function limitsEditor(path,current) { edit('调整独立限额',[...['calls','rpm','tpm','concurrency','budget_micro_usd'].map((name,index)=>({name,label:['本周期次数','每分钟请求 RPM','每分钟收费Token TPM','本地并发','费用预算（微美元）'][index],type:'number',min:0,value:current[name]??'',help:'留空无限；0为禁止；调整不会清零已用量。'})),{name:'hard',label:'硬费用预算（需要供应商可信收费Token上界）',type:'checkbox',value:current.hard}],values=>api(path,'PUT',{...Object.fromEntries(['calls','rpm','tpm','concurrency','budget_micro_usd'].map(name=>[name,values[name]===''?null:Number(values[name])])),hard:values.hard,revision:current.revision})); }
function factSummary(value,fieldName='',record={}) {
  if(value==null)return node('span','未知');
  if(typeof value!=='object'){const text=typeof value==='boolean'?(value?'是':'否'):enumLabel(fieldName,value,record);return ['id','url','alias','model','remote_model','tenant_id','key_id','hint','account','error_code','price_id','request_id'].includes(fieldName)?technicalValue(text):node('span',String(text));}
  if(Array.isArray(value)){const list=node('ol');for(const item of value){const entry=node('li');entry.append(factSummary(item));list.append(entry);}if(!value.length)list.append(node('li','暂无记录'));return list;}
  const labels={id:'安全标识',name:'名称',application:'应用',alias:'公共模型',url:'基础地址',enabled:'启用',state:'状态',revision:'版本',expires_at:'期限',created_at:'创建时间',tenant_id:'租户标识',key_id:'应用Key标识',model:'模型',prices:'价格版本',bounds:'上界依据',candidates:'路由候选',ordinal:'尝试序号',error_code:'原因代码',input_tokens:'输入Token',output_tokens:'输出Token',prompt_tokens:'原始上游输入Token',completion_tokens:'原始上游输出Token',total_tokens:'原始上游总Token',confirmed_input_tokens:'已确认计费输入Token',confirmed_output_tokens:'已确认计费输出Token',cost:'供应商成本（微美元）',fee:'租户费用（微美元）',charge_entries:'追加计费明细',price_snapshots:'受理价格快照',historical_price_evidence:'历史依据',request_attempts:'调用尝试',attempts:'调用尝试',cost_input_rate:'供应商输入成本（微美元 / 百万Token）',cost_output_rate:'供应商输出成本（微美元 / 百万Token）',tenant_input_rate:'租户输入价格（微美元 / 百万Token）',tenant_output_rate:'租户输出价格（微美元 / 百万Token）',pending:'待确认尝试',period:'UTC周期',reason:'原因',evidence:'依据引用'};
  Object.assign(labels,{routing_strategy:'路由策略',routing_decisions:'当时选择依据',latency_observations:'本次延迟观测',strategy:'路由策略',metric_name:'测量口径',sample_state:'观测状态',sample_count:'近期成功样本数',ewma_ms:'EWMA毫秒',measured_at:'实际测量时间',age_ms:'选择时样本年龄ms',ttl_seconds:'测量有效期秒',selection_reason:'选择原因',sample_acceptance:'采纳状态',latency_ms:'本次起始延迟ms',evaluated_at:'评估时间（不续期）',generation:'配置代次',exploration_sequence:'探索选择序号',exploration_bound:'稳定候选探索上界（选择次数）',algorithm:'算法版本',source_kind:'来源类型',role:'角色',hint:'安全标识',check:'当前配置核验',execution_revision:'执行配置版本',applicable:'适用于当前配置',started_at:'开始时间',finished_at:'结束时间',duration_ms:'耗时ms',upstream_status:'上游HTTP状态',remote_model:'远端模型名',upstream_id:'服务ID',priority:'候选优先级',weight:'候选权重',protocol:'协议',stream:'SSE流式',retired:'已退役'});
  const facts=node('dl');for(const [name,item] of Object.entries(value)){const field=node('dd');field.append(factSummary(item,name,value));facts.append(node('dt',labels[name]??name),field);}return facts;
}
function limitSummary(report) {
  if(!report?.limits||!report?.usage)return factSummary(report);
  const content=node('div'),limits=report.limits,usage=report.usage;
  const rows=[['本周期次数','calls',usage.calls],['每分钟请求 RPM','rpm',usage.rpm],['每分钟收费Token TPM（含预留）','tpm',usage.tpm],['本地活跃并发','concurrency',usage.concurrency],['费用预算（USD）','budget_micro_usd',BigInt(usage.fee_micro_usd)+BigInt(usage.reserved_micro_usd)]].map(([name,field,used])=>{const monetary=field==='budget_micro_usd',limit=limits[field],remaining=limit==null?null:BigInt(limit)-BigInt(used);return {name,limit:limit==null?'无限':monetary?money(limit):limit,used:monetary?money(used):used,remaining:remaining==null?'无限':monetary?money(remaining):String(remaining),platform:report.platform_limits?.[field]==null?'未设置':monetary?money(report.platform_limits[field]):report.platform_limits[field]};});
  content.append(node('p',report.period+' UTC · '+(limits.hard?'硬费用准入（可信上界必需）':'软预算（超额告警，仍允许调用）')),table([column('独立维度','name'),column('有效上限','limit'),column('已用 / 含预留','used'),column('剩余','remaining'),column('平台上界','platform')],rows),node('p','已确认费用 '+money(usage.fee_micro_usd)+' · 未决费用预留 '+money(usage.reserved_micro_usd)+' · '+usage.pending+' 个待确认尝试；未知金额不是零。'));
  if(report.soft_budget_exceeded)content.append(node('p','软预算已超额，请核对费用或调整预算。','error'));return content;
}
function serviceEditor(service) { edit(service?'编辑服务':'接入供应商 / 已有自托管服务',[{name:'name',label:'服务名称',required:true,value:service?.name},{name:'source_kind',label:'来源类型',options:[{value:'provider',label:'供应商API'},{value:'self_hosted',label:'已有自托管推理端点'},{value:'unspecified',label:'历史来源待确认'}],value:service?.source_kind??'provider'},{name:'url',label:'兼容API基础地址',required:true,value:service?.url,help:'例如https://provider.example/v1；私网必须由运营者显式允许。'},{name:'token',label:'上游凭据（编辑留空保留同地址原值）',type:'password',sensitive:true},{name:'enabled',label:'启用',type:'checkbox',value:service?.enabled??true}],values=>api('upstreams'+(service?'/'+service.id:''),service?'PATCH':'POST',{...values,...(service?{expected_revision:service.revision}:{})})); }
async function modelEditor(model) {
  const services=await collection('upstreams');
  edit(model?'编辑模型路由':'发布公共模型',[{name:'alias',label:'公共模型名',value:model?.alias,required:true},{name:'routing_strategy',label:'路由策略',options:[{value:'weighted',label:'权重（默认）'},{value:'low_latency',label:'低延迟优先'}],value:model?.routing_strategy??'weighted',help:'普通：响应体首字节；SSE：首个有效输出增量，非首token。每5次选择1次轮换探索（正常收费）；样本自测量起60秒有效，重启重新学习。低延迟策略仅在未知时回退权重。'},{name:'upstream',label:'服务',options:services.map(service=>({value:String(service.id),label:service.name})),value:String(model?.candidates?.[0]?.upstream_id??services[0]?.id??'')},{name:'remote',label:'远端模型名',value:model?.candidates?.[0]?.remote_model,required:true},{name:'priority',label:'首候选优先级（越大越优先）',type:'number',min:0,max:100,value:model?.candidates?.[0]?.priority??0},{name:'weight',label:'首候选权重',type:'number',min:1,max:100,value:model?.candidates?.[0]?.weight??1},{name:'candidate_enabled',label:'首候选启用',type:'checkbox',value:model?.candidates?.[0]?.enabled??true},{name:'routes',label:'额外路由候选（每行 服务ID,远端模型名,优先级,权重,启用true/false）',type:'textarea',value:model?.candidates?.slice(1).map(candidate=>`${candidate.upstream_id},${candidate.remote_model},${candidate.priority},${candidate.weight},${candidate.enabled}`).join('\n')??'',help:'最多100个候选；同一次调用最多3次尝试。'},{name:'enabled',label:'启用',type:'checkbox',value:model?.enabled??true}],values=>{const candidates=[{upstream_id:Number(values.upstream),remote_model:values.remote,priority:Number(values.priority),weight:Number(values.weight),enabled:values.candidate_enabled},...values.routes.split('\n').filter(Boolean).map(line=>{const fields=line.split(','); return {upstream_id:Number(fields[0]),remote_model:fields[1],priority:Number(fields[2]),weight:Number(fields[3]),enabled:fields[4]!=='false'};})];return api('models'+(model?'/'+encodeURIComponent(model.alias):''),model?'PATCH':'POST',{...(model?{expected_revision:model.revision}:{alias:values.alias}),enabled:values.enabled,routing_strategy:values.routing_strategy,candidates});});
}
async function grantEditor(alias) { const existing=await collection('models/'+encodeURIComponent(alias)+'/tenant-grants'); edit('授权租户 · '+alias,[{name:'tenants',label:'允许使用此模型的租户',multiple:true,options:state.tenants.filter(tenant=>tenant.active).map(tenant=>({value:tenant.id,label:tenant.name})),value:existing}],values=>api('models/'+encodeURIComponent(alias)+'/tenant-grants','PUT',values)); }
async function priceEditor(alias) {
  const models=await collection('models'),model=models.find(value=>value.alias===alias);if(!model)throw new Error('模型已不存在');
  const fields=model.candidates.length===1?[{name:'upstream',label:'服务ID',type:'number',min:1,required:true,value:model.candidates[0].upstream_id},...['cost_input_rate','cost_output_rate'].map((name,index)=>({name,label:['供应商输入成本','供应商输出成本'][index]+'（微美元 / 百万Token）',type:'number',min:0,required:true}))]:[{name:'costs',label:'各候选独立成本（每行 服务ID,输入费率,输出费率）',type:'textarea',required:true,value:model.candidates.map(value=>`${value.upstream_id},0,0`).join('\n'),help:'必须覆盖全部候选；不会套用其他候选的供应商成本。'}];
  fields.push(...['tenant_input_rate','tenant_output_rate'].map((name,index)=>({name,label:['租户输入价格','租户输出价格'][index]+'（微美元 / 百万Token）',type:'number',min:0,required:true})),{name:'effective',label:'UTC生效时间（空为当前时间）'});
  edit('发布测试价格 · '+alias,fields,(values,operation)=>{const costs=model.candidates.length===1?[[values.upstream,values.cost_input_rate,values.cost_output_rate]]:values.costs.split('\n').filter(Boolean).map(line=>line.split(','));const prices=costs.map(parts=>({upstream_id:Number(parts[0]),cost_input_rate:Number(parts[1]),cost_output_rate:Number(parts[2]),tenant_input_rate:Number(values.tenant_input_rate),tenant_output_rate:Number(values.tenant_output_rate)}));return api('models/'+encodeURIComponent(alias)+'/prices','POST',{effective_at:values.effective,prices},operation);});
}
function boundEditor(alias) { edit('登记可信收费Token上界',[{name:'upstream_id',label:'服务ID',type:'number',min:1,required:true},{name:'max_input',label:'供应商可证明最大收费输入Token',type:'number',min:1,required:true},{name:'max_output',label:'包括隐藏推理等最大收费输出Token',type:'number',min:1,required:true},{name:'evidence',label:'上界依据引用',required:true}],values=>api('models/'+encodeURIComponent(alias)+'/bounds','PUT',{upstream_id:Number(values.upstream_id),max_input:Number(values.max_input),max_output:Number(values.max_output),evidence:values.evidence})); }
async function requestDetail(id) { const value=await api(scoped('workspace/requests/'+encodeURIComponent(id))); const controls=[]; if(state.user.platform&&((value.legacy_pending??0)>0||value.price_snapshots?.some(price=>price.price_id==='legacy_unpriced')))controls.push(button('核对历史价格与用量',()=>{closeModal(byId('detail'));edit('追加历史依据（不覆写受理快照）',[{name:'attempts',label:'全部dispatch尝试证据（JSON数组）',type:'textarea',required:true,help:'每项含ordinal/upstream_id/historical_price_reference/input_tokens/output_tokens及四费率整数；依据不能用当前价代替历史价。'},{name:'reason',label:'核对原因',required:true},{name:'evidence',label:'可追溯证据引用',required:true}],(fields,operation)=>api('workspace/requests/'+id+'/legacy-reconciliations','POST',{expected_revision:value.revision??0,attempts:JSON.parse(fields.attempts),reason:fields.reason,evidence:fields.evidence},operation));}));if(state.user.platform) controls.push(button('核对尝试用量',()=>{closeModal(byId('detail')); edit('追加权威累计用量',[{name:'ordinal',label:'尝试序号',type:'number',min:1,max:3,required:true},{name:'input_tokens',label:'权威累计输入Tokens',type:'number',min:0,required:true},{name:'output_tokens',label:'权威累计输出Tokens',type:'number',min:0,required:true},{name:'revision',label:'受理核对版本',type:'number',min:1,value:value.revision??1},{name:'reason',label:'原因',required:true},{name:'evidence',label:'可追溯证据引用',required:true}],(fields,operation)=>api('workspace/requests/'+id+'/reconciliations/'+fields.ordinal,'POST',{input_tokens:Number(fields.input_tokens),output_tokens:Number(fields.output_tokens),expected_revision:Number(fields.revision),reason:fields.reason,evidence:fields.evidence},operation));})); detail('请求详情 · '+id,value,controls); }
async function exportData(path) { const epoch=state.epoch,controller=new AbortController(); state.controllers.add(controller); try {const response=await fetch('/admin/api/'+scoped(path),{credentials:'same-origin',signal:controller.signal}); if(!response.ok) throw new Error('导出失败，请缩小筛选或检查权限'); const blob=await response.blob(); if(epoch!==state.epoch)return;const address=URL.createObjectURL(blob),anchor=node('a','下载CSV');anchor.href=address;anchor.download='relay-export.csv';anchor.click();setTimeout(()=>URL.revokeObjectURL(address),1000);}catch(error){if(epoch===state.epoch)notice(error.message);}finally{state.controllers.delete(controller);} }
function filters() { const form=node('form','','filters'); for(const [name,label] of [['model','公共模型'],['key','Key ID'],['state','终态'],['request_id','Request ID'],['from','起始UTC时间'],['to','截止UTC时间']]) {const input=node('input');input.name=name;input.placeholder=label;input.setAttribute('aria-label',label);input.value=state.filters[name]??'';form.append(input);}const apply=node('button','筛选');apply.type='submit';form.append(apply);form.onsubmit=event=>{event.preventDefault();state.filters=Object.fromEntries(new FormData(form));state.pageNumber=1;navigate(state.page,true);};return form; }
async function renderPage() {
  const epoch=state.epoch, page=state.page, content=byId('content'); content.replaceChildren(node('p','正在读取当前范围…')); byId('page-action').hidden=true; byId('page-title').textContent=pages[page][0];byId('page-description').textContent=pages[page][1];byId('breadcrumb').textContent=pages[page][0];
  try {
    const section=node('section');
    if(page==='overview') {
      const report=await api(scoped('workspace/overview')),cards=node('div','','cards');
      for(const [label,value] of [['今日调用',report.requests_today],['今日成功率',report.success_rate_percent==null?'暂无样本':report.success_rate_percent.toFixed(2)+'%'],['本月已确认费用',money(report.confirmed_fee_micro_usd)],['已结束调用平均延迟',report.average_duration_ms==null?'暂无样本':report.average_duration_ms.toFixed(0)+' ms']]){const card=node('div','','card');card.append(node('p',label),node('div',String(value),'metric'));cards.append(card);}
      const charts=node('div','','overview-charts'),trend=node('div','','card'),distribution=node('div','','card');trend.append(node('h2','近7日调用趋势'),node('p','当前人员与租户范围 · UTC日期 · 缺少最终用量不视为零费用'));
      const points=list(report.trend),maximum=Math.max(1,...points.map(point=>Number(point.requests))),bars=node('div','','chart-bars');
      for(const point of points){const row=node('div','','bar'),progress=node('progress');progress.max=maximum;progress.value=Number(point.requests);progress.setAttribute('aria-label',point.day+'请求 '+point.requests+'，成功 '+point.successes);row.append(node('span',point.day),progress,node('span',point.requests+' 次'));bars.append(row);}trend.append(points.length?bars:node('div','当前范围近7日暂无调用','empty'));
      distribution.append(node('h2','租户费用分布'),node('p',report.period+' · 已确认租户费，不包含未知费用'),table([column('租户','name'),column('已确认','fee_micro_usd',money),column('待确认尝试','pending')],list(report.tenant_distribution)));charts.append(trend,distribution);
      const risk=node('div','','card');risk.append(node('h2','待确认与保守预留'),node('p',report.pending_attempts+' 个待确认尝试 · '+report.legacy_pending_requests+' 个历史未定价请求 · 费用预留 '+money(report.reserved_micro_usd)+'（不代表历史未知费用为零）'),button('查看请求与核对',()=>navigate('records')),button('查看用量分析',()=>navigate('usage')));
      const models=await collection(scoped('catalog')),status=node('div','','card');status.append(node('h2','当前范围模型状态'),table([column('公共模型','alias'),column('状态','enabled',value=>value?'启用':'停用'),{label:'来源 / 类型',render:modelSources},{label:'调用延迟',render:modelLatency},{label:'操作',render:row=>button('调用测试',()=>modelCall(row.alias))}],models),button('管理模型',()=>navigate('models')),button('查看预算',()=>navigate('limits')));section.append(cards,charts,risk,status);mainAction('发起调用',()=>navigate('playground'));
    }
    else if(page==='services') { if(!state.user.platform) section.append(node('div','仅平台管理员可管理供应商端点。','empty')); else {const [values,models]=await Promise.all([collection('upstreams'),collection('models')]);for(const service of values)service.models=models.filter(model=>model.candidates.some(candidate=>candidate.upstream_id===service.id));section.append(table([column('服务','name'),column('来源','source_kind',sourceKind),column('基础地址','url'),column('状态','enabled',value=>value?'启用':'停用'),{label:'关联模型',render:row=>row.models.length+' 个 · '+row.models.map(model=>model.alias+'（候选优先级 '+model.candidates.find(candidate=>candidate.upstream_id===row.id).priority+'）').join('；')},{label:'核验事实',render:row=>row.check?.applicable?enumLabel('state',row.check.state,row.check):'未知 / 配置已变更'},{label:'核验时间 / 配置版本',render:row=>(row.check?.finished_at??'未核验')+' · 当前执行版本 '+row.execution_revision+' · '+(row.check?'核验版本 '+row.check.execution_revision+(row.check.applicable?'（适用）':'（不适用）'):'无核验记录')},{label:'操作',render:row=>actions([['编辑',()=>serviceEditor(row)],['核验',async()=>{try{const value=await api('upstreams/'+row.id+'/check','POST',{expected_execution_revision:row.execution_revision});detail('当前配置核验',value);}catch(error){notice(error.message);} }],['详情',()=>detail('服务详情',row)],['关联模型',()=>detail('服务关联模型（优先级属于各模型候选）',row.models,row.models.map(model=>button('编辑 · '+model.alias,()=>{closeModal(byId('detail'));return modelEditor(model);})))]] )}],values));mainAction('接入服务',()=>serviceEditor());} }
    else if(page==='models') {
      const catalog=await collection(scoped(state.user.platform?'catalog?include_ungranted=true':'catalog')),favorites=new Set(await collection(scoped(state.user.platform?'model-favorites?include_ungranted=true':'model-favorites'))),values=state.user.platform?await collection('models'):catalog;
      for(const model of values)model.summary=catalog.find(value=>value.alias===model.alias)?.summary;
      const favoriteButton=row=>{
        const favorited=favorites.has(row.alias);
        const favorite=button(favorited?'已收藏':'收藏',async()=>{
          if(favorite.disabled)return;
          favorite.disabled=true;
          const active=favorites.has(row.alias);
          try {
            await api(scoped('model-favorites/'+encodeURIComponent(row.alias)),active?'DELETE':'PUT');
            if(active)favorites.delete(row.alias);else favorites.add(row.alias);
            favorite.textContent=active?'收藏':'已收藏';
            favorite.setAttribute('aria-pressed',active?'false':'true');
            if(state.favoritesOnly&&active)await renderPage();
          } catch(error) { if(error.name==='AbortError')throw error; notice('收藏保存失败：'+error.message+'；显示状态未变，请重试。'); }
          finally { favorite.disabled=false; }
        });
        favorite.setAttribute('aria-pressed',favorited?'true':'false');
        favorite.className='favorite-toggle';
        return favorite;
      };
      const onlyFavorites=button(state.favoritesOnly?'仅看收藏：开':'仅看收藏',async()=>{state.favoritesOnly=!state.favoritesOnly;await renderPage();});
      onlyFavorites.setAttribute('aria-pressed',state.favoritesOnly?'true':'false');
      const favoriteBar=node('div','','toolbar');favoriteBar.append(onlyFavorites);
      section.append(favoriteBar);
      const shown=state.favoritesOnly?values.filter(row=>favorites.has(row.alias)):values;
      if(state.favoritesOnly&&!shown.length) {
        const back=node('div','','toolbar');back.append(button('查看全部模型',async()=>{state.favoritesOnly=false;await renderPage();}));
        section.append(node('div','暂无收藏模型；在模型行点「收藏」后会出现在这里。','empty'),back);
      } else section.append(table([column('公共模型','alias'),{label:'来源 / 类型',render:modelSources},{label:'路由策略',render:row=>enumLabel('routing_strategy',row.routing_strategy??'weighted')},{label:'协议能力',render:row=>'Chat Completions · 普通 / SSE（以服务核验和调用证据为准）'},column('状态','enabled',value=>value?'启用':'停用'),{label:'当前租户价格（USD）',render:modelPrices},{label:'调用延迟',render:modelLatency},column('版本','revision'),{label:'操作',render:row=>{const group=actions([...(state.user.platform?[['编辑',()=>modelEditor(row)],['启停',()=>toggleModel(row)],['租户授权',()=>grantEditor(row.alias)],['上界',()=>boundEditor(row.alias)],['详情',async()=>detail('模型与候选、价格及上界依据',{model:row,prices:await collection('models/'+encodeURIComponent(row.alias)+'/prices'),bounds:await collection('models/'+encodeURIComponent(row.alias)+'/bounds')})]]:[]),['调用测试',()=>modelCall(row.alias)]]);group.prepend(favoriteButton(row));return group;}}],shown));
      if(state.user.platform)mainAction('接入模型',()=>modelEditor());
    }
    else if(page==='tenants') {const tenants=await collection('tenants');section.append(table([column('租户','name'),column('状态','active',value=>value?'活跃':'暂停'),column('人员资格','role',value=>value==null?'平台管理员':enumLabel('role',value)),{label:'负责人',render:row=>row.summary?(row.summary.owners.join('、')||'尚无有效租户管理员'):'需租户管理员权限'},{label:'成员数',render:row=>row.summary?.member_count??'受限'},{label:'授权模型',render:row=>row.summary?(row.summary.models.join('、')||'无授权'):'受限'},{label:'应用Key数（含撤销历史）',render:row=>row.summary?.key_count??'受限'},{label:'预算 / 已用',render:row=>tenantBudget(row.summary)},{label:'操作',render:row=>actions([['选择',()=>tenantDestination(row,'tenants')],['应用Key',()=>tenantDestination(row,'keys')],...(row.summary?[['预算详情',()=>tenantDestination(row,'limits')],['模型授权',()=>tenantDestination(row,'models')]]:[]),...(state.user.platform?[['暂停 / 恢复',()=>edit('确认租户状态',[{name:'active',label:'启用新调用',type:'checkbox',value:!row.active}],values=>api('tenants/'+row.id,'PATCH',values))]]:[])])}],tenants));if(state.user.platform)mainAction('创建租户',()=>edit('创建租户',[{name:'name',label:'租户名称',required:true}],values=>api('tenants','POST',values)));if(state.tenant&&role()==='administrator'){const members=list(await collection(tenantPath('members'))),invitations=await collection(tenantPath('invitations'));section.append(node('h2','当前租户成员'),button('邀请成员',()=>edit('邀请成员',[{name:'account',label:'邮箱账号',type:'email',required:true},{name:'role',label:'角色',options:[{value:'administrator',label:'租户管理员'},{value:'developer',label:'开发者'},{value:'finance',label:'财务观察者'}],value:'developer'},{name:'hours',label:'有效小时（1–168）',type:'number',min:1,max:168,value:24}],values=>api(tenantPath('invitations'),'POST',{...values,hours:Number(values.hours)}))),table([column('账号','account'),column('角色','role'),{label:'操作',render:row=>actions([['改角色',()=>edit('修改成员角色',[{name:'role',label:'角色',options:['administrator','developer','finance'].map(value=>({value,label:enumLabel('role',value)})),value:row.role}],values=>api(tenantPath('members')+'/'+row.id,'PATCH',values))],['移除',()=>edit('移除成员，应用Key不会自动撤销',[],()=>api(tenantPath('members')+'/'+row.id,'DELETE',{}))]])}],members),node('h2','邀请记录（未发送邮件）'),table([column('账号','account'),column('角色','role'),column('到期','expires_at'),column('状态','state'),{label:'操作',render:row=>row.state==='pending'?button('撤销邀请',()=>edit('撤销邀请',[],()=>api(tenantPath('invitations')+'/'+row.id+'/revoke','POST',{}))):'—'}],invitations));} }
    else if(page==='keys') {if(needTenant())return;const values=await collection(tenantPath('keys'));await Promise.all(values.map(async key=>{key.resources=await api(tenantPath('keys')+'/'+key.id+'/limits');}));section.append(table([column('名称','name'),column('应用','application'),column('安全标识','hint'),column('模型授权','models',value=>Array.isArray(value)?value.join('、')||'无授权':'未知'),{label:'状态',render:keyStatus},column('期限','expires_at',value=>value??'无限'),{label:'费用已用 / 预留 / 上限',render:row=>`${money(row.resources.usage.fee_micro_usd)} / ${money(row.resources.usage.reserved_micro_usd)} / ${row.resources.limits.budget_micro_usd==null?'无限':money(row.resources.limits.budget_micro_usd)}`},{label:'操作',render:row=>actions([['详情',()=>detail('Key元数据（无秘密）',row)],['额度 / 用量',async()=>detail('应用独立资源与使用量',await api(tenantPath('keys')+'/'+row.id+'/limits'))],['历史',()=>{state.filters={key:row.id};navigate('records');}],...(role()==='administrator'?[['编辑',()=>keyEditor(row)],['轮换',()=>edit('轮换（共享额度与历史）',[{name:'transition_hours',label:'旧代际过渡',options:[{value:'0',label:'立即失效'},{value:'1',label:'1小时'},{value:'24',label:'24小时'}],value:'0'}],(values,operation)=>api(tenantPath('keys')+'/'+row.id+'/rotations','POST',{transition_hours:Number(values.transition_hours),expected_revision:row.revision},operation))],['结束过渡',()=>edit('提前撤销旧代际',[],(values,operation)=>api(tenantPath('keys')+'/'+row.id+'/retire-previous','POST',{expected_revision:row.revision},operation))],['撤销',()=>edit('永久撤销应用Key',[],(values,operation)=>api(tenantPath('keys')+'/'+row.id+'/revoke','POST',{expected_revision:row.revision},operation))]]:[])])}],values));if(role()==='administrator')mainAction('创建Key',()=>keyEditor());}
    else if(page==='limits') {if(needTenant())return;if(role()!=='developer'){const tenantLimits=await api(tenantPath('limits'));section.append(node('h2','租户共享资源'),limitSummary(tenantLimits));if(role()==='administrator')mainAction('调整租户限额',()=>limitsEditor(tenantPath('limits'),tenantLimits.limits));}else section.append(node('p','仅显示分配应用的Key限额与使用量；租户账单和整租户用量不可见。'));const keys=await collection(tenantPath('keys'));for(const key of keys){const value=await api(tenantPath('keys')+'/'+key.id+'/limits'),card=node('div','','card');card.append(node('h3',key.name+' · 独立Key限额'),limitSummary(value));if(role()==='administrator')card.append(button('调整Key限额',()=>limitsEditor(tenantPath('keys')+'/'+key.id+'/limits',value.limits)));section.append(card);} }
    else if(page==='usage') {section.append(filters());const query=new URLSearchParams(state.filters).toString(),values=list(await api(scoped('usage?'+query)));section.append(table([column('模型','alias'),column('请求','requests'),column('已确认输入Tokens','confirmed_input_tokens'),column('已确认输出Tokens','confirmed_output_tokens'),column('已确认租户费','fee_micro_usd',money),column('已确认供应商成本','cost_micro_usd',money),column('待确认','pending'),column('保守预留','reserved_micro_usd',money)],values));mainAction('导出当前筛选',()=>exportData('usage/export?'+query));}
    else if(page==='billing') {const models=await collection(scoped('catalog'));section.append(node('h2','模型价格（USD测试价）'),table([column('模型','alias'),column('租户输入 USD/百万Token','tenant_input_rate',money),column('租户输出 USD/百万Token','tenant_output_rate',money),{label:'操作',render:row=>state.user.platform?actions([['版本',async()=>detail('历史价格版本',await api('models/'+encodeURIComponent(row.alias)+'/prices'))],['发布新价',()=>priceEditor(row.alias)]]):'价格随授权目录展示'}],models));if(state.tenant){const bills=await collection(tenantPath('bills'));section.append(node('h2','租户周期账单 · 外部支付未接通'),table([column('周期','period'),column('原 / 已确认费用','fee_micro_usd',money),column('成本','cost_micro_usd',money),column('待确认','pending'),{label:'操作',render:row=>actions(row.bill_id?[['详情 / 更正',async()=>{const value=await api('bills/'+row.bill_id),controls=[button('导出周期完整账单',()=>exportData('bills/'+row.bill_id+'/export'))];if(state.user.platform)controls.push(button('追加更正',()=>{closeModal(byId('detail'));edit('追加账单更正',[{name:'amount_micro_usd',label:'有符号更正金额（微美元）',type:'number',required:true},{name:'adjustment_period',label:'开放调整周期（UTC月）',value:new Date().toISOString().slice(0,7)},{name:'reason',label:'原因',required:true}],(values,operation)=>api('bills/'+row.bill_id+'/corrections','POST',{...values,amount_micro_usd:Number(values.amount_micro_usd)},operation));}));detail('已结账，原金额不可覆写（调整仅计入各调整周期一次）',value,controls);}]]:state.user.platform?[['结账',()=>edit('结束且无待确认才可结账',[],(values,operation)=>api(tenantPath('bills'),'POST',{period:row.period},operation))]]:[]) }],bills));} }
    else if(page==='records') {section.append(filters(),node('p','Token总量为原始上游响应，未知保持未知；已确认计费Token累计全部尝试及核对差额，待确认不视为零用量。'));if(state.user.platform||role()==='administrator')section.append(button('管理审计',async()=>{const report=await api(scoped('audit'));detail('人员与配置审计（最近100条）',report);}));const query=new URLSearchParams({...state.filters,page:String(state.pageNumber)}).toString(),report=await api(scoped('workspace/requests?'+query));section.append(table([column('时间','time'),column('Request ID','id'),column('公共模型','alias'),column('状态','state'),column('Token总量','total_tokens'),{label:'已确认计费Token（输入 / 输出）',render:row=>row.confirmed_input_tokens+' / '+row.confirmed_output_tokens},column('已确认租户费','fee_micro_usd',money),column('已确认供应商成本','cost_micro_usd',money),column('耗时ms','duration_ms'),column('待确认','pending'),{label:'操作',render:row=>button('详情 / 核对',()=>requestDetail(row.id))}],list(report)));const toolbar=node('div','','toolbar'),previous=button('上一页',()=>{state.pageNumber--;navigate('records',true);}),next=button('下一页',()=>{state.pageNumber++;navigate('records',true);});previous.disabled=state.pageNumber<=1;next.disabled=state.pageNumber*report.page_size>=report.total;toolbar.append(previous,node('span',`第${state.pageNumber}页 · ${report.total}条`),next);section.append(toolbar);mainAction('导出筛选',()=>exportData('workspace/requests/export?'+new URLSearchParams(state.filters)));}
    else if(page==='playground') {section.append(callForm());}
    if(epoch!==state.epoch)return false;content.replaceChildren(section);return true;
  } catch(error) { if(epoch!==state.epoch||error.name==='AbortError')return false;content.replaceChildren(node('div','读取失败：'+error.message+'。旧数据未作为当前事实展示。','error'),button('重试读取',()=>renderPage()));return false; }
}
function callForm() {
  const form=node('form','','card');form.id='call-form';
  for(const [id,label,type] of [['call-key','应用API Key（不会保存）','password'],['call-model','公共模型名','text']]){const input=node('input');input.id=id;input.type=type;input.required=true;input.autocomplete='off';if(type==='password')input.className='secret';const heading=node('label',label);heading.htmlFor=id;form.append(heading,input);}
  const message=node('textarea');message.id='call-message';message.required=true;message.dataset.sensitive='true';const label=node('label','消息');label.htmlFor=message.id;form.append(label,message);
  const streaming=node('input');streaming.type='checkbox';streaming.id='call-stream';const streamLabel=node('label','SSE流式');streamLabel.htmlFor=streaming.id;form.append(streamLabel,streaming);
  const send=node('button','发送');send.type='submit';send.className='primary';const cancel=button('停止本地接收（费用可能待确认）',()=>state.call?.abort());cancel.disabled=true;const output=node('pre','尚未调用');output.id='call-output';const record=button('查看同Request ID日志',()=>requestDetail(record.dataset.id));record.disabled=true;form.append(actions([]),send,cancel,output,record);
  form.onsubmit=async event=>{event.preventDefault();if(state.call)return;const epoch=state.epoch,controller=new AbortController();state.call=controller;const key=byId('call-key').value,model=byId('call-model').value;for(const control of [send,byId('call-key'),byId('call-model'),message,streaming])control.disabled=true;cancel.disabled=false;record.disabled=true;output.textContent='正在调用…';let id='';
    try {const response=await fetch('/v1/chat/completions',{method:'POST',signal:controller.signal,headers:{'Content-Type':'application/json','Authorization':'Bearer '+key,'Idempotency-Key':crypto.randomUUID()},body:JSON.stringify({model,messages:[{role:'user',content:message.value}],stream:streaming.checked,...(streaming.checked?{stream_options:{include_usage:true}}:{})})});id=response.headers.get('X-Request-ID')??'';if(epoch!==state.epoch)return;if(!response.ok){const value=await response.json();throw new Error(value.error?.code??'调用失败');}output.textContent='';if(!streaming.checked){const value=await response.json();if(epoch===state.epoch)output.textContent=value.choices?.[0]?.message?.content??'响应中没有文本';}else{const reader=response.body.getReader(),decoder=new TextDecoder();let buffer='',done=false;while(true){const result=await reader.read();if(epoch!==state.epoch)return;if(result.done)break;buffer+=decoder.decode(result.value,{stream:true});buffer=buffer.replace(/\r\n/g,'\n');if(buffer.length>1048576)throw new Error('流帧超过安全上限');let boundary;while((boundary=buffer.indexOf('\n\n'))>=0){const frame=buffer.slice(0,boundary);buffer=buffer.slice(boundary+2);for(const line of frame.split('\n')){if(!line.startsWith('data:'))continue;const data=line.slice(5).trim();if(data==='[DONE]'){done=true;continue;}const value=JSON.parse(data);if(value.error)throw new Error(value.error.code??'流中断');const text=value.choices?.[0]?.delta?.content;if(text)output.textContent+=text;if(output.textContent.length>1048576)throw new Error('输出超过本地展示上限');}}}if(!done)throw new Error('流未正常结束，费用可能待确认');}notice('本地接收结束；真实计量与多尝试请查看同ID记录。');}
    catch(error){if(epoch===state.epoch)output.textContent+=(error.name==='AbortError'?'\n已停止本地接收；上游用量可能待确认。':'\n调用失败：'+error.message);}
    finally{if(epoch===state.epoch){state.call=null;for(const control of [send,byId('call-key'),byId('call-model'),message,streaming])control.disabled=false;cancel.disabled=true;record.dataset.id=id;record.disabled=!id;}}
  };return form;
}
async function navigate(page,preserve=false) {invalidate();state.page=pages[page]?page:'overview';if(!preserve&&page!=='records')state.pageNumber=1;notice('');for(const element of byId('navigation').children)element.setAttribute('aria-current',element.dataset.page===state.page?'page':'false');byId('sidebar').classList.remove('open');byId('nav-toggle').setAttribute('aria-expanded','false');await renderPage();}
for(const [page,[title]] of Object.entries(pages)){const element=button(title,()=>navigate(page));element.dataset.page=page;byId('navigation').append(element);}
async function signedIn() { const session=await api('session');state.csrf=session.csrf;state.user=session.user;await syncTenants();byId('identity').textContent=state.user.account+' · '+(state.user.platform?'平台管理员':'服务端成员身份');byId('login-panel').hidden=true;byId('invite-panel').hidden=true;byId('workspace').hidden=false;clearSensitive();await navigate('overview');const epoch=state.epoch;fetch('/healthz').then(response=>response.json()).then(value=>{if(epoch===state.epoch&&state.user)byId('version').textContent='运行版本 '+value.version+' · schema '+value.storage_schema;}).catch(()=>{}); }
byId('login-form').onsubmit=async event=>{event.preventDefault();const submit=byId('login-form').querySelector('button');if(submit.disabled)return;submit.disabled=true;try{const value=await api('login','POST',{account:byId('account').value,password:byId('password').value});state.csrf=value.csrf;await signedIn();if(state.invitation){byId('workspace').hidden=true;byId('invite-panel').hidden=false;byId('invitation-password').required=false;byId('invitation-password').value='';byId('invitation-password').hidden=true;byId('invite-panel').querySelector('label').hidden=true;}}catch(error){byId('login-error').textContent='登录失败：'+error.message;}finally{byId('password').value='';submit.disabled=false;}};
byId('tenant').onchange=async()=>{state.tenant=byId('tenant').value;state.filters={};state.pageNumber=1;await navigate(state.page);};
byId('refresh').onclick=async()=>{try{await syncTenants();await navigate(state.page,true);}catch(error){notice('刷新失败：'+error.message);}};
byId('logout').onclick=async()=>{const token=state.csrf;signedOut();try{await fetch('/admin/api/logout',{method:'POST',credentials:'same-origin',headers:{'Content-Type':'application/json','X-CSRF-Token':token},body:'{}'});}catch{byId('login-error').textContent='本地已退出；服务端注销未确认，请关闭浏览器并等待会话到期。';}};
byId('nav-toggle').onclick=()=>{const open=byId('sidebar').classList.toggle('open');byId('nav-toggle').setAttribute('aria-expanded',String(open));};
byId('invite-login').onclick=()=>{byId('invite-panel').hidden=true;byId('login-panel').hidden=false;};
byId('accept-form').onsubmit=async event=>{event.preventDefault();const submit=byId('accept-form').querySelector('button');if(submit.disabled)return;submit.disabled=true;try{const result=await api('invitations/accept','POST',{token:state.invitation,password:byId('invitation-password').value});state.invitation='';byId('invite-error').textContent='已加入租户；请用 '+result.account+' 登录。';byId('invite-panel').hidden=true;if(state.user)await signedIn();else byId('login-panel').hidden=false;}catch(error){byId('invite-error').textContent='接受失败：'+error.message;}finally{byId('invitation-password').value='';submit.disabled=false;}};
const fragment=location.hash.slice(1);if(location.pathname==='/admin/accept'&&fragment){state.invitation=fragment;history.replaceState(null,'',location.pathname);byId('login-panel').hidden=true;byId('invite-panel').hidden=false;}else{signedIn().catch(()=>signedOut());}
window.addEventListener('pagehide',()=>{invalidate();state.invitation='';});
