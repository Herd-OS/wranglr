package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func (c cli) pluginInstall() error {
	p, err := resolvePluginClient("")
	if err != nil {
		return err
	}
	defer p.anchor.Close()
	if err := c.ensurePlugin(&p, false); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "%s version %s is enabled.\n", pluginID, p.version)
	return nil
}

func (c cli) offerPlugin() bool {
	f, ok := c.in.(*os.File)
	if !ok {
		return false
	}
	if _, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ); err != nil {
		return false
	}
	fmt.Fprintf(c.err, "Install %s v%s from the matching Wranglr release? [y/N] ", pluginID, pluginVersion)
	answer, err := bufio.NewReader(f).ReadString('\n')
	answer = strings.ToLower(strings.TrimSpace(answer))
	return err == nil && (answer == "yes" || answer == "y")
}

func (c cli) ensurePlugin(p *pluginClient, offer bool) (err error) {
	defer func() {
		if err != nil {
			err = p.recovery(err)
		}
	}()
	if _, err := p.checkVersion(); err != nil {
		return err
	}
	current, err := p.inspect("", true)
	if err != nil {
		return pluginStep("inspect Wranglr plugin", err)
	}
	if current {
		return nil
	}
	if offer && !c.offerPlugin() {
		return pluginStep("offer Wranglr plugin", errors.New("install or enable the Lead before startup: run wranglr plugin install"))
	}
	return p.install()
}

// Keep trusted operation names separate from details that may contain
// recovery advice or paths which are unsafe to recommend after drift.
type pluginFailure struct {
	step string
	err  error
}

func (e *pluginFailure) Error() string { return e.step + ": " + e.err.Error() }
func (e *pluginFailure) Unwrap() error { return e.err }

func pluginStep(step string, err error) error {
	return &pluginFailure{step, err}
}

func (p pluginClient) recovery(err error) error {
	selected := pluginDisplay(p.selected)
	if errors.Is(err, errPluginHomeChanged) || p.checkHome() != nil {
		var steps []string
		for {
			failure, ok := errors.AsType[*pluginFailure](err)
			if !ok {
				break
			}
			steps = append(steps, failure.step)
			err = failure.err
		}
		steps = append(steps, errPluginHomeChanged.Error())
		return fmt.Errorf("%s. Original Codex home selection: %s. Verify the original Codex home before manual recovery.", strings.Join(steps, ": "), selected)
	}
	detail := pluginDisplay(err.Error())
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%s. Codex did not respond in time; retry the command.", detail)
	}
	return fmt.Errorf("%s. Intended Codex home: %s. Inspect effective configuration, 'codex plugin marketplace list --json' and 'codex plugin list --marketplace %s --json', then follow the README manual install, upgrade or recovery steps.", detail, selected, localMarket)
}

func (p *pluginClient) install() error {
	if err := p.checkHome(); err != nil {
		return pluginStep("lock Codex home", err)
	}
	lock, err := p.anchor.Open(".")
	if err != nil {
		return pluginStep("open Codex home for locking", err)
	}
	defer lock.Close()
	info, err := lock.Stat()
	if err != nil || !os.SameFile(info, p.identity) {
		return pluginStep("lock Codex home", errPluginHomeChanged)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return pluginStep("lock Codex home", fmt.Errorf("%w; wait for other installs to finish and retry wranglr plugin install", err))
	}
	archive, err := downloadPlugin()
	if err != nil {
		return pluginStep("fetch verified Wranglr release v"+pluginVersion, fmt.Errorf("%w; check release availability and retry wranglr plugin install", err))
	}
	if err := p.checkHome(); err != nil {
		return pluginStep("stage Wranglr package", err)
	}
	current, err := p.inspect("", false)
	if err != nil {
		return pluginStep("before marketplace add", err)
	}
	if current {
		return errors.New("another client installed Wranglr")
	}
	return p.stageAndAdd(bytes.NewReader(archive))
}

