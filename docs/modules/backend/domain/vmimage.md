# domain/vmimage

## Purpose

`backend/domain/vmimage` tells what a vm image file is from its first bytes: its format, what a `vm` node can use it as, and, when a use is missing, why and what fixes it. It sits in the domain layer. `Detect` judges the bytes and is pure; `Read` judges a file of a folder, reading its header alone; it traces each read and logs at DEBUG why one failed (see [logging](../logging.md)). [orchestration/management](../orchestration/management.md) reads each image of `vm_dir` for `ListVMImages`; `api` hands the bytes a browser sends to `InspectVMImage` before an upload to `Detect`, through [orchestration](../orchestration.md), which reads the files a scenario's vm nodes name for the check before a deploy; `api` returns the results over the wire.

The rules follow what `runners/qemu-runner` launches, not what QEMU could open in general: a disk is always opened as `format=qcow2`, a kernel is handed to `-kernel`, and a USB image is attached as `format=raw`. A client that wants the verdict before an upload sends the file's first bytes to `ManagementService.InspectVMImage`, which answers with these rules; no client keeps its own copy.


## Data model

```mermaid
classDiagram
    class Info {
        +Format Format
        +FormatText string
        +VirtualBytes uint64
        +UsableAs Role[]
        +Problem string
        +Fix Fix
    }
    class File {
        +SizeBytes int64
        +ModifiedAt time
        +Unreadable bool
    }
    File *-- Info
    class Format {
        <<enumeration>>
        Unknown
        Qcow2
        ELF
        ISO
        Raw
        VMDK
        VDI
        VHDX
        Gzip
        XZ
        Zstd
        LinuxKernel
    }
    class Role {
        <<enumeration>>
        Disk
        Kernel
        USB
    }
    class Fix {
        <<enumeration>>
        None
        Convert
        Flatten
        Decompress
    }
    Info ..> Format
    Info ..> Role
    Info ..> Fix
```

| Type | Role |
| :--- | :--- |
| `Info` | What a header says: the format, its text for a person (`qcow2 v3`), the guest's disk size for a qcow2 (0 otherwise), the roles the file can fill, one sentence on why a role is missing or on what a role it has still needs, and the fix. `Has(role)` tells whether it fills a role; `Remedy(role)` is the sentence for a node that uses it as a role it lacks. |
| `File` | An image file on disk: its `Info`, its size and when it was last modified, and `Unreadable` when nobody could read it, with the reason as the `Problem`. |
| `Format` | The format the bytes show, never the file name. `FormatUnknown` is a file too short to tell, or one that could not be read. |
| `Role` | A use a `vm` node makes of a file: `RoleDisk` (`disk` with `boot: disk`), `RoleKernel` (`disk` with `boot: kernel`), `RoleUSB` (`usb_image`). A node's `initrd` has no role: any file can be one, so it is never judged here. |
| `Fix` | The operation that repairs `Problem`: `FixConvert` (to qcow2), `FixFlatten` (a qcow2 that needs a second file), `FixDecompress`. `FixNone` when nothing is wrong or no single command helps. |

`HeaderBytes` (64 KiB) is how much of a file `Detect` needs, and it looks at no byte past them. The ISO 9660 volume descriptor sits at 32 KiB; every other signature comes before it.

## Data flows

### Reading a file

`Read(ctx, dir, name)` opens the file through an `os.Root` on the folder `dir`, so neither a path nor a link leaves it, reads at most its first `HeaderBytes` and hands them to `Detect`.

```mermaid
flowchart TD
    A[name in dir] --> N{a file has it?}
    N -- no --> E[ErrNotFound]
    N -- yes --> B{a link?}
    B -- yes --> C{resolves inside dir?}
    C -- no --> U1[unreadable: ProblemLink]
    C -- yes --> D
    B -- no --> D{regular file?}
    D -- no --> U2[unreadable: ProblemNotRegular]
    D -- yes --> F[read up to 64 KiB]
    F -- error --> U3[unreadable: ProblemUnreadable]
    F --> G[Detect]
```

A folder that does not exist holds no file; any other folder that cannot be opened is an error.

### Detecting a file

`Detect(header)` tries the signatures in this order and returns the first match.

