import { create } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import { Runtime, TopologySchema } from './generated/heracles/v1/topology_pb';
import { ListTutorialsResponseSchema } from './generated/heracles/v1/tutorial_pb';
import { catalogFromWire, readingMinutes, requirementsOf } from './tutorials';

describe('readingMinutes', () => {
  it('rounds up at 200 words a minute, and never says zero', () => {
    expect(readingMinutes('')).toBe(1);
    expect(readingMinutes('word '.repeat(200))).toBe(1);
    expect(readingMinutes('word '.repeat(201))).toBe(2);
  });
});

describe('catalogFromWire', () => {
  it('lists sections and chapters with their reading time, without the text', () => {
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
                markdown: 'a b c',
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
          { slug: 'tour', title: 'A Tour', subtitle: 'What is where', topics: ['basics'], minutes: 1 },
        ],
      },
    ]);
  });
});

describe('requirementsOf', () => {
  it('finds none in a plain container topology, and none without a topology', () => {
    expect(requirementsOf(undefined)).toEqual([]);
    expect(
      requirementsOf(create(TopologySchema, { nodes: [{ name: 'plc', runtime: Runtime.IMAGE }] })),
    ).toEqual([]);
  });

  it('names what the nodes and buses need, in a fixed order', () => {
    const t = create(TopologySchema, {
      nodes: [
        { name: 'ap', runtime: Runtime.NETWORK, interfaces: [{ name: 'wlan0', radio: {} }] },
        { name: 'win', runtime: Runtime.VM },
        { name: 'plc', runtime: Runtime.OPENPLC },
        { name: 'red', runtime: Runtime.IMAGE, actor: true },
      ],
      buses: [{ name: 'can-a' }],
    });
    expect(requirementsOf(t)).toEqual(['wireless', 'can', 'vms', 'openplc', 'model-proxy']);
  });
});
