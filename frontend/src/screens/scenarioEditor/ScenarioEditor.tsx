import type { Sample } from '../../hooks/useSampled';
import { useEffect, useRef, useState, type DragEvent, type KeyboardEvent, type ReactNode } from 'react';
import {
  Banner,
  Button,
  ButtonLink,
  EmptyState,
  Pane,
  ResizeHandle,
  usePanelSize,
  useToast,
  type MenuEntry,
} from '../../components';
import {
  AlertIcon,
  BuildIcon,
  DownloadIcon,
  FolderIcon,
  LockIcon,
  RepositoryIcon,
  ScenariosIcon,
  TrashIcon,
  TutorialsIcon,
} from '../../icons';
import { CanvasBar, type ViewOptions } from './CanvasBar';
import { TOOLS } from './drawings/types';
import { EditorHeader } from './EditorHeader';
import { isDeployed, isRunning } from '../../features/scenarios/phase';
import { libraryShown, nodeStatus, terminalSummary } from './editorRun';
import { nearestFreeSlot, nextNodeName } from './insertion';
import { NODE_TYPE_DRAG, NodeLibrary } from './NodeLibrary';
import { tabFor } from './terminal/layout';
import { TerminalDock } from './terminal/TerminalDock';
import type { ConversationSource, ShellConnector, TerminalNode } from './terminal/types';
import { NODE_SIZE } from './topology/geometry';
import type {
  EditorActions,
  LibraryType,
  NodeTabKind,
  Problem,
  ProblemCheck,
  RunState,
  SaveState,
  SidePanelId,
  TerminalTab,
} from './types';
import { ProblemsPanel } from './problems/ProblemsPanel';
import { useWidthClass } from './useWidthClass';
import { savedSingleKeyShortcuts } from '../../hooks/useSingleKeyShortcuts';
import {
  ClearCanvasDialog,
  ResetNodeDialog,
  RestartVMDialog,
  DownloadLogsDialog,
  ShortcutsDialog,
  SvgDialog,
  type SvgChoice,
} from './dialogs/OtherDialogs';
import { RestoreDialog, SnapshotDialog } from './dialogs/SnapshotDialogs';
import { contentWords } from './dialogs/canvasCounts';
import type { Snapshot } from './dialogs/snapshots';
import { displayPath } from '../../features/display/displayPath';
import { canvasSvg, themeColors } from './dialogs/svgExport';
import { useCapture } from './dialogs/useCapture';
import { saveBlob } from '../../api/download';
import { errorMessage } from '../../format/errorMessage';
import { busCandidates } from './canvas/linking';
import { busNameError, findLink, linkMarks } from './canvas/links';
import { configContext } from './config/configContext';
import type { ProtocolType } from '../../api/generated/heracles/v1/management_pb';
import type { NodeRuntimeInfo } from './config/MoreTabs';
import { NodeConfigDialog } from './config/NodeConfigDialog';
import { BusDialog } from './config/BusDialog';
import { LinkDialog } from './config/LinkDialog';
import { LiveLinkDialog } from './config/LiveLinkDialog';
import type { LiveSignal } from '../../api/run';
import type { NodeActions } from './topology/nodeActions';
import { linkKey } from './topology/TopologyScene';
import type { Directions, LiveLink } from '../../api/conditioning';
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
import { CLEARING, nodeBox, type CanvasApi } from './canvas/useCanvas';
import { centerOn, visibleBox } from './canvas/viewport';
import { ViewOverlays, oneCardAtATime } from './views/ViewOverlays';
import './ScenarioEditor.css';
import { typing } from './typing';
import { STORAGE_KEYS } from '../../storage/keys';
import { readStoredJson, writeStored } from '../../storage/local';
import { isImagePath } from '../../api/scenarioFiles';
import { libraryFromWire } from '../../api/topology';
import type { NodeType } from '../../api/generated/heracles/v1/topology_pb';
import type { HostUsage } from '../../features/hostUsage/types';

/** The rare actions of the More menu. */
export type MoreAction =
  'build' | 'details' | 'duplicate' | 'export' | 'svg' | 'video' | 'shortcuts' | 'clear';

