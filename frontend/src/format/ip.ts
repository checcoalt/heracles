const IPV4 = /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/;

/** Whether `s` is an IPv4 address. */
export function isIpv4(s: string): boolean {
  return IPV4.test(s);
}

/** Whether `s` is an IPv6 address. */
function isIpv6(s: string): boolean {
  return /^[0-9a-f:.]+$/i.test(s) && URL.canParse(`http://[${s}]`);
}

/** Whether `s` is an IP address, of either family. */
export function isIp(s: string): boolean {
  return isIpv4(s) || isIpv6(s);
}

/** Whether `s` is an IP address with its prefix length: "10.10.0.11/24", "fd00::11/64". */
export function isCidr(s: string): boolean {
  const m = /^(.+)\/(0|[1-9]\d{0,2})$/.exec(s);
  const ip = m?.[1] ?? '';
  return isIp(ip) && Number(m?.[2]) <= (isIpv4(ip) ? 32 : 128);
}
