// 调用测试页两个输入区的实时字符数：本地草稿派生、Unicode 码点计数、
// 两区独立，编辑不触发模型调用或后端写入，发送条件与导出行为保持不变。
export default async ({page, nav, width, capture, check}) => {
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
};
