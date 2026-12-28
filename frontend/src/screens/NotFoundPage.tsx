import { ButtonLink, EmptyState, PageHeader } from '../components';
import { SearchIcon } from '../icons';

/** Any address the app does not know. */
export function NotFoundPage() {
  return (
    <div className="hs-page">
      <PageHeader title="Page not found" />
      <EmptyState
        icon={SearchIcon}
        title="This address is not a page of Heracles"
        actions={<ButtonLink label="Go to scenarios" to="/scenarios" />}
      >
        Check the address, or start again from the scenarios.
      </EmptyState>
    </div>
  );
}
