package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestCheckedEvidenceOpenRejectsReplacement(t *testing.T) {
	const subprocess = "WRANGLR_TEST_CHECKED_EVIDENCE_OPEN"
	if os.Getenv(subprocess) == "" {
		// A regression to a blocking open must fail with a deadline, even
		// when the FIFO has no writer.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCheckedEvidenceOpenRejectsReplacement$")
		cmd.Env = append(os.Environ(), subprocess+"=1")
		data, err := cmd.CombinedOutput()
		if ctx.Err() != nil {
			t.Fatalf("evidence open blocked on a replacement FIFO: %s", data)
		}
		if err != nil {
			t.Fatalf("check evidence replacements: %v\n%s", err, data)
		}
		return
	}

	for _, replacement := range []string{"fifo", "symlink", "regular"} {
		t.Run(replacement, func(t *testing.T) {
			dir := t.TempDir()
			name := "stopped.json"
			path := filepath.Join(dir, name)
			old := filepath.Join(dir, "original")
			write(t, path, "", 0600)
			root := fixtureValue(os.OpenRoot(dir))
			defer root.Close()
			info := fixtureValue(root.Lstat(name))
			fixtureOK(os.Rename(path, old))
			switch replacement {
			case "fifo":
				fixtureOK(unix.Mkfifo(path, 0600))
			case "symlink":
				fixtureOK(os.Symlink("original", path))
			case "regular":
				write(t, path, "", 0600)
			}
			if file, err := openCheckedEvidenceFile(root, name, info); err == nil {
				file.Close()
				t.Fatal("checked open accepted a replacement after the metadata observation")
			}
			if replacement == "regular" {
				return
			}
			if _, err := readJobBytes(dir, name); err == nil {
				t.Fatal("receipt reader accepted nonregular evidence")
			}
			fixtureOK(os.Remove(old))
			for _, saved := range []bool{true, false} {
				if err := syncImplementationInventory(dir, "stop", jobRequest{}, saved); err == nil {
					t.Fatalf("inventory accepted nonregular evidence with saved=%t", saved)
				}
			}
		})
	}
}

func TestSavedImplementationInventoryChecksMetadataWithoutOpening(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "stopped.json")
	write(t, path, "{}", 0600)
	fixtureOK(os.Chmod(path, 0))
	file, err := os.Open(path)
	if err == nil {
		file.Close()
		t.Skip("this user can open files without read permission")
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	if err := syncImplementationInventory(dir, "stop", jobRequest{}, true); err != nil {
		t.Fatalf("saved inventory tried to open an artifact: %v", err)
	}
	if err := syncImplementationArtifacts(dir, "stop", jobRequest{}); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("live sync did not require a readable artifact: %v", err)
	}
}

func TestJobReceiptReadPreservesBoundsAndConfinement(t *testing.T) {
	dir := t.TempDir()
	const name = "stopped.json"
	path := filepath.Join(dir, name)
	if _, err := readJobBytes(dir, name); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing receipt: %v", err)
	}
	external := t.TempDir()
	write(t, filepath.Join(external, name), "{}", 0600)
	fixtureOK(os.Symlink(external, filepath.Join(dir, "outside")))
	if _, err := readJobBytes(dir, filepath.Join("outside", name)); err == nil {
		t.Fatal("receipt reader followed a path outside its root")
	}
	atLimit := "{}" + strings.Repeat(" ", smallFileLimit-2)
	write(t, path, atLimit, 0600)
	var receipt struct {
		Removed bool `json:"removed"`
	}
	if err := readImplementationJSON(dir, name, &receipt); err != nil {
		t.Fatalf("receipt at the exact limit refused: %v", err)
	}
	write(t, path, atLimit+" ", 0600)
	if _, err := readJobBytes(dir, name); err == nil || !strings.Contains(err.Error(), "exceeds 1 MiB") {
		t.Fatalf("oversized receipt was not refused: %v", err)
	}
	for _, invalid := range []string{`{"Removed":true}`, `{"removed":true,"removed":false}`, `{}{}`} {
		write(t, path, invalid, 0600)
		if err := readImplementationJSON(dir, name, &receipt); err == nil {
			t.Fatalf("strict receipt decoder accepted %q", invalid)
		}
	}
}
