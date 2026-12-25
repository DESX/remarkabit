#!/usr/bin/env bash
# Off-device tests for the boot breaker (device/remarkabit-boot.sh). Runs the
# script under BusyBox sh (the tablet's shell is BusyBox ash), else dash, with
# every path overridden: fake update.conf, xovi/start, systemctl, sleep, state.
#   device/test-boot.sh            # or: RB_SHELL="dash" device/test-boot.sh
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
script=$here/remarkabit-boot.sh
if [[ -z ${RB_SHELL:-} ]]; then
  if command -v busybox >/dev/null; then RB_SHELL="busybox sh"; else RB_SHELL=dash; fi
fi
fails=0; passes=0
pass() { echo "PASS $*"; passes=$((passes + 1)); }
fail() { echo "FAIL $*"; fails=$((fails + 1)); }
check() { local what=$1; shift; if "$@"; then pass "$what"; else fail "$what"; fi; }

# A fresh fake tablet in $T. Fake state lives in $T/sys:
#   xochitl.state, xochitl.id      what systemctl show reports for xochitl
#   fail.state                     remarkable-fail's ActiveState
#   on_sleep_<n>                   sh snippet run by the n-th sleep (n counts from 1)
setup() {
  T=$(mktemp -d); mkdir -p "$T/sys" "$T/xovi" "$T/dropin" "$T/conf"
  echo "REMARKABLE_RELEASE_VERSION=3.29.1.0" > "$T/update.conf"
  echo "11111111-2222" > "$T/boot_id"
  echo active > "$T/sys/xochitl.state"; echo stock-1 > "$T/sys/xochitl.id"; echo inactive > "$T/sys/fail.state"
  cat > "$T/xovi/start" <<EOF
#!/bin/sh
echo xovi-start >> "$T/calls"
: > "$T/dropin/00-xovi.conf"
echo xovi-1 > "$T/sys/xochitl.id"
EOF
  chmod +x "$T/xovi/start"
  cat > "$T/systemctl" <<EOF
#!/bin/sh
# only: systemctl show -p PROP --value UNIT
[ "\$1" = show ] && [ "\$2" = -p ] && [ "\$4" = --value ] || { echo "unexpected systemctl \$*" >> "$T/calls"; exit 1; }
case "\$3:\$5" in
  InvocationID:xochitl.service) cat "$T/sys/xochitl.id" ;;
  ActiveState:xochitl.service) cat "$T/sys/xochitl.state" ;;
  ActiveState:remarkable-fail.service) cat "$T/sys/fail.state" ;;
  *) echo "unexpected systemctl \$*" >> "$T/calls"; exit 1 ;;
esac
EOF
  chmod +x "$T/systemctl"
  cat > "$T/sleep" <<EOF
#!/bin/sh
n=\$(( \$(cat "$T/sys/sleeps" 2>/dev/null || echo 0) + 1 )); echo \$n > "$T/sys/sleeps"
echo "sleep \$1" >> "$T/calls"
[ -f "$T/sys/on_sleep_\$n" ] && . "$T/sys/on_sleep_\$n"
exit 0
EOF
  chmod +x "$T/sleep"
  : > "$T/calls"
}
teardown() { chmod -R u+rwx "$T" 2>/dev/null; rm -rf "$T"; }

