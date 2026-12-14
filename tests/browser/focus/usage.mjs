// 用量分析筛选表单的最近时间范围快捷项：仅在本地草稿填入精确 UTC 的
// 1 小时/24 小时范围、保留其他草稿字段、不触发查询，并覆盖 1280/390 可操作性。
export default async ({page, nav, width, capture, check}) => {
  const usageRequests = [];
  page.on('request', request => {
    const url = new URL(request.url());
    if (request.method() === 'GET' && url.pathname === '/admin/api/usage') usageRequests.push(url.searchParams);
  });
  await nav('用量分析');
  const from = page.getByLabel('起始UTC时间');
  const to = page.getByLabel('截止UTC时间');
  await from.waitFor();
  const one = page.getByRole('button', {name: '最近 1 小时', exact: true});
  const day = page.getByRole('button', {name: '最近 24 小时', exact: true});
  const model = page.getByLabel('公共模型');
  await model.fill('keep-draft-model');

  // 同一状态先取证再断言：fill 前与点击后各一张，修前/修后同序列配对。
  await capture();
  const requestsBefore = usageRequests.length;
  const hasQuick = await one.count() === 1 && await day.count() === 1;
  if (hasQuick) await one.click();
  await capture();

  check(hasQuick, '用量分析页显示最近 1 小时与最近 24 小时快捷项');
  check(await one.getAttribute('type') === 'button' && await day.getAttribute('type') === 'button', '快捷项为 type=button 不提交表单');
  const oneFrom = await from.inputValue();
  const oneTo = await to.inputValue();
  check(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(oneFrom) && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(oneTo), '最近 1 小时使用 UTC 秒级格式');
  check((Date.parse(oneTo) - Date.parse(oneFrom)) / 1000 === 3600, '最近 1 小时起止严格相差 3600 秒');
  check(Math.abs(Date.parse(oneTo) - Date.now()) < 120000, '最近 1 小时终点为本次操作时刻附近');
  check(await model.inputValue() === 'keep-draft-model', '快捷填充保留其他草稿字段');
  check(usageRequests.length === requestsBefore, '快捷填充不发起查询请求');
  check(await page.getByRole('button', {name: '筛选', exact: true}).isEnabled(), '快捷填充后表单仍可提交');

  if (hasQuick) await day.click();
  const dayFrom = await from.inputValue();
  const dayTo = await to.inputValue();
  check((Date.parse(dayTo) - Date.parse(dayFrom)) / 1000 === 86400, '最近 24 小时起止严格相差 86400 秒');
  check(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), '快捷项不引入页面横向滚动');
  for (const button of [one, day]) {
    const box = await button.boundingBox();
    check(!!box && box.x >= 0 && box.x + box.width <= width, '快捷项位于视口内可操作');
  }
};
