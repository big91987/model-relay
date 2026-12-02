import { useEffect, useRef, useState } from 'react';
import { useConsole } from '../shared/context';
import { errorMessage } from '../shared/errors';
import { TechnicalValue } from '../shared/ui';

export const IMPORT_KIND_LABELS: Record<string, string> = {
  chat: '对话（chat）',
  embeddings: '文本向量（embeddings）',
  video: '视频生成（video）',
};

const IMPORT_KIND_HELP = 'chat 与 embeddings 经网关对应端点调用；video 仅在视频任务页经管理 API 提交，网关对话/向量端点会按既有能力错配拒绝。导入后可在模型编辑入口调整。';

const STATUS_LABELS: Record<string, string> = { imported: '已导入', skipped: '已跳过', failed: '失败' };

// Naming rules (alias/remote model) are owned by the relay API. The panel must
// not restate them as client-side predicates: it submits the operator's choice
// and relays the server's per-item verdict and reason.
function resultReason(result: any): string {
  if (result.status === 'skipped') {
    return result.existing_alias ? `已通过别名 ${result.existing_alias} 导入` : '已导入，无需重复创建';
  }
  if (result.status === 'failed') {
    if (result.code === 'invalid_model') {
      return '公共模型别名不合法（服务端校验），修改别名后可重新导入';
    }
    if (result.code === 'invalid_route_candidate') {
      return '远端模型名不合法（服务端校验），无法作为路由候选导入';
    }
    return errorMessage(result.code);
  }
  return '已创建公共模型与单候选';
}

