import { isRouteErrorResponse, useNavigate, useRouteError } from 'react-router-dom';
import { Button, EmptyState, PageHeader } from '../components';
import { errorMessage } from '../format/errorMessage';
import { AlertIcon } from '../icons';

/** What went wrong, in one sentence: the status of a failed route, or the error's own message. */
export function routeErrorText(error: unknown): string {
  if (isRouteErrorResponse(error)) return `${String(error.status)} ${error.statusText}`.trim();
  return errorMessage(error);
}

/** Shown in place of a page that failed to render or to load; the navigation stays usable. */
export function ErrorPage() {
  const error = useRouteError();
  const navigate = useNavigate();
  return (
    <div className="hs-page">
      <PageHeader title="This page stopped working" />
      <EmptyState
        icon={AlertIcon}
        tone="danger"
        title="Heracles could not show this page"
        actions={
          <>
            <Button
              label="Reload the page"
              variant="primary"
              onClick={() => {
                window.location.reload();
              }}
            />
            <Button
              label="Go to scenarios"
              onClick={() => {
                void navigate('/scenarios');
              }}
            />
          </>
        }
      >
        {routeErrorText(error)} Your scenarios are not affected: reload, or go back to the list.
      </EmptyState>
    </div>
  );
}
