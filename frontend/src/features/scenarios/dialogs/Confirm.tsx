import { TextField } from '../../../components';
import './dialogs.css';

/** One thing a removal or replacement loses. */
export interface Risk {
  title: string;
  detail: string;
}

/** What deleting a scenario would lose, and the token that confirms this very state. */
export interface Removal {
  risks: Risk[];
  /** Why the backend would refuse the delete now; shown in place of the button. */
  refusal?: string;
  /**
   * The editing sessions of other tabs the backend no longer hears from, which refuse the delete:
   * releasing them gives up the unsaved work they reported, and lets the delete go on.
   */
  release?: readonly { session: string; generation: bigint }[];
  token: string;
  revision: string;
}

/** What would be lost, as a list a reader can scan; "Nothing" when the list is empty. */
export function RiskList({ risks, empty }: { risks: readonly Risk[]; empty: string }) {
  if (risks.length === 0) return <p className="sc-risks__empty">{empty}</p>;
  return (
    <ul className="sc-risks">
      {risks.map((r) => (
        <li key={r.title} className="sc-risks__item">
          <span className="sc-risks__title">{r.title}</span>
          <span className="sc-risks__detail">{r.detail}</span>
        </li>
      ))}
    </ul>
  );
}

export interface TypeToConfirmProps {
  id: string;
  value: string;
  onChange: (v: string) => void;
  /** Set after a submit with a wrong id. */
  error?: string | undefined;
}

/** The field that arms a destructive action: the id typed exactly, in the code font. */
export function TypeToConfirm({ id, value, onChange, error }: TypeToConfirmProps) {
  return (
    <TextField
      label={`Type ${id} to confirm`}
      mono
      value={value}
      autoComplete="off"
      spellCheck={false}
      error={error}
      onChange={(e) => {
        onChange(e.target.value);
      }}
    />
  );
}

/** The risks of replacing or deleting `id`, for the prototype, from what the row knows. */
export function sampleRisks(id: string, github?: string): Risk[] {
  const risks: Risk[] = [];
  if (github)
    risks.push({
      title: 'Unpublished branch',
      detail: `experiment-2 has 3 commits that are not on ${github}.`,
    });
  if (id.length % 2 === 0)
    risks.push({ title: 'Uncommitted changes', detail: '4 files changed since the last commit.' });
  if (id.includes('dam'))
    risks.push({
      title: 'Open in another browser',
      detail: 'An editing session on another device holds unsaved edits.',
    });
  return risks;
}
