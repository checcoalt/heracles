import { Button, CodeBlock, Dialog, Drawer, Identifier, InlineCode, Tag } from '../../components';
import { UndoIcon } from '../../icons';
import { groupOfKey } from './groups';
import { showValue, type Drafts } from './drafts';
import type { ConfigValue } from './types';

interface ReviewProps {
  open: boolean;
  onClose: () => void;
  drafts: Drafts;
  saved: Readonly<Record<string, ConfigValue>>;
  onSave: () => void;
  onReset: (key: string) => void;
  busy: boolean;
}

/** Every unsaved change by group, with its saved and new value; Save from here or Reset one. */
export function ReviewDrawer({ open, onClose, drafts, saved, onSave, onReset, busy }: ReviewProps) {
  const byGroup = new Map<string, string[]>();
  for (const key of [...drafts.keys()].sort()) {
    const g = groupOfKey(key)?.label ?? 'Other';
    byGroup.set(g, [...(byGroup.get(g) ?? []), key]);
  }
  return (
    <Drawer
      open={open}
      onClose={onClose}
      title="Review changes"
      meta={`${String(drafts.size)} unsaved, saved to config.toml`}
      busy={busy}
      footer={(requestClose) => (
        <>
          <Button label="Close" onClick={requestClose} />
          <Button label="Save" variant="primary" busy={busy} onClick={onSave} />
        </>
      )}
    >
      {drafts.size === 0 ? (
        <p className="sc-settings__note">Nothing left to save.</p>
      ) : (
        [...byGroup].map(([group, keys]) => (
          <section key={group} className="sc-settings__review-group" aria-label={group}>
            <h3 className="sc-settings__section-title">{group}</h3>
            <ul className="sc-settings__review">
              {keys.map((key) => {
                const next = drafts.get(key);
                return (
                  <li key={key} className="sc-settings__review-item">
                    <Identifier value={key} />
                    {next === null ? (
                      <Tag label="Removed" tone="danger" />
                    ) : (
                      <span className="sc-settings__review-values">
                        <span>
                          Saved: <InlineCode>{showValue(saved[key])}</InlineCode>
                        </span>
                        <span>
                          New: <InlineCode>{showValue(next)}</InlineCode>
                        </span>
                      </span>
                    )}
                    <Button
                      label={`Reset ${key}`}
                      icon={UndoIcon}
                      variant="ghost"
                      size="sm"
                      onClick={() => {
                        onReset(key);
                      }}
                    />
                  </li>
                );
              })}
            </ul>
          </section>
        ))
      )}
    </Drawer>
  );
}

/** The saved configuration as TOML, read-only, with Copy. */
export function TomlDrawer({ open, onClose, toml }: { open: boolean; onClose: () => void; toml: string }) {
  return (
    <Drawer
      open={open}
      onClose={onClose}
      title="Saved configuration"
      meta="Every value as saved, the defaults included: config.toml itself holds only the ones that differ."
      footer={(requestClose) => <Button label="Close" onClick={requestClose} />}
    >
      <CodeBlock language="toml" code={toml} caption="TOML" />
    </Drawer>
  );
}

/** Asks before discarding many drafts at once. */
export function DiscardDialog({
  open,
  count,
  onCancel,
  onDiscard,
}: {
  open: boolean;
  count: number;
  onCancel: () => void;
  onDiscard: () => void;
}) {
  return (
    <Dialog
      open={open}
      onClose={onCancel}
      size="sm"
      title={`Discard ${String(count)} changes?`}
      footer={
        <>
          <Button label="Keep editing" onClick={onCancel} />
          <Button label="Discard changes" variant="danger" onClick={onDiscard} />
        </>
      }
    >
      <p>Every setting goes back to its saved value. This cannot be undone.</p>
    </Dialog>
  );
}
