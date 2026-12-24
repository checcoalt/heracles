import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { EntryList } from './EntryList';

/** The list with its entries in state, reporting blurs. */
function Harness({ initial = [], onBlurEntry }: { initial?: string[]; onBlurEntry?: (i: number) => void }) {
  const [v, setV] = useState<readonly string[]>(initial);
  return (
    <EntryList
      label="Published ports"
      noun="port"
      values={v}
      onChange={setV}
      {...(onBlurEntry && { onBlurEntry })}
      errors={v.map((x) => (x.endsWith('/http') ? 'Use tcp or udp.' : undefined))}
    />
  );
}

/** Waits for the focus move the list schedules after a change. */
const frame = () =>
  new Promise((r) => {
    requestAnimationFrame(r);
  });

describe('EntryList', () => {
  it('is a group named by its label', () => {
    render(<Harness />);
    expect(screen.getByRole('group', { name: 'Published ports' })).toBeTruthy();
  });

  it('adds an entry and focuses it', async () => {
    render(<Harness />);
    await userEvent.click(screen.getByRole('button', { name: 'Add port' }));
    await frame();
    const box = screen.getByRole('textbox', { name: 'port 1' });
    expect(document.activeElement).toBe(box);
    await userEvent.type(box, '80:80/tcp');
    expect((box as HTMLInputElement).value).toBe('80:80/tcp');
  });

  it('edits an entry of several lines without joining them', async () => {
    render(<Harness initial={['until x; do sleep 1; done\nexec suricata']} />);
    const box = screen.getByRole('textbox', { name: 'port 1' });
    await userEvent.type(box, ' -v');
    expect((box as HTMLTextAreaElement).value).toBe('until x; do sleep 1; done\nexec suricata -v');
  });

  it('keeps the focus when an entry of several lines becomes one line', async () => {
    render(<Harness initial={['one\ntwo']} />);
    const area = screen.getByRole('textbox', { name: 'port 1' });
    await userEvent.type(area, 'x', { initialSelectionStart: 0, initialSelectionEnd: 7 });
    await frame();
    const box = screen.getByRole('textbox', { name: 'port 1' });
    expect(document.activeElement).toBe(box);
    await userEvent.keyboard('yz');
    expect((box as HTMLInputElement).value).toBe('xyz');
  });

  it('removes an entry and moves focus to the next one, then to Add', async () => {
    render(<Harness initial={['1:1', '2:2']} />);
    await userEvent.click(screen.getByRole('button', { name: 'Remove port 1' }));
    await frame();
    const left = screen.getByRole('textbox', { name: 'port 1' });
    expect((left as HTMLInputElement).value).toBe('2:2');
    expect(document.activeElement).toBe(left);
    await userEvent.click(screen.getByRole('button', { name: 'Remove port 1' }));
    await frame();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Add port' }));
  });

  it('shows an entry error under it, tied to its input', () => {
    render(<Harness initial={['80:80/http']} />);
    const box = screen.getByRole('textbox', { name: 'port 1' });
    expect(box.getAttribute('aria-invalid')).toBe('true');
    expect(screen.getByText('Use tcp or udp.').id).toBe(box.getAttribute('aria-describedby'));
  });

  it('reports which entry lost focus', async () => {
    const onBlurEntry = vi.fn();
    render(<Harness initial={['1:1', '2:2']} onBlurEntry={onBlurEntry} />);
    await userEvent.click(screen.getByRole('textbox', { name: 'port 2' }));
    await userEvent.tab();
    expect(onBlurEntry).toHaveBeenCalledWith(1);
  });
});
