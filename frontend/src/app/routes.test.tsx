import { create } from '@bufbuild/protobuf';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { RouterProvider } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  GetConfigResponseSchema,
  ListDockerResourcesResponseSchema,
  ListObservedRunsResponseSchema,
  ListResponseSchema,
  Phase,
} from '../api/generated/heracles/v1/control_pb';
import {
  GetSessionResponseSchema,
  GitHubIntegrationState,
  GitHubSessionSchema,
} from '../api/generated/heracles/v1/github_pb';
import { ScenarioSchema } from '../api/generated/heracles/v1/topology_pb';
import {
  GetChapterResponseSchema,
  ListTutorialsResponseSchema,
} from '../api/generated/heracles/v1/tutorial_pb';

// The backend clients, answering with the messages of the contract: the pages run over the app's
// own calls and wiring.
const backend = vi.hoisted(() => ({
  control: { list: vi.fn(), listDockerResources: vi.fn(), getConfig: vi.fn(), listObservedRuns: vi.fn() },
  management: { listNodeTypes: vi.fn() },
  tutorials: { listTutorials: vi.fn(), getChapter: vi.fn(), getTemplate: vi.fn() },
  github: { getSession: vi.fn() },
}));
vi.mock('../api/client', async (real) => ({
  ...(await real<typeof import('../api/client')>()),
  controlClient: backend.control,
  managementClient: backend.management,
  tutorialClient: backend.tutorials,
  githubClient: backend.github,
}));
// A page that breaks as it shows.
vi.mock('../screens/docs/DocsRoute', () => ({
  DocsRoute: () => {
    throw new Error('the guide is broken');
  },
}));
// jsdom has no canvas for noVNC to draw a display on.
const openDisplay = vi.hoisted(() =>
  vi.fn(() => ({ focus: vi.fn(), close: vi.fn(), releaseKeys: vi.fn(), sendCtrlAltDel: vi.fn() })),
);
vi.mock('../api/display', () => ({ openDisplay }));

const { router } = await import('./routes');

/** The app at `path`. */
async function openAt(path: string) {
  await router.navigate(path);
  render(<RouterProvider router={router} />);
}

/** The heading of the page shown. */
const title = async (name: string) => screen.findByRole('heading', { level: 1, name });

/** The section the navigation marks as the one shown. */
const section = () =>
  within(screen.getByRole('navigation', { name: 'Main' })).getByRole('link', { current: 'page' }).textContent;

beforeEach(() => {
  backend.control.getConfig.mockResolvedValue(create(GetConfigResponseSchema));
  backend.github.getSession.mockResolvedValue(
    create(GetSessionResponseSchema, {
      session: create(GitHubSessionSchema, { integration: { state: GitHubIntegrationState.DISABLED } }),
    }),
  );
  backend.control.list.mockResolvedValue(
    create(ListResponseSchema, { summaries: [{ id: 'plant', name: 'Water plant', phase: Phase.STOPPED }] }),
  );
});

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

describe('the addresses of the app', () => {
  it('opens on the scenarios, which replace the bare address', async () => {
    await openAt('/');
    expect(await title('Scenarios')).toBeTruthy();
    expect(router.state.location.pathname).toBe('/scenarios');
    expect(await screen.findByText('Water plant')).toBeTruthy();
    expect(section()).toBe('Scenarios');
  });

  it('says that an unknown address is no page, and leads back to the scenarios', async () => {
    await openAt('/no/such/page');
    expect(await title('Page not found')).toBeTruthy();
    expect(screen.getByRole('navigation', { name: 'Main' })).toBeTruthy();
    await userEvent.click(screen.getByRole('link', { name: 'Go to scenarios' }));
    expect(await title('Scenarios')).toBeTruthy();
  });

  it('keeps the navigation when a page breaks, so another one can be opened', async () => {
    // React and the router report the error a page throws.
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    await openAt('/docs/guide');
    expect(await title('This page stopped working')).toBeTruthy();
    expect(screen.getByText(/the guide is broken/)).toBeTruthy();
    await userEvent.click(
      within(screen.getByRole('navigation', { name: 'Main' })).getByRole('link', { name: 'Scenarios' }),
    );
    expect(await title('Scenarios')).toBeTruthy();
  });

  it('gives the display of a vm the whole tab, without the navigation', async () => {
    await openAt('/scenarios/plant/nodes/hmi-1/display');
    await waitFor(() => {
      expect(openDisplay).toHaveBeenCalledWith('plant', 'hmi-1', expect.anything(), expect.anything());
    });
    expect(screen.queryByRole('navigation', { name: 'Main' })).toBeNull();
  });
});