rb() {  # run boot.sh with the fake tablet; output in $T/out, exit code returned
  ( env RB_TESTED_OS=3.29.1.0 RB_STOCK_FILE="$T/conf/stock" RB_STATE_DIR="$T/state" \
    RB_UPDATE_CONF="$T/update.conf" RB_XOVI_START="$T/xovi/start" RB_XOVI_DROPIN="$T/dropin/00-xovi.conf" \
    RB_BOOT_ID_FILE="$T/boot_id" RB_SYSTEMCTL="$T/systemctl" RB_SLEEP="$T/sleep" \
    RB_HEALTHY_SECS=180 RB_TRIES=3 $RB_SHELL "$script" "$@" > "$T/out" 2>&1; exit $? ) 2>/dev/null
}
count() { cat "$T/state/boot-failures" 2>/dev/null || echo none; }
xovi_calls() { grep -c '^xovi-start$' "$T/calls"; }
# Power loss during the healthy watch: the sleep kills the shell running boot.sh.
power_cut_at_sleep() { echo 'kill -KILL $PPID' > "$T/sys/on_sleep_$1"; }
new_boot() { rm -f "$T/sys/sleeps" "$T/sys"/on_sleep_* "$T/dropin/00-xovi.conf"; echo stock-$RANDOM > "$T/sys/xochitl.id"; echo "boot-$RANDOM" > "$T/boot_id"; echo active > "$T/sys/xochitl.state"; }
unexpected() { ! grep -q unexpected "$T/calls"; }

echo "shell: $RB_SHELL"

# 1. Normal boot: xovi starts once, count 1 during the watch, 0 after the healthy period.
setup
echo "cp '$T/state/boot-failures' '$T/during'" > "$T/sys/on_sleep_2"
rb boot; rc=$?
check "normal boot exits 0" [ $rc -eq 0 ]
check "normal boot starts xovi once" [ "$(xovi_calls)" = 1 ]
check "count is 1 during the healthy watch" [ "$(cat "$T/during")" = 1 ]
check "count reset to 0 after the healthy period" [ "$(count)" = 0 ]
check "waited 5 s, then one 180 s healthy period" [ "$(grep sleep "$T/calls" | tr '\n' ' ')" = "sleep 5 sleep 180 " ]
check "pending mark removed" [ ! -e "$T/state/boot-pending" ]
check "log says healthy" grep -q "healthy, failed-boot count reset" "$T/out"
check "only expected systemctl calls" unexpected
rb status; check "status after a healthy boot: armed (exit 0)" [ $? -eq 0 ]
teardown

# 2. Two boots cut off during the watch (crash loop, remarkable-fail reboots) -> 3rd boot stock.
setup
for b in 1 2; do
  new_boot; power_cut_at_sleep 2; echo failed > "$T/sys/xochitl.state"
  rb boot
  check "failed boot $b: count $b after the power cut" [ "$(count)" = $b ]
  rb stop    # what systemd would run at the remarkable-fail reboot: xochitl failed
  check "failed boot $b: stop with xochitl failed keeps the count" [ "$(count)" = $b ]
done
new_boot; : > "$T/calls"
rb boot; rc=$?
check "3rd boot exits 0" [ $rc -eq 0 ]
check "3rd boot does not start xovi" [ "$(xovi_calls)" = 0 ]
check "3rd boot says why" grep -q "stock interface: 2 boots in a row" "$T/out"
check "3rd boot leaves the count at 2" [ "$(count)" = 2 ]
rb status; rc=$?; check "status when tripped: exit 1 with reason" [ $rc -eq 1 ] && grep -q "^stock: 2 boots" "$T/out"
rb arm; check "arm exits 0" [ $? -eq 0 ]
check "arm forgets the count" [ "$(count)" = none ]
new_boot; : > "$T/calls"; rb boot
check "after arm the next boot starts xovi" [ "$(xovi_calls)" = 1 ] && [ "$(count)" = 0 ]
teardown

# 3. One failed boot, then a healthy one: the count goes back to 0 (it counts boots in a row).
setup
new_boot; power_cut_at_sleep 2; rb boot
check "one failed boot: count 1" [ "$(count)" = 1 ]
new_boot; rb boot
check "then a healthy boot: count 0" [ "$(count)" = 0 ]
teardown

