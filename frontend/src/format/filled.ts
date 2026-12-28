/** The entries of a list as they are saved: trimmed, without those left blank. */
export const filled = (list: readonly string[]) => list.map((s) => s.trim()).filter((s) => s !== '');
