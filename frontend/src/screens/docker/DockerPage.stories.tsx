import type { Meta, StoryObj } from '@storybook/react';
import { MemoryRouter } from 'react-router-dom';
import { DockerPage } from './DockerPage';
import { EMPTY_INVENTORY, SAMPLE_INVENTORY, sampleDockerCalls } from './sampleInventory';
import { DockerUnreachableError, type DockerInventory } from './types';

const meta = {
  title: 'Screens/Docker/DockerPage',
  component: DockerPage,
  parameters: { layout: 'fullscreen' },
  // The page has no calls of its own: every story starts from the stand-in ones.
  args: sampleDockerCalls(),
  decorators: [
    (S) => (
      <MemoryRouter initialEntries={['/docker']}>
        <S />
      </MemoryRouter>
    ),
  ],
} satisfies Meta<typeof DockerPage>;

export default meta;
type Story = StoryObj<typeof meta>;

/** A running scenario, the leftovers of a stopped one, and other tools' resources. */
export const Default: Story = {};

/** The first listing has not come back yet: placeholders after a second. */
export const Loading: Story = { args: { load: () => new Promise<DockerInventory>(() => undefined) } };

/** Docker holds nothing but its own networks. */
export const Empty: Story = { args: sampleDockerCalls(EMPTY_INVENTORY) };

/** The backend answers but the daemon does not. */
export const DockerUnreachable: Story = {
  args: {
    load: () => Promise.reject(new DockerUnreachableError('permission denied on /var/run/docker.sock.')),
  },
};

/** The backend itself does not answer. */
export const BackendUnreachable: Story = {
  args: { load: () => Promise.reject(new Error('the connection to 127.0.0.1:8080 was refused.')) },
};

/** Removals and prunes fail, to show how each reports it. */
export const ActionsFail: Story = {
  args: {
    load: () => Promise.resolve(SAMPLE_INVENTORY),
    remove: () => Promise.reject(new Error('Docker refused: the container is being removed already.')),
    prune: (kind) =>
      kind === 'buildCache'
        ? Promise.reject(new Error('Docker refused: a build is running. Prune the build cache when it ends.'))
        : Promise.resolve({ deleted: 3, reclaimedBytes: 1024 ** 3 }),
  },
};