// ModelImportPanel is the "import from service" workflow. It is mounted as a
// sibling of AsyncBody on the models page so a post-write readback can refresh
// the table behind the panel without unmounting the per-item results.
export function ModelImportPanel({ onClose, onImported }: { onClose: () => void; onImported?: () => void | Promise<void> }) {
  const c = useConsole();
  const [services, setServices] = useState<any[] | null>(null);
  const [servicesError, setServicesError] = useState('');
  const [serviceID, setServiceID] = useState('');
  const [kind, setKind] = useState('chat');
  const [models, setModels] = useState<string[] | null>(null);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [aliases, setAliases] = useState<Record<string, string>>({});
  const [query, setQuery] = useState('');
  const [group, setGroup] = useState(1);
  const [reading, setReading] = useState(false);
  const [importing, setImporting] = useState(false);
  const [readError, setReadError] = useState('');
  const [importError, setImportError] = useState('');
  const [results, setResults] = useState<any[] | null>(null);
  const [batchKind, setBatchKind] = useState('');
  const busy = useRef(false);

  useEffect(() => {
    let active = true;
    c.collection('upstreams')
      .then(values => {
        if (!active) return;
        setServices(values);
        if (values.length) setServiceID(String(values[0].id));
      })
      .catch(error => {
        if (!active) return;
        setServices([]);
        setServicesError(error instanceof Error ? error.message : String(error));
      });
    return () => {
      active = false;
    };
    // The service list is read once per panel mount; the console context is
    // stable for the mounted page scope.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const service = (services ?? []).find(value => String(value.id) === serviceID);
  const aliasOf = (remote: string) => aliases[remote] ?? remote;
  const needle = query.trim().toLocaleLowerCase();
  const filtered = (models ?? []).filter(remote => !needle || remote.toLocaleLowerCase().includes(needle));
  const pages = Math.max(1, Math.ceil(filtered.length / 25));
  const current = Math.min(group, pages);
  const pageRows = filtered.slice((current - 1) * 25, current * 25);
  const selectedCount = selected.size;
  const overLimit = selectedCount > 100;

  const resetBatch = () => {
    setModels(null);
    setSelected(new Set());
    setAliases({});
    setQuery('');
    setGroup(1);
    setReadError('');
    setImportError('');
    setResults(null);
    setBatchKind('');
  };

  const readModels = async () => {
    if (busy.current || !service) return;
    busy.current = true;
    setReading(true);
    setReadError('');
    setImportError('');
    try {
      const response = await c.api.request(`upstreams/${service.id}/models`, 'POST', { expected_execution_revision: service.execution_revision });
      const listing = Array.isArray(response.data) ? response.data : [];
      setModels(listing);
      setSelected(new Set());
      setAliases(Object.fromEntries(listing.map((remote: string) => [remote, remote])));
      setQuery('');
      setGroup(1);
      setResults(null);
      setBatchKind('');
    } catch (error) {
      // Every read failure is zero-write on the server; the panel keeps the
      // previous list and selection so the operator can simply retry.
      setReadError(`${error instanceof Error ? error.message : String(error)}。原配置未变，可直接重试。`);
    } finally {
      busy.current = false;
      setReading(false);
    }
  };

  const toggle = (remote: string) => {
    setSelected(previous => {
      const next = new Set(previous);
      if (next.has(remote)) next.delete(remote);
      else next.add(remote);
      return next;
    });
  };

  const toggleAll = () => {
    const allSelected = filtered.length > 0 && filtered.every(remote => selected.has(remote));
    setSelected(previous => {
      const next = new Set(previous);
      for (const remote of filtered) {
        if (allSelected) next.delete(remote);
        else next.add(remote);
      }
      return next;
    });
  };

  const changeAlias = (remote: string, value: string) => {
    setAliases(previous => ({ ...previous, [remote]: value }));
  };

  const submit = async () => {
    if (busy.current || !service || !selectedCount || overLimit) return;
    busy.current = true;
    setImporting(true);
    setImportError('');
    setResults(null);
    try {
      const items = Array.from(selected).map(remote => ({ remote_model: remote, alias: aliasOf(remote) }));
      const response = await c.api.request(`upstreams/${service.id}/import-models`, 'POST', { kind, items });
      setResults(Array.isArray(response.results) ? response.results : []);
      setBatchKind(response.kind ?? kind);
      setSelected(new Set());
      if ((Number(response.imported) || 0) > 0) {
        // D7: refresh only the page data through the model page's own readback.
        // The shell's revision-keyed remount would destroy this panel (and its
        // results), while usePageData.retry reloads just the AsyncBody subtree.
        await Promise.resolve(onImported?.()).catch(() => undefined);
      }
    } catch (error) {
      setImportError(error instanceof Error ? error.message : String(error));
    } finally {
      busy.current = false;
      setImporting(false);
    }
  };

  return (
    <section className="card" aria-label="从服务导入模型">
      <div className="page-heading">
        <div>
          <h2>从服务导入模型</h2>
          <p>读取使用服务端保存的私有凭据；列表仅在本次操作中展示，不会落库，也不会自动扩大租户或 Key 授权。</p>
        </div>
        <button type="button" onClick={onClose} disabled={importing}>
          关闭导入面板
        </button>
      </div>
      <div className="toolbar">
        <div className="field">
          <label htmlFor="import-service">服务</label>
          <select
            id="import-service"
            value={serviceID}
            disabled={reading || importing || !(services ?? []).length}
            onChange={event => {
              setServiceID(event.target.value);
              resetBatch();
            }}
          >
            {(services ?? []).length ? null : <option value="">暂无服务</option>}
            {(services ?? []).map(value => (
              <option key={value.id} value={String(value.id)}>{`${value.name}${value.enabled ? '' : '（已停用）'}`}</option>
            ))}
          </select>
        </div>
        <div className="field">
          <span id="import-kind-label">能力类型</span>
          <div role="radiogroup" aria-labelledby="import-kind-label">
            {Object.entries(IMPORT_KIND_LABELS).map(([value, label]) => (
              <label key={value} style={{ marginRight: 12 }}>
                <input
                  type="radio"
                  name="import-kind"
                  value={value}
                  checked={kind === value}
                  disabled={reading || importing}
                  onChange={() => {
                    setKind(value);
                    setResults(null);
                    setBatchKind('');
                  }}
                />{' '}
                {label}
              </label>
            ))}
          </div>
          <small>{IMPORT_KIND_HELP}</small>
        </div>
        <button type="button" onClick={() => void readModels()} disabled={!service || reading || importing || !(services ?? []).length}>
          {reading ? '正在读取…' : '读取模型列表'}
        </button>
      </div>
      {servicesError ? <div className="error">{`读取服务列表失败：${servicesError}`}</div> : null}
      {services !== null && services.length === 0 && !servicesError ? <p>暂无服务；请先在「供应商与服务」接入并保存服务。</p> : null}
      {readError ? <div className="error">{`读取失败：${readError}`}</div> : null}
      {models === null ? null : (
        <div>
          <div className="toolbar">
            <input
              type="search"
              placeholder="搜索可导入模型"
              aria-label="搜索可导入模型"
              value={query}
              onChange={event => {
                setQuery(event.target.value);
                setGroup(1);
              }}
            />
            <button type="button" onClick={toggleAll} disabled={importing || !filtered.length}>
              {`全选（当前筛选 ${filtered.length} 项）`}
            </button>
            <span>{`已选 ${selectedCount} 项${overLimit ? '；单次最多导入 100 项，请分批提交' : ''}`}</span>
            <button type="button" className="primary" onClick={() => void submit()} disabled={importing || !selectedCount || overLimit}>
              {importing ? '正在导入…' : '导入所选模型'}
            </button>
          </div>
          {importError ? <div className="error">{`导入失败：${importError}。未导入任何项可重试；已成功的项不会回滚。`}</div> : null}
          {filtered.length === 0 ? <div className="empty">{models.length ? '没有匹配当前搜索的模型。' : '该服务未返回任何模型。'}</div> : (
            <div className="table-wrap" tabIndex={0} role="region" aria-label="可导入模型列表，可横向滚动查看完整列">
              <table>
                <thead>
                  <tr>
                    <th>选择</th>
                    <th>远端模型</th>
                    <th>公共模型别名</th>
                  </tr>
                </thead>
                <tbody>
                  {pageRows.map(remote => (
                    <tr key={remote}>
                      <td>
                        <input
                          type="checkbox"
                          aria-label={`选择 ${remote}`}
                          checked={selected.has(remote)}
                          disabled={importing}
                          onChange={() => toggle(remote)}
                        />
                      </td>
                      <td><TechnicalValue value={remote} /></td>
                      <td>
                        <input
                          aria-label={`别名 ${remote}`}
                          value={aliasOf(remote)}
                          disabled={importing}
                          onChange={event => changeAlias(remote, event.target.value)}
                        />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {filtered.length > 25 ? (
            <div className="toolbar">
              <button type="button" disabled={current === 1} onClick={() => setGroup(current - 1)}>上一组</button>
              <span>{`第${current}组 · 共${filtered.length}项`}</span>
              <button type="button" disabled={current * 25 >= filtered.length} onClick={() => setGroup(current + 1)}>下一组</button>
            </div>
          ) : null}
        </div>
      )}
      {results ? (
        <div>
          <h3>{`导入结果 · ${IMPORT_KIND_LABELS[batchKind] ?? batchKind}`}</h3>
          <p>{`已导入 ${results.filter(value => value.status === 'imported').length} 项 · 已跳过 ${results.filter(value => value.status === 'skipped').length} 项 · 失败 ${results.filter(value => value.status === 'failed').length} 项`}</p>
          <div className="table-wrap" tabIndex={0} role="region" aria-label="导入结果，可横向滚动查看完整列">
            <table style={{ tableLayout: 'fixed' }}>
              <colgroup>
                <col style={{ width: '32%' }} />
                <col style={{ width: '10%' }} />
                <col style={{ width: '24%' }} />
                <col style={{ width: '14%' }} />
                <col style={{ width: '20%' }} />
              </colgroup>
              <thead>
                <tr>
                  <th>远端模型</th>
                  <th>结果</th>
                  <th>别名</th>
                  <th>能力类型</th>
                  <th>原因</th>
                </tr>
              </thead>
              <tbody>
                {results.map((result, index) => (
                  <tr key={index}>
                    <td><TechnicalValue value={result.remote_model} /></td>
                    <td>{STATUS_LABELS[result.status] ?? result.status}</td>
                    <td><TechnicalValue value={result.alias} /></td>
                    <td>{IMPORT_KIND_LABELS[result.kind] ?? result.kind ?? '未知'}</td>
                    <td>{resultReason(result)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : null}
    </section>
  );
}
