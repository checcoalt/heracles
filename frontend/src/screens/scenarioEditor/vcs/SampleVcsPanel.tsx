import { AHEAD_WITH_CHANGES, NOT_LINKED } from './sampleVcs';
import { useLocalVcs } from './useLocalVcs';
import { VersionControlPanel } from './VersionControlPanel';

export interface SampleVcsPanelProps {
  /** "owner/name" when the scenario is linked to GitHub; otherwise it starts not linked. */
  github?: string;
  scenario: string;
}

/**
 * The Version control panel on sample data, kept in this tab: what the editor shows until the
 * version control API is wired.
 */
export function SampleVcsPanel({ github, scenario }: SampleVcsPanelProps) {
  const local = useLocalVcs(
    github
      ? {
          ...AHEAD_WITH_CHANGES,
          scenario,
          ...(AHEAD_WITH_CHANGES.remote
            ? { remote: { ...AHEAD_WITH_CHANGES.remote, repository: github } }
            : {}),
        }
      : { ...NOT_LINKED, scenario },
  );
  return <VersionControlPanel {...local} />;
}
