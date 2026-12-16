import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import { joinMount, splitMount } from '../../format/entryParts';
import { PartsTable } from './PartsTable';

/** A mount table with its strings in state, shown as text. */
function Live({ initial = [] }: { initial?: string[] }) {
  const [values, setValues] = useState<string[]>(initial);
  return (
    <>
      <PartsTable
        label="Mounts"
        noun="mount"
        columns={[
          { key: 'host', label: 'Host path' },
          { key: 'container', label: 'Container path' },
          { key: 'mode', label: 'Mode' },
        ]}
        values={values}
        onChange={setValues}
        split={splitMount}
        join={joinMount}
        errors={values.map((v) => (v.endsWith(':rw') ? 'No rw here.' : undefined))}
        errorColumn={() => 'mode'}
      />
      <button
        type="button"
        onClick={() => {
          setValues(['/x:/y']);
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
    render(<Live initial={['data:/srv']} />);
    await userEvent.type(screen.getByRole('textbox', { name: 'Mode, row 1' }), 'r');
    // "r" is not a mode: re-splitting the string would move it into the container path.
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Mode, row 1' }).value).toBe('r');
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Container path, row 1' }).value).toBe(
      '/srv',
    );
    await userEvent.type(screen.getByRole('textbox', { name: 'Mode, row 1' }), 'o');
    expect(screen.getByRole('status').textContent).toBe('data:/srv:ro');
  });

  it('follows the strings again when they change from elsewhere', async () => {
    render(<Live initial={['data:/srv']} />);
    await userEvent.click(screen.getByRole('button', { name: 'Reload' }));
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: 'Host path, row 1' }).value).toBe('/x');
  });

  it('shows an entry error on the column it is about', () => {
    render(<Live initial={['/a:/b:rw']} />);
    const mode = screen.getByRole('textbox', { name: 'Mode, row 1' });
    expect(mode.getAttribute('aria-invalid')).toBe('true');
    expect(screen.getByText('Row 1, Mode: No rw here.')).toBeTruthy();
  });
});
