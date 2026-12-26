import { create } from '@bufbuild/protobuf';
import { EMPTY_IMAGE, EMPTY_VM } from './defaults';
import type { CustomNodeType, NodeTypeLibrary, VmSpec } from './types';
import type { VmImageChoice } from './vmImageChoices';
import { ApiError } from '../../api/errors';
import { NodeTypeSchema, type NodeType } from '../../api/generated/heracles/v1/topology_pb';
import { typeFromWire } from '../../api/nodeTypes';
import { pretend } from '../../api/pretend';

/** A sample virtual machine type, its launch traits in `extra`. */
function vm(
  id: string,
  name: string,
  category: string,
  icon: string,
  disk: string,
  extra: Partial<VmSpec> = {},
): CustomNodeType {
  return {
    id,
    name,
    description: '',
    icon,
    category,
    runtime: 'vm',
    url: '',
    resolver: '',
    vm: { ...EMPTY_VM, disk, ...extra },
    revision: '1',
  };
}

const SSH_DOCKERFILE = `FROM debian:12-slim
RUN apt-get update && apt-get install -y --no-install-recommends openssh-server \\
 && rm -rf /var/lib/apt/lists/*
RUN useradd -m -s /bin/bash admin && echo 'admin:admin' | chpasswd
EXPOSE 22
CMD ["/usr/sbin/sshd", "-D", "-e"]
`;

/** The prototype's library: three container images and seven virtual machines. */
export const SAMPLE_NODE_TYPES: readonly CustomNodeType[] = [
  {
    id: 'dvwa',
    name: 'DVWA (Damn Vulnerable Web App)',
    description: 'A PHP web application with known vulnerabilities, for web attack exercises.',
    icon: 'Bug',
    category: 'endpoints',
    runtime: 'image',
    url: 'http://localhost:8080',
    resolver: '',
    image: { ...EMPTY_IMAGE, ref: 'vulnerables/web-dvwa:latest', ports: ['8080:80/tcp'] },
    revision: '3',
  },
  {
    id: 'engineering-workstation',
    name: 'Engineering Workstation',
    description: 'Debian with the PLC programming tools an engineer uses to reach the controllers.',
    icon: 'si:debian',
    category: 'endpoints',
    runtime: 'image',
    url: '',
    resolver: '',
    image: {
      ...EMPTY_IMAGE,
      source: 'dockerfile',
      dockerfile: 'FROM debian:12-slim\nRUN apt-get update && apt-get install -y python3 nmap\n',
    },
    revision: '7',
  },
  vm('mikrotik_chr', 'MikroTik CHR', 'network', 'si:mikrotik', 'mikrotik-chr.qcow2', {
    cpu: 1,
    memoryMib: 256,
  }),
  {
    ...vm('opnsense', 'OPNsense firewall', 'network', 'si:opnsense', 'opnsense.qcow2'),
  },
  vm('pfsense', 'pfSense firewall', 'network', 'si:pfsense', 'pfsense.qcow2', { diskBus: 'sata' }),
  {
    ...vm('rtems', 'RTEMS RTOS PLC', 'control', 'Cpu', 'rtems.exe', {
      boot: 'kernel',
      arch: 'i386',
      accel: 'emulated',
      kernelArgs: '--console=/dev/com1',
      cpu: 1,
      memoryMib: 128,
      firmware: 'bios',
      readyPort: 502,
    }),
  },
  {
    ...vm('vyos', 'VyOS router', 'network', 'Router', 'vyos.qcow2', { memoryMib: 1024 }),
  },
  {
    id: 'weak-ssh-host',
    name: 'Weak-Credential SSH Host',
    description: 'An SSH server with a default password, the target of brute force exercises.',
    icon: 'SquareTerminal',
    category: 'endpoints',
    runtime: 'image',
    url: '',
    resolver: '',
    image: {
      ...EMPTY_IMAGE,
      source: 'dockerfile',
      dockerfile: SSH_DOCKERFILE,
      ports: ['2222:22/tcp'],
      capAdd: ['NET_BIND_SERVICE'],
      memoryMib: 256,
    },
    revision: '4',
  },
  {
    ...vm('windows', 'Windows workstation', 'endpoints', 'Monitor', 'windows.qcow2', {
      diskBus: 'sata',
      display: 'graphical',
      cpu: 4,
      memoryMib: 4096,
      readyPort: 3389,
    }),
  },
  vm('zephyr', 'Zephyr RTOS PLC', 'control', 'Cpu', 'zephyr.elf', {
    boot: 'kernel',
    arch: 'i386',
    accel: 'emulated',
    cpu: 1,
    memoryMib: 64,
    firmware: 'bios',
    readyPort: 502,
  }),
];

