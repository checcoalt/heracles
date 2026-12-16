import { compileGuide, splitGuide } from '../../../build/guide/compile';
import type { DocsManifest, GuidePageBody } from '../../../build/guide/types';
import { SAMPLE_MARKDOWN } from '../../test/proseSample';

/** A small documentation of four pages in two sections, compiled as the build compiles the real one. */
const FILES: Record<string, string> = {
  'guide/what-heracles-is.md': `# What Heracles is

Heracles builds, runs and observes scenarios of operational technology systems.

## Framework, scenario and experiment

The framework provides the mechanisms; a scenario configures the environment. Read
[Deploy and watch](deploy-and-watch.md) next.
`,
  'guide/deploy-and-watch.md': SAMPLE_MARKDOWN,
  'guide/recording.md': `# Recording runs and snapshots

## Take a snapshot

A snapshot saves the memory and disks of every VM node, so a run can restart from the same point.

## Limits

A snapshot covers VM nodes only. Container state is not saved.
`,
  'modules/backend/orchestration/session.md': `# orchestration/session

## Purpose

A session runs one scenario: it deploys it, watches it and tears it down. See
[recording](../../../guide/recording.md#take-a-snapshot).

\`\`\`mermaid
sequenceDiagram
  participant API
  participant Session
  API->>Session: Deploy
  Session-->>API: progress lines
\`\`\`
`,
};

export const SAMPLE_MANIFEST: DocsManifest = {
  sections: [
    {
      title: 'Guide',
      chapters: [
        { title: 'Getting started', pages: ['guide/what-heracles-is.md'] },
        { title: 'Running', pages: ['guide/deploy-and-watch.md', 'guide/recording.md'] },
      ],
    },
    {
      title: 'Reference',
      chapters: [
        {
          title: 'Backend modules',
          pages: [{ file: 'modules/backend/orchestration/session.md', label: 'orchestration/session' }],
        },
      ],
    },
  ],
};

const compiled = compileGuide(SAMPLE_MANIFEST, {
  read: (file) => FILES[file] ?? '',
  exists: () => true,
  markdownFiles: () => Object.keys(FILES),
});
const { index, bodies } = splitGuide(compiled.guide);
export const SAMPLE_GUIDE = index;
export const SAMPLE_SEARCH = compiled.search;

/** Loads a sample page's text, as the app loads a page's chunk. */
export const loadSamplePage = (slug: string): Promise<GuidePageBody> => {
  const body = bodies[slug];
  return body ? Promise.resolve(body) : Promise.reject(new Error(`no page ${slug}`));
};
