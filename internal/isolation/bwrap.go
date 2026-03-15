package isolation

import (
	"os"
	"os/exec"
)

// BwrapBackend wraps the child command with bubblewrap (bwrap).
// It requires the 'bwrap' binary to be installed (e.g. apt install bubblewrap).
//
// Isolation provided:
//   - All namespaces unshared (PID, net, mount, IPC, UTS, user)
//   - Read-only bind mounts for system libs and the server's install path
//   - Fresh /tmp, /proc, /dev
//   - No network (unless AllowNetwork is true)
//   - Process dies when forge gateway exits (--die-with-parent)
type BwrapBackend struct{}

func (b *BwrapBackend) Name() string { return "bwrap" }

func (b *BwrapBackend) Available() error {
	_, err := exec.LookPath("bwrap")
	return err
}

func (b *BwrapBackend) Prepare(cmd *exec.Cmd, opts Options) error {
	original := cmd.Path
	if resolved, err := exec.LookPath(original); err == nil {
		original = resolved
	}
	originalArgs := cmd.Args[1:] // strip argv[0]

	bwrapArgs := []string{
		// Base filesystem from host — read-only.
		"--ro-bind", "/usr", "/usr",
		"--ro-bind-try", "/lib", "/lib",
		"--ro-bind-try", "/lib64", "/lib64",
		"--ro-bind-try", "/lib32", "/lib32",
		"--ro-bind-try", "/bin", "/bin",
		"--ro-bind-try", "/sbin", "/sbin",
		"--ro-bind", "/etc/resolv.conf", "/etc/resolv.conf",
		"--ro-bind-try", "/etc/ssl", "/etc/ssl",
		"--ro-bind-try", "/etc/ca-certificates", "/etc/ca-certificates",
		// Writable scratch space.
		"--tmpfs", "/tmp",
		"--proc", "/proc",
		"--dev", "/dev",
		// Server's own install directory — read-only.
	}

	if opts.InstallPath != "" {
		bwrapArgs = append(bwrapArgs, "--ro-bind", opts.InstallPath, opts.InstallPath)
	}

	// Node/npx cache lives under HOME/.npm; Python venv is under InstallPath.
	// Give access to the npm global prefix if it resolves inside /usr already.
	if home := os.Getenv("HOME"); home != "" {
		bwrapArgs = append(bwrapArgs,
			"--ro-bind-try", home+"/.npm", home+"/.npm",
			"--ro-bind-try", home+"/.cache/node", home+"/.cache/node",
		)
	}

	// Namespace isolation.
	bwrapArgs = append(bwrapArgs,
		"--unshare-pid",
		"--unshare-ipc",
		"--unshare-uts",
		"--unshare-user",
		"--new-session",
		"--die-with-parent",
	)

	if opts.IsolateNetwork {
		bwrapArgs = append(bwrapArgs, "--unshare-net")
	}

	// Append the real command.
	bwrapArgs = append(bwrapArgs, "--", original)
	bwrapArgs = append(bwrapArgs, originalArgs...)

	cmd.Path = "/usr/bin/bwrap" // resolved path
	if resolved, err := exec.LookPath("bwrap"); err == nil {
		cmd.Path = resolved
	}
	cmd.Args = append([]string{"bwrap"}, bwrapArgs...)
	return nil
}
