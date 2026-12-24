const IPV4 = /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/;

/** Whether `s` is an IPv4 address. */
export function isIpv4(s: string): boolean {
  return IPV4.test(s);
}

/** Whether `s` is an IPv4 address with its prefix length: "10.10.0.11/24". */
export function isCidr(s: string): boolean {
  const [ip = '', prefix = '', ...rest] = s.split('/');
  return rest.length === 0 && isIpv4(ip) && /^(\d|[12]\d|3[0-2])$/.test(prefix);
}
