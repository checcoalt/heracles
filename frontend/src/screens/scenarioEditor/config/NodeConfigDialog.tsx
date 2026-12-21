import { useState, type ReactNode } from 'react';
import {
  Banner,
  Button,
  Checkbox,
  Dialog,
  EntryList,
  FieldGroup,
  FormValidationScope,
  PartsTable,
  RadioGroup,
  Tabs,
  TextField,
  focusFirstError,
  useFormValidator,
} from '../../../components';
import { panelOf, type PanelProps } from '../../../features/nodeTypes/editorTabs';
import { errorColumn, joinPort, joinSeed, splitPort, splitSeed } from '../../../format/entryParts';
import { checkDraft, type Draft } from '../../../features/nodeTypes/nodeTypeForm';
import type { NodeInterface, TopologyNodeData } from '../topology/types';
import type { Problem } from '../types';
import { InterfacesTab } from './InterfacesTab';
import { ActorTab, ProtocolsTab, RunningSummary, SignalsTab, type NodeRuntimeInfo } from './MoreTabs';
import { NetworkTab } from './NetworkTab';
import {
  checkNode,
  defaultConfig,
  tabLabel,
  tabOfKey,
  tabsFor,
  type NodeConfig,
  type TabId,
} from './nodeConfig';
import { conditioningErrors } from '../canvas/links';
import { linkKey, type SceneLink } from '../topology/TopologyScene';
import type { Conditioning } from '../topology/types';
import { sameConditioning } from './LinkFields';
import { OverviewTab } from './OverviewTab';
import { ControllerTab, DnsTab, HardwareTab, OpenPlcTab, PlantTab, ProxyTab } from './RunnerTabs';
import type { ConfigContext, SectionProps } from './sectionProps';
import './config.css';

export interface NodeConfigDialogProps {
  node: TopologyNodeData;
  /** The other nodes' names, which this one cannot take. */
  taken: ReadonlySet<string>;
  ctx: ConfigContext;
  /** While deployed: read only, with Runtime first. */
  deployed?: boolean;
  runtime?: NodeRuntimeInfo | undefined;
  /** The scenario check's problems of this node; their section marks its tab. */
  problems?: readonly Problem[];
  /** The tab to open on, such as the section a problem names. */
  initialTab?: string;
  /** The interface whose card opens first, with initialTab "Interfaces". */
  initialInterface?: string;
  /** The tabs to show instead of the node kind's, for showcases and tests. */
  tabs?: readonly TabId[];
  /** The node's wired links, whose conditioning its interface cards edit. */
  links?: readonly SceneLink[];
  /**
   * Saves the node, with the secrets typed in this draft by key (they are never read back) and
   * the links whose conditioning changed.
   */
  onSave: (
    next: TopologyNodeData,
    secrets: Readonly<Record<string, string>>,
    links: readonly LinkChange[],
  ) => void;
  onClose: () => void;
  onStop?: () => void;
}

/** A link's conditioning as the node dialog saves it, by the link's key. */
export interface LinkChange {
  key: string;
  aToB: Conditioning;
  bToA: Conditioning;
}

/**
 * The configuration with "set" recorded for every secret typed, and "not set" for every one
 * cleared, since values never come back.
 */
function withSecretsSet(
  cfg: NodeConfig,
  interfaces: readonly NodeInterface[],
  secrets: Readonly<Record<string, string>>,
) {
  const has = (k: string) => k in secrets;
  const typed = (k: string) => has(k) && secrets[k] !== '';
  return {
    // An interface with no secret typed stays the same object.
    interfaces: interfaces.map((i) =>
      has(`${i.name}.passphrase`) || has(`${i.name}.radius`)
        ? {
            ...i,
            ...(has(`${i.name}.passphrase`) && { passphraseSet: true }),
            ...(has(`${i.name}.radius`) && { radiusSecretSet: true }),
          }
        : i,
    ),
    cfg: {
      ...cfg,
      network: {
        ...cfg.network,
        ospfKeySet: has('ospf.key') ? typed('ospf.key') : cfg.network.ospfKeySet,
        wgKeySet: cfg.network.wgKeySet || has('wg.key'),
      },
      providers: cfg.providers.map((p, n) => {
        const key = `provider.${String(n)}.key`;
        return has(key) ? { ...p, keySet: typed(key) } : p;
      }),
    },
  };
}

/**
 * The draft behind the node dialog: its fields, checks, marks and the content of each tab. The
 * dialog frames it; a showcase can lay every tab out at once.
 */
