import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { CodeBlock } from './CodeBlock';

describe('CodeBlock', () => {
  it('copies the whole text, comments included, and says so', async () => {
    const user = userEvent.setup();
    const code = '# first\nsudo modprobe tun';
    render(<CodeBlock code={code} variant="shell" />);
    await user.click(screen.getByRole('button', { name: 'Copy' }));
    expect(await navigator.clipboard.readText()).toBe(code);
    expect(screen.getByRole('status').textContent).toBe('Copied');
    expect(screen.getByRole('button', { name: 'Copied' })).toBeTruthy();
  });

  it('captions a shell block and colors its comments', () => {
    const { container } = render(<CodeBlock code={'# note\nls'} variant="shell" />);
    expect(screen.getByText('Run on the host')).toBeTruthy();
    const comments = [...container.querySelectorAll('.hs-code__tok--comment')].map((n) => n.textContent);
    expect(comments).toEqual(['# note']);
  });

  it('colors YAML keys and strings, and names the language in the caption', () => {
    const { container } = render(<CodeBlock language="yaml" code={'id: openplc\nports: [502]'} />);
    expect(screen.getByText('YAML')).toBeTruthy();
    const kinds = [...container.querySelectorAll('.hs-code__tok')].map((n) => [n.textContent, n.className]);
    expect(kinds).toContainEqual(['id:', 'hs-code__tok hs-code__tok--key']);
    expect(kinds).toContainEqual(['502', 'hs-code__tok hs-code__tok--number']);
  });

  it('keeps the text exactly, markup in the input included, and never renders it as HTML', () => {
    const code = 'name: "<img src=x onerror=alert(1)>"\n# a & b';
    const { container } = render(<CodeBlock language="yaml" code={code} />);
    expect(container.querySelector('img')).toBeNull();
    expect(container.querySelector('pre')?.textContent).toBe(code);
  });

  it('keeps the empty lines the text starts with', () => {
    const code = '\n\n# first';
    const { container } = render(<CodeBlock language="python" code={code} />);
    expect(container.querySelector('pre')?.textContent).toBe(code);
  });

  it('shows plain text when no language is given', () => {
    const { container } = render(<CodeBlock code="if x: y" />);
    expect(container.querySelector('.hs-code__tok')).toBeNull();
    expect(screen.getByText('Code')).toBeTruthy();
  });

  it('names its scroll region by the caption, so a keyboard can reach and scroll it', () => {
    render(<CodeBlock code="a" caption="YAML" />);
    const pre = screen.getByLabelText('YAML');
    expect(pre.tagName).toBe('PRE');
    expect(pre.tabIndex).toBe(0);
  });

  it('tells the user how to copy by hand when the browser refuses', async () => {
    const user = userEvent.setup();
    const spy = vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValueOnce(new Error('denied'));
    render(<CodeBlock code="a" />);
    await user.click(screen.getByRole('button', { name: 'Copy' }));
    expect(await screen.findByText(/Copying is blocked/)).toBeTruthy();
    spy.mockRestore();
  });
});
