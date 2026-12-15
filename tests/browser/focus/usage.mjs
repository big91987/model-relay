import {readFile} from 'node:fs/promises';
import {seedUsageKeys} from '../usage-fixture.mjs';

// 用量分析页筛选：最近时间范围快捷项仅在本地草稿填入精确 UTC 的 1 小时/24 小时
// 范围、保留其他草稿字段、不触发查询；已应用条件时一键清除筛选、清空草稿并
// 恢复当前租户的未筛选合计、明细与导出（含零结果与非法时间报错状态），覆盖
// 1280/390 可操作性与多租户隔离。
function parseCSV(text) {
  const rows = [];
  let row = [], field = '', quoted = false;
  for (let index = 0; index < text.length; index++) {
    const ch = text[index];
    if (quoted) {
      if (ch === '"') {
        if (text[index + 1] === '"') {
          field += '"';
          index++;
        } else {
          quoted = false;
        }
      } else {
        field += ch;
      }
    } else if (ch === '"') {
      quoted = true;
    } else if (ch === ',') {
      row.push(field);
      field = '';
    } else if (ch === '\n') {
      row.push(field);
      rows.push(row);
      row = [];
      field = '';
    } else if (ch !== '\r') {
      field += ch;
    }
  }
  if (field.length || row.length) {
    row.push(field);
    rows.push(row);
  }
  return rows;
}

function parseExportRows(text) {
  const [header, ...body] = parseCSV(text);
  return body
    .filter(row => row.length > 1 || (row[0] ?? '') !== '')
    .map(row => Object.fromEntries(header.map((name, index) => [name, row[index] ?? ''])));
}

