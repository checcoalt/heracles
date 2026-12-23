import type { CheckResult } from './types';
import type { HostUsage } from '../../hooks/useHostUsage';
import { pretend } from '../../api/pretend';

const GIB = 1024 ** 3;

/** A host that cannot deploy: one error, three warnings, the rest passing or informational. */
export const SAMPLE_REPORT: readonly CheckResult[] = [
  {
    id: 'docker',
    label: 'Docker daemon',
    status: 'ok',
    detail: 'Docker 28.3.1, daemon reachable.',
    fixHint: '',
    group: 'core',
    scope: '',
  },
  {
    id: 'net_admin',
    label: 'Host network privilege',
    status: 'error',
    detail: 'Missing CAP_NET_ADMIN and CAP_NET_RAW: scenario links cannot be wired or captured.',
    fixHint:
      '# Grant the binary its capabilities (make build-backend reapplies them after every build):\nsudo setcap cap_net_admin,cap_net_raw,cap_sys_admin,cap_sys_ptrace+ep "$(command -v heracles)"',
    group: 'core',
    scope: '',
  },
  {
    id: 'storage',
    label: 'Scenario storage',
    status: 'ok',
    detail: '~/.heracles/scenarios and ~/.heracles/vm exist and are writable.',
    fixHint: '',
    group: 'core',
    scope: '',
  },
  {
    id: 'disk_space',
    label: 'Free disk space',
    status: 'warning',
    detail: '~/.heracles/scenarios has 7.8 GiB free, under the 10 GiB minimum.',
    fixHint: '# See what Docker can free first:\ndocker system df',
    group: 'core',
    scope: '',
    disk: { usedBytes: 929.2 * GIB, totalBytes: 937 * GIB, minFreeBytes: 10 * GIB },
  },
  {
    id: 'home_path',
    label: 'Home path mapping',
    status: 'ok',
    detail: 'Running on the host: container and daemon paths coincide.',
    fixHint: '',
    group: 'core',
    scope: '',
  },
  {
    id: 'network_modules',
    label: 'Network kernel modules',
    status: 'ok',
    detail: 'veth, bridge, sch_netem available.',
    fixHint: '',
    group: 'core',
    scope: '',
  },
  {
    id: 'clock',
    label: 'Clock synchronization',
    status: 'ok',
    detail: 'System clock synchronized.',
    fixHint: '',
    group: 'core',
    scope: '',
  },
  {
    id: 'kvm',
    label: 'Virtualization (/dev/kvm, /dev/net/tun)',
    status: 'warning',
    detail: '/dev/kvm not present; vm nodes cannot start.',
    fixHint:
      '# Enable VT-x or AMD-V in the BIOS (or nested virtualization in the hypervisor), then:\nsudo modprobe kvm_intel   # kvm_amd on AMD',
    group: 'capabilities',
    scope: 'vm nodes',
  },
  {
    id: 'can',
    label: 'CAN stack',
    status: 'ok',
    detail: 'can, can_raw, vcan available.',
    fixHint: '',
    group: 'capabilities',
    scope: 'can scenarios',
  },
  {
    id: 'wireless',
    label: 'Wireless stack',
    status: 'warning',
    detail: 'Not in PATH: hostapd, wpa_supplicant.',
    fixHint: 'bash scripts/installer.sh --profile=wireless',
    group: 'capabilities',
    scope: 'wifi scenarios',
  },
  {
    id: 'hardware',
    label: 'Host hardware inventory',
    status: 'info',
    detail: 'No host ports or devices declared: scenarios stay fully emulated.',
    fixHint: '',
    group: 'capabilities',
    scope: 'hardware nodes',
  },
  {
    id: 'images',
    label: 'Node runtime images',
    status: 'info',
    detail: 'node-runner, frr present; qemu-runner absent: built on next deploy.',
    fixHint: '',
    group: 'images',
    scope: 'informational',
  },
];

/** What each check says once fixed, for the sample re-run. */
const FIXED: Record<string, string> = {
  net_admin: 'CAP_NET_ADMIN, CAP_SYS_PTRACE, CAP_SYS_ADMIN and CAP_NET_RAW effective.',
  disk_space: '~/.heracles/scenarios has 412 GiB free.',
  kvm: '/dev/kvm usable; /dev/net/tun present.',
  wireless: 'mac80211_hwsim available; hostapd, wpa_supplicant present.',
};

/** The same host once every problem is fixed. */
export const PASSING_REPORT: readonly CheckResult[] = SAMPLE_REPORT.map((r) =>
  r.status === 'warning' || r.status === 'error'
    ? {
        ...r,
        status: 'ok',
        detail: FIXED[r.id] ?? r.detail,
        fixHint: '',
        ...(r.disk ? { disk: { ...r.disk, usedBytes: 525 * GIB } } : {}),
      }
    : r,
);

/** The sample re-run of one check: it passes, as if the user applied its fix. */
export function sampleRerun(id: string): CheckResult {
  const fixed = PASSING_REPORT.find((r) => r.id === id);
  if (!fixed) throw new Error(`no check ${id}`);
  return fixed;
}

/** A plausible busy host, moving a little at each sample. */
export function sampleUsage(tick: number): HostUsage {
  const corePercents = Array.from({ length: 16 }, (_, i) => {
    const wave = Math.sin((tick + i * 3) / 4);
    return Math.round(Math.max(2, Math.min(98, 18 + i * 1.5 + wave * 12 + (i === 4 ? 35 : 0))));
  });
  const cpuPercent = corePercents.reduce((a, b) => a + b, 0) / corePercents.length;
  return {
    cpuPercent,
    corePercents,
    memUsedBytes: (11.2 + Math.sin(tick / 6) * 0.3) * GIB,
    memTotalBytes: 31.3 * GIB,
  };
}

/**
 * Stand-in calls for stories and demos: the sample report after a short wait, and a host sample
 * that moves a little at each call.
 */
export function sampleCalls(): {
  runAll: () => Promise<readonly CheckResult[]>;
  runCheck: (id: string) => Promise<CheckResult>;
  sampleHost: () => Promise<HostUsage>;
} {
  let tick = 0;
  return {
    runAll: () => pretend(900).then(() => SAMPLE_REPORT),
    runCheck: (id) => pretend(700).then(() => sampleRerun(id)),
    sampleHost: () =>
      pretend(1000).then(() => {
        tick += 1;
        return sampleUsage(tick);
      }),
  };
}
