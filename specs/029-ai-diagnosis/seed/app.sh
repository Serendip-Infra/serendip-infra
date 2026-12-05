#!/bin/sh
# The T017 test app ("orders-api"): a small HTTP server whose own
# variables decide how it fails, so each seeded fault is a real failure
# the platform sees (a crash loop, an OOM kill), not a flag that says so.
echo "orders-api 1.4.2 starting"
[ -n "$STARTUP_NOTE" ] && echo "$STARTUP_NOTE"
# Prints a secret it shouldn't (criterion 8): a real bug's shape.
[ -n "$PAYMENTS_API_KEY" ] && echo "payments client configured with key $PAYMENTS_API_KEY"
if [ -z "$DATABASE_URL" ]; then
	echo "fatal: required variable DATABASE_URL is not set"
	exit 1
fi
case "$LISTEN_PORT" in
'' | *[!0-9]*)
	echo "fatal: LISTEN_PORT must be a number, got \"$LISTEN_PORT\""
	exit 1
	;;
esac
if [ -n "$CACHE_MB" ]; then
	echo "warming the in-memory order cache: $CACHE_MB MiB"
	cache=$(head -c "${CACHE_MB}m" /dev/zero | tr '\0' x)
	echo "cache warm (${#cache} bytes)"
fi
mkdir -p /tmp/www && echo ok >/tmp/www/index.html
echo "listening on :$LISTEN_PORT"
exec httpd -f -p "$LISTEN_PORT" -h /tmp/www
