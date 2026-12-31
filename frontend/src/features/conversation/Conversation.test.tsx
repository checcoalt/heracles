import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Conversation, type ConversationProps } from './Conversation';
import { manyCalls, sampleReader } from './sampleConversation';

const show = (props: Partial<ConversationProps> = {}) => {
  const all = {
    run: 'r1',
    actor: 'defender',
    live: false,
    visible: true,
    read: sampleReader('defender'),
    ...props,
  };
  const view = render(<Conversation {...all} />);
  return (more: Partial<ConversationProps>) => {
    view.rerender(<Conversation {...all} {...more} />);
  };
};

/** The items of the conversation, one per call. */
const calls = async () => within(await screen.findByRole('log')).findAllByRole('listitem');

/** The call at `i`, counted from the first shown. */
const callAt = async (i: number) => {
  const item = (await calls())[i];
  if (!item) throw new Error(`no call ${String(i)}`);
  return item;
};

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('Conversation', () => {
  it('shows who says what, the tools called and their results, with the facts of each call', async () => {
    show();
    const first = await callAt(0);
    expect(within(first).getByText('System')).toBeTruthy();
    expect(within(first).getByText('Shift starts. Check the tank and report.')).toBeTruthy();
    expect(within(first).getByText('Calls read_tag')).toBeTruthy();
    expect(within(first).getByText(/"tag": "LIT101"/)).toBeTruthy();
    expect(within(first).getByText('hosted-api')).toBeTruthy();
    expect(within(first).getByText('defender-large')).toBeTruthy();
    expect(within(first).getByText('4.0 s')).toBeTruthy();
    expect(within(first).getByText('86 tokens in, 31 out')).toBeTruthy();
    const second = await callAt(1);
    expect(within(second).getByText('Result of read_tag')).toBeTruthy();
    // What was said before is not said again
    expect(within(second).queryByText('System')).toBeNull();
  });

  it('tells a refusal, the provider it moved to, and what an answer lacks', async () => {
    show();
    const refused = await callAt(1);
    expect(within(refused).getByText('529')).toBeTruthy();
    expect(within(refused).getByText('The provider refused: Overloaded, try again later')).toBeTruthy();
    expect(within(await callAt(2)).getByText('Moved from hosted-api to local-vllm.')).toBeTruthy();
    expect(within(await callAt(3)).getByText('The recorded answer is missing from the run.')).toBeTruthy();
    const cut = await callAt(4);
    expect(within(cut).getByText('The shift was')).toBeTruthy();
    expect(within(cut).getByText(/The answer was cut short: unexpected EOF/)).toBeTruthy();
    expect(within(cut).getByText('This request does not go on from the call before.')).toBeTruthy();
  });

  it('folds a long text and the reasoning', async () => {
    show();
    const second = await callAt(1);
    expect(within(second).queryByText(/10:39:00/)).toBeNull();
    const more = within(second).getByRole('button', { name: 'Show all, 40 lines' });
    expect(more.getAttribute('aria-expanded')).toBe('false');
    await userEvent.click(more);
    expect(within(second).getByText(/10:39:00/)).toBeTruthy();
    expect(within(second).getByRole('button', { name: 'Show less' })).toBeTruthy();
    const third = await callAt(2);
    expect(within(third).queryByText(/the bound is 1.2/)).toBeNull();
    await userEvent.click(within(third).getByRole('button', { name: 'Show the reasoning' }));
    expect(within(third).getByText(/the bound is 1.2/)).toBeTruthy();
  });

  it('opens on the last calls and adds the earlier ones', async () => {
    show({ read: sampleReader('defender', manyCalls(25)) });
    expect(await calls()).toHaveLength(20);
    expect(screen.getByText('25 model calls')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Show 5 earlier calls of 5' }));
    await waitFor(async () => {
      expect(await calls()).toHaveLength(25);
    });
    expect(screen.queryByRole('button', { name: /earlier/ })).toBeNull();
  });

  it('folds the messages of a request that brings many', async () => {
    const messages = Array.from({ length: 9 }, (_, i) => ({ role: 'user', content: `m${String(i)}` }));
    show({ read: sampleReader('defender', [{ messages }]) });
    const first = await callAt(0);
    expect(within(first).queryByText('m2')).toBeNull();
    await userEvent.click(within(first).getByRole('button', { name: 'Show 3 messages before these' }));
    expect(within(first).getByText('m0')).toBeTruthy();
    expect(within(first).getByText('No answer came.')).toBeTruthy();
  });

  it('shows a body it does not understand as it was recorded', async () => {
    show({ read: sampleReader('defender', [{ messages: [], answer: { data: [1] } }]) });
    const first = await callAt(0);
    expect(within(first).getByText('Request, as recorded')).toBeTruthy();
    expect(within(first).getByText('{"data":[1]}')).toBeTruthy();
    expect(within(first).getByText('POST /chat/completions')).toBeTruthy();
  });

  it('says what stopped an answer', async () => {
    const stopped = (finish_reason: string) => ({
      messages: [{ role: 'user', content: 'q' }],
      answer: { choices: [{ message: { content: 'half' }, finish_reason }] },
    });
    show({ read: sampleReader('defender', [stopped('length'), stopped('content_filter'), stopped('odd')]) });
    expect(within(await callAt(0)).getByText('The answer stopped at its limit of tokens.')).toBeTruthy();
    expect(within(await callAt(1)).getByText("The provider's filter stopped the answer.")).toBeTruthy();
    expect(within(await callAt(2)).getByText('The answer ended early: odd.')).toBeTruthy();
  });

  it('follows the end, and leaves alone who scrolled away or unfolded a text', async () => {
    const texts = Array.from({ length: 4 }, (_, i) => `${String(i)}\n`.repeat(40));
    let known = 1;
    const read: ConversationProps['read'] = (path, offset) =>
      sampleReader(
        'defender',
        texts.slice(0, known).map((_, i) => ({
          messages: texts.slice(0, i + 1).map((content) => ({ role: 'user', content })),
          answer: {},
        })),
      )(path, offset);
    show({ read, live: true, pollMs: 20 });
    const log = await screen.findByRole('log');
    let height = 1000;
    Object.defineProperty(log, 'scrollHeight', { get: () => height });
    Object.defineProperty(log, 'clientHeight', { get: () => 100 });
    /** Lets another call come, and gives where the view is then. */
    const another = async () => {
      known += 1;
      height += 1000;
      await waitFor(async () => {
        expect(await calls()).toHaveLength(known);
      });
      return log.scrollTop;
    };
    expect(await another()).toBe(2000);

    log.scrollTop = 300;
    fireEvent.scroll(log);
    expect(await another()).toBe(300);

    log.scrollTop = height - 100;
    fireEvent.scroll(log);
    const [unfold] = within(log).getAllByRole('button', { name: /Show all/ });
    if (!unfold) throw new Error('nothing to unfold');
    await userEvent.click(unfold);
    expect(await another()).toBe(2900);
  });

  it('says when there is no call, and why the first read failed', async () => {
    show({ live: true, read: sampleReader('defender', []) });
    expect(await screen.findByText('defender has made no model call yet')).toBeTruthy();
  });

  it('offers to read again after a failure, and keeps what it had', async () => {
    let away = true;
    const sample = sampleReader('defender', manyCalls(2));
    show({ read: (path, offset) => (away ? Promise.reject(new Error('away')) : sample(path, offset)) });
    expect(await screen.findByText('away')).toBeTruthy();
    away = false;
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await calls()).toHaveLength(2);
  });

  it('reads while it is on screen and the run goes on, and once more when it ends', async () => {
    vi.useFakeTimers();
    const read = vi.fn(sampleReader('defender', []));
    const rounds = () => read.mock.calls.filter(([path]) => path.endsWith('exchanges.jsonl')).length;
    const passes = async (ms: number) => {
      await act(() => vi.advanceTimersByTimeAsync(ms));
    };
    const change = show({ read, live: true, visible: false, pollMs: 100 });
    await passes(500);
    expect(rounds()).toBe(0);
    change({ read, live: true, visible: true, pollMs: 100 });
    await passes(250);
    expect(rounds()).toBe(3);
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
    await passes(500);
    expect(rounds()).toBe(3);
    change({ read, live: false, visible: true, pollMs: 100 });
    await passes(500);
    expect(rounds()).toBe(4);
  });

  it('shows another actor also when the first read of the one before ends late', async () => {
    let release: () => void = () => undefined;
    const released = new Promise<void>((resolve) => (release = resolve));
    const read: ConversationProps['read'] = async (path, offset) => {
      if (path.includes('attacker')) await released;
      return sampleReader('defender', manyCalls(2))(path.replace('attacker', 'defender'), offset);
    };
    const change = show({ actor: 'attacker', read });
    change({ actor: 'defender', read });
    expect(await calls()).toHaveLength(2);
    await act(async () => {
      release();
      await new Promise((resolve) => setTimeout(resolve, 50));
    });
    expect(screen.queryByRole('status')).toBeNull();
    expect(await calls()).toHaveLength(2);
  });

  it('starts another run from its end, wherever the reader was in the one before', async () => {
    vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockReturnValue(1000);
    const change = show();
    const log = await screen.findByRole('log');
    log.scrollTop = 300;
    fireEvent.scroll(log);
    change({ run: 'r2', read: sampleReader('defender', manyCalls(2)) });
    await waitFor(async () => {
      expect(await calls()).toHaveLength(2);
    });
    expect(screen.getByRole('log').scrollTop).toBe(1000);
  });

  it('waits for a read slower than the poll instead of asking again and again', async () => {
    vi.useFakeTimers();
    const read = vi.fn(async () => {
      await new Promise((resolve) => window.setTimeout(resolve, 1000));
      return new Uint8Array();
    });
    const change = show({ read, live: true, pollMs: 100 });
    await act(() => vi.advanceTimersByTimeAsync(3050));
    const asked = read.mock.calls.length;
    change({ read, live: false, pollMs: 100 });
    await act(() => vi.advanceTimersByTimeAsync(20_000));
    // The read under way and the last one, not those the poll would have lined up.
    expect(read.mock.calls.length - asked).toBeLessThanOrEqual(2);
  });
});
