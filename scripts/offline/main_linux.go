// Command offline coordinates the two local Go shards in the checker.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	code := coordinate(ctx, os.Args[1], shardCommand)
	stop()
	os.Exit(code)
}

func shardCommand(scratch string, index int) *exec.Cmd {
	n := strconv.Itoa(index)
	dir := filepath.Join(scratch, n)
	cmd := exec.Command(filepath.Join(scratch, "goshard"), "-index", n,
		"-plan-output", filepath.Join(dir, "plan"), "-local-result", filepath.Join(dir, "result"))
	cmd.Env = append(os.Environ(),
		"HOME="+dir+"/home", "XDG_CACHE_HOME="+dir+"/cache", "XDG_CONFIG_HOME="+dir+"/config",
		"GOCACHE="+dir+"/build", "GOPATH="+dir+"/go", "GOMODCACHE="+dir+"/modules", "TMPDIR="+dir+"/tmp")
	return cmd
}

type child struct {
	index    int
	cmd      *exec.Cmd
	canceled bool
	waited   bool
}

type completion struct {
	child *child
	err   error
}

// Keep the supervisor's process group. As a Linux subreaper we also
// inherit orphaned test fixtures, even ones that create their own groups.
// Wait4 must only run after both direct Wait calls have returned.
func reap(deadline time.Time) error {
	grace := time.Now().Add(100 * time.Millisecond)
	signaled := map[int]bool{}
	for time.Now().Before(deadline) {
		pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil)
		if err == syscall.ECHILD {
			return nil
		}
		if err == syscall.EINTR || pid > 0 {
			continue
		}
		if err != nil {
			return err
		}
		paths, err := filepath.Glob("/proc/self/task/*/children")
		if err != nil {
			return err
		}
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			for _, field := range strings.Fields(string(data)) {
				id, err := strconv.Atoi(field)
				if err != nil || id <= 0 {
					return fmt.Errorf("invalid descendant %q", field)
				}
				sig := syscall.SIGKILL
				if time.Now().Before(grace) {
					if signaled[id] {
						continue
					}
					sig = syscall.SIGTERM
					signaled[id] = true
				}
				if err := syscall.Kill(id, sig); err != nil && err != syscall.ESRCH {
					return err
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	return errors.New("descendant cleanup timed out")
}

func forward(index int, src *os.File, dst io.Writer) error {
	defer src.Close()
	r := bufio.NewReader(src)
	for {
		line, err := r.ReadSlice('\n')
		if len(line) > 0 {
			if _, e := fmt.Fprintf(dst, "[shard %d] %s", index, line); e != nil {
				return e
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil && err != bufio.ErrBufferFull {
			return err
		}
	}
}

var digest = regexp.MustCompile("^plan=[0-9a-f]{64}\\n$")

// Never block opening a FIFO or follow a symlink. Recheck the opened
// descriptor and cap the read even if the file grows after Stat.
func evidence(path string, limit int64) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return nil, fmt.Errorf("invalid evidence mode or size: %s", path)
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(data)) != info.Size() {
		return nil, fmt.Errorf("evidence size changed: %s", path)
	}
	return data, err
}

func agree(scratch string) error {
	var plans [2]string
	for i := range plans {
		data, err := evidence(filepath.Join(scratch, strconv.Itoa(i), "plan"), 70)
		if err != nil || !digest.Match(data) {
			return fmt.Errorf("shard %d: missing or invalid plan (%v)", i, err)
		}
		plans[i] = string(data)
	}
	if plans[0] != plans[1] {
		return errors.New("shard 0 and shard 1 plans differ")
	}
	return nil
}

func (c *child) outcome(scratch string, err error) int {
	data, readErr := evidence(filepath.Join(scratch, strconv.Itoa(c.index), "result"), 8)
	if c.canceled && os.IsNotExist(readErr) && c.cmd.ProcessState != nil && c.cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() == syscall.SIGTERM {
		fmt.Fprintf(os.Stderr, "shard %d: canceled after verified peer failure\n", c.index)
		return 0
	}
	if readErr == nil && err == nil && string(data) == "pass\n" {
		return 0
	}
	if readErr == nil && c.cmd.ProcessState != nil && c.cmd.ProcessState.ExitCode() == 1 && string(data) == "fail\n" {
		fmt.Fprintf(os.Stderr, "shard %d: verified test failure\n", c.index)
		return 1
	}
	fmt.Fprintf(os.Stderr, "shard %d: runner or completion error: %v, result %q (%v)\n", c.index, err, data, readErr)
	return 2
}

func coordinate(ctx context.Context, scratch string, command func(string, int) *exec.Cmd) int {
	const prSetChildSubreaper = 36
	if _, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0, 0, 0, 0); errno != 0 {
		fmt.Fprintln(os.Stderr, "cannot supervise shard descendants:", errno)
		return 2
	}
	finished := make(chan completion, 2)
	streams := make(chan error, 4)
	var children []*child
	var readers []*os.File
	start := func(i int) error {
		plan, err := os.OpenFile(filepath.Join(scratch, strconv.Itoa(i), "plan"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		if err := plan.Close(); err != nil {
			return err
		}
		c := &child{index: i, cmd: command(scratch, i)}
		for _, dst := range []*os.File{os.Stdout, os.Stderr} {
			r, w, err := os.Pipe()
			if err != nil {
				return err
			}
			defer w.Close()
			if dst == os.Stdout {
				c.cmd.Stdout = w
			} else {
				c.cmd.Stderr = w
			}
			readers = append(readers, r)
			go func() { streams <- forward(i, r, dst) }()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.cmd.Start(); err != nil {
			return err
		}
		children = append(children, c)
		go func() { finished <- completion{c, c.cmd.Wait()} }()
		return nil
	}
	code := 0
	for i := range 2 {
		if err := start(i); err != nil {
			fmt.Fprintf(os.Stderr, "shard %d: start: %v\n", i, err)
			code = 2
			break
		}
	}
	remaining := len(children)
	observe := func(done completion) {
		done.child.waited = true
		remaining--
		code = max(code, done.child.outcome(scratch, done.err))
	}
	for remaining > 0 && code == 0 {
		select {
		case done := <-finished:
			observe(done)
		case <-ctx.Done():
			code = 2
		}
	}

	// A plan is written before execution. Only cancel a peer as repairable
	// when the failure and both plans have already been verified.
	deadline := time.Now().Add(2 * time.Second)
	if err := agree(scratch); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 2
	}
	for _, c := range children {
		if !c.waited {
			if err := c.cmd.Process.Signal(syscall.SIGTERM); err == nil && code == 1 {
				c.canceled = true
			}
		}
	}
	grace := time.After(100 * time.Millisecond)
	timeout := time.After(time.Until(deadline))
	for remaining > 0 {
		select {
		case done := <-finished:
			observe(done)
		case <-grace:
			for _, c := range children {
				if !c.waited {
					_ = c.cmd.Process.Kill()
				}
			}
		case <-timeout:
			fmt.Fprintln(os.Stderr, "shard cleanup timed out")
			return 2
		}
	}
	if err := reap(deadline); err != nil {
		fmt.Fprintln(os.Stderr, "shard cleanup:", err)
		code = 2
	}
	for range readers {
		select {
		case err := <-streams:
			if err != nil {
				fmt.Fprintln(os.Stderr, "shard stream:", err)
				code = 2
			}
		case <-timeout:
			for _, r := range readers {
				_ = r.Close()
			}
			fmt.Fprintln(os.Stderr, "shard stream cleanup timed out")
			return 2
		}
	}
	if code < 2 {
		if err := agree(scratch); err != nil {
			fmt.Fprintln(os.Stderr, err)
			code = 2
		}
	}
	if err := ctx.Err(); err != nil {
		fmt.Fprintln(os.Stderr, "shard coordination:", err)
		return 2
	}
	return code
}
