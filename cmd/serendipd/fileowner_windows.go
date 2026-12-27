package main

import "github.com/serendip-infra/serendip-infra/providers/kubernetes"

// ownerOfPath is nil: a file there has the rights of its folder.
func ownerOfPath(string) *kubernetes.FileOwner { return nil }
