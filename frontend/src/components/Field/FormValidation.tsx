import { createContext, useContext, useEffect, useMemo, useRef, type ReactNode } from 'react';

type Validator = () => boolean;

/** Coordinates submit-time validation across locally validated controls such as NumberField and Combobox. */
export class FormValidator {
  private readonly validators = new Map<string, Validator>();

  register(id: string, fn: Validator): () => void {
    this.validators.set(id, fn);
    return () => {
      this.validators.delete(id);
    };
  }

  /** Runs every registered validator; returns true only when every control holds a valid value. */
  validate(): boolean {
    let ok = true;
    for (const fn of this.validators.values()) {
      if (!fn()) ok = false;
    }
    return ok;
  }
}

const ValidationContext = createContext<FormValidator | null>(null);

/** Creates a stable FormValidator for one dialog or page form. */
export function useFormValidator(): FormValidator {
  return useMemo(() => new FormValidator(), []);
}

export interface FormValidationScopeProps {
  validator: FormValidator;
  children: ReactNode;
}

/** Makes a FormValidator available to nested controls so submit can flush and check their draft text. */
export function FormValidationScope({ validator, children }: FormValidationScopeProps) {
  return <ValidationContext.Provider value={validator}>{children}</ValidationContext.Provider>;
}

/** Registers a control's submit-time validator with the nearest FormValidationScope, if present. */
export function useRegisterValidator(id: string, validate: Validator): void {
  const validator = useContext(ValidationContext);
  const latest = useRef(validate);
  useEffect(() => {
    latest.current = validate;
  });
  useEffect(() => {
    if (!validator) return;
    return validator.register(id, () => latest.current());
  }, [validator, id]);
}
