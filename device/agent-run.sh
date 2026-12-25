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

DIR=${RMLINK_DIR:-/home/root/remarkabit}
TRIAL_SECONDS=${RMLINK_TRIAL_SECONDS:-300} # to reach the PC; counted while the tablet is awake
MIN_SECONDS=${RMLINK_MIN_SECONDS:-20}      # and it must have run at least this long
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

# Put the agent on trial in place of the old one, which stays as .old.
keep() {
	if [ -e "$CUR" ]; then
		rm -f "$OLD.tmp"
		ln "$CUR" "$OLD.tmp" && mv -f "$OLD.tmp" "$OLD" || return 1
	fi
	mv -f "$TRYING" "$CUR" || return 1
	sync
}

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
				rm -f "$OK"
				result "updated"
				wait "$pid"
				exit $? # the service starts again, with the new agent in place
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
}

rm -f "$DIR"/.incoming-agent-* "$OK" "$OLD.tmp" # what a power cut may have left
if [ -e "$TRYING" ]; then
	rm -f "$TRYING" "$NEXT"
	sync
	result "failed, back to the old agent: the tablet or its link service restarted during the trial"
elif [ -e "$NEXT" ]; then
	# On disk as .trying before it runs, so that a power cut from here on counts as failed.
	if [ ! -e "$OK" ] && mv -f "$NEXT" "$TRYING" && sync; then
		try "$@"
	else
		rm -f "$NEXT"
		result "failed, still the old agent: the trial could not be recorded on disk"
	fi
elif [ "$(cat "$DIR/update-result" 2>/dev/null)" = "trying the new agent" ]; then
	result "updated" # cut just after the new agent was put in place
fi

[ -s "$CUR" ] && [ -x "$CUR" ] || CUR=$OLD
exec "$CUR" "$@"
