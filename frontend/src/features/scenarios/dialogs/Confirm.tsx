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
  /** Empty for a scenario without Git storage, whose removal needs none. */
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
