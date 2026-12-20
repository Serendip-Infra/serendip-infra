# The app of t015-live.py: the trial's writer.py, copied beside this file first
# (profiles/small-3/bench/longhorn/), as a user that isn't root, with a port Serendip can check.
FROM python:3.13-alpine
COPY writer.py t015-writer.sh /app/
USER 10001:10001
ENTRYPOINT ["/bin/sh", "/app/t015-writer.sh"]
