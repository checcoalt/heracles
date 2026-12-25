import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import { joinPort, splitPort } from '../../format/entryParts';
import { PartsTable } from './PartsTable';

/** A port table with its strings in state, shown as text. */
function Live({ initial = [] }: { initial?: string[] }) {
  const [values, setValues] = useState<string[]>(initial);
  return (
    <>
      <PartsTable
        label="Ports"
        noun="port"
        columns={[
          { key: 'host', label: 'Host' },
          { key: 'container', label: 'Container' },
          { key: 'protocol', label: 'Protocol' },
        ]}
        values={values}
        onChange={setValues}
        split={splitPort}
        join={joinPort}
        errors={values.map((v) => (v.endsWith('/sctp') ? 'No sctp here.' : undefined))}
        errorColumn={() => 'protocol'}
      />
      <button
        type="button"
        onClick={() => {
          setValues(['1:2']);
        }}
      >
        Reload
      </button>
      <output>{values.join('|')}</output>
    </>
  );
}

describe('PartsTable', () => {
  it('keeps a half-typed part in its column while storing the joined string', async () => {
    render(<Live initial={['80:80']} />);
    await userEvent.clear(screen.getByRole('textbox', { name: 'Container, row 1' }));
    // "80:" splits into an empty container, "80" alone would too: the row keeps its cells as typed.
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Host, row 1' }).value).toBe('80');
    await userEvent.type(screen.getByRole('textbox', { name: 'Host, row 1' }), ':1');
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Host, row 1' }).value).toBe('80:1');
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Container, row 1' }).value).toBe('');
    expect(screen.getByRole('status').textContent).toBe('80:1:');
  });

  it('follows the strings again when they change from elsewhere', async () => {
    render(<Live initial={['80:80']} />);
    await userEvent.click(screen.getByRole('button', { name: 'Reload' }));
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Host, row 1' }).value).toBe('1');
  });

  it('shows an entry error on the column it is about', () => {
    render(<Live initial={['80:80/sctp']} />);
    const protocol = screen.getByRole('textbox', { name: 'Protocol, row 1' });
    expect(protocol.getAttribute('aria-invalid')).toBe('true');
    expect(screen.getByText('Row 1, Protocol: No sctp here.')).toBeTruthy();
  });
});
