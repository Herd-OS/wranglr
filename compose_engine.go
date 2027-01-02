package main

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
)

//go:embed compose_assets/compose.json
var composeTemplate string

const (
	composeOwnerLabel    = "org.wranglr.owner"
	composeSocket        = "unix:///var/run/docker.sock"
	composeJournal       = "owner.json"
	composeGuestBinary   = "/usr/local/bin/wranglr-compose"
	composeGuestCodex    = "/usr/local/bin/codex"
	composeGuestAuth     = "/run/wranglr-native-auth.json"
	composeTmpfsOptions  = "rw,exec,nosuid,nodev,mode=1777"
	composeReadOnlyTurn  = "read-only-turn"
	composeReadOnlyProbe = "read-only-probe"
)

func composeModelTurn(action string) bool {
	return action == "turn" || action == composeReadOnlyTurn || action == composeReviewTurn
}

func composeReadOnlyAction(action string) bool {
	return action == composeReadOnlyTurn || action == composeReadOnlyProbe
}

func composeTurnAction(req composeGuestRequest) string {
	if req.Job.Review != nil {
		return composeReviewTurn
	}
	if req.Version == 1 || req.Job.Implementation == nil {
		return composeReadOnlyTurn
	}
	return "turn"
}

var dockerID = regexp.MustCompile(`^[0-9a-f]{64}$`)

type composeClaim struct {
	Name, ID                  string
	ExecutableSource          string `json:",omitempty"`
	ReviewOperation           string `json:",omitempty"`
	RetentionIdentityVerified bool   `json:",omitempty"`
	// Retain the original journal key so earlier mount conflicts stay fenced.
	ReviewInspectionConflict bool `json:"ReviewMountConflict,omitempty"`
}

type composeOwner struct {
	ValidationProof            string `json:",omitempty"`
	Binding                    string
	GuestCopy                  string `json:",omitempty"`
	Name                       string
	Nonce, Daemon              string
	Image                      string
	Permanent                  bool
	ReviewUncertain            bool   `json:"ReviewUncertain,omitempty"`
	RetentionVolumeRoot        string `json:",omitempty"`
	Claims                     map[string]bool
	Volume, Network, Container composeClaim
}

type composeEngine struct {
	dir, binary, docker string
	settings            composeSettings
	owner               composeOwner
	authOwner           composeAuthOwner
	reviewOperation     string
	terminalVolume      bool
	beforeVolumeCreate  func()
	volumeClaimSync     func(string) error

	terminalReviewAttached func(string)
}

func newComposeEngine(dir string, s composeSettings) (composeEngine, error) {
	e := composeEngine{dir: dir, settings: s}
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return e, errors.New("managed Compose execution requires the Linux amd64 host build and the local rootful Docker daemon")
	}
	docker, err := exec.LookPath("docker")
	if err != nil {
		return e, errors.New("install Docker and the Compose CLI plugin for the selected managed runner")
	}
	e.docker, err = filepath.Abs(docker)
	if err != nil {
		return e, err
	}
	client := filepath.Join(dir, "docker-client")
	if err := os.Mkdir(client, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return e, err
	}
	if err := requireEmptyDirectory(client); err != nil {
		return e, fmt.Errorf("private Docker client configuration must be an empty directory: %w", err)
	}
	return e, nil
}

func (e composeEngine) dockerCommand(ctx context.Context, args ...string) *exec.Cmd {
	all := []string{"--config", filepath.Join(e.dir, "docker-client"), "--host", composeSocket}
	cmd := boundedCommand(ctx, "/", e.docker, append(all, args...)...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + e.dir}
	for _, key := range []string{"TMPDIR", defaultScratchEnv} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	return cmd
}

func (e composeEngine) dockerOutput(ctx context.Context, args ...string) (string, error) {
	cmd := e.dockerCommand(ctx, args...)
	var out, stderr limitedOutput
	cmd.Stdout = &out
	networkCreate := len(args) >= 2 && args[0] == "network" && args[1] == "create"
	if networkCreate {
		cmd.Stderr = &stderr
	}
	if err := cmd.Run(); err != nil || out.truncated {
		if e.terminalVolume && len(args) >= 2 && args[0] == "volume" && args[1] == "create" && cmd.Process == nil {
			return "", errors.Join(errDockerVolumeCreateNotStarted, err)
		}
		if networkCreate {
			return "", &networkCreateError{
				status: networkCreateStatus(cmd, err), stdoutOverflow: out.truncated,
				detail: networkCreateDetail(&stderr), cause: errors.Join(err, ctx.Err()),
			}
		}
		return "", fmt.Errorf("Docker %s failed or returned unbounded output: %w", args[0], errors.Join(err, ctx.Err()))
	}
	return strings.TrimSpace(out.buffer.String()), nil
}

