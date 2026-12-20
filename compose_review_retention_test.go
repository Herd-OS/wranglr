package main

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestManagedComposeReviewEnabledRetention(t *testing.T) {
	requireLinuxAMD64ReviewFixture(t)
	owner := t
	var f fixture
	var approved approvedPlan
	var restoreApproved, restoreWriter, restoreReview func(*testing.T)
	const interruptedReview = "retention-review-reap"

	for _, scenario := range []struct {
		name, reviewFault string
		dirty, unresolved bool
	}{
		{name: "automatic-pre-collection", dirty: true},
		{name: "explicit-pre-collection", dirty: true},
		{name: "collect-claimed-no-review", dirty: true},
		{name: "retention-container-legacy-mounts", dirty: true},
		{name: "completed-review"},
		{name: "review-proof-missing", reviewFault: "retention-review-reap", unresolved: true},
		{name: "review-proof-missing-container-gone", reviewFault: "retention-review-reap", unresolved: true},
		{name: "review-proof-corrupt", unresolved: true},
		{name: "review-turn-conflicting-executable-bind", reviewFault: "retention-review-reap", unresolved: true},
		{name: "review-probe-writable-view", reviewFault: "retention-review-reap", unresolved: true},
		{name: "reviewer-without-launch-claim", reviewFault: "retention-review-reap", unresolved: true},
		{name: "review-container-name-mismatch", reviewFault: "retention-review-reap", unresolved: true},
		{name: "review-container-action-mismatch", reviewFault: "retention-review-reap", unresolved: true},
		{name: "review-prepare-container-under-collector-claim", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-inspect-fails", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-inspect-malformed", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-malformed-id", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-unrecognized-name", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-unverified-writer-absent", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-retry-writer-removal", dirty: true, unresolved: true},
		{name: "retention-retry-verified-writer-absent", dirty: true, unresolved: true},
		{name: "retention-container-inspected-review-mount", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-inspected-review-bind", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-configured-review-bind", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-configured-review-target", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-configured-review-subpath", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-work-review-subpath", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-work-review-source", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-mount-configuration-absent", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-mount-inspection-absent", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-executable-provenance-absent", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-review-executable-bind", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-id-only", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-container-name-occupied", reviewFault: "retention-review-reap", unresolved: true},
		{name: "retention-project-label-survivor", reviewFault: "retention-review-reap", unresolved: true},
		{name: "daemon-binding-lost", dirty: true, unresolved: true},
		{name: "volume-missing", dirty: true, unresolved: true},
		{name: "volume-wrong-owner", dirty: true, unresolved: true},
		{name: "volume-disappears-after-container-removal", dirty: true, unresolved: true},
		{name: "volume-mountpoint-changed-after-container-removal", dirty: true, unresolved: true},
		{name: "owner-duplicate-retention-identity", dirty: true, unresolved: true},
		{name: "owner-unicode-alias-executable-source", dirty: true, unresolved: true},
		{name: "owner-replacement", dirty: true, unresolved: true},
		{name: "ordinary-destroy"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			if restoreApproved == nil {
				f, approved = newManagedReviewFixtureWithOwner(t, owner, "", "final", 60)
				restoreApproved = f.seedManagedCases(t, owner)
			}
			job := approved.directory()
			ownerDir, evidence := filepath.Join(job, "compose-owner"), filepath.Join(job, jobAttemptDir)
			volume := filepath.Join(ownerDir, "fake-volume")
			checkout := filepath.Join(volume, "checkout")
			view := filepath.Join(volume, filepath.Base(composeReviewView))
			login := filepath.Join(f.base, "isolated-native-login.json")
			markDirty := func() {
				for _, marker := range []string{"fixture-retention-dirty", "fixture-refresh-auth", "fixture-lost-after-turn"} {
					write(t, filepath.Join(job, marker), "", 0600)
				}
			}
			automatic := scenario.name == "automatic-pre-collection"
			switch {
			case scenario.name == "ordinary-destroy":
				restoreApproved(t)
			case automatic:
				restoreApproved(t)
				markDirty()
			case scenario.dirty:
				if restoreWriter == nil {
					restoreApproved(t)
					markDirty()
					seedReviewRetentionBoundary(t, approved, true, "")
					restoreWriter = f.seedManagedCases(t, owner)
				}
				restoreWriter(t)
			case scenario.reviewFault == interruptedReview:
				if restoreReview == nil {
					restoreApproved(t)
					write(t, filepath.Join(job, "fixture-review-fault"), interruptedReview, 0600)
					seedReviewRetentionBoundary(t, approved, false, interruptedReview)
					restoreReview = f.seedManagedCases(t, owner)
				}
				restoreReview(t)
			default:
				restoreApproved(t)
				write(t, filepath.Join(job, "fixture-review-fault"), scenario.reviewFault, 0600)
				seedReviewRetentionBoundary(t, approved, false, scenario.reviewFault)
			}

			if scenario.name == "ordinary-destroy" {
				out := runReviewRetentionCLI(t, 0, "run", approved.JobID, "--implement")
				if out.Outcome != "reviews_complete_no_findings" || out.BoundaryState != "removed" || out.CleanupPending {
					t.Fatalf("ordinary review destroy: %+v", out)
				}
				var cleanup jobCleanup
				fixtureOK(readJobJSON(job, jobCleanupFile, &cleanup))
				var receipt implementationDestroyed
				fixtureOK(readJSON(filepath.Join(evidence, cleanup.Receipt), "stopped.json", &receipt))
				if !cleanup.Confirmed || receipt != (implementationDestroyed{
					jobStopped: jobStopped{approved.JobID, true, true}, Mode: "implementation_destroy", Fenced: true, ReviewsRemoved: true,
				}) {
					t.Fatalf("invalid destroy receipt: %+v", receipt)
				}
				assertAbsent(t, volume)
				assertAbsent(t, filepath.Join(ownerDir, "volume.json"))
				assertReviewRetentionReaped(t, ownerDir, composeClaim{})
				return
			}

			var record jobExecution
			var out jobOutcome
			var before map[string]retentionFixtureFile
			attempt := filepath.Join(evidence, "implementation-1")
			stopPath := filepath.Join(attempt, "terminal-retain")
			name := reviewOperation(reviewPasses[0])
			var volumeObject composeDockerObject
			var unboundOwner composeOwner
			var resourceBytes map[string]string
			var unverifiedContainer string
			var unverifiedClaim composeClaim
			var originalVolumeClaim composeClaim
			var originalVolumeRoot, contradictoryJournal, rejectedOwnerKey string
			var inspectionEvidence *composeDockerObject
			var reviewBytes map[string]retentionFixtureFile
			containerOperations := filepath.Join(ownerDir, "fixture-retention-container-operations")
			malformedID := scenario.name == "retention-container-malformed-id"
			ownerKeyAlias := scenario.name == "owner-unicode-alias-executable-source"
			unverifiedWriterAbsent := scenario.name == "retention-unverified-writer-absent"
			retryAbsentWriter := scenario.name == "retention-retry-verified-writer-absent"
			missingReviewProof := scenario.name == "review-proof-missing-container-gone"
			volumeAbsent := scenario.name == "volume-missing" || scenario.name == "volume-disappears-after-container-removal"
			mountpointChanged := scenario.name == "volume-mountpoint-changed-after-container-removal"
			reviewerMountConflict := scenario.name == "review-turn-conflicting-executable-bind" || scenario.name == "review-probe-writable-view"
			missingReviewerClaim := scenario.name == "reviewer-without-launch-claim"
			workSourceConflict := scenario.name == "retention-container-work-review-source"
			identityMismatch := scenario.name == "review-container-name-mismatch" || scenario.name == "review-container-action-mismatch" ||
				scenario.name == "review-prepare-container-under-collector-claim"
			if automatic {
				out = runReviewRetentionCLI(t, 1, "run", approved.JobID, "--implement")
				fixtureOK(readJobJSON(job, jobRecordFile, &record))
				fixtureOK(readJSON(ownerDir, "fixture-retention-volume.json", &volumeObject))
			} else {
				fixtureOK(readJobJSON(job, jobRecordFile, &record))
				assertAbsent(t, filepath.Join(job, jobCleanupFile))
				assertAbsent(t, stopPath)
				var owner composeOwner
				fixtureOK(readJSON(ownerDir, composeJournal, &owner))
				if owner.Permanent {
					t.Fatal("seeded boundary was already fenced")
				}
				fixtureOK(readJSON(ownerDir, "volume.json", &volumeObject))
				before = snapshotRetentionCheckout(checkout)
				if scenario.reviewFault != "" {
					// Restore ordinary Docker responses before issuing the
					// independent preserve request.
					fixtureOK(os.Remove(filepath.Join(job, "fixture-review-fault")))
				}
				switch scenario.name {
				case "collect-claimed-no-review":
					owner.Claims["collect"] = true
					fixtureOK(saveJSON(ownerDir, composeJournal, owner))
				case "retention-container-legacy-mounts":
					var obj composeDockerObject
					fixtureOK(readJSON(ownerDir, "container.json", &obj))
					obj.HostConfig.Mounts = nil
					for _, mount := range obj.Mounts {
						switch mount.Type {
						case "volume":
							obj.HostConfig.Binds = append(obj.HostConfig.Binds, mount.Name+":"+mount.Destination+":rw,nocopy")
						case "bind":
							obj.HostConfig.Binds = append(obj.HostConfig.Binds, mount.Source+":"+mount.Destination+":ro")
						}
					}
					fixtureOK(saveJSON(ownerDir, "container.json", obj))
				case "review-proof-missing", "review-proof-missing-container-gone",
					"review-turn-conflicting-executable-bind", "review-probe-writable-view", "reviewer-without-launch-claim":
					if owner.Container.ReviewOperation != name || !owner.Claims[name] || owner.Claims[name+"-complete"] {
						t.Fatalf("expected a pending review claim: %+v", owner)
					}
					if missingReviewProof {
						// Model a previously qualified writer so only the
						// incomplete review proof can block this absent claim.
						owner.Container.Name = owner.Name + "-turn"
						owner.Container.ReviewOperation = ""
						owner.Container.RetentionIdentityVerified = true
						owner.RetentionVolumeRoot = volumeObject.Mountpoint
						fixtureOK(saveJSON(ownerDir, composeJournal, owner))
						fixtureOK(os.Remove(filepath.Join(ownerDir, "container.json")))
						reviewBytes = snapshotRetentionCheckout(view)
					} else {
						var obj composeDockerObject
						fixtureOK(readJSON(ownerDir, "container.json", &obj))
						action := composeReviewTurn
						if scenario.name == "review-probe-writable-view" {
							action = composeReviewProbe
							owner.Container.Name = owner.Name + "-" + action
							obj.Name, obj.Args[2], obj.Action = "/"+owner.Container.Name, action, action
							obj.HostConfig.NetworkMode = "none"
							for i, mount := range obj.Mounts {
								if mount.Destination == composeGuestAuth {
									obj.Mounts = append(obj.Mounts[:i], obj.Mounts[i+1:]...)
									break
								}
							}
							for i, mount := range obj.HostConfig.Mounts {
								if mount.Target == composeGuestAuth {
									obj.HostConfig.Mounts = append(obj.HostConfig.Mounts[:i], obj.HostConfig.Mounts[i+1:]...)
									break
								}
							}
						}
						engine := composeEngine{owner: owner, settings: composeSettings{AuthFile: login}}
						if obj.ID != owner.Container.ID || strings.TrimPrefix(obj.Name, "/") != owner.Container.Name {
							t.Fatal("fixture lost the acknowledged reviewer identity")
						}
						if err := engine.verifyContainerLaunch(obj.composeResource, action, true, volumeObject.Mountpoint); err != nil ||
							!obj.verifyRetentionMountConfiguration() || !engine.hasActiveReviewClaim(owner.Container.ReviewOperation) {
							t.Fatalf("reviewer fixture does not match its launch before mount mutation: %v", err)
						}
						switch scenario.name {
						case "review-turn-conflicting-executable-bind":
							source := filepath.Join(view, "checkout", "application.txt")
							for i := range obj.Mounts {
								if obj.Mounts[i].Destination == composeGuestBinary {
									obj.Mounts[i].Source = source
								}
							}
							for i := range obj.HostConfig.Mounts {
								if obj.HostConfig.Mounts[i].Target == composeGuestBinary {
									obj.HostConfig.Mounts[i].Source = source
								}
							}
						case "review-probe-writable-view":
							for i := range obj.Mounts {
								if obj.Mounts[i].Destination == composeReviewView {
									obj.Mounts[i].RW = true
								}
							}
							for i := range obj.HostConfig.Mounts {
								if obj.HostConfig.Mounts[i].Target == composeReviewView {
									obj.HostConfig.Mounts[i].ReadOnly = false
								}
							}
						case "reviewer-without-launch-claim":
							delete(owner.Claims, name)
						}
						if reviewerMountConflict || missingReviewerClaim {
							obj.State.Pid, obj.State.Status = 123, "running"
							inspectionEvidence = &obj
							reviewBytes = snapshotRetentionCheckout(view)
							write(t, containerOperations, "", 0600)
						}
						fixtureOK(saveJSON(ownerDir, composeJournal, owner))
						fixtureOK(saveJSON(ownerDir, "container.json", obj))
					}
					unverifiedClaim = owner.Container
				case "review-proof-corrupt":
					if !owner.Claims[name+"-complete"] {
						t.Fatal("review did not record its cleanup")
					}
					write(t, filepath.Join(attempt, name, managedReviewCleanupFile), "corrupt", 0600)
				case "review-container-name-mismatch", "review-container-action-mismatch", "review-prepare-container-under-collector-claim",
					"retention-container-malformed-id", "retention-container-unrecognized-name", "retention-unverified-writer-absent",
					"retention-container-inspected-review-mount", "retention-container-inspected-review-bind",
					"retention-container-configured-review-bind",
					"retention-container-configured-review-target", "retention-container-configured-review-subpath",
					"retention-container-work-review-subpath", "retention-container-work-review-source",
					"retention-container-mount-configuration-absent",
					"retention-container-mount-inspection-absent", "retention-container-executable-provenance-absent",
					"retention-container-review-executable-bind":
					if !owner.Claims[name] || owner.Claims[name+"-complete"] || owner.ReviewUncertain || !dockerID.MatchString(owner.Container.ID) {
						t.Fatalf("expected a pending review with an acknowledged container: %+v", owner)
					}
					delete(owner.Claims, name)
					for claim := range owner.Claims {
						if strings.HasPrefix(claim, "review-") {
							t.Fatalf("review claim %q would independently deny retention", claim)
						}
					}
					owner.Container.Name = owner.Name + "-turn"
					owner.Container.ReviewOperation = ""
					if malformedID || scenario.name == "retention-container-unrecognized-name" || unverifiedWriterAbsent {
						if !dockerID.MatchString(owner.Network.ID) {
							t.Fatalf("expected an acknowledged bridge: %+v", owner.Network)
						}
						if malformedID {
							owner.Container.ID = "invalid-container-id"
						} else if !unverifiedWriterAbsent {
							owner.Container.Name = owner.Name + "-review"
						}
						fixtureOK(os.Remove(filepath.Join(ownerDir, "container.json")))
						fixtureOK(os.RemoveAll(filepath.Join(ownerDir, "fake-tmpfs")))
						if unverifiedWriterAbsent {
							write(t, containerOperations, "", 0600)
						}
					} else {
						var obj composeDockerObject
						fixtureOK(readJSON(ownerDir, "container.json", &obj))
						if obj.ID != owner.Container.ID {
							t.Fatalf("expected the acknowledged container, got %q", obj.ID)
						}
						obj.Name, obj.Args[2] = "/"+owner.Container.Name, "turn"
						// Keep the model-turn binds and normalize each storage
						// observation except the one being tested.
						for i := range obj.Mounts {
							mount := &obj.Mounts[i]
							if mount.Destination != composeReviewView {
								continue
							}
							reviewer := *mount
							mount.Destination, mount.RW = composeWork, true
							if scenario.name == "retention-container-inspected-review-mount" {
								obj.Mounts = append(obj.Mounts, reviewer)
							} else if scenario.name == "retention-container-inspected-review-bind" {
								reviewer.Type, reviewer.Name = "bind", ""
								reviewer.Source, reviewer.Destination = filepath.Join(view, "checkout"), composeWork+"/alias"
								obj.Mounts = append(obj.Mounts, reviewer)
							}
							break
						}
						for i := range obj.HostConfig.Mounts {
							mount := &obj.HostConfig.Mounts[i]
							if mount.Target != composeReviewView {
								continue
							}
							mount.Target, mount.VolumeOptions.Subpath, mount.ReadOnly = composeWork, "", false
							alias := *mount
							switch scenario.name {
							case "retention-container-configured-review-target":
								alias.Target = composeReviewView
								obj.HostConfig.Mounts = append(obj.HostConfig.Mounts, alias)
							case "retention-container-configured-review-subpath":
								alias.Target = composeWork + "/alias"
								alias.VolumeOptions.Subpath = filepath.Base(composeReviewView)
								obj.HostConfig.Mounts = append(obj.HostConfig.Mounts, alias)
							case "retention-container-work-review-subpath":
								mount.VolumeOptions.Subpath = filepath.Base(composeReviewView)
							}
							break
						}
						if scenario.name == "retention-container-mount-inspection-absent" {
							obj.Mounts = nil
						}
						if scenario.name == "retention-container-configured-review-bind" {
							obj.HostConfig.Binds = append(obj.HostConfig.Binds, filepath.Join(view, "checkout")+":"+composeWork+"/alias:ro")
						}
						switch scenario.name {
						case "retention-container-work-review-source":
							engine := composeEngine{owner: owner, settings: composeSettings{AuthFile: login}}
							if err := engine.verifyContainerLaunch(obj.composeResource, "turn", true, volumeObject.Mountpoint); err != nil ||
								!obj.verifyRetentionMountConfiguration() {
								t.Fatalf("runtime source fixture does not otherwise match the writer launch: %v", err)
							}
							for i := range obj.Mounts {
								if obj.Mounts[i].Destination == composeWork {
									obj.Mounts[i].Source = filepath.Join(view, "checkout")
								}
							}
							obj.State.Pid, obj.State.Status = 123, "running"
							write(t, containerOperations, "", 0600)
						case "retention-container-mount-configuration-absent":
							obj.HostConfig.Mounts, obj.HostConfig.Binds = nil, nil
						case "retention-container-executable-provenance-absent":
							owner.Container.ExecutableSource = ""
						case "retention-container-review-executable-bind":
							source := filepath.Join(view, "checkout", "application.txt")
							for i := range obj.Mounts {
								if obj.Mounts[i].Destination == composeGuestBinary {
									obj.Mounts[i].Source = source
								}
							}
							for i := range obj.HostConfig.Mounts {
								if obj.HostConfig.Mounts[i].Target == composeGuestBinary {
									obj.HostConfig.Mounts[i].Source = source
								}
							}
							// Model a live container so retention must stop it
							// while preserving its contradictory mounts.
							obj.State.Pid, obj.State.Status = 123, "running"
						}
						if identityMismatch {
							// Collection and review preparation share the
							// offline whole-volume layout.
							owner.Container.Name = owner.Name + "-collect"
							obj.Name, obj.Args[2] = "/"+owner.Container.Name, "collect"
							if scenario.name != "review-container-action-mismatch" {
								obj.Name = "/" + owner.Name + "-" + composeReviewPrepare
							}
							if scenario.name != "review-container-name-mismatch" {
								obj.Args[2] = composeReviewPrepare
							}
							obj.Action, obj.HostConfig.NetworkMode = obj.Args[2], "none"
							for i, mount := range obj.Mounts {
								if mount.Destination == composeGuestAuth {
									obj.Mounts = append(obj.Mounts[:i], obj.Mounts[i+1:]...)
									break
								}
							}
							for i, mount := range obj.HostConfig.Mounts {
								if mount.Target == composeGuestAuth {
									obj.HostConfig.Mounts = append(obj.HostConfig.Mounts[:i], obj.HostConfig.Mounts[i+1:]...)
									break
								}
							}
							engine := composeEngine{owner: owner}
							if err := engine.verifyContainerMounts(obj.composeResource, "collect", true, volumeObject.Mountpoint); err != nil ||
								!obj.verifyRetentionMountConfiguration() {
								t.Fatalf("execution-identity fixture also has contradictory mounts: %v", err)
							}
							obj.State.Pid, obj.State.Status = 123, "running"
							write(t, containerOperations, "", 0600)
						}
						fixtureOK(saveJSON(ownerDir, "container.json", obj))
						inspectionEvidence = &obj
					}
					unverifiedClaim = owner.Container
					fixtureOK(saveJSON(ownerDir, composeJournal, owner))
					reviewBytes = snapshotRetentionCheckout(view)
				case "retention-container-inspect-fails", "retention-container-inspect-malformed",
					"retention-container-id-only", "retention-container-name-occupied", "retention-project-label-survivor":
					if !owner.Claims[name] || owner.Claims[name+"-complete"] || owner.Container.ID == "" {
						t.Fatalf("expected pending review with an acknowledged container: %+v", owner)
					}
					// Keep the reviewer view but remove the ordinary journal evidence
					// so the retry depends on the uncertainty persisted by the first stop.
					delete(owner.Claims, name)
					owner.Container.Name = owner.Name + "-turn"
					owner.Container.ReviewOperation = ""
					switch scenario.name {
					case "retention-container-id-only":
						owner.Container.Name = ""
					case "retention-container-name-occupied", "retention-project-label-survivor":
						var obj composeDockerObject
						fixtureOK(readJSON(ownerDir, "container.json", &obj))
						if scenario.name == "retention-container-name-occupied" {
							obj.Name = "/" + owner.Container.Name
							obj.ID = digestBytes([]byte("unacknowledged container"))
							obj.Config.Labels = nil
						} else {
							// A qualified absent writer isolates the unexpected label.
							owner.Container.RetentionIdentityVerified = true
							owner.RetentionVolumeRoot = volumeObject.Mountpoint
							obj.Name = "/" + owner.Name + "-other"
							obj.ID = digestBytes([]byte("differently named project container"))
							delete(obj.Config.Labels, composeOwnerLabel)
						}
						fixtureOK(saveJSON(ownerDir, "container.json", obj))
						write(t, containerOperations, "", 0600)
					default:
						write(t, filepath.Join(job, "fixture-review-fault"), scenario.name, 0600)
					}
					if scenario.name == "retention-container-inspect-malformed" {
						var bridge composeDockerObject
						fixtureOK(readJSON(ownerDir, "network.json", &bridge))
						bridge.Containers = map[string]json.RawMessage{owner.Container.ID: json.RawMessage(`{}`)}
						fixtureOK(saveJSON(ownerDir, "network.json", bridge))
					}
					fixtureOK(saveJSON(ownerDir, composeJournal, owner))
					unverifiedContainer = contents(t, filepath.Join(ownerDir, "container.json"))
					unverifiedClaim = owner.Container
					reviewBytes = snapshotRetentionCheckout(view)
				case "daemon-binding-lost":
					if owner.Daemon == "" || owner.Volume.ID == "" || owner.Network.ID == "" || owner.Container.ID == "" {
						t.Fatalf("expected a daemon and acknowledged resources: %+v", owner)
					}
					owner.Daemon = ""
					fixtureOK(saveJSON(ownerDir, composeJournal, owner))
					unboundOwner = owner
					resourceBytes = make(map[string]string)
					for _, file := range []string{"container.json", "network.json"} {
						resourceBytes[file] = contents(t, filepath.Join(ownerDir, file))
					}
				case "volume-missing", "volume-wrong-owner":
					if owner.Container.Name != owner.Name+"-turn" || !dockerID.MatchString(owner.Container.ID) {
						t.Fatalf("expected an acknowledged writer claim: %+v", owner.Container)
					}
					unverifiedClaim = owner.Container
					var obj composeDockerObject
					fixtureOK(readJSON(ownerDir, "container.json", &obj))
					inspectionEvidence = &obj
					if scenario.name == "volume-missing" {
						fixtureOK(os.RemoveAll(volume))
						fixtureOK(os.Remove(filepath.Join(ownerDir, "volume.json")))
					} else {
						foreign := volumeObject
						foreign.Labels = map[string]string{composeOwnerLabel: "foreign"}
						fixtureOK(saveJSON(ownerDir, "volume.json", foreign))
						volumeObject = foreign
					}
				case "volume-disappears-after-container-removal", "volume-mountpoint-changed-after-container-removal":
					unverifiedClaim, originalVolumeClaim = owner.Container, owner.Volume
					if !dockerID.MatchString(unverifiedClaim.ID) || originalVolumeClaim.Name != volumeObject.Name ||
						originalVolumeClaim.ID != volumeObject.Name {
						t.Fatalf("expected acknowledged writer and volume claims: %+v", owner)
					}
					unverifiedClaim.RetentionIdentityVerified = true
					if mountpointChanged {
						originalVolumeRoot = volumeObject.Mountpoint
						volumeObject.Mountpoint += "-suspect"
					}
					write(t, filepath.Join(job, "fixture-review-fault"), scenario.name, 0600)
				case "owner-duplicate-retention-identity", "owner-unicode-alias-executable-source":
					if owner.Container.Name != owner.Name+"-turn" || !dockerID.MatchString(owner.Container.ID) ||
						owner.Container.RetentionIdentityVerified || owner.ReviewUncertain {
						t.Fatalf("expected an unverified writer claim: %+v", owner.Container)
					}
					owner.RetentionVolumeRoot = volumeObject.Mountpoint
					if ownerKeyAlias {
						owner.Container.RetentionIdentityVerified = true
					}
					data, err := json.Marshal(owner)
					fixtureOK(err)
					var permissive composeOwner
					if ownerKeyAlias {
						source, err := json.Marshal(owner.Container.ExecutableSource)
						fixtureOK(err)
						contradictoryJournal = strings.Replace(string(data), `"ExecutableSource":`+string(source),
							`"ExecutableSource":"","Executable\u017fource":`+string(source), 1) + "\n"
						rejectedOwnerKey = "Executable\u017fource"
						// The ordinary job decoder accepts the alias and binds it to the canonical field.
						fixtureOK(decodeJobJSON([]byte(contradictoryJournal), &permissive))
						if contradictoryJournal == string(data)+"\n" {
							t.Fatal("fixture did not insert the conflicting executable source")
						}
					} else {
						contradictoryJournal = strings.Replace(string(data), `"Container":{`,
							`"Container":{"RetentionIdentityVerified":false,"RetentionIdentityVerified":true,`, 1) + "\n"
						rejectedOwnerKey = "RetentionIdentityVerified"
						owner.Container.RetentionIdentityVerified = true
						fixtureOK(json.Unmarshal([]byte(contradictoryJournal), &permissive))
					}
					if !reflect.DeepEqual(permissive, owner) {
						t.Fatal("fixture did not inject exactly the contradictory container proof")
					}
					write(t, filepath.Join(ownerDir, composeJournal), contradictoryJournal, 0600)
					fixtureOK(os.Remove(filepath.Join(ownerDir, "container.json")))
					resourceBytes = map[string]string{
						"network.json": contents(t, filepath.Join(ownerDir, "network.json")),
						"volume.json":  contents(t, filepath.Join(ownerDir, "volume.json")),
					}
				case "retention-retry-writer-removal", "retention-retry-verified-writer-absent":
					unverifiedClaim, originalVolumeClaim = owner.Container, owner.Volume
					if unverifiedClaim.RetentionIdentityVerified || !dockerID.MatchString(unverifiedClaim.ID) ||
						unverifiedClaim.Name != owner.Name+"-turn" || owner.ReviewUncertain {
						t.Fatalf("expected a writer awaiting its first retention inspection: %+v", owner)
					}
					unverifiedClaim.RetentionIdentityVerified = true
					write(t, filepath.Join(job, "fixture-review-fault"), "retention-container-remove-refused", 0600)
					write(t, containerOperations, "", 0600)
				case "owner-replacement":
					write(t, filepath.Join(ownerDir, ".owner-pending"), "uncertain", 0600)
				}
				trace := contents(t, filepath.Join(ownerDir, "docker-trace"))
				wantCode := 0
				if scenario.unresolved {
					wantCode = 1
				}
				out = runReviewRetentionCLI(t, wantCode, "stop", approved.JobID, "--preserve")
				preserved := runReviewRetentionCLI(t, wantCode, "status", approved.JobID)
				if out.Preservation == nil || preserved.Preservation == nil ||
					out.Preservation.State != preserved.Preservation.State ||
					out.Preservation.EvidenceDir != preserved.Preservation.EvidenceDir ||
					!scenario.unresolved && !reflect.DeepEqual(out.Preservation, preserved.Preservation) ||
					out.BoundaryState != preserved.BoundaryState || out.CleanupPending != preserved.CleanupPending {
					t.Fatalf("status does not re-read preservation: stop=%+v status=%+v", out, preserved)
				}
				stopPath = filepath.Join(out.Preservation.EvidenceDir, "stop")
				receipt := filepath.Join(out.Preservation.EvidenceDir, "receipt.json")
				if scenario.unresolved {
					if out.Preservation.State != "unresolved" {
						t.Fatalf("preservation was unexpectedly verified: %+v", out.Preservation)
					}
					assertAbsent(t, receipt)
				} else {
					if out.Preservation.State != "verified" || !out.Preservation.PermanentFence {
						t.Fatalf("preservation was not verified: %+v", out.Preservation)
					}
					var publication jobPreservationReceipt
					fixtureOK(readJSON(out.Preservation.EvidenceDir, "receipt.json", &publication))
				}
				if contents(t, filepath.Join(ownerDir, "docker-trace")) != trace {
					t.Fatal("preservation launched a guest")
				}
			}

			req := jobRequest{}
			fixtureOK(readJSON(stopPath, "invocation.json", &req))
			if !req.ReviewFence || req.Attempt != 1 || req.SessionID != "" || req.Implementation == nil ||
				(automatic && req.Implementation.Head != approved.CommitID) || (!automatic && *req.Implementation != (implementationDispatch{})) {
				t.Fatalf("wrong retention invocation: %+v, implementation %+v", req, req.Implementation)
			}
			wantReceipt := implementationRetained{
				JobID: approved.JobID, Mode: "implementation_retain", Attempt: 1, ClosedThrough: 1,
				PermanentlyFenced: new(true), Quiescent: true, ServicesGone: true, AuthGone: true,
				Removed: new(false), SandboxWork: new(true), ReviewsRemoved: true,
			}
			if scenario.unresolved {
				if out.BoundaryState != "unknown" || !out.CleanupPending {
					t.Fatalf("unresolved retention qualified the boundary: %+v", out)
				}
				assertAbsent(t, filepath.Join(stopPath, "stopped.json"))
			} else {
				if out.BoundaryState != "quiescent_retained" || out.CleanupPending {
					t.Fatalf("retention did not confirm the boundary: %+v", out)
				}
				var receipt implementationRetained
				fixtureOK(readJSON(stopPath, "stopped.json", &receipt))
				if !reflect.DeepEqual(receipt, wantReceipt) {
					t.Fatalf("wrong retention receipt: %+v", receipt)
				}
			}

			switch scenario.name {
			case "owner-replacement":
			case "owner-duplicate-retention-identity", "owner-unicode-alias-executable-source":
				assertRejection := func(attemptDir string) {
					artifacts, invocation, err := verifyImplementationInvocation(attemptDir, "stop", req)
					if err != nil || !invocation.Started || invocation.Exit == nil || *invocation.Exit <= 0 ||
						invocation.TimedOut || invocation.Interrupted {
						t.Fatalf("expected a started stop to reject the owner journal: %+v %v", invocation, err)
					}
					want := `duplicate JSON key "` + rejectedOwnerKey + `"`
					if contents(t, filepath.Join(ownerDir, composeJournal)) != contradictoryJournal ||
						!strings.Contains(contents(t, filepath.Join(artifacts, "stderr")), want) {
						t.Fatal("the duplicate owner key was normalized or accepted")
					}
					for file, original := range resourceBytes {
						if contents(t, filepath.Join(ownerDir, file)) != original {
							t.Fatalf("retention changed fixture resource %s", file)
						}
					}
					if !reflect.DeepEqual(before, snapshotRetentionCheckout(checkout)) {
						t.Fatal("retention changed the checkout or Git bytes")
					}
					assertAbsent(t, filepath.Join(ownerDir, "container.json"))
					assertAbsent(t, filepath.Join(attemptDir, "receipt.json"))
					assertAbsent(t, filepath.Join(artifacts, "stopped.json"))
				}
				assertRejection(out.Preservation.EvidenceDir)
				if ownerKeyAlias {
					retry := runReviewRetentionCLI(t, 1, "stop", approved.JobID, "--preserve")
					second := filepath.Join(evidence, jobPreservationDir, "attempt-2")
					if retry.Preservation == nil || retry.Preservation.EvidenceDir != second || retry.Preservation.State != "unresolved" ||
						retry.BoundaryState != "unknown" || !retry.CleanupPending {
						t.Fatalf("the second stop qualified the boundary: %+v", retry)
					}
					assertRejection(second)
				}
			case "retention-retry-writer-removal", "retention-retry-verified-writer-absent":
				var owner composeOwner
				fixtureOK(readJSON(ownerDir, composeJournal, &owner))
				var stopped composeDockerObject
				fixtureOK(readJSON(ownerDir, "container.json", &stopped))
				if !owner.Permanent || owner.ReviewUncertain || owner.Container != unverifiedClaim ||
					owner.Volume != originalVolumeClaim || owner.Network != (composeClaim{}) ||
					stopped.ID != unverifiedClaim.ID || !composeContainerQuiescent(stopped.composeResource) {
					t.Fatalf("cleanup failure lost verified writer ownership: owner=%+v state=%+v", owner, stopped.State)
				}
				assertAbsent(t, filepath.Join(ownerDir, "network.json"))
				tracePath := filepath.Join(ownerDir, "docker-trace")
				trace := contents(t, tracePath)
				wantOps := "stop " + unverifiedClaim.ID + "\nrm " + unverifiedClaim.ID + "\n"
				if contents(t, containerOperations) != wantOps ||
					!strings.Contains(contents(t, filepath.Join(stopPath, "stderr")), "Docker container failed") ||
					!reflect.DeepEqual(before, snapshotRetentionCheckout(checkout)) {
					t.Fatal("the first stop did not fail at removal with the stopped writer and its bytes intact")
				}
				fixtureOK(os.Remove(filepath.Join(job, "fixture-review-fault")))
				if retryAbsentWriter {
					fixtureOK(os.Remove(filepath.Join(ownerDir, "container.json")))
					fixtureOK(os.RemoveAll(filepath.Join(ownerDir, "fake-tmpfs")))
				} else {
					wantOps += "rm " + unverifiedClaim.ID + "\n"
				}
				retry := runReviewRetentionCLI(t, 0, "stop", approved.JobID, "--preserve")
				status := runReviewRetentionCLI(t, 0, "status", approved.JobID)
				second := filepath.Join(evidence, jobPreservationDir, "attempt-2")
				if retry.Preservation == nil || retry.Preservation.EvidenceDir != second ||
					retry.Preservation.State != "verified" || !retry.Preservation.PermanentFence ||
					retry.BoundaryState != "quiescent_retained" || retry.CleanupPending ||
					status.BoundaryState != retry.BoundaryState || status.CleanupPending ||
					!reflect.DeepEqual(status.Preservation, retry.Preservation) {
					t.Fatalf("the second stop did not publish verified retention: stop=%+v status=%+v", retry, status)
				}
				artifacts, invocation, err := verifyImplementationInvocation(second, "stop", req)
				if err != nil || !invocation.Started || invocation.Exit == nil || *invocation.Exit != 0 ||
					invocation.TimedOut || invocation.Interrupted {
					t.Fatalf("expected a started successful second stop: %+v %v", invocation, err)
				}
				var stoppedReceipt implementationRetained
				var publication jobPreservationReceipt
				fixtureOK(readJSON(artifacts, "stopped.json", &stoppedReceipt))
				fixtureOK(readJSON(second, "receipt.json", &publication))
				if !reflect.DeepEqual(stoppedReceipt, wantReceipt) || contents(t, tracePath) != trace ||
					contents(t, containerOperations) != wantOps {
					t.Fatal("retry produced the wrong receipt or performed unexpected container operations")
				}
				assertReviewRetentionReaped(t, ownerDir, composeClaim{})
				fixtureOK(readJSON(ownerDir, composeJournal, &owner))
				if owner.ReviewUncertain || owner.Volume != originalVolumeClaim {
					t.Fatalf("retry changed the verified volume claim or introduced uncertainty: %+v", owner)
				}
			case "volume-disappears-after-container-removal", "volume-mountpoint-changed-after-container-removal":
				assertReviewRetentionReaped(t, ownerDir, unverifiedClaim)
				var owner composeOwner
				fixtureOK(readJSON(ownerDir, composeJournal, &owner))
				want := "Docker volume failed"
				if mountpointChanged {
					want = "retained Compose volume mountpoint differs from its verified root"
					if owner.RetentionVolumeRoot != originalVolumeRoot {
						t.Fatalf("expected the original mountpoint pin after reaping: %+v", owner)
					}
				}
				if owner.ReviewUncertain || owner.Volume != originalVolumeClaim ||
					!strings.Contains(contents(t, filepath.Join(stopPath, "stderr")), want) {
					t.Fatalf("expected the final volume inspection to fail after reaping: %+v", owner)
				}
			case "volume-missing", "volume-wrong-owner":
				assertReviewRetentionCleanup(t, ownerDir, unverifiedClaim, inspectionEvidence)
				want := "cannot prove exact volume ownership"
				if scenario.name == "volume-missing" {
					want = "Docker volume failed"
				}
				if !strings.Contains(contents(t, filepath.Join(stopPath, "stderr")), want) {
					t.Fatalf("expected the failed volume proof to preserve the stopped container: %s", want)
				}
			case "daemon-binding-lost":
				var owner composeOwner
				fixtureOK(readJSON(ownerDir, composeJournal, &owner))
				if !reflect.DeepEqual(owner, unboundOwner) {
					t.Fatalf("retention changed the unbound owner: %+v", owner)
				}
				for file, original := range resourceBytes {
					if contents(t, filepath.Join(ownerDir, file)) != original {
						t.Fatalf("retention changed unbound resource %s", file)
					}
				}
			case "retention-container-inspect-fails", "retention-container-inspect-malformed",
				"retention-container-id-only", "retention-container-name-occupied", "retention-project-label-survivor":
				var owner composeOwner
				fixtureOK(readJSON(ownerDir, composeJournal, &owner))
				if !owner.Permanent || !owner.ReviewUncertain || owner.Container != unverifiedClaim {
					t.Fatalf("unverified container identity was lost: %+v", owner)
				}
				if got := contents(t, filepath.Join(ownerDir, "container.json")); got != unverifiedContainer {
					t.Fatal("preserve changed or removed the unverified container")
				}
				if scenario.name == "retention-container-inspect-malformed" {
					var bridge composeDockerObject
					fixtureOK(readJSON(ownerDir, "network.json", &bridge))
					if owner.Network.ID != bridge.ID || len(bridge.Containers) != 1 ||
						!strings.Contains(contents(t, filepath.Join(stopPath, "stderr")), "cannot verify an exact detached owner bridge") {
						t.Fatal("the first stop did not leave the attached bridge in place")
					}
					bridge.Containers = make(map[string]json.RawMessage)
					fixtureOK(saveJSON(ownerDir, "network.json", bridge))
				} else {
					if owner.Network != (composeClaim{}) {
						t.Fatalf("the first stop did not clear the detached bridge claim: %+v", owner.Network)
					}
					assertAbsent(t, filepath.Join(ownerDir, "network.json"))
				}
				if scenario.name == "retention-project-label-survivor" &&
					!strings.Contains(contents(t, filepath.Join(stopPath, "stderr")), "observed surviving Compose project containers") {
					t.Fatal("the first stop did not observe the project-labeled survivor")
				}
				if scenario.name == "retention-container-inspect-fails" &&
					!strings.Contains(contents(t, filepath.Join(stopPath, "stderr")), "Docker container failed") {
					t.Fatal("detached bridge cleanup lost the first stop's container error")
				}
				// Simulate independent container disappearance while leaving the
				// review view intact. A fresh stop must remember the uncertainty.
				fixtureOK(os.Remove(filepath.Join(ownerDir, "container.json")))
				fixtureOK(os.RemoveAll(filepath.Join(ownerDir, "fake-tmpfs")))
			default:
				assertReviewRetentionCleanup(t, ownerDir, unverifiedClaim, inspectionEvidence)
			}
			if reviewBytes != nil || mountpointChanged {
				var owner composeOwner
				fixtureOK(readJSON(ownerDir, composeJournal, &owner))
				if wantUncertain := !missingReviewProof && !mountpointChanged; owner.ReviewUncertain != wantUncertain {
					t.Fatalf("unexpected container uncertainty for %s: %+v", scenario.name, owner)
				}
				if reviewBytes != nil && !reflect.DeepEqual(reviewBytes, snapshotRetentionCheckout(view)) ||
					!reflect.DeepEqual(before, snapshotRetentionCheckout(checkout)) {
					t.Fatal("the first stop changed the review view or authoritative checkout and Git bytes")
				}
				root := filepath.Join(evidence, jobPreservationDir)
				first, second := filepath.Join(root, "attempt-1"), filepath.Join(root, "attempt-2")
				tracePath := filepath.Join(ownerDir, "docker-trace")
				trace := contents(t, tracePath)
				retry := runReviewRetentionCLI(t, 1, "stop", approved.JobID, "--preserve")
				status := runReviewRetentionCLI(t, 1, "status", approved.JobID)
				for i, result := range []jobOutcome{out, retry, status} {
					wantPath := second
					if i == 0 {
						wantPath = first
					}
					if result.Preservation == nil || result.Preservation.State != "unresolved" ||
						result.Preservation.EvidenceDir != wantPath || result.BoundaryState != "unknown" || !result.CleanupPending {
						t.Fatalf("preservation did not report the unresolved attempt %s: %+v", wantPath, result)
					}
				}
				for _, attemptDir := range []string{first, second} {
					assertAbsent(t, filepath.Join(attemptDir, "receipt.json"))
					assertAbsent(t, filepath.Join(attemptDir, "stop", "stopped.json"))
					_, invocation, err := verifyImplementationInvocation(attemptDir, "stop", req)
					if err != nil || !invocation.Started || invocation.Exit == nil || *invocation.Exit <= 0 ||
						invocation.TimedOut || invocation.Interrupted || invocation.WallMilliseconds <= 0 {
						t.Fatalf("expected a started stop with a recorded nonzero normal exit in %s: %+v %v", attemptDir, invocation, err)
					}
				}
				refusal := "managed review container identity or cleanup remains unresolved"
				if malformedID {
					refusal = "cannot reconcile malformed acknowledged container ID"
				} else if inspectionEvidence != nil {
					refusal = "managed review container inspection evidence remains unresolved"
				} else if missingReviewProof {
					refusal = "unresolved retained managed review claim"
				} else if mountpointChanged {
					refusal = "retained Compose volume mountpoint differs from its verified root"
				}
				if malformedID || inspectionEvidence != nil || missingReviewProof || unverifiedWriterAbsent || mountpointChanged {
					for _, attemptDir := range []string{first, second} {
						if !strings.Contains(contents(t, filepath.Join(attemptDir, "stop", "stderr")), refusal) {
							t.Fatalf("stop did not reach the expected refusal in %s", attemptDir)
						}
					}
				} else if !strings.Contains(contents(t, filepath.Join(second, "stop", "stderr")), refusal) {
					t.Fatal("the second stop did not reach the persisted review uncertainty refusal")
				}
				assertReviewRetentionCleanup(t, ownerDir, unverifiedClaim, inspectionEvidence)
				if (identityMismatch || reviewerMountConflict || missingReviewerClaim || workSourceConflict) &&
					contents(t, containerOperations) != "stop "+unverifiedClaim.ID+"\n" {
					t.Fatalf("expected only a stop of the exact inspected container: %s", contents(t, containerOperations))
				}
				if contents(t, tracePath) != trace {
					t.Fatal("the second stop launched a guest")
				}
				if (unverifiedWriterAbsent || scenario.name == "retention-container-name-occupied" ||
					scenario.name == "retention-project-label-survivor") &&
					contents(t, containerOperations) != "" {
					t.Fatalf("preserve attempted to stop or remove an unacknowledged container: %s", contents(t, containerOperations))
				}
				if reviewBytes != nil && !reflect.DeepEqual(reviewBytes, snapshotRetentionCheckout(view)) {
					t.Fatal("preservation changed the surviving review view")
				}
				if mountpointChanged {
					fixtureOK(readJSON(ownerDir, composeJournal, &owner))
					if owner.RetentionVolumeRoot != originalVolumeRoot || owner.Volume != originalVolumeClaim || owner.ReviewUncertain {
						t.Fatalf("the retry changed the original mountpoint pin or volume claim: %+v", owner)
					}
				} else if unverifiedWriterAbsent {
					fixtureOK(readJSON(ownerDir, composeJournal, &owner))
					if owner.RetentionVolumeRoot != "" {
						t.Fatal("absence of an unverified writer was used to establish a volume mountpoint pin")
					}
				}
			}
			if contents(t, login) != composeFixtureAuth {
				t.Fatal("retention changed the owner-provisioned login")
			}
			if volumeAbsent {
				assertAbsent(t, volume)
				assertAbsent(t, filepath.Join(ownerDir, "volume.json"))
			} else {
				var surviving composeDockerObject
				fixtureOK(readJSON(ownerDir, "volume.json", &surviving))
				if !reflect.DeepEqual(volumeObject, surviving) {
					t.Fatal("retention replaced or changed the volume")
				}
				if scenario.dirty {
					fixtureOK(readJSON(ownerDir, "fixture-retention-snapshot.json", &before))
				}
				if !reflect.DeepEqual(before, snapshotRetentionCheckout(checkout)) {
					t.Fatal("retention changed the checkout or Git bytes")
				}
			}
			if scenario.dirty && !volumeAbsent {
				if got := git(t, checkout, "show", ":application.txt"); got != "staged\x00bytes\n" {
					t.Fatalf("wrong staged bytes: %q", got)
				}
				for file, want := range map[string]string{
					"application.txt": "unstaged\x00bytes\n", "retained-untracked": "untracked\x00bytes", "retained.ignored": "ignored\x00bytes",
				} {
					if got := contents(t, filepath.Join(checkout, file)); got != want {
						t.Fatalf("%s = %q, want %q", file, got, want)
					}
				}
				git(t, checkout, "check-ignore", "--", "retained.ignored")
				trace := contents(t, filepath.Join(ownerDir, "docker-trace"))
				if strings.Count(trace, "native turn\n") != 1 || strings.Contains(trace, "launch collect") ||
					strings.Contains(trace, "launch check") || strings.Contains(trace, "launch review-") {
					t.Fatalf("pre-collection fixture dispatched extra work: %s", trace)
				}
			}
			if scenario.reviewFault != "" {
				if _, err := os.Stat(view); err != nil {
					t.Fatalf("unresolved review did not leave a disposable view: %v", err)
				}
				assertAbsent(t, filepath.Join(attempt, name, managedReviewCleanupFile))
			} else {
				assertAbsent(t, view)
			}
			switch scenario.name {
			case "explicit-pre-collection":
				assertReviewRetentionLaunchFenced(t, record, ownerDir, "turn")
			case "review-proof-missing":
				assertReviewRetentionLaunchFenced(t, record, ownerDir, name)
			}
		})
	}
}

