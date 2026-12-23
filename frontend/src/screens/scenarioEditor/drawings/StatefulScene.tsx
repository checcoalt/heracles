import { useState } from 'react';
import { AnnotatedScene, type AnnotatedSceneProps } from './AnnotatedScene';
import type { Point } from './drawGeometry';
import type { DrawTool } from './types';

/** An AnnotatedScene that keeps its own drawings, for stories and tests; `drawings`, `selected` and `tool` start it. */
export function StatefulScene({
  onChange,
  selected: firstSelected,
  tool: firstTool,
  ...props
}: Pick<AnnotatedSceneProps, 'drawings' | 'nodes' | 'zoom' | 'width' | 'height' | 'label'> &
  Partial<AnnotatedSceneProps>) {
  const [drawings, setDrawings] = useState(props.drawings);
  const [moved, setMoved] = useState<Record<string, Point>>({});
  const [selected, setSelected] = useState(firstSelected);
  const [tool, setTool] = useState<DrawTool | undefined>(firstTool);
  return (
    <AnnotatedScene
      onCommit={() => undefined}
      {...props}
      nodes={props.nodes.map((p) => {
        const at = moved[p.node.name];
        return at ? { ...p, x: at[0], y: at[1] } : p;
      })}
      drawings={drawings}
      onChange={(next) => {
        setDrawings(next);
        onChange?.(next);
      }}
      onNodesMove={(next) => {
        setMoved((m) => ({ ...m, ...next }));
      }}
      selected={selected}
      onSelectedChange={setSelected}
      tool={tool}
      onToolChange={setTool}
    />
  );
}
