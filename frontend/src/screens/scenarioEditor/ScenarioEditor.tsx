import { useRef, useState, type DragEvent, type KeyboardEvent, type ReactNode } from 'react';
import {
  Banner,
  Button,
  EmptyState,
  Pane,
  ResizeHandle,
  usePanelSize,
  Skeleton,
  useToast,
  type MenuEntry,
  type Status,
} from '../../components';
import {
  AlertIcon,
  BuildIcon,
  DownloadIcon,
  FolderIcon,
  LockIcon,
  RepositoryIcon,
  ScenariosIcon,
  SpinnerIcon,
  TrashIcon,
  TutorialsIcon,
} from '../../icons';
import { CanvasBar, type ViewOptions } from './CanvasBar';
import { TOOLS, type DrawTool } from './drawings/types';
import { EditorHeader } from './EditorHeader';
import { isDeployed, libraryShown, terminalSummary } from './editorRun';
import { nearestFreeSlot, nextNodeName, type Point, type Rect } from './insertion';
import { NODE_TYPE_DRAG, NodeLibrary } from './NodeLibrary';
import { TerminalDock } from './terminal/TerminalDock';
import type { ShellConnector, TerminalNode } from './terminal/types';
import { NODE_SIZE } from './topology/geometry';
import type {
  EditorActions,
  LibraryType,
  Problem,
  ProblemCheck,
  RunState,
  SaveState,
  SidePanelId,
  TerminalTab,
} from './types';
import { ProblemsPanel } from './problems/ProblemsPanel';
import type { ProblemAction } from './problems/problems';
import { useWidthClass } from './useWidthClass';
import { savedSingleKeyShortcuts } from '../../hooks/useSingleKeyShortcuts';
import {
  ClearCanvasDialog,
  DownloadLogsDialog,
  ShortcutsDialog,
  SvgDialog,
  type SvgChoice,
} from './dialogs/OtherDialogs';
import { RestoreDialog, SnapshotDialog } from './dialogs/SnapshotDialogs';
import { contentWords } from './dialogs/canvasCounts';
import type { Snapshot } from './dialogs/snapshots';
import { canvasSvg, themeColors } from './dialogs/svgExport';
import { useCapture } from './dialogs/useCapture';
import { saveBlob } from './terminal/logText';
import { busNameError, findLink, linkMedium } from './canvas/links';
import { configContext } from './config/configContext';
import type { ProtocolInfo } from './config/configTypes';
import type { NodeRuntimeInfo } from './config/MoreTabs';
import { NodeConfigDialog } from './config/NodeConfigDialog';
import { BusDialog } from './config/BusDialog';
import { LinkDialog } from './config/LinkDialog';
import { TopologyCanvas } from './canvas/TopologyCanvas';
import {
  NEW_BUS_SIZE,
  busFromType,
  canvasEmpty,
  isBusType,
  legendData,
  minimapData,
  nodeFromType,
  occupiedRects,
  usageByType,
} from './canvas/editorData';
import { nodeBox, type CanvasApi } from './canvas/useCanvas';
import { centerOn, panBy, visibleBox } from './canvas/viewport';
import { ViewOverlays, oneCardAtATime, type ViewOverlaysProps } from './views/ViewOverlays';
import './ScenarioEditor.css';
import { typing } from './typing';
import { STORAGE_KEYS } from '../../storage/keys';

/** The rare actions of the More menu. */
export type MoreAction =
  'build' | 'details' | 'duplicate' | 'export' | 'svg' | 'video' | 'shortcuts' | 'clear';

/** Where Add to canvas puts a new node, and the name it gets. */
export interface Placement {
  name: string;
  /** The node's top-left corner, in canvas px, on the grid. */
  position: Point;
}

/** The shapes of the Draw menu. */

