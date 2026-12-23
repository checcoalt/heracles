import type { Meta, StoryObj } from '@storybook/react';
import { useToast } from '../../../components';
import { CanvasBar } from '../CanvasBar';
import { TopologyCanvas } from './TopologyCanvas';
import { SAMPLE_PICTURES } from '../drawings/sampleDrawings';
import { SAMPLE_MODEL } from './sampleModel';
import { useCanvas } from './useCanvas';

const MODEL = SAMPLE_MODEL;

const VIEW = { grid: true, minimap: false, legend: false, resources: false, locked: false };

/** The canvas with the editor's canvas bar driving zoom, fit, undo and redo, as in the editor. */
function Playground({ locked, start = 1 }: { locked?: string; start?: number }) {
  const canvas = useCanvas(MODEL, 'swat-s1', start);
  const toast = useToast();
  return (
    <div
      style={{
        position: 'relative',
        width: '100%',
        height: '42rem',
        border: '1px solid var(--border-divider)',
      }}
    >
      <TopologyCanvas
        canvas={canvas}
        label="Topology of swat-s1"
        images={Object.keys(SAMPLE_PICTURES)}
        pictures={SAMPLE_PICTURES}
        locked={locked}
        onOpenNode={(name) => {
          toast({ tone: 'info', text: `Configure ${name}` });
        }}
        onNotice={(text) => {
          toast({ tone: 'success', text });
        }}
      />
      <div style={{ position: 'absolute', left: '50%', bottom: '1rem', transform: 'translateX(-50%)' }}>
        <CanvasBar
          libraryOpen={false}
          onToggleLibrary={() => undefined}
          compact={false}
          zoom={Math.round(canvas.viewport.zoom * 100)}
          onZoom={(percent) => {
            canvas.zoomTo(percent / 100);
          }}
          onFit={() => {
            canvas.fit();
          }}
          onUndo={canvas.undo}
          onRedo={canvas.redo}
          undoLabel={canvas.undoLabel}
          redoLabel={canvas.redoLabel}
          locked={locked}
          view={VIEW}
          onViewChange={() => undefined}
          draw={[]}
        />
      </div>
    </div>
  );
}

const meta = {
  title: 'Screens/Scenario editor/Canvas/TopologyCanvas',
  parameters: { layout: 'padded' },
} satisfies Meta;

export default meta;
type Story = StoryObj<typeof meta>;

/**
 * Drag on the empty canvas to select; Space and drag or the middle button pans; Ctrl and wheel
 * zooms. Drag a node (guides, equal gaps; Alt moves off the grid) or a pin to draw a link. Focus goes
 * through nodes and drawings with Page Down and Page Up; arrows move; Alt and arrows jump; L links;
 * Ctrl+C, V, D, Z.
 */
export const Editing: Story = { render: () => <Playground /> };

/** Under 60 percent nodes draw as symbols. */
export const FarZoom: Story = { render: () => <Playground start={0.5} /> };

/** Deployed: selection, navigation and zoom only; no moves, links or deletes. */
export const ReadOnly: Story = {
  render: () => <Playground locked="Stop the scenario to change the topology." />,
};
