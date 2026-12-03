# 项目浏览器复验（执行 17，scope 1280）

- 命令：项目浏览器测试 `run(scope=1280)`；受控上游 `provider=controlled_http_not_supplier`
- 结果：`exit_code=0`，`BROWSER_CONSOLE width=1280 result=passed`，耗时 82.5s（2026-12-03T15:07:34Z → 15:08:56Z）
- 流式时间线（同一请求 `tE2mm5Z9ZfA1MujYCyw9OQ`）：
  - 上游首段 1796310487871，138240 字节
  - 浏览器可解码缓冲 1796310487981
  - 实际播放 1796310487981，播放时 `readyState=4`、`buffered.end=0.756`、`currentTime=0`
  - 非零进度采样 1796310488146，`currentTime=0.08909`
  - 测试释放 1796310488199
  - 上游终止 1796310488201
  - `first_play_before_terminal=true`
- 其他套件：`console-real-go-ui passed`（十二页 + 视频 + Key + playground + 导出 + 记录）、`console-faults passed`、`console-editor-interruption passed`、`console-theme passed`
- 边界：无头 Chromium 无音频输出，首播证据为 `playing` + 非零 `currentTime` + 可解码缓冲；受控夹具不是真实供应商。

## 第二次复验（结算失败修复后）

- 2026-12-03T15:13:29Z → 15:14:51Z，`exit_code=0`，82.8s
- `BROWSER_CONSOLE width=1280 result=passed`，`console-real-go-ui`、`console-faults`、`console-editor-interruption`、`console-theme` 全部 passed
- 流式时间线（request `odAgvouOBopq_h6UiGHq9w`）：首段 1796310842980（138240 字节）、可解码 1796310843079、实际播放 1796310843079、非零进度 1796310843249（`currentTime=0.090139`）、释放 1796310843299、终止 1796310843301，`first_play_before_terminal=true`
- 边界同前：受控夹具，非真实供应商；无头浏览器以 playing/currentTime 作为首播证据。

## 第三次复验（登记前停止窗口修复后）

- 2026-12-03T15:19:17Z → 15:20:42Z，`exit_code=0`，84.5s
- `BROWSER_CONSOLE width=1280 result=passed`；`console-real-go-ui`、`console-faults`、`console-editor-interruption`、`console-theme` 全部 passed
- 流式时间线（request `WKAP_VZwA-3vq09JXT9FpQ`）：首段 1796311192733（138240 字节）、可解码/播放 1796311192854、非零进度 1796311193032（`currentTime=0.100869`）、释放 1796311193088、终止 1796311193090，`first_play_before_terminal=true`
- 说明：每次取流现在在登记锁内多一次状态复核；本时间线与前两次一致，正常首播/停止/续接未退化。受控夹具，非真实供应商。

## 最终候选复验（错误码传播整理后）

- 2026-12-03T15:22:37Z → 15:24:00Z，`exit_code=0`，83.1s；`BROWSER_CONSOLE width=1280 result=passed`
- 流式时间线（request `rCFn5bat2D5xewUhmumn-w`）：首段 1796311391158（138240 字节）、可解码/播放 1796311391253、非零进度 1796311391428（`currentTime=0.09513`）、释放 1796311391486、终止 1796311391487，`first_play_before_terminal=true`
- 该次运行对应最终工作树（`beginIfStarted` 返回码传播、停止意图、结算失败 retain/重试均已就位）；其余套件同样 passed。

## 第五次复验（D-7 已知回执停止结算后）

- 2026-12-03T15:27:52Z → 15:29:15Z，`exit_code=0`，83.3s；`BROWSER_CONSOLE width=1280 result=passed`
- 流式时间线（request `ysLSj1c8b1_6KebEHJlBIg`）：首段 1796311705903（138240 字节）、可解码/播放 1796311706023、非零进度 1796311706276（`currentTime=0.170244`）、释放 1796311706339、终止 1796311706341，`first_play_before_terminal=true`
- 该次运行对应最终工作树（会话保留终止回执、停止按已知用量计一条费用、无用法保持 pending）；`console-real-go-ui`/`console-faults`/`console-editor-interruption`/`console-theme` 均 passed。
