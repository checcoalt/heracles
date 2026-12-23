import type { CSSProperties } from 'react';
import {
  Button,
  Checkbox,
  Facts,
  FieldGroup,
  TextField,
  categoryLabel,
  categoryToken,
} from '../../../components';
import { AlertIcon, ExternalIcon, NextIcon } from '../../../icons';
import { summaryRows, tabLabel } from './nodeConfig';
import type { SectionProps } from './sectionProps';

/** What the node is, its name and web GUI, and what differs from the defaults, a row per tab. */
export function OverviewTab(p: SectionProps) {
  const Icon = p.node.icon;
  const rows = summaryRows(
    p.interfaces,
    p.cfg,
    (iface) => p.farEnds.get(`${p.node.name} ${iface}`),
    p.ctx.protocols,
  );
  return (
    <div className="sc-cfg-tab">
      <div
        className="sc-cfg-type"
        style={{ '--sc-cat': `var(--${categoryToken(p.node.category)})` } as CSSProperties}
      >
        <span className="sc-cfg-type__tile">
          <Icon className="hs-icon" aria-hidden />
        </span>
        <span className="sc-cfg-type__text">
          <b>{p.node.type}</b>
        </span>
        <Facts
          rows={[
            [
              'Runtime',
              p.cfg.runtime === 'vm' ? 'VM' : p.cfg.runtime === 'hardware' ? 'Hardware' : 'Container',
            ],
            ['Category', categoryLabel(p.node.category)],
          ]}
        />
      </div>
      {/* One field per row: the name, then the web address with Open beside it */}
      <FieldGroup>
        <fieldset disabled={p.readOnly} className="sc-cfg-tab">
          <TextField
            label="Name"
            mono
            value={p.name}
            hint="Unique in the scenario."
            onChange={(e) => {
              p.setName(e.target.value.trim());
            }}
            onBlur={() => {
              p.blur('name');
            }}
            error={p.errorOf('name')}
          />
        </fieldset>
        <FieldGroup
          action={
            <Button
              label="Open"
              icon={ExternalIcon}
              aria-label="Open the web GUI in a new tab"
              {...(p.cfg.url && !p.errorOf('url') ? {} : { disabledReason: 'Enter the address first.' })}
              onClick={() => {
                window.open(p.cfg.url, '_blank', 'noopener');
              }}
            />
          }
        >
          <fieldset disabled={p.readOnly} className="sc-cfg-tab">
            <TextField
              label="Web GUI"
              mono
              optional
              value={p.cfg.url}
              hint="The node's web interface."
              placeholder="e.g. http://10.10.0.11:8080"
              onChange={(e) => {
                p.set({ url: e.target.value.trim() });
              }}
              onBlur={() => {
                p.blur('url');
              }}
              error={p.errorOf('url')}
            />
          </fieldset>
        </FieldGroup>
      </FieldGroup>
      {p.cfg.runtime === 'container' && (
        <fieldset disabled={p.readOnly} className="sc-cfg-tab">
          <Checkbox
            label="This node is an AI actor"
            description="Its model calls go through the observer; its only egress is the model proxy. Adds the AI actor tab."
            checked={p.cfg.draft.image.actor}
            onChange={(e) => {
              p.set({ draft: { ...p.cfg.draft, image: { ...p.cfg.draft.image, actor: e.target.checked } } });
            }}
          />
        </fieldset>
      )}
      <div>
        <h3 className="sc-cfg-sub">What is set</h3>
        <p className="sc-cfg-hint">Only what differs from the defaults. A row opens its tab.</p>
        {rows.length === 0 ? (
          <p className="sc-cfg-hint">Nothing yet: every tab has its defaults.</p>
        ) : (
          <ul className="sc-cfg-summary">
            {rows.map((r) => {
              const problems = p.problemsByTab[tabLabel(r.tab)] ?? 0;
              return (
                <li key={r.tab}>
                  <button
                    type="button"
                    onClick={() => {
                      p.openTab(r.tab);
                    }}
                  >
                    <span className="sc-cfg-summary__tab">{tabLabel(r.tab)}</span>
                    <span className="sc-cfg-summary__text">{r.text}</span>
                    {problems > 0 ? (
                      <span className="sc-cfg-summary__problem">
                        <AlertIcon className="hs-icon" aria-hidden />
                        {problems} {problems === 1 ? 'problem' : 'problems'}
                      </span>
                    ) : (
                      <NextIcon className="hs-icon" aria-hidden />
                    )}
                  </button>
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </div>
  );
}
