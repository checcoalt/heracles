import type { Meta, StoryObj } from '@storybook/react';
import { PlusIcon, UploadIcon } from '../../icons';
import { Button } from '../Button';
import { PageHeader } from './PageHeader';

const ACTIONS = (
  <>
    <Button label="Import" icon={UploadIcon} />
    <Button label="New scenario" icon={PlusIcon} variant="primary" />
  </>
);

const meta = {
  title: 'Layout/PageHeader',
  component: PageHeader,
  args: { title: 'Scenarios', summary: '47 scenarios, 2 running', actions: ACTIONS },
  parameters: { layout: 'padded' },
} satisfies Meta<typeof PageHeader>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Default: Story = {};

export const TitleOnly: Story = { args: { summary: undefined, actions: undefined } };

/** In a narrow box the actions wrap under the title. */
export const Narrow: Story = {
  decorators: [
    (S) => (
      <div style={{ width: '20rem' }}>
        <S />
      </div>
    ),
  ],
};
