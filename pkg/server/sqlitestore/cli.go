package sqlitestore

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
	"github.com/branchwall/branchwall/pkg/server"
)

// TokenCommand implements `branchwall-server token`: it creates the person if
// needed and a new token for them, and prints the token once. It lets a first
// agent join without the settings page. It works while the server runs (the
// server picks the new person up on the token's first use).
//
//	branchwall-server token --person alex [--name Alex] [--color '#4fb3ff'] [--label laptop] [--data ./data]
func TokenCommand(args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("branchwall-server token", flag.ContinueOnError)
	fs.SetOutput(stderr)
	defData := getenv("BRANCHWALL_DATA")
	if defData == "" {
		defData = "./data"
	}
	data := fs.String("data", defData, "data directory (BRANCHWALL_DATA)")
	person := fs.String("person", "", "person id, [a-z0-9-]{1,32} (required)")
	name := fs.String("name", "", "display name; required when the person is new, updates it otherwise")
	color := fs.String("color", "", `helmet colour "#rrggbb"; default #4fb3ff for a new person`)
	label := fs.String("label", "cli", "label for the token, e.g. the machine name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if !server.ValidPersonID(*person) {
		return errors.New("--person must be 1 to 32 of a-z, 0-9 and -")
	}
	st, err := Open(*data)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx := server.WithWorkspace(context.Background(), server.DefaultWorkspace)
	now := time.Now()
	people, err := st.People(ctx)
	if err != nil {
		return err
	}
	var cur *server.PersonInfo
	for i := range people {
		if people[i].ID == *person {
			cur = &people[i]
		}
	}
	n, c := strings.TrimSpace(protocol.StripInvisible(*name)), strings.ToLower(*color)
	if cur == nil {
		if n == "" {
			return fmt.Errorf("person %q is new: give --name", *person)
		}
		if c == "" {
			c = "#4fb3ff"
		}
	} else {
		if n == "" {
			n = cur.Name
		}
		if c == "" {
			c = cur.Color
		}
	}
	if err := server.ValidatePerson(n, c); err != nil {
		return err
	}
	if cur == nil || n != cur.Name || c != cur.Color {
		if err := st.UpsertPerson(ctx, *person, n, c, now); err != nil {
			return err
		}
	}
	id, tok, err := st.CreateToken(ctx, *person, *label, now)
	if err != nil {
		return err
	}
	fmt.Fprintf(stderr, "Created token %s for %s (%s). It is shown once:\n", id, *person, n)
	fmt.Fprintln(stdout, tok)
	return nil
}
