import { render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { useClampMark } from './useClampMark';

function Label({ text, tip }: { text: string; tip?: string }) {
  return <span ref={useClampMark<HTMLSpanElement>(text, tip)}>{text}</span>;
}

afterEach(() => {
  vi.restoreAllMocks();
});

it('marks a cut text and gives it its tooltip, until it fits', () => {
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(100);
  const width = vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(200);
  const { rerender } = render(<Label text="A long name" tip="A long name" />);
  const label = screen.getByText('A long name');
  expect(label.className).toBe('is-clamped');
  expect(label.dataset.tip).toBe('A long name');
  width.mockReturnValue(80);
  rerender(<Label text="Short" tip="Short" />);
  expect(label.className).toBe('');
  expect(label.dataset.tip).toBeUndefined();
});

it('leaves the tooltip alone when it is given none', () => {
  vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(200);
  render(<Label text="A long text" />);
  expect(screen.getByText('A long text').className).toBe('is-clamped');
  expect(screen.getByText('A long text').dataset.tip).toBeUndefined();
});
