import { SAMPLE_MODEL } from './canvas/sampleModel';
import { useCanvas, type CanvasModel } from './canvas/useCanvas';
import { NO_ACTIONS, SAMPLE_HOST, SAMPLE_LIBRARY } from './sampleEditor';
import { ScenarioEditor, type ScenarioEditorProps } from './ScenarioEditor';

export interface SampleEditorProps extends Partial<Omit<ScenarioEditorProps, 'engine'>> {
  /** The topology the editor opens on. */
  model?: CanvasModel;
}

/** The editor on the sample topology, saved nowhere, for stories and tests. */
export function SampleEditor({ model = SAMPLE_MODEL, ...props }: SampleEditorProps) {
  const engine = useCanvas(model, 'swat-s1');
  return (
    <ScenarioEditor
      scenario={{ id: 'swat-s1', name: 'Water treatment, stage 1' }}
      save="saved"
      branch={{ name: 'main', changes: 2 }}
      run={{ phase: 'stopped', record: false }}
      actions={NO_ACTIONS}
      library={SAMPLE_LIBRARY}
      terminalTabs={[]}
      sampleHost={SAMPLE_HOST}
      engine={engine}
      {...props}
    />
  );
}
