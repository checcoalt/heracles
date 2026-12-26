import { useNavigate } from 'react-router-dom';
import { useToast, type LogLine } from '../../components';
import { useOptionalGitHub } from '../../features/github';
import {
  DeleteDialog,
  DuplicateDialog,
  EditDetailsDialog,
  ExportDialog,
  ImportArchiveDialog,
  ImportGitHubDialog,
  ImportRepositoryDialog,
  LogDrawer,
  NewScenarioDialog,
  RestoreDialog,
  StopDialog,
  type ImportedScenario,
} from '../../features/scenarios/dialogs';
import type { Removal } from '../../features/scenarios/dialogs/Confirm';
import type { ImportCalls } from '../../features/scenarios/dialogs/repositories';
import { isDeployed } from '../../features/scenarios/phase';
import type { ScenarioSummary } from '../../features/scenarios/types';
import { count } from '../../format/plural';
import type { ImportKind } from './ImportMenu';

/**
 * Which dialog is open, and for which scenario. Edit holds the scenario as it was opened: its write
 * carries that revision, so a change made elsewhere meanwhile is refused, not overwritten.
 */
export type OpenDialog =
  | { kind: 'new' | ImportKind }
  | { kind: 'edit'; scenario: ScenarioSummary }
  | { kind: 'duplicate' | 'export' | 'delete' | 'stop' | 'log'; id: string };

/** What the dialogs do on the backend; a rejection is shown in the dialog, which stays open. */
export interface DialogCalls {
  /** Creates an empty scenario. */
  create: (s: { id: string; name: string; description: string; icon: string }) => Promise<void>;
  /** Saves a scenario's description and icon, at the revision given. */
  edit: (s: ScenarioSummary, v: { description: string; icon: string }) => Promise<unknown>;
  /** Copies a scenario under a new id and name. */
  duplicate: (id: string, copy: { id: string; name: string }) => Promise<void>;
  /** Reads what deleting a scenario would lose. */
  inspectRemoval: (id: string) => Promise<Removal>;
  /** Moves a scenario to the trash at the revision confirmed. */
  remove: (id: string, revision: string) => Promise<void>;
  /** Downloads a scenario as an archive. */
  exportArchive: (id: string, includeSecrets: boolean) => Promise<void>;
  /** Stops a scenario and removes its nodes; cancels a deploy that is starting. */
  stop: (id: string) => Promise<void>;
  /** Reads the log of a scenario's last deploy (DownloadDeployLog). */
  deployLog: (id: string) => Promise<readonly LogLine[] | undefined>;
  /** Saves a deploy log as a file. */
  saveDeployLog: (id: string, log: readonly LogLine[]) => void;
  /** The imports: an archive, a local repository, GitHub, the trash. */
  imports: ImportCalls;
}

export interface ScenarioDialogsProps {
  open: OpenDialog;
  onClose: () => void;
  /** The scenarios of the list, as last read. */
  scenarios: readonly ScenarioSummary[];
  calls: DialogCalls;
  /** An action changed the scenarios: the list reads them again. */
  onChanged: () => void;
}

/** The dialog the page has open. Each does its action, closes, has the list read again and says so. */
export function ScenarioDialogs({ open, onClose, scenarios, calls, onChanged }: ScenarioDialogsProps) {
  const taken = new Set(scenarios.map((s) => s.id));
  const navigate = useNavigate();
  const toast = useToast();
  const github = useOptionalGitHub();
  const dialog = { open: true, onClose };
  const openScenario = (id: string) => ({
    label: 'Open',
    onClick: () => {
      void navigate(`/scenarios/${id}`);
    },
  });
  /** The action went through. */
  const done = () => {
    onClose();
    onChanged();
  };
  const onImported = ({ id, name, how, ignored = [] }: ImportedScenario) => {
    done();
    const text = {
      imported: `Imported ${name} as ${id}.`,
      replaced: `Replaced ${id} with the imported scenario.`,
      restored: `Restored ${id}.`,
    };
    toast({
      tone: 'success',
      text: text[how],
      ...(ignored.length > 0 && {
        detail: `Left out ${count(ignored.length, 'file')} macOS added to the archive: ${ignored.join(', ')}.`,
      }),
      action: openScenario(id),
    });
  };
  const importing = { ...dialog, taken, onImported, calls: calls.imports };

  switch (open.kind) {
    case 'new':
      return (
        <NewScenarioDialog
          {...dialog}
          taken={taken}
          onCreated={async (v) => {
            await calls.create(v);
            done();
            toast({ tone: 'success', text: `Created ${v.name}.`, action: openScenario(v.id) });
          }}
        />
      );
    case 'archive':
      return <ImportArchiveDialog {...importing} />;
    case 'repository':
      return <ImportRepositoryDialog {...importing} inspect={calls.inspectRemoval} />;
    case 'github':
      return (
        <ImportGitHubDialog
          {...importing}
          inspect={calls.inspectRemoval}
          signedIn={github === null || github.session.status === 'authorized'}
          onSignIn={() => {
            github?.signIn();
          }}
        />
      );
    case 'restore':
      return <RestoreDialog {...importing} />;
    case 'edit':
      return (
        <EditDetailsDialog
          {...dialog}
          scenario={open.scenario}
          iconId={open.scenario.icon ?? ''}
          onSaved={async ({ name, description, icon }) => {
            await calls.edit(open.scenario, { description, icon });
            done();
            toast({ text: `Saved the details of ${name}.` });
          }}
        />
      );
  }

  // The others act on the scenario as it is now; one deleted meanwhile takes its dialog with it.
  const scenario = scenarios.find((s) => s.id === open.id);
  if (!scenario) return null;
  const { id, name } = scenario;
  switch (open.kind) {
    case 'duplicate':
      return (
        <DuplicateDialog
          {...dialog}
          scenario={scenario}
          taken={taken}
          onDuplicated={async (copy) => {
            await calls.duplicate(id, copy);
            done();
            toast({
              tone: 'success',
              text: `Duplicated ${name} as ${copy.id}.`,
              action: openScenario(copy.id),
            });
          }}
        />
      );
    case 'export':
      return (
        <ExportDialog
          {...dialog}
          scenario={scenario}
          onExported={async (file, includeSecrets) => {
            await calls.exportArchive(id, includeSecrets);
            onClose();
            toast({ tone: 'success', text: `Exported ${file}.`, detail: 'It is in your downloads folder.' });
          }}
        />
      );
    case 'delete':
      return (
        <DeleteDialog
          {...dialog}
          scenario={scenario}
          inspect={calls.inspectRemoval}
          onDeleted={async (revision) => {
            // The backend deletes only what is not deployed: a live scenario is stopped first.
            if (isDeployed(scenario.phase)) await calls.stop(id);
            await calls.remove(id, revision);
            done();
            toast({
              tone: 'success',
              text: `Deleted ${name}.`,
              detail: 'Restore it from Import, Restore a deleted scenario.',
            });
          }}
        />
      );
    case 'stop':
      return (
        <StopDialog
          {...dialog}
          scenario={scenario}
          onStopped={async () => {
            await calls.stop(id);
            done();
            toast({ text: `Stopped ${name}.` });
          }}
        />
      );
    case 'log':
      return (
        <LogDrawer
          {...dialog}
          scenario={scenario}
          load={calls.deployLog}
          onDownload={(log) => {
            calls.saveDeployLog(id, log);
          }}
        />
      );
  }
}
