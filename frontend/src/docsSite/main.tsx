import '@fontsource/geist/latin-400.css';
import '@fontsource/geist/latin-500.css';
import '@fontsource/geist/latin-600.css';
import '@fontsource/geist-mono/latin-400.css';
import '@fontsource/geist-mono/latin-500.css';
import '../styles/tokens.css';
import '../styles/reset.css';
import '../styles/global.css';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { createBrowserRouter, Navigate, RouterProvider } from 'react-router-dom';
import { DocsSite } from './DocsSite';

/**
 * The public documentation site: the app's Docs page on its own, at the same /docs addresses,
 * under the site's base path (/heracles/ on GitHub Pages). The theme follows the system.
 */
const router = createBrowserRouter(
  [
    { path: '/', element: <Navigate to="/docs" replace /> },
    { path: '/docs/*', element: <DocsSite /> },
    { path: '*', element: <Navigate to="/docs" replace /> },
  ],
  { basename: import.meta.env.BASE_URL },
);

const root = document.getElementById('root');
if (!root) throw new Error('docs-site.html has no #root element');
createRoot(root).render(
  <StrictMode>
    <RouterProvider router={router} />
  </StrictMode>,
);
