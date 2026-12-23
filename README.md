# lvm-explorer

[![CI](https://github.com/vpoluyaktov/lvm-explorer/actions/workflows/ci.yml/badge.svg)](https://github.com/vpoluyaktov/lvm-explorer/actions/workflows/ci.yml)

**A disk on your server is filling up, and you want to see which layer is out of space.**

lvm-explorer is a terminal storage and LVM explorer for headless Linux servers. It shows
the whole stack in one tree, from disk to mount point, with size and usage bars at every
layer, and it can grow, snapshot and remove logical volumes. A hobby project.

- Turbo Vision style interface with menus, F-keys, dialogs and mouse support
- Works over SSH, ships as one static binary (amd64, arm64)
- Read-only as a regular user; changing volumes needs root

![The storage tree with usage bars, the details of a degraded RAID array and the list of warnings](docs/screenshots/main.png)

*A degraded RAID array: marked in the tree, explained on the right, listed below.*

## What it shows

Disks, partitions, RAID, LUKS, LVM, filesystems and mounts in one tree. A RAID array or
volume group that spans several disks appears in full under the first; the others show
`^ name`, and Enter goes there.

Green, yellow and red bars mean space that can run out: filesystems, thin pools, snapshots
and swap. Cyan means allocated or partitioned.

### Where the space went

![The space map of a volume group, with a legend naming each volume and the free space](docs/screenshots/volume-group.png)

### How full a thin pool really is

Data and metadata separately, and whether its volumes promise more than it has.

![A thin pool with its data and metadata bars and an overcommit note](docs/screenshots/thin-pool.png)

### What needs attention

The warnings panel lists degraded or inactive RAID; filesystems, thin pools and snapshots
at 80% (critical at 95%); missing physical volumes; unallocated and unpartitioned space,
empty disks and unmounted filesystems. Enter on a warning goes to the device.

## What it changes

Extend, create, snapshot, reduce and remove logical volumes from the F7 menu
([how](#managing-volumes)).

### Every command, before it runs

![A confirmation showing the exact lvextend command, its effect and a warning about the degraded array](docs/screenshots/extend.png)

### Destroying data takes typing the name

![A confirmation to remove a volume, asking for its name to be typed](docs/screenshots/remove.png)

### Unsafe changes are refused

![A dialog refusing to shrink an XFS volume](docs/screenshots/refused.png)

## Without sudo

Disks, partitions, RAID, LUKS, mounts, filesystem usage and the names of active volumes
are visible. Volume group and physical volume free space, thin pool and snapshot usage,
inactive volumes and drive health need root; the screen says so where they are missing.

![The same machine seen by a regular user: missing figures are marked sudo](docs/screenshots/read-only.png)

<sub>The screenshots use the made-up data of `--demo`. `python3 -I docs/screenshots.py`
regenerates them.</sub>

## Managing volumes

You do this inside the app; there is nothing to type at a shell prompt.

1. Start it with `sudo lvm-explorer`.
2. Select a volume, thin pool, snapshot or volume group in the tree.
3. Press the action's key from the bottom bar, or **F7** for a list of actions.
4. Fill in what it asks for, such as a size or a name.
5. Read the confirmation and choose **Run**. The app makes the change and reloads the tree.

| Action | Available on | What it does |
|--------|--------------|--------------|
| Extend (**F2**) | volume, thin pool, snapshot | Makes it bigger, together with its filesystem |
| Create volume (**F4**) | volume group, thin pool | Adds a volume, formatted as ext4 or XFS if you like; it is not mounted |
| Snapshot (**F6**) | volume | Keeps a point-in-time copy |
| Reduce (**F3**) | volume | Makes it smaller, together with its filesystem |
| Remove (**F8**) | volume, thin pool, snapshot | Deletes it |

The confirmation lists the LVM commands the app is about to run, so that you can check them
before anything changes.

- Only root can change anything.
- Enter on the confirmation picks Cancel.
- Reduce and Remove also ask you to type the volume name.
- After you confirm, the storage is read again. If the volume was replaced, resized or
  reformatted meanwhile, or the commands or their effects would differ, nothing runs.
- It stops at the first command that fails.
- A running command is not cancelled. Quitting is refused until it ends, and it survives a
  dropped SSH connection.

Refused:

- Removing a volume that is mounted, open, used as swap, holds a physical volume or RAID
  member (even an idle one), has an open LUKS container, has snapshots, or (a pool) still
  holds volumes.
- Shrinking XFS, a mounted filesystem, or a volume with no recognised filesystem.
- Resizing through LUKS or anything else built on the volume.
- Any change to a volume whose snapshot is being merged back.
- Growing swap, unmounted XFS, or filesystems other than ext2/3/4 and XFS.
- Any change in a volume group with a missing physical volume.

A closed LUKS container, a virtual machine's disk, an inactive volume or one listed in
`/etc/fstab` can be removed, with a warning that says which it is.
Partitions, RAID arrays, LUKS containers and volume groups themselves are not changed, and nothing is mounted or added to `/etc/fstab`.
Use the command line for those.

## Build

Go 1.26.6 or newer (older Go downloads it automatically):

```
make build                # bin/lvm-explorer-<arch>, static, no cgo
make build GOARCH=arm64
```

## Use

```
lvm-explorer          # read-only, as any user
sudo lvm-explorer     # root: everything is visible, volumes can be changed
lvm-explorer --demo   # made-up data; changes are shown but not run
lvm-explorer --ascii  # bars and tree lines without block characters
```

The second row of the screen always shows the mode.

| Key | Action |
|-----|--------|
| Up, Down | Select, or scroll |
| Left, Right | Close or open a branch |
| Enter | Open or close; on `^`, go to the full entry; on a warning, go to the device |
| Tab, Shift+Tab | Tree, details, warnings |
| F1 | Help |
| F2 | Extend the selected volume (root) |
| F3 | Reduce it (root) |
| F4 | Create a volume (root) |
| F5 | Reload, including drive health |
| F6 | Take a snapshot (root) |
| F7 | List the changes for the selected item (root) |
| F8 | Remove it (root) |
| F9 | Menu |
| F10, Ctrl+C | Quit |

The screen refreshes every 5 seconds.

## Requirements

- `lsblk` and `findmnt` (util-linux 2.37 or newer).
- `vgs`, `lvs`, `pvs` for LVM details, as root.
- `smartctl` (smartmontools 7 or newer) for drive health, as root; optional.

## Limits

- Viewing and every change were tested on Ubuntu 24.04 (LVM 2.03.16) in a virtual machine
  with RAID, LUKS and LVM on loop devices, not on physical hardware. SMART output in the
  tests is made up, because virtual disks have none.
- Keep backups. A refusal check cannot know everything: for example, a volume used by
  another cluster node or listed in an application's own configuration.
- arm64 is built, not run.
- Multipath, LVM cache, VDO, btrfs multi-device and ZFS are not modelled specially.

## Development

```
make check                                         # test, vet, golangci-lint v2.15.0
LVM_EXPLORER_RECORD=/tmp/fixture go test -run Record ./internal/collect   # capture, read-only
```

`test/vm/` holds the scripts that build test storage, and `internal/manage/vm_test.go` runs
every change against it. Both refuse to run anywhere but in the throwaway VM `lvmx-vm`:

```
go test -c -o manage.test ./internal/manage             # copy it and test/vm to the VM
sh test/vm/lab.sh up && LVM_EXPLORER_VM=1 ./manage.test -test.run VM -test.v
```

 See [ARCHITECTURE.md](ARCHITECTURE.md) for the layout and
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for licences.

## License

[MIT](LICENSE). Compiled-in libraries keep their own licenses, listed in
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
