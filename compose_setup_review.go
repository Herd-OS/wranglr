package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const (
	composeReviewRecord  = "compose-preview.json"
	composeInstallIntent = "compose-install.json"
	composeInstallPrefix = ".compose-install-"
)

type composeDirectoryID struct {
	Device, Inode uint64
	Mode          os.FileMode
}

func composeDirID(info os.FileInfo) composeDirectoryID {
	stat := info.Sys().(*syscall.Stat_t)
	return composeDirectoryID{uint64(stat.Dev), uint64(stat.Ino), info.Mode()}
}

type composeSetupReview struct {
	ID, Revision, Token, Destination, Backup string
	Stage, OldDirectory                      composeDirectoryID
	OldFiles                                 []fileIdentity
	SpecDir                                  string `json:",omitempty"`
}

type composeSetupInstall struct {
	Review    composeSetupReview
	Installed bool
}

func (p project) inspectComposeDestination(ctx context.Context, attempt setupAttempt) (directory composeDirectoryID, files []fileIdentity, err error) {
	if err := requireAbsent(filepath.Dir(attempt.Personal), filepath.Base(attempt.Personal)); err == nil {
		return directory, nil, nil
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("occupied personal destination %q does not match an intact verified managed kit; inspect it and use explicit repair or review: %w", attempt.Personal, err)
		}
	}()
	var record verification
	if err := readJSON(p.state, "verified.json", &record); err != nil {
		return directory, nil, err
	}
	kit, err := p.inspectSavedManagedKit(ctx, record, attempt.Personal, attempt.ManagedAuth)
	if err != nil {
		return directory, nil, err
	}
	return kit.directory, kit.files, nil
}

// An installed kit is checked against its saved identities, not the templates
// bundled with the executable that is replacing it.
func (p project) inspectSavedManagedKit(ctx context.Context, record verification, destination, auth string) (*managedUpgrade, error) {
	if !record.hasBoundManagedRunner() || record.Root != p.root || record.Cookbook != destination {
		return nil, errors.New("no matching personal managed verification")
	}
	root, err := openComposePreview(destination)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	if err := checkComposeInventory(root); err != nil {
		return nil, err
	}
	var files []fileIdentity
	for _, name := range []string{"cookbook.md", "wranglr.toml", composeSettingsFile, composeTemplateFile, composeEntry} {
		file, err := identifyInputFile(ctx, root, name, nil)
		if err != nil {
			return nil, err
		}
		if file.Target != filepath.Join(destination, name) {
			return nil, fmt.Errorf("old managed file %q must be direct", name)
		}
		files = append(files, file)
	}
	if !matchComposeFiles(files, record.Files) || !composeDirectoryMatches(destination, info) {
		return nil, errors.New("installed directory, inventory, bytes or modes changed during inspection")
	}
	raw, err := readBoundComposeSettings(root, files)
	if err != nil {
		return nil, err
	}
	settings, err := parseComposeSettings(raw)
	if err != nil {
		return nil, err
	}
	if err := settings.checkAuthBinding(auth); err != nil {
		return nil, err
	}
	config := composeConfig(settings)
	specDir, err := p.resolveCookbookSpecDir(config)
	if err != nil {
		return nil, err
	}
	if specDir != record.SpecDir || config.Boundary != record.Boundary || !slices.Equal(config.Prerequisites, record.Prerequisites) {
		return nil, errors.New("the verified spec directory, boundary or prerequisites changed")
	}
	slices.SortFunc(files, func(a, b fileIdentity) int { return strings.Compare(a.Path, b.Path) })
	return &managedUpgrade{destination: destination, specDir: specDir, directory: composeDirID(info), files: files, raw: raw, settings: settings}, nil
}

