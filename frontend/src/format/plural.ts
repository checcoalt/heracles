/** A count with its noun: "1 commit", "3 changes", "2 entries" with an irregular plural. */
export function count(n: number, one: string, many = `${one}s`): string {
  return `${String(n)} ${n === 1 ? one : many}`;
}
