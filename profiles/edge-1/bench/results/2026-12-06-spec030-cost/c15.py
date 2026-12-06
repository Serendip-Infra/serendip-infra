import sqlite3, datetime, sys
d = sqlite3.connect("file:/home/serendip/.serendip/serendipd.db?mode=ro", uri=True)
rows = d.execute("select hour,node_uid,covered_s,closed,capacity_cpu from cost_hour_node order by hour").fetchall()
h = max(r[0] for r in rows)
unit = 3600 if h < 1e7 else (1 if h < 1e11 else 0.001)
target = [r for r in rows if datetime.datetime.fromtimestamp(r[0] * unit, datetime.timezone.utc).strftime("%H") == "13"]
if not target or not target[0][3]:
    sys.exit(1)
for hour, uid, cov, closed, ccpu in rows:
    t = datetime.datetime.fromtimestamp(hour * unit, datetime.timezone.utc).strftime("%H:%MZ")
    hs = d.execute("select holder,cpu_req,cpu_rec from cost_hour where hour=? and node_uid=?", (hour, uid)).fetchall()
    dup = d.execute("select count(*) from (select holder,count(*) c from cost_hour where hour=? and node_uid=? group by holder having c>1)", (hour, uid)).fetchone()[0]
    s = sum(r[2] or 0 for r in hs)
    print(t, "closed" if closed else "open", "covered", cov, "(%.1f%%)" % (100 * cov / 3600), "| cpu capacity = sum of lines:", ccpu == s, "| dups", dup, "| holders", len(hs))
    if t == "13:00Z":
        for r in hs:
            print("   ", r[0][:12], "cpu_req", r[1])
