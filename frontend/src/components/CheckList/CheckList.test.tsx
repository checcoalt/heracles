import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { CheckList, type CheckItem } from './CheckList';

const FAILED: CheckItem = {
  id: 'net_admin',
  label: 'Host network privilege',
  status: 'failed',
  detail: 'Missing CAP_NET_ADMIN.',
  impact: 'Blocks every deploy.',
  remedy: 'sudo setcap cap_net_admin+ep heracles',
  scope: 'every node',
};

describe('CheckList', () => {
  it('shows the outcome in words, the impact and the remedy in the detailed form', () => {
    render(<CheckList items={[FAILED]} />);
    expect(screen.getByRole('heading', { level: 3, name: 'Host network privilege' })).toBeTruthy();
    expect(screen.getByText('Failed')).toBeTruthy();
    expect(screen.getByText('Blocks every deploy.')).toBeTruthy();
    // The command is colored, so its text spans several elements: match the whole block.
    expect(screen.getByLabelText('Run on the host').textContent).toBe(
      'sudo setcap cap_net_admin+ep heracles',
    );
    expect(screen.getByText('every node')).toBeTruthy();
  });

  it('leaves the impact and the remedy out of the compact form', () => {
    render(<CheckList items={[FAILED]} density="compact" />);
    expect(screen.queryByText('Blocks every deploy.')).toBeNull();
    expect(screen.queryByText('Run on the host')).toBeNull();
    expect(screen.getByText('Missing CAP_NET_ADMIN.')).toBeTruthy();
  });

  it('reports which check to run again', async () => {
    const onRerun = vi.fn();
    render(<CheckList items={[FAILED]} onRerun={onRerun} />);
    await userEvent.click(screen.getByRole('button', { name: 'Re-run Host network privilege' }));
    expect(onRerun).toHaveBeenCalledWith('net_admin');
  });

  it('drops Re-run and hides the remedy while checking, saying Checking once', () => {
    render(<CheckList items={[{ ...FAILED, status: 'checking' }]} onRerun={vi.fn()} />);
    const item = screen.getByRole('listitem');
    expect(item.getAttribute('aria-busy')).toBe('true');
    expect(within(item).queryByRole('button', { name: /Re-run/ })).toBeNull();
    expect(within(item).getAllByText('Checking')).toHaveLength(1);
    expect(within(item).queryByText('Run on the host')).toBeNull();
  });

  it('gives each item an anchor id when asked', () => {
    render(<CheckList items={[FAILED]} idPrefix="check-" />);
    expect(screen.getByRole('listitem').id).toBe('check-net_admin');
  });
});
