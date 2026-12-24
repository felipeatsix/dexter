package pipeline

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/felipeatsix/dexter/internal/workload"
)

// MetaFile is the machine-readable record of a run, inside its folder.
const MetaFile = "run.json"

// Status is where a run stands, stored in run.json.
type Status string

const (
	// StatusPending is a run under way, or one you saved before its patch.
	// "Resume a pending run" continues it.
	StatusPending Status = "pending"
	// StatusApplied is a run whose patch is live. "Rollback a previous run"
	// can undo it.
	StatusApplied Status = "applied"
	// StatusAborted is a run that stopped before its patch: a no, Ctrl+C or a
	// failed step. Plain `dexter clean` deletes it.
	StatusAborted Status = "aborted"
)

// RunMeta describes one run. It is written to run.json when the run starts
// (status pending) and updated when it is applied or aborted.
type RunMeta struct {
	Version   int       `json:"version"`
	Feature   string    `json:"feature"`
	Started   time.Time `json:"started"`
	Context   string    `json:"context"`
	Namespace string    `json:"namespace"`
	ConfigMap string    `json:"configmap,omitempty"`
	Key       string    `json:"key,omitempty"`
	// Workload, like deployment/api, and Container name what an
	// edit-resources run changes, instead of ConfigMap and Key.
	Workload  string `json:"workload,omitempty"`
	Container string `json:"container,omitempty"`
	// Resource, like service/api, names the object a generic edit (feature
	// edit-object) changes.
	Resource              string   `json:"resource,omitempty"`
	Items                 []string `json:"items"`
	ResourceVersionBefore string   `json:"resourceVersionBefore"`
	ResourceVersionAfter  string   `json:"resourceVersionAfter,omitempty"`
	Status                Status   `json:"status"`
	RestoredFrom          string   `json:"restoredFrom,omitempty"`
	// Selection is what the feature needs to redo the change on resume, such
	// as the jobs or targets picked; see Selector.
	Selection json.RawMessage `json:"selection,omitempty"`
	// Resumed lists when the run was resumed.
	Resumed []time.Time `json:"resumed,omitempty"`
	// BeforeFile and AfterFile name the key's content (or the container's
	// resources) before and after the change, inside the run folder.
	BeforeFile string `json:"beforeFile,omitempty"`
	AfterFile  string `json:"afterFile,omitempty"`
	// AppliedFile, for a generic edit, is what the object holds after the
	// patch: the edit with the defaults the API server fills in, as the dry
	// run returned it.
	AppliedFile string `json:"appliedFile,omitempty"`
	// Restarts lists the workloads step 9 found in need of a restart, and
	// what happened to each; for an edit-resources run, the rollout of its
	// workload.
	Restarts []Restart `json:"restarts,omitempty"`

	// Dir is the run folder; not stored.
	Dir string `json:"-"`
}

// Restart is one workload that needed a restart after the patch.
type Restart struct {
	Workload string `json:"workload"` // like deployment/api
	// Result is rolled-out, failed, declined, printed or manual.
	Result string `json:"result"`
}

// Name is the run folder's base name, its timestamp.
func (m RunMeta) Name() string { return filepath.Base(m.Dir) }

// Object names what the run changed: namespace/configmap, or
// namespace/kind/name for a workload.
func (m RunMeta) Object() string {
	switch {
	case m.Workload != "":
		return m.Namespace + "/" + m.Workload
	case m.Resource != "":
		return m.Namespace + "/" + m.Resource
	}
	return m.Namespace + "/" + m.ConfigMap
}

// Field names the text the run changed: the data key, or the resources of a
// container.
func (m RunMeta) Field() string {
	switch {
	case m.Workload != "":
		return SectionsOf(m.ContainerSections(), m.Container)
	case m.Resource != "":
		return "the spec, labels and annotations of " + m.Resource
	}
	return m.Key
}

// Restorable reports whether the run was applied and left a rollback patch.
func (m RunMeta) Restorable() bool {
	if m.Status != StatusApplied {
		return false
	}
	_, err := os.Stat(filepath.Join(m.Dir, "rollback-patch.json"))
	return err == nil
}

