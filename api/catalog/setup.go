package catalog

import "fmt"

// The setup operations (spec 033 plan decision 11): serendip setup … sets
// up a new install from a terminal as the wizard does. Every one but
// status and finish is sent with the setup code in place of a token
// (AuthSetupCode); none is an MCP tool but setup_get, since the code, the
// first administrator's password and the recovery kit never pass through
// a model.

// Auth is how a command authenticates.
type Auth int

const (
	// AuthBearer sends the sign-in's (or the environment's) token.
	AuthBearer Auth = iota
	// AuthSetupCode sends "Authorization: Setup <code>", the setup code
	// serendipd printed, in place of a token.
	AuthSetupCode
	// AuthOptional sends the token when there is one, and nothing when
	// the caller isn't signed in: GET /v1/setup answers both, the record
	// only to a Reader at /.
	AuthOptional
)

const setupNoModel = "the setup commands are a person's, from a terminal; an assistant reads the state with setup_get"

var (
	// setupDraft is review's and confirm's body.
	setupDraft = Param{Name: "draft", In: InBody, Type: Object, Required: true,
		Description: `The draft, as JSON: {"providers": {"<capability>": "<provider>"}, "packages": ["<package>"], "admin": {"username": "<name>"}}. ` +
			`A capability left out keeps its default; setup options lists the choices. The password is given with --password-stdin or --generate`}
	setupPassword = Param{Name: "password", In: InEdit, Stdin: true, CLIOnly: setupNoModel,
		Description: "The first administrator's password, at least 12 characters, read from the first line of standard input (--password-stdin); never the command line"}
	setupGenerate = Param{Name: "generate", In: InEdit, Type: Boolean, CLIOnly: setupNoModel,
		Description: "Generate the first administrator's password; confirm prints it, once"}
	setupKit = Param{Name: "kit", In: InField, Required: true, FromFile: true, CLIOnly: setupNoModel,
		Description: "The recovery kit, read from this file (- for standard input), as platform-backup kit create printed it; never the command line"}
	setupBackup = Param{Name: "backup", In: InField,
		Description: "The platform backup's ID (setup restore look lists them); the newest when omitted"}
)

// setupDraftEdit puts --password-stdin's password, or --generate, in the
// draft's admin. A draft that already names one is refused: the password
// comes from one place.
func setupDraftEdit(doc map[string]any, args map[string]any) (map[string]any, error) {
	pw, hasPW := args["password"].(string)
	gen, _ := args["generate"].(bool)
	if !hasPW && !gen {
		return doc, nil // --generate false asks for nothing
	}
	admin, err := objectAt(doc, []string{"admin"}, true)
	if err != nil {
		return nil, err
	}
	if _, ok := admin["password"]; ok {
		return nil, fmt.Errorf("the draft's admin.password and --password-stdin or --generate: give the password one way (--password-stdin keeps it out of files)")
	}
	if _, ok := admin["generate"]; ok {
		return nil, fmt.Errorf("the draft's admin.generate and --password-stdin or --generate: give it one way")
	}
	if hasPW && gen {
		return nil, fmt.Errorf("give --password-stdin or --generate, not both")
	}
	if hasPW {
		admin["password"] = pw
	}
	if gen {
		admin["generate"] = true
	}
	return doc, nil
}

func setupOperations() []Operation {
	setupGet := Operation{Name: "setup_get", CLI: []string{"setup", "status"}, MCP: true, Auth: AuthOptional,
		Summary: "Whether this install is set up: its state (notSetUp, installing, installed, done, restoring) and, while installing, each required capability's and chosen package's readiness as reason codes. A Reader at / also gets the record: what was chosen, when and by whom",
		Method:  "GET", Path: "/v1/setup", Hints: Hints{ReadOnly: true, Idempotent: true}}
	code := func(o Operation) Operation {
		o.Auth = AuthSetupCode
		o.Summary += ". Needs the setup code (SERENDIP_SETUP_CODE or --code-file)"
		return o
	}
	return []Operation{
		setupGet,
		code(Operation{Name: "setup_options", CLI: []string{"setup", "options"},
			Summary: "What can be chosen: each capability's providers, the optional packages with whether they fit this machine, and the machine itself",
			Method:  "GET", Path: "/v1/setup/options", Hints: Hints{ReadOnly: true, Idempotent: true}}),
		code(Operation{Name: "setup_review", CLI: []string{"setup", "review"},
			Summary: "Check a draft (--file draft.json) without changing anything: the choices it makes, whether they fit, and each failure with its field",
			Method:  "POST", Path: "/v1/setup/review",
			Params: []Param{setupDraft, setupPassword, setupGenerate}, edit: setupDraftEdit, Hints: Hints{Idempotent: true}}),
		code(Operation{Name: "setup_confirm", CLI: []string{"setup", "confirm"},
			Summary: "Set up this install with a draft (--file draft.json): the first administrator, the providers and the packages. The platform then installs; follow it with setup progress. Done once",
			Method:  "POST", Path: "/v1/setup/confirm",
			Params: []Param{setupDraft, setupPassword, setupGenerate}, edit: setupDraftEdit}),
		code(Operation{Name: "setup_progress", CLI: []string{"setup", "progress"},
			Summary: "The install's progress, with each capability's and package's message",
			Method:  "GET", Path: "/v1/setup/progress", Hints: Hints{ReadOnly: true, Idempotent: true}}),
		code(Operation{Name: "setup_https_check", CLI: []string{"setup", "https", "check"},
			Summary: "Check the draft's domain and certificate choice (--file https.json, the draft's https) without changing anything: whether the names resolve to this machine, the CA's CAA records, the ACME directory and the DNS provider's credentials",
			Method:  "POST", Path: "/v1/setup/https/check",
			Params: []Param{{Name: "https", In: InBody, Type: Object, Required: true, Description: "The draft's https choice, as JSON (setup options lists the choices)"}}, Hints: Hints{Idempotent: true}}),
		code(Operation{Name: "setup_restore_look", CLI: []string{"setup", "restore", "look"},
			Summary: "Look at what a restore would bring back, from the recovery kit (--kit kit.txt): the install, the vault, its platform backups and whether this machine can take them. Changes nothing",
			Method:  "POST", Path: "/v1/setup/restore/look",
			Params: []Param{setupKit, setupBackup}, Hints: Hints{Idempotent: true}}),
		code(Operation{Name: "setup_restore_run", CLI: []string{"setup", "restore", "run"},
			Summary: "Restore this new install from a platform backup, with the recovery kit (--kit kit.txt) and --confirm restore. It runs in the background (follow it with setup restore status); serendipd then stops, and starts again paused for review",
			Method:  "POST", Path: "/v1/setup/restore",
			Params: []Param{setupKit, setupBackup,
				{Name: "confirm", In: InField, Required: true, Enum: []string{"restore"}, Description: `The word "restore": this replaces the install's state with the backup's`}}}),
		code(Operation{Name: "setup_restore_status", CLI: []string{"setup", "restore", "status"},
			Summary: "A restore's steps: each one's status and lines, and what to do next",
			Method:  "GET", Path: "/v1/setup/restore", Hints: Hints{ReadOnly: true, Idempotent: true}}),
		{Name: "setup_finish", CLI: []string{"setup", "finish"},
			Summary: "Finish setting up, once the install is ready: after this the setup is done and its record kept. Signed in, an Owner at /. It ends on its own 24 h after the install is ready",
			Method:  "POST", Path: "/v1/setup/finish"},
	}
}
