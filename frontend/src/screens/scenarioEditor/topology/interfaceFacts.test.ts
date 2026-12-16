import { describe, expect, it } from 'vitest';
import { interfaceFacts, mediumLabel, signalFacts } from './interfaceFacts';
import type { NodeInterface } from './types';

const eth: NodeInterface = { name: 'eth1', medium: 'ethernet', edge: 'top' };

describe('mediumLabel', () => {
  it('names the medium, and the role for Wi-Fi', () => {
    expect(mediumLabel(eth)).toBe('Ethernet');
    expect(mediumLabel({ medium: 'wifi', role: 'ap' })).toBe('Wi-Fi, access point');
    expect(mediumLabel({ medium: 'can' })).toBe('CAN');
  });
});

describe('interfaceFacts', () => {
  it('shows only the fields an Ethernet interface sets, and says Linked when stopped', () => {
    const f = interfaceFacts({
      ...eth,
      address: '10.10.0.11/24',
      linkedTo: 'sw-1 eth1',
      gateway: '10.10.0.1',
    });
    expect(f.status).toEqual({ word: 'Linked', tone: 'neutral' });
    expect(f.rows).toEqual([
      ['Address', '10.10.0.11/24'],
      ['Gateway', '10.10.0.1'],
      ['Linked to', 'sw-1 eth1'],
    ]);
    expect(f.foot).toBe('Double click: configure eth1');
  });

  it('says what a free interface lacks and how to link it', () => {
    const f = interfaceFacts(eth);
    expect(f.status.word).toBe('Free');
    expect(f.rows).toEqual([
      ['Address', 'No address', 'muted'],
      ['MAC', 'derived at deploy', 'muted'],
    ]);
    expect(f.foot).toBe('Drag from it to link. Double click: configure eth1');
  });

  it('adds the live state while deployed, and waits for values not reported yet', () => {
    const up = interfaceFacts({
      ...eth,
      linkedTo: 'sw-1 eth1',
      live: { state: 'up', traffic: 'rx 1 Mbit/s' },
    });
    expect(up.status).toEqual({ word: 'Up', tone: 'success' });
    expect(up.rows).toContainEqual(['Traffic', 'rx 1 Mbit/s']);
    const starting = interfaceFacts({ ...eth, live: { state: 'starting' } });
    expect(starting.status.tone).toBe('progress');
    expect(starting.rows).toContainEqual(['Traffic', 'Waiting', 'muted']);
    expect(interfaceFacts({ ...eth, live: { state: 'down' } }).status).toEqual({
      word: 'Down',
      tone: 'warning',
    });
  });

  it('describes Wi-Fi roles, never a secret value, and a station that cannot associate', () => {
    const ap = interfaceFacts({
      name: 'wlan0',
      medium: 'wifi',
      role: 'ap',
      edge: 'bottom',
      ssid: 'plant-wifi',
      security: 'WPA2 personal, passphrase set',
      live: { state: 'up', stations: ['flow-3', 'cam-1'] },
    });
    expect(ap.medium).toBe('Wi-Fi, access point');
    expect(ap.rows).toContainEqual(['Stations', '2 associated: flow-3, cam-1']);
    const sta = interfaceFacts({
      name: 'wlan0',
      medium: 'wifi',
      role: 'station',
      edge: 'top',
      linkedTo: 'ap-1 wlan0',
      live: { state: 'not-associated', since: '42 s' },
    });
    expect(sta.status).toEqual({ word: 'Not associated', tone: 'warning' });
    expect(sta.rows).toContainEqual(['Access point', 'ap-1 wlan0']);
    expect(sta.rows).toContainEqual(['Since', '42 s, retrying', 'warning']);
    expect(sta.foot).toBe('The access point is not answering. Open its logs.');
    const mesh = interfaceFacts({
      name: 'wlan1',
      medium: 'wifi',
      role: 'mesh',
      edge: 'top',
      linkedTo: '3 peers',
    });
    expect(mesh.rows).toContainEqual(['Peers', '3 peers']);
  });

  it('marks a monitor radio as capture only', () => {
    const f = interfaceFacts({
      name: 'wlan2',
      medium: 'wifi',
      role: 'monitor',
      edge: 'top',
      channel: '6, 2437 MHz',
    });
    expect(f.status.word).toBe('Capture only');
    expect(f.rows).toContainEqual(['Use', 'raw frames for a tool in the node']);
    expect(f.foot).toBe('A monitor radio never links. Double click: configure wlan2');
  });

  it('describes a CAN tap by its bus, and its live frames', () => {
    const f = interfaceFacts({
      name: 'can0',
      medium: 'can',
      edge: 'bottom',
      bus: 'can-a',
      bitrate: '500 kbit/s',
      members: ['plc-1', 'ecu-1'],
      live: { state: 'up', frames: '412 per s' },
    });
    expect(f.rows).toEqual([
      ['Bus', 'can-a'],
      ['Bitrate', '500 kbit/s'],
      ['Members', '2: plc-1, ecu-1'],
      ['Frames', '412 per s'],
    ]);
    expect(f.foot).toBe('Double click: configure the bus');
    expect(interfaceFacts({ name: 'can0', medium: 'can', edge: 'bottom' }).status.word).toBe('Linked');
  });
});

describe('signalFacts', () => {
  it('lists the linked signals with their peer and value, and counts the rest', () => {
    const f = signalFacts(
      'Inputs',
      { total: 12, signals: [{ name: 'LIT101', peer: 'plant-1', value: '742.3' }, { name: 'X' }] },
      true,
    );
    expect(f.medium).toBe('12 signals, 1 linked');
    expect(f.status).toEqual({ word: 'Live', tone: 'success' });
    expect(f.rows).toEqual([
      ['LIT101', '742.3, from plant-1'],
      ['Not linked', '11 more', 'muted'],
    ]);
    expect(
      signalFacts('Outputs', { total: 1, signals: [{ name: 'MV101', peer: 'v-1' }] }, false).rows,
    ).toEqual([['MV101', 'to v-1']]);
    expect(
      signalFacts('Outputs', { total: 1, signals: [{ name: 'MV101', peer: 'v-1' }] }, false).status.word,
    ).toBe('Linked');
    expect(signalFacts('Inputs', { total: 2, signals: [] }, false).status.word).toBe('Free');
  });
});
