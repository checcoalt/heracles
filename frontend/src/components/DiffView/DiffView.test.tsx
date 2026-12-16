import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { DiffView, parseDiff } from './DiffView';

const DIFF = `--- a/x.py
+++ b/x.py
@@ -3,3 +3,3 @@
 keep
-old
+new
\\ No newline at end of file`;

describe('parseDiff', () => {
  it('reads an empty line inside a hunk as blank context, but not a final newline', () => {
    expect(parseDiff('@@ -1,2 +1,2 @@\n a\n\n b\n').map((l) => l.kind)).toEqual([
      'hunk',
      'context',
      'context',
      'context',
    ]);
  });

  it('skips the file header and numbers lines from the hunk', () => {
    expect(parseDiff(DIFF)).toEqual([
      { kind: 'hunk', text: '@@ -3,3 +3,3 @@' },
      { kind: 'context', text: 'keep', oldLine: 3, newLine: 3 },
      { kind: 'removed', text: 'old', oldLine: 4 },
      { kind: 'added', text: 'new', newLine: 4 },
      { kind: 'note', text: 'No newline at end of file' },
    ]);
  });
});

describe('DiffView', () => {
  it('names the region and says which lines were added and removed', () => {
    render(<DiffView diff={DIFF} label="Changes to x.py" />);
    const region = screen.getByRole('region', { name: 'Changes to x.py' });
    const rows = within(region).getAllByRole('row');
    expect(rows[3]?.textContent).toBe('4-Removedold');
    expect(rows[4]?.textContent).toBe('4+Addednew');
  });

  it('shows the empty text without hunks', () => {
    render(<DiffView diff="" label="x" emptyText="Binary file." />);
    expect(screen.getByText('Binary file.')).toBeTruthy();
  });
});
