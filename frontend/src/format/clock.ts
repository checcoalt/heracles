/** The time of day on a 24-hour clock, "14:05", or "14:05:09" with seconds. */
export function clock(d: Date, seconds = false): string {
  return d.toLocaleTimeString('en-GB', {
    hour: '2-digit',
    minute: '2-digit',
    ...(seconds && { second: '2-digit' }),
  });
}
