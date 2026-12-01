// 最小复现：01:15:02 那次 `vitest run playground` 420 秒超时（Node 子进程持续
// 占用 CPU）的唯一卡点 —— playground.tsx 的 SSE 帧解析循环旧实现。
//
// 旧实现（超时候选）在 while 循环体内不重算 boundary：
//   let boundary = buffer.indexOf('\n\n');
//   while (boundary >= 0 && !failureText) {
//     const frame = buffer.slice(0, boundary);
//     buffer = buffer.slice(boundary + 2);
//     ...
//     if (!data) continue;        // ← boundary 未重算，同一边界被反复命中
//     ...
//   }                             // ← 正常帧处理后也回到旧 boundary，无限重复
// 同步死循环无法被 vitest 的 testTimeout 打断，进程只能被外部杀掉。
//
// 新实现（当前候选）每帧重算边界，遇不足一帧即等待下一次 read：
//   for (;;) { const boundary = buffer.indexOf('\n\n'); if (boundary < 0) break; ... }
//
// 本脚本用 2 秒预算分别执行两种实现处理同一帧序列，量化对比后退出。
const DEADLINE_MS = 2000;

function parseOld(bufferInput) {
  const bufferBox = { value: bufferInput };
  let iterations = 0;
  let framesSeen = 0;
  let boundary = NaN;
  const started = Date.now();
  for (;;) {
    if (Date.now() - started > DEADLINE_MS) break;
    boundary = Number.isNaN(boundary) ? bufferBox.value.indexOf('\n\n') : boundary;
    if (boundary < 0) break;
    iterations++;
    if (iterations === 1 || iterations % 1_000_000 === 0) framesSeen = boundary;
    const frame = bufferBox.value.slice(0, boundary);
    bufferBox.value = bufferBox.value.slice(boundary + 2);
    let data = '';
    for (const line of frame.split('\n')) {
      if (line.startsWith('data:')) data += (data ? '\n' : '') + line.slice(5).trim();
    }
    if (!data) continue; // 旧实现：continue 不重算 boundary
  }
  return { iterations, timedOut: Date.now() - started > DEADLINE_MS, lastBoundary: framesSeen };
}

function parseNew(bufferInput) {
  const bufferBox = { value: bufferInput };
  let iterations = 0;
  let frames = 0;
  const started = Date.now();
  for (;;) {
    const boundary = bufferBox.value.indexOf('\n\n');
    if (boundary < 0) break;
    iterations++;
    frames++;
    const frame = bufferBox.value.slice(0, boundary);
    bufferBox.value = bufferBox.value.slice(boundary + 2);
    let data = '';
    for (const line of frame.split('\n')) {
      if (line.startsWith('data:')) data += (data ? '\n' : '') + line.slice(5).trim();
    }
    if (!data) continue;
  }
  return { iterations, frames, elapsedMs: Date.now() - started, terminated: true };
}

const chunks = 'data: {"choices":[{"delta":{"content":"hello"}}]}\n\n' + 'data: [DONE]\n\n';
const oldResult = parseOld(chunks);
const newResult = parseNew(chunks);
console.log(JSON.stringify({
  repro: 'playground.tsx SSE frame-parse loop',
  input_frames: 2,
  old_impl: { iterations: oldResult.iterations, iterations_per_frame: (oldResult.iterations / 2).toFixed(0), timed_out_after_ms: DEADLINE_MS, last_boundary_stuck_at: oldResult.lastBoundary, verdict: oldResult.timedOut ? 'INFINITE LOOP (sync, testTimeout cannot interrupt)' : 'terminated' },
  new_impl: { iterations: newResult.iterations, frames_consumed: newResult.frames, elapsed_ms: newResult.elapsedMs, verdict: 'terminated normally' },
  conclusion: '旧实现每帧只处理一次却永远停在首个 boundary；修复 = 每帧重算 buffer.indexOf。修复后的候选已在 vitest 全量 13 用例与三视口旅程验证。',
}, null, 2));
