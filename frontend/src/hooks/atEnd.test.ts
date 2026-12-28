import { describe, expect, it } from 'vitest';
import { atEnd } from './atEnd';

/** An element that scrolls 1000 px of content in 200 px, `top` px down. */
function scroller(top: number): HTMLElement {
  const el = document.createElement('div');
  Object.defineProperties(el, { scrollHeight: { value: 1000 }, clientHeight: { value: 200 } });
  el.scrollTop = top;
  return el;
}

describe('atEnd', () => {
  it('is true at the end and a few pixels before it', () => {
    expect(atEnd(scroller(800))).toBe(true);
    expect(atEnd(scroller(793))).toBe(true);
    expect(atEnd(scroller(792))).toBe(false);
    expect(atEnd(scroller(0))).toBe(false);
  });
});
