import { create } from '@bufbuild/protobuf';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { NodeSchema } from '../../../api/generated/heracles/v1/topology_pb';
import type { NodeInterface } from '../topology/types';
import { RadioFields } from './RadioFields';
import { checkNode } from './nodeConfig';
import { configFromWire } from '../../../api/nodeConfig';

describe('the bridge of an access point', () => {
  const radio = (bridge: string): NodeInterface => ({
    name: 'wlan0',
    medium: 'wifi',
    edge: 'top',
    role: 'ap',
    ssid: 'plant',
    frequencyMhz: 2437,
    bridge,
  });
  const check = (i: NodeInterface) =>
    checkNode(
      'ap-1',
      [i, { name: 'eth1', medium: 'ethernet', edge: 'top' }],
      configFromWire(create(NodeSchema, { runtime: 'image' })),
      new Set(),
      [],
    )['iface.0.bridge'];

  it('stops the save when it is an interface, or no name for one', () => {
    for (const bridge of ['eth1', 'wlan0', 'eth0', 'lo'])
      expect(check(radio(bridge))).toMatch(/an interface/);
    for (const bridge of ['br 0', 'a-bridge-too-long']) expect(check(radio(bridge))).toMatch(/15 letters/);
    for (const bridge of ['', 'br0']) expect(check(radio(bridge))).toBeUndefined();
    expect(check({ ...radio('eth1'), role: 'station' })).toBeUndefined();
  });

  it('gives a station that becomes another radio the default channel', async () => {
    const onChange = vi.fn();
    const station: NodeInterface = { name: 'wlan0', medium: 'wifi', edge: 'top', role: 'station' };
    render(<RadioFields radio={station} onChange={onChange} errorOf={() => undefined} aps={[]} />);
    await userEvent.click(screen.getByRole('radio', { name: /Mesh/ }));
    expect(onChange).toHaveBeenCalledWith({ ...station, role: 'mesh', frequencyMhz: 2412 });
  });

  it('shows what is wrong on its field', () => {
    render(
      <RadioFields
        radio={radio('eth1')}
        onChange={vi.fn()}
        errorOf={(field) => (field === 'bridge' ? 'wrong bridge' : undefined)}
        aps={[]}
      />,
    );
    expect(screen.getByRole('textbox', { name: /Bridge to/ })).toHaveProperty('value', 'eth1');
    expect(screen.getByText('wrong bridge')).toBeTruthy();
  });
});
