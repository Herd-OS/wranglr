package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const draftPreparationFile = "draft-prepared.json"

type draftIntent struct {
	Repository   string `json:"repository"`
	PushEndpoint string `json:"push_endpoint"`
	Transport    string `json:"transport"`
	BaseRef      string `json:"base_ref"`
	TopicRef     string `json:"topic_ref"`
}

type draftReviewHash string

func (h *draftReviewHash) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil || !proposalDigest.MatchString(value) {
		return errors.New("draft_review_sha256 must be a lowercase hexadecimal SHA-256 digest")
	}
	*h = draftReviewHash(value)
	return nil
}

var draftRepository = regexp.MustCompile(`^([A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*)/([A-Za-z0-9-]+/[A-Za-z0-9_.-]+)$`)

func (d draftIntent) validate(brief planningBrief) error {
	parts := draftRepository.FindStringSubmatch(d.Repository)
	if parts == nil || strings.HasSuffix(d.Repository, "/.") || strings.HasSuffix(d.Repository, "/..") {
		return errors.New("draft_intent repository must identify GitHub as HOST/OWNER/REPO")
	}
	host, path := parts[1], parts[2]
	// Match literal endpoint forms without URL rewriting or normalization.
	endpoint := strings.TrimSuffix(d.PushEndpoint, ".git")
	switch {
	case d.Transport == "https" && endpoint == "https://"+d.Repository:
	case d.Transport == "ssh" && (endpoint == "git@"+host+":"+path || endpoint == "ssh://git@"+d.Repository):
	default:
		return errors.New("draft_intent push endpoint must directly name the repository using the specified nonsecret HTTPS or SSH transport")
	}
	if d.TopicRef != "refs/heads/"+brief.TopicBranch || !strings.HasPrefix(d.BaseRef, "refs/heads/") ||
		d.BaseRef == "refs/heads/" || d.BaseRef == d.TopicRef {
		return errors.New("draft_intent requires distinct full destination base and prepared topic refs")
	}
	return nil
}

func (p preparedPlan) checkDraftPreparation(dir string) error {
	if p.DraftIntent == nil {
		return requireAbsent(dir, draftPreparationFile)
	}
	var digest string
	if err := readJSON(dir, draftPreparationFile, &digest); err != nil {
		return fmt.Errorf("verify original draft preparation: %w", err)
	}
	if digest != preparedDigest(p) {
		return errors.New("draft preparation changed; prepare a fresh job for review")
	}
	return nil
}

// draftBaseRef inverts the named remote's local fetch mappings. A tracking
// ref can have a different name from the branch that populates it.
func (g planningGit) draftBaseRef(localRef, remote, branch string) (string, error) {
	if remote == "" {
		return localRef, nil
	}
	raw, err := g.output("config", "--null", "--get-all", "remote."+remote+".fetch")
	if gitExited(err, 1) {
		return "refs/heads/" + branch, nil
	}
	if err != nil {
		return "", err
	}
	var resolved string
	refspecs := strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
	for _, spec := range refspecs {
		source, dest, found := strings.Cut(strings.TrimPrefix(spec, "+"), ":")
		capture, matches := matchRefspec(dest, localRef)
		if !found || !matches {
			continue
		}
		candidate := strings.Replace(source, "*", capture, 1)
		if !strings.HasPrefix(candidate, "refs/heads/") || (resolved != "" && resolved != candidate) {
			return "", errors.New("draft_intent tracking base does not resolve to one remote heads ref")
		}
		resolved = candidate
	}
	for _, spec := range refspecs {
		if pattern, negative := strings.CutPrefix(spec, "^"); negative {
			if _, matches := matchRefspec(pattern, resolved); matches {
				return "", errors.New("draft_intent tracking base is excluded by the remote fetch mapping")
			}
		}
	}
	if _, err := g.output("check-ref-format", resolved); err != nil {
		return "", errors.New("draft_intent tracking base does not resolve to one valid remote heads ref")
	}
	return resolved, nil
}

func matchRefspec(pattern, ref string) (string, bool) {
	prefix, suffix, wildcard := strings.Cut(pattern, "*")
	if !wildcard {
		return "", pattern == ref
	}
	remainder, ok := strings.CutPrefix(ref, prefix)
	if !ok {
		return "", false
	}
	return strings.CutSuffix(remainder, suffix)
}

func (p preparedPlan) draftReviewDigest(binding proposalBinding) string {
	data, _ := json.Marshal(struct {
		PreparedSHA256 string          `json:"prepared_sha256"`
		Binding        proposalBinding `json:"binding"`
	}{preparedDigest(p), binding})
	return digestBytes(data)
}

// draftAuthority is for seals already validated by checkApproval. A nil
// intent with authority identifies a legacy seal requiring its original grant.
func (p approvedPlan) draftAuthority() (*draftIntent, bool) {
	if p.Approval.DraftReviewSHA256 != "" {
		return p.DraftIntent, true
	}
	return nil, p.PublicationAuthorized
}
