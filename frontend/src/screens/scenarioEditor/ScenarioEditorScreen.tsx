import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Link, useBlocker, useNavigate, useSearchParams } from 'react-router-dom';
import { Banner, Button, useToast } from '../../components';
import { DuplicateDialog, EditDetailsDialog, ExportDialog } from '../../features/scenarios/dialogs';
import type { ScenarioDetails, ScenarioRef, ScenarioSummary } from '../../features/scenarios/types';
import { isDeployed } from '../../features/scenarios/phase';
import { ScenarioEditor } from './ScenarioEditor';
import { useEditorRun } from './useEditorRun';
import { useNodeOps } from './useNodeOps';
import { useNodeTerminal } from './terminal/useNodeTerminal';
import type { RunCalls } from '../../api/run';
import type { ShellConnector } from './terminal/types';
import { useScenarioSync } from './useScenarioSync';
import { useCanvas } from './canvas/useCanvas';
import { NodeSourcesContext } from './config/configContext';
import { withSignals, type OpenScenario } from '../../api/topology';
import { oneAtATime } from '../../api/oneAtATime';
import { SignalsNotice } from './SignalsNotice';
import type { NodeType } from '../../api/generated/heracles/v1/topology_pb';
import { downloading } from '../../format/downloading';
import { errorMessage } from '../../format/errorMessage';
import type { LibraryType } from './types';
import { FilesPanel } from './files/FilesPanel';
import { usePictures } from './files/usePictures';
import { useScenarioFiles } from './files/useScenarioFiles';
import { diagnosticsApi } from '../../api/diagnostics';
import { fileUsers } from '../../api/fileUsers';
import { scenarioFilesApi } from '../../api/scenarioFiles';
import { LeaveDialog } from '../../features/leave/LeaveDialog';
import { useUnloadWarning } from '../../features/leave/useUnloadWarning';
import { scenarioVcsApi } from '../../api/vcs';
import { useVcs } from './vcs/useVcs';
import { VersionControlPanel } from './vcs/VersionControlPanel';
import { FileChangeDialog } from './vcs/FileChangeDialog';
import { usePageTitle } from '../../hooks/usePageTitle';
import { useResource } from '../../hooks/useResource';

export interface ScenarioEditorScreenProps {
  /** The scenario as opened: its canvas, library and run, and how the canvas stays in sync. */
  opened: OpenScenario;
  /** The run and node calls: runApi, or sampleRunCalls() in stories and tests. */
  runCalls: RunCalls;
  /** Opens node shells: shellConnector(scenario.id), or fakeShell in stories and tests. */
  connectShell: ShellConnector;
  /** Reads the scenario again: a branch switch, a pull or a link replaced its sources. */
  onReload: () => void;
  /** The More menu's scenario calls: scenariosApi, or sampleScenarioCalls() in stories and tests. */
  manage: ScenarioManageCalls;
}

/** The calls behind Edit details, Duplicate and Export archive in the editor's More menu. */
export interface ScenarioManageCalls {
  /** Lists the scenarios, for the ids a duplicate cannot take. */
  load: () => Promise<readonly ScenarioSummary[]>;
  /** Saves the description and the icon at `s.revision`; resolves to the revision it produced. */
  edit: (s: ScenarioRef, v: { description: string; icon: string }) => Promise<unknown>;
  /** Copies the scenario as it is saved under a new id and name. */
  duplicate: (id: string, copy: { id: string; name: string }) => Promise<void>;
  /** Downloads the scenario as an archive, with its secrets only when asked. */
  exportArchive: (id: string, includeSecrets: boolean) => void;
}

/**
 * The editor at /scenarios/:id. The canvas, the library, the files and the run come from the
 * backend. The canvas is saved as it changes and stays in sync with other clients: their saves
 * are merged in as they happen, and a save that meets one merges it instead of refusing.
 */
