import {readFile} from 'node:fs/promises';

// 调用测试页两个输入区的实时字符数：本地草稿派生、Unicode 码点计数、
// 两区独立，编辑不触发模型调用或后端写入，发送条件与导出行为保持不变。
export default async ({page, nav, width, capture, check, upstream, seedPlayground}) => {
  const requests = [];
  const downloads = [];
  page.on('request', request => {
    const url = new URL(request.url());
    const mutation = request.method() !== 'GET' && request.method() !== 'HEAD';
    const gateway = url.pathname === '/v1/chat/completions' || url.pathname === '/admin/api/workspace/playground/chat/completions';
    if (mutation || gateway || (url.origin === new URL(page.url()).origin && request.method() !== 'GET')) {
      requests.push(`${request.method()} ${url.pathname}`);
    }
  });
  page.on('download', download => downloads.push(download.suggestedFilename()));

  await nav('调用测试');
  const system = page.locator('#call-system');
  const message = page.locator('#call-message');
  await system.waitFor({state: 'visible'});
  await message.waitFor({state: 'visible'});

  const textOf = selector => page.locator(selector).textContent();
  const expectCounts = async (systemCount, messageCount) => {
    check(await textOf('#call-system-count') === `系统提示词字符数：${systemCount}`, `系统提示词计数应为 ${systemCount}`);
    check(await textOf('#call-message-count') === `消息字符数：${messageCount}`, `消息计数应为 ${messageCount}`);
  };
  const paste = async (locator, value) => {
    await locator.evaluate((el, text) => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set;
      setter.call(el, text);
      el.dispatchEvent(new InputEvent('input', {bubbles: true, inputType: 'insertFromPaste', data: text}));
    }, value);
  };
  const append = async (locator, text) => {
    await locator.focus();
    await locator.evaluate(el => el.setSelectionRange(el.value.length, el.value.length));
    await page.keyboard.insertText(text);
  };
  const replaceByTyping = async (locator, text) => {
    await locator.fill('');
    await locator.focus();
    await page.keyboard.insertText(text);
  };

  // AC-1 / AC-2：初始为 0，不填 Key、不发送即可查看。
  await expectCounts(0, 0);
  check(await page.getByLabel('应用API Key（不会保存）').inputValue() === '', '计数无需填写 Key');
  check(await page.getByRole('button', {name: '发送', exact: true}).isEnabled(), '发送按钮仍可用');
  await capture();

  // 输入：系统提示词更新，消息计数不受影响。
  await replaceByTyping(system, '系统草稿');
  await expectCounts(4, 0);
  check(await system.inputValue() === '系统草稿', '系统提示词正文保持原样');

  // 输入「中😀A」得到 3（按 Unicode 码点，不按 UTF-16 长度 4）。
  await replaceByTyping(message, '中😀A');
  await expectCounts(4, 3);
  check(await message.inputValue() === '中😀A', '消息正文保持原样');

  // 再添加一个换行和一个空格得到 5。
  await append(message, '\n ');
  await expectCounts(4, 5);
  check(await message.inputValue() === '中😀A\n ', '换行与空格保留在正文中');

  // 粘贴：消息更新为 5，系统提示词不变。
  await paste(message, '粘贴😀文本');
  await expectCounts(4, 5);
  check(await message.inputValue() === '粘贴😀文本', '粘贴正文保持原样');

  // 删除：全选删除清空消息，回到 0，系统提示词不变。
  await message.selectText();
  await page.keyboard.press('Backspace');
  await expectCounts(4, 0);
  check(await message.inputValue() === '', '删除后消息为空');

  // 单换行计 1；清空系统提示词回到 0，消息计数不受影响。
  await replaceByTyping(message, '\n');
  await expectCounts(4, 1);
  await system.fill('');
  await expectCounts(0, 1);
  await message.fill('');
  await expectCounts(0, 0);

  // 两区同一计数规则且互不串扰：恢复用于截图与布局检查的状态。
  await replaceByTyping(system, '系统😀');
  await replaceByTyping(message, '中😀A');
  await append(message, '\n ');
  await expectCounts(3, 5);
  await capture();

  // AC-3：两个数字可见、可读，不遮挡输入区与相邻控件，不引发横向溢出。
  for (const [countSel, inputSel, labelSel] of [
    ['#call-system-count', '#call-system', 'label[for="call-message"]'],
    ['#call-message-count', '#call-message', 'label[for="call-temperature"]'],
  ]) {
    const count = page.locator(countSel);
    const input = page.locator(inputSel);
    const nextLabel = page.locator(labelSel);
    check(await count.isVisible(), `${countSel} 可见`);
    const style = await count.evaluate(el => {
      const computed = getComputedStyle(el);
      return {
        fontSize: parseFloat(computed.fontSize),
        color: computed.color,
        opacity: parseFloat(computed.opacity),
        clipped: el.scrollWidth > el.clientWidth + 1,
      };
    });
    check(style.fontSize >= 10, `${countSel} 字号可读 (${style.fontSize}px)`);
    check(style.opacity >= 0.5 && !/rgba\(0, 0, 0, 0\)|transparent/.test(style.color), `${countSel} 有可见文字颜色`);
    check(!style.clipped, `${countSel} 未被裁切`);
    const countBox = await count.boundingBox();
    const inputBox = await input.boundingBox();
    const labelBox = await nextLabel.boundingBox();
    check(Boolean(countBox && countBox.width > 0 && countBox.height > 0), `${countSel} 占据可见区域`);
    if (countBox && inputBox) {
      const overlapX = countBox.x < inputBox.x + inputBox.width && countBox.x + countBox.width > inputBox.x;
      const overlapY = countBox.y < inputBox.y + inputBox.height && countBox.y + countBox.height > inputBox.y;
      check(!(overlapX && overlapY), `${countSel} 不遮挡输入框`);
      check(countBox.y >= inputBox.y + inputBox.height - 1, `${countSel} 位于输入框下方`);
    }
    if (countBox && labelBox) {
      check(countBox.y + countBox.height <= labelBox.y + 1, `${countSel} 位于下一个标签上方且不重叠`);
    }
    check(await count.evaluate(el => {
      const rect = el.getBoundingClientRect();
      return rect.left >= -1 && rect.right <= innerWidth + 1;
    }), `${countSel} 在 ${width}px 视口内`);
  }

  // 编辑草稿不触发模型调用或后端写入，不改正文。
  await page.waitForTimeout(100);
  check(requests.length === 0, `编辑草稿未触发模型调用或写入：${requests.join(', ') || '无请求'}`);
  check(await system.inputValue() === '系统😀' && await message.inputValue() === '中😀A\n ', '编辑后正文保持原样');

  // 既有发送条件保留：消息必填，两个输入区均无长度限制。
  check(await message.getAttribute('required') !== null, '消息仍为必填');
  check(await system.getAttribute('maxlength') === null && await message.getAttribute('maxlength') === null, '输入区没有新增长度限制');
  check(await message.evaluate(el => el.validity.valid), '非空消息满足必填约束');
  await message.fill('');
  check(await message.evaluate(el => !el.validity.valid), '清空消息仍触发必填约束');
  await message.fill('中😀A\n ');
  await expectCounts(3, 5);
  check(await page.getByRole('button', {name: '发送', exact: true}).isEnabled(), '发送按钮未被计数逻辑禁用');
  check(await page.locator('#call-message').getAttribute('aria-describedby') === 'call-message-count', '消息输入区关联计数描述');
  check(await page.locator('#call-system').getAttribute('aria-describedby') === 'call-system-count', '系统提示词输入区关联计数描述');

  // 导出行为保留：无已发送轮次时只提示，不创建下载。
  await page.getByRole('button', {name: '导出 Markdown', exact: true}).click();
  await page.locator('#notice').filter({hasText: '当前会话没有可导出的对话'}).waitFor();
  check(downloads.length === 0, '空会话导出不创建下载');
  check(requests.length === 0, '导出提示未触发模型调用或写入');
  check(await page.locator('#call-export').isVisible(), '导出 Markdown 按钮仍可见');

  // AC-1 / AC-2 / AC-3：清空消息只作用于当前草稿，空草稿禁用，清空后焦点回到输入框。
  await message.fill('');
  await expectCounts(3, 0);
  const clearMessage = page.getByRole('button', {name: '清空消息', exact: true});
  await clearMessage.waitFor({state: 'visible'});
  check(await clearMessage.isDisabled(), '空草稿时清空消息禁用');
  check(await clearMessage.getAttribute('aria-controls') === 'call-message', '清空消息关联消息输入框');

  await replaceByTyping(message, '中😀A\n ');
  await expectCounts(3, 5);
  check(await clearMessage.isEnabled(), '非空草稿时清空消息可用');

  // 入口在桌面与窄屏均可见、位于视口内且不遮挡计数与原有操作。
  const rectOf = async locator => await locator.evaluate(el => {
    const rect = el.getBoundingClientRect();
    return {x: rect.x, y: rect.y, width: rect.width, height: rect.height, right: rect.right, bottom: rect.bottom};
  });
  const overlaps = (a, b) => a.x < b.right && a.right > b.x && a.y < b.bottom && a.bottom > b.y;
  const clearBox = await rectOf(clearMessage);
  check(clearBox.width > 0 && clearBox.height > 0, '清空消息占据可见区域');
  check(clearBox.x >= -1 && clearBox.right <= width + 1, `清空消息在 ${width}px 视口内`);
  check(await clearMessage.evaluate(el => {
    const rect = el.getBoundingClientRect();
    const hit = document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2);
    return hit === el || Boolean(hit && el.contains(hit));
  }), '清空消息未被其他元素遮挡');
  const clearBoxes = {
    count: await rectOf(page.locator('#call-message-count')),
    message: await rectOf(message),
    temperatureLabel: await rectOf(page.locator('label[for="call-temperature"]')),
    send: await rectOf(page.getByRole('button', {name: '发送', exact: true})),
    clearRounds: await rectOf(page.getByRole('button', {name: '清空对话', exact: true})),
    exportButton: await rectOf(page.locator('#call-export')),
  };
  for (const [name, box] of Object.entries(clearBoxes)) {
    check(!overlaps(clearBox, box), `清空消息不遮挡${name}`);
  }
  check(await page.getByRole('button', {name: '发送', exact: true}).isVisible(), '发送按钮仍可见');
  check(await page.getByRole('button', {name: '清空对话', exact: true}).isVisible(), '清空对话按钮仍可见');
  check(await page.locator('#call-export').isVisible(), '导出 Markdown 按钮仍可见');

  // 鼠标清空整段草稿（含换行、空白与 emoji），计数归零、焦点回消息框。
  await clearMessage.click();
  check(await message.inputValue() === '', '鼠标清空后消息为空');
  await expectCounts(3, 0);
  check(await page.evaluate(() => document.activeElement?.id) === 'call-message', '鼠标清空后焦点回到消息框');
  check(await clearMessage.isDisabled(), '清空后按钮回到禁用');
  await page.keyboard.insertText('继续');
  check(await message.inputValue() === '继续', '清空后可直接继续输入');
  await expectCounts(3, 2);
  check(await clearMessage.isEnabled(), '重新输入后清空消息恢复可用');

  // 键盘 Enter 与 Space 均可清空，并恢复焦点。
  await replaceByTyping(message, '键盘😀\n');
  await clearMessage.focus();
  await page.keyboard.press('Enter');
  check(await message.inputValue() === '', 'Enter 清空后消息为空');
  await expectCounts(3, 0);
  check(await page.evaluate(() => document.activeElement?.id) === 'call-message', 'Enter 清空后焦点回到消息框');
  check(await clearMessage.isDisabled(), 'Enter 清空后按钮禁用');

  await replaceByTyping(message, '空格😀');
  await clearMessage.focus();
  await page.keyboard.press('Space');
  check(await message.inputValue() === '', 'Space 清空后消息为空');
  await expectCounts(3, 0);
  check(await page.evaluate(() => document.activeElement?.id) === 'call-message', 'Space 清空后焦点回到消息框');
  check(await clearMessage.isDisabled(), 'Space 清空后按钮禁用');

  // 清空不触碰系统提示词、发送可用性与既有写入边界。
  check(await system.inputValue() === '系统😀', '清空消息不改系统提示词');
  check(await page.getByRole('button', {name: '发送', exact: true}).isEnabled(), '清空消息后发送按钮仍可用');
  await page.waitForTimeout(100);
  check(requests.length === 0, `清空消息未触发模型调用或写入：${requests.join(', ') || '无请求'}`);

  // ===== 重新生成与回答版本：受控上游、版本切换、锁定、导出与失败隔离 =====
  check(typeof upstream === 'string' && /^http:\/\/127\.0\.0\.1:\d+\/v1$/.test(upstream), '聚焦夹具提供隔离的受控上游');
  check(typeof seedPlayground === 'function', '聚焦夹具提供调用测试种子能力');
  const upstreamBase = new URL(upstream).origin;
  const pageOrigin = new URL(page.url()).origin;
  const facts = async () => {
    const response = await page.request.get(upstreamBase + '/test/facts', {headers: {Authorization: 'Bearer controlled-focus-upstream'}});
    check(response.status() === 200, '受控上游请求事实可读取');
    return response.json();
  };
  const waitDispatches = async expected => {
    const deadline = Date.now() + 5000;
    for (;;) {
      const value = (await facts()).dispatches;
      if (value === expected) return value;
      if (Date.now() > deadline) throw new Error('controlled upstream dispatches ' + value + ' want ' + expected);
      await page.waitForTimeout(40);
    }
  };
  const gatewayRequests = [];
  page.on('request', request => {
    const url = new URL(request.url());
    const gateway = url.pathname === '/v1/chat/completions' || url.pathname === '/admin/api/workspace/playground/chat/completions';
    if (gateway && request.method() === 'POST') gatewayRequests.push({url: request.url(), request});
  });
  const downloadMarkdown = async () => {
    const [download] = await Promise.all([
      page.waitForEvent('download', {timeout: 15000}),
      page.getByRole('button', {name: '导出 Markdown', exact: true}).click(),
    ]);
    const file = await download.path();
    check(Boolean(file), '导出 Markdown 文件已落盘');
    return {name: download.suggestedFilename(), text: await readFile(file, 'utf8')};
  };
  const lastRound = page.locator('#call-output .round').last();
  const send = () => page.getByRole('button', {name: '发送', exact: true}).click();
  const regenerate = () => page.getByRole('button', {name: '重新生成最后一轮', exact: true}).click();
  const clearConversation = async () => {
    await page.getByRole('button', {name: '清空对话', exact: true}).click();
    await page.waitForFunction(() => document.getElementById('call-output')?.textContent === '尚未调用');
  };
  const gatewayResponse = () => page.waitForResponse(response => {
    const url = new URL(response.url());
    return response.request().method() === 'POST' && (url.pathname === '/v1/chat/completions' || url.pathname === '/admin/api/workspace/playground/chat/completions');
  });
  const boxInViewport = async (locator, label) => {
    const box = await locator.evaluate(el => { const rect = el.getBoundingClientRect(); return {left: rect.left, right: rect.right, width: rect.width, height: rect.height}; });
    check(box.width > 0 && box.height > 0 && box.left >= -1 && box.right <= width + 1, label);
  };

  const seeded = await seedPlayground();
  await page.locator('#tenant').selectOption(seeded.tenant);
  await page.waitForFunction(id => new URLSearchParams(location.hash.split('?')[1] || '').get('tenant') === id, seeded.tenant);
  await nav('调用测试');
  const systemInput = page.locator('#call-system');
  const messageInput = page.locator('#call-message');
  await systemInput.waitFor({state: 'visible'});
  await page.getByLabel('应用API Key（不会保存）').fill(seeded.key.key);
  await page.locator('#call-model').selectOption(seeded.model);
  await page.locator('#call-temperature').fill('0.4');

  // ----- 普通响应：首轮成功、修改草稿与系统提示词、重新生成、切换版本与详情 -----
  const q1 = 'focus normal question ' + width + ' [a=alpha]';
  const systemOne = 'focus original system ' + width;
  await systemInput.fill(systemOne);
  await messageInput.fill(q1);
  await waitDispatches(0);
  const firstRespP = gatewayResponse();
  await send();
  const firstResp = await firstRespP;
  check(firstResp.status() === 200, '普通首轮调用成功');
  const firstReq = firstResp.request();
  const firstId = firstResp.headers()['x-request-id'];
  const firstIdem = firstReq.headers()['idempotency-key'];
  check(Boolean(firstId) && Boolean(firstIdem), '首轮响应与幂等键可用');
  const firstBody = firstReq.postDataJSON();
  check(JSON.stringify(firstBody.messages) === JSON.stringify([{role: 'system', content: systemOne}, {role: 'user', content: q1}]), '首轮只发送系统提示词与原问题');
  await lastRound.getByText('controlled alpha reply 1', {exact: true}).waitFor();
  check(await lastRound.locator('.round-version-label').textContent() === '第 1 版 / 共 1 版', '完整成功首轮显示版本位置');
  check(await page.locator('#call-regenerate-hint').textContent().then(value => value.includes('新的独立调用') && value.includes('实际请求计量') && value.includes('不会自动重试')), '重新生成入口展示独立调用与计量提示');
  const regenerateButton = page.getByRole('button', {name: '重新生成最后一轮', exact: true});
  check(await regenerateButton.isVisible() && await regenerateButton.isEnabled(), '完整成功轮提供可用的重新生成入口');
  await boxInViewport(regenerateButton, '重新生成按钮在 ' + width + 'px 视口内');
  await boxInViewport(lastRound.locator('.round-versions'), '版本控件在 ' + width + 'px 视口内');
  let factSnapshot = await facts();
  check(factSnapshot.dispatches === 1, '首轮只派发上游一次');
  check(factSnapshot.requests[0].headers['X-Request-ID'] === firstId, '上游收到首轮请求标识');
  check(JSON.stringify(factSnapshot.requests[0].body.messages) === JSON.stringify(firstBody.messages), '上游实际收到首轮消息');

  const draftOne = 'focus unsent draft ' + width;
  const systemEdited = 'focus edited system ' + width;
  await systemInput.fill(systemEdited);
  await messageInput.fill(draftOne);
  const regenRespP = gatewayResponse();
  await regenerateButton.click();
  const regenResp = await regenRespP;
  check(regenResp.status() === 200, '普通重新生成成功');
  const regenReq = regenResp.request();
  const regenId = regenResp.headers()['x-request-id'];
  const regenIdem = regenReq.headers()['idempotency-key'];
  const regenBody = regenReq.postDataJSON();
  check(Boolean(regenId) && regenId !== firstId, '重新生成获得新的请求标识');
  check(Boolean(regenIdem) && regenIdem !== firstIdem, '重新生成使用新的幂等键');
  check(JSON.stringify(regenBody.messages) === JSON.stringify([{role: 'system', content: systemOne}, {role: 'user', content: q1}]), '重新生成使用原问题与原系统提示词快照，不含旧答案、其他版本、草稿或新系统输入');
  check(regenBody.temperature === 0.4 && regenBody.stream === false, '重新生成沿用当前表单参数与流式开关');
  await lastRound.getByText('controlled alpha reply 2', {exact: true}).waitFor();
  check(await lastRound.locator('.round-version-label').textContent() === '第 2 版 / 共 2 版', '新版完整成功后自动选中');
  check(await lastRound.getAttribute('data-request-id') === regenId, '新版请求标识同步到轮次');
  check((await lastRound.textContent()).includes('请求 ' + regenId), '新版元信息显示对应请求标识');
  check((await lastRound.textContent()).includes('共 7 tokens'), '新版元信息显示对应用量');
  check(await messageInput.inputValue() === draftOne, '重新生成不改动消息草稿');
  check(await systemInput.inputValue() === systemEdited, '重新生成不改动系统输入框');
  await waitDispatches(2);
  factSnapshot = await facts();
  check(factSnapshot.requests.at(-1).headers['X-Request-ID'] === regenId, '上游重新生成请求标识与页面一致');
  check(JSON.stringify(factSnapshot.requests.at(-1).body.messages) === JSON.stringify(regenBody.messages), '上游实际收到重新生成消息');
  await capture();

  const dispatchBeforeSwitch = factSnapshot.dispatches;
  const gatewayBeforeSwitch = gatewayRequests.length;
  await lastRound.getByRole('button', {name: '上一版', exact: true}).click();
  check(await lastRound.locator('.round-version-label').textContent() === '第 1 版 / 共 2 版', '可切回上一版');
  check((await lastRound.textContent()).includes('controlled alpha reply 1') && !(await lastRound.textContent()).includes('controlled alpha reply 2'), '切换后正文显示所选版本');
  check(await lastRound.getAttribute('data-request-id') === firstId, '切换后轮次请求标识对应所选版本');
  check((await lastRound.textContent()).includes('请求 ' + firstId), '切换后元信息对应所选版本');
  const detailOneP = page.waitForResponse(response => new URL(response.url()).pathname === '/admin/api/workspace/requests/' + firstId);
  await page.getByRole('button', {name: '查看同Request ID日志', exact: true}).click();
  const detailOne = await detailOneP;
  check(detailOne.status() === 200, '切换后查看日志指向所选版本的请求');
  await page.locator('#detail-title').filter({hasText: firstId}).waitFor();
  await page.getByRole('button', {name: '关闭详情', exact: true}).click();
  await page.waitForTimeout(150);
  check((await facts()).dispatches === dispatchBeforeSwitch, '切换版本和查看日志不发起推理');
  check(gatewayRequests.length === gatewayBeforeSwitch, '切换版本不产生新的网关调用');
  await lastRound.getByRole('button', {name: '下一版', exact: true}).click();
  check(await lastRound.locator('.round-version-label').textContent() === '第 2 版 / 共 2 版', '可切回下一版');
  check(await lastRound.getAttribute('data-request-id') === regenId && (await lastRound.textContent()).includes('请求 ' + regenId), '下一版恢复对应请求标识');

  // ----- 追问：只携带所选版本一次、锁定旧轮，导出只含所选版本 -----
  await lastRound.getByRole('button', {name: '上一版', exact: true}).click();
  const q2 = 'focus follow up question ' + width + ' [a=beta]';
  await messageInput.fill(q2);
  const followRespP = gatewayResponse();
  await send();
  const followResp = await followRespP;
  check(followResp.status() === 200, '追问成功');
  const followReq = followResp.request();
  const followId = followResp.headers()['x-request-id'];
  const followBody = followReq.postDataJSON();
  check(JSON.stringify(followBody.messages) === JSON.stringify([
    {role: 'system', content: systemEdited},
    {role: 'user', content: q1},
    {role: 'assistant', content: 'controlled alpha reply 1'},
    {role: 'user', content: q2},
  ]), '追问只携带旧轮所选版本一次并使用当前系统提示词');
  await page.waitForFunction(() => {
    const rounds = document.querySelectorAll('#call-output .round');
    return rounds.length === 2 && rounds[1].dataset.status === 'complete' && rounds[1].textContent.includes('controlled beta reply 1');
  });
  const firstRound = page.locator('#call-output .round').nth(0);
  check(await firstRound.locator('.round-version-label').textContent() === '第 1 版 / 共 2 版（已固定）', '追问创建后旧轮选择固定');
  check(await firstRound.getByRole('button', {name: '上一版', exact: true}).count() === 0 && await firstRound.getByRole('button', {name: '下一版', exact: true}).count() === 0, '锁定旧轮不再提供切换控件');
  check((await firstRound.textContent()).includes('controlled alpha reply 1') && !(await firstRound.textContent()).includes('controlled alpha reply 2'), '锁定旧轮只展示所选版本');
  await waitDispatches(3);
  factSnapshot = await facts();
  check(JSON.stringify(factSnapshot.requests.at(-1).body.messages) === JSON.stringify(followBody.messages), '上游实际收到追问上下文');
  check(factSnapshot.requests.at(-1).headers['X-Request-ID'] === followId, '上游收到追问请求标识');
  const dispatchBeforeExport = factSnapshot.dispatches;
  const gatewayBeforeExport = gatewayRequests.length;
  const exportedFollow = await downloadMarkdown();
  check(/^playground-\d{8}-\d{6}\.md$/.test(exportedFollow.name), '导出文件名稳定');
  check(exportedFollow.text.includes(q1) && exportedFollow.text.includes('controlled alpha reply 1') && exportedFollow.text.includes(q2) && exportedFollow.text.includes('controlled beta reply 1'), '导出包含当前可见对话');
  check(!exportedFollow.text.includes('controlled alpha reply 2'), '导出不包含未选中的备选版本');
  for (const forbidden of [seeded.key.key, systemOne, systemEdited, firstId, regenId, followId, '请求 ', '耗时', 'tokens', '重新生成', '错误码']) {
    check(!exportedFollow.text.includes(forbidden), '导出不包含配置、版本元数据或失败信息：' + forbidden);
  }
  check(gatewayRequests.length === gatewayBeforeExport && (await facts()).dispatches === dispatchBeforeExport, '导出不发起推理或网关调用');

  // ----- SSE 首轮与 SSE 重新生成 -----
  await clearConversation();
  check(await page.getByRole('button', {name: '重新生成最后一轮', exact: true}).count() === 0, '清空对话移除版本与重新生成入口');
  const sseSystem = 'focus sse system ' + width;
  await systemInput.fill(sseSystem);
  await page.locator('#call-temperature').fill('');
  await page.getByLabel('SSE流式', {exact: true}).check();
  const sseQuestion = 'focus sse question ' + width + ' [a=sse]';
  await messageInput.fill(sseQuestion);
  const sseRespP1 = gatewayResponse();
  await send();
  const sseResp1 = await sseRespP1;
  check(sseResp1.status() === 200, 'SSE 首轮成功');
  const sseReq1 = sseResp1.request();
  const sseId1 = sseResp1.headers()['x-request-id'];
  check(sseReq1.postDataJSON().stream === true && sseReq1.postDataJSON().stream_options?.include_usage === true, 'SSE 首轮携带流式与用量选项');
  await lastRound.getByText('controlled sse reply 1', {exact: true}).waitFor();
  check(await lastRound.locator('.round-version-label').textContent() === '第 1 版 / 共 1 版', 'SSE 首轮成功形成版本');
  const sseDraft = 'focus sse draft ' + width;
  await messageInput.fill(sseDraft);
  const sseRespP2 = gatewayResponse();
  await regenerate();
  const sseResp2 = await sseRespP2;
  check(sseResp2.status() === 200, 'SSE 重新生成成功');
  const sseReq2 = sseResp2.request();
  const sseId2 = sseResp2.headers()['x-request-id'];
  const sseBody2 = sseReq2.postDataJSON();
  check(sseBody2.stream === true && sseBody2.stream_options?.include_usage === true, 'SSE 重新生成沿用流式选项');
  check(JSON.stringify(sseBody2.messages) === JSON.stringify([{role: 'system', content: sseSystem}, {role: 'user', content: sseQuestion}]), 'SSE 重新生成使用原问题与原系统快照且不含草稿');
  check(sseReq2.headers()['idempotency-key'] !== sseReq1.headers()['idempotency-key'], 'SSE 重新生成使用新的幂等键');
  await lastRound.getByText('controlled sse reply 2', {exact: true}).waitFor();
  check(await lastRound.locator('.round-version-label').textContent() === '第 2 版 / 共 2 版', 'SSE 新版完整成功后选中');
  check(await lastRound.getAttribute('data-request-id') === sseId2 && sseId2 !== sseId1, 'SSE 新版请求标识更新');
  check(await messageInput.inputValue() === sseDraft, 'SSE 重新生成保留草稿');

  // ----- 受控上游失败（非 2xx）、手动重试恢复 -----
  await clearConversation();
  await page.getByLabel('SSE流式', {exact: true}).uncheck();
  const failSystem = 'focus fail system ' + width;
  const failQuestion = 'focus fail question ' + width + ' [a=fail] [focus error-second]';
  await systemInput.fill(failSystem);
  await messageInput.fill(failQuestion);
  const failInitP = gatewayResponse();
  await send();
  const failInit = await failInitP;
  check(failInit.status() === 200, '失败场景首轮成功');
  const failInitId = failInit.headers()['x-request-id'];
  await lastRound.getByText('controlled fail reply 1', {exact: true}).waitFor();
  const failDraft = 'focus fail draft ' + width;
  await messageInput.fill(failDraft);
  await waitDispatches(6);
  const dispatchBeforeHttpFail = (await facts()).dispatches;
  const gatewayBeforeHttpFail = gatewayRequests.length;
  const failRespP = gatewayResponse();
  await regenerate();
  const failResp = await failRespP;
  check(failResp.status() === 502, '受控上游失败返回失败响应');
  const failId = failResp.headers()['x-request-id'];
  await lastRound.getByText(/重新生成失败：/).waitFor();
  check(Boolean(failId) && (await lastRound.textContent()).includes('Request ID：' + failId), '失败提示展示本次请求标识');
  check((await lastRound.textContent()).includes('错误码：'), '失败提示展示错误码');
  check(await lastRound.getAttribute('data-status') === 'complete' && await lastRound.getAttribute('data-request-id') === failInitId, '失败后轮状态与所选请求标识保持不变');
  check(await lastRound.locator('.round-version-label').textContent() === '第 1 版 / 共 1 版', '失败尝试不创建版本');
  check((await lastRound.textContent()).includes('controlled fail reply 1'), '失败保留原回答');
  check(await messageInput.inputValue() === failDraft, '失败保留输入草稿');
  await page.waitForTimeout(250);
  check((await facts()).dispatches === dispatchBeforeHttpFail + 1, '失败只派发上游一次且不自动重试');
  check(gatewayRequests.length === gatewayBeforeHttpFail + 1, '失败不自动重复发送');
  await capture();
  const failRetryP = gatewayResponse();
  await regenerate();
  const failRetry = await failRetryP;
  check(failRetry.status() === 200, '手动重试重新生成成功');
  const failRetryId = failRetry.headers()['x-request-id'];
  await lastRound.getByText('controlled fail reply 3', {exact: true}).waitFor();
  check(await lastRound.locator('.round-version-label').textContent() === '第 2 版 / 共 2 版', '手动重试成功后追加版本');
  check(await lastRound.getAttribute('data-request-id') === failRetryId && !(await lastRound.textContent()).includes('重新生成失败'), '重试成功后清除失败提示并选中新版');
  check(await messageInput.inputValue() === failDraft, '重试成功后草稿仍保留');

  // ----- 流中断（无结束标记）：保留原版与草稿，失败片段不进入版本/导出/上下文 -----
  await clearConversation();
  await page.getByLabel('SSE流式', {exact: true}).check();
  const interruptSystem = 'focus interrupt system ' + width;
  const interruptQuestion = 'focus interrupt question ' + width + ' [a=interrupt] [focus interrupt-second]';
  await systemInput.fill(interruptSystem);
  await messageInput.fill(interruptQuestion);
  const interruptInitP = gatewayResponse();
  await send();
  const interruptInit = await interruptInitP;
  check(interruptInit.status() === 200, '流中断场景首轮成功');
  const interruptInitId = interruptInit.headers()['x-request-id'];
  await lastRound.getByText('controlled interrupt reply 1', {exact: true}).waitFor();
  const interruptDraft = 'focus interrupt draft ' + width;
  await messageInput.fill(interruptDraft);
  await waitDispatches(9);
  const dispatchBeforeInterrupt = (await facts()).dispatches;
  const interruptRespP = gatewayResponse();
  await regenerate();
  const interruptResp = await interruptRespP;
  await lastRound.getByText(/重新生成失败：/).waitFor();
  check(await lastRound.locator('.round-version-label').textContent() === '第 1 版 / 共 1 版', '流中断不创建版本');
  check(await lastRound.getAttribute('data-request-id') === interruptInitId, '流中断保留所选版本请求标识');
  check((await lastRound.textContent()).includes('controlled interrupt reply 1'), '流中断保留原回答');
  const interruptText = await page.locator('#call-output').textContent();
  check(!interruptText.includes('controlled interrupted fragment'), '流中断半成品不混入可见版本');
  check(await messageInput.inputValue() === interruptDraft, '流中断保留草稿');
  check((await lastRound.textContent()).includes('Request ID：' + interruptResp.headers()['x-request-id']), '流中断失败提示展示本次请求标识');
  await page.waitForTimeout(250);
  check((await facts()).dispatches === dispatchBeforeInterrupt + 1, '流中断后不自动重试');
  const interruptExport = await downloadMarkdown();
  check(interruptExport.text.includes('controlled interrupt reply 1') && !interruptExport.text.includes('controlled interrupted fragment'), '流中断后导出只含原版完整回答');
  check(!interruptExport.text.includes(interruptResp.headers()['x-request-id']) && !interruptExport.text.includes('状态：失败'), '流中断失败片段与请求信息不进入导出');
  const interruptRetryP = gatewayResponse();
  await regenerate();
  const interruptRetry = await interruptRetryP;
  check(interruptRetry.status() === 200, '流中断后手动重新生成恢复');
  await lastRound.getByText('controlled interrupt reply 3', {exact: true}).waitFor();
  check(await lastRound.locator('.round-version-label').textContent() === '第 2 版 / 共 2 版' && await messageInput.inputValue() === interruptDraft, '流中断重试成功追加版本并保留草稿');

  // ----- 挂起流主动停止 -----
  await clearConversation();
  const hangSystem = 'focus hang system ' + width;
  const hangQuestion = 'focus hang question ' + width + ' [a=hang] [focus hang-second]';
  await systemInput.fill(hangSystem);
  await messageInput.fill(hangQuestion);
  const hangInitP = gatewayResponse();
  await send();
  const hangInit = await hangInitP;
  check(hangInit.status() === 200, '挂起场景首轮成功');
  const hangInitId = hangInit.headers()['x-request-id'];
  await lastRound.getByText('controlled hang reply 1', {exact: true}).waitFor();
  const hangDraft = 'focus hang draft ' + width;
  await messageInput.fill(hangDraft);
  await waitDispatches(12);
  const dispatchBeforeHang = (await facts()).dispatches;
  await regenerate();
  await lastRound.getByText('正在重新生成…完整成功前不会替换当前版本。').waitFor();
  check(await page.getByRole('button', {name: '正在重新生成…', exact: true}).isDisabled(), '重新生成进行中按钮禁用');
  check(await lastRound.locator('.round-version-label').textContent() === '第 1 版 / 共 1 版' && (await lastRound.textContent()).includes('controlled hang reply 1'), '重新生成进行中保留原版本');
  await waitDispatches(dispatchBeforeHang + 1);
  await page.getByRole('button', {name: '停止本地接收（费用可能待确认）', exact: true}).click();
  await lastRound.getByText('已停止重新生成；原版本保留；费用可能待确认；不自动重试。').waitFor();
  check(await lastRound.locator('.round-version-label').textContent() === '第 1 版 / 共 1 版' && await lastRound.getAttribute('data-request-id') === hangInitId, '主动停止保留原版本与请求标识');
  check(!(await page.locator('#call-output').textContent()).includes('controlled hanging fragment'), '主动停止不把半成品混入版本');
  check(await messageInput.inputValue() === hangDraft, '主动停止保留草稿');
  await page.waitForTimeout(300);
  check((await facts()).dispatches === dispatchBeforeHang + 1, '主动停止后不自动重发');
  const hangRetryP = gatewayResponse();
  await regenerate();
  const hangRetry = await hangRetryP;
  check(hangRetry.status() === 200, '停止后手动重新生成恢复');
  await lastRound.getByText('controlled hang reply 3', {exact: true}).waitFor();
  check(await lastRound.locator('.round-version-label').textContent() === '第 2 版 / 共 2 版', '停止后重试成功追加版本');

  // ----- 发送与重新生成期间重复触发只产生一次调用 -----
  await clearConversation();
  await page.getByLabel('SSE流式', {exact: true}).uncheck();
  const raceQuestion = 'focus race question ' + width + ' [a=race] [focus delay]';
  await systemInput.fill('focus race system ' + width);
  await messageInput.fill(raceQuestion);
  await waitDispatches(14);
  const dispatchBeforeRace = (await facts()).dispatches;
  const gatewayBeforeRace = gatewayRequests.length;
  const raceRespP1 = gatewayResponse();
  await send();
  await page.evaluate(() => {
    const button = [...document.querySelectorAll('#call-form button')].find(entry => entry.textContent === '发送');
    if (button) { button.click(); button.click(); }
  });
  const raceResp1 = await raceRespP1;
  check(raceResp1.status() === 200, '延迟首轮成功');
  await lastRound.getByText('controlled race reply 1', {exact: true}).waitFor();
  await page.waitForTimeout(150);
  check(gatewayRequests.length === gatewayBeforeRace + 1, '发送期间重复触发只发送一次网关请求');
  check((await facts()).dispatches === dispatchBeforeRace + 1, '发送期间重复触发只派发上游一次');
  const raceRespP2 = gatewayResponse();
  await page.getByRole('button', {name: '重新生成最后一轮', exact: true}).click();
  await page.evaluate(() => {
    const button = [...document.querySelectorAll('#call-form button')].find(entry => entry.textContent === '重新生成最后一轮' || entry.textContent === '正在重新生成…');
    if (button) { button.click(); button.click(); }
  });
  const raceResp2 = await raceRespP2;
  check(raceResp2.status() === 200, '延迟重新生成成功');
  await lastRound.getByText('controlled race reply 2', {exact: true}).waitFor();
  await page.waitForTimeout(150);
  check(gatewayRequests.length === gatewayBeforeRace + 2, '重新生成期间重复触发只发送一次网关请求');
  check((await facts()).dispatches === dispatchBeforeRace + 2, '重新生成期间重复触发只派发上游一次');
  check(await lastRound.locator('.round-version-label').textContent() === '第 2 版 / 共 2 版', '延迟重新生成形成第二版');

  // ----- 选择已有 Key：CSRF/Key ID 请求头、重新生成重读、撤销后本地阻止零派发、手工无效 Key 网关拒绝 -----
  await clearConversation();
  await page.getByRole('radio', {name: '选择已有 Key'}).check();
  await page.waitForFunction(id => [...document.querySelectorAll('#call-key-select option')].some(option => option.value === id), seeded.key.id);
  await page.locator('#call-key-select').selectOption(seeded.key.id);
  await page.waitForFunction(alias => [...document.querySelectorAll('#call-model option')].some(option => option.value === alias), seeded.model);
  await page.locator('#call-model').selectOption(seeded.model);
  check(await page.locator('#call-key').isDisabled(), '选择来源禁用原始 Key 输入');
  const selectedSystem = 'focus selected system ' + width;
  const selectedQuestion = 'focus selected question ' + width + ' [a=selected]';
  await systemInput.fill(selectedSystem);
  await messageInput.fill(selectedQuestion);
  const selectedRespP = gatewayResponse();
  await send();
  const selectedResp = await selectedRespP;
  check(selectedResp.status() === 200, '选择来源首轮成功');
  const selectedReq = selectedResp.request();
  const selectedHeaders = await selectedReq.allHeaders();
  const selectedId = selectedResp.headers()['x-request-id'];
  check(new URL(selectedReq.url()).pathname === '/admin/api/workspace/playground/chat/completions' && new URL(selectedReq.url()).searchParams.get('tenant') === seeded.tenant, '选择来源使用租户工作区端点');
  check(selectedHeaders['x-console-key-id'] === seeded.key.id && Boolean(selectedHeaders['x-csrf-token']) && selectedHeaders.authorization === undefined, '选择来源携带 Key ID 与 CSRF，不携带原始密钥');
  check(!JSON.stringify(selectedHeaders).includes(seeded.key.key), '选择来源请求头不泄漏密钥');
  const selectedBody = selectedReq.postDataJSON();
  check(JSON.stringify(selectedBody.messages) === JSON.stringify([{role: 'system', content: selectedSystem}, {role: 'user', content: selectedQuestion}]), '选择来源首轮消息正确');
  await lastRound.getByText('controlled selected reply 1', {exact: true}).waitFor();
  const selectedDraft = 'focus selected draft ' + width;
  await messageInput.fill(selectedDraft);
  const selectedRespP2 = gatewayResponse();
  await regenerate();
  const selectedResp2 = await selectedRespP2;
  check(selectedResp2.status() === 200, '选择来源重新生成成功');
  const selectedReq2 = selectedResp2.request();
  const selectedHeaders2 = await selectedReq2.allHeaders();
  check(selectedHeaders2['x-console-key-id'] === seeded.key.id && Boolean(selectedHeaders2['x-csrf-token']) && selectedHeaders2.authorization === undefined, '选择来源重新生成沿用会话鉴权头');
  check(selectedReq2.headers()['idempotency-key'] !== selectedReq.headers()['idempotency-key'], '选择来源重新生成使用新幂等键');
  check(JSON.stringify(selectedReq2.postDataJSON().messages) === JSON.stringify([{role: 'system', content: selectedSystem}, {role: 'user', content: selectedQuestion}]), '选择来源重新生成消息与首轮一致');
  await lastRound.getByText('controlled selected reply 2', {exact: true}).waitFor();
  check(await lastRound.locator('.round-version-label').textContent() === '第 2 版 / 共 2 版' && await messageInput.inputValue() === selectedDraft, '选择来源重新生成成功追加版本并保留草稿');
  const sessionFacts = await (await page.request.get(pageOrigin + '/admin/api/session')).json();
  const keyFacts = await (await page.request.get(pageOrigin + '/admin/api/tenants/' + seeded.tenant + '/keys/' + seeded.key.id)).json();
  const revokeResponse = await page.request.post(pageOrigin + '/admin/api/tenants/' + seeded.tenant + '/keys/' + seeded.key.id + '/revoke', {
    headers: {'X-CSRF-Token': sessionFacts.csrf, Origin: pageOrigin, 'Idempotency-Key': 'focus-revoke-' + width + '-' + Date.now()},
    data: {transition_hours: 0, expected_revision: keyFacts.revision},
  });
  check(revokeResponse.status() === 200, '受控撤销测试 Key 成功');
  const dispatchBeforeRevokedRegen = (await facts()).dispatches;
  const gatewayBeforeRevokedRegen = gatewayRequests.length;
  await regenerate();
  await page.getByText('所选 Key 已不可用，请重新选择').waitFor();
  await page.waitForTimeout(150);
  check(gatewayRequests.length === gatewayBeforeRevokedRegen, '失效 Key 在本地阻止重新生成，不发送网关请求');
  check((await facts()).dispatches === dispatchBeforeRevokedRegen, '失效 Key 不触达上游');
  check(await lastRound.locator('.round-version-label').textContent() === '第 2 版 / 共 2 版' && await messageInput.inputValue() === selectedDraft, '失效 Key 阻止后保留原版本与草稿');

  await page.getByRole('radio', {name: '手工输入 Key'}).check();
  await page.getByLabel('应用API Key（不会保存）').fill('controlled-invalid-manual-' + width);
  await page.waitForFunction(alias => [...document.querySelectorAll('#call-model option')].some(option => option.value === alias), seeded.model);
  await page.locator('#call-model').selectOption(seeded.model);
  const manualDraft = 'focus manual draft ' + width;
  await messageInput.fill(manualDraft);
  const dispatchBeforeManual = (await facts()).dispatches;
  const manualRespP = gatewayResponse();
  await regenerate();
  const manualResp = await manualRespP;
  check(manualResp.status() === 401, '手工无效 Key 由网关拒绝');
  await lastRound.getByText(/重新生成失败：应用API Key 无效或已停用/).waitFor();
  check((await facts()).dispatches === dispatchBeforeManual, '手工无效 Key 不触达上游');
  check(await lastRound.locator('.round-version-label').textContent() === '第 2 版 / 共 2 版' && await messageInput.inputValue() === manualDraft, '手工无效 Key 失败后保留原版本与草稿');

  // ----- 隔离：切换租户、离开页面时挂起的重新生成不得串入新会话 -----
  await clearConversation();
  await page.getByLabel('应用API Key（不会保存）').fill(seeded.otherKey.key);
  await page.waitForFunction(alias => [...document.querySelectorAll('#call-model option')].some(option => option.value === alias), seeded.model);
  await page.locator('#call-model').selectOption(seeded.model);
  await page.getByLabel('SSE流式', {exact: true}).check();
  await systemInput.fill('');
  const switchQuestion = 'focus switch question ' + width + ' [a=switch] [focus hang-second]';
  await messageInput.fill(switchQuestion);
  const dispatchBeforeSwitchInit = (await facts()).dispatches;
  const switchInitP = gatewayResponse();
  await send();
  const switchInit = await switchInitP;
  check(switchInit.status() === 200, '切换租户场景首轮成功');
  await lastRound.getByText('controlled switch reply 1', {exact: true}).waitFor();
  await waitDispatches(dispatchBeforeSwitchInit + 1);
  const dispatchBeforeSwitchLeave = (await facts()).dispatches;
  await regenerate();
  await lastRound.getByText('正在重新生成…完整成功前不会替换当前版本。').waitFor();
  const dispatchDuringHangSwitch = await waitDispatches(dispatchBeforeSwitchLeave + 1);
  await page.locator('#tenant').selectOption(seeded.otherTenant);
  await page.waitForFunction(id => new URLSearchParams(location.hash.split('?')[1] || '').get('tenant') === id, seeded.otherTenant);
  await page.locator('#call-output').filter({hasText: '尚未调用'}).waitFor();
  check(await page.getByRole('button', {name: '重新生成最后一轮', exact: true}).count() === 0, '切换租户后新会话没有版本控件');
  await page.waitForTimeout(400);
  const switchOutput = await page.locator('#call-output').textContent();
  check(!switchOutput.includes('controlled switch'), '切换租户后旧会话与晚到结果不进入新会话');
  check((await facts()).dispatches === dispatchDuringHangSwitch, '切换租户后挂起请求不继续派发');

  const leaveQuestion = 'focus leave question ' + width + ' [a=leave] [focus hang-second]';
  await page.getByLabel('应用API Key（不会保存）').fill(seeded.otherKey.key);
  await page.locator('#call-model').selectOption(seeded.model);
  await page.getByLabel('SSE流式', {exact: true}).check();
  await messageInput.fill(leaveQuestion);
  const dispatchBeforeLeaveInit = (await facts()).dispatches;
  const leaveInitP = gatewayResponse();
  await send();
  const leaveInit = await leaveInitP;
  check(leaveInit.status() === 200, '离开页面场景首轮成功');
  await lastRound.getByText('controlled leave reply 1', {exact: true}).waitFor();
  await waitDispatches(dispatchBeforeLeaveInit + 1);
  const dispatchBeforeLeave = (await facts()).dispatches;
  await regenerate();
  await lastRound.getByText('正在重新生成…完整成功前不会替换当前版本。').waitFor();
  const dispatchAtLeave = await waitDispatches(dispatchBeforeLeave + 1);
  await nav('工作台');
  await nav('调用测试');
  await page.locator('#call-output').filter({hasText: '尚未调用'}).waitFor();
  check(await page.getByRole('button', {name: '重新生成最后一轮', exact: true}).count() === 0, '离开页面后新会话没有版本控件');
  await page.waitForTimeout(350);
  const leaveOutput = await page.locator('#call-output').textContent();
  check(!leaveOutput.includes('controlled leave'), '离开页面后晚到结果不进入新会话');
  check((await facts()).dispatches === dispatchAtLeave, '离开页面后挂起请求不继续派发或自动重试');
};
