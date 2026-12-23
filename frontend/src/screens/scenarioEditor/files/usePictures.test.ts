import { renderHook, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { Drawing } from '../drawings/types';
import { usePictures } from './usePictures';

/** An image drawing of that file. */
const image = (id: string, path: string): Drawing => ({
  id,
  kind: 'image',
  color: 'neutral',
  path,
  alt: path,
  x: 0,
  y: 0,
  width: 80,
  height: 40,
});

describe('usePictures', () => {
  it('reads each picture once, when a drawing first uses it, named so that an SVG shows', async () => {
    const read = vi.fn((path: string) =>
      path === 'lost.png' ? Promise.reject(new Error('gone')) : Promise.resolve(new Blob(['x'])),
    );
    const { result, rerender } = renderHook(({ drawings }) => usePictures(read, drawings), {
      initialProps: { drawings: [image('1', 'a.svg'), image('2', 'a.svg'), image('3', 'lost.png')] },
    });
    await waitFor(() => {
      expect(result.current).toEqual({ 'a.svg': 'data:image/svg+xml;base64,eA==' });
    });
    rerender({ drawings: [image('1', 'a.svg'), image('4', 'b.JPG')] });
    await waitFor(() => {
      expect(result.current['b.JPG']).toBe('data:image/jpeg;base64,eA==');
    });
    expect(read.mock.calls.map(([p]) => p)).toEqual(['a.svg', 'lost.png', 'b.JPG']);
  });
});