export interface ScenarioEditorProps {
  scenario: { id: string; name: string };
  save: SaveState;
  branch?: { name: string; changes: number };
  run: RunState;
  actions: EditorActions;
  library: readonly LibraryType[];
  /** Saves a type the library lacks as one of My nodes. */
  onSaveType?: (type: NodeType) => void;
  terminalTabs: readonly TerminalTab[];
  /**
   * The scenario's nodes for the terminal: the + menu offers the running ones, and the Deploy
   * tab's steps list those not started yet.
   */
  terminalNodes?: readonly TerminalNode[];
  /** Opens a node's logs, shell or conversation: add this tab, unless it is there. */
  onOpenTerminalTab?: (tab: TerminalTab) => void;
  /** A node tab was closed: remove it. */
  onCloseTerminalTab?: (id: string) => void;
  /** The terminal tabs on screen, whose logs are followed. */
  onShowTerminalTabs?: (ids: readonly string[]) => void;
  /** Opens node shells for the terminal's shell tabs. */
  connectShell?: ShellConnector;
  /** Reads the signals of the running scenario, for the Signals tab. */
  readSignals?: Sample<readonly LiveSignal[]>;
  /** The wired links of the deployed scenario, as they were deployed and as they are now. */
  liveLinks?: readonly LiveLink[];
  /** Puts directions in force on the running link that starts at `a`, the scenario being left alone. */
  onConditionLink?: (a: LiveLink['deployed']['a'], change: Directions) => Promise<void>;
  /** Where the terminal reads the conversations of the actors; absent while no run is recorded. */
  conversation?: ConversationSource;
  /** The backend answers; when false the editor keeps edits locally and says so. */
  online?: boolean;
  /** A notice above the canvas, such as a save that failed; shown while given. */
  notice?: ReactNode;
  /** A small notice in the canvas's bottom start corner, about a read still running; shown while given. */
  cornerNotice?: ReactNode;
  /** The canvas: the topology, its history and its view. */
  engine: CanvasApi;
  /**
   * The backend's last check of the scenario: the header counts its problems, the Problems panel
   * lists them, and with one that blocks the deploy Deploy opens the list instead of starting.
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
  /** The files of src/files, offered for scripts, programs and the files a container gets. */
  files?: readonly string[];
  /** The protocol library, offered by Add protocol with each address format. */
  protocolLibrary?: readonly ProtocolType[];
  /** What a deployed node reports, for the Runtime tab of its configuration. */
  runtimeOf?: (node: string) => NodeRuntimeInfo | undefined;
  /** While deployed: stop one running node, or start one stopped, the scenario going on. */
  onStopNode?: (node: string) => void;
  onStartNode?: (node: string) => void;
  /** While running: stops a node and starts it again; a VM once confirmed. */
  onRestartNode?: (node: string) => void;
  /** Starts a node of the running scenario again from its image, once confirmed. */
  onResetNode?: (node: string) => void;
  /** The content of each right-hand panel. */
  panels?: Partial<Record<SidePanelId, ReactNode>>;
  onMore?: (action: MoreAction) => void;
  /** What the image drawings show, by the path of their file. */
  pictures?: Readonly<Record<string, string>>;
  /** Takes one host usage sample, for the View menu's Host resources. */
  sampleHost: Sample<HostUsage>;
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

/** The View menu's choices remembered in this browser; empty when none or unreadable. */
function storedView(): Partial<ViewOptions> {
  const stored = readStoredJson(STORAGE_KEYS.editorView);
  if (typeof stored !== 'object' || stored === null) return {};
  return Object.fromEntries(
    Object.entries(stored).filter(([k, v]) => k in DEFAULT_VIEW && typeof v === 'boolean'),
  );
}

/** Why the topology cannot change: the scenario is deployed, or the View menu locks the canvas. */
function lockReason(deployed: boolean, locked: boolean): string | undefined {
  if (deployed) return 'Stop the scenario to change the topology.';
  return locked ? 'Turn off Lock canvas in the View menu to change the topology.' : undefined;
}

/**
 * The scenario editor: the header, the node library, the canvas with its tool bar, the terminal
 * dock, and the right-hand panels with their activity bar. It owns how these share the room at each
 * width, and the dialogs of nodes, links and buses.
 */
export function ScenarioEditor({
  scenario,
  save,
  branch,
  run,
  actions,
  library,
  onSaveType,
  terminalTabs,
  terminalNodes = [],
  onOpenTerminalTab,
  onCloseTerminalTab,
  onShowTerminalTabs,
  connectShell,
  readSignals,
  liveLinks = [],
  onConditionLink,
  conversation,
  online = true,
  notice,
  cornerNotice,
  engine,
  problems,
  onRetryCheck,
  snapshots,
  onDownloadLogs,
  files = [],
  protocolLibrary = [],
  runtimeOf,
  onStopNode,
  onStartNode,
  onRestartNode,
  onResetNode,
  panels = {},
  onMore,
  pictures,
  sampleHost,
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
  const [view, setViewState] = useState<ViewOptions>(() => ({
    ...DEFAULT_VIEW,
    ...storedView(),
    ...initial.view,
  }));
  const setView = (next: ViewOptions) => {
    // On a medium editor the cards lie over a narrow canvas: one at a time.
    const value = medium ? oneCardAtATime(view, next) : next;
    setViewState(value);
    writeStored(STORAGE_KEYS.editorView, JSON.stringify(value));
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
  const building = terminalTabs.find((t) => t.kind === 'build' && t.busy)?.id;
  const [seenBuilding, setSeenBuilding] = useState(building);
  if (seenBuilding !== building) {
    setSeenBuilding(building);
    if (building !== undefined) {
      setTerminalOpen(true);
      setTab(building);
    }
  }

  const images = files.filter(isImagePath);
  const deployed = isDeployed(run.phase);
  const locked = lockReason(deployed, view.locked);
  const lockedNow = useRef(locked);
  useEffect(() => {
    lockedNow.current = locked;
  });
  /** A toast's Undo: the toast outlives the edit, so it asks whether the canvas is locked by then. */
  const undoAction = (undo: () => void) => ({
    label: 'Undo',
    onClick: () => {
      if (lockedNow.current) toast({ tone: 'info', text: lockedNow.current });
      else undo();
    },
  });
  const showLibrary = libraryShown(widthClass, libraryOpen && (!medium || libraryAsked), panel !== undefined);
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
  const blocked = problems?.problems.some((p) => p.severity === 'error') ?? false;
  if (deployRefused && (panel !== 'problems' || !blocked)) setDeployRefused(false);
  /** Deploys, or opens the problems instead when some block it. */
  const deploy = () => {
    if (blocked) {
      openPanel('problems');
      setDeployRefused(true);
    } else actions.onDeploy();
  };
  const guarded: EditorActions = { ...actions, onDeploy: deploy };
  /** Brings a canvas point to the middle of the view. */
  const centerAt = (x: number, y: number) => {
    engine.viewport.set((v) => centerOn(v, x, y, ...engine.viewSize));
  };
  /** Selects and centers a problem's node or bus. */
  const showTarget = (p: Problem) => {
    const node = engine.model.nodes.find((n) => n.node.name === p.target.name);
    const bus = engine.model.buses.find((b) => b.name === p.target.name);
    const box = node
      ? nodeBox(node, engine.form)
      : bus
        ? { x: bus.x, y: bus.y, width: bus.width, height: 0 }
        : undefined;
    if (!box) return;
    if (node) engine.select({ nodes: [node.node.name], drawings: [] });
    centerAt(box.x + box.width / 2, box.y + box.height / 2);
  };
  /** Opens the configuration a problem is fixed in. */
  const fixProblem = ({ target, section, iface }: Problem) => {
    if (target.kind === 'bus') setOpenBus(target.name);
    else configure(target.name, section, iface);
  };

  // The short dialog open now, with the snapshots it shows (undefined while loading).
  const [dialog, setDialog] = useState<
    | { kind: 'snapshot' | 'restore'; node: string; list?: Snapshot[] }
    | { kind: 'logs' | 'reset' | 'restart'; node: string }
    | { kind: 'svg' | 'clear' | 'shortcuts' }
  >();
  const shownDialog = useRef(dialog);
  useEffect(() => {
    shownDialog.current = dialog;
  });
  const openSnapshots = (kind: 'snapshot' | 'restore', node: string) => {
    const opened = { kind, node };
    setDialog(opened);
    shownDialog.current = opened;
    // A booting VM may answer late, when this dialog was closed or gave way to another
    const current = () => shownDialog.current === opened;
    snapshots?.list(node).then(
      (list) => {
        if (current()) setDialog({ ...opened, list });
      },
      (e: unknown) => {
        if (!current()) return;
        setDialog(undefined);
        toast({
          tone: 'danger',
          text: `Could not list the snapshots of ${node}.`,
          detail: errorMessage(e),
        });
      },
    );
  };
  const capture = useCapture(scenario.id, (text) => {
    toast({ tone: 'danger', text });
  });
  /** A More menu choice: the editor handles the canvas ones itself. */
  const runMore = (a: MoreAction) => {
    if (a === 'svg') setDialog({ kind: 'svg' });
    else if (a === 'clear') setDialog({ kind: 'clear' });
    else if (a === 'video') void capture.start();
    else if (a === 'shortcuts') setDialog({ kind: 'shortcuts' });
    else onMore?.(a);
  };
  /** Saves the canvas as an SVG file. */
  const saveSvg = (choice: SvgChoice) => {
    const area =
      choice.scope === 'visible' ? visibleBox(engine.viewport.get(), ...engine.viewSize) : undefined;
    const svg = canvasSvg(
      engine.model,
      { drawings: choice.drawings, ...(area && { area }), ...(pictures && { pictures }) },
      themeColors(choice.colors),
    );
    saveBlob(new Blob([svg], { type: 'image/svg+xml' }), `${scenario.id}.svg`);
    toast({ tone: 'success', text: `Saved ${scenario.id}.svg.`, detail: 'It is in your downloads folder.' });
  };

  // Each node's run state while deployed, from what the terminal knows of it.
  const nodeStates = deployed
    ? Object.fromEntries(terminalNodes.map((n) => [n.name, nodeStatus(run.phase, n.running)]))
    : undefined;

  // The node whose configuration is open, and the tab it opens on.
  const [openNode, setOpenNode] = useState<{ name: string; section?: string; iface?: string }>();
  /** Configure on a node, optionally at a section or an interface. */
  const configure = (name: string, section?: string, iface?: string) => {
    setOpenNode({ name, ...(section ? { section } : {}), ...(iface ? { iface } : {}) });
  };
  const dialogNode = openNode ? engine.model.nodes.find((n) => n.node.name === openNode.name) : undefined;

  // The link or bus whose dialog is open.
  const [openLink, setOpenLink] = useState<string>();
  const [openBus, setOpenBus] = useState<string>();
  const dialogLink = openLink ? findLink(engine.model, openLink) : undefined;
  // While it runs a link is what was deployed: the canvas may have been saved elsewhere since.
  const running = isRunning(run.phase) ? liveLinks : undefined;
  const liveLink = running?.find((l) => linkKey(l.deployed) === openLink);
  const marks = linkMarks(engine.model.links, running);
  const dialogBus = openBus ? engine.model.buses.find((b) => b.name === openBus) : undefined;
  // "Add node here" on the canvas: the next Add to canvas lands at that point.
  const [placeAt, setPlaceAt] = useState<readonly [number, number]>();
  /**
   * Adds a node of `type` near `at` (canvas px), or near the middle of the view. A bus type (CAN)
   * adds a bus bar instead, as the backend declares buses apart from nodes.
   */
  const place = (type: LibraryType, at = placeAt) => {
    setPlaceAt(undefined);
    const box = canvasRef.current;
    const bus = isBusType(type);
    const size = bus ? NEW_BUS_SIZE : NODE_SIZE.card;
    const [cx, cy] = at ?? engine.toWorld((box?.clientWidth ?? 0) / 2, (box?.clientHeight ?? 0) / 2);
    const { x, y } = nearestFreeSlot(
      { x: cx - size.width / 2, y: cy - size.height / 2 },
      occupiedRects(engine.model),
      size,
    );
    // A bus and a node never share a name, so a member's interface names one thing.
    const name = nextNodeName(type.id, [
      ...engine.model.nodes.map((n) => n.node.name),
      ...engine.model.buses.map((b) => b.name),
    ]);
    // The scenario keeps its own copy of a type it uses: the library's may have changed since.
    const alike = engine.model.nodes.find((n) => n.node.typeId === type.id)?.node;
    const own = alike?.descriptor && libraryFromWire([alike.descriptor], () => alike.icon)[0];
    const added = bus ? busFromType(name, [x, y]) : nodeFromType(own ?? type, name, [x, y]);
    if ('node' in added) engine.addNode(added);
    else engine.addBus(added);
    toast({
      tone: 'success',
      text: `Added ${name}`,
      action: undoAction(() => {
        engine.undoAdd(added);
      }),
    });
  };
  // The toast of a clearing offers the engine's undo, so it closes once the clearing is not the latest step.
  const closeCleared = useRef<() => void>(undefined);
  useEffect(() => {
    if (engine.undoLabel !== `Undo ${CLEARING}`) closeCleared.current?.();
  }, [engine.undoLabel]);
  /** The nodes whose type came with the scenario and is not in the library. */
  const inLibrary = new Set(library.map((t) => t.id));
  const foreign = new Set(
    engine.model.nodes.flatMap(({ node: n }) =>
      n.descriptor && !inLibrary.has(n.descriptor.id) ? [n.name] : [],
    ),
  );
  const saveTypeOf = (name: string) => {
    const type = engine.model.nodes.find((n) => n.node.name === name)?.node.descriptor;
    if (type) onSaveType?.(type);
  };
  /** A library type dropped on the canvas lands where it was dropped. */
  const onDrop = (e: DragEvent<HTMLDivElement>) => {
    const id = e.dataTransfer.getData(NODE_TYPE_DRAG);
    const type = library.find((t) => t.id === id);
    if (!type || locked) return;
    e.preventDefault();
    const r = e.currentTarget.getBoundingClientRect();
    place(type, engine.toWorld(e.clientX - r.left, e.clientY - r.top));
  };
  const minimap = minimapData(engine.model);
  const openLog = () => {
    setTerminalOpen(true);
    setTab(terminalTabs.find((t) => t.kind === 'deploy')?.id);
  };

  /** Shows a node's tab of `kind` in the terminal, opening it when the node has none. */
  const showNodeTab = (kind: NodeTabKind) => (node: string) => {
    const shown = tabFor(terminalTabs, node, kind);
    onOpenTerminalTab?.(shown);
    setTerminalOpen(true);
    setTab(shown.id);
  };

  /** Restarts a node; a VM, which loses its disk and its snapshots, once confirmed. */
  const restart = (name: string) => {
    const node = engine.model.nodes.find((n) => n.node.name === name)?.node;
    if (node?.wire.runtime === 'vm') setDialog({ kind: 'restart', node: name });
    else onRestartNode?.(name);
  };

  /** What the menu and the card of a deployed node offer. */
  const nodeActions: NodeActions = {
    ...(onOpenTerminalTab && {
      onShell: showNodeTab('shell'),
      onLogs: showNodeTab('logs'),
      onConversation: showNodeTab('conversation'),
    }),
    ...(onDownloadLogs && {
      onDownloadLogs: (node) => {
        setDialog({ kind: 'logs', node });
      },
    }),
    onDisplay: (node) => {
      window.open(displayPath(scenario.id, node), '_blank', 'noopener');
    },
    ...(snapshots && {
      onSnapshot: (node) => {
        openSnapshots('snapshot', node);
      },
      onRestore: (node) => {
        openSnapshots('restore', node);
      },
    }),
    ...(run.phase === 'running' && {
      ...(onStopNode && { onStop: onStopNode }),
      ...(onStartNode && { onStart: onStartNode }),
      ...(onRestartNode && { onRestart: restart }),
      ...(onResetNode && {
        onReset: (node) => {
          setDialog({ kind: 'reset', node });
        },
      }),
    }),
  };

  const clearOff = locked ?? (canvasEmpty(engine.model) ? 'The canvas is empty.' : undefined);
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
      ...(clearOff && { disabledReason: clearOff }),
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

      <div className="sc-ed__body">
        {showLibrary && (
          <div
            id="sc-ed-library"
            className={`sc-ed__side sc-ed__side--start${overlay}`}
            style={{ width: `${String(libraryWidth)}px` }}
          >
            <NodeLibrary
              types={library}
              locked={locked}
              usage={usageByType(engine.model, library)}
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
            onDragOver={(e: DragEvent<HTMLDivElement>) => {
              if (!locked && e.dataTransfer.types.includes(NODE_TYPE_DRAG)) e.preventDefault();
            }}
            onDrop={onDrop}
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
                  Your edits are kept in this tab and saved when it is back. Deploy and Build need the
                  backend.
                </Banner>
              )}
            </div>
            {canvasEmpty(engine.model) && !engine.tool && (
              <div className="sc-ed__empty">
                <EmptyState
                  icon={ScenariosIcon}
                  title="Start the topology"
                  actions={
                    <ButtonLink label="Open the first tutorial" to="/tutorials" icon={TutorialsIcon} />
                  }
                >
                  Drag a node type from the library onto the canvas, or open one in the library and choose Add
                  to canvas.
                </EmptyState>
              </div>
            )}
            <TopologyCanvas
              canvas={engine}
              label="Topology"
              locked={locked}
              images={images}
              {...(pictures && { pictures })}
              onNotice={(text) => {
                toast({ tone: 'info', text });
              }}
              onOpenNode={configure}
              onOpenInterface={(node, iface) => {
                configure(node, 'Interfaces', iface);
              }}
              {...(onSaveType && { onSaveToMyNodes: saveTypeOf, foreign })}
              onOpenLink={setOpenLink}
              linkMarks={marks}
              {...(nodeStates && { nodeStates })}
              nodeActions={nodeActions}
              onOpenBus={setOpenBus}
              onDeleteBus={engine.removeBus}
              onAddNodeAt={(at) => {
                setPlaceAt(at);
                setLibraryOpen(true);
                if (widthClass !== 'large') setPanel(undefined);
              }}
            />
            {dialog?.kind === 'snapshot' && snapshots && (
              <SnapshotDialog
                node={dialog.node}
                snapshots={dialog.list}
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
                snapshots={dialog.list}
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
            {dialog?.kind === 'reset' && onResetNode && (
              <ResetNodeDialog
                node={dialog.node}
                onReset={() => {
                  onResetNode(dialog.node);
                }}
                onClose={() => {
                  setDialog(undefined);
                }}
              />
            )}
            {dialog?.kind === 'restart' && onRestartNode && (
              <RestartVMDialog
                node={dialog.node}
                onRestart={() => {
                  onRestartNode(dialog.node);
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
            {dialog?.kind === 'clear' && (
              <ClearCanvasDialog
                scenario={scenario.id}
                what={contentWords(engine.model)}
                onClear={() => {
                  engine.clearAll();
                  closeCleared.current = toast({
                    tone: 'success',
                    text: 'Canvas cleared.',
                    action: undoAction(engine.undo),
                  });
                }}
                onClose={() => {
                  setDialog(undefined);
                }}
              />
            )}
            {dialogNode && openNode && (
              <NodeConfigDialog
                node={dialogNode.node}
                taken={new Set(engine.model.nodes.map((n) => n.node.name).filter((n) => n !== openNode.name))}
                ctx={configContext(engine.model, files, protocolLibrary)}
                deployed={deployed}
                locked={locked}
                {...(runtimeOf && { runtime: runtimeOf(openNode.name) })}
                problems={
                  problems?.problems.filter(
                    (p) =>
                      p.severity === 'error' && p.target.kind === 'node' && p.target.name === openNode.name,
                  ) ?? []
                }
                {...(openNode.section && { initialTab: openNode.section })}
                {...(openNode.iface && { initialInterface: openNode.iface })}
                links={engine.model.links.filter(
                  (l) => l.a.node === openNode.name || l.b.node === openNode.name,
                )}
                {...(onSaveType &&
                  foreign.has(openNode.name) && {
                    onSaveType: () => {
                      saveTypeOf(openNode.name);
                    },
                  })}
                onSave={(next, links) => {
                  engine.saveNode(openNode.name, next, links);
                }}
                onClose={() => {
                  setOpenNode(undefined);
                }}
                onStop={actions.onStop}
              />
            )}
            {liveLink && onConditionLink && (
              <LiveLinkDialog
                link={liveLink}
                onApply={(change) => onConditionLink(liveLink.deployed.a, change)}
                onClose={() => {
                  setOpenLink(undefined);
                }}
              />
            )}
            {dialogLink && openLink && !(liveLink && onConditionLink) && (
              <LinkDialog
                link={dialogLink}
                locked={locked}
                onSave={(aToB, bToA) => {
                  engine.setLinkConditioning(openLink, aToB, bToA);
                }}
                onClose={() => {
                  setOpenLink(undefined);
                }}
              />
            )}
            {dialogBus && (
              <BusDialog
                bus={dialogBus}
                candidates={(members) => busCandidates(engine.model, dialogBus.name, members)}
                locked={locked}
                nameError={(name) => busNameError(engine.model, dialogBus.name, name)}
                onSave={(next) => {
                  engine.saveBus(dialogBus.name, next);
                }}
                onDelete={() => {
                  engine.removeBus(dialogBus.name);
                }}
                onOpenNode={(name) => {
                  setOpenBus(undefined);
                  configure(name);
                }}
                onClose={() => {
                  setOpenBus(undefined);
                }}
              />
            )}
            <ViewOverlays
              view={view}
              onViewChange={setView}
              medium={medium}
              sampleHost={sampleHost}
              legend={{ ...legendData(engine.model), marks: [...marks.values()] }}
              {...(minimap && {
                minimap: {
                  ...minimap,
                  viewport: engine.viewport,
                  viewSize: engine.viewSize,
                  onJump: centerAt,
                  onZoom: engine.zoomStep,
                  onPan: (dx: number, dy: number) => {
                    engine.viewport.set((v) => ({ ...v, x: v.x + dx, y: v.y + dy }));
                  },
                },
              })}
            />

            {/* What the canvas cannot do now, and why */}
            {locked && run.phase !== 'stopping' && run.phase !== 'failed' && (
              <p className="sc-ed__note sc-ed__lock" role="status">
                <LockIcon className="hs-icon" aria-hidden />
                {locked}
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

            {run.phase === 'paused' && run.pauseReason && (
              <div className="sc-ed__failure">
                <Banner tone="warning" live title="Paused: the disk of the recorded runs is nearly full.">
                  {`${run.pauseReason}. Delete old runs in Observed runs, or free space on that disk, then Resume; or Stop the scenario, whose run then ends whole.`}
                </Banner>
              </div>
            )}

            <div className="sc-ed__corner">{cornerNotice}</div>

            <CanvasBar
              libraryOpen={showLibrary}
              onToggleLibrary={toggleLibrary}
              compact={narrowCanvas}
              viewport={engine.viewport}
              onZoom={(z) => {
                engine.zoomTo(z / 100);
              }}
              onFit={engine.fit}
              onUndo={() => {
                if (!locked) engine.undo();
              }}
              onRedo={() => {
                if (!locked) engine.redo();
              }}
              locked={locked}
              undoLabel={engine.undoLabel}
              redoLabel={engine.redoLabel}
              view={view}
              onViewChange={setView}
              draw={TOOLS.map((t) => ({
                kind: 'item' as const,
                label: t.label,
                icon: t.icon,
                description: t.hint,
                shortcut: t.key,
                onSelect: () => {
                  engine.setTool(t.tool);
                },
                ...(locked
                  ? { disabledReason: locked }
                  : t.tool === 'image' && images.length === 0
                    ? { disabledReason: 'Upload an image to src/files first.' }
                    : {}),
              }))}
            />
          </div>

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
            onCloseTab={(id) => {
              // Opened again, it is asked for anew
              if (id === tab) setTab(undefined);
              onCloseTerminalTab?.(id);
            }}
            {...(onShowTerminalTabs && { onShowTabs: onShowTerminalTabs })}
            {...(connectShell && { connectShell })}
            {...(readSignals && { readSignals })}
            {...(conversation && { conversation })}
            {...(onDownloadLogs &&
              isRunning(run.phase) && {
                onDownloadNodeLog: (node) => {
                  onDownloadLogs(node, undefined);
                },
              })}
          />
        </div>

        {panelInfo && (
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
                  onConfigure={fixProblem}
                  onDeploy={deploy}
                />
              ) : (
                panels[panelInfo.id]
              )}
            </Pane>
          </div>
        )}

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
      </div>
    </div>
  );
}
