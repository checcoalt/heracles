import { useEffect, useRef, useState } from 'react';
import type { Drawing } from '../drawings/types';

/** The media type of an image file: a browser shows an SVG only when it is named. */
function mediaType(path: string): string {
  const ext = path.slice(path.lastIndexOf('.') + 1).toLowerCase();
  return `image/${ext === 'svg' ? 'svg+xml' : ext === 'jpg' ? 'jpeg' : ext}`;
}

/** A file's content as a data URL, which an exported SVG can carry too. */
function dataUrl(blob: Blob, type: string): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      resolve(reader.result as string);
    };
    reader.onerror = () => {
      reject(reader.error ?? new Error('unreadable file'));
    };
    reader.readAsDataURL(new Blob([blob], { type }));
  });
}

/**
 * The pictures the image drawings show, by path, each read once from the scenario's files when a
 * drawing first uses it. One that cannot be read stays out.
 */
export function usePictures(
  read: (path: string) => Promise<Blob>,
  drawings: readonly Drawing[],
): Readonly<Record<string, string>> {
  const [pictures, setPictures] = useState<Readonly<Record<string, string>>>({});
  const asked = useRef(new Set<string>());
  useEffect(() => {
    for (const d of drawings) {
      if (d.kind !== 'image' || asked.current.has(d.path)) continue;
      const { path } = d;
      asked.current.add(path);
      read(path)
        .then((blob) => dataUrl(blob, mediaType(path)))
        .then(
          (url) => {
            setPictures((p) => ({ ...p, [path]: url }));
          },
          () => undefined,
        );
    }
  }, [read, drawings]);
  return pictures;
}