| Format | Recognized by | Text | Usable as | Problem | Fix |
| :--- | :--- | :--- | :--- | :--- | :--- |
| Unknown | no bytes | `Empty file` | nothing | The file is empty: delete it and upload the image again. | none |
| Unknown | fewer than 4 bytes | `Unknown` | nothing | The file is too short to be an image: delete it and upload the image again. | none |
| Unknown | a qcow2, ELF or Linux kernel signature, then a header that ends early | `Truncated qcow2`, `Truncated ELF`, `Truncated Linux kernel` | nothing | It starts like a qcow2 file but its header is cut short: delete it and upload the image again. | none |
| Qcow2 | `QFI\xfb`, version 2 or 3, self-contained | `qcow2 v3` | disk | none | none |
| Qcow2 | a backing file offset | `qcow2 v3` | nothing | It depends on a backing file: flatten it into one file with qemu-img convert. | flatten |
| Qcow2 | a crypt method | `qcow2 v3` | nothing | It is encrypted and QEMU cannot boot it unattended: save a copy without encryption with qemu-img convert. | none |
| Qcow2 | version 3 with the external data file bit | `qcow2 v3` | nothing | It keeps its data in a second file: flatten it into one file with qemu-img convert. | flatten |
| Qcow2 | another version | `qcow2 v9` | nothing | qcow2 version 9 is not supported: export the disk again as qcow2 version 3. | none |
| Linux kernel | `HdrS` at offset 0x202 (the setup header), whatever the file starts with | `Linux kernel (bzImage, boot protocol 2.15)` | kernel | The vm runner attaches no disk to a kernel boot: set an initrd on the node unless this kernel carries its own initramfs, and put console=ttyS0 in the node's kernel arguments to show its console. | none |
| ELF | `\x7fELF`, 32-bit, machine i386, a multiboot v1 header | `ELF 32-bit i386, multiboot` | kernel | none | none |
| ELF | 32-bit i386, no multiboot header, a PVH note | `ELF 32-bit i386, PVH` | kernel | none | none |
| ELF | 32-bit i386 with neither | `ELF 32-bit i386` | nothing | It has no multiboot header and no PVH note, so QEMU cannot load it as a kernel: rebuild it with multiboot or PVH enabled. | none |
| ELF | 64-bit, machine x86-64, a multiboot v1 header that carries its load addresses | `ELF 64-bit x86-64, multiboot` | kernel | none | none |
| ELF | 64-bit x86-64, a multiboot v1 header without load addresses | `ELF 64-bit x86-64, multiboot` | nothing | QEMU refuses a 64-bit ELF whose multiboot header gives no load addresses: build the kernel as a 32-bit ELF, or without the multiboot header so that its PVH note is used. | none |
| ELF | 64-bit x86-64, no multiboot header, a PVH note | `ELF 64-bit x86-64, PVH` | kernel | A 64-bit PVH kernel loads only on a node whose arch is x86_64, the default. | none |
| ELF | 64-bit x86-64 with neither | `ELF 64-bit x86-64` | nothing | It has no PVH note, so QEMU cannot load it as a kernel: build it with PVH support (CONFIG_PVH for Linux), or as a 32-bit multiboot ELF. | none |
| ELF | x86, no multiboot header, notes or program headers past the first 64 KiB | `ELF 64-bit x86-64`, `ELF 32-bit i386` | kernel | Its ELF notes lie past the first 64 KiB, so Heracles cannot confirm it: QEMU loads it only if it carries a PVH note. | none |
| ELF | another machine | `ELF 64-bit, not x86-64`, `ELF 32-bit, not i386` | nothing | A kernel must be built for x86, as a 32-bit i386 or a 64-bit x86-64 ELF: rebuild it for that target. | none |
| VMDK | `KDMV` | `VMware disk (vmdk)` | nothing | VMware disk (vmdk) is not a format QEMU boots here: convert it to qcow2. | convert |
| VHDX | `vhdxfile` | `Hyper-V disk (vhdx)` | nothing | The same sentence with its own text. | convert |
| VDI | `0xbeda107f` at offset 0x40 | `VirtualBox disk (vdi)` | nothing | The same sentence with its own text. | convert |
| Gzip, XZ, Zstd | their magic | `gzip`, `xz`, `zstd` | nothing | It is compressed (gzip): decompress it to use the file inside. | decompress |
| ISO | `CD001` at offset 0x8001 | `ISO 9660` | USB | An ISO cannot be a node's disk: attach it as a USB stick, or install it to a qcow2 disk first. | none |
| Raw | anything else | `Raw` | USB | none | none |

A qcow2 is a disk only when it is one self-contained file, because the node's container mounts that file alone: a backing file or an external data file would not be there. The header must hold the 72 bytes of version 2, and the 104 bytes of version 3 when it says version 3.

A multiboot header counts where QEMU looks for it: aligned to 4 bytes, starting before byte 8144 (its 48 bytes end within the first 8 KiB), with magic, flags and checksum summing to zero. The magic alone is not enough.

