import { useConsole } from '../shared/context';
import { usePageAction } from '../shared/usePageAction';
import { usePageData } from '../shared/usePageData';
import { AsyncBody, LimitSummary } from '../shared/ui';
import { limitsEditor } from './editors';

export function LimitsPage() {
  const c = useConsole();
  const role = c.role();
  usePageAction(role === 'administrator' ? '调整租户限额' : null, () => {
    if (tenantState.data?.tenantLimits) limitsEditor(c, c.tenantPath('limits'), tenantState.data.tenantLimits.limits);
  });
  const tenantState = usePageData<{ tenantLimits: any; keys: Array<{ key: any; limits: any }> }>(async () => {
    if (!c.tenant) return { tenantLimits: null, keys: [] };
    // The server already narrows the Key list to the caller's assignments, so
    // a developer still sees their own Key limits while the tenant-wide limits
    // and billing stay out of scope.
    const keys = await c.collection(c.tenantPath('keys'));
    const values = await Promise.all(keys.map(async key => ({ key, limits: await c.api.request(`${c.tenantPath('keys')}/${key.id}/limits`) })));
    if (role === 'developer') return { tenantLimits: null, keys: values };
    const tenantLimits = await c.api.request(c.tenantPath('limits'));
    return { tenantLimits, keys: values };
  });
  if (!c.tenant) return <div className="empty">请先选择一个租户；跨租户全局数据仅平台管理员可读取。</div>;
  return (
    <AsyncBody state={tenantState}>
      {({ tenantLimits, keys }) => (
        <section>
          {role !== 'developer' && tenantLimits ? (
            <>
              <h2>租户共享资源</h2>
              <LimitSummary report={tenantLimits} />
            </>
          ) : (
            <p>仅显示分配应用的Key限额与使用量；租户账单和整租户用量不可见。</p>
          )}
          {keys.map(({ key, limits }) => (
            <div className="card" key={key.id}>
              <h3>{`${key.name} · 独立Key限额`}</h3>
              <LimitSummary report={limits} />
              {role === 'administrator' ? (
                <button type="button" onClick={() => limitsEditor(c, `${c.tenantPath('keys')}/${key.id}/limits`, limits.limits)}>调整Key限额</button>
              ) : null}
            </div>
          ))}
        </section>
      )}
    </AsyncBody>
  );
}
