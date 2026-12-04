package main

import (
	"bufio"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
)

// Keep the proc directory descriptor for the exact process started by the
// supervisor. A reused PID does not replace the held proc directory.
type composeNativePeer struct {
	mu   sync.Mutex
	task *os.Root
}

func (p *composeNativePeer) started(pid int) {
	task, err := os.OpenRoot("/proc/" + strconv.Itoa(pid))
	if err != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.task = task
}

func (p *composeNativePeer) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.task != nil {
		_ = p.task.Close()
		p.task = nil
	}
}

func (p *composeNativePeer) accepts(remote string) bool {
	peer, err := netip.ParseAddrPort(remote)
	if err != nil || peer.Addr() != netip.MustParseAddr("127.0.0.1") {
		return false
	}
	local, err := netip.ParseAddrPort(composeProxyAddress)
	if err != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.task == nil {
		return false
	}
	return composeTaskSocket(p.task, peer.Port(), local.Port())
}

func composeSocketInode(r io.Reader, source, destination uint16) string {
	scan := bufio.NewScanner(r)
	for scan.Scan() {
		f := strings.Fields(scan.Text())
		if len(f) < 10 || f[3] != "01" || f[9] == "0" {
			continue
		}
		if f[1] == composeTCP4Address(source) && f[2] == composeTCP4Address(destination) {
			return f[9]
		}
	}
	return ""
}

func composeTCP4Address(port uint16) string {
	hex := strings.ToUpper(strconv.FormatUint(uint64(port), 16))
	return "0100007F:" + strings.Repeat("0", 4-len(hex)) + hex
}
