package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/serendip-infra/serendip-infra/api/catalog"
	"github.com/serendip-infra/serendip-infra/mcp"
)

// runHTTPSCA is serendip https ca [--out FILE] (spec 034 plan decision 13):
// the platform's own CA, from GET /v1/platform/https/ca, which needs no
// sign-in, with its SHA-256 worked out here. On the platform's node, with
// --server http://127.0.0.1:8088, it gives the fingerprint to compare with
// the one serendip login shows on another machine.
func runHTTPSCA(ctx context.Context, hc *http.Client, server string, args []string, g globals, stdout, stderr io.Writer) int {
	var out string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--out" && i+1 < len(args):
			i++
			out = args[i]
		case a == "--out":
			fmt.Fprintln(stderr, "serendip: --out needs a file name")
			return exitUsage
		case strings.HasPrefix(a, "--out="):
			out = strings.TrimPrefix(a, "--out=")
		default:
			fmt.Fprintf(stderr, "serendip: https ca has no %s; see serendip https ca --help\n", a)
			return exitUsage
		}
	}
	if g.dryRun {
		fmt.Fprintf(stdout, "GET %s/v1/platform/https/ca\n", strings.TrimSuffix(server, "/"))
		return exitOK
	}
	ca, err := fetchCA(ctx, hc, server)
	if err != nil {
		fmt.Fprintln(stderr, "serendip:", err)
		return exitError
	}
	fp := fingerprint(ca)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw})
	if out != "" {
		// The CA's certificate is public: readable by anyone, like any
		// certificate a system trusts.
		if err := os.WriteFile(out, certPEM, 0o644); err != nil {
			fmt.Fprintln(stderr, "serendip:", err)
			return exitError
		}
	}
	switch {
	case g.json:
		b, _ := json.MarshalIndent(caAnswer{Certificate: string(certPEM), SHA256: fp}, "", "  ")
		fmt.Fprintf(stdout, "%s\n", b)
	case out != "":
		fmt.Fprintf(stdout, "Wrote %s's CA certificate (%s) to %s.\nSHA-256 %s\n", server, clean(ca.Subject.String()), out, fp)
	default:
		fmt.Fprintf(stdout, "%s\nSHA-256 %s\n\n%s", clean(ca.Subject.String()), fp, certPEM)
	}
	return exitOK
}

func httpsCAHelp(out io.Writer) {
	fmt.Fprint(out, `Usage: serendip https ca [--out FILE]

The platform's own CA certificate (the internal CA) and its SHA-256, read
without sign-in. Install the certificate where a browser or system should
trust the platform, and compare the SHA-256 with the one serendip login or
the console shows. On the platform's node, use --server http://127.0.0.1:8088.

  --out FILE   write the certificate (PEM) to FILE
  --json       print the certificate and SHA-256 as JSON
`)
}

// maxPEMFile bounds a certificate or key file serendip mcp reads: a chain
// of a few certificates is a few KiB.
const maxPEMFile = 64 << 10

// importFromFiles turns a call of catalog.CertificateImportTool, which names
// two files on this machine, into the import's request (spec 034 T015): the
// files are read here and sent only if they're a certificate chain and its
// matching key, so the key never passes through the model and no other
// file leaves the machine. A refusal comes back as the tool's answer,
// naming the problem but never the files' contents.
func importFromFiles(body []byte) (catalog.Request, *mcp.Response) {
	var args struct {
		CertificateFile string `json:"certificateFile"`
		KeyFile         string `json:"keyFile"`
		Generation      *int64 `json:"generation"`
	}
	if err := json.Unmarshal(body, &args); err != nil || args.CertificateFile == "" || args.KeyFile == "" {
		return catalog.Request{}, localProblem(http.StatusBadRequest, "give certificateFile and keyFile, the paths of the two files")
	}
	certPEM, err := readPEMFile(args.CertificateFile)
	if err != nil {
		return catalog.Request{}, localProblem(http.StatusBadRequest, "the certificate file: "+err.Error())
	}
	keyPEM, err := readPEMFile(args.KeyFile)
	if err != nil {
		return catalog.Request{}, localProblem(http.StatusBadRequest, "the key file: "+err.Error())
	}
	if _, err := tls.X509KeyPair(certPEM, keyPEM); err != nil {
		return catalog.Request{}, localProblem(http.StatusBadRequest,
			"nothing was sent: the files aren't a certificate chain and its matching private key ("+keyPairProblem(err)+")")
	}
	// Only what made the pair is sent: the certificate file's certificates
	// and the key file's private key, encoded anew. Text around them,
	// headers, and other blocks (a second key, the key itself in a combined
	// file given as both) stay on this machine.
	certOnly, keyOnly := pemBlocks(certPEM, isCertificateBlock, -1), pemBlocks(keyPEM, isPrivateKeyBlock, 1)
	if _, err := tls.X509KeyPair(certOnly, keyOnly); err != nil {
		return catalog.Request{}, localProblem(http.StatusBadRequest,
			"nothing was sent: the files aren't a certificate chain and its matching private key ("+keyPairProblem(err)+")")
	}
	out := map[string]any{"certificate": string(certOnly), "key": string(keyOnly)}
	if args.Generation != nil {
		out["generation"] = *args.Generation
	}
	b, err := json.Marshal(out)
	if err != nil {
		return catalog.Request{}, localProblem(http.StatusBadRequest, "the files can't be sent")
	}
	return catalog.Request{Method: http.MethodPut, Path: catalog.CertificateImportedPath, Body: b}, nil
}

