/** "Checked after the last save, 10:42." */
export function checkedNote(at: Date | undefined): string {
  if (!at) return 'Checked after the last save.';
  const hh = String(at.getHours()).padStart(2, '0');
  const mm = String(at.getMinutes()).padStart(2, '0');
  return `Checked after the last save, ${hh}:${mm}.`;
}
