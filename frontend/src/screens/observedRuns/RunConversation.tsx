import { useState } from 'react';
import { Conversation } from '../../features/conversation/Conversation';
import type { ReadRunFile } from '../../features/conversation/reader';
import { ActorChoice } from './ActorChoice';
import { runKey } from './runs';
import type { ObservedRun } from './types';

export interface RunConversationProps {
  run: ObservedRun;
  /** The run's actors, at least one. */
  actors: readonly string[];
  /** Reads one file of the run from a byte on. */
  read: ReadRunFile;
  /** Whether the tab is the one on screen. */
  visible: boolean;
}

/** What the actors of a run said to their models and were answered, one actor at a time. */
export function RunConversation({ run, actors, read, visible }: RunConversationProps) {
  const [actor, setActor] = useState(actors[0] ?? '');
  return (
    <div className="sc-runs-panel">
      <div className="sc-runs-toolbar">
        <ActorChoice actors={actors} value={actor} onChange={setActor} alone={`Conversation of ${actor}`} />
      </div>
      <Conversation run={runKey(run)} actor={actor} read={read} live={run.inProgress} visible={visible} />
    </div>
  );
}
