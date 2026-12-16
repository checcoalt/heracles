import { useNavigate } from 'react-router-dom';
import { Button, EmptyState, PageHeader } from '../components';
import { SearchIcon } from '../icons';

/** Any address the app does not know. */
export function NotFoundPage() {
  const navigate = useNavigate();
  return (
    <div className="hs-page">
      <PageHeader title="Page not found" />
      <EmptyState
        icon={SearchIcon}
        title="This address is not a page of Heracles"
        actions={
          <Button
            label="Go to scenarios"
            onClick={() => {
              void navigate('/scenarios');
            }}
          />
        }
      >
        Check the address, or start again from the scenarios.
      </EmptyState>
    </div>
  );
}
