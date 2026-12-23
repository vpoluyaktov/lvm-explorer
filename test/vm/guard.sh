# Sourced by every script that changes storage. It stops unless this is the
# throwaway test VM, so that nothing here can ever run on a real machine.
if [ "$(id -u)" != 0 ] || [ "$(hostname)" != lvmx-vm ] || ! systemd-detect-virt --quiet --vm; then
	echo "refusing: only for root inside the lvmx-vm test VM" >&2
	exit 1
fi