type networkCreateError struct {
	status, detail string
	stdoutOverflow bool
	cause          error
}

func (e *networkCreateError) Unwrap() error { return e.cause }

func (e *networkCreateError) Error() string {
	message := "Docker network create failed: " + e.status
	if e.stdoutOverflow {
		message += ", stdout exceeded output limit"
	}
	return message + ", " + e.detail
}

func networkCreateStatus(cmd *exec.Cmd, err error) string {
	if state := cmd.ProcessState; state != nil {
		if code := state.ExitCode(); code >= 0 {
			return fmt.Sprintf("exit status %d", code)
		}
		if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return "process terminated by signal"
		}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "process canceled"
	}
	if cmd.Process == nil {
		return "process could not start"
	}
	return "process wait failed"
}

func networkCreateDetail(stderr *limitedOutput) string {
	if stderr.truncated {
		return "Docker stderr truncated and omitted"
	}
	switch strings.TrimSuffix(stderr.buffer.String(), "\n") {
	case "Error response from daemon: all predefined address pools have been fully subnetted",
		"Error response from daemon: could not find an available, non-overlapping IPv4 address pool among the defaults to assign to the network":
		return "Docker reported address pool exhaustion"
	default:
		return "Docker stderr omitted"
	}
}

func (e composeEngine) readiness(ctx context.Context) error {
	engine, err := e.dockerOutput(ctx, "version", "--format", "{{.Server.Version}}")
	if err != nil || engine != e.settings.EngineVersion {
		return errors.New("local Docker Engine unavailable or its version differs from compose.toml")
	}
	plugin, err := e.dockerOutput(ctx, "compose", "version", "--short")
	if err != nil || plugin != e.settings.ComposeVersion {
		return errors.New("Docker Compose unavailable or its version differs from compose.toml")
	}
	// Docker can omit Volumes entirely when an image declares none.
	image, err := e.dockerOutput(ctx, "image", "inspect", "--format", `{{.Id}} {{.Os}}/{{.Architecture}} {{json (index .Config "Volumes")}}`, e.settings.Image)
	if err != nil || (image != e.settings.Image+" linux/amd64 null" && image != e.settings.Image+" linux/amd64 {}") {
		return errors.New("preload the approved Linux amd64 image by ID without implicit image volumes")
	}
	return nil
}

func lockComposeOwner(evidence, id string, s composeSettings, strict bool) (composeEngine, func(), error) {
	if !filepath.IsAbs(evidence) || filepath.Clean(evidence) != evidence ||
		!filepath.IsLocal(id) || filepath.Base(id) != id || filepath.Base(filepath.Dir(evidence)) != id {
		return composeEngine{}, nil, errors.New("managed Compose requires a canonical job or proof state path")
	}
	actual, err := canonicalPath(evidence)
	if err != nil || actual != evidence {
		return composeEngine{}, nil, errors.New("managed Compose state path traverses a link")
	}
	dir := filepath.Join(filepath.Dir(evidence), "compose-owner")
	mkdir := os.Mkdir(dir, 0700)
	if mkdir != nil && !errors.Is(mkdir, os.ErrExist) {
		return composeEngine{}, nil, mkdir
	}
	actual, err = canonicalPath(dir)
	if err != nil || actual != dir {
		return composeEngine{}, nil, errors.New("managed Compose ownership directory traverses a link")
	}
	lock, err := os.Open(dir)
	if err != nil {
		return composeEngine{}, nil, err
	}
	closeOwner := func() { _ = lock.Close() }
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		closeOwner()
		return composeEngine{}, nil, errors.New("managed Compose boundary has an active claim")
	}
	var owner composeOwner
	var readErr error
	if strict {
		readErr = readReviewRetentionOwner(dir, &owner)
		if readErr != nil && !(mkdir == nil && errors.Is(readErr, os.ErrNotExist)) {
			closeOwner()
			return composeEngine{}, nil, readErr
		}
	}
	e, err := newComposeEngine(dir, s)
	if err == nil {
		if strict {
			e.owner, err = owner, readErr
		} else {
			err = readJSON(dir, composeJournal, &e.owner)
		}
		if mkdir == nil && errors.Is(err, os.ErrNotExist) {
			e.owner = newComposeOwner(evidence, id, s.Image)
			err = e.save()
		}
		if err == nil && (e.owner.Binding != id || e.owner.Image != s.Image || e.owner.Nonce == "" ||
			e.owner.Name != composeOwnerName(evidence, e.owner.Nonce) || e.owner.Claims == nil) {
			err = errors.New("managed Compose owner record differs from the exact job and image")
		}
	}
	if err != nil {
		closeOwner()
		return composeEngine{}, nil, err
	}
	return e, closeOwner, nil
}

