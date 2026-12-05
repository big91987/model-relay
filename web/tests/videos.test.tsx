import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { VideosPage } from '../src/features/videos';
import { ConsoleContext, type ConsoleContextValue } from '../src/shared/context';

// 离线复现视频任务页行为：目录 kind 过滤、本地校验、幂等提交、状态/费用/
// 纠正呈现与轮询节拍。全部 HTTP 走 ApiClient 桩；不注入演示数据。

const catalog = [
  { alias: 'video-a', enabled: true, kind: 'video', provider: 'minimax' },
  { alias: 'video-seedance', enabled: true, kind: 'video', provider: 'seedance' },
  { alias: 'video-mixed', enabled: true, kind: 'video', provider: '' },
  { alias: 'chat-b', enabled: true, kind: 'chat', provider: '' },
  { alias: 'video-off', enabled: false, kind: 'video', provider: 'minimax' },
];

const runningTask = { id: 'task-r', alias: 'video-a', provider: 'minimax', mode: 'text_to_video', state: 'running', artifact_state: 'none', usage_seconds: null, created_at: '2026-12-01T00:00:00Z', query_expired: false };
const doneTask = { id: 'task-d', alias: 'video-a', provider: 'minimax', mode: 'first_frame', state: 'succeeded', artifact_state: 'ready', usage_seconds: 6, created_at: '2026-11-30T00:00:00Z', query_expired: false };

interface DetailHost {
  host: HTMLDivElement;
  root: Root;
}

function consoleStub({ list = catalog, tasks = [] as any[] } = {}) {
  const value = {
    collection: vi.fn(async () => list),
    scoped: vi.fn((path: string) => `scoped:${path}`),
    api: { request: vi.fn(), upload: vi.fn(), download: vi.fn(), url: vi.fn((path: string) => '/admin/api/' + path) },
    notice: vi.fn(),
    closeDetail: vi.fn(),
    detail: vi.fn(),
    user: { id: 'user-1', account: 'admin', platform: true },
    tenant: 'tenant-1',
  } as unknown as ConsoleContextValue;
  const responses = [...tasks];
  value.api.request = vi.fn(async (_path: string, method?: string) => {
    if (method === undefined || method === 'GET') return responses.shift() ?? { data: [] };
    return { id: 'task-1', state: 'queued', mode: 'text_to_video' };
  });
  return { value, responses };
}

// 详情抽屉在真实外壳由 DetailDialog 承载；组件测试用受控宿主渲染同一份
// ReactNode，让详情断言可以就地检查。
function attachDetailHost(value: ConsoleContextValue): DetailHost[] {
  const hosts: DetailHost[] = [];
  value.detail = vi.fn((_title: string, content: ReactNode, actions?: { label: string; onClick: () => void | Promise<void> }[]) => {
    const host = document.createElement('div');
    host.setAttribute('data-testid', 'detail-host');
    document.body.appendChild(host);
    const entry: DetailHost = { host, root: createRoot(host) };
    hosts.push(entry);
    entry.root.render(
      <>
        {content}
        {(actions ?? []).map(action => (
          <button key={action.label} type="button" onClick={() => void Promise.resolve(action.onClick())}>{action.label}</button>
        ))}
      </>,
    );
  });
  value.closeDetail = vi.fn(() => {
    while (hosts.length) {
      const item = hosts.pop()!;
      item.root.unmount();
      item.host.remove();
    }
  });
  return hosts;
}

async function readyVideos(stub = consoleStub()) {
  render(
    <ConsoleContext.Provider value={stub.value}>
      <VideosPage />
    </ConsoleContext.Provider>,
  );
  await waitFor(() => expect(stub.value.collection).toHaveBeenCalled());
  await screen.findByLabelText('视频模型');
  return stub;
}

function postCalls(stub: ReturnType<typeof consoleStub>): any[][] {
  return (stub.value.api.request as ReturnType<typeof vi.fn>).mock.calls.filter((call: any[]) => call[1] === 'POST');
}

