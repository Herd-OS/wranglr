package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func (p approvedPlan) verifyImplementationContinuation(ctx context.Context) error {
	if p.isLocalReviewRepair() {
		if err := p.verifyLocalContinuation(false, true); err != nil {
			return err
		}
	}
	if p.binding().ReviewBaseline != "" {
		probe, cancel := context.WithTimeout(ctx, operationTimeout)
		defer cancel()
		return p.verifyRoundAdmission(probe, false, true, roundDispatchRemote)
	}
	return ctx.Err()
}

// A persisted invocation is evidence, not launch authority. The recipe
// requests approval over a socket inherited from this specific foreground
// dispatch. The preimage of the recorded commitment never goes to disk.
func (r jobExecution) invokeImplementationDispatch(ctx context.Context, book cookbook, op string, argv []string, timeout time.Duration, req jobRequest, secret string) (string, jobProcessStatus, error) {
	if secret == "" {
		return r.invokeImplementation(ctx, book, op, argv, timeout, req)
	}
	syscall.ForkLock.RLock()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		for _, fd := range fds {
			unix.CloseOnExec(fd)
		}
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return "", jobProcessStatus{}, err
	}
	peer, err := validationDispatchPeer(fds[0])
	child := os.NewFile(uintptr(fds[1]), "validation dispatch recipe")
	defer child.Close()
	if err != nil {
		return "", jobProcessStatus{}, err
	}
	defer peer.Close()

	live, cancel := context.WithCancel(ctx)
	defer cancel()
	authorized := make(chan error, 1)
	go func() {
		defer close(authorized)
		var message [1]byte
		if _, err := io.ReadFull(peer, message[:]); err != nil {
			return
		}
		if message[0] != 1 {
			authorized <- errors.New("invalid foreground validation dispatch request")
			peer.Close()
			return
		}
		if op == "turn" {
			current, _, err := admitJob(filepath.Dir(r.EvidenceDir))
			if err == nil && handoffDigest(current) != r.Implementation.HandoffSHA256 {
				err = errors.New("sealed approval changed during validation repair admission")
			}
			if err == nil {
				err = current.verifyImplementationContinuation(live)
			}
			if err != nil {
				authorized <- err
				peer.Close()
				return
			}
		}
		if live.Err() == nil {
			if _, err := io.WriteString(peer, secret+"\n"); err != nil {
				authorized <- err
			}
		}
	}()
	dir, status, invokeErr := r.invokeImplementation(live, book, op, argv, timeout, req, child)
	cancel()
	peer.Close()
	return dir, status, errors.Join(invokeErr, <-authorized)
}

func validationDispatchPeer(fd int) (*net.UnixConn, error) {
	file := os.NewFile(uintptr(fd), "foreground validation dispatch")
	defer file.Close()
	conn, err := net.FileConn(file)
	if err != nil {
		return nil, err
	}
	peer, ok := conn.(*net.UnixConn)
	if !ok {
		conn.Close()
		return nil, errors.New("validation dispatch requires a local socket")
	}
	return peer, nil
}

var errValidationDispatchClosed = errors.New("validation repair requires a live foreground dispatch")

func openValidationDispatchPeer() (*net.UnixConn, error) {
	// Only the separately invoked managed repair recipe receives FD 3.
	// Mark it close-on-exec before the recipe starts any subprocess.
	const fd = 3
	kind, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE)
	addr, addrErr := unix.Getsockname(fd)
	if _, local := addr.(*unix.SockaddrUnix); err != nil || addrErr != nil || !local || kind != unix.SOCK_STREAM {
		return nil, errValidationDispatchClosed
	}
	unix.CloseOnExec(fd)
	return validationDispatchPeer(fd)
}

func authorizeValidationDispatch(ctx context.Context, peer *net.UnixConn, commitment string) (context.Context, context.CancelFunc, error) {
	if err := peer.SetDeadline(time.Now().Add(operationTimeout)); err != nil {
		return nil, nil, err
	}
	if _, err := peer.Write([]byte{1}); err != nil {
		return nil, nil, errValidationDispatchClosed
	}
	reader := bufio.NewReaderSize(peer, 64)
	secret, err := reader.ReadSlice('\n')
	if err != nil || len(secret) < 2 || reader.Buffered() != 0 || digestBytes(secret[:len(secret)-1]) != commitment {
		return nil, nil, errValidationDispatchClosed
	}
	if err := peer.SetDeadline(time.Time{}); err != nil {
		return nil, nil, err
	}
	live, cancel := context.WithCancel(ctx)
	go func() {
		// The peer must stay open throughout the operation. There is no
		// second message, so any read completion invalidates the dispatch.
		reader.ReadByte()
		cancel()
	}()
	return live, cancel, nil
}

func checkValidationDispatch(ctx context.Context, peer *net.UnixConn) error {
	raw, err := peer.SyscallConn()
	if err != nil {
		return err
	}
	alive := false
	if err := raw.Control(func(fd uintptr) {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, 0)
		alive = err == nil && n == 0
	}); err != nil {
		return err
	}
	if !alive || ctx.Err() != nil {
		return errValidationDispatchClosed
	}
	return nil
}
