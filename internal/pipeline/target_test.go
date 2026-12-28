package pipeline

import (
	"errors"
	"testing"
)

func TestJSONPatchConflict(t *testing.T) {
	for msg, want := range map[string]bool{
		// What a real API server (1.38) answers when a test operation fails.
		"kubectl: The request is invalid: the server rejected our request due to an error in our request": true,
		// What the fake kubectl says.
		"kubectl: The request is invalid: testing value /spec/type failed: test failed": true,
		// A value the API server rejects: running dexter again would not help.
		`kubectl: The Service "api" is invalid: spec.ports[0].port: Invalid value: 0: must be between 1 and 65535, inclusive`: false,
		// A value of the wrong type: the answer quotes the whole object.
		`kubectl: The request is invalid: patch: Invalid value: "{\"image\":\"api:latest\",\"failureThreshold\":3}": json: cannot unmarshal string into Go value`: false,
	} {
		for name, target := range map[string]target{"workload": &workloadTarget{}, "object": &objectTarget{}} {
			if got := target.conflict(errors.New(msg)); got != want {
				t.Errorf("%s: conflict(%q) = %v, want %v", name, msg, got, want)
			}
		}
	}
}
