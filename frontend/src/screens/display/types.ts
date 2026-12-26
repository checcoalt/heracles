/** Why a display ended, in a sentence, and whether it may open in a while by itself. */
export interface DisplayEnd {
  reason: string;
  retry: boolean;
}

/** What the page gives a display: its calls back, and the text that describes the screen. */
export interface DisplayHandlers {
  /** The screen of the vm shows. */
  onConnect: () => void;
  /** The display could not open, or its connection ended; not called for a close this side asked for. */
  onEnd: (end: DisplayEnd) => void;
  /** The id of the element that says which keys leave the screen. */
  hintId: string;
}

/** The screen of a vm, drawn in the element it was opened in. */
export interface DisplayScreen {
  /** Gives the keyboard to the vm. */
  focus: () => void;
  /** Lets go of every key the vm holds down, as the keyboard leaves it. */
  releaseKeys: () => void;
  sendCtrlAltDel: () => void;
  close: () => void;
}

/** Opens a vm's display in `host`: noVNC on the backend's WebSocket, or a stand-in in stories and tests. */
export type DisplayConnector = (
  scenario: string,
  node: string,
  host: HTMLElement,
  handlers: DisplayHandlers,
) => DisplayScreen;
