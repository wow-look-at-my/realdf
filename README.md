# realdf

Disk space as it physically is. `realdf` replaces `df` for one job. It says how big each piece of storage really is, how much is really used and how much is really free.

The rule behind every figure: if `realdf` says a volume holds X, you can write X bytes of random data to it. Parity, filesystem reserves and dedup savings are not capacity.

Example output:

```
STORAGE       CAPACITY     USED     FREE  USED%  CHECK  MOUNT          NOTES
cache           483 GB   428 GB  54.9 GB    89%  exact  /mnt/cache
ssdpool        7.86 TB  6.70 TB  1.16 TB    85%  exact  /mnt/ssdpool
  agent-host   1.16 TB   877 kB  1.16 TB     0%  exact  -              inside ssdpool, which limits its free space; not added to the total
md1p1          4.00 TB  3.00 TB  1.00 TB    75%  exact  /mnt/disk1

TOTAL          12.3 TB  10.1 TB  2.22 TB    82%  exact  -              nested rows left out: 1
```

## Usage

```bash
realdf            # decimal units: TB = 10^12 bytes
```

```bash
realdf --binary   # binary units: TiB = 2^40 bytes
```

```bash
realdf --bytes    # exact byte counts
```

```bash
realdf --explain  # the arithmetic for each row, beside what zpool, zfs and df claim
```

## The CHECK column

- `exact`: computed from measured physical inputs.
- `estimate`: close, but one input is not exact. NOTES says which.
- `UNVERIFIED`: the figures are what the storage claims, or `unknown` when it gives none. NOTES says why.

`realdf` never prints a borrowed figure without that mark.

## What it lists

One row per ZFS pool and per filesystem on a real device, plus a total. Union views, overlays, RAM filesystems and read-only images get no row. Storage that lives in a file on other storage is shown under its host and is left out of the total.

It walks no directories. One binary runs on Linux, macOS on Apple silicon, and Windows on x64:

- **Linux**: the mount table, plus the ZFS commands when ZFS is present.
- **macOS**: the volumes of an APFS container share its space, so the container is one row. Space that macOS calls purgeable counts as used.
- **Windows**: `mountvol`, `net use` and the registry. Windows does not say which volume sits on a virtual disk or a Storage Space. When it has one beside a physical disk, every local volume is marked `estimate`.

## Build

Run `go-toolchain` in the repository root. The binary lands in `build/realdf`.

## License

MIT. Dependencies: cobra (Apache-2.0), golang.org/x/sys (BSD-3-Clause), go-containers (the owner's own module. It ships no license file), testify (MIT, tests only).
