package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
)

// The settings file (spec 033 plan decision 10). An install made by the
// one-command install (Part 0) keeps serendipd's settings in one file, named
// by SERENDIP_SETTINGS_FILE, which its service reads. A restore merges the
// backup's settings into it: settings that belong to a machine keep this
// machine's lines, every other one takes the backup's value. What was there
// is kept beside it, and the new file replaces it whole.

// settingsFileEnv names serendipd's own settings file.
const settingsFileEnv = "SERENDIP_SETTINGS_FILE"

// settingName is the name a settings line sets, and whether it sets one:
// "NAME=value", with an optional "export " before it.
func settingName(line string) (string, bool) {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "#") {
		return "", false
	}
	t = strings.TrimPrefix(t, "export ")
	name, _, ok := strings.Cut(t, "=")
	name = strings.TrimSpace(name)
	if !ok || name == "" || strings.ContainsAny(name, " \t") {
		return "", false
	}
	return name, true
}

// mergeSettings is current, a settings file, with backup's settings merged
// in. A line that sets a machine's setting stays as it is; a line that sets
// one of the backup's other settings takes the backup's value; any other
// line stays. The backup's settings the file doesn't set are added at the
// end, under header, those of a machine commented out. A value that spans
// lines is left out, with a comment saying so.
func mergeSettings(current []byte, backup map[string]string, header string) []byte {
	var out bytes.Buffer
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(current))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		name, ok := settingName(line)
		value, inBackup := backup[name]
		// What an earlier merge left commented out (a machine's setting, or
		// one that spans lines) isn't added again.
		if c, isComment := strings.CutPrefix(strings.TrimSpace(line), "# "); isComment {
			if n, ok := settingName(c); ok && machineSetting(n) {
				seen[n] = true
			} else if n, _, ok := strings.Cut(c, " spans lines"); ok && !strings.ContainsAny(n, " \t") {
				seen[n] = true
			}
		}
		switch {
		case !ok || !inBackup:
		case machineSetting(name):
			seen[name] = true
		case strings.ContainsAny(value, "\r\n"):
			seen[name] = true
			fmt.Fprintf(&out, "# %s spans lines in the backup: this machine's line is kept\n", name)
		default:
			seen[name] = true
			line = name + "=" + value
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}
	var added bytes.Buffer
	for _, name := range slices.Sorted(maps.Keys(backup)) {
		if seen[name] {
			continue
		}
		value := backup[name]
		switch {
		case !validSettingName(name):
			// A name that isn't one could add a line of its own: left out,
			// and not repeated here.
			added.WriteString("# a setting with a name that can't be one is left out\n")
		case strings.ContainsAny(value, "\r\n"):
			fmt.Fprintf(&added, "# %s spans lines in the backup, and is left out\n", name)
		case machineSetting(name):
			fmt.Fprintf(&added, "# %s=%s\n", name, value)
		default:
			fmt.Fprintf(&added, "%s=%s\n", name, value)
		}
	}
	if added.Len() > 0 {
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(header)
		out.Write(added.Bytes())
	}
	return out.Bytes()
}

// mergeSettingsFile merges backup's settings into the file at path, keeping
// what was there as path.before-restore (or a free name after it). The file
// keeps its mode; a new one is 0600, as it holds secrets.
func mergeSettingsFile(path string, backup map[string]string, header string) (keptAs string, err error) {
	mode := fs.FileMode(0o600)
	current, err := os.ReadFile(path)
	switch {
	case err == nil:
		fi, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		mode = fi.Mode().Perm()
		keptAs = freeName(path + ".before-restore")
		if err := writeFileSynced(keptAs, current, mode); err != nil {
			return "", fmt.Errorf("keep the settings file as it was: %w", err)
		}
	case !errors.Is(err, fs.ErrNotExist):
		return "", err
	}
	if err := writeFileSynced(path, mergeSettings(current, backup, header), mode); err != nil {
		return keptAs, err
	}
	return keptAs, nil
}

// validSettingName reports whether name can be an environment file's name:
// [A-Za-z_][A-Za-z0-9_]*.
func validSettingName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		switch {
		case r == '_', r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return true
}
