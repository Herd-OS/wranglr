package main

import (
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

func composeTaskSocket(task *os.Root, source, destination uint16) bool {
	return composeTaskSocketFor(task, source, destination, composeNativeUID, composeNativeUID)
}

func composeTaskSocketFor(task *os.Root, source, destination uint16, taskUID, taskGID int) bool {
	table, err := task.Open("net/tcp")
	if err != nil {
		return false
	}
	inode := composeSocketInode(table, source, destination)
	_ = table.Close()
	if inode == "" {
		return false
	}
	result := make(chan bool, 1)
	go func() { result <- readComposeTaskFD(task, inode, taskUID, taskGID) }()
	return <-result
}

func readComposeTaskFD(task *os.Root, inode string, taskUID, taskGID int) (allowed bool) {
	// procfs checks access to the task's fd links against filesystem
	// credentials. This thread reads only the pinned task, then restores its
	// credentials before it can run another goroutine.
	runtime.LockOSThread()
	oldGID, gidErr := unix.SetfsgidRetGid(taskGID)
	oldUID, uidErr := unix.SetfsuidRetUid(taskUID)
	defer func() {
		_, a := unix.SetfsuidRetUid(oldUID)
		_, b := unix.SetfsgidRetGid(oldGID)
		uid, c := unix.SetfsuidRetUid(-1)
		gid, d := unix.SetfsgidRetGid(-1)
		if a == nil && b == nil && c == nil && d == nil && uid == oldUID && gid == oldGID {
			runtime.UnlockOSThread()
		} else {
			allowed = false
		}
	}()
	gid, a := unix.SetfsgidRetGid(-1)
	uid, b := unix.SetfsuidRetUid(-1)
	if uidErr != nil || gidErr != nil || a != nil || b != nil || gid != taskGID || uid != taskUID {
		return false
	}
	fds, err := task.Open("fd")
	if err != nil {
		return false
	}
	defer fds.Close()
	names, err := fds.Readdirnames(1025)
	if err != nil && len(names) == 0 || len(names) > 1024 {
		return false
	}
	for _, fd := range names {
		link, err := task.Readlink("fd/" + fd)
		if err == nil && link == "socket:["+inode+"]" {
			return true
		}
	}
	return false
}
