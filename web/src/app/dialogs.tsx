import { useEffect, useRef, useState, type ReactNode } from 'react';
import type { DetailAction, EditorConfig, FieldSpec, SecretResult } from '../shared/context';
import { COPY } from '../shared/copy';
import { ConsoleError, isStale } from '../shared/errors';
import { holdModalScroll, releaseModalScroll } from '../shared/modal-scroll';
import { FactTree } from '../shared/ui';

export interface EditorDialogState {
  config?: EditorConfig;
  secret?: SecretResult;
  invitation?: boolean;
}

export interface DetailDialogState {
  title: string;
  content: ReactNode;
  actions?: DetailAction[];
}

function FieldControls({ fields }: { fields: FieldSpec[] }) {
  return (
    <>
      {fields.map(field => {
        const id = `field-${field.name}`;
        if (field.options) {
          return (
            <div className="field" key={field.name}>
              <label htmlFor={id}>{field.label}</label>
              <select
                id={id}
                name={field.name}
                required={field.required}
                multiple={field.multiple}
                defaultValue={field.multiple ? (Array.isArray(field.value) ? (field.value as string[]) : []) : String(field.value ?? '')}
              >
                {field.options.map(option => (
                  <option key={option.value} value={option.value}>{option.label}</option>
                ))}
              </select>
              {field.help ? <small>{field.help}</small> : null}
            </div>
          );
        }
        if (field.type === 'textarea') {
          return (
            <div className="field" key={field.name}>
              <label htmlFor={id}>{field.label}</label>
              <textarea
                id={id}
                name={field.name}
                required={field.required}
                defaultValue={String(field.value ?? '')}
                className={field.sensitive ? 'secret' : undefined}
                data-sensitive={field.sensitive ? 'true' : undefined}
                autoComplete={field.sensitive ? 'off' : undefined}
              />
              {field.help ? <small>{field.help}</small> : null}
            </div>
          );
        }
        return (
          <div className="field" key={field.name}>
            <label htmlFor={id}>{field.label}</label>
            <input
              id={id}
              name={field.name}
              type={field.type ?? 'text'}
              required={field.required}
              min={field.min}
              max={field.max}
              defaultValue={field.type === 'checkbox' ? undefined : String(field.value ?? '')}
              defaultChecked={field.type === 'checkbox' ? Boolean(field.value) : undefined}
              className={field.sensitive ? 'secret' : undefined}
              autoComplete={field.sensitive ? 'off' : undefined}
            />
            {field.help ? <small>{field.help}</small> : null}
          </div>
        );
      })}
    </>
  );
}

function readValues(fields: FieldSpec[]): Record<string, any> {
  const values: Record<string, any> = {};
  for (const field of fields) {
    const element = document.getElementById(`field-${field.name}`) as HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement | null;
    if (!element) {
      values[field.name] = field.multiple ? [] : field.type === 'checkbox' ? false : '';
      continue;
    }
    if (field.multiple) {
      values[field.name] = Array.from((element as HTMLSelectElement).selectedOptions, option => option.value);
    } else if (field.type === 'checkbox') {
      values[field.name] = (element as HTMLInputElement).checked;
    } else {
      values[field.name] = element.value;
    }
  }
  return values;
}

function clearSensitiveFields(dialog: HTMLDialogElement | null) {
  if (!dialog) return;
  for (const input of Array.from(dialog.querySelectorAll<HTMLInputElement>('input[type=password],.secret,textarea[data-sensitive]'))) {
    input.value = '';
  }
}

