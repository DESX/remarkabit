#!/bin/sh
# remarkabit boot breaker. Installed as /home/root/remarkabit/boot.sh and run by
# remarkabit-xovi.service at boot. Plain POSIX sh for BusyBox ash.
#
#   boot.sh boot     at boot: start xovi (AppLoad) unless held off, then watch for a healthy period
#   boot.sh stop     the unit's ExecStop: a clean shutdown during the watch does not count as failed
#   boot.sh status   exit 0 if xovi may be started now, 1 (with the reason) if the tablet stays stock
#   boot.sh stock    keep the stock interface from the next boot on (the off switch)
#   boot.sh arm      remove the off switch and forget failed boots
#
# Every boot that starts xovi counts as failed until xochitl has then run 3 minutes
# without restarting (with xovi loaded): that resets the count. After 2 failed boots
# in a row the tablet stays on the stock interface until re-armed. A clean shutdown
# or reboot during those 3 minutes (xochitl still running, remarkable-fail not
# involved) does not count.
#
# Fail safe: on any doubt (unreadable or odd state, untested OS, xovi missing,
# state not writable) xovi is not started. The stock xochitl.service is never
# touched here, so the stock interface is always what remains. "boot" and "stop"
# always exit 0. Paths can be overridden (RB_*) for the test harness, device/test-boot.sh.

TESTED_OS=${RB_TESTED_OS:-3.29.1.0}
STOCK_FILE=${RB_STOCK_FILE:-/home/root/.config/remarkabit/stock}
STATE_DIR=${RB_STATE_DIR:-/home/root/.local/state/remarkabit}
UPDATE_CONF=${RB_UPDATE_CONF:-/usr/share/remarkable/update.conf}
XOVI_START=${RB_XOVI_START:-/home/root/xovi/start}
XOVI_DROPIN=${RB_XOVI_DROPIN:-/etc/systemd/system/xochitl.service.d/00-xovi.conf}
BOOT_ID_FILE=${RB_BOOT_ID_FILE:-/proc/sys/kernel/random/boot_id}
SYSTEMCTL=${RB_SYSTEMCTL:-systemctl}
SLEEP=${RB_SLEEP:-sleep}
HEALTHY_SECS=${RB_HEALTHY_SECS:-180}
TRIES=${RB_TRIES:-5}
MAX_FAILED=2

COUNT_FILE=$STATE_DIR/boot-failures
MARK_FILE=$STATE_DIR/boot-pending

log() { echo "remarkabit-boot: $*"; }

# The number of failed boots in a row: prints 0 or 1 and returns 0 while armed
# (MAX_FAILED is 2: only exactly "0" or "1" are armed, so no odd number reaches $(( ))).
# Prints the reason and returns 1 when tripped or when the file is unreadable or odd.
read_count() {
	if [ ! -e "$COUNT_FILE" ] && [ ! -L "$COUNT_FILE" ]; then
		echo 0
		return 0
	fi
	if [ ! -f "$COUNT_FILE" ] || [ ! -r "$COUNT_FILE" ]; then
		echo "the failed-boot count $COUNT_FILE is unreadable"
		return 1
	fi
	c=$(cat "$COUNT_FILE" 2>/dev/null) || { echo "the failed-boot count $COUNT_FILE is unreadable"; return 1; }
	case $c in
	0 | 1)
		echo "$c"
		return 0
		;;
	2 | 3 | 4 | 5 | 6 | 7 | 8 | 9) echo "$c boots in a row did not reach a healthy period" ;;
	*) echo "the failed-boot count $COUNT_FILE holds something odd" ;;
	esac
	return 1
}

# Atomically replace the count with $1; returns non-zero unless it reads back.
write_count() {
	mkdir -p "$STATE_DIR" 2>/dev/null || return 1
	printf '%s\n' "$1" >"$COUNT_FILE.tmp" 2>/dev/null || { rm -f "$COUNT_FILE.tmp"; return 1; }
	mv -f "$COUNT_FILE.tmp" "$COUNT_FILE" 2>/dev/null || { rm -f "$COUNT_FILE.tmp"; return 1; }
	sync
	[ "$(cat "$COUNT_FILE" 2>/dev/null)" = "$1" ]
}

boot_id() { cat "$BOOT_ID_FILE" 2>/dev/null; }

