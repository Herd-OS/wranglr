package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const localMarket = "wranglr-local"

// Keep the full Lead and installer error while exposing safe guidance to Setup and Doctor.
type guidedPluginError struct {
	error
	guidance skillGuidance
}

func (e guidedPluginError) Unwrap() []error { return []error{e.guidance, e.error} }

type pluginBinding struct {
	market, source, ref, root string
}

type pluginClient struct {
	binding             pluginBinding
	installPolicy       bool
	required            []string
	cwd, home, selected string
	anchor              *os.Root
	explicit            bool
	identity            os.FileInfo
	files               pluginFiles
	version             string
}

// Render paths and native error details as plain text, never shell input.
func pluginDisplay(value string) string {
	// Quote preserves invalid bytes and distinguishes literal backslashes
	// from control escapes. Double quotes are ordinary display data.
	q := strconv.Quote(value)
	return strings.ReplaceAll(q[1:len(q)-1], `\"`, `"`)
}

func resolvePluginClient(root string) (pluginClient, error) {
	p, err := pluginSelection(root)
	if err != nil {
		return pluginClient{}, fmt.Errorf("select Codex home: %s", pluginDisplay(err.Error()))
	}
	p.anchor, err = os.OpenRoot(p.home)
	if err != nil {
		return pluginClient{}, fmt.Errorf("open selected Codex home %s: %s. Verify the original Codex home before manual recovery.", pluginDisplay(p.selected), pluginDisplay(err.Error()))
	}
	if err := p.checkHome(); err != nil {
		defer p.anchor.Close()
		return pluginClient{}, p.recovery(pluginStep("select Codex home", err))
	}
	return p, nil
}

func pluginSelection(root string) (pluginClient, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return pluginClient{}, err
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return pluginClient{}, err
	}
	if root == "" {
		root = cwd
	}
	raw, explicit := os.LookupEnv("CODEX_HOME")
	if !explicit {
		base, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(base) {
			return pluginClient{}, fmt.Errorf("set HOME to an absolute directory (received %s)", base)
		}
		raw = base + "/.codex"
	}
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) != raw {
		return pluginClient{}, fmt.Errorf("set CODEX_HOME to an unambiguous directory (received %s)", raw)
	}
	if !filepath.IsAbs(raw) {
		raw = cwd + "/" + raw
	}
	// Resolve the original spelling before cleaning. A link followed by ..
	// selects the parent of the link target, not the parent of the link.
	home, err := filepath.EvalSymlinks(raw)
	if errors.Is(err, os.ErrNotExist) && missingPluginHome(raw) {
		return pluginClient{}, fmt.Errorf("Codex home %s does not exist. Run Codex once to initialize the intended home, then retry wranglr plugin install", raw)
	}
	if err != nil {
		return pluginClient{}, fmt.Errorf("resolve CODEX_HOME %s (choose an existing directory): %w", raw, err)
	}
	info, err := os.Stat(raw)
	bound, statErr := os.Lstat(home)
	if err != nil || statErr != nil || !info.IsDir() || !os.SameFile(info, bound) || home == "/" {
		return pluginClient{}, fmt.Errorf("invalid CODEX_HOME %s", raw)
	}
	return pluginClient{cwd: root, home: home, selected: raw, explicit: explicit, identity: info}, nil
}

// Walk back only through absent components. A dangling link or an
// untraversable parent component is not a request to initialize a home.
func missingPluginHome(path string) bool {
	for {
		path = strings.TrimRight(path, "/")
		parent, name := filepath.Split(path)
		if name == "" || name == ".." {
			return false
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return false
		}
		if info, err := os.Stat(parent); err == nil {
			return info.IsDir()
		}
		path = parent
	}
}

var errPluginHomeChanged = errors.New("Codex home changed or could not be verified")

func (p pluginClient) checkHome() error {
	held, err := p.anchor.Stat(".")
	if err != nil || !os.SameFile(held, p.identity) {
		return errPluginHomeChanged
	}
	now, err := pluginSelection(p.cwd)
	if err != nil || now.home != p.home || now.explicit != p.explicit || !os.SameFile(held, now.identity) {
		return errPluginHomeChanged
	}
	return nil
}

