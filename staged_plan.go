package main

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
)

type finalSelection []string

func (s *finalSelection) UnmarshalJSON(data []byte) error {
	var names []string
	if err := json.Unmarshal(data, &names); err != nil || len(names) == 0 {
		return errors.New("final_checks must be a nonempty array of registered names")
	}
	*s = names
	return nil
}

type validationStages struct {
	Cookbook string                `json:"cookbook_sha256"`
	Focused  []implementationCheck `json:"required_checks"`
	Final    []implementationCheck `json:"final_checks"`
}

func (p preparedPlan) stageDigest() string {
	if p.Stages == nil {
		return ""
	}
	return continuationDigest(p.Stages)
}

func (p preparedPlan) resolveStages(c cookbookConfig) (*validationStages, error) {
	if p.FinalChecks == nil {
		return nil, nil
	}
	if !p.supportsDraftRounds(c) || p.PublicationAuthorized || p.revalidationOnly() || len(p.RequiredChecks) == 0 || len(p.FinalChecks) == 0 {
		return nil, errors.New("staged validation requires Managed Compose implementation with focused reviews and two nonempty selections")
	}
	all, err := c.resolveImplementationChecks(slices.Concat(p.RequiredChecks, []string(p.FinalChecks)))
	if err != nil {
		return nil, err
	}
	if err := validateImplementationChecks(all); err != nil {
		return nil, err
	}
	return &validationStages{continuationDigest(p.Setup), all[:len(p.RequiredChecks)], all[len(p.RequiredChecks):]}, nil
}

func (p preparedPlan) checkStages(c cookbookConfig) error {
	want, err := p.resolveStages(c)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(want, p.Stages) {
		return errors.New("staged check selection or frozen cookbook changed")
	}
	return nil
}

func (p preparedPlan) checkStageRecord() error {
	if p.Stages == nil && p.FinalChecks == nil {
		return nil
	}
	if p.Stages == nil || p.FinalChecks == nil {
		return errors.New("missing staged validation binding")
	}
	enabled := true
	return p.checkStages(cookbookConfig{Version: jobAgreement, Runner: composeRunner, Implementation: &enabled, ImplementationReviews: true, ImplementationChecks: slices.Concat(p.Stages.Focused, p.Stages.Final)})
}

func (p preparedPlan) preDraftChecks(c cookbookConfig, focused []implementationCheck) error {
	if p.RequiredChecks == nil {
		return errors.New("private repair requires explicit required_checks")
	}
	if err := validateImplementationChecks(c.ImplementationChecks); err != nil {
		return err
	}
	if err := p.checkStages(c); err != nil {
		return err
	}
	return checkImplementationPlan(c, p.RequiredChecks, focused)
}

var historicalPreDraftPlan = []implementationCheck{
	{"offline-go", []string{"/usr/local/bin/wranglr-go-check", "probe"}, []int{}},
	{"status-collection", []string{"/usr/local/bin/wranglr-go-check", "status-collection"}, []int{}},
	{"plugin-check", []string{"/usr/local/bin/wranglr-plugin-check"}, []int{1}},
	{"check-cli", []string{"./scripts/check-cli-offline"}, []int{1}},
}

// Historical reviews described passing checks but only admitted Wranglr's
// four commands. Keep that restriction separate from ordinary draft authority.
func (p preparedPlan) checkReviewedPlan(policy preDraftPolicy, focused []implementationCheck) error {
	if policy == p.preDraftPolicy() {
		return nil
	}
	if policy != p.cappedPreDraftPolicy() && policy != p.legacyPreDraftPolicy() {
		return errors.New("unrecognized private repair policy")
	}
	if p.Stages == nil {
		if !reflect.DeepEqual(focused, historicalPreDraftPlan) {
			return errors.New("historical private repair requires the four frozen checks")
		}
		return nil
	}
	// Stage order is sealed independently. Only the legacy plan requires
	// the historical order across all four commands.
	union := slices.Concat(focused, p.Stages.Final)
	for _, required := range historicalPreDraftPlan {
		if !slices.ContainsFunc(union, func(check implementationCheck) bool {
			return reflect.DeepEqual(check, required)
		}) {
			return errors.New("missing or changed required pre-draft check")
		}
	}
	for _, check := range p.Stages.Final {
		if !slices.ContainsFunc(historicalPreDraftPlan, func(base implementationCheck) bool { return base.Name == check.Name }) {
			return errors.New("additional pre-draft checks must be focused")
		}
	}
	if !slices.Contains(p.FinalChecks, "check-cli") {
		return errors.New("pre-draft full suite must run at final inspection")
	}
	return nil
}
