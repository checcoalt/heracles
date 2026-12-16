/**
 * What each Linux capability grants (capabilities(7), without the `CAP_` prefix): the description
 * of its toggle. Its keys are every capability the backend accepts.
 */
export const CAPABILITY_HINTS: Readonly<Record<string, string>> = {
  AUDIT_CONTROL: 'Enable and configure kernel auditing',
  AUDIT_READ: 'Read the kernel audit log',
  AUDIT_WRITE: 'Write records to the kernel audit log',
  BLOCK_SUSPEND: 'Block system suspend',
  BPF: 'Load and manage eBPF programs',
  CHECKPOINT_RESTORE: 'Checkpoint and restore processes',
  CHOWN:
    'Change file ownership, needed alongside SETUID/SETGID/FOWNER/DAC_OVERRIDE by tools (e.g. tcpdump) that drop privileges to a dedicated user after opening a capture',
  DAC_OVERRIDE: 'Bypass file read/write permission checks; see CHOWN',
  DAC_READ_SEARCH: 'Bypass file read and directory search permission checks',
  FOWNER: 'Bypass file-owner checks; see CHOWN',
  FSETID: 'Keep setuid/setgid bits when a file is modified',
  IPC_LOCK: 'Lock memory (mlock, mlockall)',
  IPC_OWNER: 'Bypass permission checks on System V IPC objects',
  KILL: 'Send signals to any process',
  LEASE: 'Take leases on arbitrary files',
  LINUX_IMMUTABLE: 'Set the immutable and append-only file attributes',
  MAC_ADMIN: 'Override or configure the mandatory access control policy',
  MAC_OVERRIDE: 'Bypass mandatory access control checks',
  MKNOD: 'Create device special files',
  NET_ADMIN: 'Interface/routing config, promiscuous-mode capture',
  NET_BIND_SERVICE: 'Bind ports below 1024 without running as root',
  NET_BROADCAST: 'Send socket broadcasts and listen to multicast',
  NET_RAW: 'Raw sockets: ping, packet crafting, raw scans',
  PERFMON: 'Use performance monitoring and observability tools',
  SETFCAP: 'Set file capabilities',
  SETGID: 'Change process GID; see CHOWN',
  SETPCAP: 'Change the capability sets of processes',
  SETUID: 'Change process UID; see CHOWN',
  SYSLOG: 'Read and configure the kernel log',
  SYS_ADMIN: 'Broad system administration (mounts, namespaces and more); grant sparingly',
  SYS_BOOT: 'Reboot the system',
  SYS_CHROOT: 'Use chroot',
  SYS_MODULE: 'Load or unload kernel modules',
  SYS_NICE: 'Raise process priority and set scheduling policies',
  SYS_PACCT: 'Configure process accounting',
  SYS_PTRACE: 'Inspect or attach to another process (debuggers, injection tooling)',
  SYS_RAWIO: 'Raw I/O port and memory access',
  SYS_RESOURCE: 'Override resource limits and quotas',
  SYS_TIME: 'Set the system clock',
  SYS_TTY_CONFIG: 'Configure virtual terminals',
  WAKE_ALARM: 'Set timers that wake the system',
};

/** Every capability the backend accepts, by name. */
export const ALL_CAPABILITIES: readonly string[] = Object.keys(CAPABILITY_HINTS).sort();

/** The hint cut to its first clause, short enough for a list row: "Change file ownership". */
export function shortHint(capability: string): string | undefined {
  const hint = CAPABILITY_HINTS[capability];
  return hint?.split(/[,;(]/)[0]?.trim();
}
