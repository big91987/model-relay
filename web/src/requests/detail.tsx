import { useState } from 'react';
import { useConsole, type ConsoleContextValue } from '../shared/context';
import { ActionButton, LimitSummary } from '../shared/ui';

export async function requestDetail(c: ConsoleContextValue, id: string): Promise<void> {
  const value = await c.api.request(c.scoped(`workspace/requests/${encodeURIComponent(id)}`));
  const actions = [];
  const speech = value.usage_unit === 'characters';
  if (c.user.platform && (((value.legacy_pending ?? 0) > 0) || value.price_snapshots?.some((price: any) => price.price_id === 'legacy_unpriced'))) {
    actions.push({
      label: '核对历史价格与用量',
      onClick: () => {
        c.closeDetail();
        c.edit({
          title: '追加历史依据（不覆写受理快照）',
          fields: [
            { name: 'attempts', label: '全部dispatch尝试证据（JSON数组）', type: 'textarea', required: true, help: '每项含ordinal/upstream_id/historical_price_reference/input_tokens/output_tokens及四费率整数；依据不能用当前价代替历史价。' },
            { name: 'reason', label: '核对原因', required: true },
            { name: 'evidence', label: '可追溯证据引用', required: true },
          ],
          submit: (fields, operation) =>
            c.api.request(`workspace/requests/${id}/legacy-reconciliations`, 'POST', {
              expected_revision: value.revision ?? 0,
              attempts: JSON.parse(fields.attempts),
              reason: fields.reason,
              evidence: fields.evidence,
            }, operation),
        });
      },
    });
  }
  if (c.user.platform && speech) {
    // Any speech terminal outcome with unknown provider characters (success,
    // stopped or upstream_failed after the stream body was established) stays
    // pending; the platform records the authoritative count, which writes the
    // charge entry and releases the hold. Token reconciliation does not apply.
    if ((value.pending ?? 0) > 0 && (value.usage_characters === null || value.usage_characters === undefined)) {
      actions.push({
        label: '补录字符用量',
        onClick: () => {
          c.closeDetail();
          c.edit({
            title: '补录语音字符用量（不改写音频或请求）',
            fields: [
              { name: 'characters', label: '权威字符数', type: 'number', min: 0, required: true },
              { name: 'reason', label: '原因', required: true },
              { name: 'evidence', label: '可追溯证据引用', required: true },
            ],
            submit: (fields, operation) =>
              c.api.request(`speech/syntheses/${encodeURIComponent(id)}/reconciliation`, 'POST', {
                characters: Number(fields.characters),
                reason: fields.reason,
                evidence: fields.evidence,
                expected_revision: 0,
              }, operation),
          });
        },
      });
    }
  }
  if (c.user.platform && !speech) {
    actions.push({
      label: '核对尝试用量',
      onClick: () => {
        c.closeDetail();
        c.edit({
          title: '追加权威累计用量',
          fields: [
            { name: 'ordinal', label: '尝试序号', type: 'number', min: 1, max: 3, required: true },
            { name: 'input_tokens', label: '权威累计输入Tokens', type: 'number', min: 0, required: true },
            { name: 'output_tokens', label: '权威累计输出Tokens', type: 'number', min: 0, required: true },
            { name: 'revision', label: '受理核对版本', type: 'number', min: 1, value: value.revision ?? 1 },
            { name: 'reason', label: '原因', required: true },
            { name: 'evidence', label: '可追溯证据引用', required: true },
          ],
          submit: (fields, operation) =>
            c.api.request(`workspace/requests/${id}/reconciliations/${fields.ordinal}`, 'POST', {
              input_tokens: Number(fields.input_tokens),
              output_tokens: Number(fields.output_tokens),
              expected_revision: Number(fields.revision),
              reason: fields.reason,
              evidence: fields.evidence,
            }, operation),
        });
      },
    });
  }
  c.detail(`请求详情 · ${id}`, <RequestSummary value={value} onRecords={() => {
    // The delivered console narrowed the current list to this request while
    // keeping the scope the operator had already filtered on.
    c.setFilters({ ...c.filters, request_id: id });
    c.navigate('records');
  }} />, actions);
}

function RequestSummary({ value, onRecords }: { value: any; onRecords: () => void }) {
  const c = useConsole();
  const speech = value.usage_unit === 'characters';
  // The ledger row carries the capability-owned audio path (sync vs background).
  const audioPath = value.audio_path ?? `speech/syntheses/${encodeURIComponent(value.id)}/audio`;
  const [downloadName, setDownloadName] = useState('');
  const download = async () => {
    try {
      const blob = await c.api.download(c.scoped(`${audioPath}?download=1`));
      const address = URL.createObjectURL(blob);
      const anchor = document.createElement('a');
      anchor.href = address;
      anchor.download = `${value.voice_id || 'speech'}-${String(value.id).slice(0, 8)}.mp3`;
      anchor.click();
      window.setTimeout(() => URL.revokeObjectURL(address), 1000);
      setDownloadName(anchor.download);
    } catch (error) {
      c.notice(error instanceof Error ? error.message : String(error));
    }
  };
  return (
    <div>
      <LimitSummary report={value} />
      {speech ? (
        <div className="speech-detail">
          {value.audio_state === 'ready' ? (
            <>
              {/* 同源相对路径、会话 Cookie 鉴权；试听与下载读取同一 BLOB。 */}
              <audio controls preload="none" src={c.api.url(c.scoped(audioPath))} data-speech-detail-audio />
              <button type="button" onClick={() => void download()}>下载 MP3</button>
              {downloadName ? <small>{`已下载 ${downloadName}`}</small> : null}
            </>
          ) : (
            <div className="error">{value.audio_state === 'expired' ? '音频已过期，请重新生成；请求与费用记录保留。' : '本次请求没有音频。'}</div>
          )}
        </div>
      ) : null}
      <ActionButton label="在当前范围查看日志" onClick={onRecords} />
    </div>
  );
}
