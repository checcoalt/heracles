import { Banner } from '../../components';

/** GitHub is on but this configuration cannot use it: the reasons the backend gave, one per line. */
export function GitHubUnavailable({ problems }: { problems: readonly string[] }) {
  return (
    <Banner tone="danger" title="GitHub cannot be used with this configuration">
      <ul className="sc-gh-problems">
        {problems.map((p) => (
          <li key={p}>{p}</li>
        ))}
      </ul>
    </Banner>
  );
}
