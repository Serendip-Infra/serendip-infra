# The app of t014-live.py.
FROM busybox:1.37
COPY t014-writer.sh /run.sh
ENTRYPOINT ["/bin/sh", "/run.sh"]
