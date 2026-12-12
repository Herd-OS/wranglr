package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

const composeNativeAuthName = "auth.json"
const composeSetupAuthBlocker = "native-auth-changed.json"

var errComposeAuthCleanup = errors.New("could not confirm removal of private native state")
var errComposeAuthRefresh = errors.New("native login changed or became uncertain between setup turns; exact-session resume requires a fresh owner-approved proof with a usable isolated login")

func removeComposeNative(path string) error {
	if err := os.RemoveAll(path); err != nil {
		return errComposeAuthCleanup
	}
	if err := requireAbsent(filepath.Dir(path), filepath.Base(path)); err != nil {
		return errComposeAuthCleanup
	}
	return nil
}

// A nil observer uses the UID from the real file metadata.
type composeAuthOwner func(path string, stat syscall.Stat_t) uint32

func validComposeAuthFile(info os.FileInfo) bool {
	return validComposeAuthFileWithOwner("", info, nil)
}

func validComposeAuthFileWithOwner(path string, info os.FileInfo, authOwner composeAuthOwner) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Nlink != 1 || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 ||
		info.Size() <= 0 || info.Size() > smallFileLimit {
		return false
	}
	uid := stat.Uid
	if authOwner != nil {
		uid = authOwner(path, *stat)
	}
	return uid != composeNativeUID && uid != composeCheckUID
}

// Only this read-only bind is a source. The native process gets a separate
// writable file in its private tmpfs, where atomic refresh also takes place.
func copyComposeAuth(source, home string, chown func(string, int) error, authOwner composeAuthOwner) ([sha256.Size]byte, error) {
	var empty [sha256.Size]byte
	unavailable := errors.New("approved isolated native login file is unavailable or unsafe")
	root, err := os.OpenRoot(filepath.Dir(source))
	if err != nil {
		return empty, unavailable
	}
	defer root.Close()
	name := filepath.Base(source)
	info, err := root.Lstat(name)
	if err != nil || !validComposeAuthFileWithOwner(source, info, authOwner) {
		return empty, unavailable
	}
	f, err := openCheckedEvidenceFile(root, name, info)
	if err != nil {
		return empty, unavailable
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !validComposeAuthFileWithOwner(source, opened, authOwner) {
		return empty, unavailable
	}
	data, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
	if err != nil || int64(len(data)) != info.Size() || !isComposeLogin(data) {
		return empty, unavailable
	}
	path := filepath.Join(home, composeNativeAuthName)
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return empty, unavailable
	}
	_, err = out.Write(data)
	if errors.Join(err, out.Close()) != nil || chown(path, composeNativeUID) != nil {
		return empty, unavailable
	}
	return sha256.Sum256(data), nil
}

func isComposeLogin(data []byte) bool {
	var auth struct {
		Mode   string `json:"auth_mode"`
		Tokens *struct {
			ID      string `json:"id_token"`
			Access  string `json:"access_token"`
			Refresh string `json:"refresh_token"`
		}
		APIKey        *string         `json:"OPENAI_API_KEY"`
		AgentIdentity json.RawMessage `json:"agent_identity"`
		PersonalToken *string         `json:"personal_access_token"`
		BedrockKey    json.RawMessage `json:"bedrock_api_key"`
		BedrockKeys   json.RawMessage `json:"bedrock_access_keys"`
	}
	return json.Unmarshal(data, &auth) == nil && (auth.Mode == "" || auth.Mode == "chatgpt") && auth.Tokens != nil &&
		auth.Tokens.ID != "" && auth.Tokens.Access != "" && auth.Tokens.Refresh != "" &&
		auth.APIKey == nil && auth.PersonalToken == nil && len(auth.AgentIdentity) == 0 && len(auth.BedrockKey) == 0 && len(auth.BedrockKeys) == 0
}

var composeRolloutName = regexp.MustCompile(`^rollout-\d{4}-\d\d-\d\dT\d\d-\d\d-\d\d-[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}\.jsonl$`)

// Carry only the exact setup root rollout across containers. All other
// Codex state, including the login store and refresh artifacts, is disposable.
func (g composeGuestRun) saveComposeRollout(ctx context.Context, p composeDiscovery, id string) (string, error) {
	sessions := filepath.Join(p.home, "sessions")
	var match string
	err := filepath.WalkDir(sessions, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		base := entry.Name()
		if !composeRolloutName.MatchString(base) || !strings.HasSuffix(base, "-"+id+".jsonl") {
			return nil
		}
		if match != "" || !entry.Type().IsRegular() {
			return errors.New("ambiguous setup rollout")
		}
		match = path
		return nil
	})
	if err != nil || match == "" {
		return "", errors.New("missing or ambiguous setup rollout")
	}
	root, err := os.OpenRoot(sessions)
	if err != nil {
		return "", err
	}
	defer root.Close()
	rel, err := filepath.Rel(sessions, match)
	if err != nil {
		return "", err
	}
	in, size, err := openImplementationFile(root, rel)
	if err != nil {
		return "", err
	}
	defer in.Close()
	reader := bufio.NewReaderSize(contextReader{ctx, in}, smallFileLimit)
	line, err := reader.ReadSlice('\n')
	var meta struct {
		Type    string
		Payload struct{ ID, Cwd string }
	}
	if err != nil || json.Unmarshal(line, &meta) != nil || meta.Type != "session_meta" || meta.Payload.ID != id || meta.Payload.Cwd != p.checkout {
		return "", errors.New("setup rollout does not bind the observed root and checkout")
	}
	return rel, writeComposeRollout(filepath.Join(g.private(), "setup-rollout.jsonl"), io.MultiReader(bytes.NewReader(line), reader), size)
}

func (g composeGuestRun) restoreComposeRollout(ctx context.Context, p composeDiscovery) error {
	root, err := os.OpenRoot(g.private())
	if err != nil {
		return err
	}
	defer root.Close()
	in, size, err := openImplementationFile(root, "setup-rollout.jsonl")
	if err != nil {
		return err
	}
	defer in.Close()
	rel := g.state.SetupRollout
	base := filepath.Base(rel)
	if !filepath.IsLocal(rel) || !composeRolloutName.MatchString(base) || !strings.HasSuffix(base, "-"+g.state.Session+".jsonl") {
		return errors.New("invalid exact setup rollout path")
	}
	path := filepath.Join(p.home, "sessions", rel)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := writeComposeRollout(path, contextReader{ctx, in}, size); err != nil {
		return err
	}
	return g.chown(filepath.Join(p.home, "sessions"), composeNativeUID)
}

func writeComposeRollout(path string, in io.Reader, size int64) error {
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(in, size+1))
	if n != size {
		err = errors.Join(err, io.ErrUnexpectedEOF)
	}
	return errors.Join(err, out.Close())
}
