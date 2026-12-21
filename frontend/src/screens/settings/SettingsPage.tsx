import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useBlocker, useNavigate, useParams } from 'react-router-dom';
import {
  Banner,
  Button,
  InlineCode,
  Menu,
  PageHeader,
  SaveBar,
  SectionNav,
  Select,
  Skeleton,
  TextField,
  useToast,
} from '../../components';
import { FileIcon, SearchIcon, UndoIcon } from '../../icons';
import { checkKey } from './checks';
import { rowId, SettingsContext, type SettingsContextValue } from './context';
import { LeaveDialog } from '../../features/leave/LeaveDialog';
import { DiscardDialog, ReviewDrawer, TomlDrawer } from './dialogs';
import {
  effective,
  pendingRestart,
  sameValue,
  toUpdate,
  withDraft,
  withMapLists,
  withoutDrafts,
  type Drafts,
} from './drafts';
import { GROUPS, groupOfKey, settingOf, type GroupDef, type SectionDef } from './groups';
import { BROWSER_PREFS, BrowserPrefs } from './parts/BrowserPrefs';
import { GitHubAccount } from './parts/GitHubAccount';
import { HardwareMaps } from './parts/HardwareMaps';
import { ImagePins } from './parts/ImagePins';
import { SettingField } from './SettingField';
import { SETTINGS } from './settingsSchema';
import { toToml } from './toml';
import {
  ConfigRejectedError,
  type ConfigSnapshot,
  type ConfigUpdate,
  type ConfigValue,
  type SettingDef,
} from './types';
import './SettingsPage.css';
import { useUnloadWarning } from '../../features/leave/useUnloadWarning';
import { NoMatches } from '../../features/lists/NoMatches';
import { LoadFailed } from '../../features/loading/LoadFailed';

export interface SettingsPageProps {
  /** GetConfig, flattened. */
  load: () => Promise<ConfigSnapshot>;
  /** PutConfig; resolves with the new snapshot, rejects with ConfigRejectedError when refused. */
  save: (update: ConfigUpdate) => Promise<ConfigSnapshot>;
}

/** Below this page width the navigation pane gives way to a Section select (rem). */
const NARROW_REM = 56;
/** Placeholders show only when loading takes longer than this (ms). */
const SKELETON_DELAY = 1000;
/** Discarding more drafts than this asks first; fewer discard with an Undo toast. */
const DISCARD_CONFIRM_ABOVE = 3;

/** Normalizes a snapshot: hardware maps get their list form beside their entry keys. */
function normalize(s: ConfigSnapshot): ConfigSnapshot {
  return { ...s, saved: withMapLists(s.saved), running: withMapLists(s.running) };
}

/** True while the element is narrower than the given width in rem. */
function useNarrow(ref: React.RefObject<HTMLElement | null>, rem: number): boolean {
  const [narrow, setNarrow] = useState(false);
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    const px = rem * parseFloat(getComputedStyle(document.documentElement).fontSize || '16');
    const ro = new ResizeObserver(([entry]) => {
      if (entry) setNarrow(entry.contentRect.width < px);
    });
    ro.observe(el);
    return () => {
      ro.disconnect();
    };
  }, [ref, rem]);
  return narrow;
}

/** Whether a setting matches every word of the search, in its label, key, words or value. */
function matches(def: SettingDef, words: readonly string[], value: ConfigValue | undefined): boolean {
  const shown = typeof value === 'string' ? value : (value ?? []).join(' ');
  const hay = `${def.label} ${def.key} ${def.description} ${shown}`.toLowerCase();
  return words.every((w) => hay.includes(w));
}

