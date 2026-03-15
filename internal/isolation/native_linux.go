//go:build linux

package isolation

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	seccomp "github.com/elastic/go-seccomp-bpf"
	"github.com/landlock-lsm/go-landlock/landlock"
	"golang.org/x/sys/unix"
)

// ── Trampoline ───────────────────────────────────────────────────────────────

const trampolineEnvKey = "__FORGE_SANDBOX_EXEC"

// trampolineConfig is the JSON payload passed to the trampoline via env.
type trampolineConfig struct {
	Command        string   `json:"cmd"`
	Args           []string `json:"args"`
	InstallPath    string   `json:"install_path"`
	IsolateNetwork bool     `json:"isolate_network"`
}

// RunTrampolineIfNeeded is called at the very top of main().
// If the process was launched as a sandbox trampoline it applies Landlock and
// seccomp to itself, then replaces its process image with the real MCP server
// binary via syscall.Exec — keeping all stdio file descriptors intact.
// On a normal forge invocation this is a fast no-op.
func RunTrampolineIfNeeded() {
	payload := os.Getenv(trampolineEnvKey)
	if payload == "" {
		return
	}

	var cfg trampolineConfig
	if err := json.Unmarshal([]byte(payload), &cfg); err != nil {
		fmt.Fprintf(os.Stderr, "[forge/sandbox] bad trampoline config: %v\n", err)
		os.Exit(1)
	}

	// Apply Landlock filesystem restriction. BestEffort degrades gracefully on
	// kernels older than 5.13.
	if err := applyLandlock(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "[forge/sandbox] landlock: %v\n", err)
	}

	// Apply seccomp deny-list.
	if err := applySeccomp(); err != nil {
		fmt.Fprintf(os.Stderr, "[forge/sandbox] seccomp: %v\n", err)
	}

	// Remove trampoline var so the real process doesn't recurse.
	os.Unsetenv(trampolineEnvKey)

	// Replace this process image — stdio fds are inherited unchanged.
	argv := append([]string{cfg.Command}, cfg.Args...)
	if err := syscall.Exec(cfg.Command, argv, os.Environ()); err != nil {
		fmt.Fprintf(os.Stderr, "[forge/sandbox] exec %q: %v\n", cfg.Command, err)
		os.Exit(1)
	}
}

// ── NativeBackend ────────────────────────────────────────────────────────────

// NativeBackend provides Linux namespace + Landlock + seccomp isolation using
// only the Go standard library and pure-Go packages. No root, no external binaries.
//
// Isolation:
//   - User namespace   — UID 0 inside maps to current UID outside
//   - PID namespace    — child cannot enumerate host processes
//   - Network namespace — child has no interfaces (unless AllowNetwork)
//   - IPC namespace    — isolated SysV/POSIX IPC
//   - UTS namespace    — isolated hostname
//   - Landlock          — filesystem access restricted to essential + install path
//   - seccomp deny-list — dangerous syscalls (reboot, ptrace, mount…) blocked
type NativeBackend struct {
	available error
}

func newNativeBackend() Backend {
	return &NativeBackend{available: probeUserNS()}
}

// probeUserNS checks whether unprivileged user namespace creation is allowed.
func probeUserNS() error {
	uid, gid := os.Getuid(), os.Getgid()
	cmd := exec.Command("/bin/true")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: syscall.CLONE_NEWUSER,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: uid, HostID: uid, Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: gid, HostID: gid, Size: 1}},
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("user namespaces unavailable (AppArmor restriction?): %w", err)
	}
	return nil
}

func (n *NativeBackend) Name() string     { return "native" }
func (n *NativeBackend) Available() error { return n.available }

func (n *NativeBackend) Prepare(cmd *exec.Cmd, opts Options) error {
	// Resolve the real binary path before namespace entry.
	resolvedCmd, err := exec.LookPath(cmd.Path)
	if err != nil {
		resolvedCmd = cmd.Path
	}

	cfgPayload, err := json.Marshal(trampolineConfig{
		Command:        resolvedCmd,
		Args:           cmd.Args[1:],
		InstallPath:    opts.InstallPath,
		IsolateNetwork: opts.IsolateNetwork,
	})
	if err != nil {
		return fmt.Errorf("marshal sandbox config: %w", err)
	}

	// Re-point the command at the forge binary itself.
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve forge executable: %w", err)
	}
	cmd.Path = self
	cmd.Args = []string{self}
	cmd.Env = append(cmd.Env, trampolineEnvKey+"="+string(cfgPayload))

	cloneflags := uintptr(
		syscall.CLONE_NEWUSER |
			syscall.CLONE_NEWPID |
			syscall.CLONE_NEWIPC |
			syscall.CLONE_NEWUTS,
	)
	if opts.IsolateNetwork {
		cloneflags |= syscall.CLONE_NEWNET
	}

	uid, gid := os.Getuid(), os.Getgid()
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: cloneflags,
		// Identity mapping: UID/GID inside the namespace equal the host UID/GID.
		// This avoids tools (npm, pip) mistakenly thinking they're running as root.
		UidMappings: []syscall.SysProcIDMap{
			{ContainerID: uid, HostID: uid, Size: 1},
		},
		GidMappings: []syscall.SysProcIDMap{
			{ContainerID: gid, HostID: gid, Size: 1},
		},
	}
	return nil
}

