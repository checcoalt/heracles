import { CATEGORIES, categoryLabel } from '../../components';
import { EMPTY_IMAGE, EMPTY_VM } from './defaults';
import type { CustomNodeType, ImageSource, ImageSpec, Runtime, VmSpec } from './types';
import { isCidr, isIpv4 } from '../../format/ip';
import { kernelArgsError } from './vmTraits';

/**
 * The editor's working copy of a type. It holds both an image and a vm part, so nothing typed
 * is lost while the form is open; only the part of its runtime is saved.
 */
export interface Draft {
  id: string;
  name: string;
  description: string;
  icon: string;
  category: string;
  runtime: Runtime;
  url: string;
  resolver: string;
  image: ImageSpec;
  vm: VmSpec;
}

/** The editor tabs, by runtime, in display order. */
export const IMAGE_TABS = [
  'general',
  'image',
  'network',
  'storage',
  'resources',
  'security',
  'execution',
] as const;
export const VM_TABS = ['general', 'guest', 'resources', 'readiness', 'network'] as const;
export type TabId = (typeof IMAGE_TABS)[number] | (typeof VM_TABS)[number];

/** The tab's label: "general" gives "General". */
export function tabLabel(tab: TabId): string {
  return tab.charAt(0).toUpperCase() + tab.slice(1);
}

/** The tabs of a runtime. */
export function tabsOf(runtime: Runtime): readonly TabId[] {
  return runtime === 'image' ? IMAGE_TABS : VM_TABS;
}

/** The functions a type can have, none (empty) last, and `current` when it is not one of them. */
export function functionOptions(current = ''): { value: string; label: string }[] {
  return [...new Set([...CATEGORIES, '', current])].map((c) => ({ value: c, label: categoryLabel(c) }));
}

/** A blank draft for a new type of `runtime`. */
export function newDraft(runtime: Runtime): Draft {
  return {
    id: '',
    name: '',
    description: '',
    icon: runtime === 'image' ? 'Box' : 'Monitor',
    category: '',
    runtime,
    url: '',
    resolver: '',
    image: EMPTY_IMAGE,
    vm: EMPTY_VM,
  };
}

/** The draft of a stored type. */
export function toDraft(t: CustomNodeType): Draft {
  return {
    id: t.id,
    name: t.name,
    description: t.description,
    icon: t.icon,
    category: t.category,
    runtime: t.runtime,
    url: t.url,
    resolver: t.resolver,
    image: t.image ?? EMPTY_IMAGE,
    vm: t.vm ?? EMPTY_VM,
  };
}

/** Where the image of a node can come from, by its runtime; any other takes every source. */
const SOURCES: Readonly<Record<string, readonly ImageSource[]>> = {
  plant: ['packages'],
  controller: ['packages'],
  openplc: [],
  network: [],
  proxy: [],
  dns: [],
  hardware: [],
  bus: [],
};

/** The sources the image of a node can have: packages alone, or none, where Heracles brings the image. */
export function imageSources(wireRuntime: string): readonly ImageSource[] {
  return SOURCES[wireRuntime] ?? ['ref', 'dockerfile', 'packages'];
}

const clean = (list: readonly string[]) => list.map((s) => s.trim()).filter((s) => s !== '');

/** The container part as it is saved: entries trimmed, empty rows left out. */
export function trimImage(i: ImageSpec): ImageSpec {
  return {
    ...i,
    ref: i.source === 'ref' ? i.ref.trim() : '',
    dockerfile: i.source === 'dockerfile' ? i.dockerfile : '',
    base: i.source === 'packages' ? i.base.trim() : '',
    apt: i.source === 'packages' ? clean(i.apt) : [],
    pip: i.source === 'packages' ? clean(i.pip) : [],
    ports: clean(i.ports),
    binds: clean(i.binds),
    allow: i.egress === 'allowlist' && !i.actor ? clean(i.allow) : [],
    egress: i.actor ? 'none' : i.egress,
    capAdd: clean(i.capAdd).map((c) => c.toUpperCase()),
    cpu: i.cpu.trim(),
    cpuset: i.cpuset.trim(),
    user: i.user.trim(),
    cmd: clean(i.cmd),
    env: clean(i.env),
  };
}

/** The virtual machine part as it is saved. */
export function trimVm(v: VmSpec): VmSpec {
  const kernel = v.boot === 'kernel';
  // A kernel boot has no disk bus, and setting one is refused: it keeps the default.
  return {
    ...v,
    kernelArgs: kernel ? v.kernelArgs.trim() : '',
    diskBus: kernel ? 'virtio' : v.diskBus,
    cpuModel: v.cpuModel.trim(),
  };
}

