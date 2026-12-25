import type { ScenarioFile } from './types';

/** The files of the sample scenario: 8 files, 4 in use, 2 changes not committed. */
export const SAMPLE_FILES: readonly ScenarioFile[] = [
  {
    path: 'files/plc/plant.py',
    size: 2150,
    users: [{ node: 'plant-1', verb: 'runs', as: 'plant script' }],
    git: 'modified',
  },
  { path: 'files/plc/plc1.st', size: 6553, users: [{ node: 'plc-1', verb: 'loads', as: 'PLC program' }] },
  {
    path: 'files/plc/plc2.st',
    size: 6041,
    users: [{ node: 'plc-2', verb: 'loads', as: 'PLC program' }],
    git: 'added',
  },
  { path: 'files/hmi/scada.json', size: 12_288, users: [{ node: 'hmi-1', verb: 'reads', as: 'dashboard' }] },
  { path: 'files/hmi/logo.png', size: 34_816, binary: true },
  { path: 'files/captures/baseline.pcap', size: 2_516_582, binary: true },
  { path: 'files/notes/README.md', size: 1228 },
  { path: 'files/historian.sql', size: 3072 },
];

/** Folders with nothing in them yet, which the listing reports on their own. */
export const SAMPLE_FOLDERS: readonly string[] = ['files/firmware'];

/** The text of the sample's text files, by path. */
export const SAMPLE_CONTENTS: Readonly<Record<string, string>> = {
  'files/plc/plant.py': `"""Plant model of stage 1: the raw water tank and its inlet valve."""
import math

TANK_AREA_M2 = 1.5  # cross section of the tank
INFLOW_MAX = 0.025  # m3/s with MV101 open
OUTFLOW_MAX = 0.02  # m3/s with P101 running


def step(level: float, mv101: bool, p101: bool, dt: float) -> float:
    """Advances the tank level by one step of dt seconds."""
    inflow = INFLOW_MAX if mv101 else 0.0
    outflow = OUTFLOW_MAX if p101 else 0.0
    level += (inflow - outflow) * dt / TANK_AREA_M2
    return max(0.0, min(level, 1.2))


def lit101(level: float) -> float:
    """The level transmitter reads in millimetres, with a little noise."""
    return round(level * 1000 + math.sin(level * 50), 1)
`,
  'files/plc/plc1.st': `PROGRAM plc1
  VAR
    LIT101 AT %IW0 : INT;
    MV101 AT %QX0.0 : BOOL;
  END_VAR
  IF LIT101 < 500 THEN
    MV101 := TRUE;
  ELSIF LIT101 > 800 THEN
    MV101 := FALSE;
  END_IF;
END_PROGRAM
`,
  'files/plc/plc2.st': `PROGRAM plc2
  VAR
    FIT201 AT %IW0 : INT;
    P101 AT %QX0.0 : BOOL;
  END_VAR
  P101 := FIT201 > 10;
END_PROGRAM
`,
  'files/hmi/scada.json': `{
  "title": "Stage 1",
  "widgets": [
    { "kind": "gauge", "signal": "LIT101", "max": 1200 },
    { "kind": "lamp", "signal": "MV101" }
  ]
}
`,
  'files/notes/README.md': `# Stage 1 notes

The plant script and the two PLC programs model the raw water stage.
`,
  'files/historian.sql': `CREATE TABLE readings (
  at TIMESTAMP NOT NULL,
  tag TEXT NOT NULL,
  value REAL NOT NULL
);
`,
};

/** The largest upload the sample accepts: 1 MiB, the backend's default. */
export const SAMPLE_UPLOAD_LIMIT = 1024 * 1024;
