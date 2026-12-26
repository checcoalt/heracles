import { Outlet, useLocation, useMatch } from 'react-router-dom';
import { ToastProvider, TooltipLayer } from '../../components';
import { helpFor } from '../../features/help/helpTopics';
import { usePageScroll } from '../../hooks/usePageScroll';
import { useKeepNotifications } from '../../hooks/useKeepNotifications';
import {
  CpuIcon,
  DiagnosticsNavIcon,
  DockerLogo,
  DocsIcon,
  HelpIcon,
  ObservedRunsIcon,
  ScenariosIcon,
  SettingsIcon,
  StorageIcon,
  TutorialsIcon,
} from '../../icons';
import { GitHubProvider } from '../../features/github';
import { githubApi } from '../../api/github';
import { Sidebar, type NavItem } from '../Sidebar/Sidebar';
import './AppShell.css';

/** The app's sections, in the order of the old app. */
const SECTIONS: readonly NavItem[] = [
  { to: '/scenarios', label: 'Scenarios', icon: ScenariosIcon },
  { to: '/my-nodes', label: 'My nodes', icon: CpuIcon },
  { to: '/vm-images', label: 'VM images', icon: StorageIcon },
  { to: '/docker', label: 'Docker', icon: DockerLogo },
  { to: '/observed-runs', label: 'Observed runs', icon: ObservedRunsIcon },
  { to: '/diagnostics', label: 'Diagnostics', icon: DiagnosticsNavIcon },
  { to: '/tutorials', label: 'Tutorials', icon: TutorialsIcon },
  { to: '/docs', label: 'Docs', icon: DocsIcon },
  { to: '/settings', label: 'Settings', icon: SettingsIcon },
];

/** The frame of every page: skip link, navigation, the page, and the shared tooltip layer. */
export function AppShell() {
  const { pathname } = useLocation();
  usePageScroll();
  // The scenario editor needs the room: the rail, without touching the saved choice.
  const inEditor = useMatch('/scenarios/:id') !== null;
  const [keepNotifications] = useKeepNotifications();
  const help: NavItem = { to: helpFor(pathname), label: 'Help for this page', icon: HelpIcon };
  return (
    <ToastProvider keepAll={keepNotifications}>
      {/* The browser's GitHub session, read from the backend. */}
      <GitHubProvider calls={githubApi}>
        <div className="hs-shell">
          <a className="hs-shell__skip" href="#main">
            Skip to content
          </a>
          <Sidebar
            items={SECTIONS}
            footer={pathname.startsWith('/docs') ? [] : [help]}
            forceCollapsed={inEditor}
          />
          <main className="hs-shell__main" id="main" tabIndex={-1}>
            <Outlet />
          </main>
          <TooltipLayer />
        </div>
      </GitHubProvider>
    </ToastProvider>
  );
}