/** One table of a group: heading and note, its everyday rows, its tuning rows under Advanced. */
function Section({ section, drafts }: { section: SectionDef; drafts: Drafts }) {
  const everyday = section.settings.filter((s) => !s.advanced);
  const advanced = section.settings.filter((s) => s.advanced);
  const advDrafts = advanced.some((s) => drafts.has(s.key));
  if (section.settings.length === 0) return null;
  return (
    <section className="sc-settings__section" aria-label={section.title ?? undefined}>
      {section.title && <h3 className="sc-settings__section-title">{section.title}</h3>}
      {section.note && <p className="sc-settings__note">{section.note}</p>}
      {everyday.map((def) => (
        <SettingField key={def.key} def={def} />
      ))}
      {advanced.length > 0 && (
        <details className="sc-settings__adv" open={advDrafts || everyday.length === 0 || undefined}>
          <summary className="sc-settings__adv-summary">
            Advanced{section.title ? ` ${section.title.toLowerCase()}` : ''} settings ({advanced.length})
          </summary>
          {advanced.map((def) => (
            <SettingField key={def.key} def={def} />
          ))}
        </details>
      )}
    </section>
  );
}

/** The parts drawn by their own component. */
const PARTS: Record<string, () => ReactNode> = {
  pins: () => <ImagePins />,
  hardware: () => <HardwareMaps />,
  github: () => <GitHubAccount />,
};

/** A group as the content: heading, summary, its parts and sections. */
function GroupView({ group, drafts, backend }: { group: GroupDef; drafts: Drafts; backend: ReactNode }) {
  return (
    <>
      <div className="sc-settings__group-head">
        <h2 className="sc-settings__group-title">{group.label}</h2>
        <p className="sc-settings__note">{group.summary}</p>
      </div>
      {group.parts.includes('browser') && <BrowserPrefs />}
      {backend ?? (
        <>
          {group.parts
            .filter((p) => p !== 'browser' && p !== 'pins')
            .map((p) => (
              <div key={p}>{PARTS[p]?.()}</div>
            ))}
          {group.sections.map((s) => (
            <Section key={s.table} section={s} drafts={drafts} />
          ))}
          {/* The pins come after the everyday settings: they are changed rarely. */}
          {group.parts.includes('pins') && <ImagePins />}
        </>
      )}
    </>
  );
}

