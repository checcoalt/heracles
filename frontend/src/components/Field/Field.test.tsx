import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ControlBox, Field, FieldError, messageId } from '.';

describe('Field', () => {
  it('shows the hint until there is an error, on the line that describes the control', () => {
    const field = (error?: string) => (
      <Field controlId="ip" label="Address" optional hint="IPv4" error={error}>
        <input id="ip" />
      </Field>
    );
    const { rerender } = render(field());
    expect(screen.getByLabelText('Address (optional)').id).toBe('ip');
    expect(screen.getByText('IPv4').id).toBe(messageId('ip'));
    rerender(field('Not an address.'));
    expect(screen.queryByText('IPv4')).toBeNull();
    expect(screen.getByText('Not an address.').id).toBe(messageId('ip'));
  });
});

describe('FieldError', () => {
  it('is read out at once only when no control describes it', () => {
    const { rerender } = render(<FieldError>Add at least one.</FieldError>);
    expect(screen.queryByRole('alert')).toBeNull();
    rerender(<FieldError live>Add at least one.</FieldError>);
    expect(screen.getByRole('alert').textContent).toBe('Add at least one.');
  });
});

describe('ControlBox', () => {
  it('carries the look and the state of its control', () => {
    const { container, rerender } = render(<ControlBox>x</ControlBox>);
    const classes = () => (container.firstElementChild?.className ?? '').split(' ');
    expect(classes()).toEqual(['hs-control']);
    rerender(
      <ControlBox mono multiline size="sm" invalid disabled readOnly className="own">
        x
      </ControlBox>,
    );
    expect(classes()).toEqual([
      'hs-control',
      'hs-control--multiline',
      'hs-control--mono',
      'hs-control--sm',
      'is-invalid',
      'is-disabled',
      'is-readonly',
      'own',
    ]);
  });
});
