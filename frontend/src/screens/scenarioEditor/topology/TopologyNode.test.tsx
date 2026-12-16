import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { ACTOR, LINKS, NEAR_BUSES, NEAR_NODES, PLC, SWITCH } from './sampleTopology';
import { TopologyNode } from './TopologyNode';
import { TopologyScene } from './TopologyScene';

describe('TopologyNode', () => {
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
    render(<TopologyNode node={PLC} zoom="card" onOpenInterface={onOpenInterface} />);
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

  it('opens the card after a short delay on hover, and closes it on leave', () => {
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
    expect(screen.getByRole('tooltip', { hidden: true }).textContent).toContain('Drag from it to link');
    act(() => {
      pin.dispatchEvent(new PointerEvent('pointerout', { bubbles: true }));
    });
    expect(screen.queryByRole('tooltip', { hidden: true })).toBeNull();
    vi.useRealTimers();
  });

  it('shows the actions and fans the signals out when focused or selected', async () => {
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
        onLogs={() => undefined}
      />,
    );
    expect(screen.getByRole('button', { name: 'Logs' })).toBeTruthy();
    expect(screen.getByText('LIT101')).toBeTruthy();
    expect(screen.getByText('+9 more')).toBeTruthy();
  });

  it('offers the transcript of a deployed actor', () => {
    render(
      <TopologyNode
        node={ACTOR}
        zoom="card"
        status="running"
        selected
        onOpen={() => undefined}
        onTranscript={() => undefined}
      />,
    );
    expect(screen.getByRole('button', { name: 'Transcript' })).toBeTruthy();
  });

  it('shows the state in place of the type while deployed', () => {
    render(<TopologyNode node={PLC} zoom="card" status="failed" />);
    expect(screen.getByText('Failed')).toBeTruthy();
    expect(screen.queryByText('OpenPLC')).toBeNull();
  });

  it('folds pins past the edge capacity into +N, three per edge on the symbol', () => {
    render(<TopologyNode node={SWITCH} zoom="symbol" />);
    expect(screen.getByText('+2')).toBeTruthy();
    expect(screen.getAllByRole('button', { name: /^eth/ })).toHaveLength(2);
  });

  it('marks the pins a dragged link can or cannot reach', () => {
    const { container } = render(
      <TopologyNode node={PLC} zoom="card" targets={{ eth2: 'valid', can0: 'invalid' }} />,
    );
    expect(container.querySelectorAll('.sc-topo-pin.is-valid')).toHaveLength(1);
    expect(container.querySelectorAll('.sc-topo-pin.is-invalid')).toHaveLength(1);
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