export default async ({page, nav, width, capture, check, seedUsage}) => {
  const usageRequests = [];
  const exportRequests = [];
  page.on('request', request => {
    const url = new URL(request.url());
    if (request.method() === 'GET' && url.pathname === '/admin/api/usage') usageRequests.push(url.searchParams);
    if (request.method() === 'GET' && url.pathname === '/admin/api/usage/export') exportRequests.push(url.searchParams);
  });

  // 两个各有 27 条请求的隔离租户：当前租户 primary 的多条数据用于恢复完整结果，
  // other 用于确认筛选、清除与导出都不会串入其他租户。
  const primary = await seedUsage();
  let other = null;
  try {
    other = await seedUsage();
  } catch {
    // 修前基线（HEAD）的夹具只支持单租户；旧页面仍继续取证并在下方断言中失败，
    // 新页面一旦出现清除操作就必须成功准备第二个隔离租户。
  }
  await page.locator('#tenant').selectOption(primary.tenant);
  await page.waitForFunction(id => new URLSearchParams(location.hash.split('?')[1] || '').get('tenant') === id, primary.tenant);
  await nav('用量分析');

  const summary = page.locator('[aria-label="筛选范围费用合计"]');
  await summary.getByText('共 27 条请求').waitFor();
  const clear = page.getByRole('button', {name: '清除筛选', exact: true});
  const requestId = page.getByLabel('Request ID');
  const model = page.getByLabel('公共模型');
  const from = page.getByLabel('起始UTC时间');
  const to = page.getByLabel('截止UTC时间');
  const filterLabels = ['公共模型', 'Key ID', '终态', 'Request ID', '起始UTC时间', '截止UTC时间'];
  const noFilters = params => ['model', 'key', 'state', 'request_id', 'from', 'to'].every(name => !params.get(name));
  const submit = async () => {
    const response = page.waitForResponse(candidate => {
      const url = new URL(candidate.url());
      return candidate.request().method() === 'GET' && url.pathname === '/admin/api/usage';
    });
    await page.getByRole('button', {name: '筛选', exact: true}).click();
    await response;
  };
  const allInputsEmpty = async () => {
    for (const label of filterLabels) {
      if ((await page.getByLabel(label, {exact: true}).inputValue()) !== '') return false;
    }
    return true;
  };
  const assertClearOperable = async label => {
    check(await clear.isVisible(), `${label}清除筛选可见`);
    check(await clear.isEnabled(), `${label}清除筛选可点击`);
    check(await clear.getAttribute('type') === 'button', `${label}清除筛选为 type=button 不提交表单`);
    const box = await clear.boundingBox();
    check(!!box && box.x >= 0 && box.x + box.width <= width, `${label}清除筛选位于视口内可操作`);
    check(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `${label}清除筛选不引入页面横向滚动`);
  };
  const exportCSV = async () => {
    const [download] = await Promise.all([
      page.waitForEvent('download', {timeout: 15000}),
      page.getByRole('button', {name: '导出当前筛选', exact: true}).click(),
    ]);
    const file = await download.path();
    return (await readFile(file)).toString('utf8');
  };

  // AC-1：进入无已应用条件、未提交草稿（含快捷项填充）与纯空白提交都不提供清除。
  check(await clear.count() === 0, '进入用量分析时没有已应用条件，不显示清除筛选');
  const requestsBeforeDraft = usageRequests.length;
  await requestId.fill('draft-request-id');
  check(await clear.count() === 0, '未提交的表单输入不提供清除筛选');
  check(usageRequests.length === requestsBeforeDraft, '未提交草稿不发起用量查询');
  await requestId.fill('   ');
  await submit();
  await page.waitForFunction(() => document.querySelector('[aria-label="筛选范围费用合计"]')?.textContent?.includes('共 27 条请求'));
  check(await clear.count() === 0, '仅提交空白不提供清除筛选');
  check(usageRequests[usageRequests.length - 1].get('request_id') === '', '空白提交按未填写发送');
  check(usageRequests[usageRequests.length - 1].get('tenant') === primary.tenant, '空白提交保持当前租户查询');

  // 既有的最近时间范围快捷项断言：只填本地草稿、保留其他字段、不触发查询。
  await requestId.fill('');
  await model.fill('keep-draft-model');

  // 同一状态先取证再断言：fill 前、1 小时与 7 天点击后各一张，修前/修后同序列配对。
  await capture();
  const requestsBefore = usageRequests.length;
  const hasQuick = await page.getByRole('button', {name: '最近 1 小时', exact: true}).count() === 1
    && await page.getByRole('button', {name: '最近 24 小时', exact: true}).count() === 1;
  const one = page.getByRole('button', {name: '最近 1 小时', exact: true});
  const day = page.getByRole('button', {name: '最近 24 小时', exact: true});
  const week = page.getByRole('button', {name: '最近 7 天', exact: true});
  const hasWeek = await week.count() === 1;
  if (hasQuick) await one.click();
  const oneFrom = await from.inputValue();
  const oneTo = await to.inputValue();
  await capture();
  if (hasWeek) await week.click();
  await capture();

  check(hasQuick, '用量分析页显示最近 1 小时与最近 24 小时快捷项');
  check(hasWeek, '用量分析页显示最近 7 天快捷项');
  check(await one.getAttribute('type') === 'button' && await day.getAttribute('type') === 'button' && await week.getAttribute('type') === 'button', '快捷项为 type=button 不提交表单');
  check(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(oneFrom) && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(oneTo), '最近 1 小时使用 UTC 秒级格式');
  check((Date.parse(oneTo) - Date.parse(oneFrom)) / 1000 === 3600, '最近 1 小时起止严格相差 3600 秒');
  check(Math.abs(Date.parse(oneTo) - Date.now()) < 120000, '最近 1 小时终点为本次操作时刻附近');
  check(await model.inputValue() === 'keep-draft-model', '快捷填充保留其他草稿字段');
  check(usageRequests.length === requestsBefore, '快捷填充不发起查询请求');
  check(await page.getByRole('button', {name: '筛选', exact: true}).isEnabled(), '快捷填充后表单仍可提交');
  check(await clear.count() === 0, '快捷草稿不显示清除筛选');

  const weekFrom = await from.inputValue();
  const weekTo = await to.inputValue();
  check(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(weekFrom) && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(weekTo), '最近 7 天使用 UTC 秒级格式');
  check((Date.parse(weekTo) - Date.parse(weekFrom)) / 1000 === 604800, '最近 7 天起止严格相差 604800 秒');
  check(Math.abs(Date.parse(weekTo) - Date.now()) < 120000, '最近 7 天终点为本次操作时刻附近');
  check(await model.inputValue() === 'keep-draft-model', '最近 7 天填充保留其他草稿字段');
  check(usageRequests.length === requestsBefore, '最近 7 天填充不发起查询请求');

  if (hasWeek) await day.click();
  const dayFrom = await from.inputValue();
  const dayTo = await to.inputValue();
  check((Date.parse(dayTo) - Date.parse(dayFrom)) / 1000 === 86400, '最近 24 小时起止严格相差 86400 秒');
  if (hasWeek) await week.click();
  check((Date.parse(await to.inputValue()) - Date.parse(await from.inputValue())) / 1000 === 604800, '最近 7 天再次使用仍精确为 168 小时');
  check(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), '快捷项不引入页面横向滚动');
  for (const button of [one, day, week]) {
    const box = await button.boundingBox();
    check(!!box && box.x >= 0 && box.x + box.width <= width, '快捷项位于视口内可操作');
  }

  if (hasWeek) {
    await model.fill('');
    await week.click();
    const shownFrom = await from.inputValue();
    const shownTo = await to.inputValue();
    check(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(shownFrom) && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(shownTo), '7 天草稿使用 UTC 秒级格式');
    check((Date.parse(shownTo) - Date.parse(shownFrom)) / 1000 === 604800, '7 天草稿严格相差 168 小时');
    const waitExport = () => page.waitForResponse(response => {
      const url = new URL(response.url());
      return response.request().method() === 'GET' && url.pathname === '/admin/api/usage/export';
    });
    const draftExportResponse = await Promise.all([
      waitExport(),
      page.getByRole('button', {name: '导出当前筛选', exact: true}).click(),
    ]).then(([response]) => response);
    check(draftExportResponse.status() === 200, '未提交草稿仍可导出');
    const draftExport = new URL(draftExportResponse.url()).searchParams;
    check(!draftExport.get('from') && !draftExport.get('to'), '未提交的 7 天草稿不进入导出范围');
    check(draftExportResponse.headers()['x-export-rows'] === '27', '未提交草稿不缩小导出明细');
    await submit();
    const applied = usageRequests[usageRequests.length - 1];
    check(applied.get('from') === shownFrom && applied.get('to') === shownTo, '提交后按界面显示的 7 天时间查询');
    await clear.waitFor();
    check(await clear.isVisible(), '已应用 7 天筛选后出现清除筛选');
    const appliedExportResponse = await Promise.all([
      waitExport(),
      page.getByRole('button', {name: '导出当前筛选', exact: true}).click(),
    ]).then(([response]) => response);
    check(appliedExportResponse.status() === 200, '已应用筛选可导出');
    const appliedExport = new URL(appliedExportResponse.url()).searchParams;
    check(appliedExport.get('from') === shownFrom && appliedExport.get('to') === shownTo, '已应用的 7 天筛选进入导出范围');
    await clear.click();
    await summary.getByText('共 27 条请求').waitFor();
    check(await allInputsEmpty(), '清除后 7 天草稿时间已清空');
    check(await clear.count() === 0, '清除后不再显示清除筛选');
    check(noFilters(usageRequests[usageRequests.length - 1]), '清除后用量请求不带 7 天筛选条件');
  }

  // AC-3：按请求 ID 缩小到当前租户的 1 条请求，导出只含该行；清除后恢复
  // 该租户完整 27 条并可完整导出，且始终不串入 other 租户。
  const requestID = primary.tenant + '-01';
  await model.fill('');
  await from.fill('');
  await to.fill('');
  await requestId.fill(requestID);
  await submit();
  await summary.getByText('共 1 条请求').waitFor();
  await capture();
  check(usageRequests[usageRequests.length - 1].get('request_id') === requestID, '按 Request ID 筛选生效');
  check(usageRequests[usageRequests.length - 1].get('tenant') === primary.tenant, '筛选仍限定当前租户');
  if (!other) check(await clear.count() === 0, '缺少第二个隔离租户时仅允许旧基线继续取证');
  check(await clear.count() === 1, '已应用筛选后出现清除筛选');
  await assertClearOperable('筛选结果下');
  const filteredRows = parseExportRows(await exportCSV());
  const filteredCsvParams = exportRequests[exportRequests.length - 1];
  check(filteredCsvParams.get('request_id') === requestID && filteredCsvParams.get('tenant') === primary.tenant, '筛选导出请求带已应用条件与当前租户');
  check(filteredRows.length === 1, '筛选导出仅包含 1 行');
  check(filteredRows[0].id === requestID, '筛选导出行为命中的请求');
  check(filteredRows[0].tenant_id === primary.tenant, '筛选导出行属于当前租户');

  await clear.click();
  await summary.getByText('共 27 条请求').waitFor();
  check(await allInputsEmpty(), '清除后全部输入框已清空');
  check(await clear.count() === 0, '清除后不再显示清除筛选');
  check((await page.locator('#page-title').textContent()) === '用量分析', '清除后仍停留在用量分析页');
  check((await page.getByLabel('当前租户').inputValue()) === primary.tenant, '清除后当前租户不变');
  const afterClear = usageRequests[usageRequests.length - 1];
  check(afterClear.get('tenant') === primary.tenant, '清除后仍按当前租户查询');
  check(noFilters(afterClear), '清除后用量请求不带任何旧筛选条件');

  const fullCsv = await exportCSV();
  const fullRows = parseExportRows(fullCsv);
  const fullExportParams = exportRequests[exportRequests.length - 1];
  check(noFilters(fullExportParams) && fullExportParams.get('tenant') === primary.tenant, '清除后导出请求无旧筛选且保留当前租户');
  check(fullRows.length === 27, '清除后完整导出包含当前租户全部 27 条请求');
  check(fullRows.every(row => row.tenant_id === primary.tenant), '完整导出行全部属于当前租户');
  check(fullRows.some(row => row.id === requestID), '完整导出包含当前租户命中的请求');
  if (other) {
    check(!fullCsv.includes(other.tenant) && !filteredRows.some(row => row.tenant_id === other.tenant), '筛选与完整导出不串入其他租户');
  }

  // AC-2：零结果时清除仍在结果区外可见可点，清除后恢复未筛选合计与明细。
  await requestId.fill('missing-request-id');
  await submit();
  await summary.getByText('当前筛选范围无请求，无法计算合计。').waitFor();
  await capture();
  await assertClearOperable('零结果时');
  await clear.click();
  await summary.getByText('共 27 条请求').waitFor();
  check(await summary.getByText('当前筛选范围无请求，无法计算合计。').count() === 0, '零结果清除后旧空结果被未筛选合计替换');
  await page.locator('#content tbody tr').filter({hasText: '显示模型 01'}).first().waitFor();
  check(await allInputsEmpty(), '零结果清除后全部输入框已清空');
  check(await clear.count() === 0, '零结果清除后不再显示清除筛选');
  check((await page.locator('#page-title').textContent()) === '用量分析', '零结果清除后仍停留在用量分析页');
  check((await page.getByLabel('当前租户').inputValue()) === primary.tenant, '零结果清除后当前租户不变');
  const afterZeroClear = usageRequests[usageRequests.length - 1];
  check(afterZeroClear.get('tenant') === primary.tenant && noFilters(afterZeroClear), '零结果清除后以空筛选重读当前租户');

  // AC-2：已应用请求 ID + 非法时间触发 400 报错时，清除按钮在错误区之外，
  // 同时丢弃额外未提交草稿并恢复未筛选合计。
  await requestId.fill(requestID);
  await from.fill('not-a-time');
  await submit();
  await page.locator('#content').getByText(/读取失败：时间筛选无效/).waitFor();
  await model.fill('extra-draft');
  await capture();
  await assertClearOperable('非法时间报错时');
  check(await clear.evaluate(element => element.closest('.error') === null), '报错时清除筛选位于错误区之外');
  check((await from.inputValue()) === 'not-a-time', '非法时间值保留在可编辑表单中');
  await clear.click();
  await summary.getByText('共 27 条请求').waitFor();
  check(await page.locator('#content').getByText(/读取失败：/).count() === 0, '清除后旧的非法时间报错消失');
  check(await allInputsEmpty(), '非法时间报错清除后含额外草稿的输入全部清空');
  check(await clear.count() === 0, '非法时间报错清除后不再显示清除筛选');
  check((await page.locator('#page-title').textContent()) === '用量分析', '非法时间报错清除后仍停留在用量分析页');
  check((await page.getByLabel('当前租户').inputValue()) === primary.tenant, '非法时间报错清除后当前租户不变');
  const afterErrorClear = usageRequests[usageRequests.length - 1];
  check(afterErrorClear.get('tenant') === primary.tenant && noFilters(afterErrorClear), '非法时间报错清除后以空筛选重读当前租户');

  // ---- 按应用 Key 对账（AC-1～AC-4） ----
  const keyPrimary = await seedUsageKeys();
  const keyOther = await seedUsageKeys();
  const moneyText = micro => {
    const amount = BigInt(String(micro));
    const negative = amount < 0n;
    const absolute = negative ? -amount : amount;
    return `${negative ? '-' : ''}${absolute / 1000000n}.${String(absolute % 1000000n).padStart(6, '0')} USD`;
  };
  const TOTALS_FIELDS = ['requests', 'fee_micro_usd', 'cost_micro_usd', 'reserved_micro_usd', 'pending', 'confirmed_requests', 'pending_requests', 'not_charged_requests', 'zero_fee_requests'];
  const KEY_ITEM_FIELDS = ['key_id', 'name', 'key_status', ...TOTALS_FIELDS];
  const waitUsage = predicate => page.waitForResponse(response => {
    const url = new URL(response.url());
    return response.request().method() === 'GET' && url.pathname === '/admin/api/usage' && predicate(url.searchParams, response);
  });
  const readUsage = async response => {
    const text = await response.text();
    let body = null;
    try { body = JSON.parse(text); } catch {}
    return {status: response.status(), params: new URL(response.url()).searchParams, text, body};
  };
  const assertKeyPayload = (response, label) => {
    check(response.status === 200, `${label}返回 200`);
    check(response.body?.group_by === 'key', `${label}回显 group_by=key`);
    check(!!response.body?.items && Array.isArray(response.body.items), `${label}包含 items`);
    check(!!response.body?.unknown_key, `${label}包含 unknown_key`);
    check(!response.text.includes('"digest"') && !response.text.includes('"hint"') && !response.text.includes('"secret"') && !response.text.includes('mr_'), `${label}响应不含密钥派生字段`);
    check(Object.keys(response.body).sort().join(',') === ['applied_time', 'currency', 'group_by', 'items', 'totals', 'unknown_is_not_zero', 'unknown_key'].sort().join(','), `${label}顶层字段固定`);
    const sums = Object.fromEntries(TOTALS_FIELDS.map(name => [name, 0n]));
    for (const item of response.body.items) {
      check(Object.keys(item).sort().join(',') === [...KEY_ITEM_FIELDS].sort().join(','), `${label}行字段固定且不含凭据`);
      for (const name of TOTALS_FIELDS) sums[name] += BigInt(String(item[name]));
    }
    for (const name of TOTALS_FIELDS) {
      check(sums[name].toString() === BigInt(String(response.body.totals[name])).toString(), `${label}各行相加等于合计 ${name}`);
      check(response.body.unknown_key[name] !== undefined, `${label} unknown_key 含 ${name}`);
    }
  };
  const expectedRows = new Map(keyPrimary.rows.map(row => [row.key_id, row]));
  const groupModel = page.getByRole('button', {name: '按模型', exact: true});
  const groupKey = page.getByRole('button', {name: '按应用 Key', exact: true});
  const undoKey = page.getByRole('button', {name: '撤销按 Key 筛选', exact: true});
  const listSearch = page.getByLabel('搜索当前列表');
  const keyInput = page.getByLabel('Key ID', {exact: true});
  const selectKeyTenant = async (tenant, label) => {
    const pending = waitUsage(params => (params.get('tenant') || '') === tenant);
    await page.locator('#tenant').selectOption(tenant);
    await page.waitForFunction(id => (new URLSearchParams(location.hash.split('?')[1] || '').get('tenant') || '') === id, tenant);
    const response = await readUsage(await pending);
    check(response.status === 200, `${label}切换租户读取成功`);
    return response;
  };
  const searchKeyRow = async keyID => {
    await listSearch.fill(keyID);
    const row = page.locator('#content tbody tr').filter({hasText: keyID});
    await row.first().waitFor();
    return row.first();
  };

  // 选定主夹具租户：默认仍按模型查看，新增分组开关可用。
  await selectKeyTenant(keyPrimary.tenant, '主夹具');
  await nav('用量分析');
  await summary.getByText(`共 ${keyPrimary.totals.requests} 条请求`).waitFor();
  check(await groupModel.isVisible() && await groupKey.isVisible(), '用量分析显示按模型/按应用 Key 分组开关');
  check(await groupModel.getAttribute('aria-pressed') === 'true', '默认按模型查看');
  for (const button of [groupModel, groupKey]) {
    const box = await button.boundingBox();
    check(!!box && box.x >= 0 && box.x + box.width <= width, '分组按钮位于视口内可操作');
  }

  const keyFirstPromise = waitUsage(params => params.get('tenant') === keyPrimary.tenant && params.get('group_by') === 'key');
  await groupKey.click();
  const keyFirst = await readUsage(await keyFirstPromise);
  assertKeyPayload(keyFirst, '主租户按Key');
  await summary.getByText('分组方式：按应用 Key（Key ID 为稳定归属，名称取自当前配置）。').waitFor();
  check(keyFirst.body.items.length === keyPrimary.rows.length, '服务端返回全部 Key 行（含翻页外）');
  for (const item of keyFirst.body.items) {
    const expected = expectedRows.get(item.key_id);
    check(!!expected, '返回行属于夹具 Key ID');
    for (const name of KEY_ITEM_FIELDS) {
      check(String(item[name]) === String(expected[name]), `服务端行 ${item.key_id} 字段 ${name} 与夹具一致`);
    }
  }
  for (const name of TOTALS_FIELDS) {
    check(String(keyFirst.body.totals[name]) === String(keyPrimary.totals[name]), `服务端合计 ${name} 与夹具一致`);
  }
  const summaryKeyText = await summary.textContent();
  for (const expected of [
    `共 ${keyPrimary.totals.requests} 条请求`,
    `已确认租户费合计 ${moneyText(keyPrimary.totals.fee_micro_usd)}`,
    `已确认供应商成本合计 ${moneyText(keyPrimary.totals.cost_micro_usd)}`,
    `保守预留（非实际费用）${moneyText(keyPrimary.totals.reserved_micro_usd)}`,
    `已定稿 ${keyPrimary.totals.confirmed_requests} · 待确认/未知 ${keyPrimary.totals.pending_requests} · 未计费 ${keyPrimary.totals.not_charged_requests}`,
    `其中真实零费用 ${keyPrimary.totals.zero_fee_requests} 条`,
  ]) {
    check(summaryKeyText.includes(expected), `按Key顶部合计显示「${expected}」`);
  }
  check(summaryKeyText.includes('存在待确认记录：上述已确认合计不是最终总额。'), '按Key待确认提示可见');
  await capture();

  // 33 行分两页；翻页和表内搜索都不改变服务端合计。
  await page.locator('#content').getByText(`第1组 · 共${keyPrimary.rows.length}项`).waitFor();
  check(await page.locator('#content tbody tr').count() === 25, '按Key表格首组 25 行');
  const summaryBeforePage = await summary.textContent();
  await page.getByRole('button', {name: '下一组', exact: true}).click();
  await page.locator('#content').getByText(`第2组 · 共${keyPrimary.rows.length}项`).waitFor();
  check(await summary.textContent() === summaryBeforePage, '翻页不改变顶部合计');
  await capture();
  await listSearch.fill('同名应用');
  await page.locator('#content tbody tr').filter({hasText: '同名应用'}).first().waitFor();
  check(await page.locator('#content tbody tr').count() === 2, '同名不同 Key 分成两行');
  const sameRows = await page.locator('#content tbody tr').filter({hasText: '同名应用'}).allTextContents();
  const sameA = keyPrimary.rows.find(row => row.key_id.endsWith('-same-a'));
  const sameB = keyPrimary.rows.find(row => row.key_id.endsWith('-same-b'));
  check(sameRows.some(text => text.includes(sameA.key_id) && text.includes('已启用') && text.includes('0.000100 USD')), '同名应用 A 名称/ID/费用正确');
  check(sameRows.some(text => text.includes(sameB.key_id) && text.includes('已启用') && text.includes('0.000200 USD')), '同名应用 B 名称/ID/费用正确');
  check(await summary.textContent() === summaryBeforePage, '表内搜索不改变顶部合计');

  const rotatedRow = keyPrimary.rows.find(row => row.key_id.endsWith('-rotated'));
  let rowText = await (await searchKeyRow(rotatedRow.key_id)).textContent();
  check(rowText.includes('轮换应用') && rowText.includes('过渡中') && rowText.includes('0.000700 USD'), '轮换前后请求归入同一 Key 行');
  for (const expectation of [
    {suffix: '-disabled', name: '停用应用', status: '已停用', fee: '0.000050 USD'},
    {suffix: '-revoked', name: '撤销应用', status: '已撤销', fee: '0.000060 USD'},
    {suffix: '-expired', name: '过期应用', status: '已过期', fee: '0.000070 USD'},
  ]) {
    const keyRow = keyPrimary.rows.find(row => row.key_id.endsWith(expectation.suffix));
    rowText = await (await searchKeyRow(keyRow.key_id)).textContent();
    check(rowText.includes(expectation.name) && rowText.includes(expectation.status) && rowText.includes(expectation.fee), `停用/撤销/过期历史保留 ${expectation.suffix}`);
  }
  const pendingRow = keyPrimary.rows.find(row => row.key_id.endsWith('-pending'));
  rowText = await (await searchKeyRow(pendingRow.key_id)).textContent();
  check(rowText.includes('待确认应用') && rowText.includes('非最终，含待确认') && rowText.includes('0.000777 USD'), '待确认行显示保守预留与非最终标记');
  const zeroRow = keyPrimary.rows.find(row => row.key_id.endsWith('-zero'));
  rowText = await (await searchKeyRow(zeroRow.key_id)).textContent();
  check(rowText.includes('零费用应用') && rowText.includes('0.000000 USD') && !rowText.includes('非最终'), '已确认真实零费用与待确认可分辨');
  const bigRow = keyPrimary.rows.find(row => row.key_id.endsWith('-big'));
  rowText = await (await searchKeyRow(bigRow.key_id)).textContent();
  check(rowText.includes('大额应用') && rowText.includes(moneyText(bigRow.fee_micro_usd)), '超 2^53 金额精确显示');
  // 缺失配置与未知行不在租户范围；租户范围搜索不到缺失 Key ID。
  await listSearch.fill(keyPrimary.missing_key_id);
  await page.locator('#content').getByText('当前范围暂无数据').waitFor();
  check(await page.locator('#content tbody tr').count() === 0, '租户范围不含缺失配置的 Key 行');
  await listSearch.fill('');
  await page.locator('#content').getByText(/共\d+项/).waitFor();

  // 切换分组本身不改变导出集合；按模型导出与按 Key 导出一致。
  const keyExportCsv = await exportCSV();
  const keyExportRows = parseExportRows(keyExportCsv);
  const keyExportParams = exportRequests[exportRequests.length - 1];
  check(keyExportRows.length === keyPrimary.totals.requests, '按Key分组时导出为当前租户全部请求明细');
  check(keyExportParams.get('tenant') === keyPrimary.tenant && !keyExportParams.get('group_by'), '按Key导出不携带 group_by 且保持当前租户');
  const modelSwitch = waitUsage(params => params.get('tenant') === keyPrimary.tenant && !params.get('group_by'));
  await groupModel.click();
  const modelSwitchResponse = await readUsage(await modelSwitch);
  check(modelSwitchResponse.status === 200 && modelSwitchResponse.body.group_by === 'model', '切回按模型沿用同一租户条件');
  await summary.getByText('分组方式：按应用 Key（Key ID 为稳定归属，名称取自当前配置）。').waitFor({state: 'detached'});
  const modelExportCsv = await exportCSV();
  check(modelExportCsv === keyExportCsv, '切换分组不改变导出行列与范围');
  const keyAgain = waitUsage(params => params.get('tenant') === keyPrimary.tenant && params.get('group_by') === 'key');
  await groupKey.click();
  await keyAgain;

  // 从确定归属的一行按 Key 筛选并撤销；筛选期间导出按已应用条件缩小。
  let row = await searchKeyRow(sameA.key_id);
  const filterResponse = waitUsage(params => params.get('tenant') === keyPrimary.tenant && params.get('group_by') === 'key' && params.get('key') === sameA.key_id);
  await row.getByRole('button', {name: '按此 Key 筛选', exact: true}).click();
  const filteredKey = await readUsage(await filterResponse);
  assertKeyPayload(filteredKey, '按Key筛选');
  check(filteredKey.body.items.length === 1 && filteredKey.body.items[0].key_id === sameA.key_id, '行筛选后只返回该 Key 行');
  check(Number(filteredKey.body.totals.requests) === 1 && filteredKey.body.totals.fee_micro_usd === '100', '行筛选后合计为点击行范围');
  await summary.getByText('共 1 条请求').waitFor();
  check((await summary.textContent()).includes('已确认租户费合计 0.000100 USD'), '行筛选后界面合计更新为该 Key');
  check(await keyInput.inputValue() === sameA.key_id, '行筛选写入 Key ID 已应用条件');
  check(await undoKey.isVisible(), '行筛选后显示撤销按钮');
  await capture();
  const filteredCsv = parseExportRows(await exportCSV());
  const filteredExportParams = exportRequests[exportRequests.length - 1];
  check(filteredCsv.length === 1 && filteredCsv[0].key_id === sameA.key_id, '行筛选生效后导出按已应用 Key 缩小');
  check(filteredExportParams.get('key') === sameA.key_id && !filteredExportParams.get('group_by'), '行筛选导出带已应用 Key 且不带 group_by');
  const undoResponse = waitUsage(params => params.get('tenant') === keyPrimary.tenant && params.get('group_by') === 'key' && !params.get('key'));
  await undoKey.click();
  const undone = await readUsage(await undoResponse);
  assertKeyPayload(undone, '撤销按Key筛选');
  await summary.getByText(`共 ${keyPrimary.totals.requests} 条请求`).waitFor();
  check(await keyInput.inputValue() === '', '撤销后 Key ID 条件恢复为空');
  check(await undoKey.count() === 0, '撤销后不再显示撤销按钮');

  // 其他已应用条件在行筛选与撤销中被保留。
  await model.fill('governed');
  const appliedModel = waitUsage(params => params.get('model') === 'governed' && params.get('group_by') === 'key');
  await page.getByRole('button', {name: '筛选', exact: true}).click();
  await readUsage(await appliedModel);
  await summary.getByText(`共 ${keyPrimary.totals.requests} 条请求`).waitFor();
  row = await searchKeyRow(sameA.key_id);
  const combined = waitUsage(params => params.get('model') === 'governed' && params.get('key') === sameA.key_id && params.get('group_by') === 'key');
  await row.getByRole('button', {name: '按此 Key 筛选', exact: true}).click();
  await readUsage(await combined);
  await summary.getByText('共 1 条请求').waitFor();
  const combinedUndo = waitUsage(params => params.get('model') === 'governed' && !params.get('key') && params.get('group_by') === 'key');
  await undoKey.click();
  const combinedUndone = await readUsage(await combinedUndo);
  check(combinedUndone.params.get('model') === 'governed', '撤销仅恢复 Key 条件并保留其他已应用条件');
  check(combinedUndone.body.totals.requests === keyPrimary.totals.requests, '撤销后恢复点击前完整范围合计');
  const clearedFilters = waitUsage(params => params.get('tenant') === keyPrimary.tenant && !params.get('model') && params.get('group_by') === 'key');
  await clear.click();
  await readUsage(await clearedFilters);
  await summary.getByText(`共 ${keyPrimary.totals.requests} 条请求`).waitFor();
  check(await model.inputValue() === '', '清除筛选清空已应用条件');

  // AC-4：切换租户只显示新租户，分组重置为按模型且旧租户 Key 行不残留。
  const switched = await selectKeyTenant(keyOther.tenant, '次夹具');
  check(!switched.params.get('group_by'), '切换租户重置分组为按模型');
  check(await keyInput.inputValue() === '' && await undoKey.count() === 0, '切换租户清空 Key 条件与撤销');
  await summary.getByText(`共 ${keyOther.totals.requests} 条请求`).waitFor();
  const otherKeySeed = keyOther.rows.find(row => row.key_id.endsWith('-same-a'));
  const primaryKeySeed = keyPrimary.rows.find(row => row.key_id.endsWith('-same-a'));
  const otherKeyResponse = waitUsage(params => params.get('tenant') === keyOther.tenant && params.get('group_by') === 'key');
  await groupKey.click();
  const otherPayload = await readUsage(await otherKeyResponse);
  assertKeyPayload(otherPayload, '次租户按Key');
  const otherIDs = new Set(keyOther.rows.map(row => row.key_id));
  const primaryIDs = new Set(keyPrimary.rows.map(row => row.key_id));
  check(otherPayload.body.items.every(item => otherIDs.has(item.key_id)), '次租户响应只含该租户 Key 行');
  check(otherPayload.body.items.every(item => !primaryIDs.has(item.key_id)), '次租户响应不残留主租户 Key 行');
  await summary.getByText(`共 ${keyOther.totals.requests} 条请求`).waitFor();
  row = await searchKeyRow(otherKeySeed.key_id);
  check((await row.textContent()).includes(otherKeySeed.key_id) && (await row.textContent()).includes('同名应用'), '界面显示次租户 Key 行');
  check((await summary.textContent()).includes(moneyText(keyOther.totals.fee_micro_usd)), '界面合计为次租户数据');
  await listSearch.fill(primaryKeySeed.key_id);
  await page.locator('#content').getByText('当前范围暂无数据').waitFor();
  check(await page.locator('#content tbody tr').count() === 0, '界面不残留主租户 Key 行');
  await listSearch.fill('');

  // 失败时结果区只保留错误与重试，不继续显示旧范围结果；修正后恢复。
  await selectKeyTenant(keyPrimary.tenant, '回到主夹具');
  await summary.getByText(`共 ${keyPrimary.totals.requests} 条请求`).waitFor();
  const backKey = waitUsage(params => params.get('tenant') === keyPrimary.tenant && params.get('group_by') === 'key');
  await groupKey.click();
  await readUsage(await backKey);
  await summary.getByText('分组方式：按应用 Key（Key ID 为稳定归属，名称取自当前配置）。').waitFor();
  await from.fill('not-a-time');
  const failure = waitUsage(params => params.get('tenant') === keyPrimary.tenant && params.get('group_by') === 'key' && params.get('from') === 'not-a-time');
  await page.getByRole('button', {name: '筛选', exact: true}).click();
  const failedResponse = await readUsage(await failure);
  check(failedResponse.status === 400, '非法时间返回 400');
  await page.locator('#content').getByText(/读取失败：时间筛选无效/).waitFor();
  check(await summary.count() === 0, '失败时不显示旧范围合计');
  check(await page.locator('#content tbody tr').count() === 0, '失败时不显示旧范围行');
  check(await from.inputValue() === 'not-a-time' && await groupKey.isVisible(), '失败时筛选表单与分组控件仍可修正');
  await capture();
  const recovered = waitUsage(params => params.get('tenant') === keyPrimary.tenant && params.get('group_by') === 'key' && !params.get('from'));
  await clear.click();
  await readUsage(await recovered);
  await summary.getByText(`共 ${keyPrimary.totals.requests} 条请求`).waitFor();
  check(await page.locator('#content').getByText(/读取失败：/).count() === 0, '修正清除后错误消失并恢复当前范围');
  check(await page.locator('#content').getByText(`第1组 · 共${keyPrimary.rows.length}项`).count() === 1, '恢复后按Key行重新显示');

  // 平台管理员全部租户范围：缺失配置与未知归属单列且不丢金额。
  const allTenants = await selectKeyTenant('', '全部租户');
  check(allTenants.status === 200, '平台全部租户读取成功');
  const allKey = waitUsage(params => !params.get('tenant') && params.get('group_by') === 'key');
  await groupKey.click();
  const allPayload = await readUsage(await allKey);
  assertKeyPayload(allPayload, '全部租户按Key');
  await summary.getByText('分组方式：按应用 Key（Key ID 为稳定归属，名称取自当前配置）。').waitFor();
  row = await searchKeyRow(keyPrimary.missing_key_id);
  rowText = await row.textContent();
  check(rowText.includes('记录缺失') && rowText.includes(keyPrimary.missing_key_id), '配置缺失的 Key ID 成行且只标记录缺失');
  check(!rowText.includes('同名应用'), '配置缺失行不猜测名称');
  await listSearch.fill('unknown');
  const unknownRow = page.locator('#content tbody tr').filter({hasText: '归属未知'});
  await unknownRow.first().waitFor();
  rowText = await unknownRow.first().textContent();
  check(rowText.includes('归属未知') && !rowText.includes(keyPrimary.missing_key_id), '未知归属单列且不展示 Key ID/名称');
  check(await unknownRow.first().getByRole('button', {name: '按此 Key 筛选', exact: true}).count() === 0, '未知行不提供按 Key 筛选');
  check((await summary.textContent()).includes('应用 Key 归属未知：'), '全部租户摘要解释未知归属行');
  await listSearch.fill('');
  await capture();
};
