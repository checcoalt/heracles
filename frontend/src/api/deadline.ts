import type { DescMethod } from '@bufbuild/protobuf';
import { Code, ConnectError, type Interceptor } from '@connectrpc/connect';
import { ControlService } from './generated/heracles/v1/control_pb';
import { ManagementService } from './generated/heracles/v1/management_pb';
import { VersionControlService } from './generated/heracles/v1/vcs_pb';

/** How long a page waits for what it reads. */
const READ_SECONDS = 30;

/** The calls that read; the others act, and the backend bounds them. */
const READS = /^(Get|List|Inspect|Read|Status|Metrics)/;

/**
 * The reads that may well take longer: Docker measures its disk use, a remote repository is fetched,
 * the signals of an OpenPLC project are compiled, a starting VM is waited for its snapshots.
 */
const SLOW_READS: ReadonlySet<DescMethod> = new Set<DescMethod>([
  ControlService.method.listDockerResources,
  ControlService.method.listSnapshots,
  ManagementService.method.listNodeSignals,
  VersionControlService.method.inspectRemoteRepository,
  VersionControlService.method.listRemoteScenarios,
]);

/**
 * Ends a read the backend accepts and never answers, so its page can say so and offer Retry. Streams,
 * which carry whole files, are left to run.
 */
export const readsAnswerInTime: Interceptor = (next) => async (req) => {
  if (req.stream || !READS.test(req.method.name) || SLOW_READS.has(req.method)) return next(req);
  const late = new AbortController();
  const timer = window.setTimeout(() => {
    late.abort();
  }, READ_SECONDS * 1000);
  try {
    return await next({ ...req, signal: AbortSignal.any([req.signal, late.signal]) });
  } catch (e) {
    if (!late.signal.aborted) throw e;
    throw new ConnectError(
      `The backend did not answer within ${String(READ_SECONDS)} seconds.`,
      Code.DeadlineExceeded,
    );
  } finally {
    window.clearTimeout(timer);
  }
};
