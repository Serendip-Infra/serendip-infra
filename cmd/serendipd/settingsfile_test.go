package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMergeSettings(t *testing.T) {
	current := strings.Join([]string{
		"# serendipd's settings, written by install.sh",
		"SERENDIP_DB_PATH=/var/lib/serendip/serendip.db",
		"SERENDIP_ADDR=:8088",
		"export SERENDIP_KUBECONFIG=/etc/rancher/k3s/k3s.yaml",
		"SERENDIP_REENSURE_INTERVAL=1m",
		"SERENDIP_ONLY_HERE=x",
		"SERENDIP_SETTINGS_FILE=/etc/serendip/serendipd.env",
		"",
		"not a setting",
	}, "\n") + "\n"
	backup := map[string]string{
		"SERENDIP_DB_PATH":           "/old/serendip.db",
		"SERENDIP_ADDR":              ":9999",
		"SERENDIP_KUBECONFIG":        "/old/kubeconfig",
		"SERENDIP_REENSURE_INTERVAL": "5m",
		"SERENDIP_API_KEYS":          "k=secret",
		"SERENDIP_GATEWAY_HOST":      "old.example",
		"SERENDIP_MULTI":             "a\nb",
		"SERENDIP_SETTINGS_FILE":     "/old/serendipd.env",
	}
	got := string(mergeSettings([]byte(current), backup, "# From the backup:\n"))
	for _, want := range []string{
		// The machine's lines stay as they were.
		"\nSERENDIP_DB_PATH=/var/lib/serendip/serendip.db\n",
		"\nSERENDIP_ADDR=:8088\n",
		"\nexport SERENDIP_KUBECONFIG=/etc/rancher/k3s/k3s.yaml\n",
		"\nSERENDIP_SETTINGS_FILE=/etc/serendip/serendipd.env\n",
		// The rest take the backup's values, in place.
		"\nSERENDIP_REENSURE_INTERVAL=5m\n",
		// What only this machine sets, comments and other lines stay.
		"\nSERENDIP_ONLY_HERE=x\n", "# serendipd's settings, written by install.sh\n", "\nnot a setting\n",
		// The backup's others are added, a machine's commented out.
		"# From the backup:\n", "\nSERENDIP_API_KEYS=k=secret\n", "\n# SERENDIP_GATEWAY_HOST=old.example\n",
		"# SERENDIP_MULTI spans lines in the backup, and is left out\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("merged lacks %q:\n%s", want, got)
		}
	}
	for _, bad := range []string{"/old/serendip.db", ":9999", "/old/kubeconfig", "/old/serendipd.env", "INTERVAL=1m", "\na\n"} {
		if strings.Contains(got, bad) {
			t.Errorf("merged holds %q:\n%s", bad, got)
		}
	}
	// Merging again changes nothing more.
	if again := string(mergeSettings([]byte(got), backup, "# From the backup:\n")); again != got {
		t.Errorf("a second merge changed it:\n%s\nto\n%s", got, again)
	}
}

func TestMergeSettingsFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "serendipd.env")
	if err := os.WriteFile(path, []byte("SERENDIP_ADDR=:8088\nSERENDIP_REENSURE_INTERVAL=1m\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	keptAs, err := mergeSettingsFile(path, map[string]string{"SERENDIP_REENSURE_INTERVAL": "5m"}, "# h\n")
	if err != nil || keptAs != path+".before-restore" {
		t.Fatalf("kept as %q, %v", keptAs, err)
	}
	if old, _ := os.ReadFile(keptAs); string(old) != "SERENDIP_ADDR=:8088\nSERENDIP_REENSURE_INTERVAL=1m\n" {
		t.Errorf("kept = %q", old)
	}
	if now, _ := os.ReadFile(path); string(now) != "SERENDIP_ADDR=:8088\nSERENDIP_REENSURE_INTERVAL=5m\n" {
		t.Errorf("merged = %q", now)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o640 {
			t.Errorf("mode = %v, want kept", fi.Mode().Perm())
		}
	}
	// A second restore keeps the first's copy.
	if keptAs, err = mergeSettingsFile(path, map[string]string{}, "# h\n"); err != nil || keptAs != path+".before-restore-2" {
		t.Errorf("second: %q, %v", keptAs, err)
	}
	// No file yet: made, private.
	fresh := filepath.Join(dir, "new.env")
	if keptAs, err := mergeSettingsFile(fresh, map[string]string{"SERENDIP_X": "1"}, "# h\n"); err != nil || keptAs != "" {
		t.Errorf("fresh: %q, %v", keptAs, err)
	}
	if b, _ := os.ReadFile(fresh); string(b) != "# h\nSERENDIP_X=1\n" {
		t.Errorf("fresh = %q", b)
	}
}

// Spec 033 plan decision 10: with SERENDIP_SETTINGS_FILE, the restore merges
// into it, and writes no restored-settings.env.
func TestRestore_MergesSettingsFile(t *testing.T) {
	e := newRestoreBed(t)
	file := filepath.Join(e.dir, "serendipd.env")
	if err := os.WriteFile(file, []byte("SERENDIP_DB_PATH="+e.dbPath+"\nSERENDIP_REENSURE_INTERVAL=1m\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := e.restorer("restore\n")
	r.settingsFile = file
	if err := r.run(context.Background()); err != nil {
		t.Fatalf("restore: %v\n%s", err, e.out)
	}
	got, _ := os.ReadFile(file)
	for _, want := range []string{"SERENDIP_DB_PATH=" + e.dbPath + "\n", "SERENDIP_REENSURE_INTERVAL=5m\n", "SERENDIP_API_KEYS=k=secret-api-key\n"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("settings file lacks %q:\n%s", want, got)
		}
	}
	if fileExists(filepath.Join(e.dir, "restored-settings.env")) {
		t.Error("restored-settings.env was written too")
	}
	if !fileExists(file+".before-restore") || !strings.Contains(e.out.String(), "start serendipd again") || strings.Contains(e.out.String(), "secret-api-key") {
		t.Errorf("output:\n%s", e.out)
	}
}
