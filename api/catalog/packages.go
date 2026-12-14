package catalog

import "fmt"

// A package's settings (spec 036 plan decision 6: the secret-files
// package's file refresh), changed with PUT /v1/packages/{name}.

// packageName names a package: its provider, as packages list shows it.
var packageName = Param{Name: "name", In: InPath, Required: true, Description: "The package's name (its provider), such as secretfiles"}

// packageBody is PUT /v1/packages/{name}'s body.
var packageBody = Param{Name: "resource", In: InBody, Type: Object, Required: true,
	Description: `{"settings": {...}}: all of the package's settings ({} restores its defaults). GET the package for the ones in effect`}

// The secret-files package's settings, as flags that edit the settings
// in effect, so the ones not given keep their values.
var (
	rotationParam = Param{Name: "rotation", In: InEdit, Type: Boolean, CLIOnly: packageSettingsCLIOnly,
		Description: "secretfiles: refresh mounted files when a value changes (true or false); off, a file keeps its value until its pod restarts"}
	rotationIntervalParam = Param{Name: "rotation-poll-interval", In: InEdit, CLIOnly: packageSettingsCLIOnly,
		Description: "secretfiles: how often values are read again, 1m to 1h (default 2m); the kubelet's own ~90s refresh is the floor"}
)

const packageSettingsCLIOnly = "a package's settings are set on the CLI or the console, not by an assistant"

// packageSettingsEdit sets the --rotation flags on the document's
// settings, and sends only the settings: the rest of a package's view is
// the server's.
func packageSettingsEdit(doc map[string]any, args map[string]any) (map[string]any, error) {
	settings, err := objectAt(doc, []string{"settings"}, true)
	if err != nil {
		return nil, err
	}
	enabled, hasEnabled := args["rotation"].(bool)
	interval, hasInterval := args["rotation-poll-interval"].(string)
	if hasEnabled || hasInterval {
		rotation, err := objectAt(settings, []string{"rotation"}, true)
		if err != nil {
			return nil, fmt.Errorf("settings.%w", err)
		}
		if hasEnabled {
			rotation["enabled"] = enabled
		}
		if hasInterval {
			rotation["pollInterval"] = interval
		}
	}
	return map[string]any{"settings": settings}, nil
}
