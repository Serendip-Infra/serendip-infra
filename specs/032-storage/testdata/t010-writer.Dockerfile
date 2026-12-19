# The app of t010-live.py: it writes a little, then sleeps.
FROM busybox:1.37
CMD ["sh", "-c", "date >> /data/started; trap 'exit 0' TERM; while true; do sleep 1; done"]
