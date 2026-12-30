import { atEnd } from '../../hooks/atEnd';
import { createContext, useContext, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { Banner, Button, EmptyState, Skeleton, Tag, formatFull } from '../../components';
import { clock } from '../../format/clock';
import { count } from '../../format/plural';
import {
  AssistantIcon,
  FailIcon,
  FixIcon,
  FlowIcon,
  NoteIcon,
  SettingsIcon,
  UserIcon,
  WarningIcon,
  type IconComponent,
} from '../../icons';
import { LoadFailedNotice } from '../loading/LoadFailed';
import { callDuration, callStatus } from './exchanges';
import type { ToolCall, Turn } from './messages';
import { PAGE, type Exchange } from './reader';
import { useConversation, type ConversationOptions } from './useConversation';
import './Conversation.css';

export interface ConversationProps extends ConversationOptions {
  /** What names the run among all of them: another run, or another actor, starts anew. */
  run: string;
  /** What the bar offers beside the count, such as the link to the run. */
  action?: ReactNode;
}

/** A text longer than this shows its beginning, with a button for the rest. */
const FOLD_LINES = 12;
const FOLD_CHARS = 1200;

/** A request that brings more messages than this shows the last ones, with a button for the rest. */
const FOLD_TURNS = 6;

/** Who speaks, by the role of the message. */
const SPEAKERS: Readonly<Record<string, { label: string; icon: IconComponent }>> = {
  system: { label: 'System', icon: SettingsIcon },
  developer: { label: 'Developer', icon: SettingsIcon },
  user: { label: 'User', icon: UserIcon },
  assistant: { label: 'Assistant', icon: AssistantIcon },
  tool: { label: 'Tool result', icon: FixIcon },
};

/** Why an answer stopped before it was whole, by the provider's word for it. */
const STOPPED: Readonly<Record<string, string>> = {
  length: 'The answer stopped at its limit of tokens.',
  content_filter: "The provider's filter stopped the answer.",
};

/** Called when the reader unfolds something: the view then stays where it is. */
const Unfolding = createContext<() => void>(() => undefined);

/** What is folded: whether it is open, and the button's way to change that. */
function useFold(): [boolean, () => void] {
  const [open, setOpen] = useState(false);
  const unfolding = useContext(Unfolding);
  return [
    open,
    () => {
      unfolding();
      setOpen((o) => !o);
    },
  ];
}

/** A text as it was written; a long one is folded to its beginning. */
function LongText({ text }: { text: string }) {
  const [open, toggle] = useFold();
  const id = useId();
  const lines = text.split('\n');
  const long = lines.length > FOLD_LINES || text.length > FOLD_CHARS;
  const size = lines.length > FOLD_LINES ? count(lines.length, 'line') : count(text.length, 'character');
  const shown = long && !open ? lines.slice(0, FOLD_LINES).join('\n').slice(0, FOLD_CHARS) : text;
  return (
    <>
      <pre id={id} className="sc-convo__text">
        {shown}
      </pre>
      {long && (
        <Button
          label={open ? 'Show less' : `Show all, ${size}`}
          variant="ghost"
          size="sm"
          aria-expanded={open}
          aria-controls={id}
          onClick={toggle}
        />
      )}
    </>
  );
}

/** What the model reasoned, closed until asked for. */
function Reasoning({ text }: { text: string }) {
  const [open, toggle] = useFold();
  return (
    <>
      <Button
        label={open ? 'Hide the reasoning' : 'Show the reasoning'}
        variant="ghost"
        size="sm"
        aria-expanded={open}
        onClick={toggle}
      />
      {open && <LongText text={text} />}
    </>
  );
}

/** Tool arguments laid out when they are JSON, else as they came. */
function argsText(args: string): string {
  try {
    return JSON.stringify(JSON.parse(args), null, 2);
  } catch {
    return args;
  }
}

/** Something said: the speaker, then what it says. */
function Said({ label, icon: Icon, children }: { label: string; icon: IconComponent; children: ReactNode }) {
  return (
    <div className="sc-convo__turn">
      <p className="sc-convo__speaker">
        <Icon className="hs-icon" aria-hidden />
        {label}
      </p>
      <div className="sc-convo__said">{children}</div>
    </div>
  );
}

/** One message: its text, the reasoning before it and the tools it calls. */
function TurnView({ turn, toolOf }: { turn: Turn; toolOf: (id: string) => string | undefined }) {
  const { label, icon } = SPEAKERS[turn.role] ?? { label: turn.role, icon: NoteIcon };
  const tool = turn.answers && toolOf(turn.answers);
  return (
    <Said label={tool ? `Result of ${tool}` : label} icon={icon}>
      {turn.thinking && <Reasoning text={turn.thinking} />}
      {turn.text && <LongText text={turn.text} />}
      {turn.calls?.map((c: ToolCall, i) => (
        <div key={i} className="sc-convo__tool">
          <p className="sc-convo__speaker">
            <FixIcon className="hs-icon" aria-hidden />
            {`Calls ${c.name}`}
          </p>
          {c.args && <LongText text={argsText(c.args)} />}
        </div>
      ))}
      {!turn.text && !turn.calls && <p className="sc-convo__quiet">No text.</p>}
    </Said>
  );
}

/** A remark of the page about the conversation, not something said in it. */
function Remark({ icon: Icon, children }: { icon: IconComponent; children: ReactNode }) {
  return (
    <p className="sc-convo__remark">
      <Icon className="hs-icon" aria-hidden />
      <span>{children}</span>
    </p>
  );
}

/** The messages a request brings, the last ones first when they are many. */
function RequestTurns({
  turns,
  toolOf,
}: {
  turns: readonly Turn[];
  toolOf: (id: string) => string | undefined;
}) {
  const [all, toggle] = useFold();
  const hidden = all ? 0 : Math.max(0, turns.length - FOLD_TURNS);
  return (
    <>
      {hidden > 0 && (
        <Button
          label={`Show ${count(hidden, 'message')} before these`}
          variant="ghost"
          size="sm"
          onClick={toggle}
        />
      )}
      {turns.slice(hidden).map((t, i) => (
        <TurnView key={hidden + i} turn={t} toolOf={toolOf} />
      ))}
    </>
  );
}

/** One model call: when, to whom and at what cost, what the actor said and what it was answered. */
function ExchangeView({
  exchange: { call, request, reply },
  before,
  toolOf,
}: {
  exchange: Exchange;
  /** The exchange before it, for a change of provider. */
  before: Exchange | undefined;
  toolOf: (id: string) => string | undefined;
}) {
  const started = new Date(call.started);
  const status = callStatus(call);
  const model = reply.content?.model ?? request.content?.model;
  const tokens = reply.content?.tokens;
  const stopped = reply.content?.stopped;
  const cut =
    reply.note ??
    (stopped && (STOPPED[stopped] ?? `The answer ended early: ${stopped}.`)) ??
    (reply.content?.cut ? 'The answer ends before its last event.' : undefined);
  return (
    <li className="sc-convo__call">
      {before && before.call.provider !== call.provider && (
        <Remark icon={FlowIcon}>{`Moved from ${before.call.provider} to ${call.provider}.`}</Remark>
      )}
      <p className="sc-convo__facts">
        <time dateTime={call.started} data-tip={formatFull(started)}>
          {clock(started, true)}
        </time>
        <span className="sc-convo__name">{call.provider}</span>
        {model && <span className="sc-convo__name">{model}</span>}
        {!request.content && <span className="sc-convo__name">{`${call.method} ${call.uri}`}</span>}
        {status.tone !== 'success' && <Tag label={status.label} tone={status.tone} icon={FailIcon} />}
        <span>{callDuration(call)}</span>
        {tokens && <span>{`${String(tokens.input)} tokens in, ${String(tokens.output)} out`}</span>}
      </p>
      {request.content?.follows === false && (
        <Remark icon={NoteIcon}>This request does not go on from the call before.</Remark>
      )}
      {request.note && <Remark icon={WarningIcon}>{request.note}</Remark>}
      {request.content && <RequestTurns turns={request.content.turns} toolOf={toolOf} />}
      {request.raw && (
        <Said label="Request, as recorded" icon={UserIcon}>
          <LongText text={request.raw} />
        </Said>
      )}
      {reply.content?.turns.map((t, i) => (
        <TurnView key={i} turn={t} toolOf={toolOf} />
      ))}
      {reply.raw && (
        <Said label="Answer, as recorded" icon={AssistantIcon}>
          <LongText text={reply.raw} />
        </Said>
      )}
      {reply.content?.error && (
        <Remark icon={FailIcon}>{`The provider refused: ${reply.content.error}`}</Remark>
      )}
      {cut && <Remark icon={WarningIcon}>{cut}</Remark>}
    </li>
  );
}

/** The name of each tool the assistant called, by the id of the call. */
function toolNames(exchanges: readonly Exchange[]): Map<string, string> {
  const turns = exchanges.flatMap((e) => [
    ...(e.request.content?.turns ?? []),
    ...(e.reply.content?.turns ?? []),
  ]);
  return new Map(turns.flatMap((t) => t.calls ?? []).map((c) => [c.id, c.name]));
}

/**
 * The conversation of an AI actor with its models, from the calls the observer recorded in the run:
 * who says what, the tools called and their results, when, through which provider and model, and what
 * failed. It opens on the last calls, follows the end while the run goes on, and reads what is new
 * every few seconds while it is on screen.
 */
export function Conversation({ run, ...props }: ConversationProps) {
  return <ActorConversation key={`${run}/${props.actor}`} {...props} />;
}

/** The conversation of one actor in one run, for as long as it is shown. */
function ActorConversation({ action, ...options }: Omit<ConversationProps, 'run'>) {
  const { actor, live } = options;
  const { conversation, failure, busy, onEarlier, onRetry } = useConversation(options);
  const scroller = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const exchanges = conversation?.exchanges;

  // New calls keep a reader at the end there, and leave alone one who scrolled away or unfolded a text.
  useLayoutEffect(() => {
    const el = scroller.current;
    if (el && following.current) el.scrollTop = el.scrollHeight;
  }, [exchanges, options.visible]);

  if (!conversation)
    return failure ? (
      <LoadFailedNotice what={`the conversation of ${actor}`} reason={failure} onRetry={onRetry} />
    ) : (
      <div
        className="sc-convo"
        role="status"
        aria-busy="true"
        aria-label={`Reading the conversation of ${actor}`}
      >
        <Skeleton width={0.4} />
        <Skeleton width={0.8} />
      </div>
    );

  const stopFollowing = () => {
    following.current = false;
  };
  const { earlier, unreadable } = conversation;
  const total = earlier + conversation.exchanges.length;
  const tools = toolNames(conversation.exchanges);
  const toolOf = (id: string) => tools.get(id);
  return (
    <section className="sc-convo" aria-label={`Conversation of ${actor}`}>
      <div className="sc-convo__bar">
        <span className="sc-convo__quiet">{count(total, 'model call')}</span>
        {action}
      </div>
      {failure && (
        <Banner
          tone="warning"
          live
          title="What is new could not be read."
          actions={<Button label="Retry" size="sm" onClick={onRetry} />}
        >
          {failure}
        </Banner>
      )}
      {unreadable > 0 && (
        <Banner tone="warning" title={`${count(unreadable, 'recorded call')} could not be read.`}>
          The index of the calls holds lines that are no records; the others are shown.
        </Banner>
      )}
      {total === 0 ? (
        <EmptyState
          compact
          icon={AssistantIcon}
          title={live ? `${actor} has made no model call yet` : `${actor} made no model call in this run`}
        />
      ) : (
        <div
          ref={scroller}
          className="sc-convo__calls"
          role="log"
          aria-live="off"
          aria-label={`Model calls of ${actor}`}
          tabIndex={0}
          onScroll={(e) => {
            following.current = atEnd(e.currentTarget);
          }}
        >
          {earlier > 0 && (
            <Button
              label={`Show ${count(Math.min(PAGE, earlier), 'earlier call')} of ${String(earlier)}`}
              size="sm"
              busy={busy}
              onClick={onEarlier}
            />
          )}
          <Unfolding value={stopFollowing}>
            <ol className="sc-convo__list">
              {conversation.exchanges.map((e, i) => (
                <ExchangeView
                  key={e.call.id}
                  exchange={e}
                  before={conversation.exchanges[i - 1]}
                  toolOf={toolOf}
                />
              ))}
            </ol>
          </Unfolding>
        </div>
      )}
    </section>
  );
}
