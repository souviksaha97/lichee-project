# Shared by /usr/sbin/wifi-watchdog and /usr/sbin/health-watchdog (sourced, POSIX sh).

# uptime_s: seconds since boot. Used for timing because the wall clock jumps from 1970 to
# the real date when NTP syncs, which would make "down for N minutes" look enormous.
uptime_s() { cut -d. -f1 /proc/uptime; }

# note "message": to the syslog, the console, and the web page's Activity list (via the lights
# program; if it isn't running, queued in a file it imports when it starts).
note() {
	logger -t "$WD_NAME" "$1"
	echo "$WD_NAME: $1"
	msg=$(printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g')
	if ! wget -q -T 3 -O /dev/null --header 'Content-Type: application/json' \
		--post-data "{\"msg\":\"$msg\"}" http://127.0.0.1/api/note 2>/dev/null; then
		now=$(date +%s)
		[ "$now" -gt 1700000000 ] && mkdir -p /var/lib/presence-lights &&
			echo "{\"t\":$now,\"msg\":\"$msg\"}" >> /var/lib/presence-lights/notes.pending
	fi
}
