import { create, fromJson, ScalarType, type DescMessage, type JsonValue } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import { fileUsers } from './fileUsers';
import { NodeSchema } from './generated/heracles/v1/topology_pb';

const PATH = 'files/x';

/** The string fields of a node that name a file. */
const FILES = `
  plant.script plant.fmu controller.script vm.disk vm.usbImage vm.initrd script binds openplc.program
  seedFiles.src
`;

/** Every other one. */
const NOT_FILES = `
  name runtime type configured image.ref image.build.dockerfile image.packages.base image.packages.apt
  image.packages.pip cmd env plant.device plant.sensors plant.actuators vm.firmware vm.nic vm.boot
  vm.kernelArgs vm.diskBus vm.display vm.accel vm.cpuModel vm.arch protocols.protocol protocols.role
  ui.icon ui.label ui.description category publishedPorts openplc.inputs openplc.outputs
  resources.cpuset url hardware.kind hardware.port hardware.mode networkDevice.vlans.iface
  networkDevice.vlans.mode networkDevice.vlans.addresses.address networkDevice.mirrors.from
  networkDevice.mirrors.to networkDevice.mirrors.direction networkDevice.routes.destination
  networkDevice.routes.via networkDevice.nat networkDevice.dnat.destIp
  networkDevice.forwardAllow.inIface networkDevice.forwardAllow.outIface
  networkDevice.forwardAllow.protocol networkDevice.forwardAllow.srcIp
  networkDevice.forwardAllow.dstIp networkDevice.forwardAllow.srcMac networkDevice.rateLimit.iface
  networkDevice.rateLimit.rate networkDevice.vpn.address networkDevice.vpn.privateKey
  networkDevice.vpn.peers.publicKey networkDevice.vpn.peers.allowedIps
  networkDevice.vpn.peers.endpoint networkDevice.customLines networkDevice.routing.routerId
  networkDevice.routing.ospf.interfaces.iface networkDevice.routing.ospf.interfaces.area
  networkDevice.routing.ospf.interfaces.network networkDevice.routing.ospf.auth.key
  networkDevice.routing.ospf.redistribute networkDevice.routing.bgp.neighbors.address
  networkDevice.routing.bgp.neighbors.password networkDevice.routing.bgp.neighbors.prefixesIn
  networkDevice.routing.bgp.neighbors.prefixesOut networkDevice.routing.bgp.networks
  networkDevice.routing.bgp.redistribute networkDevice.routing.rip.interfaces.iface
  networkDevice.routing.rip.auth.mode networkDevice.routing.rip.auth.key
  networkDevice.routing.rip.redistribute networkDevice.routing.isis.net
  networkDevice.routing.isis.level networkDevice.routing.isis.interfaces.iface
  networkDevice.routing.isis.interfaces.network networkDevice.routing.isis.auth.mode
  networkDevice.routing.isis.auth.key networkDevice.routing.isis.redistribute
  networkDevice.routing.vrrp.iface networkDevice.routing.vrrp.virtualIps security.user
  security.securityOpt security.usernsMode security.capAdd egress.mode egress.allow resolver
  proxy.upstream seedFiles.dst modelProviders.name modelProviders.baseUrl modelProviders.model
  modelProviders.apiKey interfaces.name interfaces.address interfaces.mac interfaces.radio.role
  interfaces.radio.ssid interfaces.radio.security.mode interfaces.radio.security.passphrase
  interfaces.radio.security.enterprise.radiusServerAddr
  interfaces.radio.security.enterprise.radiusSharedSecret
  interfaces.radio.security.enterprise.eapMethod interfaces.radio.security.enterprise.identity
  interfaces.radio.security.enterprise.password interfaces.radio.security.enterprise.clientCert
  interfaces.radio.security.enterprise.clientKey interfaces.radio.security.enterprise.caCert
  interfaces.radio.bridge interfaces.radio.macAllowlist interfaces.radio.macDenylist
  interfaces.radio.port gateway id
`;

const words = (list: string) => list.trim().split(/\s+/);

