import '@testing-library/jest-dom/vitest';
import { cleanup } from '@testing-library/react';
import { afterEach } from 'vitest';

// jsdom reports scroll manipulation as unimplemented; the product only uses it
// to restore the modal scroll offset, so the test shim is a no-op.
if (typeof window !== 'undefined') {
  window.scrollTo = () => {};
}

// jsdom does not implement the native dialog methods; the product relies on
// the browser implementation, so tests provide the smallest faithful shim.
if (typeof HTMLDialogElement !== 'undefined') {
  if (!HTMLDialogElement.prototype.showModal) {
    HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
      this.open = true;
    };
  }
  if (!HTMLDialogElement.prototype.close) {
    HTMLDialogElement.prototype.close = function close(this: HTMLDialogElement) {
      this.open = false;
      this.dispatchEvent(new Event('close'));
    };
  }
}

afterEach(() => {
  cleanup();
});
