# 同版线索复核：创建受理与后台取任务的样音竞态（执行 11）

- Run `eaf5894eafeacd6ad87b72e1f8ddf73f`；节点 development；执行 11 追加复核。
- 验收范围不变（Issue #182 / AC-1～AC-10）；本文件是本轮单独证据，独立 QA 可同版复核。
- 受控样音：内存生成的 10.000 秒 WAV；受控 MiniMax 测试上游（显式测试夹具，非真实供应商）。未使用真实个人样音或私有凭据。

## 线索与源码复核

原顺序（修复前）：
1. `speechCloneReadMultipart` 把样音写入随机 intake 临时文件。
2. `admitSpeechClone` 在事务内写入 `speech_clone_jobs(state='accepted')` 并提交。
3. `speechCloneCreate` 返回前才 `stageSpeechCloneSample`，把 intake 改名为 `sample-<request_id>`。
4. 后台 `processSpeechCloneJobs` 每 2 秒读取 `state IN('accepted','uploaded')`；`processSpeechCloneUpload` 在目标路径缺文件时直接 `settleSpeechCloneInterrupted`。

因此在第 2、3 步之间被 worker 取到的 `accepted` 行，会被误判为 `failed/speech_clone_interrupted`，尽管请求本身有效且样音就在 intake 路径等待改名。

## 红证据（修复前顺序，受控复现）

用临时探针按原顺序执行：`admitSpeechClone` 提交 → 立即 `processSpeechCloneJobs` → 再把 intake 改名到确定性路径（探针已在取证后删除）。

```
RED_PROBE state=failed error=speech_clone_interrupted uploads=0 clones=0
```

结论：竞态真实存在；窗口内被取走的有效请求会提前失败，虽然未触达上游（uploads=0, clones=0）。

## 修正

把样音放置提前到受理提交之前，消除“行可见但字节未就位”的状态：

- `speechCloneCreate` 先 `randomSecret(16)` 生成请求标识，`os.Rename` intake → `speechCloneSamplePath(requestID)`，再调用 `admitSpeechClone`。
- `admitSpeechClone` 接收调用方传入的 `requestID`（不再在事务内生成），其余受理内容不变。
- 受理失败/幂等回放/跨标签页收敛时删除已放置的私有样音；成功后行可见时字节已在确定性路径。
- 删除不再使用的 `stageSpeechCloneSample`；`processSpeechCloneUpload` 的缺文件分支保留为运行时丢文件的兜底。

不变项：schema 仍 11；API、前端与视觉无变化；`accepted` 的取消/重启语义不变；真实重启时的缺样音仍由 `recoverSpeechClones` 落 `failed/speech_clone_interrupted` 且零上游调用。

## 绿证据（修复后）

| 用例 | 断言 | 结果 |
|---|---|---|
| `TestSpeechCloneAdmissionStagesSampleBeforePickup`（新增） | 202 后记录为 `accepted` 而非提前失败；确定性样音路径已存在；紧接一次 worker 轮次 → `ready`/试听 `ready`，上游上传=1、复刻=1；再跑一轮仍为 1/1；临时目录为空 | 通过 |
| `TestSpeechCloneRestartWithoutSampleSettlesInterrupted`（新增） | 关闭并重开 store（启动清空私有目录）后 `recoverSpeechClones` 把 accepted 落为 `failed/speech_clone_interrupted`，受理 `pending=0/fee_reserved=0`，上游上传=0、复刻=0 | 通过 |
| `TestSpeechCloneAcceptedWithoutSampleSettlesInterrupted`（既有） | 运行中缺样音的兜底仍落 interrupted 且零上游调用 | 通过 |
| `go test -race ./internal/relay -run 'TestSpeechClone|TestSpeechAsync'` | 全部通过 | 通过 |
| `go test -race ./internal/relay -run 'TestSpeech\|TestWriteSpeech\|TestReconciliation\|TestLedger'` | 全部通过 | 通过 |

真实 MiniMax 复刻/试听/删除仍为未验（无私有配置与已授权样音）；本文件不声称真实账号结论。
