package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"
)

// What spec 040's commands print. Names and descriptions were typed by people,
// so they're cleaned of control characters.

// listed is a page of the identity provider's people or groups.
type listed[T any] struct {
	Items     []T  `json:"items"`
	Total     int  `json:"total"`
	Truncated bool `json:"truncated"`
}

// printListed prints a page as a table, or as it came when it isn't one.
func printListed[T any](body []byte, header string, row func(T) []string, out, errOut io.Writer) {
	var l listed[T]
	if json.Unmarshal(body, &l) != nil {
		printHuman(body, out)
		return
	}
	if len(l.Items) == 0 {
		fmt.Fprintln(out, "(none)")
	} else {
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, header)
		for _, it := range l.Items {
			cells := row(it)
			for i := range cells {
				cells[i] = clean(cells[i])
			}
			fmt.Fprintln(tw, strings.Join(cells, "\t"))
		}
		tw.Flush()
	}
	if len(l.Items) < l.Total {
		fmt.Fprintf(errOut, "%d of %d shown: --offset skips some, --limit shows up to 100.\n", len(l.Items), l.Total)
	}
	if l.Truncated {
		fmt.Fprintln(errOut, "There are more than could be searched: narrow it with --q.")
	}
}

func printPeople(body []byte, out, errOut io.Writer) {
	type person struct {
		ID, Username, Name, Email string
		Blocked, Removing         bool
		LastSeen                  *time.Time
	}
	printListed(body, "ID\tUSERNAME\tNAME\tEMAIL\tLAST SEEN\tSTATUS", func(p person) []string {
		seen, status := "never", ""
		if p.LastSeen != nil {
			seen = p.LastSeen.UTC().Format(time.RFC3339)
		}
		switch {
		case p.Removing:
			status = "being removed"
		case p.Blocked:
			status = "blocked"
		}
		return []string{p.ID, p.Username, p.Name, p.Email, seen, status}
	}, out, errOut)
}

func printGroups(body []byte, out, errOut io.Writer) {
	type group struct {
		ID, Name, Description     string
		ProviderManaged, Removing bool
	}
	printListed(body, "ID\tNAME\tDESCRIPTION\tSTATUS", func(g group) []string {
		status := ""
		switch {
		case g.Removing:
			status = "being removed"
		case g.ProviderManaged:
			status = "the identity provider's own"
		}
		return []string{g.ID, g.Name, g.Description, status}
	}, out, errOut)
}

type passwordLink struct {
	URL     string    `json:"url"`
	Expires time.Time `json:"expires"`
}

// print prints the link, the only time it's shown. It goes to out alone, so
// that it can be piped; what it is goes to errOut.
func (l passwordLink) print(out, errOut io.Writer) {
	fmt.Fprintf(errOut, "Their password link, shown only now. It works once, until %s. Whoever has it can sign in as them, so send it privately:\n", l.Expires.UTC().Format(time.RFC3339))
	fmt.Fprintln(out, clean(l.URL))
}

func printPasswordLink(body []byte, out, errOut io.Writer) {
	var l passwordLink
	if json.Unmarshal(body, &l) != nil || l.URL == "" {
		printHuman(body, out)
		return
	}
	l.print(out, errOut)
}

// added is the answer to adding a person.
type added struct {
	Person struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	} `json:"person"`
	PasswordLink *passwordLink `json:"passwordLink"`
	Problems     []struct {
		Step   string `json:"step"`
		ID     string `json:"id"`
		Detail string `json:"detail"`
	} `json:"problems"`
}

func printAdded(body []byte, out, errOut io.Writer) {
	var a added
	if json.Unmarshal(body, &a) != nil || a.Person.ID == "" {
		printHuman(body, out)
		return
	}
	fmt.Fprintf(errOut, "Added %s (%s).\n", clean(a.Person.Username), clean(a.Person.ID))
	for _, p := range a.Problems {
		what := "the password link"
		switch p.Step {
		case "role", "group":
			what = "the " + p.Step + " " + clean(p.ID)
		}
		fmt.Fprintf(errOut, "serendip: but not %s: %s\n", what, clean(p.Detail))
	}
	if a.PasswordLink != nil {
		a.PasswordLink.print(out, errOut)
	} else {
		fmt.Fprintf(errOut, "They have no password link yet. Make one with: serendip people password-link %s\n", clean(a.Person.ID))
	}
}

// addedCode is the exit code of adding a person: a script must notice that
// they were added without everything asked for.
func addedCode(body []byte) int {
	var a added
	if json.Unmarshal(body, &a) == nil && len(a.Problems) > 0 {
		return exitError
	}
	return exitOK
}

// printPasswordChanged says what a new password of one's own did to earlier
// sign-ins, this CLI's too.
func printPasswordChanged(body []byte, errOut io.Writer) {
	var a struct {
		SignedOut bool `json:"signedOut"`
	}
	if json.Unmarshal(body, &a) == nil && a.SignedOut {
		fmt.Fprintln(errOut, "Your password is changed, and you're signed out everywhere, here too. Sign in again with serendip login.")
		return
	}
	fmt.Fprintln(errOut, "Your password is changed, but your earlier sign-ins couldn't be ended. End them with serendip account sign-out.")
}