// ListRuns returns the runs under baseDir, newest first. Folders that are
// not named after a run's start time, or have no readable run.json, are
// skipped.
func ListRuns(baseDir string) ([]RunMeta, error) {
	entries, err := os.ReadDir(baseDir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var runs []RunMeta
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		started, err := time.ParseInLocation(DirLayout, e.Name(), time.Local)
		if err != nil {
			continue
		}
		dir := filepath.Join(baseDir, e.Name())
		m, ok := readMeta(dir)
		if !ok {
			continue
		}
		m.Dir = dir
		if m.Started.IsZero() {
			m.Started = started
		}
		runs = append(runs, m)
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].Started.After(runs[j].Started) })
	return runs, nil
}

// ReadRun reads the run in dir.
func ReadRun(dir string) (RunMeta, error) {
	b, err := os.ReadFile(filepath.Join(dir, MetaFile))
	if err != nil {
		return RunMeta{}, err
	}
	var m RunMeta
	if err := json.Unmarshal(b, &m); err != nil {
		return RunMeta{}, fmt.Errorf("reading %s: %w", filepath.Join(dir, MetaFile), err)
	}
	m.Dir = dir
	return m, nil
}

// MarkAborted sets a run's status to aborted in its run.json, so plain
// `dexter clean` deletes it. Only a pending run can be aborted: an applied
// run must stay restorable.
func MarkAborted(m RunMeta) error {
	if m.Status != StatusPending {
		return fmt.Errorf("run %s is %s, not pending: only a pending run can be aborted", m.Name(), statusName(m.Status))
	}
	m.Status = StatusAborted
	return writeRun(m)
}

func writeRun(m RunMeta) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(m.Dir, MetaFile), data, 0o600)
}

// statusName is a status for messages; old runs have none.
func statusName(s Status) string {
	if s == "" {
		return "without a status"
	}
	return string(s)
}

func readMeta(dir string) (RunMeta, bool) {
	var m RunMeta
	b, err := os.ReadFile(filepath.Join(dir, MetaFile))
	if err != nil {
		return m, false
	}
	return m, json.Unmarshal(b, &m) == nil
}

// ContainerSections are the sections of a container a workload run edits:
// resources for an "edit resources" run (the feature "edit a container"
// replaced), else those its before file holds.
func (m RunMeta) ContainerSections() []string {
	if m.Workload == "" {
		return nil
	}
	if m.Feature == "edit-resources" {
		return []string{"resources"}
	}
	if b, err := os.ReadFile(filepath.Join(m.Dir, m.BeforeFile)); err == nil {
		if s := workload.SectionsOf(string(b)); len(s) > 0 {
			return s
		}
	}
	var s []string
	_ = json.Unmarshal(m.Selection, &s)
	return s
}

// RollbackContent reads the content a run's rollback puts back: the key's
// content in its rollback patch, or for a workload the container's resources
// before the run.
func RollbackContent(m RunMeta) (string, error) {
	if m.Workload != "" || m.Resource != "" {
		if m.BeforeFile == "" {
			return "", os.ErrNotExist
		}
		b, err := os.ReadFile(filepath.Join(m.Dir, m.BeforeFile))
		return string(b), err
	}
	b, err := os.ReadFile(filepath.Join(m.Dir, "rollback-patch.json"))
	if err != nil {
		return "", err
	}
	var patch struct {
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal(b, &patch); err != nil {
		return "", err
	}
	content, ok := patch.Data[m.Key]
	if !ok {
		return "", os.ErrNotExist
	}
	return content, nil
}

// AppliedContent reads the content a run applied: for a generic edit, with
// the defaults the API server filled in.
func AppliedContent(m RunMeta) (string, error) {
	if m.AppliedFile != "" {
		b, err := os.ReadFile(filepath.Join(m.Dir, m.AppliedFile))
		return string(b), err
	}
	if m.AfterFile == "" {
		return "", os.ErrNotExist
	}
	b, err := os.ReadFile(filepath.Join(m.Dir, m.AfterFile))
	return string(b), err
}
