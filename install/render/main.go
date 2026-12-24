// Command render writes install.sh for a release (spec 033 plan decision
// 14). scripts/release-preview.sh runs it:
//
//	go run ./install/render -tag preview-… -base-url URL -sums SHA256SUMS -o install.sh
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/serendip-infra/serendip-infra/install"
)

func main() {
	tag := flag.String("tag", "", "the release's build stamp")
	base := flag.String("base-url", "", "where the assets are downloaded from")
	sumsFile := flag.String("sums", "", "a SHA256SUMS file (sha256sum's format)")
	out := flag.String("o", "", "the file to write")
	flag.Parse()
	if err := run(*tag, *base, *sumsFile, *out); err != nil {
		fmt.Fprintln(os.Stderr, "render:", err)
		os.Exit(1)
	}
}

func run(tag, base, sumsFile, out string) error {
	if out == "" || sumsFile == "" {
		return fmt.Errorf("-sums and -o are required")
	}
	sums, err := readSums(sumsFile)
	if err != nil {
		return err
	}
	s, err := install.Render(install.Params{Tag: tag, BaseURL: base, Sums: sums})
	if err != nil {
		return err
	}
	return os.WriteFile(out, []byte(s), 0o755)
}

// readSums reads "<hex>  <name>" lines; a "*" before the name (binary
// mode) is dropped.
func readSums(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sums := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		sum, name, ok := strings.Cut(line, " ")
		if !ok {
			return nil, fmt.Errorf("%s: a line isn't \"<sha256>  <name>\": %q", path, line)
		}
		name = strings.TrimPrefix(strings.TrimSpace(name), "*")
		if name == "" {
			return nil, fmt.Errorf("%s: a line has no name: %q", path, line)
		}
		if _, dup := sums[name]; dup {
			return nil, fmt.Errorf("%s: %s is listed twice", path, name)
		}
		sums[name] = sum
	}
	return sums, sc.Err()
}
