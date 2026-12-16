import type { Meta, StoryObj } from '@storybook/react';
import { DiffView } from './DiffView';

const DIFF = `diff --git a/src/files/plc/plant.py b/src/files/plc/plant.py
--- a/src/files/plc/plant.py
+++ b/src/files/plc/plant.py
@@ -4,7 +4,9 @@ import math
 TANK_AREA_M2 = 1.5
-INFLOW_MAX = 0.02
+INFLOW_MAX = 0.025
+OUTFLOW_MAX = 0.02


 def step(level, inflow, outflow, dt):
@@ -20,3 +22,3 @@ def step(level, inflow, outflow, dt):
-    return max(0.0, level)
+    return max(0.0, min(level, 1.2))
\\ No newline at end of file`;

const meta = {
  title: 'Data/DiffView',
  component: DiffView,
  args: { diff: DIFF, label: 'Changes to plc/plant.py' },
} satisfies Meta<typeof DiffView>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Two hunks: line numbers in the old and new file, removed and added lines tinted and signed. */
export const TwoHunks: Story = {};

/** A file with no text changes, such as a binary file. */
export const NoTextChanges: Story = { args: { diff: '', emptyText: 'A binary file: no text to compare.' } };
