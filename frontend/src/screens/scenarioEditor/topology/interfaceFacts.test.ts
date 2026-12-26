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
    const f = interfaceFacts(
      {
        ...eth,
        address: '10.10.0.11/24',
      },
      'sw-1 eth1',
    );
    expect(f.status).toEqual({ word: 'Linked', tone: 'neutral' });
    expect(f.rows).toEqual([
      ['Address', '10.10.0.11/24'],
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

  it('describes Wi-Fi roles, and whether security is set', () => {
    const ap = interfaceFacts({
      name: 'wlan0',
      medium: 'wifi',
      role: 'ap',
      edge: 'bottom',
      ssid: 'plant-wifi',
      security: 'WPA2 personal, passphrase set',
    });
    expect(ap.medium).toBe('Wi-Fi, access point');
    expect(ap.rows).toContainEqual(['SSID', 'plant-wifi']);
    const sta = interfaceFacts(
      {
        name: 'wlan0',
        medium: 'wifi',
        role: 'station',
        edge: 'top',
      },
      'ap-1 wlan0',
    );
    expect(sta.rows).toContainEqual(['Access point', 'ap-1 wlan0']);
    const mesh = interfaceFacts(
      {
        name: 'wlan1',
        medium: 'wifi',
        role: 'mesh',
        edge: 'top',
      },
      '3 peers',
    );
    expect(mesh.rows).toContainEqual(['Peers', '3 peers']);
  });

  it('marks a monitor radio as capture only', () => {
    const f = interfaceFacts({
      name: 'wlan2',
      medium: 'wifi',
      role: 'monitor',
      edge: 'top',
    });
    expect(f.status.word).toBe('Capture only');
    expect(f.rows).toContainEqual(['Use', 'raw frames for a tool in the node']);
    expect(f.foot).toBe('A monitor radio never links. Double click: configure wlan2');
  });

  it('describes a CAN interface by its bus', () => {
    const can = { name: 'can0', medium: 'can', edge: 'bottom' } as const;
    const f = interfaceFacts(can, 'can-a');
    expect(f.rows).toEqual([['Bus', 'can-a']]);
    expect(f.status.word).toBe('Linked');
    expect(f.foot).toBe('Double click: configure can0');
    const free = interfaceFacts(can);
    expect(free.status.word).toBe('Free');
    expect(free.foot).toBe('A bus takes it from its dialog. Double click: configure can0');
  });
});

describe('signalFacts', () => {
  it('lists the linked signals with their peer, and counts the rest', () => {
    const f = signalFacts(
      'Inputs',
      { total: 12, signals: [{ name: 'LIT101', peer: 'plant-1' }, { name: 'X' }] },
      true,
    );
    expect(f.medium).toBe('12 signals, 1 linked');
    expect(f.status).toEqual({ word: 'Live', tone: 'success' });
    expect(f.rows).toEqual([
      ['LIT101', 'from plant-1'],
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
