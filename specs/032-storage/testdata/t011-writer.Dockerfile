# The app of t011-live.py.
FROM busybox:1.37
COPY t011-writer.sh /run.sh
ENTRYPOINT ["/bin/sh", "/run.sh"]
