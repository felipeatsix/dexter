// Package targetremoval is the "remove targets" change: it removes static
// targets from scrape jobs, with the relabel rules that applied only to them.
package targetremoval

import (
	"context"
	"strings"

	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/promcfg"
	"github.com/felipeatsix/dexter/internal/ui"
)

// Change removes static targets.
type Change struct{ Targets []promcfg.JobTarget }

var (
	_ pipeline.Change   = Change{}
	_ pipeline.Selector = Change{}
)

// New returns the change that removes targets.
func New(targets []promcfg.JobTarget) Change { return Change{Targets: targets} }

func (Change) Feature() string { return "remove-targets" }

// Selection is the targets to remove, stored in run.json for resume.
func (c Change) Selection() any { return c.Targets }
func (Change) Title() string    { return "Remove targets and clean whitespace" }

func (c Change) Items() []string {
	items := make([]string, len(c.Targets))
	for i, t := range c.Targets {
		items[i] = "remove target " + t.String()
	}
	return items
}

func (c Change) Apply(_ context.Context, env *pipeline.Env, orig string) (string, error) {
	p := env.P
	updated, rep, err := promcfg.RemoveTargets(orig, c.Targets)
	if err != nil {
		return "", err
	}
	for _, t := range c.Targets {
		p.RemovedJob(t.String())
	}
	p.OK("removed %d target(s)", len(c.Targets))
	if len(rep.RemovedRules) > 0 {
		p.Info("relabel rules that applied only to removed targets, removed too:")
		for _, r := range rep.RemovedRules {
			p.RemovedJob(r.Job + " › " + r.Desc)
		}
	}
	if rep.RemovedEntries > 0 {
		p.Info("%d static_configs entr(ies) left without targets removed, with their labels", rep.RemovedEntries)
	}
	for _, j := range rep.EmptyJobs {
		p.Warn("job %s has no targets left; it stays in the config but scrapes nothing (use \"remove scrape jobs\" to remove it)", j)
	}
	for _, j := range rep.SDJobs {
		p.Info("job %s also uses service discovery: its relabel rules are kept, as they may apply to discovered targets", j)
	}
	return updated, nil
}

func (c Change) Check(env *pipeline.Env, orig, updated string) bool {
	p := env.P
	v, err := promcfg.VerifyTargets(orig, updated, c.Targets)
	if err != nil {
		p.Fail("could not compare configs: %v", err)
		return false
	}
	p.Info("static targets: %d before, %d after", v.TargetsBefore, v.TargetsAfter)
	ok := true
	if v.JobsChanged {
		p.Fail("the list of jobs changed; only targets should go")
		ok = false
	}
	if len(v.NotRemoved) > 0 {
		p.Fail("still present: %s", strings.Join(v.NotRemoved, ", "))
		ok = false
	}
	for _, c := range v.ChangedJobs {
		p.Fail("%s", c)
		ok = false
	}
	if len(v.ChangedKeys) > 0 {
		p.Fail("these top-level settings changed: %s", strings.Join(v.ChangedKeys, ", "))
		ok = false
	}
	if ok {
		p.OK("exactly the selected targets are gone, plus only rules and entries that served them alone")
		p.OK("all other jobs, targets, labels and settings are unchanged (compared as parsed YAML)")
	}
	return ok
}

func (c Change) Summarize(p *ui.Printer) {
	for _, t := range c.Targets {
		p.RemovedJob(t.String())
	}
}
