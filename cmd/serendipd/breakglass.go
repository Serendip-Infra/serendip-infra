package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/user"
	"strings"
	"time"
	"unicode"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// breakGlassInterface is the audit interface of a break-glass grant, so it
// stands apart from every API, console and bootstrap change.
const breakGlassInterface = "break-glass"

// runBreakGlass is `serendipd break-glass grant-owner`: recovery when nobody
// who can sign in is Owner any more (specs/017-authorization plan.md
// decision 7, Azure's "elevate access"). It opens the store file directly,
// which takes local access to the control-plane host; there is no API for
// it. It grants one person Owner at "/", audited with its own interface,
// and works while serendipd runs: serendipd's periodic policy reload picks
// the grant up within 30 s.
func runBreakGlass(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) > 0 && args[0] == "identity-credential" {
		return runIdentityCredential(ctx, args[1:], stdout, stderr, makeIdentityCredential)
	}
	if len(args) > 0 && args[0] == "reset-password" {
		return runResetPassword(ctx, args[1:], stdout, stderr, openPeople)
	}
	if len(args) == 0 || args[0] != "grant-owner" {
		return errors.New("usage: serendipd break-glass grant-owner (--subject <sub> | --username <name>) [--db <path>]\n" +
			"       serendipd break-glass reset-password (--username <name> | --subject <sub>) [--kubeconfig <path>] [--db <path>]\n" +
			"       serendipd break-glass identity-credential [--username <administrator>] [--kubeconfig <path>] [--db <path>]")
	}
	fs := flag.NewFlagSet("break-glass grant-owner", flag.ContinueOnError)
	fs.SetOutput(stderr)
	subject := fs.String("subject", "", "the person's subject (sub) at the identity provider")
	username := fs.String("username", "", "the person's username, looked up among people who have signed in")
	dbPath := fs.String("db", envOr("SERENDIP_DB_PATH", "serendip.db"), "serendipd's store file")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if (*subject == "") == (*username == "") {
		return errors.New("give exactly one of --subject or --username")
	}
	db, err := openExistingStore(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	sub := *subject
	if sub == "" {
		if sub, err = subjectOf(ctx, sqlite.NewPrincipalRegistry(db), *username); err != nil {
			return err
		}
	}
	assignments := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment)
	all, err := assignments.List(ctx, store.ListOptions{})
	if err != nil {
		return err
	}
	for _, a := range all {
		if a.Spec.Principal.Type == resource.PrincipalPerson && a.Spec.Principal.ID == sub &&
			a.Spec.RoleDefinitionID == policy.OwnerRoleID && a.Spec.Scope.IsRoot() {
			fmt.Fprintf(stdout, "%s is already Owner at \"/\" (assignment %s); nothing changed\n", sub, a.Metadata.ID)
			return nil
		}
	}

	ctx = audit.WithInterface(audit.WithActor(ctx, breakGlassActor()), breakGlassInterface)
	created, err := assignments.Create(ctx, resource.RoleAssignment{
		Metadata: resource.Metadata{Name: "break-glass-owner"},
		Spec: resource.RoleAssignmentSpec{
			Principal:        resource.PrincipalRef{Type: resource.PrincipalPerson, ID: sub},
			RoleDefinitionID: policy.OwnerRoleID,
			Scope:            resource.RootScope,
			Description:      "break-glass grant at " + time.Now().UTC().Format(time.RFC3339),
		},
	})
	if err != nil {
		return fmt.Errorf("grant Owner: %w", err)
	}
	fmt.Fprintf(stderr, "WARNING: break-glass: %s is now Owner at \"/\" (assignment %s). This is recorded in the audit log.\n", sub, created.Metadata.ID)
	fmt.Fprintln(stderr, "A running serendipd applies it within 30 seconds. Review and narrow it once access is restored.")
	return nil
}

