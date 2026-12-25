package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const localMarket = "wranglr-local"

type pluginClient struct {
	cwd, home, selected string
	anchor              *os.Root
	explicit            bool
	identity            os.FileInfo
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

func (p pluginClient) checkVersion() error {
	ctx, cancel := context.WithTimeout(context.Background(), nativeTimeout)
	defer cancel()
	out, err := p.output(ctx, "--version")
	if err == nil {
		err = requireToolVersion("codex", "codex-cli ", strings.TrimSpace(string(out)), minimumCodex)
	} else if !errors.Is(err, errPluginHomeChanged) {
		err = fmt.Errorf("install Codex CLI 0.172.0 or newer on PATH and retry: %w", err)
	}
	if err != nil {
		return pluginStep("check Codex version", err)
	}
	return nil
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

type pluginEvidence struct {
	config    pluginConfig
	skills    []pluginSkill
	market    string
	installed bool
}

func (p pluginClient) discovery(e *pluginEvidence, includeSkills bool) (err error) {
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
		return fmt.Errorf("Codex initialized in unexpected home %s", startup.CodexHome)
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
	if !includeSkills {
		return nil
	}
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

type pluginSource struct{ SourceType, Source string }
type pluginListing struct {
	PluginID, Name, MarketplaceName, Version string
	Installed, Enabled                       *bool
	MarketplaceSource                        pluginSource
	Source                                   struct{ Source, Path string }
}

func (p pluginClient) listings(e *pluginEvidence) error {
	var markets struct {
		Marketplaces []struct {
			Name, Root        string
			MarketplaceSource pluginSource
		}
	}
	if err := p.plugin(&markets, "marketplace", "list", "--json"); err != nil {
		return err
	}
	if markets.Marketplaces == nil {
		return errors.New("missing marketplace list")
	}
	for _, m := range markets.Marketplaces {
		if m.Name == "" {
			return errors.New("ambiguous marketplace identity")
		}
		if m.Name != localMarket {
			continue
		}
		if e.market != "" || !filepath.IsAbs(m.Root) || m.MarketplaceSource != (pluginSource{"local", m.Root}) {
			return errors.New("ambiguous wranglr-local marketplace registration")
		}
		e.market = m.Root
	}
	var plugins struct{ Installed, Available []pluginListing }
	if err := p.plugin(&plugins, "list", "--marketplace", localMarket, "--json"); err != nil {
		return err
	}
	if plugins.Installed == nil || plugins.Available == nil {
		return errors.New("incomplete native plugin listing")
	}
	for i, v := range append(plugins.Installed, plugins.Available...) {
		if v.Name == "" || v.MarketplaceName == "" || v.PluginID != v.Name+"@"+v.MarketplaceName {
			return errors.New("ambiguous native plugin identity")
		}
		if v.Name != "wranglr" && v.MarketplaceName != localMarket {
			continue
		}
		if i >= len(plugins.Installed) || v.PluginID != pluginID || e.installed || v.Installed == nil || !*v.Installed {
			return errors.New("partial or ambiguous Wranglr plugin listing")
		}
		if v.Enabled == nil || !*v.Enabled {
			return errors.New("Wranglr is disabled or ambiguous; check enabled in the effective plugin configuration")
		}
		if v.Version != pluginVersion {
			return fmt.Errorf("manually upgrade %s from %s: install version %s using the README", pluginID, v.Version, pluginVersion)
		}
		if e.market == "" || v.MarketplaceSource != (pluginSource{"local", e.market}) || v.Source.Source != "local" || v.Source.Path != filepath.Join(e.market, "wranglr") {
			return errors.New("installed plugin source disagrees with marketplace")
		}
		e.installed = true
	}
	return nil
}

func (p pluginClient) inspect(expected string, allowDisabledSetup bool) (bool, error) {
	var e pluginEvidence
	names, err := p.discoveredNames(&e, allowDisabledSetup)
	if err != nil {
		return false, err
	}
	if err := p.listings(&e); err != nil {
		return false, err
	}
	if err := p.checkHome(); err != nil {
		return false, err
	}
	return e.classify(expected, p.home, names)
}

func (p pluginClient) discoveredNames(e *pluginEvidence, allowDisabledSetup bool) (map[string]bool, error) {
	if err := p.discovery(e, true); err != nil {
		return nil, err
	}
	cache := filepath.Join(p.home, "plugins/cache/wranglr-local/wranglr")
	names := map[string]bool{}
	for _, skill := range e.skills {
		if skill.Name == "" || skill.Path == "" {
			return nil, errors.New("incomplete Codex skill discovery")
		}
		if skill.Plugin != pluginID && !strings.HasPrefix(skill.Name, "wranglr:") && skill.Name != "wranglr-lead" && !within(cache, skill.Path) {
			continue
		}
		if skill.Plugin != pluginID || names[skill.Name] || !strings.HasPrefix(skill.Name, "wranglr:") {
			return nil, errors.New("ambiguous Wranglr discovery; install or enable only the intended Lead")
		}
		enabled := skill.Enabled != nil && *skill.Enabled
		if !allowDisabledSetup || skill.Name != setupSkill || skill.Enabled == nil || enabled {
			native := nativeSkill{Name: skill.Name, Path: skill.Path, Plugin: skill.Plugin, Enabled: enabled}
			if err := requireSkill([]nativeSkill{native}, skill.Name); err != nil {
				return nil, fmt.Errorf("%w; follow manual upgrade or enable instructions", err)
			}
		}
		name := strings.TrimPrefix(skill.Name, "wranglr:")
		if !fs.ValidPath(name) || strings.Contains(name, "/") || skill.Path != filepath.Join(cache, pluginVersion, "skills", name, "SKILL.md") {
			return nil, errors.New("unexpected Wranglr skill path")
		}
		// A disabled Setup still counts as present for duplicate and partial-state checks.
		names[skill.Name] = true
	}
	return names, nil
}

func (e pluginEvidence) classify(expected, home string, names map[string]bool) (bool, error) {
	for id := range e.config.Plugins {
		if name, _, ok := strings.Cut(id, "@"); ok && name == "wranglr" && id != pluginID {
			return false, errors.New("conflicting Wranglr plugin in effective configuration")
		}
	}
	market, configured := e.config.Marketplaces[localMarket]
	if configured {
		var m struct {
			Source string
			Type   string `json:"source_type"`
		}
		if json.Unmarshal(market, &m) != nil || m.Type != "local" || m.Source != e.market || e.market == "" {
			return false, errors.New("conflicting effective wranglr-local configuration")
		}
	}
	if configured != (e.market != "") || expected != "" && expected != e.market {
		return false, errors.New("unexpected marketplace registration change")
	}
	raw, explicit := e.config.Plugins[pluginID]
	if explicit {
		var cfg struct{ Enabled *bool }
		if json.Unmarshal(raw, &cfg) != nil || cfg.Enabled == nil {
			return false, errors.New("explicit Wranglr configuration needs manual inspection")
		}
		if !*cfg.Enabled {
			return false, errors.New("Wranglr explicitly disabled; set enabled = true only if intended")
		}
	}
	if e.installed && explicit && names[leadSkill] {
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
			return false, errors.New("partial or redirected Wranglr cache; inspect it before manual recovery")
		}
	}
	if explicit || e.installed || len(names) != 0 || e.market != expected {
		return false, fmt.Errorf("partial Wranglr state: inspect %s and $%s before manual recovery", pluginID, leadSkill)
	}
	return false, nil
}
