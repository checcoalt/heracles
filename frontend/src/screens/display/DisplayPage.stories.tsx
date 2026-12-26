import type { Meta, StoryObj } from '@storybook/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { DisplayPage } from './DisplayPage';
import { DISPLAY_ROUTE, displayPath } from '../../features/display/displayPath';
import type { DisplayConnector, DisplayHandlers } from './types';

/** A display that draws a still picture and then does what `play` does with its handlers. */
const picture =
  (play: (handlers: DisplayHandlers) => void): DisplayConnector =>
  (_scenario, node, host, handlers) => {
    const canvas = document.createElement('canvas');
    canvas.width = 1024;
    canvas.height = 768;
    canvas.tabIndex = 0;
    canvas.setAttribute('role', 'application');
    canvas.setAttribute('aria-label', `Screen of ${node}`);
    canvas.setAttribute('aria-describedby', handlers.hintId);
    canvas.style.cssText = 'display:block;margin:auto;max-width:100%;max-height:100%;background:#1766c2';
    host.append(canvas);
    // Nothing answers before the page has the display it asked for
    const timer = window.setTimeout(() => {
      play(handlers);
    }, 0);
    return {
      focus: () => {
        canvas.focus();
      },
      releaseKeys: () => undefined,
      sendCtrlAltDel: () => undefined,
      close: () => {
        window.clearTimeout(timer);
        canvas.remove();
      },
    };
  };

const meta = {
  title: 'Screens/Display/DisplayPage',
  component: DisplayPage,
  args: {
    connect: picture((h) => {
      h.onConnect();
    }),
  },
  argTypes: { connect: { control: false } },
  parameters: { layout: 'fullscreen' },
  // Mounts the page at its address, as the router does.
  decorators: [
    (Story) => (
      <MemoryRouter initialEntries={[displayPath('swat-s1', 'eng-ws')]}>
        <Routes>
          <Route path={DISPLAY_ROUTE} element={<Story />} />
        </Routes>
      </MemoryRouter>
    ),
  ],
} satisfies Meta<typeof DisplayPage>;

export default meta;
type Story = StoryObj<typeof meta>;

/** The vm's screen, with the keyboard in it. */
export const Connected: Story = {};
/** The backend has not answered yet. */
export const Connecting: Story = { args: { connect: picture(() => undefined) } };
/** The vm is still booting: the page opens the display again until it answers. */
export const Starting: Story = {
  args: {
    connect: picture((h) => {
      h.onEnd({ reason: 'the vm is not ready yet; try again when it has booted', retry: true });
    }),
  },
};
/** The connection ended: the reason, and the way to connect again. */
export const Lost: Story = {
  args: {
    connect: picture((h) => {
      h.onEnd({ reason: 'The connection closed. The VM may have stopped.', retry: false });
    }),
  },
};
