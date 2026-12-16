import { describe, expect, it } from 'vitest';
import { typing } from './typing';

/** A key press whose target is `el`. */
function pressOn(el: Element): KeyboardEvent {
  const e = new KeyboardEvent('keydown', { key: 'a' });
  Object.defineProperty(e, 'target', { value: el });
  return e;
}

describe('typing', () => {
  it('is true in inputs, text areas, selects and editable text', () => {
    for (const tag of ['input', 'textarea', 'select'])
      expect(typing(pressOn(document.createElement(tag)))).toBe(true);
    const editable = document.createElement('div');
    Object.defineProperty(editable, 'isContentEditable', { value: true });
    expect(typing(pressOn(editable))).toBe(true);
  });

  it('is false on buttons and plain elements', () => {
    expect(typing(pressOn(document.createElement('button')))).toBe(false);
    expect(typing(pressOn(document.createElement('div')))).toBe(false);
  });
});