/** A package-list image type, which this page shows read-only. */
export const SAMPLE_PACKAGES_TYPE: CustomNodeType = {
  id: 'snort_sensor',
  name: 'Snort sensor',
  description: 'An IDS sensor built from a package list.',
  icon: 'Shield',
  category: 'defense',
  runtime: 'image',
  url: '',
  resolver: '',
  image: {
    ...EMPTY_IMAGE,
    source: 'packages',
    packages: { base: 'debian:12-slim', list: ['snort', 'tcpdump', 'iproute2'] },
  },
  revision: '1',
};

/** The disks in VM images, for the Disk combobox. */
export const SAMPLE_DISKS: readonly { name: string; size: string }[] = [
  { name: 'mikrotik-chr.qcow2', size: '128 MiB' },
  { name: 'opnsense.qcow2', size: '3.1 GiB' },
  { name: 'pfsense.qcow2', size: '2.4 GiB' },
  { name: 'rtems.exe', size: '2.2 MiB' },
  { name: 'vyos.qcow2', size: '1.2 GiB' },
  { name: 'win10-hmi.qcow2', size: '20.4 GiB' },
  { name: 'windows.qcow2', size: '18.9 GiB' },
  { name: 'zephyr.elf', size: '1.1 MiB' },
];

/** The USB images in VM images. */
export const SAMPLE_USB_IMAGES: readonly string[] = ['license-dongle.img', 'tia-portal-install.img'];

/** The sample library as the VM pickers read it, for stories and tests. */
const VM_CHOICES: readonly VmImageChoice[] = [
  ...SAMPLE_DISKS.map((d) => ({
    name: d.name,
    sizeBytes: parseSize(d.size),
    usableAs: /\.(elf|exe)$/.test(d.name) ? (['kernel'] as const) : (['disk'] as const),
  })),
  ...SAMPLE_USB_IMAGES.map((name) => ({ name, sizeBytes: 64 * 1024 ** 2, usableAs: ['usb'] as const })),
];

/** Reads the sample VM images library, for the pickers. */
export const sampleVmChoices = () => Promise.resolve(VM_CHOICES);

/** "3.1 GiB" in bytes. */
function parseSize(s: string): number {
  const [n = '0', unit = 'B'] = s.split(' ');
  const scale: Record<string, number> = { B: 1, KiB: 1024, MiB: 1024 ** 2, GiB: 1024 ** 3 };
  return Math.round(Number(n) * (scale[unit] ?? 1));
}

/** A library of `types` beside a few built-in ones. */
export function sampleLibrary(types: readonly CustomNodeType[] = SAMPLE_NODE_TYPES): NodeTypeLibrary {
  return { types, builtIn: new Set(['kali', 'openplc']) };
}

/**
 * An in-memory library for stories, tests and demos: it keeps what is saved and bumps the revision,
 * as the backend would. The text of a file is a stand-in of its own.
 */
export function sampleNodeTypeBackend(initial: readonly CustomNodeType[] = SAMPLE_NODE_TYPES) {
  let types = [...initial];
  const keep = (t: CustomNodeType) => {
    const saved = { ...t, revision: String(Number(t.revision) + 1) };
    types = [...types.filter((x) => x.id !== t.id), saved];
    return saved;
  };
  /** Refuses a type that is not at the revision it was read at, as the backend would. */
  const current = (t: Pick<CustomNodeType, 'id' | 'revision'>) => {
    if (types.some((x) => x.id === t.id && x.revision !== t.revision))
      throw new ApiError('The node type changed.', 'conflict');
  };
  return {
    load: async () => {
      await pretend(200);
      return sampleLibrary(types);
    },
    create: async (t: CustomNodeType) => {
      await pretend();
      return keep({ ...t, revision: '0' });
    },
    update: async (t: CustomNodeType) => {
      await pretend();
      current(t);
      return keep(t);
    },
    remove: async (t: Pick<CustomNodeType, 'id' | 'revision'>) => {
      await pretend();
      current(t);
      types = types.filter((x) => x.id !== t.id);
    },
    adopt: (t: Pick<NodeType, 'id' | 'node'>) =>
      Promise.resolve(keep({ ...typeFromWire(create(NodeTypeSchema, t)), revision: '0' })),
    file: (id: string) => {
      const t = types.find((x) => x.id === id);
      const yaml = `runtime: ${t?.runtime ?? ''}\nui:\n  label: ${JSON.stringify(t?.name)}\n`;
      return Promise.resolve({ yaml, path: `~/.heracles/nodes/custom/${id}.yaml` });
    },
  };
}