/** The type a draft saves as: only its runtime's part, entries trimmed, empty rows left out. */
export function fromDraft(d: Draft, base: Pick<CustomNodeType, 'revision'>): CustomNodeType {
  const common = {
    id: d.id.trim(),
    name: d.name.trim(),
    description: d.description.trim(),
    icon: d.icon,
    category: d.category,
    runtime: d.runtime,
    url: d.url.trim(),
    resolver: d.resolver.trim(),
    revision: base.revision,
  };
  return d.runtime === 'vm' ? { ...common, vm: trimVm(d.vm) } : { ...common, image: trimImage(d.image) };
}

/** The id a name suggests: "Siemens HMI panel" gives "siemens_hmi_panel". */
export function idFromName(name: string): string {
  const id = name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '_')
    .replace(/^[^a-z]+/, '')
    .replace(/_+$/, '');
  return id.slice(0, 63).replace(/_+$/, '');
}

// The backend's rule for the id of a type.
const TYPE_ID = /^[a-z][a-z0-9_-]{0,62}$/;

/** Why `id` cannot name a new type, or undefined when it can. */
export function typeIdError(id: string, taken: ReadonlySet<string>): string | undefined {
  if (!id) return 'Enter an id.';
  if (!TYPE_ID.test(id))
    return 'Start with a lowercase letter; then use lowercase letters, digits, _ and -, at most 63 in all.';
  if (taken.has(id)) return `A type with this id already exists. Pick another, such as ${id}_copy.`;
  return undefined;
}

const CPUSET_RE = /^\d+(-\d+)?(,\d+(-\d+)?)*$/;

/** Whether `s` is a whole port number in 1-65535. */
export function isPort(s: string | undefined): boolean {
  if (s === undefined || !/^\d+$/.test(s)) return false;
  const n = Number(s);
  return n >= 1 && n <= 65535;
}

/** Why `spec` is not "hostPort:containerPort[/tcp|udp]", or undefined when it is. */
export function portError(spec: string): string | undefined {
  const [main = '', proto, extra] = spec.trim().split('/');
  if (extra !== undefined || (proto !== undefined && proto !== 'tcp' && proto !== 'udp'))
    return 'Use tcp or udp after the slash, as in 8080:80/tcp.';
  const parts = main.split(':');
  if (parts.length !== 2 || !isPort(parts[0]) || !isPort(parts[1]))
    return 'Write the host port, a colon, then the container port, as in 8080:80/tcp.';
  return undefined;
}

/** Why `bind` is not "path:containerPath[:mode]", or undefined when it is. */
export function bindError(bind: string): string | undefined {
  const [path = '', target = '', ...rest] = bind.trim().split(':');
  if (path === '') return 'Choose a file, or write the path of a folder.';
  if (rest.length > 1 || !['', 'ro', 'copy', 'rw'].includes(rest.join('')))
    return 'A path cannot hold a colon.';
  // Absolute, not the root, and naming a file when a file goes there
  const whole = target.startsWith('/') && target !== '/' && !target.split('/').includes('..');
  if (!whole || (target.endsWith('/') && !path.startsWith('/')))
    return 'Write the whole path in the container, as in /etc/app.conf.';
  return undefined;
}

/** Why `target` is not a resolver (an IPv4 address or a node name), or undefined when it is. */
export function resolverError(target: string): string | undefined {
  const t = target.trim();
  // A name holds none of these; numbers and dots alone are a mistyped address.
  if (isIpv4(t) || !/[\s,:]|^[\d.]+$/.test(t)) return undefined;
  return 'Use an IPv4 address, such as 1.1.1.1, or the name of a dns node.';
}

// The backend's rules for a host name, and for the user and group a container runs as.
const HOSTNAME = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$/i;
const USER = /^[\w.-]+(:[\w.-]+)?$/;

/** Why `entry` is not a host name, an IPv4 address or a subnet, then a port, or undefined when it is. */
export function destinationError(entry: string): string | undefined {
  const [host = '', port, ...rest] = entry.trim().split(':');
  // Numbers and dots alone are a mistyped address.
  const named = HOSTNAME.test(host) && !/^[\d.]+$/.test(host);
  if (rest.length === 0 && isPort(port) && (named || isIpv4(host) || isCidr(host))) return undefined;
  return 'Write a host or an IPv4 subnet, a colon, then a port.';
}

/** What the checks need beyond the draft. */
export interface CheckContext {
  /** The draft creates a type: its id is checked. */
  isNew: boolean;
  /** The ids already in the library. */
  taken: ReadonlySet<string>;
}

