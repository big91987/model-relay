import { useConsole } from '../shared/context';
import { money } from '../shared/format';
import { usePageAction } from '../shared/usePageAction';
import { usePageData } from '../shared/usePageData';
import { AsyncBody, col, DataTable, FilterForm } from '../shared/ui';
import { exportData } from './editors';

export function UsagePage() {
  const c = useConsole();
  const query = new URLSearchParams(c.filters).toString();
  usePageAction('导出当前筛选', () => exportData(c, `usage/export?${query}`));
  const state = usePageData(async () => ({ values: await c.api.request(c.scoped(`usage?${query}`)) }));
  return (
    <AsyncBody state={state}>
      {({ values }) => (
        <section>
          <FilterForm />
          <DataTable
            columns={[
              col('模型', 'alias'),
              col('请求', 'requests'),
              col('已确认输入Tokens', 'confirmed_input_tokens'),
              col('已确认输出Tokens', 'confirmed_output_tokens'),
              col('已确认租户费', 'fee_micro_usd', value => money(value)),
              col('已确认供应商成本', 'cost_micro_usd', value => money(value)),
              col('待确认', 'pending'),
              col('保守预留', 'reserved_micro_usd', value => money(value)),
            ]}
            values={values.items ?? values.data ?? values}
          />
        </section>
      )}
    </AsyncBody>
  );
}