func (p *pluginClient) stageAndAdd(archive io.Reader) error {
	if err := p.checkHome(); err != nil {
		return pluginStep("stage Wranglr package", err)
	}
	stage, err := extractPlugin(p.anchor, archive)
	if err != nil {
		return pluginStep("verify Wranglr package", err)
	}
	// The native marketplace points at this directory even after a partial
	// operation. Never remove a source another client may now be using.
	if err := p.addPlugin(stage); err != nil {
		if errors.Is(err, errPluginHomeChanged) {
			return err
		}
		if changed := p.checkHome(); changed != nil {
			return fmt.Errorf("%w: %w", err, changed)
		}
		return fmt.Errorf("%w (retained source %s)", err, stage.path)
	}
	return nil
}

func (p pluginClient) beforeAdd(stage pluginStage, expected string) error {
	if err := p.checkHome(); err != nil {
		return err
	}
	current, err := p.inspect(expected, false)
	if err != nil {
		return err
	}
	if current {
		return errors.New("another client installed Wranglr")
	}
	// Listing plugins can race a registration or configuration change.
	// Re-read the target from native listings, then fresh effective discovery.
	var fresh pluginEvidence
	if err := p.listings(&fresh); err != nil {
		return err
	}
	names, err := p.discoveredNames(&fresh, false)
	if err != nil {
		return err
	}
	if err := p.checkHome(); err != nil {
		return err
	}
	if err := fresh.requirePending(expected, p.home, names); err != nil {
		return err
	}
	// A skills/list request can outlive both earlier snapshots. Query
	// registration and effective configuration again in fresh processes.
	var latest pluginEvidence
	if err := p.listings(&latest); err != nil {
		return err
	}
	if err := p.discovery(&latest, false); err != nil {
		return err
	}
	if err := p.checkHome(); err != nil {
		return err
	}
	if err := latest.requirePending(expected, p.home, names); err != nil {
		return err
	}
	if err := stage.verify(); err != nil {
		return pluginStep("verify marketplace source", err)
	}
	return p.checkHome()
}

func (e pluginEvidence) requirePending(expected, home string, names map[string]bool) error {
	if e.installed || e.market != expected {
		return errors.New("Wranglr registration or installation changed")
	}
	_, err := e.classify(expected, home, names)
	return err
}

func (p *pluginClient) addPlugin(stage pluginStage) error {
	var market struct {
		MarketplaceName, InstalledRoot string
		AlreadyAdded                   *bool
	}
	if err := p.beforeAdd(stage, ""); err != nil {
		return pluginStep("before marketplace add", err)
	}
	if err := p.plugin(&market, "marketplace", "add", "--json", stage.path); err != nil {
		return err
	}
	if market.MarketplaceName != localMarket || market.InstalledRoot != stage.path || market.AlreadyAdded == nil || *market.AlreadyAdded {
		return pluginStep("marketplace add", errors.New("returned an unexpected registration"))
	}
	var installed struct{ PluginID, Name, MarketplaceName, Version, InstalledPath string }
	if err := p.beforeAdd(stage, stage.path); err != nil {
		return pluginStep("before plugin add", err)
	}
	if err := p.plugin(&installed, "add", "--json", pluginID); err != nil {
		return err
	}
	if installed.PluginID != pluginID || installed.Name != "wranglr" || installed.MarketplaceName != localMarket || installed.Version != pluginVersion || installed.InstalledPath != filepath.Join(p.home, "plugins/cache/wranglr-local/wranglr", pluginVersion) {
		return pluginStep("plugin add", errors.New("returned an unexpected installation"))
	}
	current, err := p.inspect(stage.path, false)
	if err != nil {
		return pluginStep("verify installed Lead", err)
	}
	if !current {
		return pluginStep("verify installed Lead", errors.New("matching enabled skill missing"))
	}
	if err := stage.verify(); err != nil {
		return pluginStep("verify marketplace source", err)
	}
	return nil
}
