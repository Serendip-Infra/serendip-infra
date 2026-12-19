#!/bin/sh
# Makes about 1 GB of files once, with a list of their checksums. At every
# start it checks them all and says on /data's behalf whether they're whole,
# before it serves. Then it writes a line a second.
if [ ! -f /data/.made ] && [ ! -f /data/SUMS ]; then
  mkdir -p /data/files/small /data/files/private
  for i in $(seq 10); do head -c 100000000 /dev/urandom > /data/files/big$i; done
  for i in $(seq 2000); do head -c 10000 /dev/urandom > /data/files/small/$i; done
  echo key > /data/files/private/key
  chown -R 999:998 /data/files/private && chmod 700 /data/files/private && chmod 400 /data/files/private/key
  (cd /data && find files -type f | sort | xargs sha256sum) > /data/SUMS.part && mv /data/SUMS.part /data/SUMS
  touch /data/.made
fi
if (cd /data && [ -f .made ] && sha256sum -c SUMS >/tmp/check 2>&1) && [ "$(grep -c ': OK$' /tmp/check)" = 2011 ] \
  && [ "$(stat -c %u:%g:%a /data/files/private/key)" = 999:998:400 ]; then echo WHOLE; else echo PARTIAL; fi
trap 'exit 0' TERM
httpd -p 80 -h /tmp
while true; do date +%s >> /data/log; sleep 1; done
