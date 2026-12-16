/** A VM snapshot, as the backend's ListSnapshots returns it. */
export interface Snapshot {
  name: string;
  taken: Date;
  sizeBytes: number;
}

/**
 * Why QEMU would refuse or misread a snapshot name; undefined when it is fine. All digits would be
 * read as a snapshot id, so the backend refuses them too.
 */
export function snapshotNameError(name: string): string | undefined {
  if (name === '') return 'Enter a name.';
  if (/^\d+$/.test(name)) return 'Use a name with a letter: QEMU reads a number as a snapshot id.';
  if (!/^[A-Za-z0-9][A-Za-z0-9._-]*$/.test(name)) return 'Use letters, digits, dots, dashes and underscores.';
  return undefined;
}

/** A free default name: "snapshot-1", "snapshot-2". */
export function nextSnapshotName(existing: readonly Snapshot[]): string {
  const taken = new Set(existing.map((s) => s.name));
  let n = 1;
  while (taken.has(`snapshot-${String(n)}`)) n++;
  return `snapshot-${String(n)}`;
}

/** The newest first. */
export function newestFirst(list: readonly Snapshot[]): Snapshot[] {
  return [...list].sort((a, b) => b.taken.getTime() - a.taken.getTime());
}
