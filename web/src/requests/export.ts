import type { ConsoleContextValue } from '../shared/context';
import { isStale } from '../shared/errors';

export function exportData(c: ConsoleContextValue, path: string): void {
  // ApiClient.downloadReport prefixes the management API base, exactly like
  // request(); passing '/admin/api/…' here would request /admin/api/admin/api/…
  // and every export would 404 after a long wait. X-Export-Rows lets an empty
  // result stay an explicit message instead of a header-only file download.
  c.api
    .downloadReport(c.scoped(path))
    .then(result => {
      if (result.kind === 'empty') {
        c.notice('当前筛选条件下无匹配记录，未导出数据');
        return;
      }
      const address = URL.createObjectURL(result.blob);
      const anchor = document.createElement('a');
      anchor.href = address;
      anchor.download = 'relay-export.csv';
      anchor.textContent = '下载CSV';
      anchor.click();
      window.setTimeout(() => URL.revokeObjectURL(address), 1000);
    })
    .catch(error => {
      if (isStale(error)) return;
      c.notice(error instanceof Error ? error.message : String(error));
    });
}
