/** A place in the documentation: a page (its address under /docs) and, optionally, one of its headings. */
export interface HelpTopic {
  slug: string;
  heading?: string;
}

/**
 * The guide's section for each part of the app, by the first segment of its route. A test checks
 * every entry against the compiled guide, so a renamed page or heading fails the build.
 */
export const HELP_TOPICS: Readonly<Record<string, HelpTopic>> = {
  settings: { slug: 'config-reference' },
};

/** The guide's first page, for the parts of the app the guide does not cover yet. */
export const HELP_HOME: HelpTopic = { slug: 'guide/what-heracles-is' };

/** The address of a topic under /docs. */
export const helpHref = (topic: HelpTopic) =>
  `/docs/${topic.slug}${topic.heading ? `#${topic.heading}` : ''}`;

/**
 * The help for a route, for "Help for this page": its topic when the guide has one, the guide's
 * first page otherwise.
 */
export function helpFor(pathname: string): string {
  const first = pathname.split('/').find((s) => s !== '') ?? '';
  return helpHref(HELP_TOPICS[first] ?? HELP_HOME);
}
