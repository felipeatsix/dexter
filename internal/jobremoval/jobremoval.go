// Package jobremoval is the "remove scrape jobs" change: the Go version of
// the original dexter.sh recipe, run through the shared pipeline.
package jobremoval

import (
	"context"
	"strings"

	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/promcfg"
	"github.com/felipeatsix/dexter/internal/ui"
)

// Change removes whole scrape jobs.
type Change struct{ Jobs []string }

var (
	_ pipeline.Change   = Change{}
	_ pipeline.Selector = Change{}
)

// New returns the change that removes jobs.
func New(jobs []string) Change { return Change{Jobs: jobs} }

func (Change) Feature() string { return "remove-jobs" }

// Selection is the jobs to remove, stored in run.json for resume.
func (c Change) Selection() any { return c.Jobs }
func (Change) Title() string    { return "Remove jobs and clean whitespace" }

func (c Change) Items() []string {
	items := make([]string, len(c.Jobs))
	for i, j := range c.Jobs {
		items[i] = "remove job " + j
	}
	return items
}

func (c Change) Apply(_ context.Context, env *pipeline.Env, orig string) (string, error) {
	p := env.P
	updated, err := promcfg.RemoveJobs(orig, c.Jobs)
	if err != nil {
		return "", err
	}
	for _, j := range c.Jobs {
		p.RemovedJob(j)
	}
	p.OK("removed %d job(s)", len(c.Jobs))
	return updated, nil
}

func (c Change) Check(env *pipeline.Env, orig, updated string) bool {
	p := env.P
	v, err := promcfg.Verify(orig, updated, c.Jobs)
	if err != nil {
		p.Fail("could not compare configs: %v", err)
		return false
	}
	ok := true
	// Same as: diff <(yq '.scrape_configs[].job_name' orig) <(... new)
	p.Info("job names: %d before, %d after", len(v.BeforeJobs), len(v.AfterJobs))
	if v.JobsOK() {
		p.OK("exactly the selected jobs are gone")
	} else {
		ok = false
		if len(v.NotRemoved) > 0 {
			p.Fail("still present: %s", strings.Join(v.NotRemoved, ", "))
		}
		if len(v.Unrequested) > 0 {
			p.Fail("removed but not selected: %s", strings.Join(v.Unrequested, ", "))
		}
		if len(v.Added) > 0 {
			p.Fail("unexpected new jobs: %s", strings.Join(v.Added, ", "))
		}
	}
	// Same as: diff <(yq '.scrape_configs[] | select(not removed)' orig) <(yq '.scrape_configs[]' new)
	if v.RestUnchanged() {
		p.OK("all other %d jobs and all other settings are unchanged (compared as parsed YAML)", len(v.AfterJobs))
	} else {
		ok = false
		if len(v.ChangedJobs) > 0 {
			p.Fail("these jobs changed content: %s", strings.Join(v.ChangedJobs, ", "))
		}
		if v.OrderChanged {
			p.Fail("the remaining jobs are in a different order")
		}
		if len(v.ChangedKeys) > 0 {
			p.Fail("these top-level settings changed: %s", strings.Join(v.ChangedKeys, ", "))
		}
	}
	return ok
}

func (c Change) Summarize(p *ui.Printer) {
	for _, j := range c.Jobs {
		p.RemovedJob(j)
	}
}
