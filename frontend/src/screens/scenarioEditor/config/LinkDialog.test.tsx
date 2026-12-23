import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { SceneLink } from '../topology/TopologyScene';
import { BusDialog } from './BusDialog';
import { LinkDialog } from './LinkDialog';

const LINK: SceneLink = {
  a: { node: 'plc-1', iface: 'eth1' },
  b: { node: 'sw-1', iface: 'eth2' },
  aToB: { delayMs: 20 },
};

describe('LinkDialog', () => {
  it('saves both directions, copying one into the other', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(<LinkDialog link={LINK} onSave={onSave} onClose={() => undefined} />);
    await user.type(
      screen.getAllByRole('textbox', { name: /Loss/, hidden: true })[0] ?? document.body,
      '0.5',
    );
    await user.click(
      screen.getByRole('button', { name: 'Copy plc-1 to sw-1 into the other direction', hidden: true }),
    );
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    expect(onSave).toHaveBeenCalledWith({ delayMs: 20, lossPercent: 0.5 }, { delayMs: 20, lossPercent: 0.5 });
  });

  it('refuses to save jitter without a delay, saying why', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(<LinkDialog link={{ ...LINK, aToB: {} }} onSave={onSave} onClose={() => undefined} />);
    await user.type(
      screen.getAllByRole('textbox', { name: /Jitter/, hidden: true })[0] ?? document.body,
      '5',
    );
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    expect(onSave).not.toHaveBeenCalled();
    expect(screen.getByText('Jitter needs a delay.')).toBeTruthy();
  });

  it('is read only while deployed', () => {
    render(<LinkDialog link={LINK} readOnly onSave={() => undefined} onClose={() => undefined} />);
    expect(screen.queryByRole('button', { name: 'Save', hidden: true })).toBeNull();
    expect(screen.getAllByText('Stop the scenario to change the conditioning.').length).toBeGreaterThan(0);
  });
});

describe('BusDialog', () => {
  const BUS = {
    name: 'can-a',
    bitrate: 1_000_000,
    x: 0,
    y: 0,
    width: 400,
  };
  const TAPS = [{ node: 'plc-1', iface: 'can0' }];

  it('keeps the bitrate of the bus when only its name changes', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(
      <BusDialog
        bus={BUS}
        taps={TAPS}
        nameError={() => undefined}
        onSave={onSave}
        onClose={() => undefined}
      />,
    );
    await user.type(screen.getByRole('textbox', { name: 'Name', hidden: true }), '2');
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    expect(onSave).toHaveBeenCalledWith({ name: 'can-a2', bitrate: 1_000_000 });
  });

  it('saves a new name and bitrate', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(
      <BusDialog
        bus={BUS}
        taps={TAPS}
        nameError={() => undefined}
        onSave={onSave}
        onClose={() => undefined}
      />,
    );
    const name = screen.getByRole('textbox', { name: 'Name', hidden: true });
    await user.clear(name);
    await user.type(name, 'can-b');
    await user.click(screen.getByRole('radio', { name: '250k', hidden: true }));
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    expect(onSave).toHaveBeenCalledWith({ name: 'can-b', bitrate: 250_000 });
  });

  it('shows why a name is refused', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(
      <BusDialog
        bus={BUS}
        taps={TAPS}
        nameError={(n) => (n === 'can-a' ? undefined : 'Taken.')}
        onSave={onSave}
        onClose={() => undefined}
      />,
    );
    await user.type(screen.getByRole('textbox', { name: 'Name', hidden: true }), 'x');
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    expect(onSave).not.toHaveBeenCalled();
    expect(screen.getByText('Taken.')).toBeTruthy();
  });
});