# Why the tablet must stay stock: prints the reason and returns 0, or returns 1 if xovi may start.
why_stock() {
	if [ -e "$STOCK_FILE" ] || [ -L "$STOCK_FILE" ]; then
		echo "the off switch $STOCK_FILE is set"
		return 0
	fi
	if ! r=$(read_count); then
		echo "$r"
		return 0
	fi
	if ! grep -Fqx "REMARKABLE_RELEASE_VERSION=$TESTED_OS" "$UPDATE_CONF" 2>/dev/null; then
		echo "the OS is not the tested $TESTED_OS"
		return 0
	fi
	if [ ! -f "$XOVI_START" ] || [ ! -x "$XOVI_START" ]; then
		echo "$XOVI_START is missing or not executable"
		return 0
	fi
	return 1
}

show() { "$SYSTEMCTL" show -p "$1" --value "$2" 2>/dev/null; }

# Wait until xochitl has run HEALTHY_SECS without a restart, with xovi loaded.
watch_healthy() {
	n=0
	while [ "$n" -lt "$TRIES" ]; do
		n=$((n + 1))
		id=$(show InvocationID xochitl.service)
		$SLEEP "$HEALTHY_SECS"
		now_id=$(show InvocationID xochitl.service)
		state=$(show ActiveState xochitl.service)
		if [ -n "$id" ] && [ "$id" = "$now_id" ] && [ "$state" = active ] && [ -f "$XOVI_DROPIN" ]; then
			return 0
		fi
		log "xochitl not yet healthy (state '$state', restarted: $([ "$id" = "$now_id" ] && echo no || echo yes), xovi drop-in: $([ -f "$XOVI_DROPIN" ] && echo yes || echo no))"
	done
	return 1
}

do_boot() {
	if reason=$(why_stock); then
		log "staying on the stock interface: $reason"
		return 0
	fi
	n=$(read_count) || return 0
	next=$((n + 1))
	if ! write_count "$next"; then
		log "cannot record this boot in $COUNT_FILE; staying on the stock interface"
		return 0
	fi
	bid=$(boot_id)
	if [ -n "$bid" ]; then
		printf '%s\n' "$bid" >"$MARK_FILE" 2>/dev/null
	fi
	log "starting xovi (failed boots before this one: $n of $MAX_FAILED)"
	$SLEEP 5
	if command -v timeout >/dev/null 2>&1; then
		timeout 120 "$XOVI_START"
	else
		"$XOVI_START"
	fi
	rc=$?
	[ "$rc" -eq 0 ] || log "xovi/start exited with $rc"
	if watch_healthy; then
		if write_count 0; then
			log "xochitl ran $HEALTHY_SECS s with xovi: healthy, failed-boot count reset"
		else
			log "healthy, but could not reset $COUNT_FILE"
		fi
	else
		log "xochitl did not run $HEALTHY_SECS s with xovi; this boot counts as failed ($next of $MAX_FAILED)"
	fi
	rm -f "$MARK_FILE"
	return 0
}

# ExecStop: runs at shutdown while the watch is still going (and after any exit).
# Only a clean stop undoes this boot's count: the mark is from this boot, xochitl
# is still running and remarkable-fail is not. Anything else leaves the count.
do_stop() {
	[ -f "$MARK_FILE" ] || return 0
	bid=$(boot_id)
	mark=$(cat "$MARK_FILE" 2>/dev/null)
	rm -f "$MARK_FILE"
	[ -n "$bid" ] && [ "$mark" = "$bid" ] || return 0
	x=$(show ActiveState xochitl.service)
	f=$(show ActiveState remarkable-fail.service)
	if [ "$x" != active ] || [ "$f" != inactive ]; then
		log "stopped while xochitl is '$x' and remarkable-fail '$f': this boot counts as failed"
		return 0
	fi
	n=$(read_count) || return 0
	if [ "$n" -ge 1 ]; then
		write_count $((n - 1)) && log "clean shutdown before the healthy period: this boot does not count"
	fi
	return 0
}

case ${1:-} in
boot) do_boot; exit 0 ;;
stop) do_stop; exit 0 ;;
status)
	if reason=$(why_stock); then
		echo "stock: $reason"
		exit 1
	fi
	echo "armed: xovi may start ($(read_count) failed boots of $MAX_FAILED)"
	exit 0
	;;
stock)
	mkdir -p "$(dirname "$STOCK_FILE")" && : >"$STOCK_FILE" || exit 1
	echo "off switch set ($STOCK_FILE): the tablet boots stock until 'boot.sh arm'; run xovi/stock to go stock now"
	exit 0
	;;
arm)
	rm -f "$STOCK_FILE" "$MARK_FILE" "$COUNT_FILE.tmp" || exit 1
	rm -rf "$COUNT_FILE" || exit 1
	sync
	echo "armed: xovi starts at the next boot (or now with: make restart)"
	exit 0
	;;
*)
	echo "usage: boot.sh boot|stop|status|stock|arm" >&2
	exit 2
	;;
esac