/** Every problem of the draft, keyed by field: "name", "image.ports.1", "vm.disk". */
export function checkDraft(d: Draft, ctx: CheckContext): Record<string, string> {
  const e: Record<string, string> = {};
  const each = (key: string, list: readonly string[], check: (v: string) => string | undefined) => {
    list.forEach((v, i) => {
      const msg = v.trim() === '' ? 'Fill this in, or remove it.' : check(v);
      if (msg) e[`${key}.${String(i)}`] = msg;
    });
  };
  if (!d.name.trim()) e.name = 'Enter a name.';
  if (ctx.isNew) {
    const id = typeIdError(d.id, ctx.taken);
    if (id) e.id = id;
  }
  if (d.url.trim() && !/^https?:\/\/\S+$/.test(d.url.trim()))
    e.url = 'Start the address with http:// or https://.';
  const r = resolverError(d.resolver);
  if (r) e.resolver = r;
  if (d.runtime === 'vm') {
    if (!d.vm.disk)
      e['vm.disk'] =
        d.vm.boot === 'kernel' ? 'Choose the kernel file.' : 'Choose the disk the guest boots from.';
    const args = d.vm.boot === 'kernel' ? kernelArgsError(d.vm.kernelArgs) : undefined;
    if (args) e['vm.kernelArgs'] = args;
    return e;
  }
  const i = d.image;
  // An image of its own: one that only adds packages to Heracles's needs nothing.
  if (imageSources(i.wireRuntime).includes('ref')) {
    if (i.source === 'ref' && !i.ref.trim()) e['image.ref'] = 'Enter an image, such as nginx:1.27.';
    if (i.source === 'dockerfile' && !i.dockerfile.trim())
      e['image.dockerfile'] = 'Write the Dockerfile, or load one from a file.';
    if (i.source === 'packages' && !i.base.trim())
      e['image.base'] = 'Enter the image to add them to, such as debian:12-slim.';
    if (i.source === 'packages' && i.apt.length + i.pip.length === 0)
      e['image.apt'] = 'Add at least one apt or pip package.';
  }
  if (i.source === 'packages') {
    each('image.apt', i.apt, () => undefined);
    each('image.pip', i.pip, () => undefined);
  }
  each('image.ports', i.ports, portError);
  each('image.binds', i.binds, bindError);
  if (!i.actor && i.egress === 'allowlist') {
    if (i.allow.length === 0) e['image.allow'] = 'Add at least one host:port, or choose None.';
    each('image.allow', i.allow, destinationError);
  }
  if (i.cpu.trim() && !(Number(i.cpu) > 0)) e['image.cpu'] = 'Use a number above 0, such as 0.5.';
  if (i.cpuset.trim() && !CPUSET_RE.test(i.cpuset.trim()))
    e['image.cpuset'] = 'List cores and ranges, as in 0,2-3.';
  if (i.user.trim() && !USER.test(i.user.trim()))
    e['image.user'] = 'Write a name or a number, as in root or uid:gid.';
  each('image.env', i.env, (v) => (v.trim().indexOf('=') > 0 ? undefined : 'Write KEY=value.'));
  each('image.cmd', i.cmd, () => undefined);
  return e;
}

/** The tab a field key belongs to. */
export function tabOf(key: string, runtime: Runtime): TabId {
  const [part = '', field = ''] = key.split('.');
  if (['name', 'id', 'icon', 'category', 'description'].includes(part)) return 'general';
  if (part === 'url' || part === 'resolver') return 'network';
  if (part === 'vm') {
    if (field === 'cpu' || field === 'memoryMib') return 'resources';
    return field === 'readyPort' ? 'readiness' : 'guest';
  }
  if (runtime === 'vm') return 'general';
  const byField: Record<string, TabId> = {
    source: 'image',
    ref: 'image',
    dockerfile: 'image',
    base: 'image',
    apt: 'image',
    pip: 'image',
    ports: 'network',
    actor: 'network',
    egress: 'network',
    allow: 'network',
    binds: 'storage',
    cpu: 'resources',
    memoryMib: 'resources',
    cpuset: 'resources',
    readonlyRootfs: 'security',
    capAdd: 'security',
    user: 'security',
    pidsLimit: 'security',
    cmd: 'execution',
    env: 'execution',
  };
  return byField[field] ?? 'general';
}

/** The fields of two drafts that differ, as keys such as "name" or "image.ports". */
export function changedFields(a: Draft, b: Draft): string[] {
  const out: string[] = [];
  const same = (x: unknown, y: unknown) => JSON.stringify(x) === JSON.stringify(y);
  for (const k of ['id', 'name', 'description', 'icon', 'category', 'url', 'resolver'] as const)
    if (a[k] !== b[k]) out.push(k);
  const part = a.runtime === 'vm' ? 'vm' : 'image';
  const pa = a[part] as unknown as Record<string, unknown>;
  const pb = b[part] as unknown as Record<string, unknown>;
  for (const k of Object.keys(pa)) if (!same(pa[k], pb[k])) out.push(`${part}.${k}`);
  return out;
}