func (c cli) stageReviewedCompose(ctx context.Context, project project, dir string, attempt setupAttempt, settings []byte, launcher *os.Root, binary fileIdentity, restage bool, upgrade *managedUpgrade) (composeSetupReview, []fileIdentity, error) {
	revision, err := setupSourceRevision(project.root)
	if err != nil {
		return composeSetupReview{}, nil, err
	}
	oldDirectory, oldFiles, err := project.inspectComposeDestination(ctx, attempt)
	if err != nil {
		return composeSetupReview{}, nil, err
	}
	review := composeSetupReview{
		Revision: revision, Token: rand.Text(), Destination: attempt.Personal,
		OldDirectory: oldDirectory, OldFiles: oldFiles,
	}
	if upgrade != nil {
		if oldDirectory != upgrade.directory || !slices.Equal(oldFiles, upgrade.files) {
			return composeSetupReview{}, nil, errors.New("verified destination changed before staging")
		}
		review.SpecDir = upgrade.specDir
	}
	if len(oldFiles) != 0 {
		review.Backup = attempt.Personal + ".backup-" + attempt.ID
		if err := requireAbsent(filepath.Dir(review.Backup), filepath.Base(review.Backup)); err != nil {
			return composeSetupReview{}, nil, fmt.Errorf("managed backup path %q must be vacant: %w", review.Backup, err)
		}
	}
	if err := checkComposeAuthWithOwner(attempt.ManagedAuth, project.root, c.setupAuthOwner); err != nil {
		return composeSetupReview{}, nil, err
	}
	files, stage, err := stageComposePreview(ctx, dir, settings, launcher, binary, attempt.ManagedAuth)
	if err != nil {
		return composeSetupReview{}, nil, err
	}
	review.ID = composePreviewID(files)
	review.Stage = stage
	if err := publishComposePreview(dir, restage); err != nil {
		return composeSetupReview{}, nil, fmt.Errorf("could not publish the managed preview; close setup and start fresh: %w", err)
	}
	if err := replaceJSON(dir, composeReviewRecord, ".compose-preview-", review, true); err != nil {
		return composeSetupReview{}, nil, fmt.Errorf("could not bind the managed preview; close setup and start fresh: %w", err)
	}
	return review, files, nil
}

func composePreviewText(dir string, review composeSetupReview, files []fileIdentity, binary fileIdentity, showToken bool) string {
	var out strings.Builder
	staged := filepath.Join(dir, composeStage)
	fmt.Fprintf(&out, "Staged managed Compose at %s for review. Personal destination: %q\n", staged, review.Destination)
	for _, file := range files {
		fmt.Fprintln(&out, filepath.Join(staged, file.Path))
	}
	if review.Backup == "" {
		fmt.Fprintln(&out, "Fresh install.")
	} else {
		fmt.Fprintf(&out, "Upgrade. Preserve the old kit at %q. File changes (mode and SHA-256):\n", review.Backup)
		for i, old := range review.OldFiles {
			new := files[i]
			fmt.Fprintf(&out, "%s: %04o %s -> %04o %s\n", old.Path, old.Mode, old.SHA256, new.Mode, new.SHA256)
		}
	}
	fmt.Fprintf(&out, "Launcher SHA-256: %s\nLauncher mode: %04o\nGit revision: %s\n", binary.SHA256, binary.Mode, review.Revision)
	if showToken {
		fmt.Fprintf(&out, "Review token: %s\n", review.Token)
	}
	fmt.Fprintf(&out, "Preview ID: %s\n", review.ID)
	return out.String()
}

func (c cli) installReviewedCompose(ctx context.Context, p project, dir string, attempt setupAttempt, preview *os.Root, review composeSetupReview, upgrade bool) error {
	if err := checkComposeMaterialization(dir); err != nil {
		return err
	}
	if err := checkComposeInstallIntent(dir); err != nil {
		return err
	}
	stage, err := preview.Stat(".")
	if err != nil {
		return err
	}
	if review.Stage != composeDirID(stage) || !composeDirectoryMatches(filepath.Join(dir, composeStage), stage) ||
		review.Destination != attempt.Personal {
		return errors.New("managed preview review changed; inspect the current preview and obtain fresh approval")
	}
	if upgrade != (review.Backup != "") || upgrade && review.Backup != review.Destination+".backup-"+attempt.ID {
		return errors.New("install or upgrade must match the reviewed personal destination and backup")
	}
	binary := fileIdentity{SHA256: attempt.LauncherSHA256, Mode: attempt.LauncherMode}
	files, err := identifyComposePreview(ctx, preview, binary, attempt.ManagedAuth)
	if err != nil {
		return err
	}
	if composePreviewID(files) != review.ID {
		return errors.New("preview ID differs from the current managed preview; inspect it before approving installation")
	}
	if err := review.checkRevision(p.root); err != nil {
		return err
	}
	if err := checkComposeAuthWithOwner(attempt.ManagedAuth, p.root, c.setupAuthOwner); err != nil {
		return err
	}
	settings, err := readBoundComposeSettings(preview, files)
	if err != nil {
		return err
	}
	if err := checkReviewedComposeBoundary(ctx, dir, settings, attempt.ManagedAuth); err != nil {
		return err
	}
	// Check the filesystem and revision again after the daemon calls.
	destination, err := p.personalDir()
	if err != nil || destination != review.Destination {
		return errors.New("personal destination changed after review")
	}
	files, err = identifyComposePreview(ctx, preview, binary, attempt.ManagedAuth)
	if err != nil || composePreviewID(files) != review.ID {
		return errors.New("managed preview changed after review")
	}
	previewInfo, err := preview.Stat(".")
	if err != nil || composeDirID(previewInfo) != review.Stage || !composeDirectoryMatches(filepath.Join(dir, composeStage), previewInfo) {
		return errors.New("managed preview directory changed after review")
	}
	oldDirectory, oldFiles, err := p.inspectComposeDestination(ctx, attempt)
	if err != nil {
		return err
	}
	if oldDirectory != review.OldDirectory || !slices.Equal(oldFiles, review.OldFiles) {
		return errors.New("old managed directory, inventory, bytes or modes changed after review")
	}
	if err := review.checkRevision(p.root); err != nil {
		return err
	}
	if err := checkComposeAuthWithOwner(attempt.ManagedAuth, p.root, c.setupAuthOwner); err != nil {
		return err
	}
	if err := p.checkComposeSetupScope(attempt); err != nil {
		return err
	}
	if upgrade {
		if err := requireAbsent(filepath.Dir(review.Backup), filepath.Base(review.Backup)); err != nil {
			return fmt.Errorf("reviewed backup is occupied: %w", err)
		}
	}
	if err := p.checkActiveAttempt(attempt.ID); err != nil {
		return err
	}
	if err := checkComposeMaterialization(dir); err != nil {
		return err
	}
	if err := checkComposeInstallIntent(dir); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := review.install(ctx, dir, preview, files); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "Installed managed Compose at %q. Continue with the approved pinned setup proof.\n", review.Destination)
	if upgrade {
		fmt.Fprintf(c.out, "Preserved the old kit at %q.\n", review.Backup)
	}
	return nil
}

