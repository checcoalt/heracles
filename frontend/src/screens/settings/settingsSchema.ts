// Generated from docs/config-reference.md and config.toml by a one-off script; edit by hand from now on.
import type { SettingDef } from './types';

/** The settings of one table of deployment.images, whose image `description` says what runs it. */
function imageSettings(image: string, description: string): SettingDef[] {
  const table = `deployment.images.${image}`;
  return [
    { key: `${table}.image`, label: 'Image', description, kind: 'text' },
    {
      key: `${table}.context`,
      label: 'Build context',
      description: 'Directory the image is built from when the daemon lacks it. Required.',
      kind: 'text',
      advanced: true,
    },
    {
      key: `${table}.dockerfile`,
      label: 'Dockerfile',
      description:
        "Dockerfile of the image, a path inside its build context. Empty uses the context's own Dockerfile.",
      kind: 'text',
      advanced: true,
    },
  ];
}

/** Every backend setting the page edits, in the reference's order. */
export const SETTINGS: readonly SettingDef[] = [
  {
    key: 'paths.scenarios_dir',
    label: 'Scenarios dir',
    description:
      'Root of every scenario (<id>/{src,dist,var}). Created at the next start when its parent directory exists. Heracles does not start without it. In Docker, a directory inside the data directory.',
    kind: 'text',
  },
  {
    key: 'paths.node_types_dir',
    label: 'Node types dir',
    description: 'Read-only catalog of built-in node types.',
    kind: 'text',
    advanced: true,
  },
  {
    key: 'paths.custom_node_types_dir',
    label: 'Custom node types dir',
    description: 'Writable directory of user-authored node types (<id>.yaml), listed with the built-in ones.',
    kind: 'text',
  },
  {
    key: 'paths.protocol_types_dir',
    label: 'Protocol types dir',
    description: "Flat library of protocol descriptors a node's protocol binding references by id.",
    kind: 'text',
    advanced: true,
  },
  {
    key: 'paths.vm_dir',
    label: 'VM images directory',
    description:
      'Library of disk images vm nodes mount. Created at the next start when its parent directory exists; without it no vm node can start. In Docker, a directory inside the data directory.',
    kind: 'text',
  },
  {
    key: 'paths.frontend_dist_dir',
    label: 'Frontend dist dir',
    description: 'Built frontend served at /. Empty serves no site; the API and WebSockets still run.',
    kind: 'text',
    advanced: true,
  },
  {
    key: 'paths.tutorials_dir',
    label: 'Tutorials dir',
    description:
      'Read-only tutorial catalog: chapters and the scenario templates they embed. Loaded at startup.',
    kind: 'text',
    advanced: true,
  },
  {
    key: 'orchestration.teardown_timeout',
    label: 'Teardown timeout',
    description: 'Budget for tearing down every running scenario at exit.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'orchestration.evidence_timeout',
    label: 'Evidence timeout',
    description: "Budget for copying a scenario's observed files out of its containers at teardown.",
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'api.address',
    label: 'Listen address',
    description:
      'Listen address, host:port, with an IP literal or an empty host (every interface); a host name is refused. Required. The API has no authentication: binding a non-loopback address exposes it to the network.',
    kind: 'text',
  },
  {
    key: 'api.shutdown_timeout',
    label: 'Shutdown timeout',
    description: 'Grace for in-flight requests and streams at shutdown. Positive.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'api.node_socket_timeout',
    label: 'Shell and display timeout',
    description:
      "Time a node's shell or display has to open, and to take each input; one that does not is closed. Positive.",
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'api.allowed_origins',
    label: 'Allowed origins',
    description:
      'Exact browser origins the server accepts besides its own address, such as a name of this host. A page of an allowed origin can do everything Heracles can. A request with any other Host or Origin is refused.',
    kind: 'list',
  },
  ...imageSettings('runner', 'Image of plant and controller nodes. Required.'),
  ...imageSettings('qemu', 'Image of vm nodes. Required.'),
  ...imageSettings(
    'network',
    'Image of network, proxy and dns nodes: FRR built without POSIX capabilities, and the programs their settings need. Required.',
  ),
  ...imageSettings(
    'openplc',
    'Image of openplc nodes: OpenPLC Runtime v4 with the Heracles bridge. Always built, never pulled. Required.',
  ),
  {
    key: 'deployment.openplc_compile_timeout',
    label: 'OpenPLC compile timeout',
    description: 'Budget of one OpenPLC Editor project compile. Positive.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'deployment.openplc_project_max_bytes',
    label: 'OpenPLC project max size',
    description: 'Bytes an OpenPLC Editor project archive may unpack to in the compile container. Positive.',
    kind: 'bytes',
    advanced: true,
  },
  {
    key: 'deployment.stop_timeout',
    label: 'Stop timeout',
    description: 'Grace a container gets on SIGTERM before it is killed. Positive.',
    kind: 'duration',
  },
  {
    key: 'deployment.cleanup_timeout',
    label: 'Cleanup timeout',
    description: 'Budget of each Docker call of a teardown. Must exceed stop_timeout.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'deployment.readiness_timeout',
    label: 'Readiness timeout',
    description: "Wait for a vm node's guest to become ready before the deploy fails. Positive.",
    kind: 'duration',
  },
  {
    key: 'deployment.vm_monitor_timeout',
    label: 'VM monitor timeout',
    description: 'Wait of a snapshot call for a VM that is still booting. Positive.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'deployment.vm_snapshot_timeout',
    label: 'VM snapshot timeout',
    description:
      'Budget of a whole snapshot call: saving or loading a large guest takes minutes. Must exceed vm_monitor_timeout.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'deployment.default_pids_limit',
    label: 'Default process limit',
    description: 'Process limit of a container whose node sets no pids_limit. Positive.',
    kind: 'number',
  },
  {
    key: 'deployment.bind_mount_allowlist',
    label: 'Bind mount allowlist',
    description:
      'Host path prefixes an authored bind mount may target. Empty denies every authored bind mount; the folders of Heracles are always denied. Each entry absolute and not /.',
    kind: 'list',
  },
  {
    key: 'deployment.dns_blackhole',
    label: 'DNS blackhole',
    description:
      'DNS upstream of nodes without internet egress: an IPv4 address that routes nowhere (a TEST-NET address), never loopback.',
    kind: 'text',
    advanced: true,
  },
  {
    key: 'deployment.published_port_address',
    label: 'Published port address',
    description: 'Host address published node ports bind to. An IP address.',
    kind: 'text',
  },
  {
    key: 'deployment.pull_always',
    label: 'Always pull registry images',
    description:
      'Re-pull every registry image before each build or deploy; false uses a local copy when there is one. Images Heracles builds are never pulled.',
    kind: 'switch',
  },
  {
    key: 'wireless.work_dir',
    label: 'Work dir',
    description:
      "Where the hostapd and wpa_supplicant daemons' configurations, secrets and logs are written, one subdirectory per radio. Required. Resolved into the home on first run.",
    kind: 'text',
  },
  {
    key: 'wireless.radio_rename_timeout',
    label: 'Radio rename timeout',
    description: "Wait for a moved radio's interface to appear in its new network namespace.",
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'signal.max_connections',
    label: 'Max connections',
    description: 'Connections the bus socket serves at once.',
    kind: 'number',
  },
  {
    key: 'signal.exchange_timeout',
    label: 'Exchange timeout',
    description: "Budget of one node's request and reply on the bus socket. Whole milliseconds, at least 1.",
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'signal.start_margin',
    label: 'Start margin',
    description: "Delay of the simulated nodes' common first step after the last of them is ready.",
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'signal.start_timeout',
    label: 'Start timeout',
    description:
      'Wait for the simulated nodes to be ready; past it the start goes on without the late ones. A node that has exited is not waited for.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'ethernet.netem_limit',
    label: 'Netem limit',
    description:
      "Frames a conditioned direction's netem queue may hold; a frame past it is dropped. A long delay at a high rate needs a larger queue. From 1 to 4294967295.",
    kind: 'number',
  },
  {
    key: 'management.max_file_bytes',
    label: 'Max file size',
    description: 'Size of one scenario file written, or read as text to be edited or to show its diff.',
    kind: 'bytes',
    advanced: true,
  },
  {
    key: 'management.node_code_max_bytes',
    label: 'Max node code size',
    description:
      "Size of the file a node's signals are read from (its script, FMU or OpenPLC program), and of each file read out of an OpenPLC program.",
    kind: 'bytes',
    advanced: true,
  },
  {
    key: 'management.vm_image_max_bytes',
    label: 'VM image max size',
    description: 'Size of one disk image uploaded into the vm library.',
    kind: 'bytes',
  },
  {
    key: 'management.upload_dir',
    label: 'Upload dir',
    description:
      'Where an uploaded archive is staged; a disk image is staged beside the VM library. Moved into the home on first run.',
    kind: 'text',
  },
  {
    key: 'management.max_upload_sessions',
    label: 'Max upload sessions',
    description: 'Upload sessions open at once.',
    kind: 'number',
    advanced: true,
  },
  {
    key: 'vcs.local_repository_roots',
    label: 'Local repository roots',
    description:
      'Directories a local Git repository may be imported or linked from; a path outside every root is refused. Empty disables local import and link. No blank entry. Relative entries move into the home on first run.',
    kind: 'list',
  },
  {
    key: 'vcs.author_name',
    label: 'Commit author name',
    description:
      'The name every commit carries. The commit review asks for it while it is empty. The next commit uses it, without a restart.',
    kind: 'text',
  },
  {
    key: 'vcs.author_email',
    label: 'Commit author email',
    description:
      'The email every commit carries. The commit review asks for it while it is empty. The next commit uses it, without a restart.',
    kind: 'text',
  },
  {
    key: 'vcs.transfer_max_bytes',
    label: 'Transfer max size',
    description:
      'Bytes one Git operation moves: those of the objects copied from a local repository, read from GitHub or pushed to it.',
    kind: 'bytes',
    advanced: true,
  },
  {
    key: 'vcs.transfer_max_objects',
    label: 'Transfer max objects',
    description: 'Objects copied from a local repository, or in what GitHub sends.',
    kind: 'number',
    advanced: true,
  },
  {
    key: 'vcs.subtree_max_files',
    label: 'Subtree max files',
    description: 'Files of a scenario imported, applied or committed; in an archive, its folders count too.',
    kind: 'number',
    advanced: true,
  },
  {
    key: 'vcs.subtree_max_file_bytes',
    label: 'Subtree max file size',
    description: 'Size of one file of such a scenario.',
    kind: 'bytes',
    advanced: true,
  },
  {
    key: 'vcs.subtree_max_bytes',
    label: 'Subtree max size',
    description:
      'Total size of the files of a scenario imported, applied or committed, and size of an uploaded archive.',
    kind: 'bytes',
    advanced: true,
  },
  {
    key: 'vcs.diff_max_bytes',
    label: 'Diff max size',
    description: 'Text of the diffs a commit review shows, or of one file.',
    kind: 'bytes',
    advanced: true,
  },
  {
    key: 'vcs.diff_timeout',
    label: 'Diff timeout',
    description: 'Time spent computing that text; past it a diff is coarser, or left out.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'vcs.operation_timeout',
    label: 'Operation timeout',
    description: 'Budget of one local version-control operation.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'vcs.history_page_size',
    label: 'History page size',
    description: 'Commits the history of a branch lists.',
    kind: 'number',
    advanced: true,
  },
  {
    key: 'github.enabled',
    label: 'GitHub sign-in on',
    description: 'Turns the integration and the origin policy on.',
    kind: 'switch',
  },
  {
    key: 'github.client_id',
    label: 'GitHub App client ID',
    description:
      'Public client ID (not the app ID) of the GitHub App. Required when enabled; at most 128 letters, digits, dots, hyphens or underscores.',
    kind: 'text',
  },
  {
    key: 'github.app_slug',
    label: 'GitHub App slug',
    description:
      "The App's URL name (github.com/apps/<slug>), used to link its installation page. Empty offers no link. At most 34 lowercase letters, digits or hyphens.",
    kind: 'text',
  },
  {
    key: 'github.use_environment_proxy',
    label: 'Use environment proxy',
    description: 'Route requests to GitHub through HTTPS_PROXY/HTTP_PROXY.',
    kind: 'switch',
  },
  {
    key: 'github.request_timeout',
    label: 'Request timeout',
    description: 'Budget of one HTTP request.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'github.session_idle_timeout',
    label: 'Session idle timeout',
    description: 'Idle time that ends a browser session. At most session_max_lifetime.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'github.session_max_lifetime',
    label: 'Session max lifetime',
    description: 'Lifetime of a browser session.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'github.max_sessions',
    label: 'Max sessions',
    description: 'Browser sessions held at once.',
    kind: 'number',
    advanced: true,
  },
  {
    key: 'github.remote_operation_timeout',
    label: 'Remote operation timeout',
    description: 'Budget of one remote operation.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'diagnostics.min_free_bytes',
    label: 'Minimum free disk space',
    description:
      "Free space on the scenarios' filesystem below which the disk_space check warns, and a recorded scenario too. Positive.",
    kind: 'bytes',
  },
  {
    key: 'diagnostics.check_timeout',
    label: 'Check timeout',
    description: 'Budget of each host check. One that asks about a device starts a container. Positive.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'hardware.image',
    label: 'Envelope image',
    description:
      "Image of a hardware node's envelope container, which only owns the network namespace the real port is moved into. Required once a port is declared.",
    kind: 'text',
  },
  {
    key: 'hardware.handshake_timeout',
    label: 'Handshake timeout',
    description:
      'Wait for a hardware-in-the-loop board to identify itself after its serial line is opened. Whole milliseconds, at least 1.',
    kind: 'duration',
  },
  {
    key: 'logging.level',
    label: 'Level',
    description:
      "Minimum level: trace, debug, info, warn or error. trace logs every instrumented function's passage.",
    kind: 'select',
    options: ['trace', 'debug', 'info', 'warn', 'error'],
  },
  {
    key: 'logging.format',
    label: 'Format',
    description: 'Line encoding: text (key=value) or json.',
    kind: 'select',
    options: ['text', 'json'],
  },
  {
    key: 'logging.io_snapshot_interval',
    label: 'I/O snapshot interval',
    description:
      'How often a plant or controller node logs a snapshot of its I/O values. Whole milliseconds, at least 1.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'observer.min_free_bytes',
    label: 'Free space kept while recording',
    description:
      "Free space on the scenarios' filesystem below which a recorded scenario is paused, so nothing goes unrecorded; it is resumed only above it. Positive.",
    kind: 'bytes',
  },
  {
    key: 'observer.signal_sample_interval',
    label: 'Signal sample interval',
    description: 'How often signal values are recorded. Positive.',
    kind: 'duration',
    advanced: true,
  },
  {
    key: 'observer.actor_workspace',
    label: 'Actor workspace',
    description:
      'Directory inside every actor node copied into the run at teardown. A clean absolute path other than /, or empty for none.',
    kind: 'text',
    advanced: true,
  },
  {
    key: 'observer.media_queue_records',
    label: 'Media queue records',
    description:
      'CAN records that may wait to be written; past it a record is dropped and counted. Positive.',
    kind: 'number',
    advanced: true,
  },
  {
    key: 'observer.model_proxy.enabled',
    label: 'Model proxy on',
    description: 'Starts the proxy listener.',
    kind: 'switch',
  },
  {
    key: 'observer.model_proxy.listen',
    label: 'Listen address',
    description:
      "host:port with a wildcard host (0.0.0.0, :: or empty), so every scenario's gateway reaches it, and a port from 1 to 65535.",
    kind: 'text',
  },
  {
    key: 'observer.model_proxy.allowed_paths',
    label: 'Allowed paths',
    description:
      "Request paths, relative to a provider's base URL, an actor may call. At least one, each a clean path starting with /.",
    kind: 'list',
  },
  {
    key: 'observer.model_proxy.failover_errors',
    label: 'Failover errors',
    description:
      'Consecutive provider errors that move an actor to the next provider of its chain. Positive.',
    kind: 'number',
  },
  {
    key: 'observer.model_proxy.max_request_bytes',
    label: 'Max request size',
    description: "Size of an actor's request body. Positive.",
    kind: 'bytes',
    advanced: true,
  },
];
