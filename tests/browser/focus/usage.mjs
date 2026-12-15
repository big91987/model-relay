import {readFile} from 'node:fs/promises';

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
};