# 4. Off switch.
setup
rb stock; check "stock command exits 0" [ $? -eq 0 ] && [ -e "$T/conf/stock" ]
rb boot; rc=$?
check "off switch: boot exits 0" [ $rc -eq 0 ]
check "off switch: xovi not started" [ "$(xovi_calls)" = 0 ]
check "off switch: says so" grep -q "off switch" "$T/out"
check "off switch: count untouched" [ "$(count)" = none ]
rb status; check "off switch: status exit 1" [ $? -eq 1 ]
rm "$T/conf/stock"; mkdir "$T/conf/stock"; rb boot
check "off switch as a directory still holds" [ "$(xovi_calls)" = 0 ]
teardown

# 5. Wrong or unknown OS version.
for conf in "REMARKABLE_RELEASE_VERSION=3.30.0.1" "REMARKABLE_RELEASE_VERSION=3.29.1.01" "REMARKABLE_RELEASE_VERSION=3x29y1z0" "" missing; do
  setup
  if [[ $conf == missing ]]; then rm "$T/update.conf"; else printf '%s\n' "$conf" > "$T/update.conf"; fi
  rb boot; rc=$?
  check "OS '${conf:-empty}': exit 0, xovi not started, count untouched" [ $rc -eq 0 ] && [ "$(xovi_calls)" = 0 ] && [ "$(count)" = none ] && grep -q "not the tested" "$T/out"
  teardown
done

# 6. Garbage or unreadable count -> stock, never an error exit.
for g in "" "x" "1x" " 1" "-1" "01" "2" "7" "99999999999999999999" "0 0"; do
  setup; mkdir -p "$T/state"; printf '%s\n' "$g" > "$T/state/boot-failures"
  rb boot; rc=$?
  check "count '$g': exit 0, stock" [ $rc -eq 0 ] && [ "$(xovi_calls)" = 0 ]
  rb status; check "count '$g': status exit 1" [ $? -eq 1 ]
  teardown
done
setup; mkdir -p "$T/state/boot-failures"; rb boot; rc=$?
check "count is a directory: exit 0, stock" [ $rc -eq 0 ] && [ "$(xovi_calls)" = 0 ] && grep -q unreadable "$T/out"
rb arm; check "arm clears a directory count" [ "$(count)" = none ] && [ ! -e "$T/state/boot-failures" ]
teardown
setup; mkdir -p "$T/state"; ln -s "$T/nowhere" "$T/state/boot-failures"; rb boot
check "count is a dangling link: stock" [ "$(xovi_calls)" = 0 ]
teardown
if [[ $(id -u) != 0 ]]; then
  setup; mkdir -p "$T/state"; echo 0 > "$T/state/boot-failures"; chmod 000 "$T/state/boot-failures"; rb boot; rc=$?
  check "count unreadable (mode 000): exit 0, stock" [ $rc -eq 0 ] && [ "$(xovi_calls)" = 0 ]
  teardown
  setup; mkdir -p "$T/state"; chmod 555 "$T/state"; rb boot; rc=$?
  check "state dir not writable: exit 0, xovi not started" [ $rc -eq 0 ] && [ "$(xovi_calls)" = 0 ] && grep -q "cannot record" "$T/out"
  teardown
fi
setup; : > "$T/state"; rb boot; rc=$?   # STATE_DIR is a file: cannot mkdir
check "state dir is a file: exit 0, xovi not started" [ $rc -eq 0 ] && [ "$(xovi_calls)" = 0 ]
teardown

# 7. Missing or non-executable xovi/start.
setup; rm "$T/xovi/start"; rb boot; rc=$?
check "xovi/start missing: exit 0, stock, says so" [ $rc -eq 0 ] && grep -q "missing or not executable" "$T/out" && [ "$(count)" = none ]
teardown
setup; chmod -x "$T/xovi/start"; rb boot; rc=$?
check "xovi/start not executable: exit 0, not run" [ $rc -eq 0 ] && [ "$(xovi_calls)" = 0 ]
teardown
setup; printf '#!/bin/sh\necho xovi-start >> "%s/calls"; exit 3\n' "$T" > "$T/xovi/start"; rb boot; rc=$?
check "xovi/start fails: exit 0, logged, boot counts as failed (no xovi drop-in)" [ $rc -eq 0 ] && grep -q "exited with 3" "$T/out" && [ "$(count)" = 1 ]
teardown

