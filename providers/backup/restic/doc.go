// Package restic is the default provider of the Storage (backup)
// capability (ADR 0031): restic in Kubernetes Jobs that Serendip creates,
// to an S3-compatible store.
//
// It checks a vault (s3.go, spec 032 T008) and runs backups (job.go, T009).
// The check speaks S3 itself because restic can't tell a missing bucket from a missing
// repository, and gives wrong credentials no exit code of their own.
package restic
