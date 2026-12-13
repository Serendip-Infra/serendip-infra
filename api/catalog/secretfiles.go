package catalog

import (
	"fmt"
	"slices"
	"strings"
)

// Spec 036: a Component's secret files, and a Deployment's for its
// Environment, are an object in the resource document ({mountPath,
// files: [{name, secret, key}]}), and a Deployment's identity is
// spec.identity. The CLI edits them with flags; an MCP tool writes them
// in the document itself, so the flags are CLI-only, like --secret-env.

const (
	secretFilesCLIOnly = "an assistant writes the secretFiles object in the resource document"
	identityCLIOnly    = "an assistant writes spec.identity in the resource document"
)

var secretFilesParams = []Param{
	{Name: "secret-file", In: InEdit, Repeat: true, CLIOnly: secretFilesCLIOnly,
		Description: "Mount a secret file, NAME=SECRET_ID:KEY: the file NAME holds key KEY of the Secret's value, read through the Deployment's own identity (repeatable; replaces NAME if it's set)"},
	{Name: "remove-secret-file", In: InEdit, Repeat: true, CLIOnly: secretFilesCLIOnly,
		Description: "Remove the secret file NAME (repeatable)"},
	{Name: "secret-files-path", In: InEdit, CLIOnly: secretFilesCLIOnly,
		Description: "The directory the secret files are mounted in, absolute (default /etc/serendip/secrets)"},
}

var identityParam = Param{Name: "identity", In: InEdit, Enum: []string{"system-assigned", "none"}, CLIOnly: identityCLIOnly,
	Description: "Give the Deployment its own workload identity (system-assigned), which roles can be assigned to, or remove it (none)"}

// secretFilesPath is where each kind keeps its secret files, below the
// document's spec.
var secretFilesPath = map[string][]string{
	"Component":  {"secretFiles"},
	"Deployment": {"overrides", "secretFiles"},
}

// identityTypes maps --identity's values to spec.identity.type's.
var identityTypes = map[string]string{"system-assigned": "SystemAssigned", "none": "None"}

// workloadEdit applies, in turn, the secret-env, secret-file and identity
// flags a kind takes: each only when one of its own flags is given.
func workloadEdit(kind string) func(map[string]any, map[string]any) (map[string]any, error) {
	envPath, filesPath := secretEnvPath[kind], secretFilesPath[kind]
	return func(doc map[string]any, args map[string]any) (map[string]any, error) {
		var err error
		if envPath != nil && (args["secret-env"] != nil || args["remove-secret-env"] != nil) {
			if doc, err = secretEnvEdit(envPath)(doc, args); err != nil {
				return nil, err
			}
		}
		if filesPath != nil && (args["secret-file"] != nil || args["remove-secret-file"] != nil || args["secret-files-path"] != nil) {
			set, _ := args["secret-file"].([]any)
			remove, _ := args["remove-secret-file"].([]any)
			mount, _ := args["secret-files-path"].(string)
			if doc, err = editSecretFiles(doc, filesPath, set, remove, mount); err != nil {
				return nil, err
			}
		}
		if v, ok := args["identity"].(string); ok && kind == "Deployment" {
			if doc, err = editIdentity(doc, v); err != nil {
				return nil, err
			}
		}
		return doc, nil
	}
}

// objectAt returns the object at path below doc, making the missing ones
// when make is set (nil otherwise).
func objectAt(doc map[string]any, path []string, make bool) (map[string]any, error) {
	at := doc
	for _, name := range path {
		next, ok := at[name].(map[string]any)
		if at[name] != nil && !ok {
			return nil, fmt.Errorf("%s isn't an object", name)
		}
		if next == nil {
			if !make {
				return nil, nil
			}
			next = map[string]any{}
			at[name] = next
		}
		at = next
	}
	return at, nil
}

// editSecretFiles edits doc in place: set holds NAME=SECRET_ID:KEY
// strings, remove names, and mount the directory when not empty. An
// object left with no files and no directory is removed.
func editSecretFiles(doc map[string]any, path []string, set, remove []any, mount string) (map[string]any, error) {
	full := append([]string{"spec"}, path...)
	files, err := objectAt(doc, full, len(set) > 0 || mount != "")
	if err != nil {
		return nil, err
	}
	if files == nil { // only removals, and nothing to remove from
		if len(remove) > 0 {
			s, _ := remove[0].(string)
			return nil, fmt.Errorf("--remove-secret-file %s: no such secret file", s)
		}
		return doc, nil
	}
	list, ok := files["files"].([]any)
	if files["files"] != nil && !ok {
		return nil, fmt.Errorf("files isn't a list")
	}
	nameOf := func(e any) string {
		m, _ := e.(map[string]any)
		s, _ := m["name"].(string)
		return s
	}
	setNames := map[string]bool{}
	for _, v := range set {
		s, _ := v.(string)
		name, ref, ok := strings.Cut(s, "=")
		id, key, ok2 := strings.Cut(ref, ":")
		if !ok || !ok2 || name == "" || id == "" || key == "" {
			return nil, fmt.Errorf("--secret-file %q: want NAME=SECRET_ID:KEY", s)
		}
		if setNames[name] {
			return nil, fmt.Errorf("--secret-file: %s is given twice", name)
		}
		setNames[name] = true
		entry := map[string]any{"name": name, "secret": id, "key": key}
		if i := slices.IndexFunc(list, func(e any) bool { return nameOf(e) == name }); i >= 0 {
			list[i] = entry
		} else {
			list = append(list, entry)
		}
	}
	for _, v := range remove {
		name, _ := v.(string)
		if setNames[name] {
			return nil, fmt.Errorf("--remove-secret-file %s: also given to --secret-file", name)
		}
		i := slices.IndexFunc(list, func(e any) bool { return nameOf(e) == name })
		if i < 0 {
			return nil, fmt.Errorf("--remove-secret-file %s: no such secret file", name)
		}
		list = slices.Delete(list, i, i+1)
	}
	if mount != "" {
		files["mountPath"] = mount
	}
	if len(list) > 0 {
		files["files"] = list
	} else {
		delete(files, "files")
	}
	if len(files) == 0 {
		parent, err := objectAt(doc, full[:len(full)-1], false)
		if err != nil {
			return nil, err
		}
		delete(parent, full[len(full)-1])
	}
	return doc, nil
}

// editIdentity sets spec.identity.type from --identity's value.
func editIdentity(doc map[string]any, v string) (map[string]any, error) {
	t, ok := identityTypes[v]
	if !ok {
		return nil, fmt.Errorf("--identity %q: want system-assigned or none", v)
	}
	spec, err := objectAt(doc, []string{"spec"}, true)
	if err != nil {
		return nil, err
	}
	spec["identity"] = map[string]any{"type": t}
	return doc, nil
}

// workloadAuditParam turns the secrets settings' workload audit on or off.
var workloadAuditParam = Param{Name: "workload-audit", In: InEdit, Type: Boolean, CLIOnly: "the settings are set on the CLI or the console, not by an assistant",
	Description: "Audit workloads' reads and writes of Secret values through their identities (true or false)"}

// workloadAuditEdit sets spec.workloadAudit from --workload-audit.
func workloadAuditEdit(doc map[string]any, args map[string]any) (map[string]any, error) {
	v, ok := args["workload-audit"].(bool)
	if !ok {
		return doc, nil
	}
	spec, err := objectAt(doc, []string{"spec"}, true)
	if err != nil {
		return nil, err
	}
	spec["workloadAudit"] = v
	return doc, nil
}
