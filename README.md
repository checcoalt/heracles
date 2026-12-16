# Heracles

Cyber-Physical Experimentation Framework

Heracles builds, runs and observes scenarios that represent operational technology (OT) systems:
physical-process models, PLCs and controllers, industrial protocol stacks, emulated wired, wireless
and CAN networks, virtual machines and real hardware, on one Linux host. A scenario is a directory
of YAML and files; the control plane deploys it as containers and VMs wired by the host's kernel,
and the GUI and a Connect API author, deploy, observe and record it. A Python SDK drives experiment
episodes and reads the recorded runs.

Heracles ships no AI attacker or defender agents: experimenters bring their own, as scenario nodes,
and the framework records what they do.

## Install

The quickest way is the image, on any Linux host with Docker:

    git clone https://github.com/checcoalt/heracles && cd heracles
    bash scripts/docker-run.sh

then open http://127.0.0.1:8080. The published image and building from source are covered in
[Installing and running](docs/install.md).

## Documentation

https://checcoalt.github.io/heracles/

## Citing

If you use Heracles in your research, please cite:

    @article{altiero2026heracles,
      title   = {Heracles: An AI-Enabled Hybrid Cyber Range for OT Security},
      author  = {Altiero, Francesco and Cotroneo, Domenico},
      journal = {arXiv preprint arXiv:2612.01987},
      year    = {2026},
      doi     = {10.48550/arXiv.2612.01987}
    }

`CITATION.cff` carries the same reference.

## License

GNU Affero General Public License v3.0 or later; see [LICENSE](LICENSE). The node images that each
host builds include GPL components (OpenPLC Runtime, FRR, libiec61850); their sources are named in
[Packaging](docs/modules/packaging.md).
