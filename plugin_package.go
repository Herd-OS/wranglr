package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"unicode/utf8"
)

// The release packs these same tracked inputs, stamping only plugin.json.
// Pin the complete skills-only layout and payload, including agent definitions.
//
//go:embed all:plugins/wranglr plugins/.agents/plugins/marketplace.json
var shippedPlugin embed.FS

const pluginManifest = "wranglr/.codex-plugin/plugin.json"
const marketManifest = ".agents/plugins/marketplace.json"
const manifestLimit = 64 << 10

var stablePluginVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func downloadPlugin() ([]byte, error) {
	if !stablePluginVersion.MatchString(pluginVersion) || cliVersion != "wranglr "+pluginVersion {
		return nil, errors.New("use a released Wranglr binary or follow the README local install steps")
	}
	tag := "v" + pluginVersion
	name := "wranglr-plugin_" + tag + ".tar.gz"
	sums, err := fetchPluginAsset(tag, "SHA256SUMS", 1<<20)
	if err != nil {
		return nil, err
	}
	archive, err := fetchPluginAsset(tag, name, 8<<20)
	if err != nil {
		return nil, err
	}
	if err := checkPluginSum(sums, name, archive); err != nil {
		return nil, err
	}
	return archive, nil
}

func checkPluginSum(sums []byte, name string, archive []byte) error {
	want := fmt.Sprintf("%x  %s", sha256.Sum256(archive), name)
	matches := 0
	for line := range strings.Lines(string(sums)) {
		line = strings.TrimSuffix(line, "\n")
		if strings.Contains(line, name) {
			if line != want {
				return errors.New("invalid or mismatched plugin checksum")
			}
			matches++
		}
	}
	if matches != 1 {
		return errors.New("expected exactly one plugin checksum")
	}
	return nil
}

func matchesShipped(name string, data []byte) bool {
	expected, err := shippedPlugin.ReadFile("plugins/" + name)
	if err != nil {
		return false
	}
	if name != pluginManifest && name != marketManifest {
		return bytes.Equal(data, expected)
	}
	if len(data) > manifestLimit || !utf8.Valid(data) || uniqueJSONKeys(json.NewDecoder(bytes.NewReader(data))) != nil {
		return false
	}
	var want, got map[string]any
	if json.Unmarshal(expected, &want) != nil || json.Unmarshal(data, &got) != nil {
		return false
	}
	if name == pluginManifest {
		want["version"] = pluginVersion
	}
	return reflect.DeepEqual(want, got)
}

type pluginStage struct {
	path  string
	dir   os.FileInfo
	files map[string][32]byte
}

func extractPlugin(home *os.Root, archive io.Reader) (pluginStage, error) {
	var stage pluginStage
	compressed, err := gzip.NewReader(archive)
	if err != nil {
		return stage, err
	}
	defer compressed.Close()
	// Bound tar metadata, padding and trailing data as well as regular files.
	raw, err := io.ReadAll(io.LimitReader(compressed, 16<<20+1))
	if err != nil || len(raw) > 16<<20 {
		return stage, errors.New("invalid or oversized plugin archive")
	}
	// Use the same open directory that supplied the install lock, even
	// if the original pathname is replaced while decompressing.
	dir := "wranglr-v" + pluginVersion + "-" + rand.Text()
	if err := home.Mkdir(dir, 0700); err != nil {
		return stage, err
	}
	stage.path = filepath.Join(home.Name(), dir)
	stage.dir, err = home.Lstat(dir)
	if err != nil {
		return stage, err
	}
	stage.files = make(map[string][32]byte)
	root, err := home.OpenRoot(dir)
	if err != nil {
		return stage, err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil || !os.SameFile(stage.dir, info) || info.Mode().Perm() != 0700 {
		return stage, errors.New("staged marketplace replaced")
	}
	input := bytes.NewReader(raw)
	tr := tar.NewReader(input)
	seen := map[string]bool{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return stage, err
		}
		name := h.Name
		if h.Typeflag == tar.TypeDir {
			name = strings.TrimSuffix(name, "/")
		}
		if !fs.ValidPath(name) || name == "." || seen[name] || len(seen) >= 256 {
			return stage, fmt.Errorf("unsafe or duplicate plugin path %q", name)
		}
		seen[name] = true
		info, err := fs.Stat(shippedPlugin, "plugins/"+name)
		if err != nil {
			return stage, fmt.Errorf("unexpected plugin path %q", name)
		}
		if h.Typeflag == tar.TypeDir && info.IsDir() {
			continue
		}
		if h.Typeflag != tar.TypeReg || info.IsDir() || h.Size > smallFileLimit || ((name == pluginManifest || name == marketManifest) && h.Size > manifestLimit) {
			return stage, fmt.Errorf("invalid plugin entry %q", name)
		}
		data, err := io.ReadAll(tr)
		if err != nil || !matchesShipped(name, data) {
			return stage, fmt.Errorf("plugin entry does not match release: %q", name)
		}
		if err := root.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return stage, err
		}
		if err := root.WriteFile(name, data, 0600); err != nil {
			return stage, err
		}
		stage.files[name] = sha256.Sum256(data)
	}
	if len(bytes.Trim(raw[len(raw)-input.Len():], "\x00")) != 0 {
		return stage, errors.New("unexpected trailing archive contents")
	}
	err = fs.WalkDir(shippedPlugin, "plugins", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if _, ok := stage.files[strings.TrimPrefix(path, "plugins/")]; !d.IsDir() && !ok {
			return fmt.Errorf("missing release file %s", path)
		}
		return nil
	})
	return stage, err
}

func (s pluginStage) verify() error {
	resolved, err := filepath.EvalSymlinks(s.path)
	if err != nil || resolved != s.path {
		return errors.New("staged marketplace path changed")
	}
	root, err := os.OpenRoot(s.path)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil || !os.SameFile(info, s.dir) || info.Mode().Perm() != 0700 {
		return errors.New("staged marketplace replaced")
	}
	count := 0
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name == "." {
				return nil
			}
			expected, err := fs.Stat(shippedPlugin, "plugins/"+name)
			if err != nil || !expected.IsDir() {
				return fmt.Errorf("unexpected staged directory %q", name)
			}
			return nil
		}
		want, ok := s.files[name]
		if !ok || !d.Type().IsRegular() {
			return fmt.Errorf("unsafe staged entry %q", name)
		}
		data, err := readFile(root, name)
		if err != nil || sha256.Sum256(data) != want {
			return fmt.Errorf("staged release changed at %q", name)
		}
		count++
		return nil
	})
	if err != nil {
		return err
	}
	if count != len(s.files) {
		return errors.New("staged release incomplete")
	}
	return nil
}
