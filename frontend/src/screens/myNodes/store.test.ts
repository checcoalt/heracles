import { create } from '@bufbuild/protobuf';
import { describe, expect, it, vi } from 'vitest';
import { NodeSchema } from '../../api/generated/heracles/v1/topology_pb';
import { sampleLibrary, sampleNodeTypeBackend, sampleType } from '../../features/nodeTypes/sampleNodeTypes';
import { createNodeTypeStore } from './store';

describe('createNodeTypeStore', () => {
  it('overwrites a newer copy with the form, on what that copy has beside it', async () => {
    const mine = sampleType({ id: 'probe', name: 'Probe', image: { ref: 'probe:1' } });
    const theirs = {
      ...mine,
      revision: '2',
      wire: create(NodeSchema, {
        runtime: 'image',
        image: mine.wire.image ?? {},
        protocols: [{ protocol: 'mqtt', role: 'client' }],
      }),
    };
    const backend = { ...sampleNodeTypeBackend(), load: () => Promise.resolve(sampleLibrary([theirs])) };
    const update = vi.fn(backend.update);
    const store = createNodeTypeStore({ ...backend, update }, sampleLibrary([mine]));
    await store.put({ ...mine, name: 'Mine' }, { force: true });
    expect(update).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ name: 'Mine', revision: '2', wire: theirs.wire }),
    );
  });
});
