import type { Decorator, Meta, StoryObj } from '@storybook/react';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { SampleGitHubProvider, mockSession } from '../../features/github';
import { sampleBackend } from './sampleBackend';
import { SAMPLE_CONFIG, SAMPLE_CONFIG_IN_SYNC, SAMPLE_CONFIG_PIN_ERROR } from './sampleConfig';
import { SettingsPage } from './SettingsPage';
import { ConfigRejectedError, type ConfigSnapshot } from './types';

/** A data router at the story's path, so the leave guard works; width caps the window when set. */
const withRouter: Decorator = (Story, context) => {
  const path = (context.parameters.path as string | undefined) ?? '/settings/deployment';
  const width = context.parameters.width as string | undefined;
  // The theme chooser applies the saved theme on mount: save the toolbar's, so the story keeps it.
  const theme = context.globals.theme as string | undefined;
  if (theme && theme !== 'all') localStorage.setItem('heracles.theme', theme);
  const router = createMemoryRouter([{ path: '/settings/:group?', element: <Story /> }], {
    initialEntries: [path],
  });
  return (
    <SampleGitHubProvider initial={mockSession('authorized')}>
      <div
        style={width ? { width, height: '100vh', overflow: 'auto' } : { height: '100vh', overflow: 'auto' }}
      >
        <RouterProvider router={router} />
      </div>
    </SampleGitHubProvider>
  );
};

const meta = {
  title: 'Screens/Settings/SettingsPage',
  component: SettingsPage,
  parameters: { layout: 'fullscreen' },
  decorators: [withRouter],
} satisfies Meta<typeof SettingsPage>;

export default meta;
type Story = StoryObj<typeof meta>;

/** A fresh in-memory backend per story. */
const backend = (s: ConfigSnapshot = SAMPLE_CONFIG) => sampleBackend(s);

/** Deployment, with two saved changes waiting for a restart and one pin overridden. */
export const Default: Story = { args: backend() };

/** Saved and running agree: no restart Banner. */
export const InSync: Story = { args: backend(SAMPLE_CONFIG_IN_SYNC) };

/** Browser preferences and the web interface timings. */
export const Interface: Story = { args: backend(), parameters: { path: '/settings/interface' } };

/** Ports and devices of this host. */
export const Hardware: Story = { args: backend(), parameters: { path: '/settings/hardware' } };

/** Version control, the connected GitHub account and the GitHub App. */
export const GitHub: Story = { args: backend(), parameters: { path: '/settings/vcs' } };

/** The OpenPLC Dockerfile could not be read: its panel shows why. */
export const PinUnreadable: Story = { args: backend(SAMPLE_CONFIG_PIN_ERROR) };

/** The first answer has not come: placeholders after a second. */
export const Loading: Story = {
  args: { ...backend(), load: () => new Promise<ConfigSnapshot>(() => undefined) },
};

/** The backend does not answer; browser preferences still work. */
export const BackendUnreachable: Story = {
  args: { ...backend(), load: () => Promise.reject(new Error('connection refused.')) },
  parameters: { path: '/settings/interface' },
};

/** Every save is refused, naming api.address: change it on Server, then Save. */
export const SaveRefused: Story = {
  args: {
    load: backend().load,
    save: () =>
      Promise.reject(
        new ConfigRejectedError(
          'api.address: "heracles.local:8080" must be an IP literal or an empty host.',
          'api.address',
        ),
      ),
  },
  parameters: { path: '/settings/server' },
};

/** Save never answers: change a value, then Save, to see the bar busy. */
export const Saving: Story = {
  args: { load: backend().load, save: () => new Promise<ConfigSnapshot>(() => undefined) },
};

/** A medium window: the search and a Section select replace the navigation pane. */
export const Medium: Story = { args: backend(), parameters: { width: '760px' } };

/** A compact window. */
export const Compact: Story = { args: backend(), parameters: { width: '400px', path: '/settings/hardware' } };