export interface ScenarioEditorProps {
  scenario: { id: string; name: string };
  save: SaveState;
  branch?: { name: string; changes: number };
  run: RunState;
  actions: EditorActions;
  library: readonly LibraryType[];
  terminalTabs: readonly TerminalTab[];
  /**
   * The scenario's nodes for the terminal: the + menu offers the running ones, and the Deploy
   * tab's steps list those not started yet.
   */
  terminalNodes?: readonly TerminalNode[];
  /** Opens a node's logs or shell: add a tab with the id `nodeTabId(node, kind)`. */
  onOpenTerminalTab?: (node: string, kind: 'logs' | 'shell') => void;
  /** A node tab was closed: remove it. */
  onCloseTerminalTab?: (id: string) => void;
  /** Opens node shells for the terminal's shell tabs. */
  connectShell?: ShellConnector;
  /** The backend answers; when false the editor keeps edits locally and says so. */
  online?: boolean;
  /** Edits kept in this tab while the backend is not reachable. */
  pendingChanges?: number;
  /** A notice above the canvas, such as a save that failed; shown while given. */
  notice?: ReactNode;
  /** The scenario is still loading. */
  loading?: boolean;
  /** The scenario has no nodes yet. */
  empty?: boolean;
  /** The topology, drawn by the canvas pieces; ignored when `engine` draws it. */
  canvas?: ReactNode;
  /**
   * The canvas engine: when given, the editor draws the topology with it and drives zoom, fit,
   * undo, the Draw menu, Add to canvas, drops from the library, the minimap and the legend.
   */
  engine?: CanvasApi;
  /** Configure on a node of the engine's canvas, optionally at a section such as "Plant". */
  onOpenNode?: (name: string, section?: string) => void;
  /**
   * The backend's last check of the scenario. Its problems block the deploy: the header counts
   * them, the Problems panel lists them, and Deploy opens the list instead of starting.
   */
  problems?: ProblemCheck;
  /** Runs the check again after it could not run. */
  onRetryCheck?: () => void;
  /** VM snapshots of a deployed scenario: list, take and restore, through the backend. */
  snapshots?: {
    list: (node: string) => Promise<Snapshot[]>;
    take: (node: string, name: string) => Promise<void>;
    restore: (node: string, name: string) => Promise<void>;
  };
  /** Downloads a node's log: all lines, or the last `tail`. */
  onDownloadLogs?: (node: string, tail: number | undefined) => void;
  /** The files of src/files, offered for scripts, programs and seed files. */
  files?: readonly string[];
  /** The protocol library, offered by Add protocol with each address format. */
  protocolLibrary?: readonly ProtocolInfo[];
  /** What a deployed node reports, for the Runtime tab of its configuration. */
  runtimeOf?: (node: string) => NodeRuntimeInfo | undefined;
  /** While deployed: stop one running node, or start one stopped, the scenario going on. */
  onStopNode?: (node: string) => void;
  onStartNode?: (node: string) => void;
  /** Secrets typed in a node's configuration, by key; they go to the backend and never come back. */
  onSecrets?: (node: string, secrets: Readonly<Record<string, string>>) => void;
  /** The content of each right-hand panel. */
  panels?: Partial<Record<SidePanelId, ReactNode>>;
  onMore?: (action: MoreAction) => void;
  /** A Draw menu tool was chosen; the canvas starts drawing with it. */
  onDraw?: (tool: DrawTool) => void;
  /** Whether src/files holds an image the Image tool can place. */
  hasImages?: boolean;
  /** The data of the view overlays the View menu turns on. */
  overlays?: Pick<ViewOverlaysProps, 'resources' | 'minimap' | 'legend'>;
  /** The names of the nodes on the canvas, per type id: the type card lists them. */
  usage?: Readonly<Record<string, readonly string[]>>;
  /** The node boxes on the canvas, in canvas px, so a new node lands in a free place. */
  occupied?: readonly Rect[];
  /**
   * Add to canvas on a type card: the screen adds the node at `placement`, selects it and moves
   * focus to it. A toast then offers Undo.
   */
  onPlace?: (type: LibraryType, placement: Placement) => void;
  /** Undo on the toast after Add to canvas: removes the node of that name. */
  onUndoPlace?: (name: string) => void;
  onOpenTutorial?: () => void;
  /** How the editor starts: for returning users and for stories. */
  initial?: {
    libraryOpen?: boolean;
    panel?: SidePanelId;
    terminalOpen?: boolean;
    view?: Partial<ViewOptions>;
  };
}

const PANELS: readonly { id: SidePanelId; label: string; icon: typeof FolderIcon }[] = [
  { id: 'files', label: 'Scenario files', icon: FolderIcon },
  { id: 'vcs', label: 'Version control', icon: RepositoryIcon },
];

const DEFAULT_VIEW: ViewOptions = {
  grid: true,
  minimap: false,
  legend: false,
  resources: false,
  locked: false,
};

/** Where the View menu's choices are remembered in this browser. */
const VIEW_KEY = STORAGE_KEYS.editorView;

/** The View menu's choices remembered in this browser; empty when none or unreadable. */
function storedView(): Partial<ViewOptions> {
  try {
    const raw = localStorage.getItem(VIEW_KEY);
    const parsed: unknown = raw ? JSON.parse(raw) : {};
    if (typeof parsed !== 'object' || parsed === null) return {};
    return Object.fromEntries(
      Object.entries(parsed).filter(([k, v]) => k in DEFAULT_VIEW && typeof v === 'boolean'),
    );
  } catch {
    return {};
  }
}

/** A node's run state while the scenario is deployed: its own, or the scenario's while it changes. */
function nodeStatus(phase: RunState['phase'], running: boolean): Status {
  if (phase === 'paused' || phase === 'pausing') return 'paused';
  if (phase === 'starting') return 'starting';
  return running ? 'running' : 'stopped';
}

