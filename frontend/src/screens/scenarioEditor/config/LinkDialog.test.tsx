import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { SceneLink } from '../topology/TopologyScene';
import { BusDialog } from './BusDialog';
import { LinkDialog } from './LinkDialog';
import { LiveLinkDialog } from './LiveLinkDialog';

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

  it('is read only while locked, with the reason', () => {
    render(
      <LinkDialog link={LINK} locked="Stop it first." onSave={() => undefined} onClose={() => undefined} />,
    );
    expect(screen.queryByRole('button', { name: 'Save', hidden: true })).toBeNull();
    expect(screen.getAllByText('Stop it first.').length).toBeGreaterThan(0);
  });
});

describe('LiveLinkDialog', () => {
  const field = (name: RegExp, n = 0) =>
    screen.getAllByRole<HTMLInputElement>('textbox', { name, hidden: true })[n] ?? new HTMLInputElement();
  const button = (name: string) => screen.getByRole('button', { name, hidden: true });
  const isOff = (name: string) =>
    button(name).getAttribute('aria-disabled') === 'true' || (button(name) as HTMLButtonElement).disabled;

  it("shows the values in force, each with the scenario's under it", () => {
    render(
      <LiveLinkDialog
        link={{ deployed: LINK, current: { ...LINK, aToB: { delayMs: 300, lossPercent: 2 } } }}
        onApply={() => Promise.resolve()}
        onClose={() => undefined}
      />,
    );
    expect(field(/Delay/).value).toBe('300');
    expect(screen.getByText('Scenario: 20 ms')).toBeTruthy();
    expect(screen.getAllByText('Scenario: line rate')).toHaveLength(2);
    expect(screen.getByRole('status', { hidden: true }).textContent).toContain('other values');
    expect(isOff('Back to scenario values')).toBe(false);
  });

  it('applies what was typed, then follows the link again, whoever changes it', async () => {
    const user = userEvent.setup();
    const onApply = vi.fn(() => Promise.resolve());
    const dialog = (current: SceneLink) => (
      <LiveLinkDialog link={{ deployed: LINK, current }} onApply={onApply} onClose={() => undefined} />
    );
    const { rerender } = render(dialog(LINK));
    expect(isOff('Back to scenario values')).toBe(true);
    await user.type(field(/Loss/, 1), '5');
    await user.click(button('Apply now'));
    expect(onApply).toHaveBeenCalledWith({ bToA: { lossPercent: 5 } });
    rerender(dialog({ ...LINK, bToA: { lossPercent: 7 } }));
    expect(field(/Loss/, 1).value).toBe('7');
  });

  it("goes back to the scenario's values", async () => {
    const onApply = vi.fn(() => Promise.resolve());
    render(
      <LiveLinkDialog
        link={{ deployed: LINK, current: { a: LINK.a, b: LINK.b } }}
        onApply={onApply}
        onClose={() => undefined}
      />,
    );
    await userEvent.click(button('Back to scenario values'));
    expect(onApply).toHaveBeenCalledWith({ aToB: { delayMs: 20 }, bToA: {} });
  });

  it('says why the link was not changed, and keeps what was typed', async () => {
    const user = userEvent.setup();
    const onApply = vi.fn(() => Promise.reject(new Error('one of its nodes is not running')));
    render(
      <LiveLinkDialog link={{ deployed: LINK, current: LINK }} onApply={onApply} onClose={() => undefined} />,
    );
    await user.type(field(/Loss/), '5');
    await user.click(button('Apply now'));
    expect(await screen.findByText(/one of its nodes is not running/)).toBeTruthy();
    expect(field(/Loss/).value).toBe('5');
  });

  it('changes nothing when the values are already in force, and says so', async () => {
    const onApply = vi.fn(() => Promise.resolve());
    render(
      <LiveLinkDialog link={{ deployed: LINK, current: LINK }} onApply={onApply} onClose={() => undefined} />,
    );
    await userEvent.click(button('Apply now'));
    expect(onApply).not.toHaveBeenCalled();
    expect(screen.getByRole('status', { hidden: true }).textContent).toContain('already in force');
  });

  it('refuses jitter without a delay', async () => {
    const user = userEvent.setup();
    const onApply = vi.fn(() => Promise.resolve());
    render(
      <LiveLinkDialog link={{ deployed: LINK, current: LINK }} onApply={onApply} onClose={() => undefined} />,
    );
    await user.type(field(/Jitter/, 1), '5');
    await user.click(button('Apply now'));
    expect(onApply).not.toHaveBeenCalled();
    expect(screen.getByText('Jitter needs a delay.')).toBeTruthy();
  });
});

describe('BusDialog', () => {
  const BUS = {
    id: 'can-a',
    name: 'can-a',
    bitrate: 1_000_000,
    x: 0,
    y: 0,
    width: 400,
    members: [{ node: 'plc-1', iface: 'can0' }],
  };
  const candidates = () => [{ node: 'ecu-1', iface: 'can1', isNew: true }];

  it('keeps the bitrate of the bus when only its name changes', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(
      <BusDialog
        bus={BUS}
        candidates={candidates}
        nameError={() => undefined}
        onSave={onSave}
        onClose={() => undefined}
      />,
    );
    await user.type(screen.getByRole('textbox', { name: 'Name', hidden: true }), '2');
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    expect(onSave).toHaveBeenCalledWith({ name: 'can-a2', bitrate: 1_000_000, members: BUS.members });
  });

  it('saves a new name and bitrate', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(
      <BusDialog
        bus={BUS}
        candidates={candidates}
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
    expect(onSave).toHaveBeenCalledWith({ name: 'can-b', bitrate: 250_000, members: BUS.members });
  });

  it('adds a node on the interface it is offered, and takes a member off', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(
      <BusDialog
        bus={BUS}
        candidates={candidates}
        nameError={() => undefined}
        onSave={onSave}
        onClose={() => undefined}
      />,
    );
    await user.click(screen.getByRole('button', { name: 'Add member', hidden: true }));
    await user.click(screen.getByRole('menuitem', { name: 'ecu-1, new can1', hidden: true }));
    await user.click(screen.getByRole('button', { name: 'Remove plc-1', hidden: true }));
    await user.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    expect(onSave).toHaveBeenCalledWith({
      name: 'can-a',
      bitrate: 1_000_000,
      members: [{ node: 'ecu-1', iface: 'can1' }],
    });
  });

  it('changes no member while locked', () => {
    render(
      <BusDialog
        bus={BUS}
        candidates={candidates}
        nameError={() => undefined}
        locked="Stop the scenario to edit it."
        onSave={() => undefined}
        onClose={() => undefined}
      />,
    );
    expect(screen.getByText('plc-1 can0')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /Add member|Remove/, hidden: true })).toBeNull();
  });

  it('only closes while the scenario runs', () => {
    render(
      <BusDialog
        bus={BUS}
        candidates={candidates}
        nameError={() => undefined}
        locked="Stop the scenario to change the bus."
        onDelete={() => undefined}
        onSave={() => undefined}
        onClose={() => undefined}
      />,
    );
    // The one in the header and the one in the footer.
    expect(screen.getAllByRole('button', { name: 'Close', hidden: true })).toHaveLength(2);
    for (const name of ['Save', 'Cancel', 'Delete bus'])
      expect(screen.queryByRole('button', { name, hidden: true })).toBeNull();
  });

  it('shows why a name is refused', async () => {
    const user = userEvent.setup();
    const onSave = vi.fn();
    render(
      <BusDialog
        bus={BUS}
        candidates={candidates}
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
