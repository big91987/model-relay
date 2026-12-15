// 调用日志「清除筛选」：已应用条件时一键清空并重读，覆盖零结果、
// 非法时间报错恢复、未提交/空白输入不提供清除操作，以及 1280/390 可操作性。
export default async ({page, nav, width, capture, check}) => {
  const recordRequests = [];
  const exportRequests = [];
  page.on('request', request => {
    const url = new URL(request.url());
    if (request.method() === 'GET' && url.pathname === '/admin/api/workspace/requests') {
      recordRequests.push(url.searchParams);
    }
    if (request.method() === 'GET' && url.pathname === '/admin/api/workspace/requests/export') {
      exportRequests.push(url.searchParams);
    }
  });

  // 建立一个明确的当前租户，用于确认清除筛选只改变条件与页码。
  await nav('租户与成员');
  await page.getByRole('button', {name: '创建租户', exact: true}).click();
  await page.getByLabel('租户名称').fill('Focus Records ' + width);
  const created = page.waitForResponse(response => {
    const url = new URL(response.url());
    return response.request().method() === 'POST' && url.pathname === '/admin/api/tenants';
  });
  await page.getByRole('button', {name: '保存', exact: true}).click();
  const tenant = (await (await created).json()).id;
  await page.locator('#notice').filter({hasText: '写入已确认；当前范围已更新。'}).waitFor();
  await page.getByLabel('当前租户').selectOption(tenant);
  check(await page.getByLabel('当前租户').inputValue() === tenant, '当前租户已选定');

  await nav('调用日志');
  const empty = page.locator('#content .empty');
  const clear = page.getByRole('button', {name: '清除筛选', exact: true});
  const requestId = page.getByLabel('Request ID');
  const submit = async () => {
    const response = page.waitForResponse(candidate => {
      const url = new URL(candidate.url());
      return candidate.request().method() === 'GET' && url.pathname === '/admin/api/workspace/requests';
    });
    await page.getByRole('button', {name: '筛选', exact: true}).click();
    await response;
  };
  const noFilters = params => ['model', 'key', 'state', 'request_id', 'from', 'to'].every(name => !params.get(name));

  await empty.waitFor();
  check(await page.getByLabel('当前租户').inputValue() === tenant, '调用日志保持当前租户范围');
  check(await clear.count() === 0, '进入调用日志时没有已应用条件，不显示清除筛选');
  await requestId.fill('draft-request-id');
  check(await clear.count() === 0, '未提交的表单输入不提供清除筛选');
  await requestId.fill('   ');
  await submit();
  await page.waitForFunction(() => document.querySelector('#content .empty')?.textContent === '当前范围暂无数据');
  check(await clear.count() === 0, '仅提交空白不提供清除筛选');
  check(recordRequests[recordRequests.length - 1].get('request_id') === '', '空白提交按未填写发送');

  await requestId.fill('missing-request-id');
  await submit();
  await page.getByText('未找到该 Request ID 对应的请求，请确认 ID 完整无误').waitFor();
  check(await clear.isVisible(), '已应用筛选后出现清除筛选');
  const box = await clear.boundingBox();
  check(!!box && box.x >= 0 && box.x + box.width <= width, '清除筛选在视口内无需横向滚动即可操作');
  check(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), '清除筛选不引入页面横向滚动');
  await capture();
  await clear.click();
  await page.getByText('当前范围暂无数据').waitFor();
  check((await requestId.inputValue()) === '', '清除后输入框已清空');
  check(await clear.count() === 0, '清除后不再显示清除筛选');
  check((await page.locator('#page-title').textContent()) === '调用日志', '清除后仍停留在调用日志页');
  check((await page.getByLabel('当前租户').inputValue()) === tenant, '清除后当前租户不变');
  const afterClear = recordRequests[recordRequests.length - 1];
  check(afterClear.get('page') === '1', '清除后回到第 1 页');
  check(afterClear.get('tenant') === tenant, '清除后仍按当前租户查询');
  check(noFilters(afterClear), '清除后请求不带任何旧筛选条件');

  // 非法时间报错时清除操作不受结果区错误影响，清除后旧错误消失。
  await page.getByLabel('起始UTC时间').fill('not-a-time');
  await submit();
  await page.locator('#content').getByText(/读取失败：时间筛选无效/).waitFor();
  check(await clear.isVisible(), '非法时间报错时清除筛选仍可见');
  check(await clear.isEnabled(), '非法时间报错时清除筛选可点击');
  await clear.click();
  await page.getByText('当前范围暂无数据').waitFor();
  check(await page.locator('#content').getByText(/读取失败：/).count() === 0, '清除后旧的时间报错消失');
  check((await page.getByLabel('起始UTC时间').inputValue()) === '', '清除后起始UTC时间字段已清空');
  const afterErrorClear = recordRequests[recordRequests.length - 1];
  check(afterErrorClear.get('page') === '1', '报错后清除回到第 1 页');
  check(afterErrorClear.get('tenant') === tenant, '报错后清除保持当前租户');
  check(noFilters(afterErrorClear), '报错后清除以空筛选重新请求');
  check(await clear.count() === 0, '报错清除后不再显示清除筛选');

  // 最近时间范围快捷项：只填本地草稿、保留其他字段、不触发查询，也不让
  // 已应用筛选语义（清除筛选）被草稿污染。先取证再断言以配对修前/修后图。
  const quickOne = page.getByRole('button', {name: '最近 1 小时', exact: true});
  const quickDay = page.getByRole('button', {name: '最近 24 小时', exact: true});
  const quickWeek = page.getByRole('button', {name: '最近 7 天', exact: true});
  const fromField = page.getByLabel('起始UTC时间');
  const toField = page.getByLabel('截止UTC时间');
  await page.getByLabel('Request ID').fill('draft-keep');
  await page.getByLabel('终态').fill('success');
  await capture();
  const requestsBeforeQuick = recordRequests.length;
  const hasQuick = await quickOne.count() === 1 && await quickDay.count() === 1;
  const hasWeek = await quickWeek.count() === 1;
  if (hasQuick) await quickOne.click();
  await capture();
  if (hasWeek) await quickWeek.click();
  await capture();

  check(hasQuick, '调用日志页显示最近 1 小时与最近 24 小时快捷项');
  check(hasWeek, '调用日志页显示最近 7 天快捷项');
  check(await quickOne.getAttribute('type') === 'button' && await quickDay.getAttribute('type') === 'button' && await quickWeek.getAttribute('type') === 'button', '快捷项为 type=button 不提交表单');
  const quickFrom = await fromField.inputValue();
  const quickTo = await toField.inputValue();
  check(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(quickFrom) && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(quickTo), '调用日志快捷项使用 UTC 秒级格式');
  check((Date.parse(quickTo) - Date.parse(quickFrom)) / 1000 === 604800, '调用日志最近 7 天严格相差 604800 秒');
  check(Math.abs(Date.parse(quickTo) - Date.now()) < 120000, '调用日志最近 7 天终点为本次操作时刻附近');
  check(await page.getByLabel('Request ID').inputValue() === 'draft-keep' && await page.getByLabel('终态').inputValue() === 'success', '快捷填充保留其他草稿字段');
  check(recordRequests.length === requestsBeforeQuick, '快捷填充不发起查询请求');
  check(await clear.count() === 0, '快捷草稿不显示清除筛选');
  if (hasWeek) await quickOne.click();
  const hourFrom = await fromField.inputValue();
  const hourTo = await toField.inputValue();
  check((Date.parse(hourTo) - Date.parse(hourFrom)) / 1000 === 3600, '调用日志最近 1 小时严格相差 3600 秒');
  if (hasWeek) await quickDay.click();
  check((Date.parse(await toField.inputValue()) - Date.parse(await fromField.inputValue())) / 1000 === 86400, '调用日志最近 24 小时严格相差 86400 秒');
  if (hasWeek) await quickWeek.click();
  check((Date.parse(await toField.inputValue()) - Date.parse(await fromField.inputValue())) / 1000 === 604800, '调用日志最近 7 天仍精确为 168 小时');
  check(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), '快捷项不引入页面横向滚动');
  for (const button of [quickOne, quickDay, quickWeek]) {
    const buttonBox = await button.boundingBox();
    check(!!buttonBox && buttonBox.x >= 0 && buttonBox.x + buttonBox.width <= width, '快捷项位于视口内可操作');
  }

  // 未提交的 7 天草稿不改变导出范围；提交按界面显示时间查询；清除筛选恢复原行为。
  if (hasWeek) {
    await page.getByLabel('Request ID').fill('');
    await page.getByLabel('终态').fill('');
    await quickWeek.click();
    const weekFrom = await fromField.inputValue();
    const weekTo = await toField.inputValue();
    check(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(weekFrom) && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(weekTo), '7 天草稿使用 UTC 秒级格式');
    check((Date.parse(weekTo) - Date.parse(weekFrom)) / 1000 === 604800, '7 天草稿严格相差 168 小时');
    const waitExport = () => page.waitForResponse(response => {
      const url = new URL(response.url());
      return response.request().method() === 'GET' && url.pathname === '/admin/api/workspace/requests/export';
    });
    const draftExportResponse = await Promise.all([
      waitExport(),
      page.getByRole('button', {name: '导出筛选', exact: true}).click(),
    ]).then(([response]) => response);
    check(draftExportResponse.status() === 200, '未提交草稿仍可导出');
    const draftExport = new URL(draftExportResponse.url()).searchParams;
    check(!draftExport.get('from') && !draftExport.get('to'), '未提交的 7 天草稿不进入导出范围');
    await submit();
    const applied = recordRequests[recordRequests.length - 1];
    check(applied.get('from') === weekFrom && applied.get('to') === weekTo, '提交后按界面显示的 7 天时间查询');
    await clear.waitFor();
    check(await clear.isVisible(), '已应用 7 天筛选后出现清除筛选');
    const appliedExportResponse = await Promise.all([
      waitExport(),
      page.getByRole('button', {name: '导出筛选', exact: true}).click(),
    ]).then(([response]) => response);
    check(appliedExportResponse.status() === 200, '已应用筛选可导出');
    const appliedExport = new URL(appliedExportResponse.url()).searchParams;
    check(appliedExport.get('from') === weekFrom && appliedExport.get('to') === weekTo, '已应用的 7 天筛选进入导出范围');
    await clear.click();
    await page.getByText('当前范围暂无数据').waitFor();
    check((await fromField.inputValue()) === '' && (await toField.inputValue()) === '', '清除后 7 天草稿时间已清空');
    check(await clear.count() === 0, '清除后不再显示清除筛选');
    check(noFilters(recordRequests[recordRequests.length - 1]), '清除后请求不带 7 天筛选条件');
  }
};
