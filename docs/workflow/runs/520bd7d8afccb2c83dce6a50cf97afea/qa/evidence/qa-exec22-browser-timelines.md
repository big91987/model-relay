# QA 独立浏览器旅程时间线（执行 22，同一候选）

- 候选：HEAD `23fb64177dd790ca5be7a3e7b2cd74172ebc28c9` + 工作树改动；`go run ./tests/evidence` 复算 `working_tree_sha256=369c2140459199da4079d2a46ada891e5eca5a5ca37133f8e72db1fb4348e27a`（277 文件），与固定回归执行 20 的 `source_before/source_after` 一致。
- 工具：项目「项目浏览器测试」工具（真实 Go 服务进程内处理器、受控 loopback 上游、显式测试上游 `provider=controlled_http_not_supplier`），scope 390 / 1280 / 1440。
- 结果：三个 scope 均 `exit 0`，`BROWSER_CONSOLE result=passed`。每轮约 82–84s。

## 1. 首播四时点（同一请求，epoch 毫秒）

受控上游先写出首段 138240 字节（约 43s 静音 MP3 的前 80%），**暂扣**剩余帧与终止事件；页面在媒体元素进入实际播放（`playing` 且随后非零 `currentTime`）后才调用 `/test/speech-stream-release`，夹具随后发送剩余音频与终止并记录终止时间。断言链：`first_chunk <= first_buffered <= first_play`；播放前 `release=terminal=0`；`release` 在播放和非零进度之后；`terminal` 在释放之后；最终 `first_play < terminal`。

| scope | 上游首段 | 浏览器可解码 | 实际播放 | 非零进度 | 测试释放 | 上游终止 | 首播早于终止 |
|---|---|---|---|---|---|---|---|
| 390 | 1796313942255（138240 字节） | 1796313942373 | 1796313942373 | 1796313942541，`currentTime=0.090143` | 1796313942575 | 1796313942577 | true（204ms） |
| 1280 | 1796314026970（138240 字节） | 1796314027068 | 1796314027068 | 1796314027264，`currentTime=0.114698` | 1796314027316 | 1796314027317 | true（249ms） |
| 1440 | 1796314110702（138240 字节） | 1796314110790 | 1796314110790 | 1796314110966，`currentTime=0.096433` | 1796314111025 | 1796314111027 | true（237ms） |

原始输出行（本项目浏览器工具本次运行）：

```
{"suite":"speech-stream-timeline","width":390,"request_id":"qEsDdNpXLuNkUSz27YeFKQ","first_chunk_ms":1796313942255,"first_chunk_bytes":138240,"first_buffered_ms":1796313942373,"first_play_ms":1796313942373,"release_ms":1796313942575,"terminal_ms":1796313942577,"ready_state_at_play":4,"buffered_end_at_play":0.9,"current_time_at_play":0,"progress_ms":1796313942541,"progress_current_time":0.090143,"first_play_before_terminal":true}
{"suite":"speech-stream-timeline","width":1280,"request_id":"DmXaNMKj1yIHbn2r-5tSXg","first_chunk_ms":1796314026970,"first_chunk_bytes":138240,"first_buffered_ms":1796314027068,"first_play_ms":1796314027068,"release_ms":1796314027316,"terminal_ms":1796314027317,"ready_state_at_play":4,"buffered_end_at_play":0.792,"current_time_at_play":0,"progress_ms":1796314027264,"progress_current_time":0.114698,"first_play_before_terminal":true}
{"suite":"speech-stream-timeline","width":1440,"request_id":"MRaUa0iIckQBuGiqarg6Yg","first_chunk_ms":1796314110702,"first_chunk_bytes":138240,"first_buffered_ms":1796314110790,"first_play_ms":1796314110790,"release_ms":1796314111025,"terminal_ms":1796314111027,"ready_state_at_play":4,"buffered_end_at_play":0.684,"current_time_at_play":0,"progress_ms":1796314110966,"progress_current_time":0.096433,"first_play_before_terminal":true}
```

## 2. 同轮通过的用户操作断言（每个 scope 都执行）

`tests/browser/console.mjs` 的 `console-real-go-ui` 语音阶段在同一真实服务上断言：

- 受理响应 `state=started`、`usage_characters=null`、`fee_status=pending`、一次性 `stream_url`；首播时页面仍显示「正在生成并播放…」。
- 完成后页面显示 request id、字符用量 16、费用 `0.000016 USD`、下载 MP3、日志入口；调用日志详情 `usage_characters=16`、`confirmed_characters=16`、charge entry 字符 16 / fee 16 / cost 8。
- 停止：先到达实际播放，再点击「停止朗读」；页面进入 `stopped`、媒体元素被移除、用量/费用显示「未知」而非 0；受控上游取消计数增加；模式恢复后立即重新生成，得到新的 request id 并成功完成。
- 双击提交：同步两次 `click()` 只产生 1 次上游合成。
- 截断失败：页面进入 `failed` 且显示可读原因，无音频；随后正常模式重试成功。
- 自动播放拒绝：注入首次 `play()` 以 `NotAllowedError` 拒绝，页面显示「浏览器已阻止自动播放」与「开始播放」；显式播放后实际播放成功，且上游合成次数不增加。
- 授权/音色/失败恢复：空音色目录、鉴权失败、恢复；模型/Key/租户选择沿用既有旅程。
- 三视口停止/再生成控件可见可操作；390px 无溢出。

## 3. 局限

- 无头 Chromium 无音频输出设备；证据是媒体元素实际 `playing`、非零 `currentTime`、非空可解码缓冲，且终止事件被暂扣到播放确认之后，不是“收到首字节”或“下载完成”。
- 仅 Chromium 主路径；Safari/Firefox 的 Range/自动播放差异不在本次证据范围。
