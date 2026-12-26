import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { NumberField, formatNumber, parseNumber } from './NumberField';

function Harness({ initial = 250, step }: { initial?: number | null; step?: number }) {
  const [v, setV] = useState<number | null>(initial);
  return (
    <>
      <NumberField
        label="Scan cycle"
        unit="ms"
        unitName="milliseconds"
        min={10}
        max={5000}
        value={v}
        onChange={setV}
        {...(step !== undefined && { step })}
      />
      <span data-testid="v">{String(v)}</span>
      <button
        type="button"
        onClick={() => {
          setV(20);
        }}
      >
        Reset
      </button>
    </>
  );
}

describe('parseNumber', () => {
  it('accepts spaces, separators and the unit', () => {
    expect(parseNumber('1,000')).toBe(1000);
    expect(parseNumber(' 250 ms ', 'ms')).toBe(250);
    expect(parseNumber('1.5k')).toBeNull();
  });
});

describe('NumberField', () => {
  it('steps with the keys and stays in range', async () => {
    render(<Harness />);
    const input = screen.getByRole('textbox', { name: 'Scan cycle' });
    input.focus();
    await userEvent.keyboard('{ArrowUp}');
    expect(screen.getByTestId('v').textContent).toBe('251');
    await userEvent.keyboard('{PageDown}');
    expect(screen.getByTestId('v').textContent).toBe('241');
    await userEvent.keyboard('{End}');
    expect(screen.getByTestId('v').textContent).toBe('5000');
    await userEvent.keyboard('{ArrowUp}');
    expect(screen.getByTestId('v').textContent).toBe('5000');
  });

  it('moves ten steps with Page Up and Page Down', async () => {
    render(<Harness step={64} />);
    screen.getByRole('textbox', { name: 'Scan cycle' }).focus();
    await userEvent.keyboard('{PageUp}');
    expect(screen.getByTestId('v').textContent).toBe('890');
    await userEvent.keyboard('{PageDown}');
    expect(screen.getByTestId('v').textContent).toBe('250');
  });

  it('drops its error when a value comes from outside', async () => {
    render(<Harness />);
    const input = screen.getByRole<HTMLInputElement>('textbox', { name: 'Scan cycle' });
    await userEvent.type(input, 'abc');
    await userEvent.click(screen.getByRole('button', { name: 'Reset' }));
    expect(input.value).toBe('20');
    expect(input.getAttribute('aria-invalid')).toBeNull();
  });

  it('tells the value as it is typed, and that there is none while the text is wrong', async () => {
    const onTyping = vi.fn();
    render(<NumberField label="Age" min={1} max={99} value={12} onChange={vi.fn()} onTyping={onTyping} />);
    const input = screen.getByRole('textbox', { name: 'Age' });
    await userEvent.clear(input);
    expect(onTyping).toHaveBeenLastCalledWith(undefined);
    await userEvent.type(input, '7');
    expect(onTyping).toHaveBeenLastCalledWith(7);
  });

  it('says nothing when an empty field is only passed over', async () => {
    render(<Harness initial={null} />);
    const input = screen.getByRole('textbox', { name: 'Scan cycle' });
    await userEvent.click(input);
    await userEvent.tab();
    expect(input.getAttribute('aria-invalid')).toBeNull();
  });

  it('checks on leaving the field and never clamps typed values', async () => {
    render(<Harness />);
    const input = screen.getByRole('textbox', { name: 'Scan cycle' });
    await userEvent.clear(input);
    await userEvent.type(input, '6000');
    expect(input.getAttribute('aria-invalid')).toBeNull();
    await userEvent.tab();
    expect(input.getAttribute('aria-invalid')).toBe('true');
    expect(screen.getByText(/6000 is out of range/)).toBeTruthy();
    expect(screen.getByTestId('v').textContent).toBe('250');
    await userEvent.clear(input);
    await userEvent.type(input, '1,500 ms');
    await userEvent.tab();
    expect(screen.getByTestId('v').textContent).toBe('1500');
    expect((input as HTMLInputElement).value).toBe('1500');
  });

  it('takes decimals when asked, steps by the last digit and rounds what it writes back', async () => {
    function Loss() {
      const [v, setV] = useState<number | null>(0.5);
      return (
        <>
          <NumberField label="Loss" unit="%" min={0} max={100} decimals={1} value={v} onChange={setV} />
          <span data-testid="v">{String(v)}</span>
        </>
      );
    }
    render(<Loss />);
    const input = screen.getByRole('textbox', { name: 'Loss' });
    await userEvent.click(input);
    await userEvent.keyboard('{ArrowUp}{ArrowUp}');
    expect(screen.getByTestId('v').textContent).toBe('0.7');
    await userEvent.keyboard('{Shift>}{ArrowUp}{/Shift}');
    expect(screen.getByTestId('v').textContent).toBe('1.7');
    await userEvent.clear(input);
    await userEvent.type(input, '2.25');
    await userEvent.tab();
    expect(screen.getByRole('textbox', { name: 'Loss' }).getAttribute('aria-invalid')).toBe('true');
  });

  it('leaves a value with more digits than it shows alone until it is edited', async () => {
    function Loss() {
      const [v, setV] = useState<number | null>(0.04);
      return (
        <>
          <NumberField label="Loss" min={0} max={100} decimals={1} step={0.5} value={v} onChange={setV} />
          <span data-testid="v">{String(v)}</span>
        </>
      );
    }
    render(<Loss />);
    await userEvent.click(screen.getByRole('textbox', { name: 'Loss' }));
    await userEvent.tab();
    expect(screen.getByTestId('v').textContent).toBe('0.04');
    await userEvent.click(screen.getByRole('textbox', { name: 'Loss' }));
    await userEvent.keyboard('{ArrowUp}');
    expect(screen.getByTestId('v').textContent).toBe('0.5');
  });

  it('announces the unit to assistive technology before any error occurs', () => {
    render(<Harness />);
    const input = screen.getByRole('textbox', { name: 'Scan cycle' });
    const ids = (input.getAttribute('aria-describedby') ?? '').split(' ').filter(Boolean);
    const unitDesc = screen.getByText('milliseconds');
    expect(ids).toContain(unitDesc.id);
  });
});

describe('decimals', () => {
  it('parses and formats with the allowed fraction digits', () => {
    expect(parseNumber('0.5', '%', 1)).toBe(0.5);
    expect(parseNumber('.5 %', '%', 1)).toBe(0.5);
    expect(parseNumber('0.55', '%', 1)).toBeNull();
    expect(parseNumber('0.5')).toBeNull();
    expect(formatNumber(0.30000000000000004, 1)).toBe('0.3');
    expect(formatNumber(2, 1)).toBe('2');
  });
});
