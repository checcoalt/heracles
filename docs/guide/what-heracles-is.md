# What Heracles is

Heracles is a framework for cyber-physical experiments: it builds, runs and observes scenarios that
represent operational technology (OT) systems relevant to critical infrastructure. A scenario
combines models of the physical process, control software, industrial protocols, emulated networks,
virtual machines and real hardware.

## What it offers

You author a scenario in the web interface or through the API, then deploy it on this host. Heracles
manages the life of every node: plant models in Python or FMU, controllers and OpenPLC, industrial
protocol stacks, Linux networks and shared buses. Virtual machines and hardware need resources and
host prerequisites of their own. Logs, metrics and diagnostics let you observe a running scenario.

## Framework, scenario and experiment

- The **framework** provides the mechanisms.
- A **scenario** configures the environment: a YAML file, node types, scripts and assets.
- An **experiment** defines goals, stimuli, initial conditions, observations and metrics. These
  choices belong to its author.

Applications include the study of control, communications, hardware integration and security. A
scenario built for security training can serve as a cyber range.

## What a scenario contains

A scenario is a set of **nodes** joined by **links** and **buses**, described by `scenario.yaml` and
the files beside it. Each node declares a runtime:

| Runtime | What it is |
| :--- | :--- |
| `image` | A container from an image: generic Linux, HMI and SCADA, historians, attack tools |
| `plant` | The physical process: Python physics or an FMU model, run by the node runner |
| `controller` | A controller that closes the loop on the plant's sensors and actuators |
| `openplc` | An IEC 61131-3 PLC runtime (OpenPLC) |
| `network` | Switches, routers, firewalls and internet gateways |
| `vm` | A disk booted under QEMU and KVM inside the container |
| `hardware` | Real hardware of the host, attached to the scenario's bridge |

Nodes talk over distinct **media**, one per physical domain: Ethernet, Wi-Fi, CAN, the signal loop
of the physical process, and real hardware. Industrial protocols such as Modbus TCP, OPC UA,
EtherNet/IP, CANopen and GOOSE run as real stacks inside the nodes.

## Limits of the representation

> [!NOTE]
> A scenario represents only the processes, interfaces and communications it configures; it does
> not reproduce a real infrastructure in full. Traffic from real stacks does not prove validated
> fidelity or full protocol conformance, and the model's fixed step does not make the whole
> scenario deterministic.

Exporting a scenario does not reproduce an experiment statistically, and it does not include every
external dependency.
