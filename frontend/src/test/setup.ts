import { cleanup, configure } from '@testing-library/react';
import { afterEach } from 'vitest';

afterEach(() => {
  cleanup();
});

// The pages wait on stand-in requests of up to a second; the default 1 s limit of findBy and
// waitFor then fails on a busy machine, so the limit leaves room for them.
configure({ asyncUtilTimeout: 5000 });

// jsdom has the dialog element but not its modal methods.
HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};
HTMLDialogElement.prototype.close = function close(this: HTMLDialogElement) {
  this.removeAttribute('open');
  this.dispatchEvent(new Event('close'));
};

// jsdom has no popover API and hides [popover] in its own stylesheet: track open state and lift
// the UA display:none while open so :popover-open and accessibility queries match real browsers.
const openPopovers = new WeakSet<HTMLElement>();
HTMLElement.prototype.showPopover = function showPopover(this: HTMLElement) {
  openPopovers.add(this);
  if (this.style.display === '') this.style.display = 'block';
};
HTMLElement.prototype.hidePopover = function hidePopover(this: HTMLElement) {
  openPopovers.delete(this);
  if (this.style.display === 'block') this.style.display = '';
};
const nativeMatches = Object.getOwnPropertyDescriptor(Element.prototype, 'matches')?.value as (
  this: Element,
  selector: string,
) => boolean;
Object.defineProperty(Element.prototype, 'matches', {
  value(this: Element, selector: string): boolean {
    if (selector === ':popover-open') return this instanceof HTMLElement && openPopovers.has(this);
    return nativeMatches.call(this, selector);
  },
});

// jsdom does no layout, so nothing is ever found at a point.
document.elementFromPoint = () => null;

// jsdom does no layout, so nothing ever resizes; components measure once on mount.
globalThis.ResizeObserver = class {
  observe(): void {
    /* no layout in jsdom */
  }
  unobserve(): void {
    /* no layout in jsdom */
  }
  disconnect(): void {
    /* no layout in jsdom */
  }
};

// jsdom does no layout, so there is nothing to scroll.
Element.prototype.scrollIntoView = () => undefined;
