// Native modal dialogs remove the page from interaction but the browser keeps
// the document in the normal scroll flow. The console contract (and the fixed
// regression) requires that while any dialog is modal the root is clipped, the
// body leaves the flow at its previous offset, background scrolling has no
// effect, and closing the last dialog restores the exact scroll position.
const held = new Set<HTMLDialogElement>();
let saved: { left: number; top: number } | null = null;

export function holdModalScroll(dialog: HTMLDialogElement): void {
  if (!saved) {
    saved = { left: window.scrollX, top: window.scrollY };
    document.body.style.setProperty('--modal-scroll-top', `${-saved.top}px`);
    document.body.style.setProperty('--modal-scroll-left', `${-saved.left}px`);
    document.body.classList.add('modal-scroll-locked');
  }
  held.add(dialog);
}

export function releaseModalScroll(dialog: HTMLDialogElement): void {
  held.delete(dialog);
  if (held.size > 0 || !saved) return;
  const position = saved;
  saved = null;
  document.body.classList.remove('modal-scroll-locked');
  document.body.style.removeProperty('--modal-scroll-top');
  document.body.style.removeProperty('--modal-scroll-left');
  window.scrollTo(position.left, position.top);
}