func newComposeOwner(evidence, id, image string) composeOwner {
	nonce := rand.Text()
	return composeOwner{Binding: id, Nonce: nonce, Name: composeOwnerName(evidence, nonce), Image: image, Claims: map[string]bool{}}
}

func composeOwnerName(evidence, nonce string) string {
	return "wranglr-" + digestBytes([]byte(evidence + "\x00" + nonce))[:32]
}

func (e *composeEngine) bindDaemon(ctx context.Context) error {
	return e.bindExpectedDaemon(ctx, "")
}

func (e *composeEngine) bindExpectedDaemon(ctx context.Context, expected string) error {
	daemon, err := e.dockerOutput(ctx, "info", "--format", "{{.ID}}")
	if err != nil || daemon == "" || strings.ContainsAny(daemon, " \r\n\t") {
		return errors.New("local Docker daemon identity is unavailable")
	}
	if expected != "" && expected != daemon {
		return errors.New("local Docker daemon differs from the approved boundary")
	}
	if e.owner.Daemon == daemon {
		return nil
	}
	if e.owner.Daemon != "" {
		return errors.New("local Docker daemon differs from the registered owner")
	}
	e.owner.Daemon = daemon
	return e.save()
}

func (e *composeEngine) save() error {
	return replaceJSON(e.dir, composeJournal, ".owner-", e.owner, true)
}

func (e *composeEngine) claim(key string) error {
	if e.owner.Permanent || e.owner.Claims[key] || e.owner.Container.Name != "" {
		return errors.New("managed Compose launch is closed, duplicate, or has unresolved transport")
	}
	e.owner.Claims[key] = true
	return e.save()
}

func (e composeEngine) exists(ctx context.Context, kind, name string) (bool, error) {
	// Enumerate actual names so absence never depends on a prefix or a
	// resource-specific interpretation of a Docker name filter.
	args := []string{kind, "ls"}
	if kind == "container" {
		args = append(args, "--all", "--format", "{{.Names}}")
	} else {
		args = append(args, "--format", "{{.Name}}")
	}
	out, err := e.dockerOutput(ctx, args...)
	if err != nil {
		return false, err
	}
	return slices.Contains(strings.Fields(out), name), nil
}

func (e composeEngine) registeredPresent(ctx context.Context, kind string, claim composeClaim) (bool, error) {
	if claim.ID == "" || kind == "volume" {
		return e.exists(ctx, kind, claim.Name)
	}
	args := []string{kind, "ls", "--no-trunc", "--format", "{{.ID}}"}
	if kind == "container" {
		args = append(args, "--all")
	}
	out, err := e.dockerOutput(ctx, args...)
	if err != nil {
		return false, err
	}
	return slices.Contains(strings.Fields(out), claim.ID), nil
}

type composeResource struct {
	ID         string `json:"Id"`
	Name       string
	Image      string
	Labels     map[string]string
	Driver     string
	Mountpoint string
	Containers map[string]json.RawMessage
	Path       string
	Args       []string
	Mounts     []struct {
		Type, Name, Source, Destination string
		RW                              bool
	}
	Config struct {
		Labels         map[string]string
		User           string
		Tty, OpenStdin bool
	}
	HostConfig struct {
		PidsLimit                  int64
		PidMode, NetworkMode       string
		Privileged, ReadonlyRootfs bool
		Tmpfs                      map[string]string
		Binds                      []string
		Mounts                     []composeVolumeMount
	}
	State struct {
		Pid, ExitCode int
		Status        string
	}
}

type composeVolumeMount struct {
	Type, Source, Target string
	ReadOnly             bool
	VolumeOptions        struct {
		Subpath string
	}
}

func (e composeEngine) inspectResource(ctx context.Context, kind string, claim composeClaim) (composeResource, error) {
	var r composeResource
	address := claim.Name
	if claim.ID != "" && kind != "volume" {
		address = claim.ID
	}
	data, err := e.dockerOutput(ctx, kind, "inspect", "--format", "{{json .}}", address)
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal([]byte(data), &r); err != nil {
		return r, err
	}
	labels := r.Labels
	if kind == "container" {
		labels = r.Config.Labels
		if r.Image != e.owner.Image || labels["com.docker.compose.project"] != e.owner.Name || labels["com.docker.compose.service"] != "job" {
			return r, errors.New("container has a different image or Compose identity")
		}
	}
	if kind == "volume" {
		r.ID = r.Name
		if r.Driver != "local" {
			return r, errors.New("managed Compose requires an owned local volume")
		}
	}
	if kind == "network" && r.Driver != "bridge" {
		return r, errors.New("managed Compose requires an owned bridge network")
	}
	if (claim.ID == "" || kind == "volume") && strings.TrimPrefix(r.Name, "/") != claim.Name || labels[composeOwnerLabel] != e.owner.Name ||
		r.ID == "" || claim.ID != "" && claim.ID != r.ID || kind != "volume" && !dockerID.MatchString(r.ID) {
		return r, fmt.Errorf("cannot prove exact %s ownership", kind)
	}
	return r, nil
}

