package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const compatibilityFile = "wranglr-compatibility.json"

var contractPattern = regexp.MustCompile(`^wranglr-cli-skills-v[1-9][0-9]{0,8}$`)

func pluginJSON(data []byte, target any) error {
	if len(data) > manifestLimit || !utf8.Valid(data) || validateJSONKeys(json.NewDecoder(bytes.NewReader(data)), false, foldJSONFieldName) != nil {
		return errors.New("invalid, duplicate or oversized plugin JSON")
	}
	return json.Unmarshal(data, target)
}

func pluginContract(data []byte) (string, error) {
	var fields map[string]string
	if pluginJSON(data, &fields) != nil || len(fields) != 1 || !contractPattern.MatchString(fields["contract"]) {
		return "", errors.New("expected a single valid contract identifier")
	}
	return fields["contract"], nil
}

var cliContract = func() string {
	data, err := shippedPlugin.ReadFile("plugins/wranglr/" + compatibilityFile)
	value, parseErr := pluginContract(data)
	if err != nil || parseErr != nil {
		panic("invalid embedded Wranglr compatibility metadata")
	}
	return value
}()

// Pin identities and bytes across native queries and project readiness. Walk
// from the filesystem root with no-follow opens even for intermediate directories.
// os.Root alone permits redirects to other locations inside the same tree.
type pluginFiles struct {
	nodes  map[string]os.FileInfo
	hashes map[string]string
}

func (f *pluginFiles) read(path string, limit int64) ([]byte, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return nil, errors.New("invalid plugin path")
	}
	if f.nodes == nil {
		f.nodes = map[string]os.FileInfo{}
		f.hashes = map[string]string{}
	}
	file, err := os.Open("/")
	if err != nil {
		return nil, err
	}
	defer func() { file.Close() }()
	parts := strings.Split(path[1:], "/")
	for i, part := range parts {
		flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
		if i < len(parts)-1 {
			flags |= unix.O_DIRECTORY
		}
		name := filepath.Join(file.Name(), part)
		fd, err := unix.Openat(int(file.Fd()), part, flags, 0)
		if err != nil {
			return nil, &os.PathError{Op: "open", Path: name, Err: err}
		}
		file.Close()
		file = os.NewFile(uintptr(fd), name)
		info, err := file.Stat()
		if err != nil {
			return nil, err
		}
		if old := f.nodes[name]; old != nil && !os.SameFile(old, info) {
			return nil, fmt.Errorf("plugin path replaced: %s", name)
		}
		f.nodes[name] = info
	}
	if !f.nodes[path].Mode().IsRegular() {
		return nil, fmt.Errorf("expected a regular file at %s", path)
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("oversized plugin file %s", path)
	}
	hash := digestBytes(data)
	if old, ok := f.hashes[path]; ok && old != hash {
		return nil, fmt.Errorf("plugin contents changed at %s", path)
	}
	f.hashes[path] = hash
	return data, nil
}

func (f *pluginFiles) verify() error {
	for path := range f.hashes {
		if _, err := f.read(path, smallFileLimit); err != nil {
			return err
		}
	}
	return nil
}

func (f *pluginFiles) manifest(root string) (string, error) {
	data, err := f.read(filepath.Join(root, ".codex-plugin/plugin.json"), manifestLimit)
	if err != nil {
		return "", err
	}
	var fields map[string]json.RawMessage
	var name, version, skills string
	if pluginJSON(data, &fields) != nil || json.Unmarshal(fields["name"], &name) != nil || name != "wranglr" ||
		json.Unmarshal(fields["version"], &version) != nil || !stablePluginVersion.MatchString(version) ||
		json.Unmarshal(fields["skills"], &skills) != nil || skills != "./skills/" {
		return "", errors.New("invalid Wranglr plugin manifest identity, version or skills directory")
	}
	return version, nil
}

