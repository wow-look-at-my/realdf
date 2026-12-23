# realdf

A `df` replacement that prints physical capacity, used and free space. `package main` at the root, cobra for flags.

- Build and test with `go-toolchain` only, from the repository root.
- Invariant: a row never shows a figure the tool cannot verify without `estimate` or `UNVERIFIED` in CHECK and a reason in NOTES.
- Invariant: no directory walks and no per-dataset listing. The tool must stay as fast as `df`.
- `system.go` is the only door to the machine (commands, files, statfs, loop ioctl). Tests use `fakeSystem` and the real ZFS output in `testdata/`.
- `hosts.go` lists the volumes of each operating system. One binary runs on all of them, so switch on `sys.host()`, not on a build tag.
- `hosts/*.dats` runs the built binary on a real host against the tools of that host. CI runs one file per system.
- `zfs_math.go` holds the ZFS arithmetic.
- `collect.go` builds the rows, links nested storage to its host and makes the total. `render.go` prints.