func (e composeEngine) verifyContainer(r composeResource, action string) error {
	if r.HostConfig.PidsLimit != composeTaskLimit(action) {
		return errors.New("Compose container differs from the approved task limit")
	}
	return e.verifyContainerLaunch(r, action, false, "")
}

func (e composeEngine) verifyContainerLaunch(r composeResource, action string, retaining bool, volumeRoot string) error {
	network := "none"
	if composeModelTurn(action) {
		network = e.owner.Network.Name
		if retaining && network == "" {
			// A previous retention stop may have reaped the detached bridge.
			network = e.owner.Name + "-network"
		}
	}
	if r.Path != composeGuestBinary || !slices.Equal(r.Args, []string{composeRunner, "guest", action}) ||
		r.Config.User != "0:0" || r.Config.Tty || !r.Config.OpenStdin ||
		r.HostConfig.PidMode != "" || r.HostConfig.NetworkMode != network ||
		r.HostConfig.Privileged || !r.HostConfig.ReadonlyRootfs ||
		len(r.HostConfig.Tmpfs) != 1 || r.HostConfig.Tmpfs["/tmp"] != composeTmpfsOptions {
		return errors.New("Compose container differs from the approved isolated launch shape")
	}
	return e.verifyContainerMounts(r, action, retaining, volumeRoot)
}

func (e composeEngine) verifyContainerMounts(r composeResource, action string, retaining bool, volumeRoot string) error {
	want := map[string]bool{composeGuestBinary: false}
	if composeReviewViewAction(action) {
		want[composeReviewView] = false
	} else if composeReadOnlyAction(action) {
		want[composeWork+"/checkout"], want[composeWork+"/.runner"] = false, false
	} else {
		want[composeWork] = false
	}
	if composeModelTurn(action) {
		want[composeGuestAuth] = false
	}
	sawTmpfs := false
	for _, m := range r.Mounts {
		if m.Type == "tmpfs" && m.Destination == "/tmp" && !sawTmpfs {
			sawTmpfs = true
			continue
		}
		if seen, exists := want[m.Destination]; !exists || seen {
			return errors.New("unexpected Compose mount")
		}
		if retaining && m.Type == "volume" && (volumeRoot == "" || m.Source != volumeRoot) {
			return errors.New("Compose volume mount differs from the inspected owned volume mountpoint")
		}
		switch m.Destination {
		case composeWork:
			if m.Type != "volume" || !m.RW || m.Name != e.owner.Volume.Name {
				return errors.New("job storage differs from registered ownership")
			}
		case composeWork + "/checkout", composeWork + "/.runner":
			subpath := filepath.Base(m.Destination)
			readOnly := subpath == "checkout"
			if m.Type != "volume" || m.RW == readOnly || m.Name != e.owner.Volume.Name ||
				!slices.ContainsFunc(r.HostConfig.Mounts, func(spec composeVolumeMount) bool {
					return spec.Type == "volume" && spec.Source == m.Name && spec.Target == m.Destination &&
						spec.ReadOnly == readOnly && spec.VolumeOptions.Subpath == subpath
				}) {
				return errors.New("read-only Compose checkout or private state mount differs from the approved subpath")
			}
		case composeReviewView:
			if m.Type != "volume" || m.RW || m.Name != e.owner.Volume.Name ||
				!slices.ContainsFunc(r.HostConfig.Mounts, func(spec composeVolumeMount) bool {
					return spec.Type == "volume" && spec.Source == m.Name && spec.Target == m.Destination &&
						spec.ReadOnly && spec.VolumeOptions.Subpath == filepath.Base(composeReviewView)
				}) {
				return errors.New("review requires exactly the owned read-only view subpath")
			}
		case composeGuestBinary:
			// Stop runs from its own pinned copy, after the launch copy may
			// already have been unlinked.
			sourceOK := m.Source == e.binary
			if retaining {
				source := e.owner.Container.ExecutableSource
				sourceOK = filepath.IsAbs(source) && m.Source == source
			}
			if m.Type != "bind" || m.RW || !sourceOK {
				return errors.New("managed executable mount differs from the pinned copy")
			}
		case composeGuestAuth:
			if m.Type != "bind" || m.RW || m.Source != e.settings.AuthFile {
				return errors.New("native authentication mount differs from the approved file")
			}
		}
		want[m.Destination] = true
	}
	for _, found := range want {
		if !found {
			return errors.New("Compose did not attach exactly the required job inputs")
		}
	}
	return nil
}

var errDockerVolumeCreateNotStarted = errors.New("terminal Docker volume creation process did not start")

