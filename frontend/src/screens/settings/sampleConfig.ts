import { REFERENCE } from './catalogue';
import type { ConfigSnapshot, ConfigValue } from './types';

/** The shipped values, with one port, one device and one pin override of this host. */
const SAVED: Record<string, ConfigValue> = {
  ...Object.fromEntries(REFERENCE.flatMap((r) => (r.default === undefined ? [] : [[r.key, r.default]]))),
  'github.client_id': 'Iv23li8W5uhAcLkCqPyi',
  'hardware.ports.uplink-a': 'enp3s0',
  'hardware.devices.mcu-a': '/dev/ttyACM0',
  'deployment.images.runner.build_args.UV_IMAGE': 'ghcr.io/astral-sh/uv:0.9.30',
};

/** The image ARGs of the checkout's Dockerfiles. */
const IMAGES: ConfigSnapshot['images'] = [
  {
    image: 'runner',
    args: [
      {
        name: 'UV_IMAGE',
        defaultValue:
          'ghcr.io/astral-sh/uv:bookworm-slim@sha256:22334efe746f1b69217d455049b484d7b8cacfb2d5f42555580b62415a98e0a3',
      },
      {
        name: 'DEBIAN_IMAGE',
        defaultValue:
          'debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e',
      },
      {
        name: 'PYTHON_RELEASE',
        defaultValue: '20261211',
      },
      {
        name: 'PYTHON_VERSION',
        defaultValue: '3.14.11',
      },
      {
        name: 'PYTHON_SHA256_X86_64',
        defaultValue: 'afe99e4a0ef2e3983e7602e4e4228e8c7288f78c078cd700d5c5071fe1f7eec2',
      },
      {
        name: 'PYTHON_SHA256_AARCH64',
        defaultValue: 'ad0a6a232da328870ce02e2aa2b8176bc74a970e0727e793a514e4f8a6ed4766',
      },
      {
        name: 'SWIG_VERSION',
        defaultValue: '4.5.1',
      },
      {
        name: 'SWIG_SHA256_X86_64',
        defaultValue: 'e0cdc78a984dac35aa78091234e5d62909741ec63df6d03b0764075248cb7845',
      },
      {
        name: 'SWIG_SHA256_AARCH64',
        defaultValue: 'cc174e318c713fa6e813085ef4b6a6fba354ddfca53ca14d188ff956fc546dea',
      },
      {
        name: 'CMAKE_VERSION',
        defaultValue: '4.5.1',
      },
      {
        name: 'CMAKE_SHA256_X86_64',
        defaultValue: '05f9049726eea26e73392069898c454035e0e27b81a0b17bbaab92250e38fe08',
      },
      {
        name: 'CMAKE_SHA256_AARCH64',
        defaultValue: '6254189b778313382cc47450733602c4d9865e618a643a675277ac94f62fc300',
      },
      {
        name: 'LIBIEC61850_VERSION',
        defaultValue: '1.6.1',
      },
      {
        name: 'LIBIEC61850_COMMIT',
        defaultValue: 'a13961110b8238d2d8ea577c1fb7592ba3017ad8',
      },
      {
        name: 'MBEDTLS_VERSION',
        defaultValue: '3.6.0',
      },
      {
        name: 'MBEDTLS_COMMIT',
        defaultValue: '2ca6c285a0dd3f33982dd57299012dacab1ff206',
      },
    ],
  },
  {
    image: 'network',
    args: [
      {
        name: 'DEBIAN_IMAGE',
        defaultValue:
          'debian:13-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0',
      },
      {
        name: 'FRR_VERSION',
        defaultValue: 'frr-10.7.1',
      },
      {
        name: 'FRR_COMMIT',
        defaultValue: 'f8c0b08dcb0c78f9e42b9b86ae70b049e4e617c1',
      },
    ],
  },
  {
    image: 'openplc',
    args: [
      {
        name: 'OPENPLC_RUNTIME',
        defaultValue:
          'ghcr.io/autonomy-logic/openplc-runtime:v4.3.0@sha256:2bd3e86d853b86124b36395a53e8ccabec445c46efbed72f46af399564602b16',
      },
      {
        name: 'UV_IMAGE',
        defaultValue:
          'ghcr.io/astral-sh/uv:python3.13-bookworm-slim@sha256:531f855bda2c73cd6ef67d56b733b357cea384185b3022bd09f05e002cd144ca',
      },
      {
        name: 'DEBIAN_IMAGE',
        defaultValue:
          'debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e',
      },
      {
        name: 'OPENPLC_EDITOR_VERSION',
        defaultValue: '4.3.2',
      },
      {
        name: 'OPENPLC_EDITOR_SHA256',
        defaultValue: '838a62b39faee56ea8d519fe316388f6e7a3222580a7aa21da3f585d948b71d5',
      },
      {
        name: 'LIBIEC61850_VERSION',
        defaultValue: '1.6.1',
      },
      {
        name: 'LIBIEC61850_COMMIT',
        defaultValue: 'a13961110b8238d2d8ea577c1fb7592ba3017ad8',
      },
      {
        name: 'MBEDTLS_VERSION',
        defaultValue: '3.6.0',
      },
      {
        name: 'MBEDTLS_COMMIT',
        defaultValue: '2ca6c285a0dd3f33982dd57299012dacab1ff206',
      },
    ],
  },
  {
    image: 'qemu',
    args: [
      {
        name: 'UV_IMAGE',
        defaultValue:
          'ghcr.io/astral-sh/uv:bookworm-slim@sha256:22334efe746f1b69217d455049b484d7b8cacfb2d5f42555580b62415a98e0a3',
      },
      {
        name: 'DEBIAN_IMAGE',
        defaultValue:
          'debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e',
      },
      {
        name: 'PYTHON_RELEASE',
        defaultValue: '20261211',
      },
      {
        name: 'PYTHON_VERSION',
        defaultValue: '3.14.11',
      },
      {
        name: 'PYTHON_SHA256_X86_64',
        defaultValue: 'afe99e4a0ef2e3983e7602e4e4228e8c7288f78c078cd700d5c5071fe1f7eec2',
      },
      {
        name: 'PYTHON_SHA256_AARCH64',
        defaultValue: 'ad0a6a232da328870ce02e2aa2b8176bc74a970e0727e793a514e4f8a6ed4766',
      },
    ],
  },
];

/** A backend that saved two changes since it started: they wait for a restart. */
export const SAMPLE_CONFIG: ConfigSnapshot = {
  saved: SAVED,
  running: { ...SAVED, 'deployment.readiness_timeout': '120s', 'logging.level': 'debug' },
  images: IMAGES,
};

/** Saved and running agree: nothing waits for a restart. */
export const SAMPLE_CONFIG_IN_SYNC: ConfigSnapshot = { ...SAMPLE_CONFIG, running: SAVED };

/** The OpenPLC Dockerfile could not be read. */
export const SAMPLE_CONFIG_PIN_ERROR: ConfigSnapshot = {
  ...SAMPLE_CONFIG,
  images: SAMPLE_CONFIG.images.map((i) =>
    i.image === 'openplc'
      ? {
          image: 'openplc',
          args: [],
          error: 'open runners/openplc-runner/Dockerfile: no such file or directory',
        }
      : i,
  ),
};