/** "3 changes", "1 change". */
function changeCount(n: number): string {
  return `${String(n)} ${n === 1 ? 'change' : 'changes'}`;
}

/**
 * The scenario editor's frame: the header, the node library, the canvas with its tool bar, the
 * terminal dock, and the right-hand panels with their activity bar. It owns how these share the
 * room at each width; the topology itself comes in as `canvas`.
 */
export function ScenarioEditor({
  scenario,
  save,
  branch,
  run,
  actions,
  library,
  terminalTabs,
  terminalNodes = [],
  onOpenTerminalTab,
  onCloseTerminalTab,
  connectShell,
  online = true,
  pendingChanges = 0,
  notice,
  loading = false,
  empty = false,
  canvas,
  engine,
  onOpenNode,
  problems,
  onRetryCheck,
  snapshots,
  onDownloadLogs,
  files = [],
  protocolLibrary = [],
  runtimeOf,
  onSecrets,
  onStopNode,
  onStartNode,
  panels = {},
  onMore,
  onDraw,
  hasImages = true,
  overlays,
  usage = {},
  occupied = [],
  onPlace,
  onUndoPlace,
  onOpenTutorial,
  initial = {},
}: ScenarioEditorProps) {
  const toast = useToast();
  const root = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLDivElement>(null);
  const widthClass = useWidthClass(root);
  // The canvas bar follows the canvas, which the panels narrow.
  const canvasClass = useWidthClass(canvasRef);
  const narrowCanvas = canvasClass === 'medium' || canvasClass === 'compact';
  // Medium and compact both lay the panels over the canvas.
  const medium = widthClass === 'medium' || widthClass === 'compact';
  const [libraryOpen, setLibraryOpenState] = useState(initial.libraryOpen ?? true);
  // Whether the library was opened or closed on purpose. Where it would lie over the canvas it
  // stays away until asked for, so the scenario is what a narrow editor shows first.
  const [libraryAsked, setLibraryAsked] = useState(initial.libraryOpen !== undefined);
  const setLibraryOpen = (open: boolean) => {
    setLibraryOpenState(open);
    setLibraryAsked(true);
  };
  const [panel, setPanel] = useState<SidePanelId | undefined>(initial.panel);
  const [terminalOpen, setTerminalOpen] = useState(
    initial.terminalOpen ?? (run.phase === 'starting' || run.phase === 'failed'),
  );
  const [maximized, setMaximized] = useState(false);
  // Panel sizes, remembered in this browser; their handles sit on the edge next to the canvas.
  const [libraryWidth, setLibraryWidth] = usePanelSize('editor.library', 288, 240, 480);
  const [panelWidth, setPanelWidth] = usePanelSize('editor.panel', 448, 320, 720);
  const [dockHeight, setDockHeight] = usePanelSize('editor.terminal', 320, 160, 640);
  const [tab, setTab] = useState<string>();
  const [zoom, setZoom] = useState(100);
  const [view, setViewState] = useState<ViewOptions>(() => ({
    ...DEFAULT_VIEW,
    ...storedView(),
    ...initial.view,
  }));
  const setView = (next: ViewOptions) => {
    // On a medium editor the cards lie over a narrow canvas: one at a time.
    const value = medium ? oneCardAtATime(view, next) : next;
    setViewState(value);
    try {
      localStorage.setItem(VIEW_KEY, JSON.stringify(value));
    } catch {
      // Private browsing may refuse storage; the choice still holds for this visit.
    }
  };

  // A build or deploy that starts, or a deploy that fails, opens the terminal on its tab.
  const [seenPhase, setSeenPhase] = useState(run.phase);
  if (seenPhase !== run.phase) {
    setSeenPhase(run.phase);
    if (run.phase === 'starting' || run.phase === 'failed') {
      setTerminalOpen(true);
      setTab(terminalTabs.find((t) => t.kind === 'deploy')?.id);
    }
  }

  const deployed = isDeployed(run.phase);
  const showLibrary =
    !loading && libraryShown(widthClass, libraryOpen && (!medium || libraryAsked), panel !== undefined);
  const toggleLibrary = () => {
    const next = !showLibrary;
    setLibraryOpen(next);
    // Below large, the library and a right-hand panel take turns.
    if (next && widthClass !== 'large') setPanel(undefined);
  };
  const openPanel = (id: SidePanelId | undefined) => {
    setPanel(id);
  };
  // Deploy refused because of problems: the panel says so until it closes or they are fixed.
  const [deployRefused, setDeployRefused] = useState(false);
  const problemCount = problems?.problems.length ?? 0;
  if (deployRefused && (panel !== 'problems' || problemCount === 0)) setDeployRefused(false);
  /** Deploys, or opens the problems instead when some block it. */
  const deploy = () => {
    if (problemCount > 0) {
      openPanel('problems');
      setDeployRefused(true);
    } else actions.onDeploy();
  };
  const guarded: EditorActions = { ...actions, onDeploy: deploy };
  /** Selects and centers a problem's node or bus on the engine's canvas. */
  const showTarget = (p: Problem) => {
    if (!engine) return;
    const node = engine.model.nodes.find((n) => n.node.name === p.target.name);
    const bus = engine.model.buses.find((b) => b.name === p.target.name);
    const box = node
      ? nodeBox(node, engine.form)
      : bus
        ? { x: bus.x, y: bus.y, width: bus.width, height: 0 }
        : undefined;
    if (!box) return;
    if (node) engine.select({ nodes: [node.node.name], drawings: [] });
    engine.setViewport(
      centerOn(
        engine.viewport,
        engine.viewSize[0],
        engine.viewSize[1],
        box.x + box.width / 2,
        box.y + box.height / 2,
      ),
    );
  };
  /** A problem row's action. */
  const fixProblem = (a: ProblemAction) => {
    if (a.kind === 'build') actions.onBuild();
    else if (a.target === 'bus') setOpenBus(a.name);
    else configure(a.name, a.section, a.iface);
  };

  // The short dialog open now, and the snapshots it shows (undefined while loading).
  const [dialog, setDialog] = useState<
    { kind: 'snapshot' | 'restore' | 'logs'; node: string } | { kind: 'svg' | 'clear' | 'shortcuts' }
  >();
  const [snapList, setSnapList] = useState<Snapshot[]>();
  const openSnapshots = (kind: 'snapshot' | 'restore', node: string) => {
    setSnapList(undefined);
    setDialog({ kind, node });
    snapshots?.list(node).then(setSnapList, (e: unknown) => {
      setDialog(undefined);
      toast({
        tone: 'danger',
        text: `Could not list the snapshots of ${node}.`,
        detail: e instanceof Error ? e.message : String(e),
      });
    });
  };
  const capture = useCapture(scenario.id, (text) => {
    toast({ tone: 'danger', text });
  });
  /** A More menu choice: the editor handles the canvas ones itself when it has the engine. */
  const runMore = (a: MoreAction) => {
    if (engine && a === 'svg') setDialog({ kind: 'svg' });
    else if (engine && a === 'clear') setDialog({ kind: 'clear' });
    else if (a === 'video') void capture.start();
    else if (a === 'shortcuts') setDialog({ kind: 'shortcuts' });
    else onMore?.(a);
  };
  /** Saves the canvas as an SVG file. */
  const saveSvg = (choice: SvgChoice) => {
    if (!engine) return;
    const area =
      choice.scope === 'visible'
        ? visibleBox(engine.viewport, engine.viewSize[0], engine.viewSize[1])
        : undefined;
    const svg = canvasSvg(
      engine.model,
      { drawings: choice.drawings, ...(area && { area }) },
      themeColors(choice.colors),
    );
    saveBlob(`${scenario.id}.svg`, new Blob([svg], { type: 'image/svg+xml' }));
    toast({ tone: 'success', text: `Saved ${scenario.id}.svg.`, detail: 'It is in your downloads folder.' });
  };

  // Each node's run state while deployed, from what the terminal knows of it.
  const nodeStates = deployed
    ? Object.fromEntries(
        terminalNodes.map((n) => [
          n.name,
          {
            status: nodeStatus(run.phase, n.running),
            ...(n.logsUnavailable && { logs: n.logsUnavailable }),
            ...(n.shellUnavailable && { shell: n.shellUnavailable }),
          },
        ]),
      )
    : undefined;

  // The node whose configuration is open, and the tab it opens on.
  const [openNode, setOpenNode] = useState<{ name: string; section?: string; iface?: string }>();
  /** Configure on a node: the editor's own dialog with the engine, the screen's otherwise. */
  const configure = (name: string, section?: string, iface?: string) => {
    if (engine) setOpenNode({ name, ...(section ? { section } : {}), ...(iface ? { iface } : {}) });
    else onOpenNode?.(name, section);
  };
  const dialogNode =
    engine && openNode ? engine.model.nodes.find((n) => n.node.name === openNode.name) : undefined;

  // The link or bus whose dialog is open, on the engine's canvas.
  const [openLink, setOpenLink] = useState<string>();
  const [openBus, setOpenBus] = useState<string>();
  const dialogLink = engine && openLink ? findLink(engine.model, openLink) : undefined;
  const dialogBus = engine && openBus ? engine.model.buses.find((b) => b.name === openBus) : undefined;
  // "Add node here" on the canvas: the next Add to canvas lands at that point.
  const [placeAt, setPlaceAt] = useState<readonly [number, number]>();
  const typeUsage = engine ? usageByType(engine.model, library) : usage;
  const boxes = engine ? occupiedRects(engine.model) : occupied;
  /**
   * Adds a node of `type` near `at` (canvas px), or near the middle of the view. A bus type (CAN)
   * adds a bus bar to the engine's canvas instead, as the backend declares buses apart from nodes.
   */
  const place = (type: LibraryType, at = placeAt) => {
    setPlaceAt(undefined);
    const box = canvasRef.current;
    const bus = engine !== undefined && isBusType(type);
    const size = bus ? NEW_BUS_SIZE : NODE_SIZE.card;
    const [cx, cy] =
      at ??
      (engine
        ? engine.toWorld((box?.clientWidth ?? 0) / 2, (box?.clientHeight ?? 0) / 2)
        : [(box?.clientWidth ?? 0) / 2, (box?.clientHeight ?? 0) / 2]);
    const position = nearestFreeSlot({ x: cx - size.width / 2, y: cy - size.height / 2 }, boxes, size);
    // A bus and a node never share a name, so a member's interface names one thing.
    const name = nextNodeName(
      type.id,
      engine
        ? [...engine.model.nodes.map((n) => n.node.name), ...engine.model.buses.map((b) => b.name)]
        : Object.values(usage).flat(),
    );
    if (engine && bus) engine.addBus(busFromType(name, [position.x, position.y]));
    else if (engine) engine.addNode(nodeFromType(type, name, [position.x, position.y]));
    else onPlace?.(type, { name, position });
    toast({
      tone: 'success',
      text: `Added ${name}`,
      action: {
        label: 'Undo',
        onClick: () => {
          if (engine && bus) engine.removeBus(name);
          else if (engine) engine.removeNode(name);
          else onUndoPlace?.(name);
        },
      },
    });
  };
  /** A library type dropped on the canvas lands where it was dropped. */
  const onDrop = (e: DragEvent<HTMLDivElement>) => {
    const id = e.dataTransfer.getData(NODE_TYPE_DRAG);
    const type = library.find((t) => t.id === id);
    if (!engine || !type || deployed) return;
    e.preventDefault();
    const r = e.currentTarget.getBoundingClientRect();
    place(type, engine.toWorld(e.clientX - r.left, e.clientY - r.top));
  };
  const minimap = engine && minimapData(engine.model, engine.viewport, engine.viewSize);
  const engineOverlays: Pick<ViewOverlaysProps, 'minimap' | 'legend'> = engine
    ? {
        ...(minimap && {
          minimap: {
            ...minimap,
            onJump: (x: number, y: number) => {
              engine.setViewport(centerOn(engine.viewport, engine.viewSize[0], engine.viewSize[1], x, y));
            },
            onZoom: (step: 1 | -1) => {
              engine.zoomStep(step);
            },
            onPan: (dx: number, dy: number) => {
              engine.setViewport(
                panBy(engine.viewport, -dx * engine.viewport.zoom, -dy * engine.viewport.zoom),
              );
            },
          },
        }),
        legend: legendData(engine.model),
      }
    : {};
  const openLog = () => {
    setTerminalOpen(true);
    setTab(terminalTabs.find((t) => t.kind === 'deploy')?.id);
  };

  const more: MenuEntry[] = [
    ...(medium && run.phase === 'stopped'
      ? [{ kind: 'item' as const, label: 'Build images', icon: BuildIcon, onSelect: actions.onBuild }]
      : []),
    { kind: 'group', label: 'Scenario' },
    {
      kind: 'item',
      label: 'Edit details',
      onSelect: () => {
        runMore('details');
      },
    },
    {
      kind: 'item',
      label: 'Duplicate',
      onSelect: () => {
        runMore('duplicate');
      },
    },
    {
      kind: 'item',
      label: 'Export archive',
      icon: DownloadIcon,
      onSelect: () => {
        runMore('export');
      },
    },
    { kind: 'separator' },
    { kind: 'group', label: 'Capture' },
    {
      kind: 'item',
      label: 'Save canvas as SVG',
      onSelect: () => {
        runMore('svg');
      },
    },
    {
      kind: 'item',
      label: 'Record canvas video',
      onSelect: () => {
        runMore('video');
      },
    },
    { kind: 'separator' },
    {
      kind: 'item',
      label: 'Keyboard shortcuts',
      shortcut: '?',
      onSelect: () => {
        runMore('shortcuts');
      },
    },
    {
      kind: 'item',
      label: 'Clear canvas',
      icon: TrashIcon,
      danger: true,
      ...(deployed ? { disabledReason: 'Stop the scenario to clear the canvas.' } : {}),
      onSelect: () => {
        runMore('clear');
      },
    },
  ];

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    // A menu or a list may already have used the key (a letter jumps to an item).
    if (e.defaultPrevented || typing(e) || e.altKey) return;
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'j') {
      e.preventDefault();
      setTerminalOpen((o) => !o);
    } else if (!e.ctrlKey && !e.metaKey && savedSingleKeyShortcuts() && e.key.toLowerCase() === 'n') {
      toggleLibrary();
    } else if (!e.ctrlKey && !e.metaKey && savedSingleKeyShortcuts() && e.key === '?') {
      e.preventDefault();
      setDialog({ kind: 'shortcuts' });
    } else if (e.key === 'Escape' && medium && (showLibrary || panel)) {
      // On medium editors the panels lie over the canvas, so Esc puts them away.
      setLibraryOpen(false);
      setPanel(undefined);
    }
  };

  const overlay = medium ? ' sc-ed__side--overlay' : '';
  const panelInfo =
    panel === 'problems'
      ? { id: 'problems' as const, label: 'Problems', icon: AlertIcon }
      : PANELS.find((p) => p.id === panel);

  return (
    <div
      ref={root}
      className={`sc-ed sc-ed--${widthClass}${maximized && terminalOpen ? ' sc-ed--terminal-max' : ''}`}
      onKeyDown={onKeyDown}
    >
      {loading ? (
        <header className="sc-ed-header">
          <span className="sc-ed-header__skeleton">
            <Skeleton width={1} />
          </span>
        </header>
      ) : (
        <EditorHeader
          name={scenario.name}
          id={scenario.id}
          save={online ? save : 'unsaved'}
          {...(branch ? { branch } : {})}
          run={run}
          online={online}
          widthClass={widthClass}
          actions={guarded}
          more={more}
          {...(problems && {
            problems,
            onOpenProblems: () => {
              openPanel('problems');
            },
          })}
          {...(onRetryCheck && { onRetryCheck })}
          {...(capture.seconds !== undefined && {
            capture: { seconds: capture.seconds, onStop: capture.stop },
          })}
          onOpenVersionControl={() => {
            openPanel('vcs');
          }}
          onOpenLog={openLog}
        />
      )}

      <div className="sc-ed__body">
        {showLibrary && (
          <div
            id="sc-ed-library"
            className={`sc-ed__side sc-ed__side--start${overlay}`}
            style={{ width: `${String(libraryWidth)}px` }}
          >
            <NodeLibrary
              types={library}
              locked={deployed}
              usage={typeUsage}
              onClose={() => {
                setLibraryOpen(false);
              }}
              onPlace={(type) => {
                place(type);
              }}
            />
            <ResizeHandle
              label="Resize the node library"
              controls="sc-ed-library"
              axis="x"
              grow={1}
              size={libraryWidth}
              min={240}
              max={480}
              initial={288}
              onChange={setLibraryWidth}
            />
          </div>
        )}

        <div className="sc-ed__work">
          <div
            ref={canvasRef}
            className={view.grid ? 'sc-ed__canvas sc-ed__canvas--grid' : 'sc-ed__canvas'}
            role="region"
            aria-label="Topology canvas"
            {...(engine && {
              onDragOver: (e: DragEvent<HTMLDivElement>) => {
                if (!deployed && e.dataTransfer.types.includes(NODE_TYPE_DRAG)) e.preventDefault();
              },
              onDrop,
            })}
          >
            {/* Notices float over the canvas, so a failed save or a lost backend never pushes the editor down; empty, it takes no clicks */}
            <div className="sc-ed__notices">
              {notice}
              {!online && (
                <Banner
                  tone="warning"
                  live
                  title="The Heracles backend is not reachable."
                  actions={<Button label="Retry now" size="sm" onClick={actions.onRetryConnection} />}
                >
                  {pendingChanges > 0
                    ? `Your last ${changeCount(pendingChanges)} are kept in this tab and saved when it is back.`
                    : 'Your edits are kept in this tab and saved when it is back.'}{' '}
                  Deploy and Build need the backend.
                </Banner>
              )}
            </div>
            {loading && (
              <p className="sc-ed__loading" role="status">
                <SpinnerIcon className="hs-icon hs-spinner" aria-hidden />
                Loading scenario
              </p>
            )}
            {!loading && (engine ? canvasEmpty(engine.model) && !engine.tool : empty) && (
              <div className="sc-ed__empty">
                <EmptyState
                  icon={ScenariosIcon}
                  title="Start the topology"
                  actions={
                    onOpenTutorial && (
                      <Button label="Open the first tutorial" icon={TutorialsIcon} onClick={onOpenTutorial} />
                    )
                  }
                >
                  Drag a node type from the library onto the canvas, or open one in the library and choose Add
                  to canvas.
                </EmptyState>
              </div>
            )}
            {!loading && engine && (
              <TopologyCanvas
                canvas={engine}
                label="Topology"
                readOnly={deployed}
                onNotice={(text) => {
                  toast({ tone: 'info', text });
                }}
                onOpenNode={configure}
                onOpenInterface={(node, iface) => {
                  configure(node, 'Interfaces', iface);
                }}
                {...(onOpenTerminalTab && {
                  onLogs: (name: string) => {
                    setTerminalOpen(true);
                    onOpenTerminalTab(name, 'logs');
                  },
                  onShell: (name: string) => {
                    setTerminalOpen(true);
                    onOpenTerminalTab(name, 'shell');
                  },
                })}
                onOpenLink={setOpenLink}
                {...(nodeStates && { nodeStates })}
                {...(onStopNode && { onStopNode })}
                {...(onStartNode && { onStartNode })}
                {...(snapshots && {
                  onSnapshot: (name: string) => {
                    openSnapshots('snapshot', name);
                  },
                  onRestore: (name: string) => {
                    openSnapshots('restore', name);
                  },
                })}
                {...(onDownloadLogs && {
                  onDownloadLogs: (name: string) => {
                    setDialog({ kind: 'logs', node: name });
                  },
                })}
                onOpenBus={setOpenBus}
                onDeleteBus={engine.removeBus}
                onAddNodeAt={(at) => {
                  setPlaceAt(at);
                  setLibraryOpen(true);
                  if (widthClass !== 'large') setPanel(undefined);
                }}
              />
            )}
            {!loading && !engine && !empty && canvas}
            {dialog?.kind === 'snapshot' && snapshots && (
              <SnapshotDialog
                node={dialog.node}
                snapshots={snapList}
                onTake={async (name) => {
                  await snapshots.take(dialog.node, name);
                  toast({ tone: 'success', text: `Took the snapshot ${name} of ${dialog.node}.` });
                }}
                onClose={() => {
                  setDialog(undefined);
                }}
              />
            )}
            {dialog?.kind === 'restore' && snapshots && (
              <RestoreDialog
                node={dialog.node}
                snapshots={snapList}
                onRestore={async (name) => {
                  await snapshots.restore(dialog.node, name);
                  toast({ tone: 'success', text: `Restored ${dialog.node} to ${name}.` });
                }}
                onTakeSnapshot={() => {
                  openSnapshots('snapshot', dialog.node);
                }}
                onClose={() => {
                  setDialog(undefined);
                }}
              />
            )}
            {dialog?.kind === 'logs' && onDownloadLogs && (
              <DownloadLogsDialog
                node={dialog.node}
                onDownload={(tail) => {
                  onDownloadLogs(dialog.node, tail);
                }}
                onClose={() => {
                  setDialog(undefined);
                }}
              />
            )}
            {dialog?.kind === 'shortcuts' && (
              <ShortcutsDialog
                onClose={() => {
                  setDialog(undefined);
                }}
              />
            )}
            {dialog?.kind === 'svg' && (
              <SvgDialog
                onSave={saveSvg}
                onClose={() => {
                  setDialog(undefined);
                }}
              />
            )}
            {dialog?.kind === 'clear' && engine && (
              <ClearCanvasDialog
                scenario={scenario.id}
                what={contentWords(engine.model)}
                onClear={() => {
                  engine.clearAll();
                  toast({
                    tone: 'success',
                    text: 'Canvas cleared.',
                    action: { label: 'Undo', onClick: engine.undo },
                  });
                }}
                onClose={() => {
                  setDialog(undefined);
                }}
              />
            )}
            {engine && dialogNode && openNode && (
              <NodeConfigDialog
                node={dialogNode.node}
                taken={new Set(engine.model.nodes.map((n) => n.node.name).filter((n) => n !== openNode.name))}
                ctx={configContext(engine.model, files, protocolLibrary)}
                deployed={deployed}
                {...(runtimeOf && { runtime: runtimeOf(openNode.name) })}
                problems={
                  problems?.problems.filter(
                    (p) => p.target.kind === 'node' && p.target.name === openNode.name,
                  ) ?? []
                }
                {...(openNode.section && { initialTab: openNode.section })}
                {...(openNode.iface && { initialInterface: openNode.iface })}
                links={engine.model.links.filter(
                  (l) =>
                    (l.a.node === openNode.name || l.b.node === openNode.name) &&
                    linkMedium(engine.model, l) === 'ethernet',
                )}
                onSave={(next, secrets, links) => {
                  // The links first: their keys name the node as it was, before a rename.
                  for (const l of links) engine.setLinkConditioning(l.key, l.aToB, l.bToA);
                  engine.saveNode(openNode.name, next);
                  if (Object.keys(secrets).length > 0) onSecrets?.(next.name, secrets);
                }}
                onClose={() => {
                  setOpenNode(undefined);
                }}
                onStop={actions.onStop}
              />
            )}
            {engine && dialogLink && openLink && (
              <LinkDialog
                link={dialogLink}
                readOnly={deployed}
                onSave={(aToB, bToA) => {
                  engine.setLinkConditioning(openLink, aToB, bToA);
                }}
                onClose={() => {
                  setOpenLink(undefined);
                }}
              />
            )}
            {engine && dialogBus && (
              <BusDialog
                bus={dialogBus}
                readOnly={deployed}
                nameError={(name) => busNameError(engine.model, dialogBus.name, name)}
                onSave={(next) => {
                  engine.saveBus(dialogBus.name, next);
                }}
                {...(!deployed && {
                  onDelete: () => {
                    engine.removeBus(dialogBus.name);
                  },
                })}
                onOpenNode={(name) => {
                  setOpenBus(undefined);
                  configure(name);
                }}
                onClose={() => {
                  setOpenBus(undefined);
                }}
              />
            )}
            {!loading && (
              <ViewOverlays
                view={view}
                onViewChange={setView}
                medium={medium}
                {...engineOverlays}
                {...overlays}
              />
            )}

            {/* What the canvas cannot do now, and why */}
            {!loading && deployed && run.phase !== 'stopping' && !empty && (
              <p className="sc-ed__lock" role="status">
                <LockIcon className="hs-icon" aria-hidden />
                Stop the scenario to add or remove nodes and links.
              </p>
            )}
            {run.phase === 'failed' && run.failure && (
              <div className="sc-ed__failure">
                <Banner
                  tone="danger"
                  title={run.failure.title}
                  actions={<Button label="Build images" size="sm" onClick={actions.onBuild} />}
                >
                  {run.failure.detail}
                </Banner>
              </div>
            )}

            {!loading && (
              <CanvasBar
                libraryOpen={showLibrary}
                onToggleLibrary={toggleLibrary}
                compact={narrowCanvas}
                zoom={engine ? Math.round(engine.viewport.zoom * 100) : zoom}
                onZoom={(z) => {
                  if (engine) engine.zoomTo(z / 100);
                  else setZoom(z);
                }}
                onFit={() => {
                  if (engine) engine.fit();
                  else setZoom(100);
                }}
                onUndo={() => engine?.undo()}
                onRedo={() => engine?.redo()}
                undoLabel={engine?.undoLabel}
                redoLabel={engine?.redoLabel}
                view={view}
                onViewChange={setView}
                draw={TOOLS.map((t) => ({
                  kind: 'item' as const,
                  label: t.label,
                  icon: t.icon,
                  description: t.hint,
                  shortcut: t.key,
                  onSelect: () => {
                    engine?.setTool(t.tool);
                    onDraw?.(t.tool);
                  },
                  ...(t.tool === 'image' && !hasImages
                    ? { disabledReason: 'Upload an image to src/files first.' }
                    : {}),
                }))}
              />
            )}
          </div>

          {!loading && (
            <>
              {terminalOpen && !maximized && (
                <ResizeHandle
                  label="Resize the terminal"
                  controls="sc-ed-terminal"
                  axis="y"
                  grow={-1}
                  size={dockHeight}
                  min={160}
                  max={640}
                  initial={320}
                  onChange={setDockHeight}
                />
              )}
              <TerminalDock
                id="sc-ed-terminal"
                height={dockHeight}
                tabs={terminalTabs}
                open={terminalOpen}
                onOpenChange={setTerminalOpen}
                maximized={maximized}
                onMaximizedChange={setMaximized}
                selected={tab}
                onSelect={setTab}
                summary={terminalSummary(run, terminalTabs.length)}
                nodes={terminalNodes}
                deployNodes={terminalNodes.map((n) => n.name)}
                {...(onOpenTerminalTab && { onOpenTab: onOpenTerminalTab })}
                {...(onCloseTerminalTab && { onCloseTab: onCloseTerminalTab })}
                {...(connectShell && { connectShell })}
              />
            </>
          )}
        </div>

        {!loading && panelInfo && (
          <div
            id="sc-ed-panel"
            className={`sc-ed__side sc-ed__side--end${overlay}`}
            style={{ width: `${String(panelWidth)}px` }}
          >
            <ResizeHandle
              label={`Resize the ${panelInfo.label} panel`}
              controls="sc-ed-panel"
              axis="x"
              grow={-1}
              size={panelWidth}
              min={320}
              max={720}
              initial={448}
              onChange={setPanelWidth}
            />
            <Pane
              title={panelInfo.label}
              icon={panelInfo.icon}
              onClose={() => {
                openPanel(undefined);
              }}
            >
              {panelInfo.id === 'problems' ? (
                <ProblemsPanel
                  check={problems ?? { status: 'done', problems: [] }}
                  deployRefused={deployRefused}
                  onSelect={showTarget}
                  onAction={fixProblem}
                  onDeploy={deploy}
                />
              ) : (
                panels[panelInfo.id]
              )}
            </Pane>
          </div>
        )}

        {!loading && (
          <div className="sc-ed__activity" role="group" aria-label="Panels">
            {PANELS.map((p) => (
              <Button
                key={p.id}
                label={p.label}
                icon={p.icon}
                iconOnly
                variant="ghost"
                aria-pressed={panel === p.id}
                onClick={() => {
                  openPanel(panel === p.id ? undefined : p.id);
                }}
              />
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
