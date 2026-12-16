import type { ConfigSnapshot } from './types';

/** The checkout's config.toml, flattened, with three providers, one port, one device and one pin override. */
const SAVED: Record<string, string | string[]> = {
  'paths.scenarios_dir': 'scenarios',
  'paths.node_types_dir': 'nodes',
  'paths.custom_node_types_dir': 'nodes/custom',
  'paths.protocol_types_dir': 'protocols',
  'paths.vm_dir': 'vm',
  'paths.frontend_dist_dir': 'frontend/dist',
  'paths.tutorials_dir': 'tutorials',
  'orchestration.event_buffer_size': '64',
  'orchestration.teardown_timeout': '60s',
  'orchestration.evidence_timeout': '30s',
  'orchestration.source_lock_warn_after': '5s',
  'api.address': '127.0.0.1:8080',
  'api.read_header_timeout': '5s',
  'api.shutdown_timeout': '10s',
  'api.idle_timeout': '120s',
  'api.cors_origin': '',
  'api.allowed_origins': [
    'http://localhost:8080',
    'http://127.0.0.1:8080',
    'http://localhost:5173',
    'http://127.0.0.1:5173',
  ],
  'deployment.runner_image': 'heracles/node-runner:latest',
  'deployment.runner_context': 'runners/node-runner',
  'deployment.qemu_image': 'heracles/qemu-runner:latest',
  'deployment.qemu_context': 'runners/qemu-runner',
  'deployment.frr_image': 'heracles/frr:latest',
  'deployment.frr_context': 'runners/frr',
  'deployment.openplc_image': 'heracles/openplc-runner:latest',
  'deployment.openplc_context': 'runners',
  'deployment.openplc_dockerfile': 'openplc-runner/Dockerfile',
  'deployment.openplc_step': '100ms',
  'deployment.openplc_compile_timeout': '120s',
  'deployment.openplc_project_max_bytes': '67108864',
  'deployment.opcua_key_bits': '2048',
  'deployment.opcua_certificate_validity': '87600h',
  'deployment.stop_timeout': '5s',
  'deployment.cleanup_timeout': '15s',
  'deployment.readiness_timeout': '180s',
  'deployment.readiness_interval': '2s',
  'deployment.network_attach_timeout': '15s',
  'deployment.network_attach_interval': '200ms',
  'deployment.failure_log_lines': '20',
  'deployment.default_pids_limit': '512',
  'deployment.bind_mount_allowlist': [],
  'deployment.dns_blackhole': '192.0.2.1',
  'deployment.published_port_address': '127.0.0.1',
  'deployment.pull_always': 'false',
  'wireless.work_dir': 'var/wireless',
  'wireless.daemon_stop_timeout': '3s',
  'wireless.radio_rename_timeout': '5s',
  'wireless.radio_rename_poll_interval': '50ms',
  'wireless.daemon_start_grace': '500ms',
  'wireless.daemon_log_tail_bytes': '2048',
  'signal.max_connections': '64',
  'signal.exchange_timeout': '5s',
  'signal.start_margin': '200ms',
  'signal.start_timeout': '60s',
  'can.default_bitrate': '500000',
  'can.tx_queue_frames': '64',
  'can.restart': '100ms',
  'ethernet.netem_limit': '1000',
  'management.import_max_bytes': '67108864',
  'management.export_chunk_bytes': '65536',
  'management.max_file_bytes': '1048576',
  'management.vm_image_max_bytes': '17179869184',
  'management.upload_dir': 'var/uploads',
  'management.upload_chunk_bytes': '4194304',
  'management.upload_ttl': '1h',
  'management.max_upload_sessions': '8',
  'vcs.local_repository_roots': ['repositories'],
  'vcs.author_name': '',
  'vcs.author_email': '',
  'vcs.import_max_bytes': '268435456',
  'vcs.import_max_objects': '200000',
  'vcs.subtree_max_files': '5000',
  'vcs.subtree_max_file_bytes': '67108864',
  'vcs.subtree_max_bytes': '268435456',
  'vcs.subtree_max_path_bytes': '1024',
  'vcs.branch_name_max_bytes': '200',
  'vcs.diff_max_bytes': '262144',
  'vcs.diff_max_file_bytes': '1048576',
  'vcs.operation_timeout': '120s',
  'vcs.preparation_ttl': '15m',
  'vcs.preparation_max': '8',
  'vcs.commit_message_max_bytes': '65536',
  'vcs.history_page_size': '50',
  'vcs.recovery_dir': 'var/recovery',
  'github.enabled': 'true',
  'github.client_id': 'Iv23li8W5uhAcLkCqPyi',
  'github.app_slug': 'heracles-cps',
  'github.use_environment_proxy': 'false',
  'github.request_timeout': '15s',
  'github.max_response_bytes': '65536',
  'github.retry_limit': '3',
  'github.retry_backoff': '2s',
  'github.refresh_margin': '5m',
  'github.refresh_retry_limit': '2',
  'github.session_idle_timeout': '2h',
  'github.session_max_lifetime': '12h',
  'github.max_sessions': '32',
  'github.session_poll_interval': '5s',
  'github.attempt_poll_interval': '2s',
  'github.fetch_max_bytes': '268435456',
  'github.fetch_max_objects': '200000',
  'github.object_max_bytes': '67108864',
  'github.push_max_bytes': '268435456',
  'github.listing_max_bytes': '8388608',
  'github.remote_operation_timeout': '300s',
  'github.remote_stale_after': '15m',
  'github.remote_message_max_bytes': '512',
  'github.pull_request_page_size': '100',
  'github.pull_request_max_pages': '10',
  'github.pull_request_response_max_bytes': '4194304',
  'github.pull_request_max_files': '3000',
  'github.pull_request_diff_max_bytes': '1048576',
  'github.pull_request_title_max_bytes': '256',
  'github.pull_request_body_max_bytes': '65536',
  'github.pull_request_rename_similarity': '50',
  'github.pull_request_rename_limit': '1000',
  'shell.read_buffer_bytes': '4096',
  'shell.max_terminal_dimension': '1000',
  'display.read_buffer_bytes': '65536',
  'diagnostics.wireless_binaries': ['iw', 'hostapd', 'wpa_supplicant', 'modprobe'],
  'diagnostics.hwsim_module': 'mac80211_hwsim',
  'diagnostics.network_modules': [
    'veth',
    'bridge',
    'macvlan',
    'dummy',
    'sch_netem',
    'sch_ingress',
    'cls_matchall',
    'act_mirred',
    'nf_tables',
    'nft_ct',
  ],
  'diagnostics.can_modules': ['vcan', 'can_raw'],
  'diagnostics.kvm_modules': ['kvm_intel', 'kvm_amd'],
  'diagnostics.min_free_bytes': '21474836480',
  'host_usage.sample_window': '500ms',
  'ui.deployment_poll_interval': '2s',
  'ui.scenario_list_retry_backoff': ['600ms', '1500ms'],
  'ui.node_metrics_poll_interval': '2s',
  'ui.host_usage_poll_interval': '2s',
  'ui.signals_poll_interval': '1s',
  'ui.autosave_debounce': '2s',
  'ui.undo_coalesce_window': '300ms',
  'ui.copy_feedback': '2s',
  'ui.toast_duration': '4s',
  'ui.error_toast_duration': '8s',
  'ui.toolbar_auto_hide_delay': '2s',
  'ui.upload_row_linger': '1500ms',
  'ui.editing_heartbeat': '15s',
  'ui.canvas_refit_debounce': '200ms',
  'ui.source_request_timeout': '30s',
  'editing.unreachable_after': '60s',
  'hardware.image': 'alpine:3.20',
  'hardware.idle_cmd': ['sleep', 'infinity'],
  'hardware.handshake_timeout': '5s',
  'logging.level': 'info',
  'logging.format': 'text',
  'logging.color': 'true',
  'logging.io_snapshot_interval': '1s',
  'observer.chunk_bytes': '47185920',
  'observer.max_run_bytes': '10737418240',
  'observer.signal_sample_interval': '100ms',
  'observer.actor_workspace': '/home/agent/workspace',
  'observer.media_queue_records': '65536',
  'observer.model_proxy.enabled': 'false',
  'observer.model_proxy.listen': '0.0.0.0:8090',
  'observer.model_proxy.read_header_timeout': '5s',
  'observer.model_proxy.read_timeout': '30s',
  'observer.model_proxy.idle_timeout': '120s',
  'observer.model_proxy.allowed_paths': ['/chat/completions', '/completions', '/embeddings', '/models'],
  'observer.model_proxy.failover_errors': '3',
  'observer.model_proxy.max_request_bytes': '8388608',
  'observer.model_proxy.watch_buffer_events': '4096',
  'hardware.ports.uplink-a': 'enp3s0',
  'hardware.devices.mcu-a': '/dev/ttyACM0',
  'deployment.build_args.runner.UV_IMAGE': 'ghcr.io/astral-sh/uv:0.9.30',
};

