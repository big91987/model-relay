# 独立 QA 浏览器证据（执行 16）

- 工具：项目「项目浏览器测试」run，scope 390 / 1280 / 1440；真实 Go 产品处理器 + 显式受控 HTTP 上游（`provider=controlled_http_not_supplier`），不是真实供应商。
- 时间：2026-12-03T14:53:58Z 起，三视口各自 `exit 0`。
- 局限：无头 Chromium 无音频输出设备；以下 `first_play_ms` 是媒体元素进入 `playing` 且随后 `currentTime>0` 的可观察代理，不是“收到首字节/下载完成”。

## 1280

```json
{"suite":"speech-stream-timeline","width":1280,"request_id":"PjyF4RdnbL6a9HELdzs0mg","first_chunk_ms":1796309672022,"first_chunk_bytes":138240,"first_buffered_ms":1796309672137,"first_play_ms":1796309672137,"release_ms":1796309672361,"terminal_ms":1796309672363,"ready_state_at_play":4,"buffered_end_at_play":1.224,"current_time_at_play":0,"progress_ms":1796309672303,"progress_current_time":0.086968,"first_play_before_terminal":true}
BROWSER_CONSOLE width=1280 result=passed provider=controlled_http_not_supplier
```

## 390

```json
{"suite":"speech-stream-timeline","width":390,"request_id":"iTujn7BqlAr6j7jEJaD9bA","first_chunk_ms":1796309757262,"first_chunk_bytes":138240,"first_buffered_ms":1796309757355,"first_play_ms":1796309757355,"release_ms":1796309757562,"terminal_ms":1796309757563,"ready_state_at_play":4,"buffered_end_at_play":0.828,"current_time_at_play":0,"progress_ms":1796309757523,"progress_current_time":0.091451,"first_play_before_terminal":true}
BROWSER_CONSOLE width=390 result=passed provider=controlled_http_not_supplier
```

## 1440

```json
{"suite":"speech-stream-timeline","width":1440,"request_id":"C6-aNi5lEKgTsmQpPEpGXQ","first_chunk_ms":1796309841211,"first_chunk_bytes":138240,"first_buffered_ms":1796309841323,"first_play_ms":1796309841323,"release_ms":1796309841537,"terminal_ms":1796309841538,"ready_state_at_play":4,"buffered_end_at_play":0.684,"current_time_at_play":0,"progress_ms":1796309841480,"progress_current_time":0.083526,"first_play_before_terminal":true}
BROWSER_CONSOLE width=1440 result=passed provider=controlled_http_not_supplier
```

## 三视口共同覆盖

`console-real-go-ui` 覆盖：12 个页面、视频文本/首帧提交、Keys 搜索与恢复、作用域签发/调用/账本/限额拒绝、弹窗键盘、秘密清理、Playground 多轮流式、Markdown 导出、调用日志按 request id 精确查询与空态/非法时间恢复；语音阶段覆盖首播、完成后字符/费用/下载/日志一致、停止→立即再生成、截断失败→恢复、双击一次上游、自动播放拒绝→显式播放无额外上游、音色空/鉴权失败/恢复。

本会话截图（独立采集）：`speech-form-1280.png`、`speech-stream-1280.png`、`speech-stream-390.png`、`speech-stream-1440.png`、`speech-result-1280.png`。
