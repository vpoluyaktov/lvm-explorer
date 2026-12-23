# lvm-explorer architecture

Terminal storage and LVM explorer for headless Linux servers. Conventions follow
[pci-explorer](https://github.com/vpoluyaktov/pci-explorer) and
[systemd-explorer](https://github.com/vpoluyaktov/systemd-explorer).

## Constraints

- Single static binary, no cgo, linux/amd64 and linux/arm64.
- UI: vtui v0.1.447 with its three `replace` directives (see `go.mod`).
- Tools are run with an argument vector, never through a shell.
- No permission system of its own: a regular user is read-only, root is read-write.

## Packages

| Package | Role |
|---------|------|
| `cmd/lvm-explorer` | flags, wiring, signals |
| `internal/system` | the only access to the machine: run a tool, read a file; replay and record |
| `internal/collect` | turns tool output into a `model.Snapshot` |
| `internal/model` | the storage graph and text cleaning |
| `internal/diagnose` | warnings from a snapshot |
| `internal/manage` | safety rules: a snapshot and a request become commands, or a refusal |
| `internal/demo` | captured fixtures behind `--demo` and the tests |
| `internal/explain` | `Explainer` interface only |
| `internal/ui` | vtui front end; with `cmd`, the only importer of vtui |

## Data

| Shown | Source |
|-------|--------|
| Block devices, stacking, filesystem types | `lsblk --json` |
| Filesystem usage | `findmnt --json` |
| Swap usage | `/proc/swaps` |
| RAID state | `/proc/mdstat` |
| Volume groups, volumes, physical volumes (root) | `vgs`, `lvs`, `pvs --reportformat json` |
| LVM layout without root | `/sys/class/block/dm-*/dm/uuid` and device-mapper names |
| Partition positions | `/sys/class/block/*/start` |
| Drive health (root) | `smartctl --json`, cached 5 minutes, sleeping disks left asleep |

Without root, pools and snapshots are recognised from device-mapper's `-tpool`, `-real`
and `-cow` devices.

## The graph

The stack is not a tree: arrays and volume groups have several parents. `Snapshot.Nodes`
holds each node once, linked both ways. Block devices hang under what `lsblk` puts them
on; volumes hang under their volume group, thin pool or snapshot origin. The UI expands a
node at its first parent and shows references under the others.

## Changes

- `manage.Make` is pure, so every refusal is unit tested. It returns argument vectors.
- Read-only is structural: without root the UI holds no `Runner`.
- After confirmation the UI collects again, plans again and compares the volume (UUID, size,
  filesystem), commands, effects and warnings. Different plan: nothing runs.
- On-disk signatures (`Node.Member`) are kept although no filesystem is shown for them:
  `pvs` does not list physical volumes on logical volumes by default.
- `system.Host.Change` has no timeout, starts a new session and writes output to a file,
  so neither a hangup nor the program ending kills a resize.
- Names are checked against LVM's character set and may not start with `-`.
- `lvremove` and `lvreduce` get `--yes` because their prompts have no terminal to answer
  them; LVM itself still refuses a volume that is in use.

## UI rules

- vtui state is touched only on its goroutine; work returns through `PostTask`.
- One collection at a time; a request made meanwhile runs once afterwards.
- Device names, labels and mount points are untrusted: control characters are stripped
  before drawing.
- The tree is our own widget: vtui's `TreeView` draws one colour and cannot report its
  selection.