### Kernels

The kernel rules follow the order QEMU's `-kernel` tries a file in on x86, and what the vm runner's command line then boots. Each row was booted with the runner image's QEMU (7.2) and the runner's own arguments (`-nodefaults`, the sandbox, `-machine q35`, `-no-reboot`, `-kernel`), on a byte fixture that prints one character on the serial port.

| Kind | What QEMU does | Kernel role | What the node must provide |
| :--- | :--- | :--- | :--- |
| Linux bzImage (`HdrS`) | loads it by the Linux boot protocol, any version, on `qemu-system-x86_64` and `qemu-system-i386` | yes | The runner attaches no disk to a kernel boot, so the kernel needs the node's `initrd` (passed as `-initrd`), a built-in initramfs, or a root on the node's USB image with the drivers built in; `console=ttyS0` in `kernel_args` shows its console; a 64-bit kernel needs `arch: x86_64`. |
| ELF with a multiboot v1 header, 32-bit i386 | loads it as multiboot | yes | nothing |
| ELF with a multiboot v1 header, 64-bit, no load addresses | exits: "Cannot load x86-64 image, give a 32bit one", even when a PVH note is present | no | |
| ELF with a PVH note (`XEN_ELFNOTE_PHYS32_ENTRY`, type 18), no multiboot header | loads it by the note; a 64-bit one only on `qemu-system-x86_64` | yes | `arch: x86_64` for a 64-bit ELF |
| ELF with neither | exits: "Error loading uncompressed kernel without PVH ELF Note" | no | |

The PVH note is looked for as QEMU does: in the segments of type `PT_NOTE`, by the note's type alone, name and descriptor padded to the segment's alignment (4 bytes unless it says 8). `Detect` sees only the header. A Linux `vmlinux` keeps its notes megabytes into the file, so for an ELF whose notes or program headers lie past the first 64 KiB the answer is not known: it keeps the kernel role, so that a kernel that boots is never refused, and its problem says the note could not be confirmed. A header shorter than `HeaderBytes` is the whole file, and notes it names past its end do not exist.

### A file used as a role it lacks

`Info.Remedy(role)` is the sentence for a node that names the file as a role it cannot fill; the check before a deploy shows it. The file's own `Problem` answers when it holds whatever the role (an empty, cut or compressed file), when the role is the disk and the problem is about that (a qcow2 to flatten, a vmdk to convert, an ISO), and when the role is the kernel and the file is an ELF. Otherwise the remedy names the role: set `boot` to `kernel` or to `disk` when the file is the other kind, choose a qcow2 or convert to one for a disk, choose a kernel QEMU loads, and for a USB stick choose a raw image or an ISO or convert with `qemu-img convert -O raw`.

## Boundaries

- **Configuration:** none. `HeaderBytes` is a constant of the formats, not a tunable.
- **Host resources:** `Read` opens the one file it is asked about, read only. `Detect` and `Remedy` touch nothing.

## Invariants and errors

- `Read` fails only for a missing file (`ErrNotFound`), a folder it cannot open and an ended context; a file it cannot read comes back `Unreadable`. A special file is never opened for reading.
- `Detect` never fails and never panics on short input: every length is checked before a read.
- `Problem` is one ASCII sentence ending in a period, and says what to do; a client can show it as it is.
- `UsableAs` is empty whenever `Fix` is set.
- `Problem` can be set next to a non-empty `UsableAs`: an ISO (a USB stick, never a disk), a Linux kernel, a 64-bit PVH kernel, and an ELF whose notes are out of reach.
- The kernel role is never narrower than QEMU: a file QEMU's `-kernel` loads with the runner's arguments has it, and an ELF that cannot be judged from its header keeps it.
- `Remedy` always returns one sentence ending in a period.
- The format comes from the bytes only; the file name is never consulted.

## Tests

Tier 1 over byte fixtures built in the tests (no binary file is checked in), and tier 2 for `Read` over a temporary folder (`file_test.go`: names, subfolders, links, a directory, a file without permission). `detect_test.go` covers every format, each qcow2 refusal, the headers cut at each boundary, a multiboot magic without its checksum or past the search window, and a check that every problem is one ASCII sentence. `kernel_test.go` covers the kernels: Linux images and their protocol version, PVH notes in 32-bit and 64-bit ELFs with 4-byte and 8-byte alignment, notes and program headers past or across the header's end, multiboot headers with and without load addresses in ELFs and flat files, and every prefix of each fixture plus a header of all ones, which must never panic. `remedy_test.go` covers the sentence of each file kind for each role it lacks.
