package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// cleanForwardBase is an object-only predicate. Its caller supplies a private,
// complete store with trusted configuration and exact, independently observed IDs.
func cleanForwardBase(ctx context.Context, dir, tested, previous, observed, tip string) (string, error) {
	for _, oid := range []string{tested, previous, observed, tip} {
		if !exactPublicationOID(tested, oid) {
			return "", errors.New("invalid publication commit ID")
		}
		kind, err := implementationGitOutput(ctx, dir, "cat-file", "-t", oid)
		if err != nil || kind != "commit\n" {
			return "", errors.Join(err, errors.New("publication object is not an exact commit"))
		}
	}
	ancestor := func(a, b string) error {
		if err := boundedImplementationGit(ctx, dir, io.Discard, "merge-base", "--is-ancestor", a, b); err != nil {
			return fmt.Errorf("publication history does not extend %s: %w", a, err)
		}
		return nil
	}
	if err := ancestor(tested, tip); err != nil {
		return "", err
	}
	if previous == tested && observed == tested {
		return "", nil
	}
	if err := ancestor(tested, observed); err != nil {
		return "", err
	}
	if err := ancestor(previous, observed); err != nil {
		return "", err
	}
	result, err := implementationGitOutput(ctx, dir, "merge-tree", "--write-tree", observed, tip)
	tree := strings.TrimSuffix(result, "\n")
	if err != nil || !exactPublicationOID(tested, tree) || result != tree+"\n" {
		return "", errors.Join(err, errors.New("base and outbound commit do not merge cleanly"))
	}
	kind, err := implementationGitOutput(ctx, dir, "cat-file", "-t", tree)
	if err != nil || kind != "tree\n" {
		return "", errors.Join(err, errors.New("missing merge result tree"))
	}
	return tree, nil
}

func exactPublicationOID(tested, oid string) bool {
	return len(oid) == len(tested) && revisionPattern.MatchString(oid) && strings.Trim(oid, "0") != ""
}

type baseReader interface {
	fetchBase(context.Context, planningGit, draftIntent) error
}

const proofRef = "refs/wranglr/observed-base"

func (hostContinuationRemote) fetchBase(ctx context.Context, scratch planningGit, d draftIntent) error {
	_, err := continuationGit(ctx, scratch, d, "-c", "fetch.fsckObjects=true", "fetch", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "--no-auto-maintenance", "--", d.PushEndpoint, d.BaseRef+":"+proofRef)
	return err
}

// Scratch sees the verified delivery objects read-only. Neither fetch nor
// merge-tree may install objects or refs in the collected delivery.
func withBaseObjects(ctx context.Context, store planningGit, remote baseReader, d draftIntent, live string, inspect func(string) error) error {
	dir, remove, err := hostTempDir("wranglr-base-")
	if err != nil {
		return err
	}
	defer remove()
	if err := boundedImplementationGit(ctx, dir, io.Discard, "init", "--bare", "--template=", "--object-format="+composeObjectFormat(live), "."); err != nil {
		return err
	}
	if strings.ContainsAny(store.dir, "\n\r") {
		return errors.New("invalid delivery object path")
	}
	if err := os.WriteFile(filepath.Join(dir, "objects", "info", "alternates"), []byte(filepath.Join(store.dir, "objects")+"\n"), 0600); err != nil {
		return err
	}
	if _, err := implementationGitOutput(ctx, dir, "cat-file", "-t", live); err != nil {
		if remote == nil {
			return errors.New("missing verified base objects")
		}
		if err := remote.fetchBase(ctx, planningGit{dir: dir, bare: true}, d); err != nil {
			return fmt.Errorf("acquire approved base: %w", err)
		}
		got, err := implementationGitOutput(ctx, dir, "rev-parse", "--verify", proofRef)
		if err != nil || got != live+"\n" {
			return errors.Join(err, errors.New("fetched base differs from observed ref"))
		}
	}
	shallow, err := implementationGitOutput(ctx, dir, "rev-parse", "--is-shallow-repository")
	if err != nil || shallow != "false\n" {
		return errors.Join(err, errors.New("incomplete base history"))
	}
	if err := boundedImplementationGit(ctx, dir, io.Discard, "fsck", "--strict", "--full", "--no-reflogs", "--no-dangling", live); err != nil {
		return err
	}
	return inspect(dir)
}

