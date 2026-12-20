FROM nginx:1.27-alpine
STOPSIGNAL SIGTERM
COPY t009-writer.sh /run.sh
ENTRYPOINT ["/bin/sh","/run.sh"]
