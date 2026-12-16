import type { ImageFormat } from './types';

/** `s` as one shell word: bare when it is safe, else single-quoted. */
function shellWord(s: string): string {
  return /^[\w.+-]+$/.test(s) ? s : `'${s.replaceAll("'", `'\\''`)}'`;
}

/** The command a user can run in the VM images folder until Heracles converts by itself. */
export function convertCommand(file: string, format: ImageFormat): string {
  const name = shellWord(file);
  const out = shellWord(file.replace(/\.[^.]*$/, '') + '.qcow2');
  if (format === 'gzip') return `gunzip --keep ${name}`;
  if (format === 'xz') return `unxz --keep ${name}`;
  if (format === 'zstd') return `unzstd ${name}`;
  // Flattening a qcow2 must not overwrite it, so the copy gets its own name.
  const target = format === 'qcow2' ? shellWord(file.replace(/\.qcow2$/, '') + '-flat.qcow2') : out;
  return `qemu-img convert -p -f ${format} -O qcow2 ${name} ${target}`;
}
