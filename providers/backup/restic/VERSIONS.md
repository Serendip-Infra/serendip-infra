# Versions

| What | Version | Assumption |
|---|---|---|
| restic | 0.20.0 (`restic/restic:0.20.0`) | Run in a Job per backup (`job.go`, spec 032 T009): `--json` writes a `summary` line, exit 3 is an unreadable file, 10 no repository, 12 a wrong key. Compared in `specs/032-storage/testdata/t001-2-backup-tools.txt` |
| S3 API | Signature Version 4, path-style addresses, `ListObjectsV2` | Checked against Garage 2.6.0 (spec 032 T008) |
