import { GitHubAccountSection, useOptionalGitHub } from '../../../features/github';

/** The connected GitHub account, from the app's GitHubProvider; a note where there is none. */
export function GitHubAccount() {
  const github = useOptionalGitHub();
  return (
    <section className="sc-settings__section" aria-labelledby="sc-gh-account">
      <h3 className="sc-settings__section-title" id="sc-gh-account">
        GitHub account
      </h3>
      {github ? (
        <GitHubAccountSection />
      ) : (
        <p className="sc-settings__note">The GitHub account is not available in this view.</p>
      )}
    </section>
  );
}