// Check the original selection at each process boundary. Pathname
// access by Codex itself cannot be made atomic with this check.
func (p pluginClient) bind(cmd *exec.Cmd) error {
	cmd.Env = append(cmd.Environ(), "CODEX_HOME="+p.home)
	return p.checkHome()
}

func (p pluginClient) output(ctx context.Context, args ...string) ([]byte, error) {
	cmd := boundedCommand(ctx, p.cwd, "codex", args...)
	if err := p.bind(cmd); err != nil {
		return nil, err
	}
	return cmd.Output()
}

func (p pluginClient) checkVersion() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), nativeTimeout)
	defer cancel()
	out, err := p.output(ctx, "--version")
	var version string
	if err == nil {
		version = strings.TrimSpace(string(out))
		err = requireToolVersion("codex", "codex-cli ", version, minimumCodex)
	} else if !errors.Is(err, errPluginHomeChanged) {
		err = fmt.Errorf("install codex 0.172.0 or newer and make it available on PATH: %w", err)
	}
	if err != nil {
		return version, pluginStep("check Codex version", err)
	}
	return version, p.checkHome()
}

func (p pluginClient) plugin(result any, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), nativeTimeout)
	defer cancel()
	// Only the operation belongs in the diagnostic. The arguments can include
	// a marketplace path containing shell syntax.
	operation := args[0]
	if operation == "marketplace" {
		operation += " " + args[1]
	}
	data, err := p.output(ctx, append([]string{"plugin"}, args...)...)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) && !errors.Is(err, errPluginHomeChanged) {
			err = context.DeadlineExceeded
		}
		return pluginStep("codex plugin "+operation, err)
	}
	if !utf8.Valid(data) {
		return pluginStep("codex plugin "+operation, errors.New("invalid UTF-8"))
	}
	if err := uniqueJSONKeys(json.NewDecoder(bytes.NewReader(data))); err != nil {
		return pluginStep("codex plugin "+operation, fmt.Errorf("returned invalid JSON: %w", err))
	}
	if err := json.Unmarshal(data, result); err != nil {
		return pluginStep("codex plugin "+operation, fmt.Errorf("returned an invalid result: %w", err))
	}
	return nil
}

type pluginConfig struct {
	Plugins      map[string]json.RawMessage
	Marketplaces map[string]json.RawMessage
}

type pluginSkill struct {
	Name, Path string
	Plugin     string `json:"pluginId"`
	Enabled    *bool
}

type pluginListings struct {
	market    string
	installed bool
	source    pluginSource
	listing   pluginListing
}

type pluginEvidence struct {
	pluginListings
	contractErr        error
	config             pluginConfig
	skills             []pluginSkill
	root, version, ref string
	files              pluginFiles
	required           []string
}

func (p pluginClient) discovery(e *pluginEvidence) (err error) {
	defer func() {
		if err != nil {
			err = pluginStep("Codex app-server discovery", err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), nativeTimeout)
	defer cancel()
	cmd := boundedCommand(ctx, p.cwd, "codex", "app-server", "--listen", "stdio://")
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer out.Close()
	if err := p.bind(cmd); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	encoder := json.NewEncoder(in)
	call := nativeRPC(encoder, out)
	var startup struct{ CodexHome string }
	if err := call(1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "wranglr", "version": pluginVersion}}, &startup); err != nil {
		return err
	}
	if startup.CodexHome != p.home {
		return guidedPluginError{fmt.Errorf("Codex initialized in unexpected home %s", startup.CodexHome), homeProblem}
	}
	if err := encoder.Encode(map[string]string{"method": "initialized"}); err != nil {
		return err
	}
	var cfg struct{ Config *pluginConfig }
	if err := p.checkHome(); err != nil {
		return err
	}
	if err := call(2, "config/read", map[string]string{"cwd": p.cwd}, &cfg); err != nil {
		return err
	}
	if cfg.Config == nil || cfg.Config.Plugins == nil || cfg.Config.Marketplaces == nil {
		return errors.New("missing effective Codex configuration")
	}
	e.config = *cfg.Config
	var list struct {
		Data []struct {
			Cwd    string
			Skills []pluginSkill
			Errors []json.RawMessage
		}
	}
	if err := p.checkHome(); err != nil {
		return err
	}
	if err := call(3, "skills/list", map[string]any{"cwds": []string{p.cwd}, "forceReload": true}, &list); err != nil {
		return fmt.Errorf("Codex did not return its local skills list: %w", err)
	}
	if list.Data == nil {
		return errors.New("Codex skill discovery returned no skills/list data")
	}
	if len(list.Data) != 1 || list.Data[0].Cwd != p.cwd || list.Data[0].Skills == nil || len(list.Data[0].Errors) != 0 {
		return errors.New("Codex skill discovery did not return a skills list for the requested project without ambiguity or errors")
	}
	e.skills = list.Data[0].Skills
	return nil
}

