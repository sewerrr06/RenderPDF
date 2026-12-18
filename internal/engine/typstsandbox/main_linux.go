// typst-sandbox applies process limits and prohibits network syscalls before
// executing the Typst binary. The Linux application image installs it alongside
// the compiler.
package main

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

func main() {
	if len(os.Args) < 2 {
		exit("expected path to compiler")
	}
	runtime.LockOSThread()
	// The compiler cannot write more than 25 MiB per file or consume more
	// than 1 GiB of virtual address space in a single process.
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 25 << 20, Max: 25 << 20}); err != nil {
		exit("could not limit output size")
	}
	if err := denyNetwork(); err != nil {
		exit("could not install network sandbox")
	}
	// Marshal execve arguments before lowering RLIMIT_AS. The Go runtime
	// reserves more address space than the compiler is allowed to use.
	filename, err := syscall.BytePtrFromString(os.Args[1])
	if err != nil {
		exit("invalid compiler path")
	}
	argv, err := syscall.SlicePtrFromStrings(os.Args[1:])
	if err != nil {
		exit("invalid compiler arguments")
	}
	env, err := syscall.SlicePtrFromStrings(os.Environ())
	if err != nil {
		exit("invalid compiler environment")
	}
	execWithAddressLimit(filename, argv, env)
}

// The address-space limit must be applied immediately before execve, without
// invoking Go allocation, scheduling, or stack growth in between.
//
//go:nosplit
func execWithAddressLimit(filename *byte, argv, env []*byte) {
	limit := syscall.Rlimit{Cur: 1 << 30, Max: 1 << 30}
	_, _, errno := syscall.RawSyscall6(syscall.SYS_PRLIMIT64, 0, syscall.RLIMIT_AS, uintptr(unsafe.Pointer(&limit)), 0, 0, 0)
	if errno != 0 {
		syscall.RawSyscall(syscall.SYS_EXIT_GROUP, 126, 0, 0)
	}
	syscall.RawSyscall(syscall.SYS_EXECVE, uintptr(unsafe.Pointer(filename)), uintptr(unsafe.Pointer(&argv[0])), uintptr(unsafe.Pointer(&env[0])))
	// execve returns only on failure. Avoid running the Go runtime under the
	// newly reduced limit, even when reporting an error.
	syscall.RawSyscall(syscall.SYS_EXIT_GROUP, 127, 0, 0)
}

func exit(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(1)
}

func denyNetwork() error {
	const (
		prSetNoNewPrivs   = 38
		prSetSeccomp      = 22
		seccompModeFilter = 2
		retAllow          = 0x7fff0000
		retErrno          = 0x00050000
		retKill           = 0x80000000
	)
	// seccomp_data begins with the syscall number followed by its audit ABI.
	var arch uint32
	switch runtime.GOARCH {
	case "amd64":
		arch = 0xc000003e
	case "arm64":
		arch = 0xc00000b7
	default:
		return syscall.ENOSYS
	}
	filter := []syscall.SockFilter{
		{Code: 0x20, K: 4},                 // LD W ABS: audit architecture
		{Code: 0x15, Jt: 1, K: arch},       // JEQ: correct architecture
		{Code: 0x06, K: retKill},           // RET: kill unexpected architecture
		{Code: 0x20, K: 0},                 // LD W ABS: syscall number
		{Code: 0x35, Jf: 1, K: 0x40000000}, // deny x32 syscall ABI
		{Code: 0x06, K: retKill},
	}
	for _, nr := range []uint32{
		syscall.SYS_SOCKET, syscall.SYS_SOCKETPAIR, syscall.SYS_CONNECT,
		syscall.SYS_BIND, syscall.SYS_ACCEPT, syscall.SYS_ACCEPT4,
		syscall.SYS_SENDTO, syscall.SYS_SENDMSG,
	} {
		filter = append(filter,
			syscall.SockFilter{Code: 0x15, Jf: 1, K: nr},
			syscall.SockFilter{Code: 0x06, K: retErrno | uint32(syscall.EPERM)},
		)
	}
	filter = append(filter, syscall.SockFilter{Code: 0x06, K: retAllow})
	program := syscall.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	_, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0)
	if errno != 0 {
		return errno
	}
	_, _, errno = syscall.Syscall6(syscall.SYS_PRCTL, prSetSeccomp, seccompModeFilter, uintptr(unsafe.Pointer(&program)), 0, 0, 0)
	runtime.KeepAlive(filter)
	if errno != 0 {
		return errno
	}
	return nil
}
