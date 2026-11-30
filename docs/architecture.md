# Architecture

practice-os is split into the simulated operating system (`core/`) and
the interfaces that talk to the user (`ui/`). The core never imports the
interfaces, so the same simulation runs behind the terminal UI, the shell,
scripts and tests.

```
             ┌──────────────────────── ui/ ────────────────────────┐
  user ────► │ cli ─► tui · shell REPL · run · -c · demo           │
             │          │                                          │
             │          ▼                                          │
             │   script ─► shell ── typed results ──► render       │
             └──────────┬──────────────────────────────────────────┘
                        │ commands
             ┌──────────▼──────────────── core/ ───────────────────┐
             │ kernel  (built from config; restored by image)      │
             │   │                                                 │
             │   ├───────────────┐                                 │
             │   ▼               ▼                                 │
             │ security (auth, ACL, crypto, antivirus) (Stage 3)   │
             │   │                                                 │
             │   ▼                                                 │
             │ fs ─ alloc ─ diag                       (Stage 1)   │
             │   │  device.Device                                  │
             │   ▼                                                 │
             │ storage: hdd · ssd · raid ─ blockio · sched ─ disk  │
             │                                         (Stage 2)   │
             └─────────────────────────────────────────────────────┘
```

## Packages

| Package | Responsibility |
|---|---|
| `core/config` | Settings, embedded presets, YAML loading, validation |
| `core/kernel` | Builds the device and file system from a config; flushes, inspects |
| `core/image` | Saves and loads the whole state as versioned JSON |
| `core/process` | Process lifecycle, embedded syscalls, thread mutexes, Priority + Round-Robin scheduler |
| `core/memory` | Hybrid reserved contiguous RAM, virtual paging, swap, LRU / Second Chance / FIFO |
| `core/security` | User/kernel modes, authentication, ACLs, encryption at rest, integrity audit |
| `core/storage/disk` | Fixed-size blocks holding real bytes |
| `core/storage/device` | The `Device` interface everything above storage uses |
| `core/storage/blockio` | I/O requests, queues, flush reports, RAID events |
| `core/storage/sched` | FCFS, SSTF, SCAN, C-SCAN as pure functions |
| `core/storage/hdd` | Tracks and a scheduled head |
| `core/storage/ssd` | Flash pages, FTL, wear leveling |
| `core/storage/raid` | RAID 0/1/4/5 over member devices |
| `core/fs` | Directory tree, paths, CRUD, compaction |
| `core/fs/alloc` | Contiguous, linked (FAT) and indexed (i-node) allocation |
| `core/fs/diag` | Block map, fragmentation, compaction needs |
| `ui/shell` | The single command interpreter; returns typed results |
| `ui/render` | Results and I/O as text |
| `ui/script` | Runs command sequences into transcripts |
| `ui/demo` | Embedded scenarios, one per mechanism, run by `demo` and the golden tests |
| `ui/tui` | Bubble Tea interface |
| `ui/cli` | Cobra commands and flags |

## Dependency rules

- `core` never imports `ui`.
- Blocks depend only downwards: `kernel → security → fs → storage` and
  `kernel → process → memory`.
- Inside a block, siblings share interfaces (`device.Device`,
  `blockio.Flusher`) rather than importing each other.
- Only `core/kernel` knows every block and wires them together.
- Every command goes through `ui/shell`; nothing else parses commands.
- Formatting lives in `ui/render` (text) and `ui/tui` (visuals); core types
  only expose data.

## The file system on disk

Everything except a small controller state (free-block bitmap, root block,
working directory) lives in device blocks, so RAID, SSD remapping and
future encryption see real metadata.

- **Directory block:** a header (`PDIR`, entry count) followed by 64-byte
  entries: name (up to 44 bytes), kind, size, and a `Ref` that the
  allocation strategy interprets. A directory occupies one block.
- **Contiguous:** the entry stores the first block and the length. Files
  are placed first-fit and relocated when they cannot grow in place; when
  free space exists but no run is large enough, allocation fails with
  external fragmentation.
- **Linked (FAT):** the table fills the first blocks of the disk, one
  `uint32` per block (free, end of chain, reserved, or next block). The
  entry stores the first block.
- **Indexed (i-node):** each file has an inode block (`INOD`, size, block
  count, then one `uint32` pointer per data block); with indexed
  allocation a directory's block is its inode. The entry stores the inode
  block. The index is single-level.