type pluginSource struct {
	SourceType  string   `json:"sourceType"`
	Source      string   `json:"source"`
	Ref         string   `json:"ref,omitempty"`
	Subpath     *string  `json:"subpath,omitempty"`
	Path        *string  `json:"path,omitempty"`
	SparsePaths []string `json:"sparsePaths,omitempty"`
}

func (s pluginSource) valid() bool {
	return s.Source != "" && s.Subpath == nil && s.Path == nil && len(s.SparsePaths) == 0
}

type pluginListing struct {
	PluginID, Name, MarketplaceName, Version string
	Installed, Enabled                       *bool
	InstalledPath, InstalledVersion          *string
	MarketplaceSource                        pluginSource
	Source                                   struct{ Source, Path string }
}

func (p pluginClient) listings(e *pluginEvidence) error {
	var markets struct {
		Marketplaces []struct {
			Name, Root, Ref   string
			MarketplaceSource pluginSource
		}
	}
	if err := p.plugin(&markets, "marketplace", "list", "--json"); err != nil {
		return err
	}
	if markets.Marketplaces == nil {
		return skillGuidance("missing marketplace list")
	}
	for _, m := range markets.Marketplaces {
		if m.Name == "" {
			return skillGuidance("ambiguous marketplace identity")
		}
		if m.Name != localMarket {
			continue
		}
		if e.market != "" || !filepath.IsAbs(m.Root) || filepath.Clean(m.Root) != m.Root || !m.MarketplaceSource.valid() {
			return skillGuidance("ambiguous wranglr-local marketplace registration")
		}
		e.market = m.Root
		e.source = m.MarketplaceSource
		if m.Ref != "" {
			if e.source.Ref != "" && canonicalPluginRef(m.Ref) != canonicalPluginRef(e.source.Ref) {
				return skillGuidance("conflicting marketplace refs")
			}
			e.source.Ref = m.Ref
		}
	}
	var plugins struct{ Installed, Available []pluginListing }
	if err := p.plugin(&plugins, "list", "--marketplace", localMarket, "--json"); err != nil {
		return err
	}
	if plugins.Installed == nil || plugins.Available == nil {
		return skillGuidance("incomplete native plugin listing")
	}
	for i, v := range append(plugins.Installed, plugins.Available...) {
		if v.Name == "" || v.MarketplaceName == "" || v.PluginID != v.Name+"@"+v.MarketplaceName {
			return skillGuidance("ambiguous native plugin identity")
		}
		if v.Name != "wranglr" && v.MarketplaceName != localMarket {
			continue
		}
		if v.PluginID != pluginID || e.listing.PluginID != "" || v.Installed == nil || v.Enabled == nil || *v.Installed != (i < len(plugins.Installed)) || !stablePluginVersion.MatchString(v.Version) {
			return skillGuidance("partial or ambiguous Wranglr plugin listing")
		}
		if e.market == "" || !v.MarketplaceSource.valid() || v.MarketplaceSource.SourceType != e.source.SourceType || v.MarketplaceSource.Source != e.source.Source || v.Source.Source != "local" || v.Source.Path != filepath.Join(e.market, "wranglr") {
			return skillGuidance("installed plugin source disagrees with marketplace")
		}
		e.listing = v
		if !*v.Installed {
			if *v.Enabled || v.InstalledPath != nil || v.InstalledVersion != nil {
				return skillGuidance("conflicting available plugin record")
			}
			continue
		}
		if !*v.Enabled {
			return skillGuidance("Wranglr is disabled. Inspect effective plugin configuration")
		}
		e.installed = true
	}
	return nil
}

