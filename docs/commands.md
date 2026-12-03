# Commands

Every block below can be copied and pasted as is. Blocks marked
**terminal** go in your shell; blocks marked **simulator** go in the
practice-os command bar (TUI) or in `practice-os shell`, one line at a
time.

If practice-os is not installed, replace `practice-os` with
`go run ./cmd/practice-os` and run it from the repository root.

- [Running practice-os](#running-practice-os)
- [Walkthroughs](#walkthroughs)
- [Simulator command reference](#simulator-command-reference)
- [Flags](#flags)
- [Terminal UI keys](#terminal-ui-keys)

## Running practice-os

Open the terminal UI (**terminal**):

```
practice-os
```

With the Stage 1 setup (16 blocks of 4 KB, indexed allocation):

```
practice-os --preset stage1
```

With the Stage 2 setup (RAID 5 of 3 HDDs, SSTF, I/O trace on):

```
practice-os --preset stage2
```

With the Stage 3 setup (single HDD, 64 blocks, indexed allocation, security):

```
practice-os --preset stage3
```

With the Stage 4 setup (4 MB reserved RAM, 16 KB dynamic virtual memory with 4 frames of 4 KB and LRU):

```
practice-os --preset stage4
```

With the Stage 5 setup (Stage 4 memory + Priority + Round-Robin scheduler with 2ms quantum, syscalls and mutexes):

```
practice-os --preset stage5
```

Run a few commands and print a transcript:

```
practice-os -c 'mkdir /docs; create /docs/a.txt --size 10KB; tree'
```

Interactive shell (leave with `exit` or `ctrl+d`):

```
practice-os shell
```

Run a script file (one command per line, `#` comments):

```
practice-os run scenario.txt
```

Keep the state between sessions in a file:

```
practice-os shell --image session.json
```

List the built-in scenarios, grouped by block (`fs`, `io`, `security`,
`memory`, `process`), then run one, a whole block, or all of them:

```
practice-os demo
```

```
practice-os demo disk-scheduling
```

```
practice-os demo security
```

```
practice-os demo all
```

Each scenario brings its own setup (a preset, sometimes with flags such as
`--device ssd`), shown in the list and in its header.

## Walkthroughs

Each walkthrough is one **terminal** line. To follow it step by step,
open the TUI with the same flags and type the commands between quotes one
at a time.

### Files and the block map

```
practice-os --preset stage1 -c 'mkdir /system; mkdir /system/logs; create /system/logs/app.log --size 10KB; tree; fs_status --details'
```

The map shows each block's role; the last data block of `app.log` holds
2048 of 4096 bytes: internal fragmentation.

### Reading, writing and moving

```
practice-os -c 'mkdir /notes; create /notes/todo.txt "buy disks"; write_file /notes/todo.txt " and a fan"; cat /notes/todo.txt; mv /notes/todo.txt /todo.txt; ls /; rm -r /notes; tree'
```

### External fragmentation and compaction

```
practice-os --alloc contiguous -c 'create /a --size 8KB; create /b --size 12KB; create /c --size 8KB; create /d --size 20KB; rm /b; create /big --size 20KB; fs_status --details; compact; create /big --size 20KB; fs_status'
```

Removing `/b` leaves two free runs of 3 blocks. The first `create /big`
(5 blocks) fails: there is enough free space, but not in one run.
`compact` packs the files together and the second one succeeds. The run
ends with `Error: 1 of 10 commands failed`, as intended.

### Linked allocation (FAT)

```
practice-os --alloc linked -c 'create /report.txt --size 6KB; create /notes.txt "first line"; write_file /report.txt --size 14KB; fs_status --details'
```

`report.txt` grows past `notes.txt`: the map shows its FAT chain jumping
over it (`next: 03`, `next: 05`, `next: 06`, skipping block 04).

### Disk-arm scheduling

```
practice-os --blocks 200 -c 'sched --queue 98,183,37,122,14 --head 53 --alg sstf; sched --queue 98,183,37,122,14 --head 53 --alg fcfs; sched --queue 98,183,37,122,14 --head 53 --alg scan; sched --queue 98,183,37,122,14 --head 53 --alg cscan'
```

SSTF moves the head 208 tracks; FCFS 469, SCAN 331, C-SCAN 382.

### Disk requests from file operations

```
practice-os -c 'io_trace on; mkdir /logs; create /logs/app.log --size 10KB; write_file /logs/app.log "New record"'
```

Requests from several commands, served together:

```
practice-os -c 'io_defer on; create /a.txt "first"; create /b.txt "second"; io_queue; io_flush'
```

### RAID 5: failure and recovery

```
practice-os --preset stage2 -c 'io_trace off; mkdir /data; create /data/sheet.csv --size 8KB; raid_status /data/sheet.csv; fail_disk 2; read_file /data/sheet.csv; rebuild; raid_status'
```

After `fail_disk 2` the file is still readable: each lost block is
rebuilt by XOR of the other two disks.

### SSD wear leveling

```
practice-os --device ssd -c 'create /log --size 4KB; write_file /log --size 4KB; write_file /log --size 4KB; write_file /log --size 4KB; ssd_wear'
```

Each rewrite goes to a fresh flash page and the old one is erased; the
erases spread across the pages.

### Saving a session

```
practice-os --preset stage2 --image session.json -c 'mkdir /kept; create /kept/f "still here"; fail_disk 2'
```

```
practice-os --image session.json -c 'cat /kept/f; raid_status'
```

The second run starts from the saved state, failed disk included.

### Authentication and ACL verification

```
practice-os --preset stage3 -c 'groupadd devs; useradd carlos --group devs --password 123; mkdir /system; create /system/config.sys "root_secret"; chmod 750 /system/config.sys; login --user carlos --password 123; read_file /system/config.sys'
```

`carlos` logs in under user mode (`USER_MODE`). Reading `/system/config.sys`
(mode `750`, owned by `root:admin`) is blocked by the ACL security check:
`carlos` is neither the owner nor in group `admin`, and the "others" bits
grant nothing. The run ends with `Error: 1 of 7 commands failed`.

Accounts live in the simulated disk: `useradd` writes `/etc/passwd`,
`/etc/group` and `/etc/shadow` (salted SHA-256 hashes, readable by root
only). `logout` leaves the unprivileged `guest` session; log back in as
`root` with `login --user root --password root`.

### Encryption at rest and antivirus scan

```
practice-os --preset stage3 -c 'mkdir /home; mkdir /home/carlos; create /home/carlos/secret.txt "my secrets"; encrypt_file /home/carlos/secret.txt --key "MyKey123"; decrypt_file /home/carlos/secret.txt --key "wrong"; mkdir /system; mkdir /system/logs; create /system/logs/app.log "system ok"; create /system/logs/drop.bin "payload PRACTICE-OS-SIM:TROJAN:OPEN-BACKDOOR"; corrupt_file /system/logs/app.log; antivirus_scan /'
```

The file is encrypted with AES-256-CTR under a fresh IV and authenticated
with HMAC-SHA256. Decrypting with the wrong key fails and leaves the file
as it was (the run ends with `Error: 1 of 11 commands failed`).
`corrupt_file` writes straight to the device, bypassing the integrity
record; `antivirus_scan` compares every block of each file, directory and
inode with its official hash, so it reports `app.log` as tampered, the
encrypted file as intact, and `drop.bin` by its signature name.

### Reserved memory, fragmentation and compaction

```
practice-os --preset stage4 -c 'create_process --name "Kernel_DiskDriver" --size 512KB --type critical; create_process --name "Kernel_NetDriver" --size 1024KB --type critical; create_process --name "Kernel_CryptoEngine" --size 512KB --type critical; terminate_process --name "Kernel_NetDriver"; memory_status --reserved; memory_compact --reserved'
```

Critical processes are placed contiguously after the 1 MB base kernel.
Terminating the middle process creates two non-contiguous free holes
(external fragmentation); `memory_compact --reserved` slides the remaining
process down and restores a single contiguous free block.

### Virtual memory paging, internal fragmentation and LRU

```
practice-os --preset stage4 -c 'create_process --name "Text_Editor" --size 12KB --type normal; execute_step --process Text_Editor --instruction "LOAD_DATA page 0"; execute_step --process Text_Editor --instruction "LOAD_DATA page 1"; execute_step --process Text_Editor --instruction "LOAD_DATA page 2"; create_process --name "App_Browser" --size 10KB --type normal; execute_step --process App_Browser --instruction "LOAD_DATA page 1"; translate_address --process App_Browser --page 1; execute_step --process App_Browser --instruction "LOAD_DATA page 2"; memory_status --virtual'
```

`App_Browser` calculates 3 logical pages on demand with 2048 bytes of
internal fragmentation in its last page. When RAM fills up, accessing
page 2 triggers a page fault and LRU evicts the least recently used page.
With `STORE_DATA page 0` instead of `LOAD_DATA page 0`, that page is dirty
and is written to a slot of the swap device; a clean page is dropped
without writing, since its bytes are already on disk.

### Process paging, embedded syscalls and mutex contention

```
practice-os --preset stage5 -c 'create_process --name "App_Web" --burst 8ms --priority 1 --syscall "read_disk at 5ms (duration: 4ms)"; create_process --name "App_Render" --burst 5ms --priority 2 --syscall "random"; run_simulation --process App_Render --steps 2 --pages 1,0; run_simulation --process App_Web --steps 5 --pages 2,7,2,4,5; mutex_lock --process App_Render --thread T1 --mutex Buffer_Video; mutex_lock --process App_Render --thread T2 --mutex Buffer_Video; mutex_unlock --process App_Render --thread T1 --mutex Buffer_Video; ps'
```

`run_simulation` issues dynamic page accesses against virtual memory, triggers
an LRU replacement when dynamic RAM fills up, and blocks the process
automatically when its scheduled syscall fires; the syscall sends a read
request to the storage device. Thread `T2` blocks automatically when
trying to lock a mutex already held by `T1`; the process stays `READY`
because `T1` can still run.

### Combined Priority + Round-Robin scheduling and metrics

```
practice-os --preset stage5 -c 'create_process --name "App_Web" --burst 8ms --priority 1 --syscall "read_disk at 3ms (duration: 4ms)"; create_process --name "App_Render" --burst 5ms --priority 2; create_process --name "App_API" --burst 4ms --priority 1; schedule --algorithm Priority_RR --quantum 2ms'
```

Runs Priority 1 processes in Round-Robin with a 2ms quantum, automatically
blocks `App_Web` on disk I/O at executed time 3ms, unblocks it back into
Priority 1 when I/O completes, and prints the final WT, TAT, context-switch
and CPU utilization report. Waiting time is turnaround minus CPU burst
minus time blocked on I/O. A finished process frees its memory and
mutexes at once.

### Deadlock

```
practice-os --preset stage5 -c 'create_process --name A --burst 4ms; create_process --name B --burst 4ms; mutex_lock --process A --thread T1 --mutex disk; mutex_lock --process B --thread T1 --mutex net; mutex_lock --process A --thread T1 --mutex net; mutex_lock --process B --thread T1 --mutex disk; schedule'
```

Each process holds one mutex and waits for the other's. Once all of a
process's threads wait, the process is `BLOCKED` and leaves the ready
queue; with nothing left to run, `schedule` stops and reports who waits
for what.

## Simulator command reference

Paths can be absolute (`/a/b`) or relative to the working directory
(`b`, `../a`). Sizes accept `B`, `KB`, `KiB`, `MB`, `MiB` (`KB` = 1024
bytes). Several commands can share a line, separated by `;`.

### Navigation

| Command | Description |
|---|---|
| `pwd` | Print the working directory |
| `cd [PATH]` | Change the working directory (`/` by default) |
| `ls [PATH]` | List a directory |
| `tree [PATH]` | Show the directory tree |

```
cd /system/logs
```

### Files and directories

| Command | Description |
|---|---|
| `mkdir PATH` | Create a directory; its parent must exist |
| `create PATH --size SIZE` | Create a file of SIZE bytes of synthetic content (A–Z repeated) |
| `create PATH "TEXT"` | Create a file containing TEXT |
| `read_file PATH`, `cat PATH` | Show a file; binary or large files as a hexdump |
| `write_file PATH "TEXT"` | Append TEXT |
| `write_file PATH "TEXT" --truncate` | Replace the content with TEXT |
| `write_file PATH --size SIZE` | Replace the content with SIZE bytes of synthetic content |
| `update PATH --size SIZE` | Truncate or extend to SIZE |
| `rm PATH` | Remove a file or an empty directory |
| `rm -r PATH` | Remove a directory and everything in it |
| `mv SRC DST` | Move or rename; into DST if it is a directory |

```
create /hello.txt "Hello, disk"
```

```
write_file /hello.txt " and blocks" --truncate
```

### Disk and allocation

| Command | Description |
|---|---|
| `fs_status` | Usage, fragmentation and whether compaction is needed |
| `fs_status --details` | Block-by-block map and per-file fragmentation report |
| `compact` | Pack used blocks at the start of the disk |
| `set_alloc contiguous` / `linked` / `indexed` | Change the allocation strategy (empty disk only; formats it) |

```
fs_status --details
```

### I/O and scheduling

| Command | Description |
|---|---|
| `sched --queue T1,T2,…` | Schedule tracks with the configured algorithm and head |
| `sched --queue T1,T2,… --head N --alg A` | Choose the head and the algorithm (`fcfs`, `sstf`, `scan`, `cscan`) |
| `io_trace on` / `off` | Show each command's disk requests and their scheduling |
| `io_defer on` / `off` | Keep requests queued across commands |
| `io_queue` | Show the queued requests |
| `io_flush` | Serve the queued requests |

```
sched --queue 98,183,37,122,14 --head 53 --alg sstf
```

### RAID and SSD

| Command | Description |
|---|---|
| `raid_status` | Array health and how used blocks spread over the disks |
| `raid_status PATH` | The same, for one file's blocks |
| `fail_disk N` | Fail disk N (1-based): its contents are wiped |
| `rebuild` | Restore failed disks from the others |
| `ssd_wear` | Erases and writes per flash page, and the FTL mapping |

```
fail_disk 2
```

### Security and identity

| Command | Description |
|---|---|
| `login --user NAME --password PASS` | Authenticate as user NAME (the only built-in account is `root`, password `root`) |
| `logout` | End the session; until the next login the session is the unprivileged `guest` |
| `whoami` | Show current user, group, and execution mode |
| `useradd NAME [--group GROUP] [--password PASS]` | Create a user (Kernel mode only) |
| `groupadd NAME` | Create a user group (Kernel mode only) |
| `chmod MODE PATH` | Change permissions (e.g. `750` or `rwxr-x---`) |
| `chown OWNER[:GROUP] PATH` | Change file owner and group (Kernel mode only) |
| `encrypt_file PATH --key KEY` | Encrypt file content at rest with AES-256-CTR and an HMAC-SHA256 tag |
| `decrypt_file PATH --key KEY` | Decrypt it; a wrong key fails and changes nothing |
| `antivirus_scan [PATH]` | Check the blocks under PATH (`/` by default) against their official hashes and scan file content for signatures |
| `corrupt_block BLOCK` | Overwrite a physical block straight on the device (Kernel mode only) |
| `corrupt_file PATH` | Flip a byte of a file's first data block straight on the device (Kernel mode only) |
| `sec_status` | Show security subsystem status, active user and execution mode |

```
useradd carlos --password 123
```

```
login --user carlos --password 123
```

```
encrypt_file /home/carlos/secret.txt --key "MyKey123"
```

```
antivirus_scan /
```

### Memory management

| Command | Description |
|---|---|
| `create_process --name NAME --size SIZE [--type critical\|normal]` | Create a critical reserved process or virtual paged process |
| `terminate_process --name NAME` | Terminate a process and free its reserved segment or dynamic frames/swap |
| `memory_status [--reserved] [--virtual]` | Show reserved map, dynamic frames, fragmentation, and swap usage |
| `memory_compact [--reserved]` | Compact reserved contiguous RAM to eliminate external fragmentation (Kernel mode) |
| `translate_address --process NAME --page N [--offset B]` | Translate logical page into physical frame |
| `execute_step --process NAME --instruction "..." [--page N]` | Execute memory reference (handles HIT, page fault, swap, and replacement) |
| `page_table --process NAME` | Show detailed page table for a virtual process |
| `set_page_alg ALG` | Set page replacement policy: `lru`, `second_chance` or `fifo` (Kernel mode) |

```
create_process --name "App_Browser" --size 10KB --type normal
```

```
translate_address --process App_Browser --page 1
```

```
memory_compact --reserved
```

### Processes, threads, mutexes and scheduling

| Command | Description |
|---|---|
| `create_process --name NAME --burst 8ms --priority 1 [--type critical\|normal] [--syscall SPEC]` | Create a process with burst time, priority, and scheduled or `random` I/O syscall |
| `run_simulation --process NAME [--steps N] [--pages P1,P2,...]` | Run 1ms CPU steps with dynamic page references, RAM/LRU summary, and syscall blocking |
| `create_thread --process NAME --name TID` | Create a thread inside a process |
| `mutex_lock --process NAME --thread TID --mutex RESOURCE` | Acquire a mutex or automatically block the thread if held |
| `mutex_unlock --process NAME --thread TID --mutex RESOURCE` | Release a mutex and wake the next waiting thread |
| `mutex_status` | Show all mutexes, lock owners, and wait queues |
| `schedule [--algorithm Priority_RR\|RR\|Priority] [--quantum 2ms]` | Run the CPU scheduler and print timeline and WT/TAT metrics |
| `ps`, `process_status` | List active processes, lifecycle states, bursts, and threads |

```
create_process --name "App_Web" --burst 8ms --priority 1 --syscall "read_disk at 3ms (duration: 4ms)"
```

```
schedule --algorithm Priority_RR --quantum 2ms
```

## Flags

Flags go before or after the subcommand and override the configuration
file (`./practice-os.yaml` or `--config FILE`).

| Flag | Values |
|---|---|
| `--preset` | `stage1`, `stage2`, `stage3`, `stage4`, `stage5` |
| `--config` | a YAML file; see `practice-os.example.yaml` |
| `--image` | a state file: loaded if it exists, saved when the session ends |
| `--block-size` | `512B` … `64KB`, a power of two |
| `--blocks` | blocks per disk |
| `--alloc` | `contiguous`, `linked`, `indexed` |
| `--device` | `hdd`, `ssd`, `raid` |
| `--disks` | disks in the RAID array |
| `--raid-level` | `0`, `1`, `4`, `5` |
| `--sched` | `fcfs`, `sstf`, `scan`, `cscan` |
| `--head` | initial head track |
| `--dynamic-size` | dynamic virtual RAM size (e.g. `16KB`, `256KB`) |
| `--page-alg` | `lru`, `second_chance`, `fifo` |
| `--quantum` | Round-Robin quantum in milliseconds |
| `--seed` | random seed |
| `--ascii` | plain ASCII drawing |
| `--animation` | `off`, `slow`, `normal`, `fast` |

```
practice-os --device raid --disks 4 --sched cscan --animation slow
```

## Terminal UI keys

| Key | Action |
|---|---|
| `enter` | Run the command |
| `tab` / `shift+tab` | Next / previous view (FS, I/O, RAID/SSD, Security, Memory, Processes) |
| `↑` / `↓` | Command history |
| `pgup` / `pgdn`, `shift+↑` / `shift+↓`, mouse wheel | Scroll the log |
| `esc` | Skip the current animation |
| `ctrl+c` | Quit |