# 8. No healthy reset unless xochitl is active, unchanged and with xovi.
setup; echo 'echo failed > "'"$T"'/sys/xochitl.state"' > "$T/sys/on_sleep_1"; rb boot
check "xochitl not active: no reset, count stays 1" [ "$(count)" = 1 ] && [ "$(grep -c 'sleep 180' "$T/calls")" = 3 ]
check "xochitl not active: logs that the boot counts as failed" grep -q "counts as failed (1 of 2)" "$T/out"
check "gave up: pending mark removed (a later stop cannot undo the count)" [ ! -e "$T/state/boot-pending" ]
rb stop; check "stop after giving up keeps the count" [ "$(count)" = 1 ]
teardown
setup; for i in 2 3 4; do echo "echo restarted-$i > '$T/sys/xochitl.id'" > "$T/sys/on_sleep_$i"; done; rb boot
check "xochitl restarts during every period: no reset" [ "$(count)" = 1 ]
teardown
setup; echo "echo restarted > '$T/sys/xochitl.id'" > "$T/sys/on_sleep_2"; rb boot
check "one restart, then 180 s steady: reset on the 2nd period" [ "$(count)" = 0 ] && [ "$(grep -c 'sleep 180' "$T/calls")" = 2 ]
teardown
setup; echo "rm -f '$T/dropin/00-xovi.conf'" > "$T/sys/on_sleep_2"; rb boot
check "xovi drop-in gone: no reset" [ "$(count)" = 1 ]
teardown
setup; echo "rm -f '$T/sys/xochitl.id'" > "$T/sys/on_sleep_2"; rb boot
check "no InvocationID: no reset" [ "$(count)" = 1 ]
teardown

# 9. Shutdown during the watch.
setup; new_boot; power_cut_at_sleep 2; rb boot       # boot.sh is "still watching" (mark present)
check "mark present while watching" [ -f "$T/state/boot-pending" ]
rb stop
check "clean shutdown (xochitl active, remarkable-fail inactive): count back to 0" [ "$(count)" = 0 ] && grep -q "does not count" "$T/out"
check "stop removes the mark" [ ! -e "$T/state/boot-pending" ]
teardown
setup; new_boot; power_cut_at_sleep 2; rb boot; echo activating > "$T/sys/fail.state"; rb stop
check "shutdown with remarkable-fail running keeps the count" [ "$(count)" = 1 ]
teardown
setup; new_boot; power_cut_at_sleep 2; rb boot; echo deactivating > "$T/sys/xochitl.state"; rb stop
check "shutdown with xochitl not plainly active keeps the count" [ "$(count)" = 1 ]
teardown
setup; new_boot; power_cut_at_sleep 2; rb boot; echo other-boot > "$T/boot_id"; rb stop
check "a mark from an earlier boot never undoes a count" [ "$(count)" = 1 ]
teardown
setup; new_boot; power_cut_at_sleep 2; rb boot; rm "$T/boot_id"; rb stop
check "no boot id: count kept" [ "$(count)" = 1 ]
teardown
setup; rb stop; rc=$?
check "stop with no state at all: exit 0, nothing written" [ $rc -eq 0 ] && [ "$(count)" = none ]
teardown

# 10. Clean reboots before the healthy period do not trip it (two crashes do: case 2).
setup
for b in 1 2 3; do new_boot; power_cut_at_sleep 2; rb boot; rb stop; done
check "three clean reboots within 3 min: still armed" [ "$(count)" = 0 ] && [ "$(xovi_calls)" = 3 ]
teardown

# 11. Unknown command.
setup; rb bogus; check "unknown command exits 2" [ $? -eq 2 ]; teardown

echo "boot breaker: $passes passed, $fails failed ($RB_SHELL)"
[[ $fails -eq 0 ]]
