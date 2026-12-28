import { create } from '@bufbuild/protobuf';
import { describe, expect, it, vi } from 'vitest';
import { FieldSpecSchema, type ProtocolType } from '../../../api/generated/heracles/v1/management_pb';
import {
  fieldsOf,
  inRole,
  newBinding,
  portOf,
  protocolErrors,
  protocolLabel,
  settingError,
  withSetting,
} from './protocolSettings';
import { SAMPLE_PROTOCOLS } from './sampleConfig';

function sample(id: string): ProtocolType {
  const type = SAMPLE_PROTOCOLS.find((t) => t.id === id);
  if (!type) throw new Error(`no sample ${id}`);
  return type;
}

describe('protocol settings', () => {
  it('names a protocol by its label, or its id when it has none', () => {
    expect(protocolLabel('mqtt', SAMPLE_PROTOCOLS)).toBe('MQTT');
    expect(protocolLabel('ghost', SAMPLE_PROTOCOLS)).toBe('ghost');
  });

  it('offers a role its own settings and the shared ones', () => {
    expect(fieldsOf(sample('mqtt'), 'broker').map((f) => f.key)).toEqual(['port']);
    expect(fieldsOf(sample('mqtt'), 'client').map((f) => f.key)).toEqual([
      'host',
      'port',
      'password',
      'retain',
    ]);
    expect(fieldsOf(undefined, 'client')).toEqual([]);
  });

  it('starts a binding in the first role, with nothing set: the backend fills the defaults', () => {
    expect(newBinding(sample('canopen'))).toMatchObject({ role: 'slave', settings: {}, signals: [] });
    expect(newBinding(sample('mqtt'))).toMatchObject({ role: 'broker', settings: {} });
    // Over plain http from another host the browser has no randomUUID.
    vi.stubGlobal('crypto', { getRandomValues: crypto.getRandomValues.bind(crypto) });
    expect(newBinding(sample('mqtt')).id).toMatch(/^[0-9a-f]{32}$/);
    vi.unstubAllGlobals();
  });

  it('drops the settings the new role lacks and keeps the values both have', () => {
    const client = {
      ...newBinding(sample('mqtt')),
      role: 'client',
      settings: { host: 'b', port: '1884', password: 'pw' },
    };
    expect(inRole(client, sample('mqtt'), 'broker')).toMatchObject({
      role: 'broker',
      settings: { port: '1884' },
    });
  });

  it('gives the port a binding uses: its own, or the default of its role', () => {
    const binding = newBinding(sample('modbus_tcp'));
    expect(portOf(binding, SAMPLE_PROTOCOLS)).toBe('502');
    expect(portOf({ ...binding, settings: { port: '1502' } }, SAMPLE_PROTOCOLS)).toBe('1502');
    // The backend takes an empty value as unset.
    expect(portOf({ ...binding, settings: { port: '' } }, SAMPLE_PROTOCOLS)).toBe('502');
    expect(portOf(newBinding(sample('canopen')), SAMPLE_PROTOCOLS)).toBe('');
    expect(portOf(binding, [])).toBe('');
  });

  it('unsets a setting emptied', () => {
    expect(withSetting({ a: '1', b: '2' }, 'a', '')).toEqual({ b: '2' });
    expect(withSetting({ a: '1' }, 'b', '2')).toEqual({ a: '1', b: '2' });
  });

  it.each([
    ['integer', '0', 'Enter a whole number, 1 to 9.'],
    ['integer', '9', undefined],
    ['integer', '10', 'Enter a whole number, 1 to 9.'],
    ['integer', '05', 'Enter a whole number, 1 to 9.'],
    ['integer', '1.5', 'Enter a whole number, 1 to 9.'],
    ['integer', '', undefined],
    ['float', '1.5', undefined],
    ['float', '5e0', undefined],
    ['float', 'fast', 'Enter a number, 1 to 9.'],
  ])('checks %s "%s"', (kind, value, want) => {
    expect(settingError(create(FieldSpecSchema, { key: 'x', kind, min: 1, max: 9 }), value)).toBe(want);
  });

  it('checks a lower bound alone, no bound and a pattern', () => {
    expect(settingError(create(FieldSpecSchema, { kind: 'float', min: 0.001 }), '0')).toBe(
      'Enter a number, at least 0.001.',
    );
    expect(settingError(create(FieldSpecSchema, { kind: 'float' }), 'x')).toBe('Enter a number.');
    const appid = create(FieldSpecSchema, {
      label: 'APPID',
      kind: 'string',
      pattern: '^0x',
      default: '0x1000',
    });
    expect(settingError(appid, '12')).toBe('Check the format, as in 0x1000.');
    expect(settingError(appid, '0x2')).toBeUndefined();
    const path = create(FieldSpecSchema, { label: 'Path', kind: 'string', pattern: '^/' });
    expect(settingError(path, 'x')).toBe('Check the format of Path.');
  });

  it('keys each error by its binding and setting', () => {
    const wrong = { ...newBinding(sample('modbus_tcp')), settings: { port: '0' } };
    expect(protocolErrors([newBinding(sample('mqtt')), wrong], SAMPLE_PROTOCOLS)).toEqual({
      'protocol.1.port': 'Enter a whole number, 1 to 65535.',
    });
  });
});