describe('the pages on the backend', () => {
  const containers = [
    {
      id: 'c1',
      name: 'heracles-plant-plc',
      isHeracles: true,
      scenarioId: 'plant',
      node: 'plc',
      state: 'exited',
    },
  ];

  it('names the images of Heracles as the running configuration does', async () => {
    backend.control.listDockerResources.mockResolvedValue(create(ListDockerResourcesResponseSchema));
    backend.control.getConfig.mockResolvedValue(
      create(GetConfigResponseSchema, {
        config: {
          saved: { values: { 'deployment.images.network.image': 'mine/net:3' } },
          running: { values: { 'deployment.images.network.image': 'mine/net:2' } },
        },
      }),
    );
    await openAt('/docker?tab=images');
    expect(await screen.findByText('mine/net:2')).toBeTruthy();
  });

  it('shows the owner of a container by the name of its scenario', async () => {
    backend.control.listDockerResources.mockResolvedValue(
      create(ListDockerResourcesResponseSchema, { containers }),
    );
    await openAt('/docker');
    const owner = await screen.findByRole('link', { name: 'Water plant' });
    expect(owner.getAttribute('href')).toBe('/scenarios/plant');
  });

  it('shows the id of the scenario when the scenarios cannot be read', async () => {
    backend.control.list.mockRejectedValue(new Error('away'));
    backend.control.listDockerResources.mockResolvedValue(
      create(ListDockerResourcesResponseSchema, { containers }),
    );
    await openAt('/docker');
    expect(await screen.findByRole('link', { name: 'plant' })).toBeTruthy();
  });

  it('lists the observed runs under the name of their scenario', async () => {
    backend.control.listObservedRuns.mockResolvedValue(
      create(ListObservedRunsResponseSchema, { runs: [{ scenarioId: 'plant', runId: 'r1' }] }),
    );
    await openAt('/observed-runs');
    expect((await screen.findByRole('link', { name: 'Water plant' })).getAttribute('href')).toBe(
      '/scenarios/plant',
    );
  });

  it('reads the library of node types once, however often its pages are opened', async () => {
    backend.management.listNodeTypes.mockResolvedValue({ types: [] });
    await openAt('/my-nodes');
    expect(await title('My nodes')).toBeTruthy();
    await act(() => router.navigate('/scenarios'));
    expect(await title('Scenarios')).toBeTruthy();
    await act(() => router.navigate('/my-nodes'));
    expect(await title('My nodes')).toBeTruthy();
    expect(backend.management.listNodeTypes).toHaveBeenCalledTimes(1);
  });

  it('proposes an id that no scenario has for the template of a chapter', async () => {
    backend.tutorials.listTutorials.mockResolvedValue(
      create(ListTutorialsResponseSchema, {
        sections: [{ id: 'start', title: 'Start', chapters: [{ slug: 'loop', title: 'The loop' }] }],
      }),
    );
    backend.tutorials.getChapter.mockResolvedValue(
      create(GetChapterResponseSchema, {
        markdown: '# The loop\n\n```heracles-scenario\ntemplate: plant\n```\n',
      }),
    );
    backend.tutorials.getTemplate.mockResolvedValue(create(ScenarioSchema, { name: 'Plant' }));
    await openAt('/tutorials/loop');
    const card = await screen.findByRole('region', { name: 'Try it yourself' });
    await userEvent.click(await within(card).findByRole('button', { name: 'Try it yourself' }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByRole('textbox', { name: 'Name' })).toHaveProperty('value', 'Plant 2');
  });
});