func (e *composeEngine) saveTerminalVolumeClaim() error {
	if err := replaceJSONFile(e.dir, composeJournal, ".owner-", e.owner, true); err != nil {
		return err
	}
	if e.volumeClaimSync != nil {
		return e.volumeClaimSync(e.dir)
	}
	return syncDirectory(e.dir)
}

func (e *composeEngine) rollbackUnstartedClaim(claim *composeClaim, cause error) error {
	// If rollback is interrupted, a visible claim still fences replay.
	*claim = composeClaim{}
	return errors.Join(cause, e.save())
}

func (e *composeEngine) allocate(ctx context.Context, kind string, claim *composeClaim) error {
	if claim.Name != "" {
		if claim.ID == "" {
			return errors.New("boundary resource creation is unresolved")
		}
		_, err := e.inspectResource(ctx, kind, *claim)
		return err
	}
	name := e.owner.Name + "-" + kind
	present, err := e.exists(ctx, kind, name)
	if err != nil || present {
		return errors.New("managed Compose resource name is occupied or cannot be checked")
	}
	claim.Name = name
	if e.terminalVolume && kind == "volume" {
		if err := e.saveTerminalVolumeClaim(); err != nil {
			return e.rollbackUnstartedClaim(claim, err)
		}
	} else if err := e.save(); err != nil {
		return err
	}
	args := []string{kind, "create", "--label", composeOwnerLabel + "=" + e.owner.Name}
	if kind == "network" {
		args = append(args, "--driver", "bridge")
	}
	if kind == "volume" && e.beforeVolumeCreate != nil {
		e.beforeVolumeCreate()
	}
	if _, err := e.dockerOutput(ctx, append(args, name)...); err != nil {
		if errors.Is(err, errDockerVolumeCreateNotStarted) {
			return e.rollbackUnstartedClaim(claim, err)
		}
		return err
	}
	r, err := e.inspectResource(ctx, kind, *claim)
	if err != nil {
		return err
	}
	claim.ID = r.ID
	return e.save()
}

func (e *composeEngine) remove(ctx context.Context, kind string, claim *composeClaim, stop bool) error {
	if claim.Name == "" {
		return nil
	}
	exists, err := e.registeredPresent(ctx, kind, *claim)
	if err != nil {
		return err
	}
	if !exists {
		if claim.ID == "" {
			return fmt.Errorf("absence cannot reconcile unacknowledged %s creation", kind)
		}
		*claim = composeClaim{}
		return e.save()
	}
	r, err := e.inspectResource(ctx, kind, *claim)
	if err != nil {
		return err
	}
	claim.ID = r.ID
	if err := e.save(); err != nil {
		return err
	}
	if kind == "container" && !composeContainerQuiescent(r) {
		if !stop {
			return errors.New("Compose process quiescence is unconfirmed")
		}
		if _, err := e.stopContainer(ctx, *claim); err != nil {
			return err
		}
	}
	if err := e.removeObservedResource(ctx, kind, *claim); err != nil {
		return err
	}
	*claim = composeClaim{}
	return e.save()
}

func composeContainerQuiescent(r composeResource) bool {
	return r.State.Pid == 0 && (r.State.Status == "exited" || r.State.Status == "created")
}

func (e composeEngine) stopContainer(ctx context.Context, claim composeClaim) (composeResource, error) {
	if _, err := e.dockerOutput(ctx, "container", "stop", "--time", "2", claim.ID); err != nil {
		return composeResource{}, err
	}
	after, err := e.inspectResource(ctx, "container", claim)
	if err != nil || after.State.Pid != 0 || after.State.Status != "exited" {
		return after, errors.New("Compose process did not reach an observed exited state")
	}
	return after, nil
}

func (e composeEngine) removeObservedResource(ctx context.Context, kind string, claim composeClaim) error {
	if _, err := e.dockerOutput(ctx, kind, "rm", claim.ID); err != nil {
		return err
	}
	exists, err := e.registeredPresent(ctx, kind, claim)
	if err != nil || exists {
		return fmt.Errorf("%s removal could not be confirmed", kind)
	}
	return nil
}

func (e *composeEngine) stop(ctx context.Context, retain bool) error {
	return e.stopBoundary(ctx, retain, false)
}

