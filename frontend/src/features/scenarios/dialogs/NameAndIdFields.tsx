import { TextField } from '../../../components';
import type { useNameAndId } from './identity';

export interface NameAndIdFieldsProps {
  /** The name and id being typed, from useNameAndId. */
  ident: ReturnType<typeof useNameAndId>;
  /** What the id is, under its field: it differs between creating and copying. */
  idHint: string;
  /** An example name, for a dialog that starts empty. */
  namePlaceholder?: string;
}

/**
 * The Name and Id fields of every dialog that creates a scenario: the id follows the name until
 * edited, and both are checked on blur.
 */
export function NameAndIdFields({ ident, idHint, namePlaceholder }: NameAndIdFieldsProps) {
  return (
    <>
      <TextField
        label="Name"
        value={ident.name}
        {...(namePlaceholder !== undefined && { placeholder: namePlaceholder })}
        error={ident.nameError}
        onChange={(e) => {
          ident.setName(e.target.value);
        }}
        onBlur={ident.blurName}
      />
      <TextField
        label="Id"
        mono
        value={ident.id}
        hint={idHint}
        error={ident.idError}
        onChange={(e) => {
          ident.setId(e.target.value);
        }}
        onBlur={ident.blurId}
      />
    </>
  );
}
