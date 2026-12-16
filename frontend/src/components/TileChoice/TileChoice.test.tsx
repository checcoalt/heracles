import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { ThemePreview } from './ThemePreview';
import { TileChoice } from './TileChoice';

const TILES = [
  { value: 'dark', label: 'Dark', preview: <ThemePreview theme="dark" /> },
  { value: 'light', label: 'Light', preview: <ThemePreview theme="light" /> },
  { value: 'system', label: 'System', preview: <ThemePreview theme="system" /> },
];

/** A TileChoice that keeps its own value, as a page would. */
function Live({ onChange }: { onChange: (v: string) => void }) {
  const [v, setV] = useState('dark');
  return (
    <TileChoice
      label="Theme"
      tiles={TILES}
      value={v}
      onChange={(n) => {
        setV(n);
        onChange(n);
      }}
    />
  );
}

describe('TileChoice', () => {
  it('is a named radio group with the value checked', () => {
    render(<TileChoice label="Theme" tiles={TILES} value="light" onChange={vi.fn()} />);
    expect(screen.getByRole('group', { name: 'Theme' })).toBeTruthy();
    expect(screen.getByRole<HTMLInputElement>('radio', { name: 'Light' }).checked).toBe(true);
    expect(screen.getAllByRole('radio')).toHaveLength(3);
  });

  it('changes on click and with the arrow keys', async () => {
    const onChange = vi.fn();
    render(<Live onChange={onChange} />);
    await userEvent.click(screen.getByText('Light'));
    expect(onChange).toHaveBeenLastCalledWith('light');
    await userEvent.keyboard('{ArrowRight}');
    expect(onChange).toHaveBeenLastCalledWith('system');
    expect(screen.getByRole<HTMLInputElement>('radio', { name: 'System' }).checked).toBe(true);
  });

  it('draws the system preview as two themed windows', () => {
    const { container } = render(<ThemePreview theme="system" />);
    expect([...container.querySelectorAll('[data-theme]')].map((e) => e.getAttribute('data-theme'))).toEqual([
      'dark',
      'light',
    ]);
  });
});