beforeEach(() => {
  window.history.replaceState(null, '', '/admin');
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('视频模型目录', () => {
  it('只提供目录中启用且 kind=video 的模型', async () => {
    await readyVideos();
    const options = [...screen.getByLabelText('视频模型').querySelectorAll('option')].map(option => option.value);
    expect(options).toEqual(['video-a']);
    expect((screen.getByLabelText('视频模型') as HTMLSelectElement).value).toBe('video-a');
    // 混配/未配置厂商的模型不可选，并给出可读提示（AC-1.3/1.4）。
    await screen.findByText(/有 1 个视频模型因厂商混配、未配置或远端模型不符合固定值而不可选/);
  });

  it('无视频模型时如实待配置，提交不可用', async () => {
    const empty = consoleStub({ list: catalog.filter(entry => entry.kind !== 'video') });
    await readyVideos(empty);
    expect((empty.value.collection as ReturnType<typeof vi.fn>).mock.calls[0][0]).toContain('catalog');
    await screen.findByText(/待配置：请先在模型托管中创建 kind=video 模型、为其配置可用厂商并授权本租户/);
    expect(screen.getByRole('button', { name: '提交视频任务' })).toBeDisabled();
  });

  it('目录读取失败显示错误与重试，不降级为自由文本', async () => {
    const stub = consoleStub();
    stub.value.collection = vi.fn().mockRejectedValueOnce(new Error('存储暂时不可用')).mockResolvedValue(catalog);
    render(
      <ConsoleContext.Provider value={stub.value}>
        <VideosPage />
      </ConsoleContext.Provider>,
    );
    await screen.findByText(/读取模型目录失败：存储暂时不可用/);
    fireEvent.click(screen.getByRole('button', { name: '重新读取目录' }));
    await waitFor(() => expect(screen.getByLabelText('视频模型').textContent).toContain('video-a'));
  });
});

describe('厂商选择与按厂商参数', () => {
  it('厂商下拉过滤模型并显示当前厂商；切换清空厂商专属参数', async () => {
    const stub = await readyVideos();
    const providerSelect = screen.getByLabelText('厂商') as HTMLSelectElement;
    const providerOptions = [...providerSelect.querySelectorAll('option')].map(option => option.value);
    expect(providerOptions).toEqual(['minimax', 'seedance']);
    // 混配/空厂商的模型不会出现在任何厂商的可选列表。
    const modelOptions = [...screen.getByLabelText('视频模型').querySelectorAll('option')].map(option => option.value);
    expect(modelOptions).toEqual(['video-a']);
    fireEvent.change(screen.getByLabelText('提示词'), { target: { value: 'provider switch' } });
    fireEvent.change(screen.getByLabelText('分辨率（可留空）'), { target: { value: '768P' } });
    fireEvent.change(screen.getByLabelText('宽高比 W:H（可留空）'), { target: { value: '16:9' } });
    fireEvent.change(providerSelect, { target: { value: 'seedance' } });
    expect((screen.getByLabelText('视频模型') as HTMLSelectElement).value).toBe('video-seedance');
    expect((screen.getByLabelText('分辨率（可留空）') as HTMLSelectElement).value).toBe('');
    const ratio = screen.getByLabelText('宽高比（可留空）') as HTMLSelectElement;
    expect(ratio.value).toBe('');
    const seedanceResolutions = [...screen.getByLabelText('分辨率（可留空）').querySelectorAll('option')].map(option => option.value);
    expect(seedanceResolutions).toEqual(['', '480p', '720p', '1080p', '4k']);
    expect(screen.getByText(/官方建议约 500 汉字/)).toBeTruthy();
    fireEvent.change(screen.getByLabelText('分辨率（可留空）'), { target: { value: '4k' } });
    fireEvent.change(ratio, { target: { value: 'adaptive' } });
    fireEvent.click(screen.getByRole('button', { name: '提交视频任务' }));
    await waitFor(() => expect(postCalls(stub).length).toBe(1));
    expect(postCalls(stub)[0][2]).toEqual({ alias: 'video-seedance', prompt: 'provider switch', resolution: '4k', ratio: 'adaptive' });
  });

  it('两厂商的参数域互不串用：MiniMax 拒绝 adaptive，Seedance 只提供枚举比例与小写分辨率', async () => {
    const stub = await readyVideos();
    fireEvent.change(screen.getByLabelText('提示词'), { target: { value: 'ratio check' } });
    fireEvent.change(screen.getByLabelText('宽高比 W:H（可留空）'), { target: { value: 'adaptive' } });
    fireEvent.click(screen.getByRole('button', { name: '提交视频任务' }));
    await screen.findByText('宽高比需为 W:H 格式，例如 16:9');
    fireEvent.change(screen.getByLabelText('厂商'), { target: { value: 'seedance' } });
    const resolutions = [...screen.getByLabelText('分辨率（可留空）').querySelectorAll('option')].map(option => option.value);
    expect(resolutions).not.toContain('768P');
    expect(resolutions).not.toContain('2K');
    const ratios = [...(screen.getByLabelText('宽高比（可留空）') as HTMLSelectElement).querySelectorAll('option')].map(option => option.value);
    expect(ratios).toContain('adaptive');
    expect(ratios).toContain('21:9');
    expect(postCalls(stub)).toHaveLength(0);
  });

  it('Seedance 按 token 展示用量，MiniMax 按秒展示', async () => {
    const seedanceTask = { ...doneTask, id: 'task-s', alias: 'video-seedance', provider: 'seedance', usage_seconds: null, usage_tokens: 1234 };
    const stub = consoleStub({ tasks: [{ data: [doneTask, seedanceTask] }] });
    await readyVideos(stub);
    await screen.findByText('6 秒');
    expect(screen.getByText('1234 token')).toBeTruthy();
  });
});

describe('提交本地校验与幂等', () => {
  it('提示词超限、时长与宽高比违规在本地拒绝，不发起提交', async () => {
    const stub = await readyVideos();
    fireEvent.change(screen.getByLabelText('提示词'), { target: { value: '长'.repeat(7001) } });
    fireEvent.click(screen.getByRole('button', { name: '提交视频任务' }));
    await screen.findByText('提示词超过 7000 字符上限');
    fireEvent.change(screen.getByLabelText('提示词'), { target: { value: 'ok prompt' } });
    fireEvent.change(screen.getByLabelText('时长秒（4–15，可留空）'), { target: { value: '16' } });
    fireEvent.click(screen.getByRole('button', { name: '提交视频任务' }));
    await screen.findByText('时长必须是 4–15 的整数秒');
    fireEvent.change(screen.getByLabelText('时长秒（4–15，可留空）'), { target: { value: '' } });
    fireEvent.change(screen.getByLabelText('宽高比 W:H（可留空）'), { target: { value: '16/9' } });
    fireEvent.click(screen.getByRole('button', { name: '提交视频任务' }));
    await screen.findByText('宽高比需为 W:H 格式，例如 16:9');
    expect(postCalls(stub)).toHaveLength(0);
  });

  it('提交成功：携带幂等键与仅已填参数；同内容重放复用同一操作标识', async () => {
    const stub = await readyVideos();
    fireEvent.change(screen.getByLabelText('提示词'), { target: { value: 'prompt one' } });
    fireEvent.change(screen.getByLabelText('时长秒（4–15，可留空）'), { target: { value: '6' } });
    fireEvent.click(screen.getByRole('button', { name: '提交视频任务' }));
    await waitFor(() => expect(postCalls(stub).length).toBe(1));
    const [path, , body, firstOperation] = postCalls(stub)[0];
    expect(path).toBe('scoped:video-tasks');
    expect(body).toEqual({ alias: 'video-a', prompt: 'prompt one', duration: 6 });
    expect(firstOperation).toBeTruthy();
    // 提交期间按钮禁用是用户可感知的忙锁；重放断言必须先等本次提交结束，
    // 否则点击会被忙锁按设计吞掉（高负载下 waitFor 可能在忙锁释放前返回）。
    const submitButton = () => screen.getByRole('button', { name: '提交视频任务' });
    await waitFor(() => expect(submitButton()).not.toBeDisabled());
    // 同内容再次提交：同一操作标识（至多一个厂商任务）。
    fireEvent.click(submitButton());
    await waitFor(() => expect(postCalls(stub).length).toBe(2));
    expect(postCalls(stub)[1][3]).toBe(firstOperation);
    // 修改内容后提交：新操作标识。
    await waitFor(() => expect(submitButton()).not.toBeDisabled());
    fireEvent.change(screen.getByLabelText('提示词'), { target: { value: 'prompt two' } });
    fireEvent.click(submitButton());
    await waitFor(() => expect(postCalls(stub).length).toBe(3));
    expect(postCalls(stub)[2][3]).not.toBe(firstOperation);
    expect((stub.value.notice as ReturnType<typeof vi.fn>).mock.calls.some(call => String(call[0]).includes('已提交视频任务 task-1'))).toBe(true);
  });

  it('可选参数留空时不携带字段；首帧存在时携带 image_id', async () => {
    const stub = await readyVideos();
    fireEvent.change(screen.getByLabelText('提示词'), { target: { value: 'bare' } });
    fireEvent.click(screen.getByRole('button', { name: '提交视频任务' }));
    await waitFor(() => expect(postCalls(stub).length).toBe(1));
    expect(postCalls(stub)[0][2]).toEqual({ alias: 'video-a', prompt: 'bare' });
    (stub.value.api.upload as ReturnType<typeof vi.fn>).mockResolvedValueOnce({ id: 'image-1', width: 320, height: 300, bytes: 1234 });
    const input = screen.getByLabelText(/首帧图片（可选；留空为文生视频）/) as HTMLInputElement;
    Object.defineProperty(input, 'files', { value: [new File([new Uint8Array([1, 2, 3])], 'frame.png', { type: 'image/png' })], configurable: true });
    fireEvent.change(input);
    await screen.findByText(/已上传首帧 image-1/);
    fireEvent.change(screen.getByLabelText('提示词'), { target: { value: 'with frame' } });
    fireEvent.click(screen.getByRole('button', { name: '提交视频任务' }));
    await waitFor(() => expect(postCalls(stub).length).toBe(2));
    expect(postCalls(stub)[1][2].image_id).toBe('image-1');
    expect((stub.value.api.upload as ReturnType<typeof vi.fn>).mock.calls[0][0]).toBe('scoped:video-images?provider=minimax');
  });

  it('客户端预检拒绝非支持格式与超限大小，不发起上传', async () => {
    const stub = await readyVideos();
    const input = screen.getByLabelText(/首帧图片（可选；留空为文生视频）/) as HTMLInputElement;
    Object.defineProperty(input, 'files', { value: [new File([new Uint8Array([1, 2, 3])], 'frame.gif', { type: 'image/gif' })], configurable: true });
    fireEvent.change(input);
    await screen.findByText('图片格式无效：仅支持 JPEG、PNG、WebP');
    Object.defineProperty(input, 'files', { value: [new File([new Uint8Array(31 * 1024 * 1024)], 'big.png', { type: 'image/png' })], configurable: true });
    fireEvent.change(input);
    await screen.findByText('图片超过 30MiB 上限');
    expect(stub.value.api.upload).not.toHaveBeenCalled();
  });
});

describe('任务列表与详情呈现', () => {
  it('状态、输入类型、费用未知与用量如实展示', async () => {
    const stub = consoleStub({ tasks: [{ data: [runningTask, doneTask] }] });
    await readyVideos(stub);
    await screen.findByText('处理中');
    expect(screen.getByText('文生视频')).toBeTruthy();
    expect(screen.getByText('首帧图生视频')).toBeTruthy();
    // 列表费用恒为「未知」：表单外的行内费用与用量各按数据展示。
    expect(screen.getAllByText('未知').length).toBeGreaterThanOrEqual(2);
    expect(screen.getByText('成功')).toBeTruthy();
    expect(screen.getByText('6 秒')).toBeTruthy();
    expect(screen.getAllByText('MiniMax').length).toBeGreaterThan(0);
    expect(screen.queryByText('0')).toBeNull();
  });

  it('失败任务详情呈现原因与纠正方向；回填后提交产生新操作标识', async () => {
    const failed = { ...runningTask, id: 'task-f', prompt: 'controlled rejected', state: 'failed', error_code: 'video_content_rejected' };
    const stub = consoleStub({ tasks: [{ data: [failed] }] });
    (stub.value.api.request as ReturnType<typeof vi.fn>).mockImplementation(async (path: string, method?: string) => {
      if (method === 'POST') return { id: 'task-new', state: 'queued' };
      if (String(path).includes('task-f')) return failed;
      return { data: [failed] };
    });
    attachDetailHost(stub.value);
    await readyVideos(stub);
    await screen.findByText('失败');
    fireEvent.click(screen.getByRole('button', { name: '查看' }));
    await screen.findByText('供应商判定内容敏感（提示词或图片）');
    expect(screen.getByText('请修改提示词或更换图片后重新提交。')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '按此任务重新填写' }));
    await screen.findByText(/已按失败任务回填表单/);
    fireEvent.click(screen.getByRole('button', { name: '提交视频任务' }));
    await waitFor(() => expect(postCalls(stub).length).toBe(1));
  });

  it('提交结果未知与查询窗口过期在详情中如实标注', async () => {
    const unknown = { ...runningTask, id: 'task-u', state: 'create_unknown', operation: 'op-u' };
    const expired = { ...runningTask, id: 'task-e', query_expired: true };
    const stub = consoleStub({ tasks: [{ data: [unknown, expired] }] });
    (stub.value.api.request as ReturnType<typeof vi.fn>).mockImplementation(async (path: string, method?: string) => {
      if (String(path).startsWith('operations/')) return { object_id: 'task-u', action: 'video_task.create' };
      if (String(path).includes('task-u')) return unknown;
      if (String(path).includes('task-e')) return expired;
      return { data: [unknown, expired] };
    });
    attachDetailHost(stub.value);
    await readyVideos(stub);
    await screen.findByText('提交结果未知');
    const rows = screen.getAllByRole('button', { name: '查看' });
    fireEvent.click(rows[0]);
    await screen.findByText(/供应商创建调用未确认完成/);
    fireEvent.click(screen.getByRole('button', { name: '安全读回操作' }));
    await waitFor(() => expect((stub.value.notice as ReturnType<typeof vi.fn>).mock.calls.some(call => String(call[0]).includes('安全读回'))).toBe(true));
    stub.value.closeDetail();
    fireEvent.click(rows[1]);
    await screen.findByText(/已超出供应商查询窗口，无法再查询/);
  });

  it('预览使用同源授权成品地址，不经 Blob', async () => {
    const stub = consoleStub({ tasks: [{ data: [doneTask] }] });
    attachDetailHost(stub.value);
    await readyVideos(stub);
    await screen.findByText('成功');
    fireEvent.click(screen.getByRole('button', { name: '查看' }));
    await screen.findByRole('button', { name: '预览' });
    fireEvent.click(screen.getByRole('button', { name: '预览' }));
    await waitFor(() => {
      const player = document.getElementById('video-artifact-player') as HTMLVideoElement;
      expect(player).toBeTruthy();
      // 同源相对地址由共享传输生成；媒体元素请求天然携带会话 Cookie，
      // 服务端仍按会话与租户范围校验（控制台 CSP 只放行 'self'）。
      expect(player.getAttribute('src')).toBe('/admin/api/scoped:video-tasks/task-d/artifact');
      expect(stub.value.api.url).toHaveBeenCalledWith('scoped:video-tasks/task-d/artifact');
      expect(player.hidden).toBe(false);
    });
    expect(stub.value.api.download).not.toHaveBeenCalled();
    stub.value.closeDetail();
  });

  it('媒体加载失败给出明确提示并隐藏播放器，不伪造成功', async () => {
    const stub = consoleStub({ tasks: [{ data: [doneTask] }] });
    attachDetailHost(stub.value);
    await readyVideos(stub);
    await screen.findByText('成功');
    fireEvent.click(screen.getByRole('button', { name: '查看' }));
    await screen.findByRole('button', { name: '预览' });
    fireEvent.click(screen.getByRole('button', { name: '预览' }));
    const player = await waitFor(() => {
      const element = document.getElementById('video-artifact-player') as HTMLVideoElement;
      expect(element.getAttribute('src')).toBeTruthy();
      return element;
    });
    fireEvent.error(player);
    await waitFor(() => expect((stub.value.notice as ReturnType<typeof vi.fn>).mock.calls.some(call => String(call[0]).includes('预览不可用：成品可能已失效或会话已过期'))).toBe(true));
    await waitFor(() => {
      const current = document.getElementById('video-artifact-player') as HTMLVideoElement | null;
      expect(current).toBeTruthy();
      expect(current!.hidden).toBe(true);
      expect(current!.getAttribute('src')).toBeNull();
    });
    stub.value.closeDetail();
  });

  it('产物未就绪时不显示预览与下载入口', async () => {
    const pending = { ...doneTask, id: 'task-p', artifact_state: 'pending' };
    const unavailable = { ...doneTask, id: 'task-u2', artifact_state: 'unavailable' };
    const stub = consoleStub({ tasks: [{ data: [pending, unavailable] }] });
    attachDetailHost(stub.value);
    await readyVideos(stub);
    await screen.findAllByText('成功');
    const rows = screen.getAllByRole('button', { name: '查看' });
    fireEvent.click(rows[0]);
    await screen.findByText('获取中');
    expect(screen.queryByRole('button', { name: '预览' })).toBeNull();
    expect(screen.queryByRole('button', { name: '下载视频' })).toBeNull();
    stub.value.closeDetail();
    fireEvent.click(screen.getAllByRole('button', { name: '查看' })[1]);
    await screen.findByText('已无法取回');
    expect(screen.queryByRole('button', { name: '预览' })).toBeNull();
    expect(screen.queryByRole('button', { name: '下载视频' })).toBeNull();
    stub.value.closeDetail();
  });

  it('存在非终态行时按 10 秒节拍注册轮询，卸载时清理', async () => {
    const original = window.setInterval.bind(window);
    const intervalSpy = vi.spyOn(window, 'setInterval').mockImplementation(((handler: any, timeout?: any, ...rest: any[]) => original(handler, timeout, ...rest)) as any);
    const clearSpy = vi.spyOn(window, 'clearInterval');
    const running = consoleStub({ tasks: [{ data: [runningTask] }] });
    const view = render(
      <ConsoleContext.Provider value={running.value}>
        <VideosPage />
      </ConsoleContext.Provider>,
    );
    await screen.findByText('处理中');
    await waitFor(() => expect(intervalSpy.mock.calls.some((call: any[]) => call[1] === 10000)).toBe(true));
    view.unmount();
    expect(clearSpy).toHaveBeenCalled();
    // 全部终态：不注册轮询。
    (intervalSpy.mock.calls as any[]).length = 0;
    const settled = consoleStub({ tasks: [{ data: [doneTask] }] });
    render(
      <ConsoleContext.Provider value={settled.value}>
        <VideosPage />
      </ConsoleContext.Provider>,
    );
    await screen.findByText('成功');
    await new Promise(resolve => setTimeout(resolve, 20));
    expect(intervalSpy.mock.calls.some((call: any[]) => call[1] === 10000)).toBe(false);
  });
});