export function ScenarioEditorScreen({
  opened,
  runCalls,
  connectShell,
  onReload,
  manage,
}: ScenarioEditorScreenProps) {
  const navigate = useNavigate();
  // "?panel=problems" opens the editor on its Problems, as a refused deploy elsewhere offers.
  const [search] = useSearchParams();
  const startPanel = search.get('panel') === 'problems' ? 'problems' : undefined;
  const toast = useToast();
  const [scenario, setScenario] = useState(opened.scenario);
  const [library, setLibrary] = useState<readonly LibraryType[]>(opened.library);
  /**
   * Saves a type that came with the scenario to My nodes, and offers it in the library. The files it
   * names stay in this scenario.
   */
  const saveType = async (type: NodeType) => {
    try {
      const saved = await opened.saveType(type);
      if (saved) setLibrary((l) => [...l, saved]);
      const files = [...fileUsers(type.node ? [type.node] : [], []).keys()];
      toast({
        tone: 'success',
        text: `Saved ${saved?.name ?? type.id} to My nodes`,
        ...(files.length > 0 && { detail: `A scenario that uses it needs ${files.join(', ')}.` }),
      });
    } catch (e) {
      toast({ tone: 'danger', text: `Could not save ${type.id} to My nodes.`, detail: errorMessage(e) });
    }
  };
  const engine = useCanvas(opened.model, scenario.id);
  // The signals are drawn over the canvas's own model, so when they arrive the user's edits, their
  // undo steps and the saves are left as they are.
  const signals = useResource(useMemo(() => oneAtATime(opened.signals), [opened.signals]));
  const shown = useMemo(
    () => (signals.data ? withSignals(engine.model, signals.data) : engine.model),
    [engine.model, signals.data],
  );
  const filesApi = useMemo(
    () => scenarioFilesApi(scenario.id, opened.revisions),
    [scenario.id, opened.revisions],
  );
  // The canvas's own save, which starts below.
  const settleCanvas = useRef<() => Promise<string | undefined>>(() => Promise.resolve(undefined));
  /** Saves the canvas; rejects with the reason when it cannot be. */
  const saveCanvas = useCallback(async () => {
    const unsaved = await settleCanvas.current();
    if (unsaved) throw new Error(`The canvas has to be saved first, and it could not be: ${unsaved}`);
  }, []);
  const scenarioFiles = useScenarioFiles(filesApi, saveCanvas);
  const { nodes, drawings } = engine.model;
  const users = useMemo(
    () =>
      fileUsers(
        nodes.map((n) => n.node.wire),
        drawings,
      ),
    [nodes, drawings],
  );
  const pictures = usePictures(filesApi.download, engine.model.drawings);
  const vcsCalls = useMemo(
    () => scenarioVcsApi(scenario.id, opened.revisions),
    [scenario.id, opened.revisions],
  );
  const vcs = useVcs(vcsCalls, saveCanvas, {
    // A branch switch, pull or link that replaced the sources makes everything shown stale.
    onSourcesChange: (c) => {
      if (c.replaced) onReload();
    },
  });
  const autosave = useScenarioSync(opened, engine, () => {
    scenarioFiles.panel.onRetry?.();
    vcs.refresh();
  });
  const canvasSaved = autosave.save === 'saved';
  // The Git letters and the signals follow what this tab saves: the canvas, or a file.
  const { refresh: refreshVcs } = vcs;
  const { reload: rereadSignals } = signals;
  const { files: listed, loading: listing } = scenarioFiles.panel;
  // Until a save, the signals read at the opening are those of what is on screen.
  const savedSinceOpening = useRef(false);
  useEffect(() => {
    if (!canvasSaved) savedSinceOpening.current = true;
    if (!canvasSaved || listing) return;
    refreshVcs();
    if (savedSinceOpening.current) rereadSignals();
    savedSinceOpening.current = true;
  }, [canvasSaved, listed, listing, refreshVcs, rereadSignals]);
  // The file whose change is open, from its Git letter in the Files panel.
  const [changeOf, setChangeOf] = useState<string>();
  const readChange = useCallback(() => vcsCalls.diffFile(changeOf ?? ''), [vcsCalls, changeOf]);
  // Moving to another page saves the canvas first, and asks only about what cannot be saved.
  const unsavedFiles = Object.keys(scenarioFiles.buffers).length > 0;
  const unsaved = !canvasSaved || unsavedFiles;
  useUnloadWarning(unsaved);
  const blocker = useBlocker(
    ({ currentLocation, nextLocation }) => unsaved && currentLocation.pathname !== nextLocation.pathname,
  );
  const leaving = blocker.state === 'blocked';
  const { settle } = autosave;
  useEffect(() => {
    settleCanvas.current = settle;
  }, [settle]);
  useEffect(() => {
    if (leaving) void settle();
  }, [leaving, settle]);
  useEffect(() => {
    if (blocker.state === 'blocked' && !unsaved) blocker.proceed();
  }, [blocker, unsaved]);
  const [open, setOpen] = useState<'details' | 'duplicate' | 'export'>();
  // The run, its problems and its Deploy and Build logs, through ControlService.
  const editorRun = useEditorRun({
    scenario: scenario.id,
    calls: runCalls,
    initial: opened.run,
    // A deploy or build runs what is on screen: the canvas is saved first.
    revision: async () => {
      await saveCanvas();
      return opened.revision();
    },
    nodeCount: engine.model.nodes.length,
    actorNode: engine.model.nodes.find((n) => n.node.wire.actor)?.node.name,
    saved: canvasSaved,
    notify: toast,
  });
  const { run } = editorRun;
  const readSignals = useCallback(
    (signal: AbortSignal) => runCalls.readSignals(scenario.id, signal),
    [runCalls, scenario.id],
  );
  const ops = useNodeOps({
    scenario: scenario.id,
    calls: runCalls,
    phase: run.phase,
    nodes: editorRun.nodes,
    refresh: editorRun.refresh,
    notify: toast,
  });
  // Node logs and shells open as terminal tabs beside the Deploy and Build logs.
  const terminal = useNodeTerminal(scenario.id, editorRun.tabs, runCalls.logs, ops.running);
  // What the actors say is read from the run that is recorded, or was last.
  const { runId } = editorRun;
  const { readRunFile } = runCalls;
  const readRun = useCallback(
    (path: string, offset: number) => readRunFile(scenario.id, runId ?? '', path, offset),
    [readRunFile, scenario.id, runId],
  );
  const conversation = {
    run: `${scenario.id}/${runId ?? ''}`,
    read: readRun,
    live: isDeployed(run.phase),
    action: (
      <Link to={`/observed-runs/${encodeURIComponent(scenario.id)}/${runId ?? ''}?tab=conversation`}>
        Open the run
      </Link>
    ),
  };
  // The tab names the scenario; the next page sets its own title, so nothing is restored.
  usePageTitle(scenario.name || scenario.id);
  const close = () => {
    setOpen(undefined);
  };
  return (
    <>
      <NodeSourcesContext value={{ fileCalls: scenarioFiles.panel, signals }}>
        <ScenarioEditor
          key={scenario.id}
          scenario={{ id: scenario.id, name: scenario.name }}
          save={autosave.save}
          online={autosave.problem?.kind !== 'offline'}
          notice={<SaveNotice autosave={autosave} />}
          cornerNotice={<SignalsNotice signals={signals} />}
          {...(vcs.branch ? { branch: vcs.branch } : {})}
          run={run}
          actions={{ ...editorRun.actions, onRetryConnection: autosave.retry }}
          problems={editorRun.problems}
          onRetryCheck={editorRun.onRetryCheck}
          library={library}
          onSaveType={(type) => {
            void saveType(type);
          }}
          terminalTabs={terminal.tabs}
          terminalNodes={engine.model.nodes.map((n) => ({
            name: n.node.name,
            running: ops.running(n.node.name),
            actor: n.node.wire.actor,
            vm: n.node.wire.runtime === 'vm',
          }))}
          onOpenTerminalTab={terminal.onOpenTab}
          onCloseTerminalTab={terminal.onCloseTab}
          onShowTerminalTabs={terminal.onShowTabs}
          connectShell={connectShell}
          readSignals={readSignals}
          liveLinks={editorRun.links}
          onConditionLink={async (a, change) => {
            await runCalls.conditionLink(scenario.id, a, change);
            await editorRun.refresh();
          }}
          {...(runId && { conversation })}
          onStopNode={ops.onStopNode}
          onStartNode={ops.onStartNode}
          onRestartNode={ops.onRestartNode}
          onResetNode={ops.onResetNode}
          engine={{ ...engine, model: shown }}
          snapshots={ops.snapshots}
          onDownloadLogs={ops.onDownloadLogs}
          files={scenarioFiles.paths}
          pictures={pictures}
          sampleHost={diagnosticsApi.sampleHost}
          protocolLibrary={opened.protocols}
          runtimeOf={ops.runtimeOf}
          onMore={(a) => {
            if (a === 'details' || a === 'duplicate' || a === 'export') setOpen(a);
          }}
          panels={{
            files: (
              <FilesPanel
                {...scenarioFiles.panel}
                files={scenarioFiles.panel.files.map((f) => {
                  const git = vcs.gitMarks.get(f.path);
                  return { ...f, users: users.get(f.path) ?? [], ...(git && { git }) };
                })}
                deployed={isDeployed(run.phase)}
                onShowChange={setChangeOf}
              />
            ),
            vcs: <VersionControlPanel {...vcs.panel} />,
          }}
          {...(startPanel && { initial: { panel: startPanel } })}
        />
      </NodeSourcesContext>
      <LeaveDialog
        open={leaving && (autosave.problem !== undefined || unsavedFiles)}
        subject={scenario.name || scenario.id}
        onStay={() => {
          blocker.reset?.();
        }}
        onDiscard={() => {
          blocker.proceed?.();
        }}
      />
      {changeOf !== undefined && (
        <FileChangeDialog
          path={changeOf}
          load={readChange}
          onClose={() => {
            setChangeOf(undefined);
          }}
        />
      )}
      {open === 'details' && (
        <EditDetailsDialog
          open
          onClose={close}
          scenario={scenario}
          iconId={scenario.icon ?? ''}
          onSaved={async (v) => {
            const details = { description: v.description, icon: v.icon };
            // A write of this tab like a canvas save: the canvas then saves at the revision it made.
            await opened.revisions.write(await opened.revision(), async (expected) => {
              const made = await manage.edit({ id: scenario.id, revision: expected }, details);
              return typeof made === 'string' ? made : expected;
            });
            close();
            setScenario((s) => ({ ...s, ...details }));
            toast({ text: `Saved the details of ${scenario.name}.` });
          }}
        />
      )}
      {open === 'duplicate' && (
        <EditorDuplicate
          scenario={scenario}
          manage={manage}
          saved={saveCanvas}
          onClose={close}
          onDuplicated={(copy) => {
            close();
            toast({
              tone: 'success',
              text: `Duplicated ${scenario.name} as ${copy.id}.`,
              action: {
                label: 'Open',
                onClick: () => {
                  void navigate(`/scenarios/${copy.id}`);
                },
              },
            });
          }}
        />
      )}
      {open === 'export' && (
        <ExportDialog
          open
          onClose={close}
          scenario={scenario}
          onExported={async (file, includeSecrets) => {
            await saveCanvas();
            manage.exportArchive(scenario.id, includeSecrets);
            close();
            toast({ text: downloading(file) });
          }}
        />
      )}
    </>
  );
}

