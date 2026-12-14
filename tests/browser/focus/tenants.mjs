// 租户与成员页按名称搜索：在隔离真实 Go 服务中用两个测试租户验证
// 名称部分匹配（英文大小写、首尾空白、中文）、空结果与直接清除、原始顺序、
// 已选租户/成员表/邀请记录不受影响，以及 1280/390 视口下无需横向滚动。
export default async ({page, nav, width, capture, check}) => {
  const apiCalls = [];
  page.on('request', request => {
    const url = new URL(request.url());
    if (url.pathname.startsWith('/admin/api/')) apiCalls.push(`${request.method()} ${url.pathname}${url.search}`);
  });

  const firstName = `StarLight 客户 ${width}`;
  const secondName = `星河物流 ${width}`;

  const tenantTable = () => page.getByRole('table').filter({has: page.locator('th', {hasText: /^租户$/})});
  const tenantNames = () => tenantTable().locator('tbody tr td:first-child').allTextContents();
  const memberArea = () => page.getByRole('button', {name: '邀请成员', exact: true}).locator('xpath=following-sibling::*[1]');
  const invitationArea = () => page.locator('#content h2', {hasText: '邀请记录（未发送邮件）'}).locator('xpath=following-sibling::*[1]');
  const areaText = async area => (await area.textContent()) ?? '';
  const searchInput = () => page.getByLabel('按名称搜索租户', {exact: true});
  const clearSearch = () => page.getByRole('button', {name: '清除搜索', exact: true});
  const searchCount = () => page.getByRole('search').getByText(/^匹配 \d+ \/ \d+ 个租户$/);
  const countText = (x, y) => `匹配 ${x} / ${y} 个租户`;
  const expectCount = async (x, y, label) => {
    check(await searchCount().count() === 1, `${label}：搜索区显示计数`);
    check(await searchCount().textContent() === countText(x, y), `${label}：显示「匹配 ${x} / ${y} 个租户」`);
  };
  const countReadable = async label => {
    const count = searchCount();
    check(await count.isVisible(), `${label}：计数可见`);
    const box = await count.boundingBox();
    check(!!box && box.x >= 0 && box.x + box.width <= width, `${label}：计数完整位于视口内`);
    const metrics = await count.evaluate(node => {
      const style = getComputedStyle(node);
      const rect = node.getBoundingClientRect();
      return {
        width: rect.width,
        height: rect.height,
        clippedX: node.scrollWidth > node.clientWidth + 1,
        clippedY: node.scrollHeight > node.clientHeight + 1,
        fontSize: parseFloat(style.fontSize),
        insideButton: !!node.closest('button'),
        insideLabel: !!node.closest('label'),
        tabindex: node.getAttribute('tabindex'),
        role: node.getAttribute('role'),
      };
    });
    check(metrics.width > 0 && metrics.height > 0, `${label}：计数有可读尺寸`);
    check(!metrics.clippedX && !metrics.clippedY, `${label}：计数文字未被截断`);
    check(metrics.fontSize >= 12, `${label}：计数文字字号可读`);
    check(!metrics.insideButton && !metrics.insideLabel && metrics.tabindex === null && metrics.role === null, `${label}：计数为非交互文本`);
    check(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `${label}：计数不引入页面横向滚动`);
  };
  const searchEmptyText = '没有名称匹配的租户，可修改关键词或清除搜索';
  const withinViewport = async locator => {
    const box = await locator.boundingBox();
    return !!box && box.x >= 0 && box.x + box.width <= width;
  };
  const waitReadback = async () => {
    await page.locator('#content').getByText('正在读取当前范围…').waitFor({state: 'hidden'});
  };

  const createTenant = async name => {
    await page.getByRole('button', {name: '创建租户', exact: true}).click();
    await page.getByLabel('租户名称').fill(name);
    const created = page.waitForResponse(response => {
      const url = new URL(response.url());
      return response.request().method() === 'POST' && url.pathname === '/admin/api/tenants';
    });
    await page.getByRole('button', {name: '保存', exact: true}).click();
    const response = await created;
    check(response.status() === 201, `创建测试租户 ${name}`);
    const tenant = await response.json();
    await page.locator('#content').getByText(name, {exact: true}).waitFor();
    await waitReadback();
    return tenant.id;
  };

  await nav('租户与成员');
  check(await page.getByRole('button', {name: '创建租户', exact: true}).isVisible(), '平台管理员可打开创建租户');
  const firstID = await createTenant(firstName);
  const secondID = await createTenant(secondName);

  const firstRow = page.getByRole('row').filter({hasText: firstName});
  await firstRow.getByRole('button', {name: '选择', exact: true}).click();
  await page.waitForFunction(id => document.querySelector('#tenant')?.value === id, firstID);
  await page.getByRole('heading', {name: '当前租户成员', exact: true}).waitFor();
  check(await page.getByLabel('当前租户').inputValue() === firstID, '测试租户已设为当前租户');

  const invitationAccount = `tenant-search-${width}@controlled.example`;
  await page.getByRole('button', {name: '邀请成员', exact: true}).click();
  await page.getByLabel('邮箱账号').fill(invitationAccount);
  const invited = page.waitForResponse(response => {
    const url = new URL(response.url());
    return response.request().method() === 'POST' && url.pathname === `/admin/api/tenants/${firstID}/invitations`;
  });
  await page.getByRole('button', {name: '保存', exact: true}).click();
  check((await invited).status() === 201, '为当前租户创建测试邀请');
  await page.getByRole('button', {name: '关闭编辑'}).click();
  await page.locator('#refresh').click();
  await page.locator('#content').getByText(invitationAccount, {exact: true}).waitFor();
  await waitReadback();

  const initialNames = await tenantNames();
  const membersBefore = await areaText(memberArea());
  const invitationsBefore = await areaText(invitationArea());
  const callsBefore = [...apiCalls];
  check(initialNames.includes(firstName) && initialNames.includes(secondName), '列表包含两个隔离测试租户');
  check(invitationsBefore.includes(invitationAccount), '邀请记录在筛选前可见');

  // Baseline comparison point: identical setup and state before any search
  // assertion, plus the search controls on the candidate.
  await page.evaluate(() => window.scrollTo(0, 0));
  await capture();

  const total = initialNames.length;
  check(await page.getByRole('search').count() === 1, '租户列表旁提供搜索区域');
  check(await searchInput().count() === 1, '租户名称搜索输入框可见');
  check(await clearSearch().isDisabled(), '无关键词时清除搜索不可用');
  check(await invitationArea().getByLabel('搜索当前列表').count() === 1, '邀请记录表保留自身通用搜索');

  // AC-1/AC-3: initial count equals loaded visible tenants; controls keep names.
  await expectCount(total, total, '初始状态');
  await countReadable('初始状态');
  check(await page.getByRole('search').getByRole('searchbox', {name: '按名称搜索租户', exact: true}).count() === 1, '计数不改变搜索框可访问名称');
  check(await page.getByRole('search').getByRole('button', {name: '清除搜索', exact: true}).count() === 1, '计数不改变清除按钮可访问名称');
  check(JSON.stringify(apiCalls) === JSON.stringify(callsBefore), '初始计数不产生 API 请求');

  const expectOnly = (names, expected, label) => {
    check(JSON.stringify(names) === JSON.stringify(expected), label);
  };
  const expectFiltered = (needle, label) => {
    const expected = initialNames.filter(name => name.toLocaleLowerCase().includes(needle));
    return tenantNames().then(names => {
      expectOnly(names, expected, label);
      return names;
    });
  };

  // AC-1: case-insensitive partial match, surrounding whitespace trimmed, order kept.
  await searchInput().fill('  STARLIGHT  ');
  const englishMatches = await expectFiltered('starlight', '英文大小写与首尾空白忽略后只命中对应租户');
  check(englishMatches.length === 1 && englishMatches[0] === firstName, '首字母大写租户名用小写关键词命中');
  check(!englishMatches.includes(secondName), '名称不含关键词的租户被排除');
  await expectCount(englishMatches.length, total, '英文筛选');
  await countReadable('英文筛选');
  check(await searchInput().isVisible() && await searchInput().isEnabled(), '筛选后输入框仍可操作');
  check(await withinViewport(searchInput()), '输入框在视口内无需横向滚动');
  check(await withinViewport(clearSearch()), '清除搜索按钮在视口内无需横向滚动');
  check(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), '筛选结果不引入页面横向滚动');
  check(await clearSearch().isEnabled(), '有关键词时清除搜索可点击');

  await searchInput().fill('星河');
  const chineseMatches = await expectFiltered('星河', '中文关键词只命中中文名称租户');
  check(chineseMatches.length === 1 && chineseMatches[0] === secondName, '中文关键词命中且排除另一租户');
  await expectCount(chineseMatches.length, total, '中文筛选');

  check(await page.getByLabel('当前租户').inputValue() === firstID, '输入关键词不切换当前已选租户');
  check(await areaText(memberArea()) === membersBefore, '输入关键词不改变成员表');
  check(await areaText(invitationArea()) === invitationsBefore, '输入关键词不改变邀请记录');
  await capture();

  // AC-2: zero match shows dedicated copy with a usable clear action.
  await searchInput().fill('no-such-tenant-name');
  await page.getByText(searchEmptyText, {exact: true}).waitFor();
  await expectCount(0, total, '无匹配');
  await countReadable('无匹配');
  check(await tenantTable().count() === 0, '无匹配时租户列表显示空结果而非残留行');
  check(await clearSearch().isVisible() && await clearSearch().isEnabled(), '无匹配时可直接清除关键词');
  check(await withinViewport(clearSearch()), '无匹配时清除按钮在视口内可操作');
  check(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), '空结果不引入页面横向滚动');
  check(await page.getByLabel('当前租户').inputValue() === firstID, '无匹配时不切换当前已选租户');
  check(await areaText(memberArea()) === membersBefore, '无匹配时不改变成员表');
  check(await areaText(invitationArea()) === invitationsBefore, '无匹配时不改变邀请记录');
  check(await page.getByRole('heading', {name: '当前租户成员', exact: true}).isVisible(), '无匹配时成员区域仍在');
  check(await page.getByRole('button', {name: '邀请成员', exact: true}).isVisible(), '无匹配时邀请操作仍可用');
  check(JSON.stringify(apiCalls) === JSON.stringify(callsBefore), '筛选与空结果不产生任何 API 请求');
  await capture();

  await clearSearch().click();
  check((await searchInput().inputValue()) === '', '点击清除后关键词为空');
  expectOnly(await tenantNames(), initialNames, '清除后恢复完整可见租户及原始顺序');
  await expectCount(total, total, '点击清除后');
  check(await page.getByText(searchEmptyText, {exact: true}).count() === 0, '清除后搜索空结果提示消失');
  check(await page.getByLabel('当前租户').inputValue() === firstID, '清除后当前租户不变');
  check(await areaText(memberArea()) === membersBefore, '清除后成员表不变');
  check(await areaText(invitationArea()) === invitationsBefore, '清除后邀请记录不变');
  check(JSON.stringify(apiCalls) === JSON.stringify(callsBefore), '清除关键词不触发 API 请求');

  // AC-2: whitespace-only and empty input restore the complete list.
  await searchInput().fill('   ');
  expectOnly(await tenantNames(), initialNames, '纯空白关键词显示完整列表');
  await expectCount(total, total, '纯空白关键词');
  check(await page.getByText(searchEmptyText, {exact: true}).count() === 0, '纯空白关键词不显示搜索空结果');
  await searchInput().fill('');
  expectOnly(await tenantNames(), initialNames, '清空输入框恢复完整列表');
  await expectCount(total, total, '清空输入框');
  await countReadable('清空输入框');
  check(JSON.stringify(apiCalls) === JSON.stringify(callsBefore), '空白与清空输入不触发 API 请求');

  // AC-1: filtered rows keep their original actions bound to the row tenant.
  await searchInput().fill('星河');
  await expectFiltered('星河', '再次筛选命中中文租户');
  await expectCount(1, total, '再次筛选');
  const secondRow = page.getByRole('row').filter({hasText: secondName});
  await secondRow.getByRole('button', {name: '选择', exact: true}).click();
  await page.waitForFunction(id => document.querySelector('#tenant')?.value === id, secondID);
  check(await page.getByLabel('当前租户').inputValue() === secondID, '筛选后的行操作仍作用于对应租户');
};
