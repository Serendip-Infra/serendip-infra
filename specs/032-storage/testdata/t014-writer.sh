#!/bin/sh
# The app of t014-live.py. Makes about 50 MB in 211 files once, with a list
# of their checksums. At every start it checks them all and says whether
# they're whole, before it serves.
if [ ! -f /data/SUMS ]; then
  mkdir -p /data/files/small /data/files/private
  for i in $(seq 10); do head -c 5000000 /dev/urandom > /data/files/big$i; done
  for i in $(seq 200); do head -c 10000 /dev/urandom > /data/files/small/$i; done
  echo key > /data/files/private/key
  chown -R 999:998 /data/files/private && chmod 700 /data/files/private && chmod 400 /data/files/private/key
  (cd /data && find files -type f | sort | xargs sha256sum) > /data/SUMS.part && mv /data/SUMS.part /data/SUMS
fi
if (cd /data && sha256sum -c SUMS >/tmp/check 2>&1) && [ "$(grep -c ': OK$' /tmp/check)" = 211 ] \
  && [ "$(stat -c %u:%g:%a /data/files/private/key)" = 999:998:400 ]; then echo WHOLE; else echo PARTIAL; fi
trap 'exit 0' TERM
httpd -p 80 -h /tmp
while true; do sleep 1; done