export function useNodeConfig(props: NodeConfigDialogProps) {
  const { node, taken, ctx, deployed = false, problems = [], onSave, onClose } = props;
  const initialCfg = node.config ?? defaultConfig(node);
  const [name, setName] = useState(node.name);
  const [interfaces, setInterfaces] = useState<readonly NodeInterface[]>(node.interfaces);
  const [cfg, setCfg] = useState<NodeConfig>(initialCfg);
  const [secrets, setSecrets] = useState<Readonly<Record<string, string>>>({});
  // Conditioning edited in the interface cards, by link key, until Save.
  const [linkDrafts, setLinkDrafts] = useState<Readonly<Record<string, Omit<LinkChange, 'key'>>>>({});
  const links = props.links ?? [];
  const changedLinks: LinkChange[] = links.flatMap((l) => {
    const d = linkDrafts[linkKey(l)];
    return d && (!sameConditioning(d.aToB, l.aToB ?? {}) || !sameConditioning(d.bToA, l.bToA ?? {}))
      ? [{ key: linkKey(l), ...d }]
      : [];
  });
  const linkErrors = Object.fromEntries(
    changedLinks.map((c) => [c.key, { aToB: conditioningErrors(c.aToB), bToA: conditioningErrors(c.bToA) }]),
  );
  const linksValid = Object.values(linkErrors).every(
    (e) => Object.keys(e.aToB).length + Object.keys(e.bToA).length === 0,
  );
  const [touched, setTouched] = useState<ReadonlySet<string>>(new Set());
  const [tried, setTried] = useState(false);
  const tabs = props.tabs ?? tabsFor(cfg);
  const fromProblem = tabs.find((t) => tabLabel(t) === props.initialTab);
  const [tab, setTab] = useState<TabId>(fromProblem ?? tabs[0] ?? 'overview');
  const current = tabs.includes(tab) ? tab : (tabs[0] ?? 'overview');

  // Only the draft fields this node shows are checked. Its image comes from its library type, so
  // the node's own image is an optional override and never required.
  const shown = (k: string) =>
    cfg.runtime === 'vm'
      ? k.startsWith('vm.')
      : cfg.runtime === 'container' &&
        k.startsWith('image.') &&
        !/^image\.(ref|dockerfile|source|packages)/.test(k);
  const draftErrors = Object.fromEntries(
    Object.entries(checkDraft(cfg.draft, { isNew: false, taken: new Set() })).filter(([k]) => shown(k)),
  );
  const errors = { ...checkNode(name, interfaces, cfg, taken), ...draftErrors };
  const errorOf = (key: string) => (tried || touched.has(key) ? errors[key] : undefined);
  const blur = (key: string) => {
    setTouched((t) => new Set(t).add(key));
  };
  const dirty =
    name !== node.name ||
    JSON.stringify(interfaces) !== JSON.stringify(node.interfaces) ||
    JSON.stringify(cfg) !== JSON.stringify(initialCfg) ||
    Object.keys(secrets).length > 0 ||
    changedLinks.length > 0;

  // Marks per tab: errors after Save, and the scenario check's problems by section.
  const problemsByTab: Record<string, number> = {};
  for (const p of problems) if (p.section) problemsByTab[p.section] = (problemsByTab[p.section] ?? 0) + 1;
  const errorsByTab: Partial<Record<TabId, number>> = {};
  if (tried)
    for (const k of Object.keys(errors)) errorsByTab[tabOfKey(k)] = (errorsByTab[tabOfKey(k)] ?? 0) + 1;

  const validator = useFormValidator();

  const save = () => {
    setTried(true);
    const controlsValid = validator.validate();
    const keys = Object.keys(errors);
    if (!linksValid) {
      setTab('interfaces');
      focusFirstError();
      return;
    }
    if (keys.length > 0) {
      const first = tabs.find((t) => keys.some((k) => tabOfKey(k) === t));
      if (first) setTab(first);
      focusFirstError();
      return;
    }
    if (!controlsValid) {
      focusFirstError();
      return;
    }
    const next = withSecretsSet(cfg, interfaces, secrets);
    onSave(
      { ...node, name, interfaces: next.interfaces, runtime: cfg.runtime, config: next.cfg },
      secrets,
      changedLinks,
    );
    onClose();
  };

  const section: SectionProps = {
    node,
    name,
    setName,
    interfaces,
    setInterfaces,
    cfg,
    set: (change) => {
      setCfg((c) => ({ ...c, ...change }));
    },
    secrets,
    setSecret: (key, value) => {
      setSecrets((s) => {
        const rest = Object.fromEntries(Object.entries(s).filter(([k]) => k !== key));
        return value === undefined ? rest : { ...rest, [key]: value };
      });
    },
    errorOf,
    blur,
    ctx,
    openTab: setTab,
    ...(props.initialInterface && { focusInterface: props.initialInterface }),
    links,
    linkDraft: (l) => linkDrafts[linkKey(l)] ?? { aToB: l.aToB ?? {}, bToA: l.bToA ?? {} },
    setLinkDraft: (l, aToB, bToA) => {
      setLinkDrafts((d) => ({ ...d, [linkKey(l)]: { aToB, bToA } }));
    },
    linkErrors: (l) => (tried ? linkErrors[linkKey(l)] : undefined),
    problemsByTab,
    readOnly: deployed,
  };
  // The container and VM parts reuse the My nodes editor's panels.
  const panel: PanelProps = {
    draft: cfg.draft,
    set: (change: Partial<Draft>) => {
      setCfg((c) => ({ ...c, draft: { ...c.draft, ...change } }));
    },
    errorOf,
    blur,
    isNew: false,
    onNameChange: () => undefined,
    onIdChange: () => undefined,
  };

  // The VM panels branch on the draft's runtime: give them a VM draft whatever the node.
  const vmPanel: PanelProps = { ...panel, draft: { ...cfg.draft, runtime: 'vm' } };
  const img = cfg.draft.image;
  const setImage = (change: Partial<typeof img>) => {
    setCfg((c) => ({ ...c, draft: { ...c.draft, image: { ...c.draft.image, ...change } } }));
  };

  const content = (id: TabId): ReactNode => {
    switch (id) {
      case 'overview':
        return (
          <>
            {deployed && <RunningSummary info={props.runtime} />}
            <OverviewTab {...section} />
          </>
        );
      case 'interfaces':
        return <InterfacesTab {...section} />;
      case 'openplc':
        return <OpenPlcTab {...section} />;
      case 'plant':
        return <PlantTab {...section} />;
      case 'controller':
        return <ControllerTab {...section} />;
      case 'proxy':
        return <ProxyTab {...section} />;
      case 'dns':
        return <DnsTab {...section} />;
      case 'network':
        return <NetworkTab {...section} />;
      case 'hardware':
        return <HardwareTab {...section} />;
      case 'signals':
        return <SignalsTab {...section} />;
      case 'protocols':
        return <ProtocolsTab {...section} />;
      case 'actor':
        return <ActorTab {...section} />;
      case 'vm':
        return (
          <div className="sc-cfg-tab">
            {panelOf('guest', vmPanel)}
            {panelOf('resources', vmPanel)}
            {panelOf('readiness', vmPanel)}
          </div>
        );
      case 'container':
        return (
          <div className="sc-cfg-tab">
            {cfg.runner ? (
              <p className="sc-cfg-hint">
                {name} runs the {tabLabel(cfg.runner)} runner image; what follows is added to it.
              </p>
            ) : (
              <>
                <p className="sc-cfg-hint">Empty keeps the image of the {node.type} type.</p>
                {panelOf('image', panel)}
              </>
            )}
            {panelOf('execution', panel)}
            <PartsTable
              label="Files"
              noun="file"
              optional
              hint="Copied into the container before it starts."
              columns={[
                { key: 'file', label: 'File in src/files', placeholder: 'historian/config.yaml', mono: true },
                {
                  key: 'path',
                  label: 'Path in the container',
                  placeholder: '/etc/historian.yaml',
                  mono: true,
                },
              ]}
              values={cfg.seedFiles}
              onChange={(seedFiles) => {
                setCfg((c) => ({ ...c, seedFiles }));
              }}
              split={splitSeed}
              join={joinSeed}
            />
            {panelOf('storage', panel)}
            <PartsTable
              label="Published ports"
              noun="port"
              optional
              columns={[
                { key: 'host', label: 'Host', placeholder: '8080', mono: true },
                { key: 'container', label: 'Container', placeholder: '80', mono: true },
                { key: 'protocol', label: 'Protocol', placeholder: 'tcp', mono: true, width: '7rem' },
              ]}
              values={img.ports}
              onChange={(ports) => {
                setImage({ ports });
              }}
              split={splitPort}
              join={joinPort}
              errors={img.ports.map((_, i) => errorOf(`image.ports.${String(i)}`))}
              errorColumn={(m) => errorColumn('ports', m)}
            />
            {panelOf('resources', panel)}
          </div>
        );
      case 'security':
        return (
          <div className="sc-cfg-tab">
            {panelOf('security', panel)}
            <TextField
              label="User namespace"
              mono
              optional
              hint="Empty takes the host default."
              value={cfg.usernsMode}
              onChange={(e) => {
                const usernsMode = e.target.value.trim();
                setCfg((c) => ({ ...c, usernsMode }));
              }}
            />
            <Checkbox
              label="Allow new privileges"
              description="Off keeps no-new-privileges."
              checked={cfg.allowNewPrivileges}
              onChange={(e) => {
                const allowNewPrivileges = e.target.checked;
                setCfg((c) => ({ ...c, allowNewPrivileges }));
              }}
            />
            <EntryList
              label="Security options"
              noun="option"
              mono
              optional
              placeholder="e.g. seccomp=default.json"
              hint="Docker security options, one per entry."
              values={cfg.securityOpt}
              onChange={(securityOpt) => {
                setCfg((c) => ({ ...c, securityOpt }));
              }}
            />
            <FieldGroup legend="Egress">
              <RadioGroup
                inline
                legend="Reaches outside the simulation"
                options={[
                  { value: 'none', label: 'None' },
                  { value: 'internet', label: 'Internet' },
                  { value: 'allowlist', label: 'Allow list' },
                ]}
                value={img.egress}
                onChange={(v) => {
                  setImage({ egress: v === 'internet' || v === 'allowlist' ? v : 'none' });
                }}
              />
              {img.egress === 'allowlist' && (
                <EntryList
                  label="Allowed destinations"
                  noun="destination"
                  mono
                  placeholder="e.g. pypi.org:443"
                  hint="A host or a subnet, then its port."
                  values={img.allow}
                  onChange={(allow) => {
                    setImage({ allow });
                  }}
                />
              )}
            </FieldGroup>
          </div>
        );
    }
  };

  const body = (id: TabId) =>
    // Overview and Interfaces keep read-only navigation/inspection buttons operable while deployed.
    deployed && id !== 'overview' && id !== 'interfaces' ? (
      // Read only while deployed: every control inside is disabled, the banner says why.
      <fieldset disabled className="sc-cfg-tab">
        {content(id)}
      </fieldset>
    ) : (
      content(id)
    );

  return { tabs, current, setTab, content, body, dirty, save, errorsByTab, problemsByTab, validator };
}

