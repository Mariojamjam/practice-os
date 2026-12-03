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
             │   │                         │                       │
             │   ▼                         ▼                       │
             │ security (Stage 3)        process (Stage 5)         │
             │   │                         │                       │
             │   ▼                         ▼                       │
             │ fs ─ alloc ─ diag         memory (Stage 4)          │
             │   │  (Stage 1)              │ swap device           │
             │   │  device.Device          │                       │
             │   ▼                         ▼                       │
             │ storage: hdd · ssd · raid ─ blockio · sched ─ disk  │
             │                                         (Stage 2)   │
             └─────────────────────────────────────────────────────┘
```

## Packages

| Package | Responsibility |
|---|---|
| `core/config` | Settings, embedded presets, YAML loading, validation |
| `core/kernel` | Builds the device, file system, security, memory and process managers from a config; flushes, inspects, compacts; turns disk syscalls into device requests |
| `core/image` | Saves and loads the whole state as versioned JSON |
| `core/process` | Process lifecycle, embedded syscalls, thread mutexes, Priority + Round-Robin scheduler |
| `core/memory` | Hybrid reserved contiguous RAM, virtual paging, swap device, LRU / Second Chance / FIFO |
| `core/security` | User/kernel modes, accounts in `/etc`, encryption at rest, integrity record and antivirus |
| `core/storage/disk` | Fixed-size blocks holding real bytes |
| `core/storage/device` | The `Device` interface everything above storage uses |
| `core/storage/blockio` | I/O requests, queues, flush reports, RAID events |
| `core/storage/sched` | FCFS, SSTF, SCAN, C-SCAN as pure functions |
| `core/storage/hdd` | Tracks and a scheduled head |
| `core/storage/ssd` | Flash pages, FTL, wear leveling |
| `core/storage/raid` | RAID 0/1/4/5 over member devices |
| `core/fs` | Directory tree, paths, CRUD, owners and permission checks, compaction |
| `core/fs/alloc` | Contiguous, linked (FAT) and indexed (i-node) allocation |
| `core/fs/diag` | Block map, fragmentation, compaction needs |
| `ui/shell` | The single command interpreter; returns typed results |
| `ui/render` | Results and I/O as text |
| `ui/script` | Runs command sequences into transcripts |
| `ui/demo` | Embedded scenarios, one per mechanism, grouped by block and run by `demo` and the golden tests |
| `ui/tui` | Bubble Tea interface |
| `ui/cli` | Cobra commands and flags |

## Dependency rules

- `core` never imports `ui`.
- Blocks depend only downwards: `kernel → security → fs → storage` and
  `kernel → process → memory → storage`.
- Inside a block, siblings share interfaces (`device.Device`,
  `blockio.Flusher`) rather than importing each other.
- Only `core/kernel` knows every block and wires them together.
- Every command goes through `ui/shell`; nothing else parses commands.
- Formatting lives in `ui/render` (text) and `ui/tui` (visuals); core types
  only expose data.

## The file system on disk

Everything except a small controller state (free-block bitmap, root block,
working directory) lives in device blocks, so RAID, SSD remapping,
encryption and the antivirus see real metadata.

- **Directory block:** a header (`PDIR`, entry count) followed by 64-byte
  entries: name (up to 40 bytes), owner UID and GID, kind, flags (bit 0:
  encrypted), permission bits, size, and a `Ref` that the allocation
  strategy interprets. A directory occupies one block. The root directory
  belongs to root with mode `755`.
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

- **Modes:** the superuser (UID 0) runs in kernel mode (`KERNEL_MODE`),
  everyone else in user mode (`USER_MODE`). Privileged commands (`compact`,
  `set_alloc`, `fail_disk`, `rebuild`, `useradd`, `chown`,
  `memory_compact`, ...) check the mode in the shell and are audited when
  refused.
- **Accounts:** users and groups live in the simulated file system, as in
  Unix: `/etc/passwd` (`name:uid:gid`) and `/etc/group` (`name:gid`) are
  world-readable, `/etc/shadow` (`name:salt:hash`) is readable by root
  only. Hashes are `SHA-256(salt:password)` with salts from the seeded
  random source. The files are written when an account or group is
  added and read back when a file system is mounted. Until then the only
  account is root (password `root`). `login` needs the password; `logout`
  leaves the `guest` session, which has no account and gets the "others"
  bits everywhere.
- **Permissions:** each node's owner, group and `rwxrwxrwx` bits are in
  its directory entry and enforced by `fs` against the session's
  credentials: search (`x`) on every directory of a path, `w` and `x` on
  the parent to create, remove or move, `r` to read or list, `w` to write.
  Only the owner or root may `chmod`; only root may `chown`. Root bypasses
  every check. New files get `644`, new directories `755`.
- **Encryption at rest:** `encrypt_file` stores `PENC`, a 16-byte IV from
  the seeded source, the AES-256-CTR ciphertext and an HMAC-SHA256 tag
  over all of it, and marks the entry as encrypted. Ordinary writes to an
  encrypted file are refused. A wrong key or a modified byte fails the tag
  check, so `decrypt_file` changes nothing.
- **Integrity and antivirus:** the file system runs on a tracked view of
  the device: every write through it, data and metadata alike, records
  the block's SHA-256 as official. Tampering commands write to the raw
  device. `antivirus_scan PATH` compares the blocks of every directory,
  inode and data block under PATH (and, for `/`, the FAT) with their
  official hashes, reports an unreadable directory instead of failing,
  and matches the content of intact files against exact, named
  signatures. Kernel compaction keeps the official hash of a tampered
  block wherever it moves, so rewriting it does not make it official.
  The record of official hashes is kept outside the disk, like a
  tripwire baseline, so tampering with the disk cannot rewrite it.

## The memory model

`core/memory` divides simulated physical RAM into two regions:

- **Reserved static region:** contiguous First-Fit allocation after the
  base kernel segment (`kernel_size`) for critical processes. Terminating
  one leaves holes (external fragmentation); `memory_compact` slides the
  remaining segments down into one free block.
- **Dynamic virtual memory:** fixed-size frames holding the pages' bytes,
  with demand paging and per-process page tables (`Present`, `Frame`,
  `InSwap`, `Referenced`, `Dirty`). A partial last page is internal
  fragmentation. When RAM is full, `lru`, `second_chance` or `fifo` picks
  a victim. LRU compares a global sequence of references, which every
  command advances alike.
- **Swap:** a block device with one page per block and four pages per
  frame. A dirty victim is written to its slot; a clean one is dropped,
  since its slot (or its initial image) already holds its bytes. A page
  fault reads the slot back. Terminating a process frees its slots.

## The process and scheduling model

`core/process` manages Process Control Blocks on top of `core/memory`:

- **Lifecycle:** `NEW → READY → RUNNING → BLOCKED → TERMINATED`, with
  burst, remaining time, priority and arrival (never earlier than the
  clock when the process is created). A process that runs its whole
  burst frees its memory and mutexes at once; its PCB stays for metrics.
- **Syscalls:** a scheduled or seeded random I/O syscall blocks the
  process for its duration. The kernel turns disk syscalls into requests
  on the file system's device (`read_disk` and `disk_io` read a block,
  `write_disk` rewrites one), which the device queues and schedules like
  any other request.
- **Threads and mutexes:** a thread that locks a held mutex blocks in its
  FIFO wait queue; unlocking hands the mutex to the first waiter.
  Mutexes are not recursive. When every thread of a process waits, the
  process is `BLOCKED` and leaves the ready queue until a handover wakes
  one. Terminating an owner hands its mutexes on.
- **Scheduling:** `schedule` runs a 1 ms discrete-event loop with
  `Priority_RR` (preemptive priority levels with Round-Robin inside each),
  `RR` or `Priority`, and reports the CPU timeline, I/O events, waiting
  time (turnaround minus burst minus I/O time), turnaround time, context
  switches and CPU utilization. When only processes blocked on mutexes
  remain, it stops and reports the deadlock.

## State images

`core/image` writes the configuration, the I/O settings, the file system's
controller state, each device's state (blocks in base64, heads, queues,
SSD wear, RAID health), the security session, audit log and official
hashes, and the memory (frame and swap contents) and process state as
JSON with a `version` field. Accounts travel inside the disk blocks. Loading rebuilds
the kernel from the saved configuration, restores every device and mounts
the file system without writing to it.

## Tests

Tests live in `tests/`, mirroring `core/` and `ui/`, as external packages
that use only exported APIs; internal details are checked through what can
be observed, such as bytes on disk or rendered output. Each built-in
scenario is also a golden test: its transcript must match
`tests/ui/demo/testdata/NAME.golden` byte for byte.