func (e *composeEngine) stopBoundary(ctx context.Context, retain, reviewRetain bool) error {
	e.owner.Permanent = true
	if err := e.save(); err != nil {
		return err
	}
	var containerErr error
	if reviewRetain {
		containerErr = e.reapReviewRetentionContainer(ctx, func() (string, error) {
			return e.inspectRetainedVolumeRoot(ctx)
		})
		if containerErr == nil {
			containerErr = e.verifyReviewRetentionContainerAbsence(ctx)
		}
	} else {
		containerErr = e.remove(ctx, "container", &e.owner.Container, true)
	}
	if containerErr != nil {
		if e.guestCopyUnused() {
			containerErr = errors.Join(containerErr, e.releaseGuestCopy())
		}
		if reviewRetain {
			return errors.Join(containerErr, e.reapReviewRetentionBridge(ctx))
		}
		return containerErr
	}
	if err := e.releaseGuestCopy(); err != nil {
		return err
	}
	if reviewRetain && e.owner.ReviewUncertain {
		if err := e.reapReviewRetentionBridge(ctx); err != nil {
			return err
		}
	} else if err := e.remove(ctx, "network", &e.owner.Network, true); err != nil {
		return err
	}
	if err := e.bindDaemon(ctx); err != nil {
		return err
	}
	for _, kind := range []string{"container", "network"} {
		if reviewRetain && kind == "container" {
			if err := e.verifyReviewRetentionContainerAbsence(ctx); err != nil {
				return err
			}
			continue
		}
		if err := e.verifyNoProjectResources(ctx, kind); err != nil {
			return err
		}
	}
	if retain {
		if reviewRetain {
			// Reaping the last attached container can expose the volume to external cleanup.
			_, err := e.inspectRetainedVolumeRoot(ctx)
			return err
		}
		_, err := e.inspectRetainedVolume(ctx)
		return err
	}
	if err := e.remove(ctx, "volume", &e.owner.Volume, true); err != nil {
		return err
	}
	if err := e.bindDaemon(ctx); err != nil {
		return err
	}
	return e.verifyNoProjectResources(ctx, "volume")
}

func (e composeEngine) inspectRetainedVolume(ctx context.Context) (composeResource, error) {
	claim := e.owner.Volume
	if claim.Name != e.owner.Name+"-volume" || claim.ID != claim.Name {
		return composeResource{}, errors.New("retained Compose volume lacks an acknowledged owner claim")
	}
	return e.inspectResource(ctx, "volume", claim)
}

func (e composeEngine) inspectRetainedVolumeRoot(ctx context.Context) (string, error) {
	volume, err := e.inspectRetainedVolume(ctx)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(volume.Mountpoint) || filepath.Clean(volume.Mountpoint) != volume.Mountpoint ||
		strings.ContainsRune(volume.Mountpoint, 0) {
		return "", errors.New("retained Compose volume lacks a canonical absolute mountpoint")
	}
	if root := e.owner.RetentionVolumeRoot; root != "" && volume.Mountpoint != root {
		return "", errors.New("retained Compose volume mountpoint differs from its verified root")
	}
	return volume.Mountpoint, nil
}

func (e composeEngine) verifyNoProjectResources(ctx context.Context, kind string) error {
	survivor, err := e.scanProjectResources(ctx, kind)
	if err != nil {
		return err
	}
	if survivor != "" {
		return fmt.Errorf("cannot verify the absence of %s %s resources", survivor, kind)
	}
	return nil
}

func (e composeEngine) scanProjectResources(ctx context.Context, kind string) (string, error) {
	args := []string{kind, "ls", "--filter", "label=" + composeOwnerLabel + "=" + e.owner.Name, "--format", "{{.Name}}"}
	if kind == "container" {
		args = append(args, "--all")
		args[5] = "{{.Names}}"
	}
	out, err := e.dockerOutput(ctx, args...)
	if err != nil {
		return "", fmt.Errorf("cannot verify the absence of owned %s resources", kind)
	}
	if out != "" {
		return "owned", nil
	}
	if kind == "volume" {
		return "", nil
	}
	args[3] = "label=com.docker.compose.project=" + e.owner.Name
	out, err = e.dockerOutput(ctx, args...)
	if err != nil {
		return "", fmt.Errorf("cannot verify the absence of Compose project %s resources", kind)
	}
	if out != "" {
		return "Compose project", nil
	}
	return "", nil
}

func composeBind(host, guest string) map[string]any {
	return map[string]any{"type": "bind", "source": strings.ReplaceAll(host, "$", "$$"), "target": guest,
		"read_only": true, "bind": map[string]bool{"create_host_path": false}}
}

func composeVolume(target, subpath string, readOnly bool) map[string]any {
	options := map[string]any{"nocopy": true}
	if subpath != "" {
		options["subpath"] = subpath
	}
	return map[string]any{"type": "volume", "source": "work", "target": target, "read_only": readOnly, "volume": options}
}

func composeTaskLimit(action string) int64 {
	switch action {
	case "check", "proof-validate":
		return 1024
	default:
		return 512
	}
}

