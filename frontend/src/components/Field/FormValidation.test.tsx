import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { Combobox } from '../Combobox';
import { NumberField } from '../NumberField';
import { FormValidationScope, FormValidator } from '.';

const nothing = () => undefined;

describe('FormValidator', () => {
  it('checks on submit the fields that were only passed over', async () => {
    const validator = new FormValidator();
    render(
      <FormValidationScope validator={validator}>
        <NumberField label="Delay" value={null} onChange={nothing} min={0} max={10} />
        <NumberField label="Loss" value={null} onChange={nothing} min={0} max={10} optional />
        <Combobox label="Target" noun="node" options={[]} value={null} onChange={nothing} />
      </FormValidationScope>,
    );
    const invalid = () =>
      ['Delay', /^Loss/, 'Target'].map(
        (name) => screen.getByLabelText(name, { selector: 'input' }).ariaInvalid,
      );
    await userEvent.tab();
    await userEvent.tab();
    await userEvent.tab();
    await userEvent.tab();
    expect(invalid()).toEqual([null, null, null]);
    let ok = true;
    act(() => {
      ok = validator.validate();
    });
    expect(ok).toBe(false);
    expect(invalid()).toEqual(['true', null, 'true']);
  });

  it('forgets a field that is gone', () => {
    const validator = new FormValidator();
    const { rerender } = render(
      <FormValidationScope validator={validator}>
        <NumberField label="Delay" value={null} onChange={nothing} min={0} max={10} />
      </FormValidationScope>,
    );
    rerender(<FormValidationScope validator={validator}>{null}</FormValidationScope>);
    expect(validator.validate()).toBe(true);
  });
});