`diag` walks this structure to classify every block and measure internal
fragmentation (unused bytes in each file's last block) and external
fragmentation (free space outside the largest free run, which only
contiguous allocation suffers from).

## The I/O model

Devices perform every read and write immediately, so data is always
correct, and record each one as a request in a queue. A flush serves the
queue and reports how:

- **HDD:** the configured algorithm orders the requests by track; the
  head's track and direction persist between flushes. SCAN and C-SCAN go
  to the disk edge before turning or wrapping, and C-SCAN's jump counts as
  movement.
- **SSD:** no head and no seek. Writes go to the least-worn free page and
  the old page is erased; 12.5% spare pages make room.
- **RAID:** each member keeps its own queue (and head). The array reports
  events: degraded reads rebuilt by XOR or read from a mirror, degraded
  writes. RAID 4 keeps parity on the last disk; RAID 5 rotates it to disk
  `N-1-(s mod N)` for stripe `s`.

The shell flushes when each command ends unless `io_defer` is on.
Interfaces read the file system through `kernel.Inspect`, which mutes
request recording, so drawing the state never changes it.

## The security model

The security subsystem enforces authentication, access rights, data protection,
and block-level integrity auditing:

- **Execution modes & privileges:** The system distinguishes between User Mode
  (`MODO_USUARIO`) and Kernel Mode (`MODO_KERNEL` / root). Critical system operations
  (e.g., `compact`, `set_alloc`, `fail_disk`, `rebuild`) require elevated kernel privileges.
- **Identity & authentication:** Multiple users and groups are managed with salted
  SHA-256 hashes (`salt:sha256(salt:password)`). Sessions authenticate via `login`
  and reset to unprivileged guest or root via `logout`.
- **Access control (ACL):** Files and directories carry ownership (`owner`, `group`)
  and POSIX-style permissions (`rwxrwxrwx`, 000-777). Read, write, and execute
  actions check Owner, Group, or Other permissions sequentially before allowing operations.
- **Encryption at rest:** Files can be encrypted with AES-256-CTR using user keys
  before their ciphertext is written to physical blocks.
- **Integrity verification (Simulated Antivirus):** The system tracks legitimate
  block writes via SHA-256 hashes. The antivirus scan walks all allocated files,
  reads the underlying physical disk blocks, compares their real hash against the official
  registry to detect unauthorized direct block tampering, and scans payloads for malicious signatures.

## The memory model

`core/memory` divides simulated physical RAM into two regions:

- **Reserved static region:** Contiguous allocation (First-Fit) starting after the
  base OS kernel segment (`kernel_size`). Terminating critical processes can leave
  non-contiguous holes (external fragmentation); `memory_compact` relocates active
  processes down to consolidate free space into a single contiguous block.
- **Dynamic virtual memory:** Fixed-size frames managed with demand paging and
  per-process page tables (`Present`, `Frame`, `InSwap`, `Referenced`, `Dirty`).
  Logical-to-physical translation detects hits and page faults; when dynamic RAM
  is full, `lru`, `second_chance`, or `fifo` selects a victim frame to evict to
  swap before loading the requested page. Partial final pages report internal
  fragmentation in bytes.

## The process and scheduling model

`core/process` manages Process Control Blocks (PCBs) directly on top of `core/memory`:

- **Lifecycle & embedded syscalls:** Every process tracks explicit transitions
  (`NOVO → PRONTO → EXECUTANDO → BLOQUEADO → CONCLUÍDO`), CPU burst/remaining
  time, priority, and an optional scheduled or seeded random I/O syscall profile.
- **Dynamic memory paging:** During `run_simulation` and `schedule`, normal
  processes issue page references into `core/memory.AccessPageAt`, updating RAM
  frames, swap entries, and LRU timestamps.
- **Thread synchronization:** Threads inside a process compete for named mutexes
  (`mutex_lock` / `mutex_unlock`). Contention transitions the requesting thread
  automatically from `EXECUTANDO` to `BLOQUEADO` in a FIFO wait queue until unlock.
- **Combined scheduling & metrics:** `schedule` runs a 1 ms discrete-event loop
  supporting `Priority_RR` (preemptive multi-level priority queues with
  Round-Robin quantum inside each level), `RR`, and `Priority`, reporting the
  CPU timeline, I/O unblock events, waiting time (WT), turnaround time (TAT),
  context switches, and global CPU utilization.

## State images

`core/image` writes the configuration, the I/O settings, the file system's
controller state and each device's state (blocks in base64, heads, queues,
SSD wear, RAID health) as JSON with a `version` field. Loading rebuilds
the kernel from the saved configuration, restores every device and mounts
the file system without writing to it.

## Tests

Tests live in `tests/`, mirroring `core/` and `ui/`, as external packages
that use only exported APIs; internal details are checked through what can
be observed, such as bytes on disk or rendered output. Each built-in
scenario is also a golden test: its transcript must match
`tests/ui/demo/testdata/NAME.golden` byte for byte.
