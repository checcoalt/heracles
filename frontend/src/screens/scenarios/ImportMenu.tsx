import { Menu } from '../../components';
import { ArchiveIcon, FolderRepoIcon, GitHubLogo, RestoreIcon, UploadIcon } from '../../icons';

/** Where a scenario can come from. */
export type ImportKind = 'archive' | 'repository' | 'github' | 'restore';

/** The page's Import button: every place a scenario can come from. */
export function ImportMenu({ onChoose }: { onChoose: (kind: ImportKind) => void }) {
  return (
    <Menu
      label="Import"
      icon={UploadIcon}
      entries={[
        {
          kind: 'item',
          label: 'Archive',
          icon: ArchiveIcon,
          description: 'A .tar.gz exported from Heracles',
          onSelect: () => {
            onChoose('archive');
          },
        },
        {
          kind: 'item',
          label: 'Git repository on this machine',
          icon: FolderRepoIcon,
          description: 'A scenario folder in a local clone',
          onSelect: () => {
            onChoose('repository');
          },
        },
        {
          kind: 'item',
          label: 'GitHub',
          icon: GitHubLogo,
          description: 'A repository your account can read',
          onSelect: () => {
            onChoose('github');
          },
        },
        { kind: 'separator' },
        {
          kind: 'item',
          label: 'Restore a deleted scenario',
          icon: RestoreIcon,
          description: 'From the trash',
          onSelect: () => {
            onChoose('restore');
          },
        },
      ]}
    />
  );
}
