import { act, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { NodeSchema } from '../../../api/generated/heracles/v1/topology_pb';
import { HMI, LINKS, NEAR_BUSES, NEAR_NODES, PLC, SWITCH } from './sampleTopology';
import { runActions } from './nodeActions';
import { TopologyNode } from './TopologyNode';
import { TopologyScene } from './TopologyScene';
import { farEnds } from './wiring';

describe('TopologyNode', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('names the node and opens its configuration on double click and Enter', async () => {
    const onOpen = vi.fn();
    render(<TopologyNode node={PLC} zoom="card" onOpen={onOpen} />);
    const body = screen.getByRole('button', { name: /^plc-1\s*,\s*OpenPLC$/ });
    await userEvent.dblClick(body);
    body.focus();
    await userEvent.keyboard('{Enter}');
    expect(onOpen).toHaveBeenCalledTimes(2);
  });

  it('labels each pin with its interface, medium and link, and opens its card on focus', async () => {
    const onOpenInterface = vi.fn();
    render(
      <TopologyNode node={PLC} zoom="card" farEnds={farEnds(LINKS)} onOpenInterface={onOpenInterface} />,
    );
    const pin = screen.getByRole('button', { name: 'eth1, Ethernet, linked to sw-1 eth1' });
    act(() => {
      pin.focus();
    });
    const card = screen.getByRole('tooltip', { hidden: true });
    expect(card.textContent).toContain('10.10.0.11/24');
    expect(pin.getAttribute('aria-describedby')).toBe(card.id);
    await userEvent.keyboard('{Enter}');
    expect(onOpenInterface).toHaveBeenCalledWith('eth1');
    await userEvent.keyboard('{Escape}');
    expect(screen.queryByRole('tooltip', { hidden: true })).toBeNull();
  });

  it('opens the card after a short delay on hover, stays open across the gap, and closes on leave or Esc', () => {
    vi.useFakeTimers();
    render(<TopologyNode node={PLC} zoom="card" />);
    const pin = screen.getByRole('button', { name: 'eth2, Ethernet, free' });
    act(() => {
      pin.dispatchEvent(new PointerEvent('pointerover', { bubbles: true }));
    });
    expect(screen.queryByRole('tooltip', { hidden: true })).toBeNull();
    act(() => {
      vi.advanceTimersByTime(300);
    });
    const card = screen.getByRole('tooltip', { hidden: true });
    expect(card.textContent).toContain('Drag from it to link');
    // Leaving the pin starts a short grace period so the pointer can cross onto the card.
    act(() => {
      pin.dispatchEvent(new PointerEvent('pointerout', { bubbles: true }));
    });
    expect(screen.getByRole('tooltip', { hidden: true })).toBeTruthy();
    // Entering the card cancels the pending close.
    act(() => {
      card.dispatchEvent(new PointerEvent('pointerover', { bubbles: true }));
      vi.advanceTimersByTime(300);
    });
    expect(screen.getByRole('tooltip', { hidden: true })).toBeTruthy();
    // Leaving the card closes it after the grace period.
    act(() => {
      card.dispatchEvent(new PointerEvent('pointerout', { bubbles: true }));
      vi.advanceTimersByTime(200);
    });
    expect(screen.queryByRole('tooltip', { hidden: true })).toBeNull();
    // Escape dismisses a hovered card even without focus on the pin.
    act(() => {
      pin.dispatchEvent(new PointerEvent('pointerover', { bubbles: true }));
      vi.advanceTimersByTime(300);
    });
    expect(screen.getByRole('tooltip', { hidden: true })).toBeTruthy();
    act(() => {
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    });
    expect(screen.queryByRole('tooltip', { hidden: true })).toBeNull();
  });

  it('shows the actions and fans the signals out when focused or selected', async () => {
    const onLogs = vi.fn();
    const { rerender } = render(<TopologyNode node={PLC} zoom="card" onOpen={() => undefined} />);
    expect(screen.queryByRole('group', { name: 'plc-1 actions' })).toBeNull();
    await userEvent.tab();
    expect(screen.getByRole('group', { name: 'plc-1 actions' })).toBeTruthy();
    rerender(
      <TopologyNode
        node={PLC}
        zoom="card"
        selected
        status="running"
        onOpen={() => undefined}
        actions={{ onLogs }}
      />,
    );
    await userEvent.click(screen.getByRole('button', { name: 'Logs' }));
    expect(onLogs).toHaveBeenCalledWith('plc-1');
    expect(screen.getByText('LIT101')).toBeTruthy();
    expect(screen.getByText('+9 more')).toBeTruthy();
  });

  it('opens the display of a vm that runs and has a graphical one', async () => {
    const onDisplay = vi.fn();
    const vm = (display: string) => ({
      ...HMI,
      wire: create(NodeSchema, { runtime: 'vm', vm: { display } }),
    });
    const card = (display: string, status: 'running' | 'paused') => (
      <TopologyNode node={vm(display)} zoom="card" status={status} selected actions={{ onDisplay }} />
    );
    const { rerender } = render(card('graphical', 'running'));
    await userEvent.click(screen.getByRole('button', { name: 'Open display' }));
    expect(onDisplay).toHaveBeenCalledWith('hmi-1');
    rerender(card('graphical', 'paused'));
    expect(screen.queryByRole('button', { name: 'Open display' })).toBeNull();
    rerender(card('serial', 'running'));
    expect(screen.queryByRole('button', { name: 'Open display' })).toBeNull();
  });

  it('keeps on the card of a running vm the actions used most, and the others for its menu', () => {
    const run = vi.fn();
    const wire = create(NodeSchema, {
      runtime: 'vm',
      vm: { display: 'graphical' },
      url: 'http://127.0.0.1:8080',
    });
    const actions = {
      onShell: run,
      onLogs: run,
      onDownloadLogs: run,
      onDisplay: run,
      onSnapshot: run,
      onRestore: run,
      onStop: run,
      onStart: run,
      onRestart: run,
      onReset: run,
    };
    render(
      <TopologyNode
        node={{ ...HMI, wire }}
        zoom="card"
        status="running"
        selected
        onOpen={run}
        actions={actions}
      />,
    );
    const bar = within(screen.getByRole('group', { name: 'hmi-1 actions' }));
    const names = ['Shell', 'Logs', 'Open display', 'Stop node', 'Restart node', 'Configure'];
    expect(bar.getAllByRole('button')).toEqual(names.map((name) => bar.getByRole('button', { name })));
  });

  it('stops and starts no node that holds hardware of the host: the menu says why, the card has neither', () => {
    const run = vi.fn();
    const on = { onLogs: run, onStop: run, onStart: run, onRestart: run, onReset: run };
    const device = { ...HMI, wire: create(NodeSchema, { runtime: 'hardware' }) };
    const card = { name: 'wlan0', medium: 'wifi' as const, edge: 'top' as const, hostRadio: 'lab-radio' };
    for (const node of [device, { ...PLC, interfaces: [card] }]) {
      const [logs, ...held] = [
        ...runActions(node, 'running', on),
        ...runActions(node, 'stopped', on).slice(1),
      ];
      expect(logs).toMatchObject({ label: 'Logs', onCard: true });
      expect(held.map((a) => a.label)).toEqual([
        'Stop node',
        'Restart node',
        'Reset node',
        'Start node',
        'Reset node',
      ]);
      for (const a of held) {
        expect(a.onCard).toBe(false);
        expect(a.disabledReason).toMatch(/hardware of the host/);
      }
    }
    expect(runActions(PLC, 'running', on).every((a) => a.disabledReason === undefined)).toBe(true);
  });

  it('restarts a node that runs, and starts one that does not', async () => {
    const onRestart = vi.fn();
    const card = (status: 'running' | 'paused' | 'stopped') => (
      <TopologyNode
        node={PLC}
        zoom="card"
        status={status}
        selected
        actions={{ onRestart, onStart: vi.fn() }}
      />
    );
    const { rerender } = render(card('running'));
    await userEvent.click(screen.getByRole('button', { name: 'Restart node' }));
    expect(onRestart).toHaveBeenCalledExactlyOnceWith('plc-1');
    rerender(card('paused'));
    expect(screen.queryByRole('button', { name: 'Restart node' })).toBeNull();
    rerender(card('stopped'));
    expect(screen.queryByRole('button', { name: 'Restart node' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Start node' })).toBeTruthy();
  });

  it('shows the state in place of the type while deployed', () => {
    render(<TopologyNode node={PLC} zoom="card" status="failed" />);
    expect(screen.getByText('Failed')).toBeTruthy();
    expect(screen.queryByText('OpenPLC')).toBeNull();
  });

  it('folds pins past the edge capacity into +N, six per edge on the symbol', () => {
    const interfaces = Array.from({ length: 8 }, (_, i) => ({
      name: `eth${String(i + 1)}`,
      medium: 'ethernet' as const,
      edge: 'bottom' as const,
    }));
    render(<TopologyNode node={{ ...SWITCH, interfaces }} zoom="symbol" />);
    expect(screen.getByText('+3')).toBeTruthy();
    expect(screen.getAllByRole('button', { name: /^eth/ })).toHaveLength(5);
  });

  it('marks the pins a dragged link can or cannot reach', () => {
    render(<TopologyNode node={PLC} zoom="card" targets={{ eth2: 'valid', can0: 'invalid' }} />);
    const pins = screen.getAllByRole('button');
    expect(pins.filter((p) => p.classList.contains('is-valid'))).toHaveLength(1);
    expect(pins.filter((p) => p.classList.contains('is-invalid'))).toHaveLength(1);
  });

  it('renders pins on the left and right edges without colliding with signal diamonds', () => {
    const sideNode = {
      ...PLC,
      interfaces: [
        { name: 'eth1', medium: 'ethernet' as const, edge: 'left' as const },
        { name: 'eth2', medium: 'ethernet' as const, edge: 'right' as const },
      ],
    };
    render(<TopologyNode node={sideNode} zoom="card" />);
    const leftPin = screen.getByRole('button', { name: 'eth1, Ethernet, free' });
    const rightPin = screen.getByRole('button', { name: 'eth2, Ethernet, free' });
    // PLC has both Inputs (left) and Outputs (right) at y=40, so the interface pins sit at y=20.
    expect(leftPin.style.left).toBe('0px');
    expect(leftPin.style.top).toBe('20px');
    expect(rightPin.style.left).toBe('240px');
    expect(rightPin.style.top).toBe('20px');
  });
});

describe('TopologyScene', () => {
  it('draws one path per link and one tap per bus member', () => {
    const { container } = render(
      <TopologyScene
        label="scene"
        zoom="card"
        width={880}
        height={620}
        nodes={NEAR_NODES}
        links={LINKS}
        buses={NEAR_BUSES}
      />,
    );
    expect(container.querySelectorAll('.sc-topo-link--ethernet')).toHaveLength(3);
    expect(container.querySelectorAll('.sc-topo-link--wifi')).toHaveLength(1);
    expect(container.querySelectorAll('.sc-topo-link--can')).toHaveLength(2);
    expect(screen.getByRole('group', { name: 'scene' })).toBeTruthy();
  });

  it('marks the links it is given a mark for, naming the mark and the ends', () => {
    render(
      <TopologyScene
        label="scene"
        zoom="card"
        width={880}
        height={620}
        nodes={NEAR_NODES}
        links={LINKS}
        linkMarks={
          new Map([
            ['sw-1.eth1-plc-1.eth1', 'conditioned'],
            ['sw-1.eth3-hmi-1.eth1', 'altered'],
          ])
        }
      />,
    );
    expect(
      screen
        .getAllByRole('img')
        .map((m) => m.getAttribute('aria-label'))
        .filter((n) => n?.includes(' link')),
    ).toEqual([
      'Conditioned link, sw-1 eth1 to plc-1 eth1',
      "Running link with other values than the scenario's, sw-1 eth3 to hmi-1 eth1",
    ]);
  });

  it('skips links whose interface does not exist', () => {
    const { container } = render(
      <TopologyScene
        label="scene"
        zoom="card"
        width={400}
        height={400}
        nodes={NEAR_NODES}
        links={[{ a: { node: 'sw-1', iface: 'eth9' }, b: { node: 'plc-1', iface: 'eth1' } }]}
      />,
    );
    expect(container.querySelectorAll('.sc-topo-link')).toHaveLength(0);
  });
});
