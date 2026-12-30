package cloud

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/analyse"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/contracts"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/decision"
	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/local"
)

const (
	loadTime   = 2 * time.Second
	policyTime = 15 * time.Second // between two looks for new policies
	againTime  = time.Second      // the same, while a company has none
)

// rules are the policies, the settings and the stops of a company that count now. They
// never change. New ones take their place in one step.
type rules struct {
	engine   *decision.Engine
	analyser *analyse.Analyser
	version  int64
	settings contracts.Settings // path_labels holds only the rules for files
	places   places             // the other label rules
	stops    []stop             // only used while the database is away
}

type companies struct {
	lock sync.Mutex
	all  map[string]*company
}

type company struct {
	id    string
	lock  sync.Mutex // one question to the database at a time
	now   *rules
	bad   int64 // the newest bundle that could not be used
	asked time.Time
}

func (c *Core) company(tenant string) *company {
	c.companies.lock.Lock()
	defer c.companies.lock.Unlock()
	one := c.companies.all[tenant]
	if one == nil {
		one = &company{id: tenant}
		c.companies.all[tenant] = one
	}
	return one
}

// rules returns what counts for a company. Only the first request waits for it.
func (c *Core) rules(ctx context.Context, tenant string) (*rules, error) {
	one := c.company(tenant)
	one.lock.Lock()
	defer one.lock.Unlock()
	if one.now == nil && c.clock().Sub(one.asked) >= againTime {
		c.load(ctx, one)
	}
	if one.now == nil {
		return nil, ErrNoPolicies
	}
	return one.now, nil
}

// known returns the rules without asking the database.
func (c *Core) known(tenant string) *rules {
	one := c.company(tenant)
	one.lock.Lock()
	defer one.lock.Unlock()
	return one.now
}

// refresh looks for new policies and stops of all companies.
func (c *Core) refresh(ctx context.Context) {
	c.companies.lock.Lock()
	var all []*company
	for _, one := range c.companies.all {
		all = append(all, one)
	}
	c.companies.lock.Unlock()
	for _, one := range all {
		// Requests use the old rules while the database is asked.
		one.lock.Lock()
		copied := company{id: one.id, now: one.now, bad: one.bad}
		one.lock.Unlock()
		c.load(ctx, &copied)
		one.lock.Lock()
		if one.now == nil || copied.now != nil && copied.now.version >= one.now.version {
			one.now, one.bad = copied.now, copied.bad
		}
		one.lock.Unlock()
	}
}

// load replaces the rules when there are better ones. A bundle that cannot be used
// never takes the place of a good one.
func (c *Core) load(ctx context.Context, one *company) {
	one.asked = c.clock()
	limited, cancel := context.WithTimeout(ctx, loadTime)
	defer cancel()
	version := int64(0)
	if one.now != nil {
		version = one.now.version
	}
	found, err := c.store.Bundles(limited, one.id, max(version, one.bad))
	if err != nil {
		c.log.Error("the policies of a company cannot be read", "company", one.id, "error", err)
		return
	}
	var next *rules
	for _, bundle := range found {
		if next, err = c.open(one.id, bundle, version); err == nil {
			break
		}
		next = nil
		one.bad = max(one.bad, bundle.version)
		// The reason can quote a policy.
		c.log.Error("the policies of a company were refused, so nothing changes", "company", one.id, "bundle_version", bundle.version)
	}
	stops, err := c.store.Stops(limited, one.id)
	if err != nil {
		c.log.Error("the stops of a company cannot be read", "company", one.id, "error", err)
	}
	switch {
	case next != nil:
		c.log.Info("new policies are in use", "company", one.id, "bundle_version", next.version)
	case one.now == nil:
		return
	default:
		copied := *one.now
		next = &copied
	}
	if err == nil {
		next.stops = stops
	} else if one.now != nil {
		next.stops = one.now.stops
	}
	one.now = next
}

// open checks the signature, the company and every policy of a bundle.
func (c *Core) open(tenant string, bundle storedBundle, newerThan int64) (*rules, error) {
	checked, err := local.Server{TenantID: tenant, SigningKeys: c.keys}.CheckBundle([]byte(bundle.envelope), newerThan)
	if err != nil {
		return nil, err
	}
	return makeRules(checked.Policies, checked.Settings, checked.BundleVersion)
}

func makeRules(policies []contracts.Policy, settings contracts.Settings, version int64) (*rules, error) {
	engine, err := decision.New(policies)
	if err != nil {
		return nil, err
	}
	settings, others := splitRules(settings)
	// The places of Pharos itself are on the computers of people, and not here.
	return &rules{engine: engine, analyser: analyse.New(settings, analyse.Own{}), version: version, settings: settings, places: others}, nil
}

func keyTexts(keys []ed25519.PublicKey) []string {
	var texts []string
	for _, key := range keys {
		texts = append(texts, base64.StdEncoding.EncodeToString(key))
	}
	return texts
}

// describes says whether the settings say what a tool of an MCP server does.
func (r *rules) describes(server, tool string) bool {
	return slices.ContainsFunc(r.settings.MCPTools, func(one contracts.MCPTool) bool { return one.Server == server && one.Tool == tool })
}

// sensitivity returns the label of a file from what the vendor found in it.
func (r *rules) sensitivity(result string, labelIDs []string) []string {
	var labels []string
	switch result {
	case "found":
		for _, one := range r.settings.SensitivityLabels {
			if slices.ContainsFunc(labelIDs, func(id string) bool { return strings.EqualFold(id, one.LabelID) }) {
				labels = append(labels, one.Label)
			}
		}
	case "", "not_applicable":
	default:
		if one := r.settings.UnreadFiles; one != nil {
			labels = append(labels, *one)
		}
	}
	return union(labels, nil)
}
