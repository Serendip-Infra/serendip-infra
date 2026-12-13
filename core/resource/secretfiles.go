package resource

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// SecretFile mounts one key of a Secret's value as a file (spec 036): the
// file's name, the Secret and the key. Like ComponentSecretEnv it names
// the value and never holds it.
type SecretFile struct {
	// Name is the file's name in the mount directory.
	Name string `json:"name"`
	// Secret is the Secret's ID.
	Secret string `json:"secret"`
	// Key is a key of the Secret's value.
	Key string `json:"key"`
}

// SecretFiles is a list of secret files and the directory they're mounted
// in. On a Component it applies in every Environment; a Deployment's
// overrides replace or add files by name and may move the directory.
// The pod's node reads the values through the Deployment's own identity,
// so they never rest in the cluster's store (spec 036 item 4).
type SecretFiles struct {
	// MountPath is the directory, absolute. Empty means
	// DefaultSecretFilesPath (or, in overrides, the Component's).
	MountPath string       `json:"mountPath,omitempty"`
	Files     []SecretFile `json:"files,omitempty"`
}

// DefaultSecretFilesPath is where secret files go when no path is set.
const DefaultSecretFilesPath = "/etc/serendip/secrets"

// MaxSecretFiles bounds one list of secret files.
const MaxSecretFiles = 32

const maxSecretFileNameLen = 253

// secretFileNameRE is a plain file name. The secret-mount driver keeps
// its own ".."-prefixed entries beside the files, so a name may not start
// with a dot.
var secretFileNameRE = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*$`)

// reservedMountRoots are where the platform mounts its own files: a
// Component's directory may not be inside them (or be them).
var reservedMountRoots = []string{"/var/run/secrets", "/run/secrets", "/proc", "/sys", "/dev"}

// ValidateSecretFiles checks one list on its own: the directory, names,
// IDs, keys, the limit and duplicates. field names it in messages
// ("secretFiles", "overrides.secretFiles"). nil is valid.
func ValidateSecretFiles(field string, f *SecretFiles) error {
	if f == nil {
		return nil
	}
	if f.MountPath != "" {
		if err := validateMountPath(field+".mountPath", f.MountPath); err != nil {
			return err
		}
	}
	if len(f.Files) > MaxSecretFiles {
		return fmt.Errorf("%w: %s.files: at most %d files", ErrValidation, field, MaxSecretFiles)
	}
	seen := map[string]bool{}
	for i, e := range f.Files {
		at := fmt.Sprintf("%s.files[%d]", field, i)
		switch {
		case len(e.Name) > maxSecretFileNameLen || !secretFileNameRE.MatchString(e.Name):
			return fmt.Errorf("%w: %s.name: %q isn't a file name (letters, digits, '.', '_' and '-'; not starting with '.')", ErrValidation, at, e.Name)
		case seen[e.Name]:
			return fmt.Errorf("%w: %s.name: %s is named twice", ErrValidation, at, e.Name)
		case !validRefID(e.Secret):
			return fmt.Errorf("%w: %s.secret: a Secret ID is required", ErrValidation, at)
		case !validSecretKey(e.Key):
			return fmt.Errorf("%w: %s.key: 1 to %d bytes, no control characters", ErrValidation, at, maxSecretKeyLen)
		}
		seen[e.Name] = true
	}
	return nil
}

func validateMountPath(field, p string) error {
	if len(p) > 256 || !strings.HasPrefix(p, "/") || strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f || r == ':' || r == '\\' }) {
		return fmt.Errorf("%w: %s: an absolute directory, at most 256 characters", ErrValidation, field)
	}
	if path.Clean(p) != p || p == "/" {
		return fmt.Errorf("%w: %s: %q isn't a clean directory below /", ErrValidation, field, p)
	}
	for _, root := range reservedMountRoots {
		if p == root || strings.HasPrefix(p, root+"/") {
			return fmt.Errorf("%w: %s: %s is reserved for the platform", ErrValidation, field, root)
		}
	}
	return nil
}

// MergeSecretFiles is what a Deployment mounts: the Component's files,
// each replaced by the override of the same name, plus the overrides' new
// ones, sorted by name, in the overrides' directory if set, else the
// Component's, else DefaultSecretFilesPath. nil when there are no files.
func MergeSecretFiles(comp, overrides *SecretFiles) *SecretFiles {
	by := map[string]SecretFile{}
	mount := ""
	for _, f := range []*SecretFiles{comp, overrides} {
		if f == nil {
			continue
		}
		if f.MountPath != "" {
			mount = f.MountPath
		}
		for _, e := range f.Files {
			by[e.Name] = e
		}
	}
	if len(by) == 0 {
		return nil
	}
	if mount == "" {
		mount = DefaultSecretFilesPath
	}
	out := &SecretFiles{MountPath: mount, Files: make([]SecretFile, 0, len(by))}
	for _, e := range by {
		out.Files = append(out.Files, e)
	}
	slices.SortFunc(out.Files, func(a, b SecretFile) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// SecretFilesSecretIDs lists the distinct Secret IDs f names, in
// first-seen order.
func SecretFilesSecretIDs(f *SecretFiles) []string {
	if f == nil {
		return nil
	}
	var out []string
	for _, e := range f.Files {
		if !slices.Contains(out, e.Secret) {
			out = append(out, e.Secret)
		}
	}
	return out
}