func (review composeSetupReview) install(ctx context.Context, dir string, preview *os.Root, files []fileIdentity) error {
	intent := composeSetupInstall{Review: review}
	if err := publishJobJSON(dir, composeInstallIntent, composeInstallPrefix, intent); err != nil {
		return err
	}
	if err := review.placeKit(ctx, preview, files); err != nil {
		return err
	}
	intent.Installed = true
	return publishJobJSON(dir, composeInstallIntent, composeInstallPrefix, intent)
}

func (review composeSetupReview) placeKit(ctx context.Context, preview *os.Root, files []fileIdentity) error {
	if review.Backup == "" {
		return installComposeKit(ctx, preview, files, review.Destination)
	}
	parent, err := os.OpenRoot(filepath.Dir(review.Destination))
	if err != nil {
		return err
	}
	defer parent.Close()
	if err := review.moveOldKit(ctx, parent); err != nil {
		return err
	}
	if err := installComposeKitAt(ctx, preview, files, review.Destination, parent); err != nil {
		return err
	}
	return review.checkBackup()
}

func checkReviewedComposeBoundary(ctx context.Context, _ string, raw []byte, auth string) error {
	settings, err := parseComposeSettings(raw)
	if err != nil {
		return err
	}
	if err := settings.checkAuthBinding(auth); err != nil {
		return err
	}
	scratch, cleanup, err := hostTempDir("compose-boundary-")
	if err != nil {
		return err
	}
	defer cleanup()
	engine, err := newComposeEngine(scratch, settings)
	if err != nil {
		return err
	}
	return engine.readiness(ctx)
}

func (review composeSetupReview) checkRevision(root string) error {
	revision, err := setupSourceRevision(root)
	if err != nil {
		return err
	}
	if revision != review.Revision {
		return errors.New("Git revision changed after managed preview review")
	}
	return nil
}

func (review composeSetupReview) moveOldKit(ctx context.Context, parent *os.Root) error {
	parentPath := filepath.Dir(review.Destination)
	fd, err := parent.Open(".")
	if err != nil {
		return err
	}
	defer fd.Close()
	parentInfo, err := fd.Stat()
	if err != nil || !composeDirectoryMatches(parentPath, parentInfo) {
		return errors.New("managed destination parent changed before backup")
	}
	from, to := filepath.Base(review.Destination), filepath.Base(review.Backup)
	oldInfo, err := parent.Lstat(from)
	if err != nil || !oldInfo.IsDir() || composeDirID(oldInfo) != review.OldDirectory {
		return errors.New("old managed directory changed before backup")
	}
	if err := review.checkOldKit(ctx, parent, from, oldInfo); err != nil {
		return err
	}
	if err := renameManagedSibling(fd, from, to); err != nil {
		return fmt.Errorf("could not exclusively rename the old managed directory: %w", err)
	}
	if err := review.checkOldKit(ctx, parent, to, oldInfo); err != nil {
		return fmt.Errorf("could not confirm the reviewed old kit at its backup path: %w", err)
	}
	if !composeDirectoryMatches(review.Backup, oldInfo) {
		return errors.New("reviewed backup path changed during the move")
	}
	return fd.Sync()
}

