#!/bin/sh
# Build a storage stack on loop devices inside the test VM: RAID1 with LUKS, a
# degraded RAID5 under LVM with a thin pool and snapshots, and partitions.
# Usage: lab.sh [up|down]
set -eu
. "$(dirname "$0")/guard.sh"

lab=/var/lab
mnt=/mnt/lab

down() {
	for m in $(findmnt -rn -o TARGET | grep "^$mnt" | sort -r); do umount "$m"; done
	for s in $(awk '/^\/dev\/(dm-|loop)/ {print $1}' /proc/swaps); do swapoff "$s"; done
	for vg in system data; do
		if vgs "$vg" >/dev/null 2>&1; then vgremove -y -q -ff "$vg"; fi
	done
	if [ -e /dev/mapper/secure ]; then cryptsetup close secure; fi
	for md in /dev/md0 /dev/md1; do
		if [ -b "$md" ]; then mdadm --stop "$md"; fi
	done
	for f in "$lab"/*.img; do
		[ -e "$f" ] || continue
		for l in $(losetup -n -O NAME -j "$f"); do losetup -d "$l"; done
		: >"$f"
	done
}

# disk NAME SIZE attaches a sparse file as a loop device and prints its path.
disk() {
	truncate -s "$2" "$lab/$1.img"
	losetup --find --show --partscan "$lab/$1.img"
}

up() {
	mkdir -p "$lab" "$mnt"
	modprobe -a raid1 raid456 dm_thin_pool dm_snapshot dm_crypt

	d0=$(disk d0 40G)
	sfdisk -q "$d0" <<-EOF
		label: gpt
		size=512M, type=U
		size=1G, type=L
		size=24G, type=V
	EOF
	udevadm settle
	mkfs.vfat -n EFI "${d0}p1" >/dev/null
	mkfs.ext4 -q -N 20000 -L boot "${d0}p2"
	pvcreate -q -y "${d0}p3"
	vgcreate -q system "${d0}p3"
	lvcreate -q -y -L 12G -n root system
	lvcreate -q -y -L 2G -n swap system
	lvcreate -q -y -L 4G -n logs system
	mkfs.ext4 -q -N 20000 /dev/system/root
	mkfs.xfs -q /dev/system/logs
	mkswap -q /dev/system/swap
	swapon /dev/system/swap

	m1=$(disk m1 8G)
	m2=$(disk m2 8G)
	mdadm --create /dev/md0 --run --quiet --assume-clean --level=1 --raid-devices=2 "$m1" "$m2"
	dd if=/dev/urandom of="$lab/key" bs=64 count=1 status=none
	cryptsetup luksFormat --batch-mode --pbkdf pbkdf2 --pbkdf-force-iterations 1000 /dev/md0 "$lab/key"
	cryptsetup open --key-file "$lab/key" /dev/md0 secure
	mkfs.ext4 -q -N 20000 -L secure /dev/mapper/secure

	r1=$(disk r1 10G)
	r2=$(disk r2 10G)
	r3=$(disk r3 10G)
	mdadm --create /dev/md1 --run --quiet --assume-clean --level=5 --raid-devices=3 "$r1" "$r2" "$r3"
	pvcreate -q -y /dev/md1
	vgcreate -q data /dev/md1
	lvcreate -q -y -L 8G -n media data
	lvcreate -q -y -L 3G -n db data
	lvcreate -q -y --type thin-pool -L 2G -n pool data
	lvcreate -q -y --type thin -V 6G --thinpool pool -n vm1 data
	lvcreate -q -y --type thin -V 6G --thinpool pool -n vm2 data
	lvcreate -q -y -L 1G -n spare data
	mkfs.xfs -q /dev/data/media
	mkfs.ext4 -q -N 20000 /dev/data/db
	mkfs.ext4 -q -N 20000 /dev/data/vm1

	spare=$(disk empty 6G)
	old=$(disk old 4G)
	mkfs.ext4 -q -N 2000 -L old-backup "$old"
	: "$spare"

	for pair in system/root:root system/logs:logs data/media:media data/db:db data/vm1:vm1; do
		dir=$mnt/${pair#*:}
		mkdir -p "$dir"
		mount "/dev/${pair%:*}" "$dir"
	done
	mkdir -p "$mnt/boot" "$mnt/secure"
	mount "${d0}p2" "$mnt/boot"
	mount /dev/mapper/secure "$mnt/secure"

	fallocate -l 7500M "$mnt/media/archive.bin"                                   # ~94% full
	fallocate -l 5G "$mnt/root/image.bin"                                         # ~45%
	fallocate -l 2G "$mnt/secure/vault.bin"                                       # ~30%
	dd if=/dev/urandom of="$mnt/vm1/disk.raw" bs=1M count=1500 status=none        # pool ~80%
	lvcreate -q -y -s -n vm1-before-upgrade data/vm1                              # thin snapshot
	lvcreate -q -y -s -L 256M -n db-snap data/db                                  # COW snapshot
	dd if=/dev/urandom of="$mnt/db/dump.sql" bs=1M count=215 status=none conv=fsync # ~85%
	sync

	mdadm /dev/md1 --quiet --fail "$r3"
	udevadm settle
}

case ${1:-up} in
up) down && up ;;
down) down ;;
*)
	echo "usage: lab.sh [up|down]" >&2
	exit 2
	;;
esac
