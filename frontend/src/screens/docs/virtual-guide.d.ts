/** The documentation compiled from docs/ by build/guide/plugin.ts: the contents and each page's loader. */
declare module 'virtual:heracles-guide' {
  const index: import('../../../build/guide/types').GuideIndex;
  export default index;
  /** One loader per page, by slug: each page's text is its own chunk. */
  export const loaders: Record<
    string,
    () => Promise<{ default: import('../../../build/guide/types').GuidePageBody }>
  >;
}

/** The search sections, a separate chunk loaded on the first search. */
declare module 'virtual:heracles-guide-search' {
  const sections: import('../../../build/guide/types').SearchSection[];
  export default sections;
}