func (e composeEngine) composeFile(action, name string) ([]byte, error) {
	var model struct {
		Services map[string]map[string]any `json:"services"`
		Volumes  map[string]any            `json:"volumes"`
		Networks map[string]any            `json:"networks,omitempty"`
	}
	if err := json.Unmarshal([]byte(composeTemplate), &model); err != nil {
		return nil, err
	}
	svc := model.Services["job"]
	svc["image"], svc["container_name"] = e.owner.Image, name
	svc["pull_policy"] = "never"
	svc["pids_limit"] = composeTaskLimit(action)
	svc["labels"] = map[string]string{composeOwnerLabel: e.owner.Name}
	svc["entrypoint"], svc["command"] = []string{composeGuestBinary}, []string{composeRunner, "guest", action}
	svc["network_mode"] = "none"
	volumes := []any{composeBind(e.binary, composeGuestBinary)}
	if composeReviewViewAction(action) {
		volumes = append(volumes, composeVolume(composeReviewView, filepath.Base(composeReviewView), true))
	} else if composeReadOnlyAction(action) {
		volumes = append(volumes, composeVolume(composeWork+"/checkout", "checkout", true), composeVolume(composeWork+"/.runner", ".runner", false))
	} else {
		volumes = append(volumes, composeVolume(composeWork, "", false))
	}
	model.Volumes = map[string]any{"work": map[string]any{"external": true, "name": e.owner.Volume.Name}}
	if composeModelTurn(action) {
		volumes = append(volumes, composeBind(e.settings.AuthFile, composeGuestAuth))
		delete(svc, "network_mode")
		svc["networks"] = []string{"native"}
		model.Networks = map[string]any{"native": map[string]any{"external": true, "name": e.owner.Network.Name}}
	}
	svc["volumes"] = volumes
	return json.Marshal(model)
}

func (e *composeEngine) run(ctx context.Context, action string, input *os.File, output io.Writer) error {
	return e.runWithAttach(ctx, action, input, output, nil)
}

func (e *composeEngine) runWithAttach(ctx context.Context, action string, input *os.File, output io.Writer, attached func() (context.Context, error)) (runErr error) {
	if e.owner.Container.Name != "" || e.owner.Permanent {
		return errors.New("managed Compose has a closed or pending container claim")
	}
	if err := e.allocate(ctx, "volume", &e.owner.Volume); err != nil {
		return err
	}
	if composeModelTurn(action) {
		if err := checkComposeAuthWithOwner(e.settings.AuthFile, "", e.authOwner); err != nil {
			return err
		}
		if err := e.allocate(ctx, "network", &e.owner.Network); err != nil {
			return err
		}
	}
	name := e.owner.Name + "-" + action
	present, err := e.exists(ctx, "container", name)
	if err != nil || present {
		return errors.New("managed Compose container name is occupied or its absence is unconfirmed")
	}
	// The owner lock and journal outlive the recipe process. A subsequent
	// stop can recover a partial copy or one still attached to a container.
	if err := e.releaseGuestCopy(); err != nil {
		return err
	}
	defer func() {
		if e.guestCopyUnused() {
			runErr = errors.Join(runErr, e.releaseGuestCopy())
		}
	}()
	source, err := os.Open("/proc/self/exe")
	if err != nil {
		return err
	}
	defer source.Close()
	if err := e.stageGuestCopy(contextReader{ctx, source}); err != nil {
		return err
	}
	model, err := e.composeFile(action, name)
	if err != nil {
		return err
	}
	if err := replaceComposeModel(e.dir, model); err != nil {
		return err
	}
	e.owner.Container = composeClaim{Name: name, ExecutableSource: e.binary}
	if composeReviewerAction(action) {
		e.owner.Container.ReviewOperation = e.reviewOperation
	}
	if err := e.save(); err != nil {
		return err
	}
	_, err = e.dockerOutput(ctx, "compose", "--project-name", e.owner.Name, "--project-directory", e.dir, "--env-file", "/dev/null",
		"--file", filepath.Join(e.dir, "model.json"), "create", "--no-recreate", "--no-build", "--pull", "never", "job")
	if err != nil {
		return err
	}
	r, err := e.inspectResource(ctx, "container", e.owner.Container)
	if err != nil || r.State.Status != "created" || r.State.Pid != 0 {
		return errors.New("Compose did not register a fresh owned container")
	}
	e.owner.Container.ID = r.ID
	if err := e.save(); err != nil {
		return err
	}
	if err := e.verifyContainer(r, action); err != nil {
		return err
	}
	cmd := e.dockerCommand(ctx, "container", "start", "--attach", "--interactive", r.ID)
	attachErr := runComposeAttach(cmd, input, output)
	stopParent := context.Background()
	if attachErr == nil && attached != nil {
		ctx, err = attached()
		if err != nil {
			return err
		}
		stopParent = ctx
	}
	post, err := e.inspectResource(ctx, "container", e.owner.Container)
	if attachErr != nil {
		failure := composeOfflineFailure(post.State.ExitCode)
		var exit *exec.ExitError
		if err == nil && post.State.Status == "exited" && post.State.Pid == 0 &&
			composeOfflineOperation(action) && failure.reason() != "" &&
			errors.As(attachErr, &exit) && exit.ExitCode() == post.State.ExitCode {
			stopCtx, cancel := context.WithTimeout(context.Background(), stopTimeout)
			defer cancel()
			return errors.Join(failure, e.remove(stopCtx, "container", &e.owner.Container, false))
		}
		failureErr := fmt.Errorf("Compose transport failed before boundary results were confirmed: %w", attachErr)
		if attached != nil && cmd.Process != nil {
			// The Docker start client ran. Even an empty archive can now
			// represent failed guest custody, rather than a refused dispatch.
			return errors.Join(failureErr, errTerminalAttachUnconfirmed)
		}
		return failureErr
	}
	if err != nil || post.State.Status != "exited" || post.State.Pid != 0 || post.State.ExitCode != 0 {
		return errors.New("Compose operation did not exit successfully with observed PID zero")
	}
	stopCtx, cancel := context.WithTimeout(stopParent, stopTimeout)
	defer cancel()
	return e.remove(stopCtx, "container", &e.owner.Container, false)
}