func assertReviewRetentionCleanup(t *testing.T, dir string, claim composeClaim, inspectionEvidence *composeDockerObject) {
	t.Helper()
	if inspectionEvidence == nil {
		assertReviewRetentionReaped(t, dir, claim)
		return
	}
	var owner composeOwner
	fixtureOK(readJSON(dir, composeJournal, &owner))
	claim.ReviewInspectionConflict = true
	if !owner.Permanent || !owner.ReviewUncertain || owner.Container != claim || owner.Network != (composeClaim{}) {
		t.Fatalf("contradictory container claim or detached bridge state was lost: %+v", owner)
	}
	assertAbsent(t, filepath.Join(dir, "network.json"))
	var stopped composeDockerObject
	fixtureOK(readJSON(dir, "container.json", &stopped))
	if stopped.ID != claim.ID || !composeContainerQuiescent(stopped.composeResource) ||
		stopped.Name != inspectionEvidence.Name || stopped.Path != inspectionEvidence.Path ||
		!reflect.DeepEqual(stopped.Args, inspectionEvidence.Args) ||
		!reflect.DeepEqual(stopped.Mounts, inspectionEvidence.Mounts) ||
		!reflect.DeepEqual(stopped.HostConfig, inspectionEvidence.HostConfig) {
		t.Fatal("the exact stopped container no longer provides the original inspection evidence")
	}
}