// isCertificateBlock and isPrivateKeyBlock are the blocks tls.X509KeyPair
// takes from each file.
func isCertificateBlock(b *pem.Block) bool { return b.Type == "CERTIFICATE" }
func isPrivateKeyBlock(b *pem.Block) bool {
	return b.Type == "PRIVATE KEY" || strings.HasSuffix(b.Type, " PRIVATE KEY")
}

// pemBlocks re-encodes the first n blocks of data that keep takes (all of
// them when n < 0), in order, without their headers.
func pemBlocks(data []byte, keep func(*pem.Block) bool, n int) []byte {
	var out []byte
	for n != 0 {
		var block *pem.Block
		if block, data = pem.Decode(data); block == nil {
			break
		}
		if keep(block) {
			out = append(out, pem.EncodeToMemory(&pem.Block{Type: block.Type, Bytes: block.Bytes})...)
			n--
		}
	}
	return out
}

// readPEMFile reads a PEM file of at most maxPEMFile bytes, given by an
// absolute path (serendip mcp's working directory is its client's, which
// the model can't know), and only a regular file: a pipe or a device could
// hold the read open. Its errors give the reason, never what's in the file.
func readPEMFile(path string) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("give its absolute path")
	}
	st, err := os.Stat(path)
	switch {
	case err != nil:
		return nil, errors.New(pathProblem(err))
	case !st.Mode().IsRegular():
		return nil, errors.New("it isn't a regular file")
	case st.Size() > maxPEMFile:
		return nil, fmt.Errorf("it's larger than %d KiB, too large for a certificate or key", maxPEMFile>>10)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New(pathProblem(err))
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxPEMFile+1))
	switch {
	case err != nil:
		return nil, errors.New("it can't be read")
	case len(b) > maxPEMFile:
		return nil, fmt.Errorf("it's larger than %d KiB, too large for a certificate or key", maxPEMFile>>10)
	}
	if block, _ := pem.Decode(b); block == nil {
		return nil, errors.New("it isn't PEM")
	}
	return b, nil
}

// pathProblem is why a file couldn't be opened, without repeating its path.
func pathProblem(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "it doesn't exist"
	case errors.Is(err, fs.ErrPermission):
		return "it can't be read (permission denied)"
	}
	var pe *fs.PathError
	if errors.As(err, &pe) && pe.Err != nil {
		return "it can't be opened: " + pe.Err.Error()
	}
	return "it can't be opened"
}

// keyPairProblem says what tls.X509KeyPair refused, in words that carry
// nothing from the files.
func keyPairProblem(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "does not match"):
		return "the key doesn't match the certificate"
	case strings.Contains(msg, "certificate input"):
		return "the certificate file has no certificate"
	case strings.Contains(msg, "key input"), strings.Contains(msg, "private key"):
		return "the key file has no private key that can be read"
	}
	return "they can't be read as a pair"
}

// localProblem is an answer serendip mcp gives itself, as the API would.
func localProblem(status int, detail string) *mcp.Response {
	h := http.Header{}
	h.Set("Content-Type", "application/problem+json")
	b, _ := json.Marshal(map[string]any{"title": http.StatusText(status), "status": status, "detail": detail})
	return &mcp.Response{Status: status, Header: h, Body: b}
}
