import { saveBlob } from '../../../api/download';
/** A file name for a tab's download: "deploy.log" from "Deploy", "plc-1-shell.log" from "plc-1 shell". */
export function logFileName(label: string): string {
  const slug = label
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-|-$/g, '');
  return `${slug === '' ? 'terminal' : slug}.log`;
}

/** Saves text as a file through the browser. */
export function saveText(fileName: string, text: string): void {
  saveBlob(new Blob([text], { type: 'text/plain' }), fileName);
}