// openExistingStore opens and migrates the store at path. It never creates
// one: a mistyped path must not "succeed" on an empty database nobody reads.
func openExistingStore(ctx context.Context, path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("store %s: %w", path, err)
	}
	db, err := sqlite.Open(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	if err := sqlite.Migrate(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return db, nil
}

// identityAccess is what a command here reaches the identity provider with.
type identityAccess struct {
	kubeconfig string
	// administrator and record are for making serendipd's credential there,
	// should it be missing.
	administrator string
	record        thunderid.CredentialRecorder
}

type peopleOpener func(ctx context.Context, a identityAccess) (identity.PeopleManager, error)

// runResetPassword is `serendipd break-glass reset-password`: for a forgotten
// password when nobody can make a link in Serendip, such as the only
// administrator's (spec 040 plan decision 11). It makes the same link as the
// console and prints it alone on stdout. Access to this machine is the
// permission, so none of core/policy's checks are asked.
func runResetPassword(ctx context.Context, args []string, stdout, stderr io.Writer, open peopleOpener) error {
	fs := flag.NewFlagSet("break-glass reset-password", flag.ContinueOnError)
	fs.SetOutput(stderr)
	username := fs.String("username", "", "the person's username at the identity provider")
	subject := fs.String("subject", "", "the person's ID (sub) at the identity provider")
	kubeconfig := fs.String("kubeconfig", os.Getenv("SERENDIP_KUBECONFIG"), "the cluster's kubeconfig")
	dbPath := fs.String("db", envOr("SERENDIP_DB_PATH", "serendip.db"), "serendipd's store file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if (*subject == "") == (*username == "") {
		return errors.New("give exactly one of --username or --subject")
	}
	if *kubeconfig == "" {
		return errors.New("the cluster's kubeconfig is needed: --kubeconfig or SERENDIP_KUBECONFIG")
	}
	db, err := openExistingStore(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(audit.WithInterface(audit.WithActor(ctx, breakGlassActor()), breakGlassInterface), 2*time.Minute)
	defer cancel()
	administrator, err := administratorName(ctx, db)
	if err != nil {
		return err
	}
	people, err := open(ctx, identityAccess{*kubeconfig, administrator, func(ctx context.Context, done bool) error {
		return sqlite.RecordIdentityCredential(ctx, db, thunderid.CredentialSecretName, done)
	}})
	if err != nil {
		return err
	}
	var person identity.Person
	if *subject != "" {
		person, err = people.GetPerson(ctx, *subject)
	} else {
		person, err = personNamed(ctx, people, *username)
	}
	if errors.Is(err, identity.ErrUnknownSubject) {
		return fmt.Errorf("the identity provider has nobody with the ID or username %q", *subject+*username)
	}
	if err != nil {
		return err
	}

	records := sqlite.NewDirectoryRecords(db, nil)
	removing, err := records.Removing(ctx)
	if err != nil {
		return err
	}
	if removing[resource.Scope{Kind: resource.KindPerson, ID: person.ID}] {
		return fmt.Errorf("%s is being removed", person.Username)
	}
	access, err := sqlite.NewStore[resource.PersonAccessSpec, resource.PersonAccessStatus](db, resource.KindPersonAccess).Get(ctx, person.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}

	// Noted and recorded first: the link may exist though its answer never came.
	if err := records.PasswordLinkMade(ctx, person.ID, time.Now().Add(api.PasswordLinkLife)); err != nil {
		return err
	}
	change := sqlite.DirectoryChange{Kind: resource.KindPerson, ID: person.ID, Name: person.Username, What: "passwordLink",
		Spec: resource.PersonEntry{Username: person.Username, Name: person.Name}}
	if err := records.Record(ctx, change, sqlite.ChangeStarted); err != nil {
		return err
	}
	link, err := people.PasswordLink(ctx, person.ID)
	state := sqlite.ChangeDone
	if err != nil {
		state = sqlite.ChangeFailed
	}
	// It's done, whatever becomes of ctx.
	rctx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	if rerr := records.Record(rctx, change, state); rerr != nil {
		fmt.Fprintf(stderr, "Activity says that this was started, not how it went: %v\n", rerr)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(stderr, "WARNING: break-glass: whoever opens this link chooses the password of %s. It works once, until %s, and ends any earlier link. This is recorded in the audit log.\n",
		person.Username, link.Expires.UTC().Format(time.RFC3339))
	fmt.Fprintln(stderr, "Until it's used, the old password still works.")
	if access.Spec.Blocked {
		fmt.Fprintf(stderr, "%s is blocked, and stays so: an Owner has to unblock them before they can use Serendip.\n", person.Username)
	}
	fmt.Fprintln(stdout, link.URL)
	return nil
}

// personNamed finds the one person with exactly this username.
func personNamed(ctx context.Context, people identity.PeopleManager, username string) (identity.Person, error) {
	for offset := 0; ; {
		page, err := people.ListPeople(ctx, username, identity.Page{Offset: offset, Limit: 100})
		if err != nil {
			return identity.Person{}, err
		}
		for _, p := range page.Items {
			if p.Username == username {
				return p, nil
			}
		}
		if offset += len(page.Items); len(page.Items) == 0 || offset >= page.Total {
			if page.Truncated {
				return identity.Person{}, fmt.Errorf("there are more people than can be searched, and %q isn't among the first: use --subject", username)
			}
			return identity.Person{}, identity.ErrUnknownSubject
		}
	}
}

func openPeople(ctx context.Context, a identityAccess) (identity.PeopleManager, error) {
	d, client, err := openIdentityProvider(a)
	if err != nil {
		return nil, err
	}
	issuer, err := d.InstalledIssuer(ctx)
	if err != nil {
		return nil, err
	}
	if issuer == "" {
		return nil, errors.New("the identity provider isn't installed yet")
	}
	return thunderid.NewDirectory(client, d.Credential(), issuer), nil
}

// administratorName is the first administrator's username, as setup has it.
func administratorName(ctx context.Context, db *sql.DB) (string, error) {
	setup, err := sqlite.Setup(ctx, db)
	if err != nil {
		return "", fmt.Errorf("read the administrator's name: %w", err)
	}
	if setup != nil && setup.Choices != nil && setup.Choices.AdminUsername != "" {
		return setup.Choices.AdminUsername, nil
	}
	return thunderid.AdminUsername, nil
}

func openIdentityProvider(a identityAccess) (*thunderid.Deployer, *kubernetes.Client, error) {
	cfg, err := kubernetes.LoadConfig(a.kubeconfig)
	if err != nil {
		return nil, nil, err
	}
	client, err := kubernetes.NewClient(cfg)
	if err != nil {
		return nil, nil, err
	}
	d, err := thunderid.NewDeployer(client, a.kubeconfig)
	if err != nil {
		return nil, nil, err
	}
	d.RecordCredential(a.record)
	return d, client, d.SetAdminUsername(a.administrator)
}

// identityPasswordEnv carries the administrator's password: a flag would
// leave it in the shell's history and the process list.
const identityPasswordEnv = "SERENDIP_IDENTITY_ADMIN_PASSWORD"

// runIdentityCredential is `serendipd break-glass identity-credential`: it
// makes serendipd's own credential in the identity provider with the
// administrator's current password, when that isn't the one from the install
// any more (spec 040 plan decision 1). A running serendipd uses it at its
// next sign-in there.
func runIdentityCredential(ctx context.Context, args []string, stdout, stderr io.Writer,
	make func(ctx context.Context, kubeconfig, username, password string, record thunderid.CredentialRecorder) (bool, error)) error {
	fs := flag.NewFlagSet("break-glass identity-credential", flag.ContinueOnError)
	fs.SetOutput(stderr)
	username := fs.String("username", "", "the identity provider's administrator (default: the one named at setup)")
	kubeconfig := fs.String("kubeconfig", os.Getenv("SERENDIP_KUBECONFIG"), "the cluster's kubeconfig")
	dbPath := fs.String("db", envOr("SERENDIP_DB_PATH", "serendip.db"), "serendipd's store file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *kubeconfig == "" {
		return errors.New("the cluster's kubeconfig is needed: --kubeconfig or SERENDIP_KUBECONFIG")
	}
	password := os.Getenv(identityPasswordEnv)
	if password == "" {
		return fmt.Errorf("put the administrator's current password in %s first, for example with: read -rs %s; export %s",
			identityPasswordEnv, identityPasswordEnv, identityPasswordEnv)
	}
	db, err := openExistingStore(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	if *username == "" {
		if *username, err = administratorName(ctx, db); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	made, err := make(ctx, *kubeconfig, *username, password, func(ctx context.Context, done bool) error {
		ctx = audit.WithInterface(audit.WithActor(ctx, breakGlassActor()), breakGlassInterface)
		return sqlite.RecordIdentityCredential(ctx, db, thunderid.CredentialSecretName, done)
	})
	if errors.Is(err, thunderid.ErrAdminPassword) {
		return fmt.Errorf("the identity provider refused %s with that password; give the current one, and --username if the administrator has another name", *username)
	}
	if err != nil {
		return err
	}
	if !made {
		fmt.Fprintln(stdout, "Serendip's credential already works; nothing changed")
		return nil
	}
	fmt.Fprintln(stdout, "Serendip has its own credential now, and doesn't need the administrator's password again")
	return nil
}

func makeIdentityCredential(ctx context.Context, kubeconfig, username, password string, record thunderid.CredentialRecorder) (bool, error) {
	d, _, err := openIdentityProvider(identityAccess{kubeconfig, username, record})
	if err != nil {
		return false, err
	}
	return d.MakeCredential(ctx, username, password)
}

// breakGlassActor names who ran the command, for the audit row: the user
// who invoked sudo, else the OS account. Host access is the trust root
// here, so this is a record, not a credential; the fixed "break-glass"
// prefix and interface are what identify the entry.
func breakGlassActor() string {
	name := os.Getenv("SUDO_USER")
	if name == "" {
		if u, err := user.Current(); err == nil {
			name = u.Username
		}
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	if len(name) > 64 {
		name = name[:64]
	}
	if name == "" {
		return "break-glass"
	}
	return "break-glass:" + name
}

// subjectOf resolves a username among the people who have signed in. It
// refuses a name that's unknown or shared, rather than guess whom to make
// Owner.
func subjectOf(ctx context.Context, reg *sqlite.PrincipalRegistry, username string) (string, error) {
	people, err := reg.List(ctx, resource.PrincipalPerson)
	if err != nil {
		return "", err
	}
	var found []string
	for _, p := range people {
		if p.DisplayName == username {
			found = append(found, p.ID)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("nobody named %q has signed in to serendipd; use --subject", username)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("%d people are named %q (%s); use --subject", len(found), username, strings.Join(found, ", "))
}
