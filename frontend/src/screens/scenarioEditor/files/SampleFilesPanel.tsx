import { FilesPanel } from './FilesPanel';
import { SAMPLE_CONTENTS, SAMPLE_FILES, SAMPLE_FOLDERS, SAMPLE_UPLOAD_LIMIT } from './sampleFiles';
import { useLocalFiles } from './useLocalFiles';

export interface SampleFilesPanelProps {
  /** The scenario is deployed: the editor says when the nodes see an edit. */
  deployed?: boolean;
}

/**
 * The Scenario files panel on the sample files, kept in this tab: what the editor shows until the
 * management API is wired. Downloads and "open the change" do nothing yet.
 */
export function SampleFilesPanel({ deployed = false }: SampleFilesPanelProps) {
  const local = useLocalFiles(SAMPLE_FILES, SAMPLE_FOLDERS, SAMPLE_CONTENTS);
  return (
    <FilesPanel
      {...local}
      deployed={deployed}
      maxUploadBytes={SAMPLE_UPLOAD_LIMIT}
      initial={{ open: ['files/plc'] }}
      onDownload={() => undefined}
      onShowChange={() => undefined}
    />
  );
}
