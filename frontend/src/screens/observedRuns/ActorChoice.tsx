import { SegmentedControl } from '../../components';

/** The actor of a run whose calls a tab shows: a choice when there are several, else its title. */
export function ActorChoice({
  actors,
  value,
  onChange,
  alone,
}: {
  actors: readonly string[];
  value: string;
  onChange: (actor: string) => void;
  /** What shows for a single actor. */
  alone: string;
}) {
  if (actors.length < 2) return <p className="sc-runs-text">{alone}</p>;
  return (
    <SegmentedControl
      label="Actor"
      hideLabel
      value={value}
      onChange={onChange}
      segments={actors.map((a) => ({ value: a, label: a }))}
    />
  );
}
