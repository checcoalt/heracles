/** Copies text; rejects when the browser blocks it, or has no clipboard, as over plain http from another host. */
export async function copyText(text: string): Promise<void> {
  await navigator.clipboard.writeText(text);
}
