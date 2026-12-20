// Command t016-prepare runs the agent's prepareReplicatedStorage operation
// on this machine, as root, the way the resident agent does, and prints
// what it changed and what the agent's report then says (spec 032 T016).
// With "verify" it only runs the operation's check.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/agent/ops"
	"github.com/serendip-infra/serendip-infra/agent/run"
)

func main() {
	ctx := context.Background()
	report := func() string { return run.Machine{}.Report(ctx).ReplicatedStorage }
	op := ops.Ops(ops.NewHost())["prepareReplicatedStorage"]
	do := op.Run
	if len(os.Args) > 1 && os.Args[1] == "verify" {
		do = op.Verify
	}
	fmt.Println("report before:", report())
	s := run.NewSession("", func(m string) { fmt.Println("progress:", m) })
	out, err := do(ctx, client.Operation{}, s)
	fmt.Printf("result: %v\nerror: %v\nreport after: %s\n", out.Result, err, report())
	if err != nil {
		os.Exit(1)
	}
}
