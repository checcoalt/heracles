/**
 * A new id, 32 hexadecimal digits. The browser offers `crypto.randomUUID` only over https and on
 * this host, while the editor also opens over plain http from another one.
 */
export function newId(): string {
  return [...crypto.getRandomValues(new Uint8Array(16))].map((b) => b.toString(16).padStart(2, '0')).join('');
}