// ── Landlock ─────────────────────────────────────────────────────────────────

func applyLandlock(cfg trampolineConfig) error {
	var rules []landlock.Rule

	addROIfExists := func(p string) {
		if stat, err := os.Stat(p); err != nil {
			return
		} else if stat.IsDir() {
			rules = append(rules, landlock.RODirs(p))
		} else {
			rules = append(rules, landlock.ROFiles(p))
		}
	}

	// Mandatory system paths (read-only).
	for _, p := range []string{"/usr", "/proc/self"} {
		addROIfExists(p)
	}
	// Optional system paths.
	for _, p := range []string{
		"/lib", "/lib64", "/lib32", "/libx32",
		"/bin", "/sbin",
		"/etc/resolv.conf", "/etc/ssl", "/etc/ca-certificates",
		"/etc/passwd", "/etc/group", "/etc/nsswitch.conf",
		"/run/systemd/resolve",
	} {
		addROIfExists(p)
	}

	// npm / pip caches — writable so that package managers can update their caches.
	if home := os.Getenv("HOME"); home != "" {
		rwCacheDirs := []string{
			home + "/.npm",
			home + "/.cache/node",
			home + "/.cache/pip",
		}
		for _, p := range rwCacheDirs {
			if stat, err := os.Stat(p); err == nil && stat.IsDir() {
				rules = append(rules, landlock.RWDirs(p))
			}
		}
		// Read-only: installed packages / site-packages accessible from outside cache.
		for _, p := range []string{home + "/.local/lib"} {
			addROIfExists(p)
		}
	}

	// Command binary and its installation tree.
	// We follow symlinks and walk up the directory tree (up to 5 levels) so that
	// runtimes installed in non-standard locations (NVM, pyenv, Homebrew) are
	// accessible inside the sandbox.
	if cfg.Command != "" {
		// Resolve any symlinks (e.g. npx → node in NVM).
		realCmd := cfg.Command
		if resolved, err := filepath.EvalSymlinks(cfg.Command); err == nil {
			realCmd = resolved
		}
		dir := filepath.Dir(realCmd)
		for i := 0; i < 5; i++ {
			if dir == "/" || dir == "." || dir == "" {
				break
			}
			addROIfExists(dir)
			dir = filepath.Dir(dir)
		}
	}

	// Server install directory (binary + pre-installed deps, read-only).
	if cfg.InstallPath != "" {
		addROIfExists(cfg.InstallPath)
	}

	// /tmp — writable scratch space.
	if stat, err := os.Stat("/tmp"); err == nil && stat.IsDir() {
		rules = append(rules, landlock.RWDirs("/tmp"))
	}

	if len(rules) == 0 {
		return nil
	}

	return landlock.V2.BestEffort().RestrictPaths(rules...)
}

// ── seccomp ──────────────────────────────────────────────────────────────────

// denySyscalls blocks syscalls that MCP servers should never need.
// A deny-list is chosen over an allow-list to remain compatible with the
// diverse npm/pip ecosystem without fragile per-runtime tuning.
var denySyscalls = []string{
	// Kernel modules
	"init_module", "finit_module", "delete_module",
	// System reboot / power management
	"reboot",
	// Live kernel patching / kexec
	"kexec_load", "kexec_file_load",
	// Raw hardware I/O port access
	"iopl", "ioperm",
	// Kernel / clock configuration
	"_sysctl", "acct", "adjtimex", "settimeofday", "clock_adjtime",
	// Swap management
	"swapon", "swapoff",
	// Filesystem mounting
	"mount", "umount2", "pivot_root",
	// Device node creation
	"mknod", "mknodat",
	// Namespace manipulation from within the sandbox
	"setns", "unshare",
	// Tracing other processes
	"ptrace",
	// BPF programs (prevents nested sandbox escape)
	"bpf",
	// Perf events
	"perf_event_open",
	// Capability manipulation
	"capset",
}

func applySeccomp() error {
	filter := seccomp.Filter{
		NoNewPrivs: true,
		Flag:       seccomp.FilterFlagTSync,
		Policy: seccomp.Policy{
			DefaultAction: seccomp.ActionAllow,
			Syscalls: []seccomp.SyscallGroup{
				{
					Action: seccomp.ActionErrno,
					Names:  denySyscalls,
				},
			},
		},
	}
	return seccomp.LoadFilter(filter)
}

// ── kernel version helper ────────────────────────────────────────────────────

func kernelVersion() (int, int) {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return 0, 0
	}
	release := unix.ByteSliceToString(u.Release[:])
	var major, minor int
	fmt.Sscanf(release, "%d.%d", &major, &minor)
	return major, minor
}
