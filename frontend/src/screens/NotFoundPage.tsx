import { Link } from 'react-router-dom';
import { EmptyState, PageHeader } from '../components';
import { SearchIcon } from '../icons';

/** Any address the app does not know. */
export function NotFoundPage() {
  return (
    <div className="hs-page">
      <PageHeader title="Page not found" />
      <EmptyState
        icon={SearchIcon}
        title="This address is not a page of Heracles"
        actions={<Link to="/scenarios">Go to scenarios</Link>}
      >
        Check the address, or start again from the scenarios.
      </EmptyState>
    </div>
  );
}
