import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../components';
import { ActivityIcon } from '../../icons';
import { SAMPLE_MODEL } from './canvas/sampleModel';
import { useCanvas } from './canvas/useCanvas';
import { NODE_TYPE_DRAG } from './NodeLibrary';
import { NO_ACTIONS, SAMPLE_LIBRARY } from './sampleEditor';
import { SAMPLE_CHECK } from './problems/sampleProblems';
import { ScenarioEditor, type ScenarioEditorProps } from './ScenarioEditor';
import { withConfig } from './config/sampleConfig';
import type { LibraryType } from './types';

/** The frame driving a real engine; prints the node names so tests read the topology. */
function Frame(props: Partial<ScenarioEditorProps>) {
  const engine = useCanvas(SAMPLE_MODEL, 'swat-s1');
  return (
    <>
      <ScenarioEditor
        scenario={{ id: 'swat-s1', name: 'Water treatment, stage 1' }}
        save="saved"
        run={{ phase: 'stopped', record: false }}
        actions={NO_ACTIONS}
        library={SAMPLE_LIBRARY}
        terminalTabs={[]}
        engine={engine}
        {...props}
      />
      <output data-testid="names">{engine.model.nodes.map((n) => n.node.name).join(',')}</output>
      <output data-testid="buses">{engine.model.buses.map((b) => b.name).join(',')}</output>
    </>
  );
}

function renderFrame(props: Partial<ScenarioEditorProps> = {}) {
  return render(
    <MemoryRouter>
      <ToastProvider>
        <Frame {...props} />
      </ToastProvider>
    </MemoryRouter>,
  );
}

const names = () => screen.getByTestId('names').textContent.split(',');
const buses = () => screen.getByTestId('buses').textContent.split(',');

/** A CAN bus type: placing it adds a bus bar, not a node. */
const CAN_BUS: LibraryType = withConfig({
  id: 'can-bus',
  name: 'CAN Bus (ISO 11898)',
  category: 'field',
  icon: ActivityIcon,
  runtime: 'bus',
});

beforeEach(() => {
  localStorage.clear();
});

// It mounts the whole editor: slow under a loaded test run.
describe('ScenarioEditor with the canvas engine', { timeout: 15_000 }, () => {
  it('adds a node from a type card as one undo step', async () => {
    const user = userEvent.setup();
    renderFrame();
    await user.click(screen.getByRole('button', { name: 'OpenPLC' }));
    // jsdom does not name a closed popover: find the card by its label.
    const card = screen
      .getAllByRole('dialog', { hidden: true })
      .find((d) => d.getAttribute('aria-label') === 'OpenPLC');
    if (!card) throw new Error('no OpenPLC card');
    await user.click(within(card).getByRole('button', { name: 'Add to canvas', hidden: true }));
    expect(names()).toContain('openplc-1');
    await user.click(screen.getByRole('button', { name: 'Undo add of openplc-1' }));
    expect(names()).not.toContain('openplc-1');
  });

  it('places a type dropped from the library', () => {
    renderFrame();
    const data = new Map([[NODE_TYPE_DRAG, 'openplc']]);
    const dataTransfer = { types: [NODE_TYPE_DRAG], getData: (t: string) => data.get(t) ?? '' };
    const region = screen.getByRole('region', { name: 'Topology canvas' });
    fireEvent.dragOver(region, { dataTransfer });
    fireEvent.drop(region, { dataTransfer, clientX: 400, clientY: 300 });
    expect(names()).toContain('openplc-1');
  });

  it('places a bus type as a bus, not a node, named apart from both, as one undo step', async () => {
    const user = userEvent.setup();
    renderFrame({ library: [...SAMPLE_LIBRARY, CAN_BUS] });
    const data = new Map([[NODE_TYPE_DRAG, 'can-bus']]);
    const dataTransfer = { types: [NODE_TYPE_DRAG], getData: (t: string) => data.get(t) ?? '' };
    const region = screen.getByRole('region', { name: 'Topology canvas' });
    fireEvent.drop(region, { dataTransfer, clientX: 400, clientY: 300 });
    fireEvent.drop(region, { dataTransfer, clientX: 400, clientY: 500 });
    expect(buses()).toEqual(['can-a', 'can-bus-1', 'can-bus-2']);
    expect(names().some((n) => n.startsWith('can-bus'))).toBe(false);
    // The new bus is drawn as a bar with a label that opens its dialog.
    expect(screen.getByRole('button', { name: /^can-bus-1, CAN bus/ })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Undo add of can-bus-2' }));
    expect(buses()).toEqual(['can-a', 'can-bus-1']);
  });

  it('deletes a bus from its dialog', async () => {
    const user = userEvent.setup();
    renderFrame();
    await user.click(screen.getByRole('button', { name: /^can-a, CAN bus/ }));
    await user.click(screen.getByRole('button', { name: 'Delete bus' }));
    expect(buses()).toEqual(['']);
  });

  it('zooms the canvas from the bar', async () => {
    const user = userEvent.setup();
    renderFrame();
    await user.click(screen.getByRole('button', { name: 'Zoom in' }));
    expect(screen.getByRole('button', { name: 'Zoom 150%, reset to 100%' })).toBeTruthy();
  });

  it('counts the problems, and Deploy opens them instead of starting', async () => {
    const user = userEvent.setup();
    const onDeploy = vi.fn();
    renderFrame({ problems: SAMPLE_CHECK, actions: { ...NO_ACTIONS, onDeploy } });
    await user.click(screen.getByRole('button', { name: 'Deploy scenario' }));
    expect(onDeploy).not.toHaveBeenCalled();
    expect(screen.getByText('Fix these to deploy.')).toBeTruthy();
    expect(screen.getByRole('button', { name: '4 problems block the deploy, show them' })).toBeTruthy();
  });

  it('opens the bus dialog from a bus problem', async () => {
    const user = userEvent.setup();
    renderFrame({ problems: SAMPLE_CHECK });
    await user.click(screen.getByRole('button', { name: '4 problems block the deploy, show them' }));
    await user.click(screen.getByRole('button', { name: 'Configure can-a' }));
    expect(screen.getByRole('textbox', { name: 'Name', hidden: true })).toBeTruthy();
  });

  it('deploys when the check found nothing', async () => {
    const user = userEvent.setup();
    const onDeploy = vi.fn();
    renderFrame({ problems: { status: 'done', problems: [] }, actions: { ...NO_ACTIONS, onDeploy } });
    await user.click(screen.getByRole('button', { name: 'Deploy scenario' }));
    expect(onDeploy).toHaveBeenCalledOnce();
  });
});
