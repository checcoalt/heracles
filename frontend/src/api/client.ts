import { createClient } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-web';
import { ControlService } from './generated/heracles/v1/control_pb';
import { DiagnosticsService } from './generated/heracles/v1/diagnostics_pb';
import { HostUsageService } from './generated/heracles/v1/hostusage_pb';
import { ManagementService } from './generated/heracles/v1/management_pb';
import { TutorialService } from './generated/heracles/v1/tutorial_pb';
import { VersionControlService } from './generated/heracles/v1/vcs_pb';
import { EditingService } from './generated/heracles/v1/editing_pb';
import { GitHubService } from './generated/heracles/v1/github_pb';

/**
 * Connect transport on the page's own origin: the backend serves the app in production and Vite
 * proxies it in development, so no backend host is ever named here.
 */
const transport = createConnectTransport({ baseUrl: '/' });

/** The one client of each service, shared by every caller. */
export const controlClient = createClient(ControlService, transport);
export const diagnosticsClient = createClient(DiagnosticsService, transport);
export const hostUsageClient = createClient(HostUsageService, transport);
export const managementClient = createClient(ManagementService, transport);
/** Management in binary, for uploaded bytes: JSON would carry them as base64, a third larger. */
export const uploadClient = createClient(
  ManagementService,
  createConnectTransport({ baseUrl: '/', useBinaryFormat: true }),
);
export const tutorialClient = createClient(TutorialService, transport);
export const vcsClient = createClient(VersionControlService, transport);
export const editingClient = createClient(EditingService, transport);
export const githubClient = createClient(GitHubService, transport);
