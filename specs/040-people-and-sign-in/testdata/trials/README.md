# Trials of ThunderID 1.0.4 (T001)

Run them again on a new ThunderID version before moving to it. They need Docker and Python, and use a throwaway container only.

```
docker run -d --name t040-old --memory 512m -p 127.0.0.1:18090:8090 -e ADMIN_USERNAME=admin -e 'ADMIN_PASSWORD=Trial#Admin040' \
  --entrypoint bash ghcr.io/thunder-id/thunderid:1.0.4 -c '[ -f /tmp/done ] || { ./setup.sh && touch /tmp/done; }; exec ./start.sh'
python links.py; python stamp.py; python link_restart.py make; python link_restart.py   # then restart the container and run the last again
python by_email.py; python signout.py; python groups_removal.py                                            # the last one removes the person
```

`tunnel.py` and `tunnel_console.mjs` open ThunderID's console through a local proxy, with `public_url` set to an address that doesn't exist.