// Run the real wrapper stages up to the controller's terminal action. The
// persisted job and boundary are then available to a separate stop command.
func seedReviewRetentionBoundary(t *testing.T, a approvedPlan, dirty bool, reviewFault string) {
	t.Helper()
	ctx, job := t.Context(), a.directory()
	evidence := filepath.Join(job, jobAttemptDir)
	_, book, err := admitJob(job)
	fixtureOK(err)
	checks, err := book.Config.resolveImplementationChecks(a.RequiredChecks)
	fixtureOK(err)
	fixtureOK(os.Mkdir(evidence, 0700))
	inputs, role, err := stageImplementationInputs(ctx, job, evidence, a, book, checks)
	fixtureOK(err)
	gitVersion, err := checkGit()
	fixtureOK(err)
	record := newJobExecution(jobOutcome{jobRecordedOutcome: jobRecordedOutcome{JobID: a.JobID, EvidenceDir: evidence}}, a, inputs, gitVersion)
	record.Version, record.Outcome, record.Stage, record.CleanupPending = implementationRecordVersion, "pending", "prepare", true
	record.Implementation = &implementationExecution{
		ReviewsEnabled: true, HandoffSHA256: handoffDigest(a), Role: role, Checks: checks, Attempts: []implementationAttempt{{}},
	}
	fixtureOK(record.claimImplementationAttempt(1))
	fixtureOK(record.save(job))
	_, _, err = record.prepareImplementation(ctx, a, inputs)
	fixtureOK(err)
	step, outcome, err := record.runImplementationAttempt(ctx, job, a, inputs, "")
	switch {
	case dirty:
		if step != "turn" || err == nil {
			t.Fatalf("expected interrupted writer, got %s %s %v", step, outcome, err)
		}
	case reviewFault != "":
		if step != "review" || err == nil {
			t.Fatalf("expected interrupted review, got %s %s %v", step, outcome, err)
		}
	default:
		if outcome != "reviews_complete_no_findings" || err != nil {
			t.Fatalf("expected completed reviews, got %s %s %v", step, outcome, err)
		}
	}
}