func (p *pluginClient) inspect(expected string, allowDisabledSetup bool, required ...string) (bool, error) {
	if len(required) == 0 {
		p.installPolicy = true
		required = []string{leadSkill}
	}
	prior := pluginEvidence{required: required}
	names, err := p.discoveredNames(&prior, allowDisabledSetup)
	if err != nil {
		return false, err
	}
	if err := p.listings(&prior); err != nil {
		return false, err
	}
	if err := p.checkHome(); err != nil {
		return false, err
	}
	installed, err := prior.classify(expected, p.home, names)
	if err != nil {
		return false, err
	}
	// These processes are not atomic. Check both discoveries against the
	// same scoped listings and retain file identities across the window.
	e := pluginEvidence{pluginListings: prior.pluginListings, required: required, files: prior.files}
	names, err = p.discoveredNames(&e, allowDisabledSetup)
	if err != nil {
		return false, err
	}
	current, err := e.classify(expected, p.home, names)
	if err != nil {
		return false, err
	}
	if e.ref != prior.ref {
		return false, skillGuidance("effective Wranglr Git ref changed during discovery")
	}
	// Each required skill must be unique, enabled and at its exact path
	// under the same installed root in both observations.
	if current != installed || e.root != prior.root {
		return false, skillGuidance("Wranglr installation changed during discovery")
	}
	if !current {
		return false, p.checkHome()
	}
	if err := e.files.verify(); err != nil {
		return false, guidedPluginError{err, "verify Wranglr plugin files after discovery"}
	}
	binding := pluginBinding{e.market, e.source.Source, e.ref, e.root}
	if p.binding.root != "" && p.binding != binding {
		return false, skillGuidance("Wranglr installation changed before handoff")
	}
	p.files, p.version, p.binding, p.required = e.files, e.version, binding, required
	return true, p.checkHome()
}

func (p pluginClient) discoveredNames(e *pluginEvidence, allowDisabledSetup bool) (map[string]bool, error) {
	if err := p.discovery(e); err != nil {
		return nil, err
	}
	if err := p.checkHome(); err != nil {
		return nil, pluginStep("codex plugin marketplace list", err)
	}
	cache := filepath.Join(p.home, "plugins/cache/wranglr-local/wranglr")
	names := map[string]bool{}
	for _, skill := range e.skills {
		if skill.Name == "" || skill.Path == "" {
			return nil, skillGuidance("incomplete Codex skill discovery")
		}
		affiliated := strings.HasPrefix(skill.Plugin, "wranglr@") || strings.HasPrefix(skill.Name, "wranglr:") || within(cache, skill.Path)
		if !affiliated {
			for _, required := range e.required {
				local := strings.TrimPrefix(required, "wranglr:")
				if skill.Name == local || strings.HasSuffix(skill.Name, ":"+local) {
					return nil, skillGuidance("ambiguous Wranglr discovery; competing skill shadows " + required)
				}
			}
			continue
		}
		if skill.Plugin != pluginID || names[skill.Name] || !strings.HasPrefix(skill.Name, "wranglr:") {
			if slices.Contains(e.required, setupSkill) {
				return nil, skillGuidance("Ambiguous Wranglr skills. Inspect the selected home and effective configuration, then install or enable only the intended plugin.")
			}
			return nil, errors.New("ambiguous Wranglr discovery; install or enable only the intended Lead")
		}
		name := strings.TrimPrefix(skill.Name, "wranglr:")
		switch name {
		case "wranglr-lead", "wranglr-setup", "wranglr-execution", "wranglr-review":
		default:
			return nil, skillGuidance("unexpected Wranglr skill")
		}
		mustEnable := slices.Contains(e.required, skill.Name) || p.installPolicy && !(allowDisabledSetup && skill.Name == setupSkill)
		if skill.Enabled == nil || mustEnable && !*skill.Enabled {
			return nil, skillGuidance(fmt.Sprintf("enable Codex skill $%s from %s. Inspect effective configuration", skill.Name, pluginID))
		}
		root := filepath.Dir(filepath.Dir(filepath.Dir(skill.Path)))
		version := filepath.Base(root)
		if !stablePluginVersion.MatchString(version) {
			return nil, skillGuidance(fmt.Sprintf("invalid Wranglr skill version. Follow manual upgrade instructions to install version %s or a compatible release", pluginVersion))
		}
		if root != filepath.Join(cache, version) || skill.Path != filepath.Join(root, "skills", name, "SKILL.md") || e.root != "" && root != e.root {
			return nil, skillGuidance("unexpected Wranglr skill path")
		}
		e.root, e.version = root, version
		// A disabled Setup still counts as present for duplicate and partial-state checks.
		names[skill.Name] = true
	}
	if e.root != "" {
		for _, skill := range e.skills {
			if skill.Plugin == pluginID {
				if _, err := e.files.read(skill.Path, smallFileLimit); err != nil {
					return nil, skillStage("verify installed skill", err)
				}
			}
		}
		version, err := e.files.manifest(e.root)
		if err != nil {
			return nil, skillStage("verify installed plugin manifest", err)
		}
		if version != e.version {
			return nil, skillGuidance("installed plugin manifest disagrees with cache version")
		}
		e.contractErr = e.files.compatibility(e.root, version)
	}
	return names, nil
}