// Equality journals predate this field. Only equality with the tested base
// and the predecessor can be represented without a proof.
type publicationBaseProof struct {
	Previous     string `json:"previous"`
	Observed     string `json:"observed"`
	Tip          string `json:"tip"`
	Stage        string `json:"stage"`
	Tree         string `json:"merge_tree"`
	Response     string `json:"creation_base,omitempty"`
	ResponseTree string `json:"creation_merge_tree,omitempty"`
	Digest       string `json:"binding_sha256"`
}

func (i publicationIntent) baseDigest(o publicationObservation) string {
	p := *o.Proof
	p.Digest = ""
	o.Proof = &p
	return continuationDigest([]any{i.JobID, i.HandoffSHA256, i.Destination, i.Base, i.Old, i.New, i.StoreIdentity, o})
}

func (i publicationIntent) checkBaseProof(o publicationObservation, previous, stage string) error {
	live, p := o.Refs.GitBase, o.Proof
	if previous == i.Base && live == i.Base && p == nil {
		return nil
	}
	if p == nil || p.Previous != previous || p.Observed != live || p.Tip != i.New || p.Stage != stage ||
		!exactPublicationOID(i.Base, previous) || !exactPublicationOID(i.Base, live) || live == i.Base ||
		!exactPublicationOID(i.Base, p.Tree) || p.Digest != i.baseDigest(o) {
		return errors.New("missing or inconsistent forward base proof")
	}
	if stage == "create-after" {
		if !exactPublicationOID(i.Base, p.Response) || (p.Response == live || p.Response == previous) && p.ResponseTree != "" ||
			p.Response != live && p.Response != previous && !exactPublicationOID(i.Base, p.ResponseTree) {
			return errors.New("invalid draft creation response proof")
		}
	} else if p.Response != "" || p.ResponseTree != "" {
		return errors.New("unexpected draft creation response proof")
	}
	return nil
}

type publicationReadStage func() (publicationObservation, error)

// Admit a stage only after re-reading the same remote state after any
// acquisition or merge. The callback is always observation-only.
func (i publicationIntent) observeBase(ctx context.Context, store planningGit, remote baseReader, previous, stage, response string, read publicationReadStage) (publicationObservation, error) {
	o, err := read()
	if err != nil {
		return o, err
	}
	live := o.Refs.GitBase
	if !exactPublicationOID(i.Base, live) || !exactPublicationOID(i.Base, previous) ||
		stage == "create-after" && !exactPublicationOID(i.Base, response) {
		return o, errors.New("missing or malformed publication base")
	}
	if live == i.Base {
		if previous != live || response != "" && response != live {
			return o, errors.New("publication base rewound")
		}
		_, err = cleanForwardBase(ctx, store.dir, i.Base, previous, live, i.New)
		return o, err
	}
	p := publicationBaseProof{Previous: previous, Observed: live, Tip: i.New, Stage: stage, Response: response}
	err = withBaseObjects(ctx, store, remote, i.Destination, live, func(dir string) error {
		if response != "" && response != previous && response != live {
			tree, err := cleanForwardBase(ctx, dir, i.Base, previous, response, i.New)
			if err != nil {
				return err
			}
			p.ResponseTree = tree
			previous = response
		}
		tree, err := cleanForwardBase(ctx, dir, i.Base, previous, live, i.New)
		p.Tree = tree
		return err
	})
	if err != nil {
		return o, err
	}
	again, err := read()
	if err != nil || continuationDigest(again) != continuationDigest(o) {
		return o, errors.Join(err, errors.New("publication observation changed during base verification"))
	}
	o.Proof = &p
	p.Digest = i.baseDigest(o)
	return o, nil
}

func sameUnopenedRefs(a, b continuationObservation) bool {
	a.GitBase = b.GitBase
	return a == b
}
