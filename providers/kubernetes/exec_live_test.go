package kubernetes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"
)

// 200 MB goes into a pod and comes back with the same checksum (spec 038
// T004), and a short input leaves no command waiting. Runs against a real
// cluster, and writes only to the pod's /tmp:
//
//	SERENDIP_EXEC_LIVE=<namespace>/<pod>/<container> SERENDIP_KUBECONFIG=... \
//	  go test ./providers/kubernetes -run ExecStream_Live -v
func TestExecStream_Live(t *testing.T) {
	target := strings.Split(os.Getenv("SERENDIP_EXEC_LIVE"), "/")
	if len(target) != 3 {
		t.Skip("SERENDIP_EXEC_LIVE isn't set")
	}
	cfg, err := LoadConfig(os.Getenv("SERENDIP_KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	sh := func(script string, stdio ExecIO) error {
		return c.ExecStream(ctx, target[0], target[1], target[2], []string{"sh", "-c", script}, stdio)
	}

	// Commands that close a stream early once made the input end early, and
	// still reported success.
	for _, script := range []string{"head -c %d >/tmp/exec-live", "exec 2>/dev/null; head -c %d >/tmp/exec-live; true", "exec >/dev/null 2>&1; head -c %d >/tmp/exec-live"} {
		for _, n := range []int{5, 100 << 10, 20 << 20} {
			for range 8 {
				if err := sh(fmt.Sprintf(script, n), ExecIO{Stdin: strings.NewReader(strings.Repeat("x", n)), StdinBytes: int64(n)}); err != nil {
					t.Fatalf("%s, %d bytes: %v", script, n, err)
				}
				var got strings.Builder
				if err := sh("wc -c </tmp/exec-live", ExecIO{Stdout: &got}); err != nil || strings.TrimSpace(got.String()) != fmt.Sprint(n) {
					t.Fatalf("%s: %q of %d bytes arrived, reported as a success (%v)", script, got.String(), n, err)
				}
			}
		}
	}
	// The same for output, and a command's own exit code gets through.
	for range 8 {
		var out strings.Builder
		if err := sh("exec 2>/dev/null; head -c 5000000 /dev/zero", ExecIO{Stdout: &out}); err != nil || out.Len() != 5000000 {
			t.Fatalf("%d of 5000000 bytes came out (%v)", out.Len(), err)
		}
	}
	if err := sh("exit 7", ExecIO{}); err == nil || !strings.Contains(err.Error(), "7") {
		t.Errorf("exit 7 = %v", err)
	}

	const size = 200 << 20
	in, out := sha256.New(), sha256.New()
	start := time.Now()
	source := io.TeeReader(io.LimitReader(rand.NewChaCha8([32]byte{1}), size), in)
	if err := sh(fmt.Sprintf("head -c %d >/tmp/exec-live", size), ExecIO{Stdin: source, StdinBytes: size}); err != nil {
		t.Fatal(err)
	}
	t.Logf("in: %s", time.Since(start).Round(time.Millisecond))
	var there strings.Builder
	if err := sh("sha256sum </tmp/exec-live", ExecIO{Stdout: &there}); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if err := sh("cat /tmp/exec-live; rm /tmp/exec-live", ExecIO{Stdout: out}); err != nil {
		t.Fatal(err)
	}
	t.Logf("out: %s", time.Since(start).Round(time.Millisecond))
	want := hex.EncodeToString(in.Sum(nil))
	if got := hex.EncodeToString(out.Sum(nil)); got != want || !strings.HasPrefix(there.String(), want) {
		t.Errorf("sent %s, in the pod %s, back %s", want, there.String(), got)
	}

	if err := sh("head -c 1234567 >/tmp/exec-short", ExecIO{Stdin: strings.NewReader("short"), StdinBytes: 1234567}); !errors.Is(err, ErrExecInputLength) {
		t.Errorf("a short input = %v", err)
	}
	for try := 0; ; try++ {
		var ps strings.Builder
		if err := sh("rm -f /tmp/exec-short; ps -o args | grep '^head -c 123456[7]' || true", ExecIO{Stdout: &ps}); err != nil {
			t.Fatal(err)
		}
		if ps.Len() == 0 {
			break
		}
		if try == 10 {
			t.Errorf("after a short input, still running: %s", ps.String())
			break
		}
		time.Sleep(time.Second)
	}
}