func (f *pluginFiles) compatibility(root, version string) error {
	data, err := f.read(filepath.Join(root, compatibilityFile), manifestLimit)
	if errors.Is(err, os.ErrNotExist) {
		return skillGuidance(fmt.Sprintf("installed plugin %s lacks %s. Install the corresponding contract-capable binary and plugin together", version, compatibilityFile))
	}
	var value string
	if err == nil {
		value, err = pluginContract(data)
	}
	if err != nil {
		const recovery = ". Inspect the intended installation and reinstall from a verified source as needed"
		return guidedPluginError{
			fmt.Errorf("invalid compatibility metadata at %s: %w"+recovery, root, err),
			"invalid compatibility metadata" + recovery,
		}
	}
	if value != cliContract {
		return skillGuidance(fmt.Sprintf("incompatible %s (%s) and installed plugin %s (%s). Refresh the official Git source with codex plugin marketplace upgrade wranglr-local if applicable, or choose a compatible release or verified archive", cliVersion, cliContract, version, value))
	}
	return nil
}

func officialSource(src string) bool {
	return src == "Herd-OS/wranglr" || src == "https://github.com/Herd-OS/wranglr" || src == "https://github.com/Herd-OS/wranglr.git"
}

func canonicalPluginRef(ref string) string {
	if ref == "plugin-stable" || ref == "refs/heads/plugin-stable" {
		return "plugin-stable"
	}
	tag := strings.TrimPrefix(ref, "refs/tags/")
	if v, ok := strings.CutPrefix(tag, "plugin-v"); ok && stablePluginVersion.MatchString(v) {
		return tag
	}
	return ""
}

func (e *pluginEvidence) registration(home, expected string) error {
	raw, configured := e.config.Marketplaces[localMarket]
	if configured != (e.market != "") || expected != "" && (expected != e.market || e.source.SourceType != "local") {
		return skillGuidance("unexpected marketplace registration change")
	}
	if !configured {
		return nil
	}
	var cfg struct {
		Source        string
		Type          string `json:"source_type"`
		Ref           *string
		SparsePaths   []string `json:"sparse_paths"`
		Subpath, Path *string
	}
	if pluginJSON(raw, &cfg) != nil || cfg.Type != e.source.SourceType || cfg.Source != e.source.Source || len(cfg.SparsePaths) != 0 || cfg.Subpath != nil || cfg.Path != nil {
		return skillGuidance("conflicting effective wranglr-local configuration")
	}
	switch cfg.Type {
	case "local":
		if cfg.Source != e.market || cfg.Ref != nil || e.source.Ref != "" || e.listing.MarketplaceSource.Ref != "" {
			return skillGuidance("conflicting local marketplace source")
		}
	case "git":
		if !officialSource(cfg.Source) || e.market != filepath.Join(home, ".tmp/marketplaces", localMarket) || cfg.Ref == nil || canonicalPluginRef(*cfg.Ref) == "" {
			return skillGuidance("expected official Wranglr Git marketplace, managed snapshot and explicit plugin-stable or plugin-vX.Y.Z ref")
		}
		e.ref = canonicalPluginRef(*cfg.Ref)
		for _, ref := range []string{e.source.Ref, e.listing.MarketplaceSource.Ref} {
			if ref != "" && canonicalPluginRef(ref) != e.ref {
				return skillGuidance("conflicting native Git ref")
			}
		}
	default:
		return skillGuidance("unexpected Wranglr marketplace source type")
	}
	data, err := e.files.read(filepath.Join(e.market, marketManifest), manifestLimit)
	if err != nil {
		return skillStage("partial Wranglr marketplace", err)
	}
	if !validMarketplaceIndex(data) {
		return skillGuidance("invalid wranglr-local marketplace index")
	}
	return nil
}

// Struct decoding accepts case-insensitive aliases. Look up the exact
// identity keys while leaving optional marketplace and entry metadata alone.
func validMarketplaceIndex(data []byte) bool {
	var index map[string]json.RawMessage
	var entries []map[string]json.RawMessage
	var market, name string
	var source map[string]string
	return pluginJSON(data, &index) == nil &&
		json.Unmarshal(index["name"], &market) == nil && market == localMarket &&
		json.Unmarshal(index["plugins"], &entries) == nil && len(entries) == 1 &&
		json.Unmarshal(entries[0]["name"], &name) == nil && name == "wranglr" &&
		json.Unmarshal(entries[0]["source"], &source) == nil && len(source) == 2 &&
		source["source"] == "local" && source["path"] == "./wranglr"
}
