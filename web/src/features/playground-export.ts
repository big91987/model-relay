// 把当前 Playground 会话按页面可见顺序导出为 Markdown。序列化只读取对话
// 正文、角色与状态这五个字段：Key、系统提示词、模型别名、请求 ID、用量与
// 耗时都不在输入类型里，避免配置或调试信息随导出泄漏。

export interface ExportableRound {
  user: string;
  assistant: string;
  status: 'pending' | 'complete' | 'stopped' | 'failed';
  errorText: string;
  errorHint: string;
}

function statusBlock(round: ExportableRound): string {
  if (round.status === 'pending') return '> 状态：生成中';
  if (round.status === 'stopped') return '> 状态：已停止（费用可能待确认）';
  if (round.status === 'failed') {
    const reason = round.errorHint ? `${round.errorText}；${round.errorHint}` : round.errorText;
    return `> 状态：失败（${reason}）`;
  }
  return '';
}

// 正文按原字节拼接：不转义、不 trim、不压缩空行、不包裹代码围栏，也不解析
// 正文里出现的 Markdown 标记。空回复不写占位文本，只用状态块说明真实状态。
export function renderPlaygroundMarkdown(rounds: readonly ExportableRound[]): string {
  const lines: string[] = ['# Playground 对话'];
  rounds.forEach((round, index) => {
    lines.push('', `## 第 ${index + 1} 轮`, '', '**用户**', '', round.user, '', '**模型**');
    if (round.assistant) lines.push('', round.assistant);
    const status = statusBlock(round);
    if (status) lines.push('', status);
  });
  return `${lines.join('\n')}\n`;
}

export function playgroundMarkdownFilename(at: Date): string {
  const pad = (value: number) => String(value).padStart(2, '0');
  const date = `${at.getFullYear()}${pad(at.getMonth() + 1)}${pad(at.getDate())}`;
  const time = `${pad(at.getHours())}${pad(at.getMinutes())}${pad(at.getSeconds())}`;
  return `playground-${date}-${time}.md`;
}

// 下载完全在本地完成；任何一步抛错都向上传播，由页面统一提示并允许重试。
export function savePlaygroundMarkdown(rounds: readonly ExportableRound[], filename: string): void {
  const blob = new Blob([renderPlaygroundMarkdown(rounds)], { type: 'text/markdown;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = filename;
  anchor.click();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}
