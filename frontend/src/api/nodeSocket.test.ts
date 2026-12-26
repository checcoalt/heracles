import { describe, expect, it } from 'vitest';
import { nodeSocketUrl } from './nodeSocket';

describe('nodeSocketUrl', () => {
  it('follows the page TLS and escapes the names', () => {
    expect(nodeSocketUrl('http://127.0.0.1:5174', 'swat s1', 'plc/1', 'shell')).toBe(
      'ws://127.0.0.1:5174/ws/scenarios/swat%20s1/nodes/plc%2F1/shell',
    );
    expect(nodeSocketUrl('https://lab.example', 'a', 'b', 'display')).toBe(
      'wss://lab.example/ws/scenarios/a/nodes/b/display',
    );
  });
});
