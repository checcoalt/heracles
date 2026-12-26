import { TextField, type TextFieldProps } from '../../../components';
import type { NetworkForm } from './RuleTable';

/** A number of the Network tab outside its tables: text as typed, checked by `networkErrors` as their cells are. */
export function NumberText({
  id,
  form,
  onChange,
  ...field
}: Omit<TextFieldProps, 'id' | 'form' | 'onChange'> & {
  /** Its error key after "network.": "ospf.keyId". */
  id: string;
  form: NetworkForm;
  onChange: (text: string) => void;
}) {
  return (
    <TextField
      {...field}
      mono
      inputMode="numeric"
      error={form.errorOf(`network.${id}`)}
      onChange={(e) => {
        onChange(e.target.value.trim());
      }}
      onBlur={() => {
        form.blur(`network.${id}`);
      }}
    />
  );
}