/** Every string field of a message, by its path, with the message that holds only PATH in it. */
function* stringFields(desc: DescMessage): Generator<[path: string, json: JsonValue]> {
  for (const f of desc.fields) {
    const holding = (v: JsonValue) => ({ [f.jsonName]: f.fieldKind === 'list' ? [v] : v });
    // The keys and values of a map are names.
    if (f.fieldKind === 'map') continue;
    if (f.message)
      for (const [path, json] of stringFields(f.message)) yield [`${f.jsonName}.${path}`, holding(json)];
    else if (f.scalar === ScalarType.STRING) yield [f.jsonName, holding(PATH)];
  }
}

describe('fileUsers', () => {
  it('finds the node of every field that names a file, and what the file is to it', () => {
    const nodes = [
      create(NodeSchema, { name: 'router', script: 'files/router.sh' }),
      create(NodeSchema, { name: 'tank', plant: { source: { case: 'script', value: 'files/tank.py' } } }),
      create(NodeSchema, { name: 'pump', plant: { source: { case: 'fmu', value: 'files/pump.fmu' } } }),
      create(NodeSchema, { name: 'ctl', controller: { script: 'files/ctl.py' } }),
      create(NodeSchema, { name: 'plc', openplc: { program: 'files/plc.zip' } }),
      create(NodeSchema, {
        name: 'vm',
        vm: { disk: 'files/disk.qcow2', usbImage: 'files/stick.img', initrd: 'files/initrd' },
      }),
      create(NodeSchema, {
        name: 'web',
        seedFiles: [{ src: 'files/seed.conf', dst: '/etc/seed.conf' }],
        binds: ['files/web.conf:/etc/web.conf:ro'],
      }),
    ];
    const uses = [...fileUsers(nodes, [])].map(
      ([path, [u]]) => `${path}: ${u?.node ?? ''} ${u?.verb ?? ''} ${u?.as ?? ''}`,
    );
    expect(uses).toEqual([
      'files/router.sh: router runs start script',
      'files/tank.py: tank runs plant script',
      'files/pump.fmu: pump loads plant FMU',
      'files/ctl.py: ctl runs controller script',
      'files/plc.zip: plc loads PLC program',
      'files/disk.qcow2: vm loads disk image',
      'files/stick.img: vm loads USB image',
      'files/initrd: vm loads initial ramdisk',
      'files/seed.conf: web reads seed file',
      'files/web.conf: web reads bind mount',
    ]);
  });

  it('lists every node of a file once, and nothing outside src/files', () => {
    const users = fileUsers(
      [
        create(NodeSchema, { name: 'a', seedFiles: [{ src: 'files/x', dst: '/x' }], binds: ['files/x:/y'] }),
        create(NodeSchema, { name: 'b', binds: ['files/x:/x', '/host/data:/data'] }),
        create(NodeSchema, { name: 'vm', vm: { disk: 'library.qcow2' } }),
        create(NodeSchema, { name: 'dev', plant: { source: { case: 'device', value: 'dev0' } } }),
      ],
      [],
    );
    expect([...users.keys()]).toEqual(['files/x']);
    expect(users.get('files/x')?.map((u) => u.node)).toEqual(['a', 'b']);
  });

  it('counts the canvas, once, for a file its pictures show', () => {
    const picture = {
      kind: 'image',
      color: 'neutral',
      path: 'files/a.png',
      alt: '',
      x: 0,
      y: 0,
      width: 1,
      height: 1,
    } as const;
    const users = fileUsers(
      [],
      [
        { ...picture, id: '1' },
        { ...picture, id: '2' },
      ],
    );
    expect(users.get('files/a.png')).toEqual([{ node: 'the canvas', verb: 'shows', as: 'picture' }]);
  });

  it('has every string field of a node, a new one too, as a file or listed here as none', () => {
    const paths = [...stringFields(NodeSchema)].map(([path, json]) => ({
      path,
      file: fileUsers([fromJson(NodeSchema, json)], []).has(PATH),
    }));
    expect(paths.filter((p) => p.file).map((p) => p.path)).toEqual(words(FILES));
    expect(paths.filter((p) => !p.file).map((p) => p.path)).toEqual(words(NOT_FILES));
  });
});
