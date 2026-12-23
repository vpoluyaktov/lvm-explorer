# lvm-explorer

**A disk on your server is filling up, and you want to see which layer is out of space.**

lvm-explorer is a terminal storage and LVM explorer for headless Linux servers. It shows
the whole stack in one tree (disks, partitions, RAID, LUKS, LVM, filesystems, mounts),
with size and usage bars at every layer. A hobby project.

```
 DEMO: READ-WRITE  1 critical, 2 warnings
╔══════════════════════════  Storage  ═══════════════════════════╗┌───────────────  Details  ────────────────┐
║ sdb disk                                  40.0G ██████░░░░  63▲║│ md1                                     ▲│
║ ├─sdb1 vfat                                512M               ▓║│ RAID array                              ▓│
║ ├─sdb2 ext4 /srv/recovery                  1.0G █░░░░░░░░░   0▓║│  Path: /dev/md1                         ▓│
║ └─sdb3 PV                                 24.0G ████████░░  75▓║│  Size: 20.0G                            ▓│
║   └─system VG                             24.0G ████████░░  75▓║│ RAID degraded, 2 of 3 members in sync,  ▓│
║     ├─logs xfs /var/log/app                4.0G █░░░░░░░░░   2▓║│ failed: sdg                             ▓│
║     ├─root ext4 /srv/apps                 12.0G ████░░░░░░  44▓║│                                         ▓│
║     └─swap swap                            2.0G █░░░░░░░░░   0░║│  Allocated to volumes: 14.3G of 20.0G   ▓│
║ sdc disk                                   8.0G               ░║│  ███████████████████████░░░░░░░░░ 71%   ▓│
║ └─md0 raid1                                8.0G               ░║│                                         ░│
║   └─secure LUKS ext4 /srv/secure           8.0G ███░░░░░░░  26░║│ RAID                                    ░│
║ sdd disk                                   8.0G               ░║│  Level: raid5                           ░│
║ └─^ md0                                                       ░║│  State: active                          ░│
║ sde disk                                  10.0G               ░║│  Members in sync: 2 of 3 [UU_]          ░│
║!└─md1 raid5 PV                            20.0G ███████░░░  71░║│  Working: sdf sde                       ░│
║   └─data VG                               20.0G ███████░░░  71▼║│  Failed: sdg                            ▼│
╚════════════════════════════════════════════════════════════════╝└──────────────────────────────────────────┘
┌──────────────────────────────────────────────  Warnings (8)  ──────────────────────────────────────────────┐
│ CRITICAL md1: RAID degraded, 2 of 3 members in sync, failed: sdg                                          ▲│
│ WARNING  db-snap: snapshot 84% full; it is lost when it fills                                             ▓│
│ WARNING  media: filesystem 94% full (/srv/media)                                                          ▓│
│ note     data: 5.7G not allocated to any volume                                                           ▓│
└────────────────────────────────────────────────────────────────────────────────────────────────────────────┘
1Help    2        3        4        5Scan    6        7        8        9Menu    10Quit   11       12
```

<sub>`lvm-explorer --demo`. In a terminal the bars are coloured.</sub>

## What it shows

- One tree from disk to mount point. A RAID array or volume group that spans several
  disks appears in full under the first; the others show `^ name`, and Enter goes there.
- A usage bar on every layer that has one. Green, yellow and red mean space that can run
  out (filesystem, thin pool, snapshot, swap). Cyan means allocated or partitioned.
- A details pane with space maps of disks and volume groups.
- Warnings, each leading to its device: degraded or inactive RAID; filesystem, thin pool
  (data or metadata) or snapshot at 80% (critical at 95%); missing physical volumes;
  unallocated and unpartitioned space, empty disks, unmounted filesystems.

## Build

Go 1.26.6 or newer (older Go downloads it automatically):

```
make build                # bin/lvm-explorer-<arch>, static, no cgo
make build GOARCH=arm64
```

## Use

```
lvm-explorer          # read-only, as any user
sudo lvm-explorer     # root: everything is visible
lvm-explorer --demo   # made-up data; nothing is read from this machine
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
| F5 | Reload, including drive health |
| F9 | Menu |
| F10, Ctrl+C | Quit |

The screen refreshes every 5 seconds.

## Without sudo

Disks, partitions, RAID, LUKS, mounts, filesystem usage and the names of active volumes
are visible. Volume group and physical volume free space, thin pool and snapshot usage,
inactive volumes and drive health need root; the screen says so where they are missing.

## Requirements

- `lsblk` and `findmnt` (util-linux 2.37 or newer).
- `vgs`, `lvs`, `pvs` for LVM details, as root.
- `smartctl` (smartmontools 7 or newer) for drive health, as root; optional.

## Limits

- Run on Ubuntu 24.04 in a virtual machine with RAID, LUKS and LVM on loop devices, not on
  physical hardware. SMART output in the tests is made up, because virtual disks have none.
- arm64 is built, not run.
- Multipath, LVM cache, VDO, btrfs multi-device and ZFS are not modelled specially.

## Development

```
make check                                         # test, vet, golangci-lint v2.15.0
LVM_EXPLORER_RECORD=/tmp/fixture go test -run Record ./internal/collect   # capture, read-only
```

`test/vm/` holds the scripts that build test storage. They refuse to run anywhere but in
the throwaway VM. See [ARCHITECTURE.md](ARCHITECTURE.md) for the layout and
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for licences.
