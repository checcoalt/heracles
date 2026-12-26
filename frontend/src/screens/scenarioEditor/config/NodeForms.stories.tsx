import { create, type MessageInitShape } from '@bufbuild/protobuf';
import type { Meta, StoryObj } from '@storybook/react';
import { NodeSchema } from '../../../api/generated/heracles/v1/topology_pb';
import { SAMPLE_CONTENTS, SAMPLE_FILES, SAMPLE_UPLOAD_LIMIT } from '../files/sampleFiles';
import { useLocalFiles } from '../files/useLocalFiles';
import { NodeSourcesContext } from './configContext';
import { NodeConfigDialog } from './NodeConfigDialog';
import { SAMPLE_PROTOCOLS } from './sampleConfig';
import type { SignalsRead } from './sectionProps';
import { SHOWCASE_NODE } from './showcaseNode';

/** What the code of the sample's node declares. */
const SIGNALS: SignalsRead = {
  status: 'ready',
  failure: '',
  stale: undefined,
  reload: () => undefined,
  data: new Map([
    [
      'plc-1',
      {
        list: [
          { name: 'level', output: false, address: '%ID0' },
          { name: 'valve', output: true, address: '%QX0.0' },
        ],
        memory: [{ name: 'setpoint', address: '%MD0' }],
      },
    ],
  ]),
};

/** The dialog of a node of `wire`, opened on a tab, over sample files kept in this browser tab. */
function Forms({ wire, tab }: { wire: MessageInitShape<typeof NodeSchema>; tab: string }) {
  const local = useLocalFiles(SAMPLE_FILES, [], SAMPLE_CONTENTS);
  return (
    <NodeSourcesContext
      value={{ fileCalls: { ...local, maxUploadBytes: SAMPLE_UPLOAD_LIMIT }, signals: SIGNALS }}
    >
      <NodeConfigDialog
        node={{
          ...SHOWCASE_NODE,
          name: 'plc-1',
          type: 'Sample node',
          interfaces: [],
          wire: create(NodeSchema, wire),
        }}
        taken={new Set()}
        ctx={{
          aps: [],
          buses: [],
          files: local.files.map((f) => f.path),
          fileUsers: new Map(),
          dnsNodes: [],
          protocols: SAMPLE_PROTOCOLS,
          networkScript: () => Promise.resolve(''),
        }}
        initialTab={tab}
        onSave={() => undefined}
        onClose={() => undefined}
      />
    </NodeSourcesContext>
  );
}

const meta = {
  title: 'Screens/Scenario editor/Node forms',
  component: Forms,
} satisfies Meta<typeof Forms>;
export default meta;
type Story = StoryObj<typeof meta>;

/** A plant on a script of the scenario: Edit script, New script and Upload under the field. */
export const PlantScript: Story = {
  args: {
    wire: { runtime: 'plant', plant: { source: { case: 'script', value: 'files/plc/plant.py' } } },
    tab: 'Plant',
  },
};

/** A plant just placed: its type names a script the scenario lacks, which New script writes. */
export const PlantWithoutScript: Story = {
  args: {
    wire: { runtime: 'plant', plant: { source: { case: 'script', value: 'files/plant.py' } } },
    tab: 'Plant',
  },
};

/** The signals a PLC program declares, with where each is located. */
export const ProgramSignals: Story = {
  args: { wire: { runtime: 'openplc', openplc: { program: 'files/plc/plc1.zip' } }, tab: 'Signals' },
};

/** The signals of a real device, written here: no file gives them. */
export const DeviceSignals: Story = {
  args: {
    wire: {
      runtime: 'plant',
      plant: { source: { case: 'device', value: 'mcu-a' }, sensors: ['level', 'flow'], actuators: ['valve'] },
    },
    tab: 'Signals',
  },
};

/** A container built from packages. */
export const Packages: Story = {
  args: {
    wire: {
      runtime: 'image',
      image: {
        source: { case: 'packages', value: { base: 'debian:12-slim', apt: ['nmap'], pip: ['scapy'] } },
      },
    },
    tab: 'Container',
  },
};

/** The model providers of an actor, which move up and down in the order they are tried. */
export const Providers: Story = {
  args: {
    wire: {
      runtime: 'image',
      actor: true,
      modelProviders: [
        { name: 'openai', model: 'gpt-5-mini', baseUrl: 'https://api.openai.com/v1', apiKey: 'stored' },
        { name: 'local', model: 'llama3.1', baseUrl: 'http://127.0.0.1:11434/v1', allowInsecureHttp: true },
      ],
    },
    tab: 'AI actor',
  },
};
