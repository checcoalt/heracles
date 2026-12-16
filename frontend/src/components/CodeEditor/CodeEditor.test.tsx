import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { CodeEditor, cursorAt, languageLabel, languageOf, type CursorPosition } from './CodeEditor';

/** The editor with its own state, so typing changes the text. */
function Harness({ onCursor }: { onCursor: (p: CursorPosition) => void }) {
  const [value, setValue] = useState('x = 1\n');
  return (
    <CodeEditor label="a.py" value={value} onChange={setValue} language="python" onCursorChange={onCursor} />
  );
}

describe('CodeEditor', () => {
  it('is a labelled text area with one number per line and colored tokens', () => {
    const { container } = render(
      <CodeEditor label="plant.py" value={'import os\nx = 1'} onChange={() => undefined} language="python" />,
    );
    const area = screen.getByRole('textbox', { name: 'plant.py' });
    expect((area as HTMLTextAreaElement).value).toBe('import os\nx = 1');
    expect(container.querySelector('.hs-editor__gutter')?.textContent).toBe('12');
    expect(container.querySelector('.hs-editor__tok--keyword')?.textContent).toBe('import');
  });

  it('reports typing and the caret position', async () => {
    const onCursor = vi.fn();
    render(<Harness onCursor={onCursor} />);
    const area = screen.getByRole('textbox', { name: 'a.py' });
    await userEvent.type(area, 'y');
    expect((area as HTMLTextAreaElement).value).toContain('y');
    (area as HTMLTextAreaElement).setSelectionRange(2, 2);
    fireEvent.select(area);
    expect(onCursor).toHaveBeenLastCalledWith({ line: 1, column: 3 });
  });
});

describe('languageOf and cursorAt', () => {
  it('reads the language from the name', () => {
    expect(languageOf('plc/plant.py')).toBe('python');
    expect(languageOf('nodes/plc-1.yml')).toBe('yaml');
    expect(languageOf('build/Dockerfile')).toBe('dockerfile');
    expect(languageOf('notes.txt')).toBe('plain');
    expect(languageLabel('plain')).toBe('Plain text');
    expect(languageLabel('python')).toBe('Python');
  });

  it('counts lines and columns from 1', () => {
    expect(cursorAt('ab\ncd', 0)).toEqual({ line: 1, column: 1 });
    expect(cursorAt('ab\ncd', 4)).toEqual({ line: 2, column: 2 });
  });
});
