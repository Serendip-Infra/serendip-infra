// Package restic is the default provider of the Storage (backup)
// capability (ADR 0031): restic in Kubernetes Jobs that Serendip creates,
// to an S3-compatible store.
//
// So far it checks a vault (s3.go, spec 032 T008). The check speaks S3
// itself because restic can't tell a missing bucket from a missing
// repository, and gives wrong credentials no exit code of their own.
package restic