func runComposeAttach(cmd *exec.Cmd, input *os.File, output io.Writer) error {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer stdin.Close()
	cmd.Stdout = output
	if err := cmd.Start(); err != nil {
		return err
	}
	// The tar end records delimit the request. With StdinOnce false Docker
	// closes the attached output streams at stdin EOF, even while the guest
	// is still processing the request. Let Wait close stdin after exit.
	sent := make(chan error, 1)
	go func() {
		var err error
		if input != nil {
			_, err = io.Copy(stdin, input)
		}
		sent <- err
	}()
	waitErr := cmd.Wait()
	return errors.Join(waitErr, <-sent)
}

func replaceComposeModel(dir string, data []byte) error {
	file, err := os.CreateTemp(dir, "model-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, write := file.Write(data)
	if err := errors.Join(write, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, "model.json"))
}

func checkComposeAuth(path, projectRoot string) error {
	return checkComposeAuthWithOwner(path, projectRoot, nil)
}

var errComposeLoginMissing = errors.New("approved isolated native login file is missing; have the owner provision the separate login at the pinned auth_file path before setup proof or a native turn")

func checkComposeAuthWithOwner(path, projectRoot string, authOwner composeAuthOwner) error {
	target, err := canonicalPath(path)
	if err != nil || target != path {
		return errors.New("approved isolated native login path is unsafe; use a canonical private path provisioned by the owner")
	}
	if err := checkHostCodexScope(path, projectRoot); err != nil {
		return err
	}
	info, statErr := os.Lstat(path)
	if errors.Is(statErr, os.ErrNotExist) {
		return errComposeLoginMissing
	}
	if statErr != nil || !validComposeAuthFileWithOwner(path, info, authOwner) {
		return errors.New("approved isolated native login file is unsafe; have the owner provide a private regular 0600 file at the pinned auth_file path")
	}
	return nil
}

func composeTimeout(seconds int64) time.Duration {
	return time.Duration(seconds) * time.Second
}

// Persist a unique reservation before creating the first byte. Only a
// generated basename under this locked owner can ever be removed.
func (e *composeEngine) stageGuestCopy(source io.Reader) error {
	name := "guest-" + rand.Text()
	e.owner.GuestCopy = name
	if err := e.save(); err != nil {
		e.owner.GuestCopy = ""
		return err
	}
	e.binary = filepath.Join(e.dir, name)
	file, err := os.OpenFile(e.binary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		e.owner.GuestCopy = ""
		return errors.Join(err, e.save())
	}
	_, err = io.Copy(file, source)
	return errors.Join(err, file.Chmod(0700), file.Close())
}

func (e *composeEngine) guestCopyUnused() bool {
	claim := e.owner.Container
	// Only the wrapper holding this lock can start the guest, and it first
	// durably acknowledges create. The ID-less claim still fences Docker
	// recovery, even though a guest could never have used this copy.
	return claim.Name == "" || claim.ID == "" && e.owner.GuestCopy != "" &&
		claim.ExecutableSource == filepath.Join(e.dir, e.owner.GuestCopy)
}

var guestCopyName = regexp.MustCompile(`^guest-[A-Z2-7]{26,}$`)

func (e *composeEngine) releaseGuestCopy() error {
	name := e.owner.GuestCopy
	if name == "" {
		return nil
	}
	if !guestCopyName.MatchString(name) {
		return errors.New("invalid managed guest executable reservation")
	}
	if err := os.Remove(filepath.Join(e.dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	e.owner.GuestCopy = ""
	return e.save()
}
