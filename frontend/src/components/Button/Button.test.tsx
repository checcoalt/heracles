import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { PlusIcon } from '../../icons';
import { Button } from './Button';

describe('Button', () => {
  it('is a plain button named by its label', () => {
    render(<Button label="Deploy" />);
    const button = screen.getByRole('button', { name: 'Deploy' });
    expect(button.getAttribute('type')).toBe('button');
  });

  it('keeps the label as the name and tooltip when only the icon shows', () => {
    render(<Button label="Add node" iconOnly icon={PlusIcon} />);
    expect(screen.getByRole('button', { name: 'Add node' }).dataset.tip).toBe('Add node');
  });

  it('stays focusable, ignores clicks and shows why when unavailable', async () => {
    const onClick = vi.fn();
    render(<Button label="Deploy" disabledReason="Stop the scenario first." onClick={onClick} />);
    const button = screen.getByRole('button', { name: 'Deploy' });
    await userEvent.click(button);
    expect(onClick).not.toHaveBeenCalled();
    expect(button.getAttribute('aria-disabled')).toBe('true');
    expect(screen.getByText('Stop the scenario first.').id).toBe(button.getAttribute('aria-describedby'));
    button.focus();
    expect(document.activeElement).toBe(button);
  });

  it('keeps the tooltip and the description its caller gives', () => {
    render(
      <Button
        label="Increase"
        iconOnly
        icon={PlusIcon}
        data-tip="10 is the maximum"
        aria-describedby="why"
      />,
    );
    const button = screen.getByRole('button', { name: 'Increase' });
    expect(button.dataset.tip).toBe('10 is the maximum');
    expect(button.getAttribute('aria-describedby')).toBe('why');
  });

  it('ignores clicks when its caller marks it aria-disabled', async () => {
    const onClick = vi.fn();
    render(<Button label="Increase" aria-disabled onClick={onClick} />);
    await userEvent.click(screen.getByRole('button', { name: 'Increase' }));
    expect(onClick).not.toHaveBeenCalled();
  });

  it('ignores clicks while busy', async () => {
    const onClick = vi.fn();
    render(<Button label="Deploy" busy onClick={onClick} />);
    await userEvent.click(screen.getByRole('button', { name: 'Deploy' }));
    expect(onClick).not.toHaveBeenCalled();
  });

  it('runs its action when available', async () => {
    const onClick = vi.fn();
    render(<Button label="Deploy" onClick={onClick} />);
    await userEvent.click(screen.getByRole('button', { name: 'Deploy' }));
    expect(onClick).toHaveBeenCalledOnce();
  });
});
