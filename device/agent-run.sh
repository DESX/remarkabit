#!/bin/sh
# Starts the link agent, and tries a new one sent over the link (rmctl update-agent).
# Installed over USB as /home/root/remarkabit/agent-run.sh; ExecStart of
# remarkabit-link.service. It is never updated over the link: whatever a new agent
# does, this script and the old agent are still there. Plain POSIX sh (BusyBox ash).
#
# The files in DIR are the whole state, and each step is one rename:
#   rmlink-agent         the agent in use; replaced only by one that has proved itself
#   rmlink-agent.next    a checked new agent, waiting for its trial (written by the agent)
#   rmlink-agent.trying  the new agent, on trial now
#   rmlink-agent.ok      made by the agent on trial once the PC has answered it
#   rmlink-agent.old     the agent before the last update
#   update-result        one line on the last update, for rmctl
#
# A trial gets one chance. The new agent is kept if it reaches the PC in time; if
# it stops, hangs or never gets through, it is killed and the old one starts. If
# the power goes (or this script dies) during the trial, .trying is still there at
# the next start: that means failed, so the old agent runs.
#
# This script stays as the agent's parent and starts it again when it ends. An agent
# that ends by itself soon after its start, SHORT_RUNS times in a row, is replaced by
# rmlink-agent.old: it may have passed its trial and still be broken. Handing over to
# a new agent does not count, nor does a stop from outside (systemctl, a power cut),
# which ends this script too. The count is only in memory, so it cannot be stale.

DIR=${RMLINK_DIR:-/home/root/remarkabit}
TRIAL_SECONDS=${RMLINK_TRIAL_SECONDS:-300} # to reach the PC; counted while the tablet is awake
MIN_SECONDS=${RMLINK_MIN_SECONDS:-120}     # and it must have run this long: past the link's first keepalive (25 s) and read timeout (75 s)
SHORT_SECONDS=${RMLINK_SHORT_SECONDS:-600} # a run that ends by itself before this is a short one
SHORT_RUNS=3                               # so many in a row: back to .old
RESTART_SECONDS=${RMLINK_RESTART_SECONDS:-5}
CUR=$DIR/rmlink-agent
NEXT=$CUR.next
TRYING=$CUR.trying
OK=$CUR.ok
OLD=$CUR.old

# RMLINK_LAUNCHER tells the agent that updates can work here.
export RMLINK_LAUNCHER=1 RMLINK_DIR="$DIR" RMLINK_TRIAL_SECONDS="$TRIAL_SECONDS"
unset RMLINK_TRIAL

result() {
	echo "agent-run: $*"
	{ printf '%s\n' "$*" >"$DIR/update-result"; } 2>/dev/null
}

uptime_s() { read -r up _ </proc/uptime && echo "${up%%.*}"; } # the wall clock may jump

# Put the agent on trial in place of the old one, which stays as .old.
keep() {
	if [ -e "$CUR" ]; then
		rm -f "$OLD.tmp"
		ln "$CUR" "$OLD.tmp" && mv -f "$OLD.tmp" "$OLD" || return 1
	fi
	mv -f "$TRYING" "$CUR"
}

# Try the new agent: true if it was kept (and has ended since), false if the old one is to run.
try() {
	result "trying the new agent"
	RMLINK_TRIAL=1 "$TRYING" "$@" &
	pid=$!
	n=0
	while :; do
		sleep 1
		n=$((n + 1))
		if ! kill -0 "$pid" 2>/dev/null; then
			wait "$pid"
			why="it stopped by itself after $n s (exit code $?)"
			break
		fi
		if [ -e "$OK" ] && [ "$n" -ge "$MIN_SECONDS" ]; then
			if keep; then
				short=0 # what the old agent did says nothing about this one
				rm -f "$OK"
				result "updated"
				sync
				wait "$pid"
				code=$?
				return 0
			fi
			why="it could not be put in place"
			break
		fi
		if [ "$n" -ge "$TRIAL_SECONDS" ]; then
			why="it did not reach the PC within $TRIAL_SECONDS s"
			break
		fi
	done
	kill -9 "$pid" 2>/dev/null
	wait "$pid" 2>/dev/null
	result "failed, back to the old agent: $why" # before .trying goes, see "updated" below
	rm -f "$TRYING" "$OK"
	sync
	return 1
}

# One run of an agent, a trial first if there is a new one. Sets code, its exit code.
run() {
	rm -f "$DIR"/.incoming-agent-* "$OK" "$OLD.tmp" # what a power cut may have left
	if [ -e "$TRYING" ]; then
		rm -f "$TRYING" "$NEXT"
		sync
		result "failed, back to the old agent: the tablet or its link service restarted during the trial"
	elif [ -e "$NEXT" ]; then
		# On disk as .trying before it runs, so that a power cut from here on counts as failed.
		if [ ! -e "$OK" ] && mv -f "$NEXT" "$TRYING" && sync; then
			try "$@" && return
		else
			rm -f "$NEXT"
			result "failed, still the old agent: the trial could not be recorded on disk"
		fi
	elif [ "$(cat "$DIR/update-result" 2>/dev/null)" = "trying the new agent" ]; then
		result "updated" # cut just after the new agent was put in place
	fi

	if [ -s "$CUR" ] && [ -x "$CUR" ]; then "$CUR" "$@"; else "$OLD" "$@"; fi
	code=$?
}

short=0
while :; do
	began=$(uptime_s)
	run "$@"
	ran=$(($(uptime_s) - began))
	if [ -e "$NEXT" ]; then
		: # it handed over
	elif [ "$ran" -ge "$SHORT_SECONDS" ]; then
		short=0
	else
		short=$((short + 1))
		echo "agent-run: the agent ended after $ran s (exit code $code), short run $short"
		if [ "$short" -ge "$SHORT_RUNS" ] && [ -s "$OLD" ] && [ -x "$OLD" ] && mv -f "$OLD" "$CUR"; then
			short=0
			result "failed, back to the old agent: the new one ended $SHORT_RUNS times in a row within $SHORT_SECONDS s (last exit code $code)"
			sync
		fi
	fi
	sleep "$RESTART_SECONDS"
done
