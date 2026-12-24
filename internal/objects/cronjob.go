package objects

import (
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // time zones without the system's tzdata

	"github.com/robfig/cron/v3"
)

func cronJobHint(obj map[string]any) string {
	spec := specOf(obj)
	hint := fmt.Sprint(spec["schedule"])
	if tz, _ := spec["timeZone"].(string); tz != "" {
		hint += " (" + tz + ")"
	}
	if s, _ := spec["suspend"].(bool); s {
		hint += " · suspended"
	}
	return hint
}

// NextRun returns when a CronJob with this schedule and time zone next runs
// after now. Without a time zone, the schedule runs in the controller's time
// zone, usually UTC, which is assumed here.
func NextRun(schedule, timeZone string, now time.Time) (time.Time, error) {
	if strings.Contains(schedule, "TZ=") {
		return time.Time{}, fmt.Errorf("schedule %q: set the time zone in spec.timeZone, not in the schedule", schedule)
	}
	sched, err := cron.ParseStandard(schedule)
	if err != nil {
		return time.Time{}, fmt.Errorf("schedule %q: %v", schedule, err)
	}
	loc := time.UTC
	if timeZone != "" {
		if loc, err = time.LoadLocation(timeZone); err != nil {
			return time.Time{}, fmt.Errorf("time zone %q: %v", timeZone, err)
		}
	}
	return sched.Next(now.In(loc)), nil
}

// kindProblems are the checks of one kind, beyond the YAML: a CronJob's
// schedule and time zone must parse.
func kindProblems(kind string, t map[string]any) []string {
	if kind != "cronjob" {
		return nil
	}
	spec, _ := t["spec"].(map[string]any)
	schedule, _ := spec["schedule"].(string)
	tz, _ := spec["timeZone"].(string)
	if _, err := NextRun(schedule, tz, time.Now()); err != nil {
		return []string{err.Error()}
	}
	return nil
}

// ValidateKind runs the checks of one kind on an edited text.
func ValidateKind(kind, text string) []string {
	t, err := tree(text)
	if err != nil {
		return nil // Validate reports it
	}
	return kindProblems(kind, t)
}