func (review composeSetupReview) checkOldKit(ctx context.Context, parent *os.Root, name string, expected os.FileInfo) error {
	root, err := parent.OpenRoot(name)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil || !os.SameFile(info, expected) || info.Mode() != expected.Mode() {
		return errors.New("old managed directory changed at the backup boundary")
	}
	if err := checkComposeInventory(root); err != nil {
		return err
	}
	for _, file := range review.OldFiles {
		actual, err := identifyInputFile(ctx, root, file.Path, nil)
		if err != nil || actual.SHA256 != file.SHA256 || actual.Mode != file.Mode {
			return fmt.Errorf("old managed file %q changed at the backup boundary", file.Path)
		}
	}
	current, err := parent.Lstat(name)
	if err != nil || !os.SameFile(current, expected) {
		return errors.New("old managed directory changed at the backup boundary")
	}
	return nil
}

func (review composeSetupReview) failure(err error) error {
	state := func(path string) string {
		info, err := os.Lstat(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return "absent"
		case err != nil:
			return "uncertain"
		case info.IsDir():
			return "directory present"
		default:
			return "unexpected entry present"
		}
	}
	err = fmt.Errorf("%w\nDestination %q: %s.", err, review.Destination, state(review.Destination))
	if review.Backup != "" {
		err = fmt.Errorf("%w\nBackup %q: %s.", err, review.Backup, state(review.Backup))
	}
	return fmt.Errorf("%w\nStop and inspect these paths before taking further action.", err)
}

func readComposeSetupInstall(dir string) (composeSetupInstall, error) {
	var intent composeSetupInstall
	if err := readJSON(dir, composeInstallIntent, &intent); err != nil {
		return intent, err
	}
	pending, err := hasPublicationMarker(dir, composeInstallPrefix)
	intent.Installed = intent.Installed && !pending && err == nil
	return intent, nil
}

func stagedComposeProof(dir, selection string, pins []string) (*composeSetupReview, error) {
	intent, err := readComposeSetupInstall(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if len(pins) != 0 || requireAbsent(dir, publicationMarker(composeInstallPrefix)) != nil {
			return nil, errors.New("staged managed proof requires a completed exact preview install")
		}
		return nil, nil
	}
	review := &intent.Review
	if !intent.Installed {
		return nil, errors.New("the managed install was interrupted")
	}
	if selection != "personal" || len(pins) != 2 || pins[0] != review.ID || pins[1] != review.Revision {
		return nil, errors.New("managed proof Preview ID or revision differs from the approved install")
	}
	return review, nil
}

var errReviewedSpecDrift = errors.New("resolved spec directory changed after the managed preview review")

func (review composeSetupReview) checkInstalled(book cookbook, attempt setupAttempt) error {
	if book.Config.Runner != composeRunner || book.Dir != review.Destination || book.Dir != attempt.Personal ||
		attempt.ManagedAuth == "" {
		return errors.New("installed managed proof scope differs from the approved review")
	}
	if review.SpecDir != "" && book.SpecDir != review.SpecDir {
		return errReviewedSpecDrift
	}
	root, err := openComposePreview(book.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	binary := fileIdentity{SHA256: attempt.LauncherSHA256, Mode: attempt.LauncherMode}
	files, err := identifyComposePreview(ctx, root, binary, attempt.ManagedAuth)
	if err != nil {
		return err
	}
	if composePreviewID(files) != review.ID {
		return errors.New("installed managed digest differs from the approved Preview ID")
	}
	if !matchComposeFiles(files, book.Files) {
		return errors.New("installed cookbook changed before proof")
	}
	info, err := root.Stat(".")
	if err != nil || !composeDirectoryMatches(book.Dir, info) {
		return errors.New("installed managed directory changed before proof")
	}
	return review.checkBackup()
}

func (review composeSetupReview) checkBackup() error {
	if review.Backup == "" {
		return nil
	}
	info, err := os.Lstat(review.Backup)
	if err != nil || !info.IsDir() || composeDirID(info) != review.OldDirectory ||
		!composeDirectoryMatches(review.Backup, info) {
		return errors.New("cannot confirm the reviewed directory at its backup path")
	}
	return nil
}

func matchComposeFiles(exact, bound []fileIdentity) bool {
	if len(exact) != len(bound) {
		return false
	}
	for _, file := range exact {
		if !slices.Contains(bound, file) {
			return false
		}
	}
	return true
}