/** The image ARGs of the checkout's Dockerfiles. */
const IMAGES: ConfigSnapshot['images'] = [
  {
    image: 'runner',
    args: [
      {
        name: 'UV_IMAGE',
        defaultValue:
          'ghcr.io/astral-sh/uv:bookworm-slim@sha256:22334efe746f1b69217d455049b484d7b8cacfb2d5f42555580b62415a98e0a3',
      },
      {
        name: 'DEBIAN_IMAGE',
        defaultValue:
          'debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e',
      },
      {
        name: 'PYTHON_RELEASE',
        defaultValue: '20261211',
      },
      {
        name: 'PYTHON_VERSION',
        defaultValue: '3.14.11',
      },
      {
        name: 'PYTHON_SHA256_X86_64',
        defaultValue: 'afe99e4a0ef2e3983e7602e4e4228e8c7288f78c078cd700d5c5071fe1f7eec2',
      },
      {
        name: 'PYTHON_SHA256_AARCH64',
        defaultValue: 'ad0a6a232da328870ce02e2aa2b8176bc74a970e0727e793a514e4f8a6ed4766',
      },
      {
        name: 'SWIG_VERSION',
        defaultValue: '4.5.1',
      },
      {
        name: 'SWIG_SHA256_X86_64',
        defaultValue: 'e0cdc78a984dac35aa78091234e5d62909741ec63df6d03b0764075248cb7845',
      },
      {
        name: 'SWIG_SHA256_AARCH64',
        defaultValue: 'cc174e318c713fa6e813085ef4b6a6fba354ddfca53ca14d188ff956fc546dea',
      },
      {
        name: 'CMAKE_VERSION',
        defaultValue: '4.5.1',
      },
      {
        name: 'CMAKE_SHA256_X86_64',
        defaultValue: '05f9049726eea26e73392069898c454035e0e27b81a0b17bbaab92250e38fe08',
      },
      {
        name: 'CMAKE_SHA256_AARCH64',
        defaultValue: '6254189b778313382cc47450733602c4d9865e618a643a675277ac94f62fc300',
      },
      {
        name: 'LIBIEC61850_VERSION',
        defaultValue: '1.6.1',
      },
      {
        name: 'LIBIEC61850_COMMIT',
        defaultValue: 'a13961110b8238d2d8ea577c1fb7592ba3017ad8',
      },
      {
        name: 'MBEDTLS_VERSION',
        defaultValue: '3.6.0',
      },
      {
        name: 'MBEDTLS_COMMIT',
        defaultValue: '2ca6c285a0dd3f33982dd57299012dacab1ff206',
      },
    ],
  },
  {
    image: 'frr',
    args: [
      {
        name: 'FRR_BASE_IMAGE',
        defaultValue:
          'debian:13-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0',
      },
      {
        name: 'FRR_VERSION',
        defaultValue: 'frr-10.7.1',
      },
      {
        name: 'FRR_COMMIT',
        defaultValue: 'f8c0b08dcb0c78f9e42b9b86ae70b049e4e617c1',
      },
    ],
  },
  {
    image: 'openplc',
    args: [
      {
        name: 'OPENPLC_RUNTIME',
        defaultValue:
          'ghcr.io/autonomy-logic/openplc-runtime:v4.3.0@sha256:2bd3e86d853b86124b36395a53e8ccabec445c46efbed72f46af399564602b16',
      },
      {
        name: 'UV_IMAGE',
        defaultValue:
          'ghcr.io/astral-sh/uv:python3.13-bookworm-slim@sha256:531f855bda2c73cd6ef67d56b733b357cea384185b3022bd09f05e002cd144ca',
      },
      {
        name: 'DEBIAN_IMAGE',
        defaultValue:
          'debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e',
      },
      {
        name: 'OPENPLC_EDITOR_VERSION',
        defaultValue: '4.3.2',
      },
      {
        name: 'OPENPLC_EDITOR_SHA256',
        defaultValue: '838a62b39faee56ea8d519fe316388f6e7a3222580a7aa21da3f585d948b71d5',
      },
      {
        name: 'LIBIEC61850_VERSION',
        defaultValue: '1.6.1',
      },
      {
        name: 'LIBIEC61850_COMMIT',
        defaultValue: 'a13961110b8238d2d8ea577c1fb7592ba3017ad8',
      },
      {
        name: 'MBEDTLS_VERSION',
        defaultValue: '3.6.0',
      },
      {
        name: 'MBEDTLS_COMMIT',
        defaultValue: '2ca6c285a0dd3f33982dd57299012dacab1ff206',
      },
    ],
  },
  {
    image: 'qemu',
    args: [
      {
        name: 'UV_IMAGE',
        defaultValue:
          'ghcr.io/astral-sh/uv:bookworm-slim@sha256:22334efe746f1b69217d455049b484d7b8cacfb2d5f42555580b62415a98e0a3',
      },
      {
        name: 'DEBIAN_IMAGE',
        defaultValue:
          'debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e',
      },
      {
        name: 'PYTHON_RELEASE',
        defaultValue: '20261211',
      },
      {
        name: 'PYTHON_VERSION',
        defaultValue: '3.14.11',
      },
      {
        name: 'PYTHON_SHA256_X86_64',
        defaultValue: 'afe99e4a0ef2e3983e7602e4e4228e8c7288f78c078cd700d5c5071fe1f7eec2',
      },
      {
        name: 'PYTHON_SHA256_AARCH64',
        defaultValue: 'ad0a6a232da328870ce02e2aa2b8176bc74a970e0727e793a514e4f8a6ed4766',
      },
    ],
  },
];

/** A backend that saved two changes since it started: they wait for a restart. */
export const SAMPLE_CONFIG: ConfigSnapshot = {
  saved: SAVED,
  running: { ...SAVED, 'deployment.readiness_timeout': '120s', 'logging.level': 'debug' },
  images: IMAGES,
};

/** Saved and running agree: nothing waits for a restart. */
export const SAMPLE_CONFIG_IN_SYNC: ConfigSnapshot = { ...SAMPLE_CONFIG, running: SAVED };

/** The OpenPLC Dockerfile could not be read. */
export const SAMPLE_CONFIG_PIN_ERROR: ConfigSnapshot = {
  ...SAMPLE_CONFIG,
  images: SAMPLE_CONFIG.images.map((i) =>
    i.image === 'openplc'
      ? {
          image: 'openplc',
          args: [],
          error: 'open runners/openplc-runner/Dockerfile: no such file or directory',
        }
      : i,
  ),
};
