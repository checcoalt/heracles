import markdown from '../../../../docs/config-reference.md?raw';
import { MAP_KEYS } from './drafts';
import { readReference, type ReferenceRow } from './reference';
import type { SettingDef, SettingKind } from './types';

/** The keys of config.toml, from the reference page of the documentation. */
export const REFERENCE: readonly ReferenceRow[] = readReference(markdown);

/** The settings shown at once; every other one is a tuning key, under Advanced. */
export const EVERYDAY: ReadonlySet<string> = new Set([
  'paths.scenarios_dir',
  'paths.custom_node_types_dir',
  'paths.vm_dir',
  'api.address',
  'api.allowed_origins',
  'deployment.images.*.image',
  'deployment.stop_timeout',
  'deployment.readiness_timeout',
  'deployment.default_pids_limit',
  'deployment.bind_mount_allowlist',
  'deployment.published_port_address',
  'deployment.pull_always',
  'wireless.work_dir',
  'signal.max_connections',
  'ethernet.netem_limit',
  'management.import_max_bytes',
  'management.vm_image_max_bytes',
  'management.upload_dir',
  'vcs.local_repository_roots',
  'vcs.author_name',
  'vcs.author_email',
  'github.enabled',
  'github.client_id',
  'github.app_slug',
  'github.use_environment_proxy',
  'diagnostics.min_free_bytes',
  'host_usage.sample_window',
  'hardware.image',
  'hardware.idle_cmd',
  'hardware.handshake_timeout',
  'logging.level',
  'logging.format',
  'logging.color',
  'observer.min_free_bytes',
  'observer.model_proxy.enabled',
  'observer.model_proxy.listen',
  'observer.model_proxy.allowed_paths',
  'observer.model_proxy.failover_errors',
]);

/** The names that say more than their key does. */
export const LABELS: Readonly<Record<string, string>> = {
  'paths.vm_dir': 'VM images directory',
  'api.address': 'Listen address',
  'api.node_socket_timeout': 'Shell and display timeout',
  'deployment.images.*.context': 'Build context',
  'deployment.default_pids_limit': 'Default process limit',
  'deployment.pull_always': 'Always pull registry images',
  'management.node_code_max_bytes': 'Max node code size',
  'vcs.author_name': 'Commit author name',
  'vcs.author_email': 'Commit author email',
  'github.enabled': 'GitHub sign-in on',
  'github.client_id': 'GitHub App client ID',
  'github.app_slug': 'GitHub App slug',
  'diagnostics.min_free_bytes': 'Minimum free disk space',
  'host_usage.sample_window': 'CPU sample window',
  'hardware.image': 'Envelope image',
  'hardware.idle_cmd': 'Envelope command',
  'logging.color': 'Colored output',
  'observer.min_free_bytes': 'Free space kept while recording',
  'observer.space_check_interval': 'Free space check interval',
  'observer.model_proxy.enabled': 'Model proxy on',
  'observer.model_proxy.listen': 'Listen address',
};

/** The words of a key that are written their own way. */
const WORDS: Readonly<Record<string, string>> = {
  bytes: 'size',
  cpu: 'CPU',
  dns: 'DNS',
  io: 'I/O',
  opcua: 'OPC UA',
  openplc: 'OpenPLC',
  ttl: 'TTL',
  tx: 'TX',
  vm: 'VM',
};

/** The closed sets of values. */
const OPTIONS: Readonly<Record<string, readonly string[]>> = {
  'logging.level': ['trace', 'debug', 'info', 'warn', 'error'],
  'logging.format': ['text', 'json'],
};

/** A key as the lists above name it: the images share their settings. */
const shared = (key: string) => key.replace(/^deployment\.images\.[^.]+/, 'deployment.images.*');

/** A key's name: its own, or the last part of the key in words. */
function labelOf(key: string): string {
  const own = LABELS[shared(key)];
  if (own) return own;
  const words = (key.split('.').at(-1) ?? '').split('_').map((w) => WORDS[w] ?? w);
  const text = words.join(' ');
  return text.charAt(0).toUpperCase() + text.slice(1);
}

/** The control a value gets, from its default. */
function kindOf({ key, default: value }: ReferenceRow): SettingKind {
  if (OPTIONS[key]) return 'select';
  if (Array.isArray(value)) return 'list';
  const text = String(value);
  if (text === 'true' || text === 'false') return 'switch';
  if (/^\d+$/.test(text)) return key.endsWith('_bytes') ? 'bytes' : 'number';
  return /^\d+(ms|s|m|h)$/.test(text) ? 'duration' : 'text';
}

/** Every backend setting the page edits as a field, in the reference's order. */
export const SETTINGS: readonly SettingDef[] = REFERENCE.filter(
  (r) => !(MAP_KEYS as readonly string[]).includes(r.key),
).map((r) => {
  const options = OPTIONS[r.key];
  return {
    key: r.key,
    label: labelOf(r.key),
    description: r.description,
    kind: kindOf(r),
    ...(options && { options }),
    ...(!EVERYDAY.has(shared(r.key)) && { advanced: true }),
  };
});
