const encoder = new TextEncoder();
function abortableSse(chunks, requestId = 'req-1') {
  const holds = chunks.slice(1).map(() => {
    let release;
    const promise = new Promise(resolve => { release = resolve; });
    return { promise, release };
  });
  let index = 0;
  let signal = null;
  let streamController = null;
  const abortError = () => new DOMException('The operation was aborted.', 'AbortError');
  const stream = new ReadableStream({
    start(controller) { streamController = controller; },
    async pull(controller) {
      if (index >= chunks.length) { controller.close(); return; }
      const hold = index > 0 ? holds[index - 1] : null;
      if (hold) {
        await Promise.race([
          hold.promise,
          new Promise((_, reject) => { signal?.addEventListener('abort', () => reject(abortError()), { once: true }); }),
        ]);
      }
      controller.enqueue(encoder.encode(chunks[index++]));
    },
  });
  const response = new Response(stream, { status: 200, headers: { 'x-request-id': requestId } });
  return {
    response,
    wire(signalIn) { signal = signalIn; signalIn.addEventListener('abort', () => { try { streamController.error(abortError()); } catch {} }, { once: true }); },
    open: (count = 1) => { for (let step = 0; step < count; step++) holds[step]?.release(); },
  };
}
const controller = new AbortController();
const { response, wire, open } = abortableSse(['data: a\n\n', 'data: b\n\n']);
wire(controller.signal);
const reader = response.body.getReader();
const first = await reader.read();
console.log('first read done=', first.done, 'text=', new TextDecoder().decode(first.value ?? new Uint8Array()));
setTimeout(() => { console.log('aborting'); controller.abort(); }, 100);
try {
  const second = await reader.read();
  console.log('second read done=', second.done, 'text=', new TextDecoder().decode(second.value ?? new Uint8Array()));
} catch (error) {
  console.log('second read rejected:', error.name, error.message);
}
