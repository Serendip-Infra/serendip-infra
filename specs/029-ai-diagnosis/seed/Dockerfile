FROM busybox:1.37
COPY app.sh /app.sh
RUN chmod +x /app.sh
USER 65534
ENTRYPOINT ["/app.sh"]