/** Duplicate from the editor: the ids already taken are read when it opens. */
function EditorDuplicate({
  scenario,
  manage,
  saved,
  onClose,
  onDuplicated,
}: {
  scenario: ScenarioDetails;
  manage: ScenarioManageCalls;
  /** Saves what the canvas still holds, so the copy has it. */
  saved: () => Promise<unknown>;
  onClose: () => void;
  onDuplicated: (copy: { id: string; name: string }) => void;
}) {
  const list = useResource(manage.load);
  const taken = useMemo(() => new Set((list.data ?? []).map((s) => s.id)), [list.data]);
  return (
    <DuplicateDialog
      open
      onClose={onClose}
      scenario={scenario}
      taken={taken}
      onDuplicated={async (copy) => {
        await saved();
        await manage.duplicate(scenario.id, copy);
        onDuplicated(copy);
      }}
    />
  );
}

/** Why the canvas is not being saved, with the way out; nothing while saves go through. */
function SaveNotice({ autosave }: { autosave: ReturnType<typeof useScenarioSync> }) {
  if (autosave.deleted)
    return (
      <Banner tone="danger" live title="This scenario was deleted">
        What is on screen stays until you leave, and cannot be saved.
      </Banner>
    );
  const p = autosave.problem;
  if (p?.kind !== 'refused') return null;
  return (
    <Banner
      tone="danger"
      live
      title="Your last change could not be saved."
      actions={<Button label="Retry" size="sm" onClick={autosave.retry} />}
    >
      {p.reason}
    </Banner>
  );
}
