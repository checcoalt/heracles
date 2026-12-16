import { describe, expect, it } from 'vitest';
import { parseDeployLog, parseLogfmt } from './deployLog';
import { logTime } from './run';

const AT = '2026-12-16T14:02:30.112+01:00';
const local = logTime(new Date(AT));

describe('parseLogfmt', () => {
  it('reads bare and Go-quoted values in order', () => {
    expect(parseLogfmt('a=1 msg="two words" b="say \\"hi\\"" c=')).toEqual([
      ['a', '1'],
      ['msg', 'two words'],
      ['b', 'say "hi"'],
      ['c', ''],
    ]);
  });

  it('decodes every escape strconv.Quote writes', () => {
    expect(parseLogfmt('v="\\x1b[2J\\n\\t\\\\\\u00e9\\U0001f600\\303\\251"')).toEqual([
      ['v', '\x1b[2J\n\t\\é\u{1f600}é'],
    ]);
    expect(parseLogfmt('v="\\xc3\\xa9"')).toEqual([['v', 'é']]);
  });

  it('gives nothing for a line that is not key=value', () => {
    expect(parseLogfmt('panic: runtime error')).toEqual([]);
  });
});

describe('parseDeployLog', () => {
  it('reads slog text lines into records, the console columns apart', () => {
    const text =
      `time=${AT} level=INFO msg="deploy started" component=orchestration scenario_id=demo nodes=3\n` +
      `time=${AT} level=DEBUG source=/src/x.go:12 msg=plan component=deployment\n`;
    expect(parseDeployLog(text)).toEqual([
      {
        time: local,
        level: 'info',
        component: 'orchestration',
        message: 'deploy started',
        attrs: { scenario_id: 'demo', nodes: '3' },
      },
      { time: local, level: 'debug', component: 'deployment', message: 'plan', attrs: {} },
    ]);
  });

  it('reads JSON lines too, with non-text values as JSON', () => {
    const line = JSON.stringify({
      time: AT,
      level: 'WARN',
      msg: 'slow',
      component: 'x',
      waited: 4,
      ok: true,
    });
    expect(parseDeployLog(`${line}\r\n`)).toEqual([
      { time: local, level: 'warn', component: 'x', message: 'slow', attrs: { waited: '4', ok: 'true' } },
    ]);
  });

  it('keeps a line it cannot read, and reads an offset level by its name', () => {
    expect(parseDeployLog('docker: exit 1\n\ntime=x level=ERROR+2 msg=m\n')).toEqual([
      { time: '', level: 'info', message: 'docker: exit 1' },
      { time: 'x', level: 'error', message: 'm', attrs: {} },
    ]);
  });
});
