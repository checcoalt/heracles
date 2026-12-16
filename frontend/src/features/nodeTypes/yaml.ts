import type { CustomNodeType } from './types';
import { storedTraits } from './vmTraits';

/** A YAML scalar: plain when safe, otherwise double-quoted. */
function scalar(v: string | number | boolean): string {
  if (typeof v !== 'string') return String(v);
  return /^[A-Za-z0-9_./-][A-Za-z0-9_./: -]*$/.test(v) &&
    !v.includes(': ') &&
    !/^(true|false|null|\d)/.test(v)
    ? v
    : JSON.stringify(v);
}

/** The lines of `key: value`, a list or a block; empty values are left out. */
function field(key: string, v: unknown, pad: string): string[] {
  if (v === '' || v === null || v === undefined || v === false) return [];
  if (Array.isArray(v)) {
    if (v.length === 0) return [];
    return [`${pad}${key}:`, ...v.map((x) => `${pad}  - ${scalar(x as string)}`)];
  }
  if (typeof v === 'string' && v.includes('\n'))
    return [
      `${pad}${key}: |`,
      ...v
        .replace(/\n$/, '')
        .split('\n')
        .map((l) => `${pad}  ${l}`),
    ];
  return [`${pad}${key}: ${scalar(v as string)}`];
}

/**
 * The type as its library file, for the read-only preview. It follows the stored layout; the
 * backend writes the real file.
 */
export function toYaml(t: CustomNodeType): string {
  const out = [
    ...field('name', t.id, ''),
    ...field('runtime', t.runtime, ''),
    ...field('category', t.category, ''),
  ];
  out.push(
    'ui:',
    ...field('label', t.name, '  '),
    ...field('icon', t.icon, '  '),
    ...field('description', t.description, '  '),
  );
  if (t.vm) {
    const v = t.vm;
    out.push(
      'vm:',
      ...field('disk', v.disk, '  '),
      ...storedTraits(v).flatMap(([k, val]) => field(k, val, '  ')),
      ...field('firmware', v.firmware, '  '),
    );
    out.push(
      ...field('cpu', v.cpu, '  '),
      ...field('memory_mib', v.memoryMib, '  '),
      ...field('nic', v.nic, '  '),
    );
    out.push(...field('ready_port', v.readyPort, '  '), ...field('usb_image', v.usbImage, '  '));
  }
  if (t.image) {
    const i = t.image;
    out.push('image:');
    if (i.source === 'ref') out.push(...field('ref', i.ref, '  '));
    if (i.source === 'dockerfile') out.push(...field('dockerfile', i.dockerfile, '  '));
    if (i.source === 'packages' && i.packages)
      out.push(
        '  packages:',
        ...field('base', i.packages.base, '    '),
        ...field('list', i.packages.list, '    '),
      );
    out.push(...field('published_ports', i.ports, ''), ...field('binds', i.mounts, ''));
    out.push(...field('actor', i.actor, ''));
    if (i.egress !== 'none')
      out.push('egress:', ...field('mode', i.egress, '  '), ...field('allow', i.allow, '  '));
    if (i.cpu || i.memoryMib !== null || i.cpuset)
      out.push(
        'resources:',
        ...field('cpu', i.cpu, '  '),
        ...field('memory_mib', i.memoryMib, '  '),
        ...field('cpuset', i.cpuset, '  '),
      );
    if (i.readonlyRootfs || i.capAdd.length > 0 || i.user || i.pidsLimit !== null)
      out.push(
        'container_security:',
        ...field('readonly_rootfs', i.readonlyRootfs, '  '),
        ...field('cap_add', i.capAdd, '  '),
        ...field('user', i.user, '  '),
        ...field('pids_limit', i.pidsLimit, '  '),
      );
    out.push(...field('cmd', i.cmd, ''), ...field('env', i.env, ''));
  }
  out.push(...field('url', t.url, ''), ...field('resolver', t.resolver, ''));
  return `${out.join('\n')}\n`;
}
