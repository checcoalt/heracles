import type { CheckResult } from '../../features/diagnostics/types';
import type { HostUsage } from '../../features/hostUsage/types';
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
    scope: '',
  },
  {
    id: 'net_admin',
    label: 'Host network privilege',
    status: 'error',
    detail: 'Missing CAP_NET_ADMIN and CAP_NET_RAW: scenario links cannot be wired or captured.',
    fixHint:
      '# Grant the binary its capabilities after every build, then start it again:\nsudo setcap cap_net_admin,cap_net_raw,cap_sys_ptrace,cap_sys_admin+eip ./heracles',
    scope: '',
  },
  {
    id: 'storage',
    label: 'Scenario storage',
    status: 'ok',
    detail: '~/.heracles/scenarios exists and is writable.',
    fixHint: '',
    scope: '',
  },
  {
    id: 'disk_space',
    label: 'Free disk space',
    status: 'warning',
    detail: '~/.heracles/scenarios has 7.8 GiB free, under the 10 GiB minimum.',
    fixHint: '# See what Docker can free first:\ndocker system df',
    scope: '',
  },
  {
    id: 'home_path',
    label: 'Home path mapping',
    status: 'ok',
    detail: 'Running on the host: container and daemon paths coincide.',
    fixHint: '',
    scope: '',
  },
  {
    id: 'network_modules',
    label: 'Network kernel modules',
    status: 'ok',
    detail: 'veth, bridge, sch_netem available.',
    fixHint: '',
    scope: '',
  },
  {
    id: 'clock',
    label: 'Clock synchronization',
    status: 'ok',
    detail: 'System clock synchronized.',
    fixHint: '',
    scope: '',
  },
  {
    id: 'vm_storage',
    label: 'VM image library',
    status: 'ok',
    detail: '~/.heracles/vm exists and is writable.',
    fixHint: '',
    scope: 'vm nodes',
  },
  {
    id: 'tun',
    label: 'Guest networking (/dev/net/tun)',
    status: 'ok',
    detail: '/dev/net/tun is present where the Docker daemon runs',
    fixHint: '',
    scope: 'vm nodes',
  },
  {
    id: 'kvm',
    label: 'Virtualization (/dev/kvm)',
    status: 'warning',
    detail: 'probe device /dev/kvm: no such file or directory, so a vm node starts only with accel: emulated',
    fixHint:
      '# Enable VT-x or AMD-V in the BIOS (or nested virtualization in the hypervisor), then:\nsudo modprobe kvm_intel   # kvm_amd on AMD',
    scope: 'KVM-accelerated vm nodes',
  },
  {
    id: 'can',
    label: 'CAN stack',
    status: 'ok',
    detail: 'vcan, can_raw available',
    fixHint: '',
    scope: 'can scenarios',
  },
  {
    id: 'wireless',
    label: 'Wireless stack',
    status: 'warning',
    detail: 'missing programs: hostapd, wpa_supplicant',
    fixHint: 'sudo apt-get install iw hostapd wpasupplicant kmod',
    scope: 'wifi scenarios',
  },
  {
    id: 'hardware',
    label: 'Host hardware inventory',
    status: 'info',
    detail: 'No host ports or devices declared: scenarios stay fully emulated.',
    fixHint: '',
    scope: 'hardware nodes',
  },
  {
    id: 'images',
    label: 'Node runtime images',
    status: 'info',
    detail: 'node-runner, network present; qemu-runner absent: built on next deploy.',
    fixHint: '',
    scope: '',
  },
];

/** What each check says once fixed, in PASSING_REPORT. */
const FIXED: Record<string, string> = {
  net_admin: 'CAP_NET_ADMIN, CAP_SYS_PTRACE, CAP_SYS_ADMIN and CAP_NET_RAW effective.',
  disk_space: '~/.heracles/scenarios has 412 GiB free.',
  kvm: '/dev/kvm is present where the Docker daemon runs',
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
      }
    : r,
);

/** A plausible busy host, moving a little at each sample. */
export function sampleUsage(tick: number): HostUsage {
  const cores = Array.from({ length: 16 }, (_, index) => {
    const wave = Math.sin((tick + index * 3) / 4);
    const percent = 18 + index * 1.5 + wave * 12 + (index === 4 ? 35 : 0);
    return { index, percent: Math.round(Math.max(2, Math.min(98, percent))) };
  });
  return {
    cpuPercent: cores.reduce((sum, c) => sum + c.percent, 0) / cores.length,
    cores,
    memUsedBytes: (11.2 + Math.sin(tick / 6) * 0.3) * GIB,
    memTotalBytes: 31.3 * GIB,
    disk: { totalBytes: 937 * GIB, freeBytes: 7.8 * GIB, minFreeBytes: 10 * GIB },
  };
}

/**
 * Stand-in calls for stories and demos: the sample report after a short wait, and a host sample
 * that moves a little at each call.
 */
export function sampleCalls(): {
  runAll: () => Promise<readonly CheckResult[]>;
  sampleHost: () => Promise<HostUsage>;
} {
  let tick = 0;
  return {
    runAll: () => pretend(900).then(() => SAMPLE_REPORT),
    sampleHost: () =>
      pretend(1000).then(() => {
        tick += 1;
        return sampleUsage(tick);
      }),
  };
}