export function EditorDialog({
  state,
  forbiddenNonce,
  onClose,
  onSecret,
  onDetail,
  onNotice,
  reloadAfterWrite,
  onUseInCallTest,
  readOperation,
}: {
  state: EditorDialogState;
  forbiddenNonce: number;
  onClose: () => void;
  onSecret: (secret: SecretResult, invitation: boolean) => void;
  onDetail: (detail: DetailDialogState) => void;
  onNotice: (notice: ReactNode) => void;
  reloadAfterWrite: () => Promise<void>;
  onUseInCallTest: (key: string) => Promise<void>;
  readOperation: (operation: string) => Promise<any>;
}) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const formRef = useRef<HTMLFormElement>(null);
  const operationRef = useRef('');
  const busyRef = useRef(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<ReactNode>('');
  const [unknown, setUnknown] = useState<string | null>(null);
  const [readbackStatus, setReadbackStatus] = useState('');
  const [readbackBusy, setReadbackBusy] = useState(false);
  const [revealed, setRevealed] = useState(false);
  const [secretValue, setSecretValue] = useState('');
  const lastForbidden = useRef(forbiddenNonce);
  const open = Boolean(state.secret || state.config);
  const secret = state.secret;
  const invitation = Boolean(state.invitation);
  const config = state.config;

  // Opening a new editor generates one idempotency operation. The form keeps
  // that operation and its readback state in the DOM while the dialog closes,
  // so the acknowledged write and its same-scope readback stay observable.
  useEffect(() => {
    const dialog = dialogRef.current;
    const form = formRef.current;
    if (!dialog || !form) return;
    if (open) {
      operationRef.current = crypto.randomUUID();
      form.dataset.operation = operationRef.current;
      form.dataset.readback = 'idle';
      setBusy(false);
      busyRef.current = false;
      setError('');
      setUnknown(null);
      setReadbackStatus('');
      setRevealed(false);
      setSecretValue(secret?.key ?? '');
      clearSensitiveFields(dialog);
      // The modal lock is taken before the dialog becomes modal so the page
      // never scrolls behind it, and it is released only after the last
      // dialog closes.
      holdModalScroll(dialog);
      try {
        if (!dialog.open) dialog.showModal();
      } catch (error) {
        releaseModalScroll(dialog);
        throw error;
      }
      const first = dialog.querySelector('input,select,textarea') as HTMLElement | null;
      first?.focus();
    } else if (dialog.open) {
      dialog.close();
      releaseModalScroll(dialog);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [state]);

  useEffect(() => {
    const dialog = dialogRef.current;
    return () => {
      if (dialog) releaseModalScroll(dialog);
    };
  }, []);

  useEffect(() => {
    if (forbiddenNonce === lastForbidden.current) return;
    lastForbidden.current = forbiddenNonce;
    clearSensitiveFields(dialogRef.current ?? null);
    setSecretValue('');
  }, [forbiddenNonce]);

  const close = () => {
    if (busyRef.current) return;
    onClose();
  };

  const reloadPageAfterWrite = async () => {
    const form = formRef.current;
    if (!form) return;
    form.dataset.readback = 'pending';
    onNotice(COPY.writeConfirmed);
    try {
      await reloadAfterWrite();
      if (form.dataset.readback === 'pending') form.dataset.readback = 'complete';
      onNotice(COPY.writeUpdated);
    } catch (errorValue) {
      if (form.dataset.readback === 'pending') form.dataset.readback = 'failed';
      if (isStale(errorValue)) return;
      onNotice(COPY.writeReadFailed);
    }
  };

  const submit = async () => {
    if (!config || busyRef.current || unknown) return;
    busyRef.current = true;
    setBusy(true);
    setError('');
    const values = readValues(config.fields);
    const operation = operationRef.current || crypto.randomUUID();
    try {
      const result = await config.submit(values, operation);
      if (result?.key) {
        busyRef.current = false;
        setBusy(false);
        onSecret({ key: result.key }, false);
        return;
      }
      if (result?.acceptance_token) {
        busyRef.current = false;
        setBusy(false);
        onSecret({ acceptance_token: result.acceptance_token }, true);
        return;
      }
      dialogRef.current?.close();
      await reloadPageAfterWrite();
    } catch (errorValue) {
      if (isStale(errorValue)) return;
      const known = errorValue instanceof ConsoleError && typeof errorValue.status === 'number';
      if (known) {
        setError(COPY.rejected((errorValue as Error).message));
      } else {
        setUnknown(operation);
        setError(COPY.unknownResult);
      }
      clearSensitiveFields(dialogRef.current ?? null);
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  };

  const safeReadback = async () => {
    if (!unknown || readbackBusy) return;
    setReadbackStatus('');
    setReadbackBusy(true);
    try {
      const result = await readOperation(unknown);
      onDetail({ title: '操作已提交，秘密不可恢复', content: <FactTree value={result} /> });
    } catch {
      setReadbackStatus(COPY.readbackFailed);
    } finally {
      setReadbackBusy(false);
    }
  };

  const displaySecret = invitation && secret?.acceptance_token
    ? `${window.location.origin}/admin/accept#${secret.acceptance_token}`
    : secretValue;
  const title = secret
    ? invitation
      ? '邀请接受链接（手工交付）'
      : '一次性 API Key'
    : config?.title ?? '';

  return (
    <dialog
      id="editor"
      ref={dialogRef}
      aria-labelledby="editor-title"
      onCancel={event => {
        if (busyRef.current) {
          event.preventDefault();
          return;
        }
        onClose();
      }}
      onClose={event => {
        releaseModalScroll(event.currentTarget);
        if (!open) return;
        if (!busyRef.current) onClose();
      }}
    >
      <form
        id="editor-form"
        ref={formRef}
        data-operation=""
        data-readback="idle"
        onSubmit={event => {
          event.preventDefault();
          void submit();
        }}
      >
        <div className="dialog-head">
          <h2 id="editor-title">{title}</h2>
          <button id="editor-close" type="button" aria-label="关闭编辑" onClick={close}>关闭</button>
        </div>
        {secret ? (
          <div id="editor-fields">
            <p>
              {invitation
                ? '未发送邮件；请通过受信渠道交给受邀者。链接只显示一次，默认24小时有效。'
                : '只显示本次。关闭、切租户、退出或刷新后不可恢复；轮换保留应用额度与历史。'}
            </p>
            <input
              className="secret"
              type={revealed ? 'text' : 'password'}
              readOnly
              aria-label="一次性API Key"
              value={displaySecret}
              onChange={() => {}}
            />
            <div className="actions">
              <button type="button" onClick={() => setRevealed(value => !value)}>显示 / 隐藏</button>
              <button
                type="button"
                onClick={async () => {
                  try {
                    await navigator.clipboard.writeText(displaySecret);
                    setError('已复制');
                  } catch {
                    const input = dialogRef.current?.querySelector<HTMLInputElement>('input.secret');
                    input?.focus();
                    input?.select();
                    setError('无法自动复制，请手动复制。');
                  }
                }}
              >
                复制
              </button>
              {!invitation ? (
                <button type="button" onClick={() => { void onUseInCallTest(displaySecret); }}>
                  显式用于调用测试
                </button>
              ) : null}
            </div>
          </div>
        ) : (
          <div id="editor-fields">
            {config?.intro}
            <FieldControls fields={config?.fields ?? []} />
          </div>
        )}
        <div id="editor-error" role="alert">
          {unknown ? (
            <>
              <span>{COPY.unknownResult}</span>
              <p>{COPY.operationReference(unknown)}</p>
              {readbackStatus ? <p>{readbackStatus}</p> : null}
              <button type="button" disabled={readbackBusy} onClick={() => { void safeReadback(); }}>{COPY.readback}</button>
            </>
          ) : (
            error
          )}
        </div>
        <div className="dialog-actions">
          <button id="editor-cancel" type="button" onClick={close}>取消</button>
          <button id="editor-save" type="submit" className="primary" hidden={Boolean(secret) || Boolean(unknown)} disabled={busy}>
            保存
          </button>
        </div>
      </form>
    </dialog>
  );
}

export function DetailDialog({
  state,
  onClose,
  onAction,
}: {
  state: DetailDialogState | null;
  onClose: () => void;
  onAction: (action: DetailAction) => Promise<void>;
}) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const open = Boolean(state?.title);
  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (open && !dialog.open) {
      holdModalScroll(dialog);
      try {
        dialog.showModal();
      } catch (error) {
        releaseModalScroll(dialog);
        throw error;
      }
      document.getElementById('detail-close')?.focus();
    } else if (!open && dialog.open) {
      dialog.close();
      releaseModalScroll(dialog);
    }
  }, [open, state]);

  useEffect(() => {
    const dialog = dialogRef.current;
    return () => {
      if (dialog) releaseModalScroll(dialog);
    };
  }, []);
  return (
    <dialog
      id="detail"
      className="drawer"
      ref={dialogRef}
      aria-labelledby="detail-title"
      onCancel={onClose}
      onClose={event => {
        releaseModalScroll(event.currentTarget);
        if (open) onClose();
      }}
    >
      <div className="dialog-head">
        <h2 id="detail-title">{state?.title ?? ''}</h2>
        <button id="detail-close" type="button" onClick={onClose}>关闭详情</button>
      </div>
      <div id="detail-content">
        {open ? state?.content : null}
        {open && state?.actions?.length ? (
          <div className="actions">
            {state.actions.map(action => (
              <button key={action.label} type="button" onClick={() => { void onAction(action); }}>{action.label}</button>
            ))}
          </div>
        ) : null}
      </div>
    </dialog>
  );
}
