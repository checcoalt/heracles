import { EntryTable, type EntryTableProps } from '../../../components';
import { withInterfaces, type RuleColumn } from './networkRows';
import type { SectionProps } from './sectionProps';

/** What the fields of the Network tab need of its form. */
export interface NetworkForm extends Pick<SectionProps, 'errorOf' | 'blur'> {
  /** The errors shown whose keys start with one of these: "ospf", "bgp.0". */
  errorsIn: (...parts: string[]) => number;
}

export interface RuleTableProps extends Omit<EntryTableProps, 'columns' | 'errors' | 'error' | 'onBlurCell'> {
  /** The table's part of its cells' error keys: "ospf" of "network.ospf.0.cost". */
  id: string;
  table: readonly RuleColumn[];
  /** The interfaces offered in the table's interface columns. */
  ifaces: readonly string[];
  form: NetworkForm;
}

/** A list of a network device's rules as a table, its interface columns offering the node's interfaces. */
export function RuleTable({ id, table, ifaces, form, ...rest }: RuleTableProps) {
  const cell = (row: number, key: string) => `network.${id}.${String(row)}.${key}`;
  return (
    <EntryTable
      {...rest}
      columns={withInterfaces(table, ifaces)}
      errors={rest.rows.map((_, i) =>
        Object.fromEntries(table.map(({ key }) => [key, form.errorOf(cell(i, key))])),
      )}
      error={form.errorOf(`network.${id}.rows`)}
      onBlurCell={(row, key) => {
        form.blur(cell(row, key));
      }}
    />
  );
}
