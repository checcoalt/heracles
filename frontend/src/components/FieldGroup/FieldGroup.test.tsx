import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { FieldGroup } from './FieldGroup';

describe('FieldGroup', () => {
  it('lays the fields in the asked number of columns', () => {
    const { container } = render(
      <FieldGroup columns={2}>
        <input aria-label="a" />
        <input aria-label="b" />
      </FieldGroup>,
    );
    expect(container.querySelector('.hs-fieldgroup__grid--2')?.children).toHaveLength(2);
    expect(container.querySelector('fieldset')).toBeNull();
  });

  it('becomes a fieldset named by its legend', () => {
    render(
      <FieldGroup legend="Protocols">
        <input aria-label="OSPF" type="checkbox" />
      </FieldGroup>,
    );
    expect(screen.getByRole('group', { name: 'Protocols' })).toBeTruthy();
  });

  it('places the action after the fields', () => {
    const { container } = render(
      <FieldGroup action={<button type="button">Find</button>}>
        <input aria-label="Path" />
      </FieldGroup>,
    );
    const action = container.querySelector('.hs-fieldgroup__action');
    expect(action?.textContent).toBe('Find');
    expect(action?.previousElementSibling?.className).toContain('hs-fieldgroup__grid');
  });
});
