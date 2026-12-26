import { describe, expect, it } from 'vitest';
import config from '../../../../config.toml?raw';
import { EVERYDAY, LABELS, REFERENCE, SETTINGS } from './catalogue';
import { readReference } from './reference';

/** The keys config.toml sets, each with its value as written. */
function shipped(toml: string): Map<string, string> {
  const keys = new Map<string, string>();
  let table = '';
  for (const line of toml.split('\n')) {
    table = /^\[(.+)\]/.exec(line)?.[1] ?? table;
    const [, key, value] = /^(\w+)\s*=\s*(.+?)\s*(?:#[^"\]]*)?$/.exec(line) ?? [];
    if (key && value) keys.set(`${table}.${key}`, value);
  }
  return keys;
}

describe('readReference', () => {
  it('reads each key with its default and its description as plain text', () => {
    const page = [
      '## Where the file is',
      '| Key | Default | Description |',
      '| :--- | :--- | :--- |',
      '| `not` | `1` | A table outside a section. |',
      '## `[api]`',
      'Some words.',
      '| Key | Default | Description |',
      '| :--- | :--- | :--- |',
      '| `address` | `"127.0.0.1:80"` | Listen on `host:port` (see [Hosts](#hosts)), `a\\|b`. |',
      '| `origins` | `["x", "y"]` | Origins. |',
      '| `name`, `email` | the ones of the App | Author. |',
      '| `size` | `10` | Bytes. |',
    ].join('\n');
    expect(readReference(page)).toEqual([
      { key: 'api.address', default: '127.0.0.1:80', description: 'Listen on host:port, a|b.' },
      { key: 'api.origins', default: ['x', 'y'], description: 'Origins.' },
      { key: 'api.name', default: undefined, description: 'Author.' },
      { key: 'api.email', default: undefined, description: 'Author.' },
      { key: 'api.size', default: '10', description: 'Bytes.' },
    ]);
  });

  it('gives the keys of a table with many names to each of them', () => {
    const page = [
      '### `[images.<image>]`',
      '| Key | Description |',
      '| :--- | :--- |',
      '| `image` | The reference. |',
      '| `args` | A table. |',
      '| Table | `image` | Runs |',
      '| :--- | :--- | :--- |',
      '| `runner` | `"a:1"` | controllers |',
      '| `qemu` | `"b:1"` | machines |',
      '| Table | Arguments |',
      '| :--- | :--- |',
      '| `runner` | `UV` |',
    ].join('\n');
    expect(readReference(page)).toEqual([
      { key: 'images.runner.image', default: 'a:1', description: 'The reference.' },
      { key: 'images.qemu.image', default: 'b:1', description: 'The reference.' },
    ]);
  });
});

describe('the configuration reference', () => {
  it('documents every key of config.toml with its default, and no other', () => {
    const keys = shipped(config);
    // The host's own maps have no default: config.toml only names them.
    const maps = ['hardware.devices', 'hardware.ports'];
    expect(REFERENCE.map((r) => r.key).sort()).toEqual([...keys.keys(), ...maps].sort());
    const inWords = REFERENCE.filter((r) => r.default === undefined).map((r) => r.key);
    expect(inWords.sort()).toEqual(['github.client_id', ...maps]);
    for (const { key, default: value } of REFERENCE) {
      const set = keys.get(key) ?? '';
      if (value !== undefined) expect(value, key).toEqual(/^["[]/.test(set) ? JSON.parse(set) : set);
    }
  });
});

describe('SETTINGS', () => {
  const setting = (key: string) => SETTINGS.find((s) => s.key === key);

  it('takes the control from the default and the name from the key', () => {
    expect(setting('deployment.pull_always')).toMatchObject({
      kind: 'switch',
      label: 'Always pull registry images',
    });
    expect(setting('deployment.vm_snapshot_timeout')).toMatchObject({
      kind: 'duration',
      label: 'VM snapshot timeout',
      advanced: true,
    });
    expect(setting('management.import_max_bytes')).toMatchObject({ kind: 'bytes', label: 'Import max size' });
    expect(setting('api.allowed_origins')?.kind).toBe('list');
    expect(setting('logging.level')?.options).toContain('trace');
    expect(setting('api.address')?.advanced).toBeUndefined();
    expect(setting('hardware.ports')).toBeUndefined();
  });

  it('names no key that config.toml lacks', () => {
    const lost = [...EVERYDAY, ...Object.keys(LABELS)].filter((k) => !setting(k.replace('*', 'runner')));
    expect(lost).toEqual([]);
  });
});
