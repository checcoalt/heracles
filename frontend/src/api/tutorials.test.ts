import { create } from '@bufbuild/protobuf';
import { describe, expect, it, vi } from 'vitest';
import { tutorialClient } from './client';
import { TopologySchema } from './generated/heracles/v1/topology_pb';
import { GetChapterResponseSchema, ListTutorialsResponseSchema } from './generated/heracles/v1/tutorial_pb';
import { catalogFromWire, requirementsOf, tutorialsApi } from './tutorials';

describe('catalogFromWire', () => {
  it('lists sections and chapters with their reading time', () => {
    const catalog = catalogFromWire(
      create(ListTutorialsResponseSchema, {
        sections: [
          {
            id: 'getting-started',
            title: 'Getting Started',
            description: 'First steps.',
            chapters: [
              {
                slug: 'tour',
                title: 'A Tour',
                subtitle: 'What is where',
                topics: ['basics'],
                minutes: 3,
              },
            ],
          },
        ],
      }),
    );
    expect(catalog).toEqual([
      {
        id: 'getting-started',
        title: 'Getting Started',
        description: 'First steps.',
        chapters: [
          { slug: 'tour', title: 'A Tour', subtitle: 'What is where', topics: ['basics'], minutes: 3 },
        ],
      },
    ]);
  });
});

describe('tutorialsApi.loadChapter', () => {
  it('reads the text and decodes each diagram, by the name the text cites', async () => {
    const read = vi.spyOn(tutorialClient, 'getChapter').mockResolvedValue(
      create(GetChapterResponseSchema, {
        markdown: '![Tank](tank.svg)',
        images: { 'tank.svg': new TextEncoder().encode('<svg/>') },
      }),
    );
    expect(await tutorialsApi.loadChapter('tour')).toEqual({
      markdown: '![Tank](tank.svg)',
      images: { 'tank.svg': '<svg/>' },
    });
    expect(read).toHaveBeenCalledWith({ slug: 'tour' });
    read.mockRestore();
  });
});

describe('requirementsOf', () => {
  it('finds none in a plain container topology, a relay included, and none without a topology', () => {
    expect(requirementsOf(undefined)).toEqual([]);
    const nodes = [
      { name: 'plc', runtime: 'image' },
      { name: 'relay', runtime: 'proxy' },
    ];
    expect(requirementsOf(create(TopologySchema, { nodes }))).toEqual([]);
  });

  it('names what the nodes and buses need, in a fixed order', () => {
    const t = create(TopologySchema, {
      nodes: [
        { name: 'ap', runtime: 'network', interfaces: [{ name: 'wlan0', radio: {} }] },
        { name: 'win', runtime: 'vm' },
        { name: 'plc', runtime: 'openplc' },
        { name: 'red', runtime: 'image', actor: true },
      ],
      buses: [{ name: 'can-a' }],
    });
    expect(requirementsOf(t)).toEqual(['wireless', 'can', 'vms', 'openplc', 'model-proxy']);
  });
});
