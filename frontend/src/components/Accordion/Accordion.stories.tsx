import type { Meta, StoryObj } from '@storybook/react';
import { Accordion } from './Accordion';

const meta = {
  title: 'Navigation/Accordion',
  component: Accordion,
  args: {
    expandAll: true,
    defaultOpen: ['general'],
    sections: [
      {
        id: 'general',
        title: 'General',
        aside: 'openplc:3.1',
        children: <p>Name, image and description of the node.</p>,
      },
      {
        id: 'network',
        title: 'Network',
        aside: '1 interface',
        children: <p>eth0 on control-net, 10.0.1.10/24.</p>,
      },
      {
        id: 'signals',
        title: 'Signals',
        aside: '12 signals',
        children: <p>12 signals mapped to Modbus registers 0 to 11.</p>,
      },
    ],
  },
  argTypes: { sections: { control: false } },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '36rem' }}>
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof Accordion>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};
export const AllOpen: Story = { args: { defaultOpen: ['general', 'network', 'signals'] } };
/** After submit: sections with errors open and count them in their header. */
export const WithErrors: Story = {
  args: {
    defaultOpen: [],
    sections: [
      {
        id: 'general',
        title: 'General',
        aside: 'openplc:3.1',
        children: <p>Name, image and description.</p>,
      },
      {
        id: 'network',
        title: 'Network',
        aside: '1 interface',
        errors: 2,
        children: <p>Two addresses are not valid.</p>,
      },
      {
        id: 'signals',
        title: 'A long section title that wraps onto a second line in a narrow container',
        aside: '12 signals',
        children: <p>12 signals.</p>,
      },
    ],
  },
};

/** A page made of sections: one framed box, heading-sized titles, descriptions that stay visible. */
/** Page sections, as in the tutorials catalog: heading, description under it, summary on the right. */
export const Section: Story = {
  args: {
    variant: 'section',
    expandAll: false,
    defaultOpen: ['getting-started'],
    sections: [
      {
        id: 'getting-started',
        title: 'Getting Started',
        description: 'One scenario grown chapter by chapter, from a single process to a monitored loop.',
        aside: '2 of 6 done',
        children: <p>The six chapters, as a path.</p>,
      },
      {
        id: 'protocols',
        title: 'Industrial Protocols with a title long enough to wrap in a narrow window',
        description: 'Modbus, OPC UA, EtherNet/IP, IEC 61850 and CANopen, each on the same tank.',
        aside: '0 of 6 done',
        children: <p>The six chapters.</p>,
      },
    ],
  },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '56rem' }}>
        <Story />
      </div>
    ),
  ],
};

/** Sections that describe themselves: the line under the title stays visible when closed. */
/** Configured items: title in code font, a kind tag, and the summary on one line. */
export const CardWithTags: Story = {
  args: {
    variant: 'card',
    expandAll: false,
    defaultOpen: ['eth0'],
    sections: [
      {
        id: 'eth0',
        title: 'eth0',
        tag: 'Ethernet',
        aside: '10.0.1.10/24 on plant-lan, gateway 10.0.1.1',
        children: <p>The interface fields.</p>,
      },
      {
        id: 'wlan0',
        title: 'wlan0',
        tag: 'Wi-Fi radio',
        aside: 'Mesh point on channel 6, WPA3, a summary long enough to end with an ellipsis here',
        children: <p>The radio fields.</p>,
      },
      {
        id: 'modbus',
        title: 'modbus-tcp',
        tag: 'server',
        aside: 'Port 502, 12 registers',
        errors: 2,
        children: <p>The protocol fields.</p>,
      },
    ],
  },
  decorators: [
    (Story) => (
      <div style={{ maxWidth: '40rem' }}>
        <Story />
      </div>
    ),
  ],
};

export const WithDescriptions: Story = {
  args: {
    expandAll: false,
    defaultOpen: [],
    sections: [
      {
        id: 'getting-started',
        title: 'Getting Started',
        description: 'One scenario grown chapter by chapter, from a single process to a monitored loop.',
        aside: '2 of 6 done',
        children: <p>The six chapters, as a path.</p>,
      },
      {
        id: 'processes',
        title: 'Processes and Control Logic',
        description: 'Plant models, PLC programs and how they meet through signals.',
        aside: '0 of 5 done',
        children: <p>The five chapters.</p>,
      },
    ],
  },
};

/** A narrow tool panel: one-line titles at label size, tight rows, no body indent. */
export const Compact: Story = {
  args: {
    variant: 'compact',
    expandAll: false,
    defaultOpen: ['control'],
    sections: [
      { id: 'control', title: 'Control', aside: '2', children: <p>OpenPLC, Modbus PLC</p> },
      { id: 'network', title: 'Network', aside: '3', children: <p>Router, Switch, Access point</p> },
    ],
  },
  decorators: [
    (S) => (
      <div style={{ width: '16rem' }}>
        <S />
      </div>
    ),
  ],
};