/**
 * A node's configuration, one tab per part: a draft until Save, checked on leaving a field and on
 * Save, each tab marked with its errors and the scenario check's problems. While deployed it is
 * read only, with the reason and Stop.
 */
export function NodeConfigDialog(props: NodeConfigDialogProps) {
  const { node, deployed = false, onClose } = props;
  const { tabs, current, setTab, body, dirty, save, errorsByTab, problemsByTab, validator } =
    useNodeConfig(props);
  return (
    <Dialog
      open
      size="lg"
      title={
        <span className="sc-cfg-title">
          <span className="sc-cfg-mono">{node.name}</span>
          <span className="sc-cfg-hint">{node.type}</span>
          {dirty && (
            <span className="sc-cfg-title__unsaved">
              <span className="sc-cfg-title__dot" aria-hidden />
              Unsaved
            </span>
          )}
        </span>
      }
      dirty={dirty}
      dirtyName={node.name}
      {...(deployed ? {} : { onSaveAndClose: save })}
      onClose={onClose}
      footer={(requestClose) =>
        deployed ? (
          <Button label="Close" onClick={requestClose} />
        ) : (
          <>
            <Button label="Cancel" onClick={requestClose} />
            <Button label="Save" variant="primary" onClick={save} />
          </>
        )
      }
    >
      <div className="sc-cfg-dialog">
        {deployed && (
          <Banner
            tone="info"
            title="Running. Stop the scenario to change the configuration."
            {...(props.onStop && {
              actions: <Button label="Stop" size="sm" onClick={props.onStop} />,
            })}
          />
        )}
        <FormValidationScope validator={validator}>
          <Tabs
            label={`Configuration of ${node.name}`}
            selected={current}
            onSelect={(id) => {
              setTab(id as TabId);
            }}
            tabs={tabs.map((id) => {
              const count = (errorsByTab[id] ?? 0) + (problemsByTab[tabLabel(id)] ?? 0);
              return {
                id,
                label: tabLabel(id),
                ...(count > 0 ? { count, countTone: 'danger' as const } : {}),
                panel: body(id),
              };
            })}
          />
        </FormValidationScope>
      </div>
    </Dialog>
  );
}