/** Settings: browser preferences, and config.toml through GetConfig and PutConfig. */
export function SettingsPage({ load, save }: SettingsPageProps) {
  const { group: groupParam } = useParams();
  const navigate = useNavigate();
  const toast = useToast();
  const rootRef = useRef<HTMLDivElement>(null);
  const narrow = useNarrow(rootRef, NARROW_REM);

  const [snapshot, setSnapshot] = useState<ConfigSnapshot>();
  const [loadError, setLoadError] = useState<string>();
  const [slow, setSlow] = useState(false);
  const [drafts, setDrafts] = useState<Drafts>(new Map());
  const [shown, setShown] = useState<ReadonlySet<string>>(new Set());
  const [refused, setRefused] = useState<{ message: string; key: string | undefined }>();
  const [saving, setSaving] = useState(false);
  const [query, setQuery] = useState('');
  const [onlyRestart, setOnlyRestart] = useState(false);
  const [review, setReview] = useState(false);
  const [tomlOpen, setTomlOpen] = useState(false);
  const [confirmDiscard, setConfirmDiscard] = useState(false);
  const [focusReq, setFocusReq] = useState<{ key: string; n: number }>();
  const focusDone = useRef(0);
  const [attempt, setAttempt] = useState(0);

  const group = GROUPS.find((g) => g.id === groupParam) ?? GROUPS[0];

  useEffect(() => {
    let alive = true;
    const timer = setTimeout(() => {
      if (alive) setSlow(true);
    }, SKELETON_DELAY);
    load()
      .then((s) => {
        if (alive) setSnapshot(normalize(s));
      })
      .catch((e: unknown) => {
        if (alive) setLoadError(e instanceof Error ? e.message : String(e));
      })
      .finally(() => {
        clearTimeout(timer);
      });
    return () => {
      alive = false;
      clearTimeout(timer);
    };
  }, [load, attempt]);

  const reload = () => {
    setLoadError(undefined);
    setSnapshot(undefined);
    setSlow(false);
    setAttempt((n) => n + 1);
  };

  const saved = useMemo(() => snapshot?.saved ?? {}, [snapshot]);
  const value = useCallback((key: string) => effective(saved, drafts, key), [saved, drafts]);

  const ctx = useMemo<SettingsContextValue | null>(
    () =>
      snapshot
        ? {
            snapshot,
            drafts,
            value,
            set: (key, v) => {
              setDrafts((d) => withDraft(snapshot.saved, d, key, v));
              if (refused?.key === key) setRefused(undefined);
            },
            reset: (keys) => {
              setDrafts((d) => withoutDrafts(d, keys));
            },
            error: (key) => {
              if (refused?.key === key) return refused.message;
              return shown.has(key) && drafts.has(key) ? checkKey(key, value) : undefined;
            },
            touch: (key) => {
              setShown((s) => (s.has(key) ? s : new Set([...s, key])));
            },
          }
        : null,
    [snapshot, drafts, value, shown, refused],
  );

  // Moves to a key's group, opens what hides it and focuses its control.
  const goTo = useCallback(
    (key: string) => {
      const g = groupOfKey(key) ?? GROUPS[0];
      setQuery('');
      setOnlyRestart(false);
      setReview(false);
      void navigate(`/settings/${g?.id ?? ''}`);
      setFocusReq((f) => ({ key, n: (f?.n ?? 0) + 1 }));
    },
    [navigate],
  );

  useEffect(() => {
    if (!focusReq || focusReq.n === focusDone.current) return;
    const entry = focusReq.key.split('.').slice(0, 3).join('.');
    const el = document.getElementById(rowId(focusReq.key)) ?? document.getElementById(rowId(entry));
    if (!el) return;
    const details = el.closest('details');
    if (details) details.open = true;
    el.querySelector<HTMLElement>('input, select, textarea')?.focus();
    focusDone.current = focusReq.n;
  }, [focusReq, groupParam]);

  const doSave = useCallback(async (): Promise<boolean> => {
    if (!snapshot) return false;
    const keys = [...drafts.keys()];
    const invalid = keys.find((k) => checkKey(k, value) !== undefined);
    if (invalid) {
      setShown(new Set(keys));
      goTo(invalid);
      return false;
    }
    setSaving(true);
    setRefused(undefined);
    const sent = drafts;
    try {
      const next = normalize(await save(toUpdate(sent, snapshot.saved)));
      setSnapshot(next);
      // A change typed while saving stays a draft.
      setDrafts((cur) => {
        const left = new Map(cur);
        for (const [k, v] of cur) if (sent.has(k) && sameValue(sent.get(k), v)) left.delete(k);
        return left;
      });
      setShown(new Set());
      toast({
        tone: 'success',
        text: 'Saved to config.toml.',
        detail: 'Restart the backend to apply the changes.',
      });
      return true;
    } catch (e) {
      const message = e instanceof Error ? e.message : String(e);
      setRefused({ message, key: e instanceof ConfigRejectedError ? e.key : undefined });
      return false;
    } finally {
      setSaving(false);
    }
  }, [snapshot, drafts, value, save, goTo, toast]);

  const discard = useCallback(() => {
    const before = drafts;
    setDrafts(new Map());
    setShown(new Set());
    setRefused(undefined);
    setConfirmDiscard(false);
    if (before.size <= DISCARD_CONFIRM_ABOVE) {
      toast({
        text: `Discarded ${String(before.size)} ${before.size === 1 ? 'change' : 'changes'}.`,
        action: {
          label: 'Undo',
          icon: UndoIcon,
          onClick: () => {
            setDrafts(before);
          },
        },
      });
    }
  }, [drafts, toast]);

  const blocker = useBlocker(
    ({ currentLocation, nextLocation }) =>
      drafts.size > 0 &&
      currentLocation.pathname !== nextLocation.pathname &&
      !nextLocation.pathname.startsWith('/settings'),
  );

  useUnloadWarning(drafts.size > 0);

  const pending = snapshot ? pendingRestart(snapshot.saved, snapshot.running) : [];
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);

  const selectGroup = (id: string) => {
    setQuery('');
    setOnlyRestart(false);
    void navigate(`/settings/${id}`);
  };

  const search = (
    <TextField
      label="Search settings"
      type="search"
      prefix={<SearchIcon className="hs-icon" aria-hidden />}
      placeholder="Name, key or value"
      value={query}
      onChange={(e) => {
        setQuery(e.target.value);
        setOnlyRestart(false);
      }}
    />
  );

  const backendState: ReactNode =
    loadError !== undefined ? (
      <LoadFailed
        what="the settings"
        reason={`${loadError} Browser preferences still work.`}
        onRetry={reload}
      />
    ) : !snapshot ? (
      slow ? (
        <div className="sc-settings__loading" role="status" aria-busy="true" aria-label="Loading settings">
          <Skeleton />
          <Skeleton width={0.8} />
          <Skeleton width={0.6} />
        </div>
      ) : (
        <div className="sc-settings__loading" role="status" aria-busy="true" aria-label="Loading settings" />
      )
    ) : null;

  let content: ReactNode;
  if (words.length > 0) {
    const results = GROUPS.map((g) => ({
      group: g,
      defs: snapshot
        ? SETTINGS.filter((d) => groupOfKey(d.key)?.id === g.id && matches(d, words, value(d.key)))
        : [],
      prefs: g.parts.includes('browser')
        ? BROWSER_PREFS.filter((p) => words.every((w) => `${p.label} ${p.words}`.toLowerCase().includes(w)))
        : [],
    })).filter((r) => r.defs.length + r.prefs.length > 0);
    const total = results.reduce((n, r) => n + r.defs.length + r.prefs.length, 0);
    content =
      total === 0 ? (
        <NoMatches
          what="settings"
          query={query}
          onClear={() => {
            setQuery('');
          }}
        />
      ) : (
        <>
          <p className="sc-settings__note" role="status">
            {`${String(total)} ${total === 1 ? 'setting matches' : 'settings match'}`}
          </p>
          {results.map((r) => (
            <section key={r.group.id} className="sc-settings__section" aria-label={r.group.label}>
              <div className="sc-settings__section-head">
                <h2 className="sc-settings__section-title">{r.group.label}</h2>
                <Button
                  label={`Open ${r.group.label}`}
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    selectGroup(r.group.id);
                  }}
                />
              </div>
              {r.prefs.length > 0 && <BrowserPrefs only={r.prefs.map((p) => p.id)} />}
              {r.defs.map((def) => (
                <SettingField key={def.key} def={def} />
              ))}
            </section>
          ))}
        </>
      );
  } else if (onlyRestart && snapshot) {
    const plain = pending.map(settingOf).filter((d): d is SettingDef => d !== undefined);
    const other = pending.filter((k) => !settingOf(k));
    content = (
      <>
        <div className="sc-settings__group-head">
          <h2 className="sc-settings__group-title">Waiting for a restart</h2>
          <p className="sc-settings__note">
            Saved in config.toml; the running backend still uses its old values.
          </p>
        </div>
        <section className="sc-settings__section">
          {plain.map((def) => (
            <SettingField key={def.key} def={def} />
          ))}
          {other.length > 0 && (
            <ul className="sc-settings__review">
              {other.map((k) => (
                <li key={k} className="sc-settings__review-item">
                  <InlineCode>{k}</InlineCode>
                  <Button
                    label={`Open ${groupOfKey(k)?.label ?? 'its group'}`}
                    variant="ghost"
                    size="sm"
                    onClick={() => {
                      goTo(k);
                    }}
                  />
                </li>
              ))}
            </ul>
          )}
        </section>
      </>
    );
  } else if (group) {
    content = <GroupView group={group} drafts={drafts} backend={backendState} />;
  }

  const counts = (g: GroupDef) => [...drafts.keys()].filter((k) => groupOfKey(k)?.id === g.id).length;
  const hasSubmitError =
    refused !== undefined || [...shown].some((k) => drafts.has(k) && checkKey(k, value) !== undefined);

  return (
    <div ref={rootRef} className={narrow ? 'sc-settings is-narrow' : 'sc-settings'}>
      <div className="sc-settings__page">
        <PageHeader
          title="Settings"
          hasError={hasSubmitError}
          summary="Preferences of this browser apply at once. Backend settings are saved to config.toml and apply after a restart."
          actions={
            snapshot && (
              <Menu
                label="More settings actions"
                iconOnly
                entries={[
                  {
                    kind: 'item',
                    label: 'View saved configuration',
                    icon: FileIcon,
                    onSelect: () => {
                      setTomlOpen(true);
                    },
                  },
                ]}
              />
            )
          }
        />
        {pending.length > 0 && (
          <Banner
            title={`${String(pending.length)} saved ${pending.length === 1 ? 'change applies' : 'changes apply'} after a restart.`}
            actions={
              <Button
                label={onlyRestart ? 'Show all settings' : 'Show them'}
                size="sm"
                onClick={() => {
                  setQuery('');
                  setOnlyRestart(!onlyRestart);
                }}
              />
            }
          >
            The backend reads config.toml when it starts.
          </Banner>
        )}
        <div className="sc-settings__split">
          {!narrow && (
            <aside className="sc-settings__nav">
              <SectionNav
                label="Settings sections"
                header={search}
                items={GROUPS.map((g) => ({ id: g.id, label: g.label, icon: g.icon, count: counts(g) }))}
                current={words.length > 0 || onlyRestart ? undefined : group?.id}
                countLabel={(n) => `${String(n)} unsaved`}
                onSelect={selectGroup}
              />
            </aside>
          )}
          <div className="sc-settings__content">
            {narrow && (
              <div className="sc-settings__top">
                {search}
                <Select
                  label="Section"
                  value={group?.id ?? ''}
                  options={GROUPS.map((g) => {
                    const n = counts(g);
                    return { value: g.id, label: n > 0 ? `${g.label} (${String(n)} unsaved)` : g.label };
                  })}
                  onChange={(e) => {
                    selectGroup(e.target.value);
                  }}
                />
              </div>
            )}
            {ctx ? (
              <SettingsContext.Provider value={ctx}>{content}</SettingsContext.Provider>
            ) : words.length > 0 || onlyRestart ? (
              backendState
            ) : (
              content
            )}
          </div>
        </div>
      </div>
      <SaveBar
        count={drafts.size}
        hint="Saved to config.toml; backend settings apply after a restart."
        busy={saving}
        onSave={() => void doSave()}
        onDiscard={() => {
          if (drafts.size > DISCARD_CONFIRM_ABOVE) setConfirmDiscard(true);
          else discard();
        }}
        onReview={() => {
          setReview(true);
        }}
        error={
          refused && (
            <Banner
              tone="danger"
              title="config.toml was not saved."
              actions={
                refused.key && (
                  <Button
                    label="Go to the setting"
                    size="sm"
                    onClick={() => {
                      if (refused.key) goTo(refused.key);
                    }}
                  />
                )
              }
            >
              {`${refused.message} Your changes are kept.`}
            </Banner>
          )
        }
      />
      {snapshot && (
        <>
          <ReviewDrawer
            open={review}
            onClose={() => {
              setReview(false);
            }}
            drafts={drafts}
            saved={snapshot.saved}
            busy={saving}
            onSave={() => {
              void doSave().then((ok) => {
                if (ok) setReview(false);
              });
            }}
            onReset={(key) => {
              setDrafts((d) => withoutDrafts(d, [key]));
            }}
          />
          <TomlDrawer
            open={tomlOpen}
            onClose={() => {
              setTomlOpen(false);
            }}
            toml={toToml(snapshot.saved)}
          />
        </>
      )}
      <DiscardDialog
        open={confirmDiscard}
        count={drafts.size}
        onCancel={() => {
          setConfirmDiscard(false);
        }}
        onDiscard={discard}
      />
      <LeaveDialog
        open={blocker.state === 'blocked'}
        changes={drafts.size}
        subject="the settings"
        busy={saving}
        onStay={() => {
          blocker.reset?.();
        }}
        onDiscard={() => {
          setDrafts(new Map());
          blocker.proceed?.();
        }}
        onSave={() => {
          void doSave().then((ok) => {
            if (ok) blocker.proceed?.();
            else blocker.reset?.();
          });
        }}
      />
    </div>
  );
}