func (e *pluginEvidence) classify(expected, home string, names map[string]bool) (bool, error) {
	for id := range e.config.Plugins {
		if name, market, _ := strings.Cut(id, "@"); (name == "wranglr" || market == localMarket) && id != pluginID {
			return false, skillGuidance("conflicting Wranglr plugin in effective configuration")
		}
	}
	if err := e.registration(home, expected); err != nil {
		return false, err
	}
	raw, explicit := e.config.Plugins[pluginID]
	if explicit {
		var cfg struct{ Enabled *bool }
		if json.Unmarshal(raw, &cfg) != nil || cfg.Enabled == nil {
			return false, skillGuidance("explicit Wranglr configuration needs manual inspection")
		}
		if !*cfg.Enabled {
			return false, skillGuidance("Wranglr explicitly disabled; set enabled = true only if intended")
		}
	}
	// Codex may substitute the catalog version. Require the snapshot to explain it.
	pin, pinned := strings.CutPrefix(e.ref, "plugin-v")
	if e.market != "" {
		snapshot, err := e.files.manifest(filepath.Join(e.market, "wranglr"))
		if err != nil {
			return false, skillStage("verify marketplace snapshot", err)
		}
		wrongPin := pinned && (pin != snapshot || e.installed && pin != e.version)
		unexplainedVersion := e.listing.PluginID != "" && e.listing.Version != snapshot && e.listing.Version != e.version
		if wrongPin || unexplainedVersion {
			return false, skillGuidance("marketplace snapshot, release pin or listed version disagrees with installed evidence")
		}
	}
	if e.installed && explicit {
		for _, name := range e.required {
			if !names[name] {
				return false, skillGuidance(fmt.Sprintf("install or enable $%s from %s", name, pluginID))
			}
		}
		v := e.listing
		if e.root == "" || v.InstalledPath != nil && *v.InstalledPath != e.root || v.InstalledVersion != nil && *v.InstalledVersion != e.version {
			return false, skillGuidance("native installed path or version disagrees with installed manifest")
		}
		if e.contractErr != nil {
			return false, e.contractErr
		}
		if expected != "" && e.version != pluginVersion {
			return false, errors.New("archive installation did not yield the exact requested release")
		}
		return true, nil
	}
	// A dangling link or a redirected cache must not look like absence.
	cache := filepath.Join(home, "plugins/cache/wranglr-local/wranglr")
	for path := cache; path != home; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.IsDir() || path == cache {
			return false, skillGuidance("partial or redirected Wranglr cache; inspect it before manual recovery")
		}
	}
	if !explicit && !e.installed && len(names) == 0 && e.ref != "" {
		return false, skillGuidance("Wranglr plugin missing. Run codex plugin add wranglr@wranglr-local for the verified Git registration")
	}
	if explicit || e.installed || len(names) != 0 || e.market != expected {
		return false, skillGuidance(fmt.Sprintf("partial Wranglr state: inspect %s and $%s before manual recovery", pluginID, leadSkill))
	}
	return false, nil
}
