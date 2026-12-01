import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { holdModalScroll, releaseModalScroll } from '../src/shared/modal-scroll';

function dialog(id: string): HTMLDialogElement {
  const element = document.createElement('dialog');
  element.id = id;
  document.body.append(element);
  return element;
}

describe('modal scroll lock', () => {
  const open: HTMLDialogElement[] = [];
  let scrollTo: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    scrollTo = vi.fn();
    vi.stubGlobal('scrollTo', scrollTo);
  });

  afterEach(() => {
    while (open.length) releaseModalScroll(open.pop()!);
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    document.body.className = '';
    document.body.removeAttribute('style');
    document.querySelectorAll('dialog').forEach(element => element.remove());
  });

  it('pins the background at the current offset while a dialog is modal', () => {
    vi.spyOn(window, 'scrollX', 'get').mockReturnValue(120);
    vi.spyOn(window, 'scrollY', 'get').mockReturnValue(340);
    const first = dialog('first');
    open.push(first);
    holdModalScroll(first);
    expect(document.body.classList.contains('modal-scroll-locked')).toBe(true);
    expect(document.body.style.getPropertyValue('--modal-scroll-top')).toBe('-340px');
    expect(document.body.style.getPropertyValue('--modal-scroll-left')).toBe('-120px');
  });

  it('keeps the lock stacked and restores the scroll only after the last close', () => {
    vi.spyOn(window, 'scrollX', 'get').mockReturnValue(7);
    vi.spyOn(window, 'scrollY', 'get').mockReturnValue(11);
    const editor = dialog('editor');
    const detail = dialog('detail');
    open.push(editor, detail);
    holdModalScroll(editor);
    holdModalScroll(detail);
    releaseModalScroll(editor);
    expect(document.body.classList.contains('modal-scroll-locked')).toBe(true);
    expect(scrollTo).not.toHaveBeenCalled();
    releaseModalScroll(detail);
    expect(document.body.classList.contains('modal-scroll-locked')).toBe(false);
    expect(document.body.style.getPropertyValue('--modal-scroll-top')).toBe('');
    expect(scrollTo).toHaveBeenCalledWith(7, 11);
  });
});
