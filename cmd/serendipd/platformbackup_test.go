package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A platform backup holds serendipd's own credential at the identity
// provider, never the administrator's password beside it. Only an install
// that has no credential yet still gives the password.
func TestPlatformHost_IdentityCredential(t *testing.T) {
	keys := filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(keys, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	down := errors.New("down")
	for name, tc := range map[string]struct {
		credential              string
		credentialErr, adminErr error
		wantFile, wantValue     string
	}{
		"its own":               {credential: "own", adminErr: down, wantFile: identityCredentialFile, wantValue: "own"},
		"none yet":              {wantFile: adminPasswordFile, wantValue: "password"},
		"none, and no password": {adminErr: down},
		"the cluster is down":   {credentialErr: down},
	} {
		t.Run(name, func(t *testing.T) {
			h := platformHost{credentialsPath: keys, environ: func() []string { return nil },
				identityCredential: func(context.Context) (string, error) { return tc.credential, tc.credentialErr },
				adminPassword:      func(context.Context) ([]byte, error) { return []byte("password"), tc.adminErr },
				httpsSecrets:       func(context.Context) ([]byte, error) { return []byte("{}"), nil }}
			files, err := h.PrivateFiles(t.Context())
			if tc.wantFile == "" {
				if !errors.Is(err, down) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil || string(files[tc.wantFile]) != tc.wantValue || len(files) != 4 {
				t.Fatalf("%d files, %v", len(files), err)
			}
			for name, data := range files {
				if name != tc.wantFile && strings.Contains(string(data), "password") {
					t.Errorf("%s holds the password", name)
				}
			}
		})
	}
}
