import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { List, ListRow } from './ListRow';

describe('ListRow', () => {
  it('makes the title the link that opens the item', () => {
    render(
      <List label="Scenarios">
        <ListRow title="Modbus lab" href="/scenarios/modbus-lab" />
      </List>,
    );
    expect(screen.getByRole('link', { name: 'Modbus lab' }).getAttribute('href')).toBe(
      '/scenarios/modbus-lab',
    );
    expect(screen.getByRole('list', { name: 'Scenarios' })).toBeTruthy();
  });

  it('opens through a button when there is no address', async () => {
    const onOpen = vi.fn();
    render(
      <List label="Items">
        <ListRow title="One" onOpen={onOpen} />
      </List>,
    );
    await userEvent.click(screen.getByRole('button', { name: 'One' }));
    expect(onOpen).toHaveBeenCalledOnce();
  });

  it('shows the detail in place of the description', () => {
    render(
      <List label="Items">
        <ListRow title="One" description="The usual text" detail="It failed" detailTone="danger" />
      </List>,
    );
    expect(screen.queryByText('The usual text')).toBeNull();
    expect(screen.getByText('It failed').closest('.hs-row__detail')?.className).toContain(
      'hs-row__detail--danger',
    );
  });

  it('marks a warning detail with its icon and color', () => {
    const { container } = render(
      <List label="Items">
        <ListRow title="One" detail="Convert it to qcow2" detailTone="warning" />
      </List>,
    );
    const detail = screen.getByText('Convert it to qcow2').closest('.hs-row__detail');
    expect(detail?.className).toContain('hs-row__detail--warning');
    expect(detail?.querySelector('svg')).toBeTruthy();
    expect(container.querySelectorAll('.hs-row__detail svg')).toHaveLength(1);
  });

  it('puts the detail action beside the detail text', () => {
    render(
      <List label="Items">
        <ListRow title="One" detail="It failed" detailAction={<button type="button">Show log</button>} />
      </List>,
    );
    const action = screen.getByRole('button', { name: 'Show log' });
    expect(action.parentElement).toBe(screen.getByText('It failed').parentElement);
  });
});
