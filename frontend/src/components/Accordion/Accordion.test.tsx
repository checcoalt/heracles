import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { Accordion, type AccordionSection } from './Accordion';

const sections = (errors = 0): AccordionSection[] => [
  { id: 'a', title: 'General', aside: 'openplc', children: 'general body' },
  { id: 'b', title: 'Network', aside: '1 interface', errors, children: 'network body' },
];

const isOpen = (title: string) => screen.getByText(title).closest('details')?.open;

describe('Accordion', () => {
  it('expands and collapses all', async () => {
    render(<Accordion sections={sections()} expandAll />);
    expect(isOpen('General')).toBe(false);
    await userEvent.click(screen.getByRole('button', { name: 'Expand all' }));
    expect(isOpen('General')).toBe(true);
    expect(isOpen('Network')).toBe(true);
    await userEvent.click(screen.getByRole('button', { name: 'Collapse all' }));
    expect(isOpen('Network')).toBe(false);
  });

  it('opens a section that gets errors and counts them', () => {
    const { rerender } = render(<Accordion sections={sections()} />);
    expect(isOpen('Network')).toBe(false);
    rerender(<Accordion sections={sections(2)} />);
    expect(isOpen('Network')).toBe(true);
    expect(screen.getByText('2 errors')).toBeTruthy();
    expect(screen.queryByText('1 interface')).toBeNull();
  });

  it('keeps a section its errors opened open once they are gone', () => {
    const { rerender } = render(<Accordion sections={sections(1)} />);
    rerender(<Accordion sections={sections(0)} />);
    expect(isOpen('Network')).toBe(true);
  });

  it('opens a section added later when asked to, each time it is added', () => {
    const [general, network] = sections() as [AccordionSection, AccordionSection];
    const { rerender } = render(<Accordion sections={[general]} openAdded />);
    expect(isOpen('General')).toBe(false);
    rerender(<Accordion sections={[general, network]} openAdded />);
    expect(isOpen('General')).toBe(false);
    expect(isOpen('Network')).toBe(true);
    rerender(<Accordion sections={[]} openAdded />);
    rerender(<Accordion sections={[general]} openAdded />);
    expect(isOpen('General')).toBe(true);
  });

  it('shows a description and, when controlled, reports the open sections to its owner', async () => {
    const changes: string[][] = [];
    render(
      <Accordion
        sections={[{ id: 'a', title: 'General', description: 'What the node is', children: 'body' }]}
        open={[]}
        onOpenChange={(ids) => changes.push(ids)}
      />,
    );
    expect(screen.getByText('What the node is')).toBeTruthy();
    await userEvent.click(screen.getByText('General'));
    expect(changes).toEqual([['a']]);
  });

  it('frames the sections as one card', () => {
    const { container } = render(<Accordion sections={sections()} variant="card" />);
    expect(container.querySelector('.hs-accordion--card')).toBeTruthy();
  });

  it('tightens the rows in the compact variant', () => {
    const { container } = render(<Accordion sections={sections()} variant="compact" />);
    expect(container.querySelector('.hs-accordion--compact')).toBeTruthy();
  });

  it('puts the tag and the description on the header row in the card variant', () => {
    const { container } = render(
      <Accordion
        variant="card"
        sections={[
          {
            id: 'e',
            title: 'eth0',
            tag: 'Ethernet',
            aside: '10.0.1.10/24',
            description: 'LAN',
            children: 'x',
          },
        ]}
      />,
    );
    const summary = container.querySelector('summary');
    expect(summary?.querySelector('.hs-accordion__tag')?.textContent).toBe('Ethernet');
    expect(summary?.querySelector('.hs-accordion__aside')?.textContent).toBe('10.0.1.10/24LAN');
    expect(container.querySelector('.hs-accordion__description')).toBeNull();
  });

  it('keeps a description line and the summary in the section variant', () => {
    const { container } = render(
      <Accordion
        variant="section"
        sections={[
          { id: 's', title: 'Getting Started', description: 'One scenario', aside: '0 of 6', children: 'x' },
        ]}
      />,
    );
    expect(container.querySelector('.hs-accordion--section')).toBeTruthy();
    expect(container.querySelector('.hs-accordion__description')?.textContent).toBe('One scenario');
    expect(container.querySelector('.hs-accordion__aside')?.textContent).toBe('0 of 6');
  });
});
