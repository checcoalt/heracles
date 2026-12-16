import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Kbd, keyName } from './Kbd';

describe('Kbd', () => {
  it('names the modifier for the platform, in words', () => {
    expect(keyName('Mod', false)).toBe('Ctrl');
    expect(keyName('Mod', true)).toBe('Cmd');
    expect(keyName('Alt', true)).toBe('Option');
  });

  it('reads the keys in order; arrows by name, the plus is decoration', () => {
    const { container } = render(<Kbd keys={['Shift', 'ArrowUp']} mac={false} />);
    const keys = [...container.querySelectorAll('kbd')].map((k) => k.textContent);
    expect(keys).toEqual(['Shift', 'Up']);
    expect(container.querySelector('[aria-hidden]')?.textContent).toBe('+');
  });
});
