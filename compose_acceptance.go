package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type composeAcceptance struct {
	Kit, ReadinessJob, ImplementationJob, Candidate, Decision string
}

func composeKitIdentity(setup verification) string {
	files := make([]fileIdentity, len(setup.Files))
	for i, file := range setup.Files {
		files[i] = fileIdentity{Path: file.Path, SHA256: file.SHA256, Mode: file.Mode}
	}
	data, _ := json.Marshal(files)
	return digestBytes(data)
}

func composeAcceptanceDir() (string, error) {
	state, err := xdgPath("XDG_STATE_HOME", ".local/state")
	if err != nil {
		return "", err
	}
	return canonicalPath(filepath.Join(state, "wranglr", "compose-acceptance"))
}

func checkComposeAcceptance(setup verification, brief planningBrief) error {
	if setup.Runner != composeRunner {
		if brief.ManagedComposeAcceptance {
			return errors.New("managed Compose acceptance requires the verified managed runner")
		}
		return nil
	}
	if brief.ManagedComposeAcceptance {
		if brief.PublicationAuthorized || brief.Repair != nil || len(brief.RequiredChecks) != 1 ||
			brief.Limits.ActiveSeconds == nil || *brief.Limits.ActiveSeconds != 600 {
			return errors.New("managed acceptance requires a 600-second sealed cap, one named check, and no publication or repair")
		}
		return nil
	}
	dir, err := composeAcceptanceDir()
	if err != nil {
		return err
	}
	kit := composeKitIdentity(setup)
	var evidence composeAcceptance
	if err := readJSON(dir, kit+".json", &evidence); err != nil || evidence.Kit != kit || evidence.ReadinessJob == evidence.ImplementationJob ||
		!strings.HasPrefix(evidence.ReadinessJob, "plan-") || !strings.HasPrefix(evidence.ImplementationJob, "plan-") ||
		!revisionPattern.MatchString(evidence.Candidate) || strings.TrimSpace(evidence.Decision) == "" {
		return errors.New("record separate managed Compose acceptance for this exact verified kit before a feature plan")
	}
	return nil
}

func (c cli) acceptCompose(ctx context.Context, implementationID, readinessID, decision string) error {
	if readinessID == implementationID || strings.TrimSpace(decision) == "" {
		return errors.New("provide separate verified readiness and implementation acceptance jobs and an explicit owner decision")
	}
	check := func(id string, implementation bool) (verification, jobOutcome, error) {
		dir, unlock, err := lockJob(id)
		if err != nil {
			return verification{}, jobOutcome{}, err
		}
		defer unlock()
		approved, err := readSealedJob(dir)
		if err != nil {
			return verification{}, jobOutcome{}, err
		}
		if approved.Setup.Runner != composeRunner || !approved.ManagedComposeAcceptance {
			return verification{}, jobOutcome{}, errors.New("acceptance requires a sealed inert managed Compose job")
		}
		if err := checkComposeAcceptance(approved.Setup, approved.planningBrief); err != nil {
			return verification{}, jobOutcome{}, err
		}
		expected := jobOutcome{jobRecordedOutcome: jobRecordedOutcome{JobID: id, EvidenceDir: filepath.Join(dir, jobAttemptDir)}}
		result, err := recoverJob(ctx, dir, expected, "status")
		if err != nil || result.Outcome != "ready" || result.CleanupPending || result.BoundaryState != "removed" {
			return verification{}, result, errors.Join(errors.New("acceptance requires verified readiness and cleanup evidence"), err)
		}
		if implementation {
			if result.Kind != "implementation" || result.Validation != "passed" || !revisionPattern.MatchString(result.Candidate) {
				return verification{}, result, errors.New("acceptance requires a verified candidate and passing literal check")
			}
		} else if result.Kind == "implementation" || result.NativeSessionID == "" {
			return verification{}, result, errors.New("acceptance requires a separate ordinary native readiness job")
		}
		return approved.Setup, result, nil
	}
	readiness, _, err := check(readinessID, false)
	if err != nil {
		return err
	}
	implementation, result, err := check(implementationID, true)
	if err != nil {
		return err
	}
	kit := composeKitIdentity(implementation)
	if composeKitIdentity(readiness) != kit {
		return errors.New("acceptance jobs must use the same frozen managed kit")
	}
	dir, err := composeAcceptanceDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	acceptance := composeAcceptance{kit, readinessID, implementationID, result.Candidate, decision}
	if err := saveJSON(dir, kit+".json", acceptance); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "Recorded owner-approved managed Compose acceptance for kit %s.\n", kit)
	return nil
}