func assertReviewRetentionReaped(t *testing.T, dir string, claim composeClaim) {
	t.Helper()
	var owner composeOwner
	fixtureOK(readJSON(dir, composeJournal, &owner))
	if !owner.Permanent || owner.Container != claim || owner.Network != (composeClaim{}) {
		t.Fatalf("owner was not permanently fenced and reaped: %+v", owner)
	}
	for _, name := range []string{"container.json", "network.json", "fake-tmpfs", "fake-volume/codex"} {
		assertAbsent(t, filepath.Join(dir, name))
	}
	homes, err := filepath.Glob(filepath.Join(dir, "fake-tmpfs-*"))
	fixtureOK(err)
	if len(homes) != 0 {
		t.Fatalf("review private homes survived: %v", homes)
	}
}

func assertReviewRetentionLaunchFenced(t *testing.T, record jobExecution, ownerDir, phase string) {
	t.Helper()
	book := fixtureValue(record.frozenCookbook(true))
	capture := filepath.Join(record.implementationAttemptDir(1), phase)
	var req jobRequest
	fixtureOK(readJSON(capture, "invocation.json", &req))
	var owner composeOwner
	fixtureOK(readJSON(ownerDir, composeJournal, &owner))
	if !owner.Permanent {
		t.Fatalf("expected a permanently closed owner: %+v", owner)
	}
	assertAbsent(t, filepath.Join(ownerDir, "container.json"))
	// Restore the disposable attempt to its pre-launch reservation. Use the
	// canonical capture path and vary only the permanent fence in the owner.
	delete(owner.Claims, phase)
	delete(owner.Claims, phase+"-complete")
	owner.Container = composeClaim{}
	owner.ReviewUncertain = false
	fixtureOK(saveJSON(ownerDir, composeJournal, owner))
	fixtureOK(os.RemoveAll(capture))
	if phase == "turn" {
		fixtureOK(os.Remove(filepath.Join(filepath.Dir(ownerDir), "fixture-lost-after-turn")))
		volume := filepath.Join(ownerDir, "fake-volume")
		fixtureOK(os.RemoveAll(filepath.Join(volume, ".runner", "captured", "writer")))
		checkout := filepath.Join(volume, "checkout")
		git(t, checkout, "reset", "--hard", req.executionStart())
		for _, file := range []string{"retained-untracked", "retained.ignored"} {
			fixtureOK(os.Remove(filepath.Join(checkout, file)))
		}
	} else {
		fixtureOK(os.RemoveAll(filepath.Join(ownerDir, "fake-volume", filepath.Base(composeReviewView))))
	}
	tracePath := filepath.Join(ownerDir, "docker-trace")
	trace := contents(t, tracePath)
	invoke := func() (string, jobProcessStatus, error) {
		return book.invokeJobOperation(t.Context(), recipeOperation{"turn", book.Config.Turn}, operationTimeout, req, capture)
	}
	want := "managed Compose launch is closed"
	if phase != "turn" {
		want = "managed review does not match the owned writer attempt"
	}
	dir, status, err := invoke()
	if err == nil || !status.Started || !strings.Contains(contents(t, filepath.Join(dir, "stderr")), want) {
		t.Fatalf("delayed %s did not reach the ownership fence: %v", phase, err)
	}
	if contents(t, tracePath) != trace {
		t.Fatal("delayed request launched a guest")
	}
	fixtureOK(os.RemoveAll(capture))
	owner.Permanent = false
	fixtureOK(saveJSON(ownerDir, composeJournal, owner))
	dir, status, err = invoke()
	launched := "launch " + phase + "\n"
	if phase != "turn" {
		launched = "launch " + composeReviewTurn + "\n"
	}
	if !status.Started || !strings.Contains(strings.TrimPrefix(contents(t, tracePath), trace), launched) {
		t.Fatalf("unfenced %s control did not admit the launch: %v %s", phase, err, contents(t, filepath.Join(dir, "stderr")))
	}
	if err != nil {
		t.Fatalf("unfenced %s could not complete: %v %s\n%s", phase, err, contents(t, filepath.Join(dir, "stderr")), contents(t, tracePath))
	}
}

func runReviewRetentionCLI(t *testing.T, wantCode int, args ...string) jobOutcome {
	t.Helper()
	out, stderr, code := callManagedCLI(append([]string{"job"}, args...)...)
	var result jobOutcome
	if err := json.Unmarshal([]byte(out), &result); err != nil || code != wantCode {
		t.Fatalf("%v: wanted exit %d, got %d: %s %s (%v)", args, wantCode, code, out, stderr, err)
	}
	return result
}

type retentionFixtureFile struct {
	Mode fs.FileMode
	Hash string
}

func snapshotRetentionCheckout(checkout string) map[string]retentionFixtureFile {
	files := make(map[string]retentionFixtureFile)
	fixtureOK(filepath.WalkDir(checkout, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := fixtureValue(filepath.Rel(checkout, path))
		file := retentionFixtureFile{Mode: fixtureValue(entry.Info()).Mode()}
		if !entry.IsDir() {
			file.Hash = digestBytes(fixtureValue(os.ReadFile(path)))
		}
		files[name] = file
		return nil
	}))
	return files
}
