package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/control"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/ids"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

// enroll connects this device to a server. Only a person can do it: an agent
// could otherwise choose a server with weaker policies.
func enroll(ctx context.Context, address, company string, useBrowser bool, out io.Writer) error {
	if err := (&keyboard{out: out}).isThere(); err != nil {
		return err
	}
	address, err := control.CheckAddress(address)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(company, "ten_") || !ids.Valid(company) || company == ids.LocalTenant {
		return errors.New("this is not the ID of a company. It starts with ten_")
	}
	folder, err := local.Folder()
	if err != nil {
		return err
	}
	files, err := local.Open(folder)
	if err != nil {
		return err
	}
	before := local.Server{}
	if files.Server != nil {
		before = *files.Server
		if before.Address != address || before.TenantID != company {
			return errors.New("this device belongs to another server already. Ask the person who manages Pharos")
		}
	}
	show := func(page string) error {
		if useBrowser {
			fmt.Fprintln(out, "Your browser opens now. Sign in there within 5 minutes.")
			return openBrowser(page)
		}
		fmt.Fprintf(out, "Open this address in a browser on this computer, and sign in within 5 minutes:\n%s\n", page)
		return nil
	}
	enrolled, err := control.Enroll(ctx, address, company, before.Key, show)
	if errors.Is(err, control.ErrUnknown) && before.Key != nil {
		// It was taken out, or somebody else enrolled it. It gets a new key, and so it
		// is a new device.
		fmt.Fprintln(out, "The old enrolment of this device does not count for you any more, so it gets a new one. Sign in once more.")
		enrolled, err = control.Enroll(ctx, address, company, nil, show)
	}
	if err != nil {
		return err
	}
	if err := local.Enroll(folder, enrolled.Server, enrolled.FingerprintKey); err != nil {
		return err
	}
	fmt.Fprintln(out, "Done. This device now sends what your agents do to your company, and gets its policies from there.")
	fmt.Fprintln(out, "Passwords and keys are removed before anything is sent. Events from before today's sign-in stay on this device.")
	fmt.Fprintln(out, "Stop Pharos and start it again now: pharos-edge run")
	return nil
}
